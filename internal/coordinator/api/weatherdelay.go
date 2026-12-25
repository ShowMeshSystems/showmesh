package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/coordinator/weathertrigger"
	"github.com/showmeshsystems/showmesh/pkg/command"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

// ADR-053 weather delay start and resume. Cancel-night is not built yet.

var (
	scopeShowWeatherDelayInvoke = identity.ScopeShowWeatherDelayInvoke
	scopeShowWeatherDelayResume = identity.ScopeShowWeatherDelayResume
	scopeShowWeatherDelayDecide = identity.ScopeShowWeatherDelayDecide
)

const maxWeatherDelayActionRequestBodyBytes = 1024

// maxWeatherDelayHTTPNodeStartResponseBytes bounds how much of a node's
// direct-HTTP start response this reads, mirroring the node's own
// weatherDelayHTTPMaxBodyBytes (internal/agent/weatherdelayhttp.go); this
// package never imports internal/agent.
const maxWeatherDelayHTTPNodeStartResponseBytes = 4 * 1024

// weatherDelayNodeCommandConfirmDeadline bounds how long the
// weatherdelay.start/resume node command waits for evidence on its
// result topic, mirroring audioCommandConfirmDeadline's identical role
// one file over. Each node's own wait runs in its own goroutine
// (dispatchWeatherDelayNodeCommand's callers), so one dead node's timeout
// never delays another's.
const weatherDelayNodeCommandConfirmDeadline = 5 * time.Second

// weatherDelayHTTPClientTimeout bounds the direct-HTTP start: short, no
// retries inside the request.
const weatherDelayHTTPClientTimeout = 3 * time.Second

// weatherDelayHTTPClient never follows a redirect: the address came from a
// node's own hello, and a redirect would send the signed start elsewhere.
var weatherDelayHTTPClient = &http.Client{
	Timeout:       weatherDelayHTTPClientTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// weatherDelayRetainedPublishTimeout bounds the retained state publish that
// start makes before any stop, so a stalled broker cannot hold the stops.
const weatherDelayRetainedPublishTimeout = 1 * time.Second

const weatherDelayHandlerWriteDeadlineMargin = 15 * time.Second

func weatherDelayHandlerWriteDeadline() time.Duration {
	return weatherDelayNodeCommandConfirmDeadline + weatherDelayHandlerWriteDeadlineMargin
}

// weatherDelayActiveProblem is every hold-side gate's shared refusal.
// detail is the operator-visible sentence: fact first, then the action,
// no internals vocabulary (this build's own operator-copy standard).
func weatherDelayActiveProblem(detail string) v1.Problem {
	return v1.Problem{
		Type:   ProblemTypeConflict,
		Title:  "A weather delay is active",
		Status: http.StatusConflict,
		Detail: detail,
	}
}

// weatherDelayActive reads the current stored state and reports whether
// it is active, the one check every hold-side gate (nightloop.go,
// cueactivationloop.go, cuefire.go, fppcommand_handler.go,
// nightsessioncontrol.go, weatherdelayconfig.go) makes, read fresh from
// the store at each decision (ADR-053 decision 2's own "survives a
// restart" requirement).
func (h *handlers) weatherDelayActive(ctx context.Context) (bool, error) {
	rec, err := h.deps.WeatherDelay.GetWeatherDelayState(ctx)
	if err != nil {
		return false, err
	}
	return rec.Active, nil
}

// handleGetWeatherDelayState serves GET /api/v1/weather-delay.
func (h *handlers) handleGetWeatherDelayState(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ctx := r.Context()

	rec, err := h.deps.WeatherDelay.GetWeatherDelayState(ctx)
	if err != nil {
		h.writeInternalError(w, now, "get weather delay state", err)
		return
	}

	resp := v1.WeatherDelayStateResponse{
		ServerTime: formatTime(now), Active: rec.Active, Revision: rec.Revision,
		Assets: []v1.WeatherDelayNodeAssets{}, PowerGroups: []v1.WeatherDelayPowerGroupStatus{},
		LastNotifyError: h.deps.WeatherDelayGateCache.notifyError(),
		Sources:         []v1.WeatherDelaySourceHealth{},
	}
	resp.HeldPlayers = h.weatherDelayHeldPlayers(ctx, now, rec.Active)
	if rec.Active {
		resp.Kind = rec.Kind
		resp.StartedAt = formatTime(rec.StartedAt)
		resp.StartedBy = rec.StartedBy
		resp.StartedByName = rec.StartedByName
	}
	resp.PendingDecision = h.weatherDelayPendingDecisionView(ctx)

	payload, _, _, _, err := resolveWeatherDelayConfig(ctx, h.deps.Config)
	if err != nil {
		h.logWarn("weather delay: failed to resolve show.weatherdelay config for asset readiness; reporting no asset evidence", "error", err)
	} else {
		resp.Assets = h.weatherDelayAssetReadiness(ctx, payload)
		resp.PowerGroups = h.weatherDelayPowerGroupStatuses(ctx, now, payload)
		resp.Sources, resp.SourcesMessage = h.weatherDelaySourcesView(payload)
	}
	jsonWrite(w, resp)
}

// weatherDelayPendingDecisionView reports the pending decision, nil when
// none is pending.
func (h *handlers) weatherDelayPendingDecisionView(ctx context.Context) *v1.WeatherDelayPendingDecision {
	pending, ok, err := h.deps.WeatherDelayTrigger.GetPendingWeatherDelayDecision(ctx)
	if err != nil {
		h.logWarn("weather delay: failed to read the pending decision", "error", err)
		return nil
	}
	if !ok {
		return nil
	}
	wire := mapWeatherDelayPendingDecision(pending)
	return &wire
}

// weatherDelaySourcesMessage is ADR-053 decision 12's own warning: an
// official warning feed does not cover ordinary lightning. Reported only
// when the built-in NWS poller is the only configured trigger source: an
// inbound source is never declared in configuration, so it cannot be
// counted here, and this build has no other declared source to weigh
// against it.
const weatherDelaySourcesMessage = "Weather warnings do not cover ordinary lightning. Add a lightning source or watch the sky yourself."

// weatherDelaySourcesView reports the NWS poller's own health, the only
// trigger source show.weatherdelay declares.
func (h *handlers) weatherDelaySourcesView(payload config.WeatherDelayPayload) ([]v1.WeatherDelaySourceHealth, string) {
	if !payload.Triggers.NWS.Enabled {
		return []v1.WeatherDelaySourceHealth{}, ""
	}
	source := v1.WeatherDelaySourceHealth{Source: weathertrigger.NWSSource, Enabled: true}
	if health, ok := h.deps.WeatherDelayNWS.Health(); ok {
		source.LastError = health.LastError
		if !health.LastErrorAt.IsZero() {
			source.LastErrorAt = formatTime(health.LastErrorAt)
		}
		if !health.LastSuccessAt.IsZero() {
			source.LastSuccessAt = formatTime(health.LastSuccessAt)
		}
	}
	return []v1.WeatherDelaySourceHealth{source}, weatherDelaySourcesMessage
}

// weatherDelayHeldPlayers lists the players whose last fresh gate reading
// is closed while no delay is active. Empty while a delay is active.
func (h *handlers) weatherDelayHeldPlayers(ctx context.Context, now time.Time, active bool) []v1.WeatherDelayHeldPlayer {
	out := []v1.WeatherDelayHeldPlayer{}
	if active {
		return out
	}
	endpoints, err := currentFPPEndpoints(ctx, h.deps.FPP)
	if err != nil {
		h.logWarn("weather delay: failed to list configured FPP instances; reporting no held players", "error", err)
		return out
	}
	for _, ep := range endpoints {
		gate, ok := h.deps.WeatherDelayGateCache.getGate(ep.ID)
		if !ok || !gate.supported || gate.unreadable || !gate.closed || now.Sub(gate.observedAt) > gate.freshWindow() {
			continue
		}
		out = append(out, v1.WeatherDelayHeldPlayer{
			InstanceID: ep.ID,
			Message:    fmt.Sprintf("Player %s is being held dark and no weather delay is active. Press Resume to release it.", ep.ID),
		})
	}
	return out
}

// weatherDelayPowerGroupStatuses computes every power group's darkness
// fresh from the same evidence the enforcer uses; only "since" comes from
// the enforcer's cache.
func (h *handlers) weatherDelayPowerGroupStatuses(ctx context.Context, now time.Time, payload config.WeatherDelayPayload) []v1.WeatherDelayPowerGroupStatus {
	if len(payload.PowerGroups) == 0 {
		return []v1.WeatherDelayPowerGroupStatus{}
	}
	out := make([]v1.WeatherDelayPowerGroupStatus, 0, len(payload.PowerGroups))
	for _, group := range payload.PowerGroups {
		dark, members := h.weatherDelayGroupDarkness(ctx, now, group)
		since := ""
		if cached, ok := h.deps.WeatherDelayGateCache.groupDark(group.ID); ok && cached.dark && dark {
			since = formatTime(cached.since)
		} else if dark {
			since = formatTime(now)
		}
		if members == nil {
			members = []v1.WeatherDelayPowerGroupMember{}
		}
		out = append(out, v1.WeatherDelayPowerGroupStatus{
			ID: group.ID, Label: group.Label, ConfirmedDark: dark, Since: since, Members: members,
		})
	}
	return out
}

// weatherDelayAssetReadiness reports, per plan node, whether each alert
// asset is present and hash-verified there. Anything unreadable reads as
// not present rather than failing the whole response.
func (h *handlers) weatherDelayAssetReadiness(ctx context.Context, payload config.WeatherDelayPayload) []v1.WeatherDelayNodeAssets {
	if payload.Alert.DelayAssetID == "" && payload.Alert.CancelNightAssetID == "" {
		return []v1.WeatherDelayNodeAssets{}
	}
	nodeIDs, err := h.weatherDelayPlanNodeIDs(ctx, payload.Alert.NodeIDs)
	if err != nil {
		h.logWarn("weather delay: failed to resolve plan node ids for asset readiness", "error", err)
		return []v1.WeatherDelayNodeAssets{}
	}
	out := make([]v1.WeatherDelayNodeAssets, 0, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		na := v1.WeatherDelayNodeAssets{NodeID: nodeID}
		if payload.Alert.DelayAssetID != "" {
			na.DelayAsset = h.weatherDelayAssetStatus(ctx, payload.Alert.DelayAssetID, nodeID)
		}
		if payload.Alert.CancelNightAssetID != "" {
			na.CancelAsset = h.weatherDelayAssetStatus(ctx, payload.Alert.CancelNightAssetID, nodeID)
		}
		out = append(out, na)
	}
	return out
}

func (h *handlers) weatherDelayAssetStatus(ctx context.Context, assetID, nodeID string) *v1.WeatherDelayAssetStatus {
	rec, err := h.deps.Assets.GetAsset(ctx, assetID)
	if err != nil {
		return &v1.WeatherDelayAssetStatus{AssetID: assetID}
	}
	present, err := h.deps.WeatherDelayAssetSync.AssetPresence(ctx, nodeID, rec.ContentHash)
	if err != nil {
		h.logWarn("weather delay: failed to read node asset inventory for readiness", "nodeId", nodeID, "assetId", assetID, "error", err)
	}
	return &v1.WeatherDelayAssetStatus{AssetID: assetID, Present: present, Filename: rec.RuntimeFilename}
}

// weatherDelayPlanNodeIDs resolves the plan's own node id list: configured
// explicitly, or every declared audio.node when configured is empty
// (ADR-053's own "empty means every declared audio node").
func (h *handlers) weatherDelayPlanNodeIDs(ctx context.Context, configured []string) ([]string, error) {
	if len(configured) > 0 {
		return configured, nil
	}
	return h.declaredAudioNodeIDs(ctx)
}

// decodeWeatherDelayActionRequestBody reads the {"idempotencyKey": string}
// body the three action routes share.
func decodeWeatherDelayActionRequestBody(r *http.Request) (idempotencyKey string, problem *v1.Problem) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWeatherDelayActionRequestBodyBytes+1))
	if err != nil {
		p := invalidParameterProblem(fmt.Sprintf("reading request body: %v", err))
		return "", &p
	}
	if int64(len(body)) > maxWeatherDelayActionRequestBodyBytes {
		p := invalidParameterProblem("request body too large")
		return "", &p
	}
	var top map[string]json.RawMessage
	if len(body) > 0 {
		if err := json.Unmarshal(body, &top); err != nil {
			p := invalidParameterProblem(`request body must be a JSON object matching {"idempotencyKey":string}`)
			return "", &p
		}
	}
	var unknown []string
	for k := range top {
		if k != "idempotencyKey" {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		p := invalidParameterProblem(fmt.Sprintf("request body contains unrecognized key(s): %v", unknown))
		return "", &p
	}
	if raw, ok := top["idempotencyKey"]; ok {
		if err := json.Unmarshal(raw, &idempotencyKey); err != nil {
			p := invalidParameterProblem("idempotencyKey must be a string")
			return "", &p
		}
	}
	if err := command.ValidateIdempotencyKey(idempotencyKey); err != nil {
		p := invalidParameterProblem("idempotencyKey: " + err.Error())
		return "", &p
	}
	return idempotencyKey, nil
}

// weatherDelayAlreadyCancelledMessage answers a start while the night is
// cancelled; the cancel is sent again instead of a delay.
const weatherDelayAlreadyCancelledMessage = "The night is already cancelled, so the cancel was sent again. Resume the show to clear it."

// handleWeatherDelayStart serves POST /api/v1/weather-delay/start.
func (h *handlers) handleWeatherDelayStart(w http.ResponseWriter, r *http.Request) {
	h.weatherDelayStartOrChange(w, r, weatherdelay.KindDelay, identity.AuditActionShowWeatherDelayStart, nil)
}

// handleWeatherDelayCancelNight serves POST /api/v1/weather-delay/cancel-night.
func (h *handlers) handleWeatherDelayCancelNight(w http.ResponseWriter, r *http.Request) {
	h.weatherDelayStartOrChange(w, r, weatherdelay.KindCancelNight, identity.AuditActionShowWeatherDelayCancelNight, h.weatherDelayCancelNightAfterDispatch)
}

// weatherDelayStartOrChange persists the active state before any stop, then
// sends every stop and node start concurrently. A delay changes to a cancel
// in place; a cancel is never downgraded. afterDispatch runs after the reply.
func (h *handlers) weatherDelayStartOrChange(w http.ResponseWriter, r *http.Request, desiredKind, auditAction string, afterDispatch func(rec store.WeatherDelayStateRecord, planNodeIDs []string)) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(weatherDelayHandlerWriteDeadline()))
	ctx := context.WithoutCancel(r.Context())

	idempotencyKey, problem := decodeWeatherDelayActionRequestBody(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	ac := authFromContext(r.Context())
	clientAddr := h.clientAddr(r)

	result := h.weatherDelayRunStartOrChange(ctx, now, desiredKind, auditAction, idempotencyKey, ac, clientAddr, afterDispatch, nil)
	jsonWrite(w, v1.WeatherDelayActionResponse{ServerTime: formatTime(now), Result: result})
}

// weatherDelayRunStartOrChange is [handlers.weatherDelayStartOrChange]'s
// body, with no http.ResponseWriter or *http.Request of its own, so
// POST /weather-delay/decision and a trigger's default action can run
// exactly the same start/cancel-night path (ADR-053 decision 12's "delay
// and cancelNight run exactly the existing start and cancel-night paths")
// under a synthetic authContext instead of a request's own. A non-nil adopt
// makes this the entry of a delay a node reported: it does nothing unless
// [weatherDelayAdoptionAllowed] against the state read here.
func (h *handlers) weatherDelayRunStartOrChange(ctx context.Context, now time.Time, desiredKind, auditAction, idempotencyKey string, ac authContext, clientAddr string, afterDispatch func(rec store.WeatherDelayStateRecord, planNodeIDs []string), adopt *weatherDelayAdoption) v1.WeatherDelayActionResult {
	issuerID := ac.result.Principal.ID
	if issuerID == "" {
		issuerID = "unknown"
	}
	issuerName := ac.result.Principal.Name
	if issuerName == "" {
		issuerName = issuerID
	}

	// A failed read never stops the stops either: start as not active at
	// the highest state number this process has seen.
	current, err := h.deps.WeatherDelay.GetWeatherDelayState(ctx)
	startedAt, startedBy, startedByName, nextRevision := now, issuerID, issuerName, current.Revision+1
	if adopt != nil {
		if err != nil {
			h.logWarn("weather delay adopt: failed to read the stored state; the next report from the node is tried again", "nodeId", adopt.nodeID, "error", err)
			return v1.WeatherDelayActionResult{}
		}
		var allowed bool
		if allowed, adopt.stale = weatherDelayAdoptionAllowed(current, adopt.report); !allowed {
			return v1.WeatherDelayActionResult{}
		}
		adopt.adopted = true
		startedAt, startedBy, startedByName = adopt.startedAt(now), adopt.startedBy(), adopt.startedBy()
		nextRevision = max(current.Revision, adopt.report.Revision) + 1
	}
	if err != nil {
		h.logWarn("weather delay start: failed to read the stored state; starting anyway", "error", err)
		current = store.WeatherDelayStateRecord{}
		if keeper, ok := h.deps.WeatherDelay.(*WeatherDelayStateKeeper); ok {
			current.Revision = keeper.LastRevision()
		}
		nextRevision = current.Revision + 1
	}

	// A failed write never stops the stops: the keeper holds the active
	// state in this process and the republish loop retries the write.
	rec := current
	var saveErr error
	var event, message string
	switch {
	case !current.Active:
		rec = store.WeatherDelayStateRecord{
			Active: true, Kind: desiredKind, StartedAt: startedAt, StartedBy: startedBy, StartedByName: startedByName,
			Revision: nextRevision,
		}
		saveErr = h.deps.WeatherDelay.SetWeatherDelayState(ctx, rec)
		if desiredKind == weatherdelay.KindCancelNight {
			event = "cancel_night_started"
		} else {
			event = "delay_started"
		}
	case current.Kind == desiredKind:
		if keeper, ok := h.deps.WeatherDelay.(*WeatherDelayStateKeeper); ok {
			saveErr = keeper.SaveUnsaved(ctx)
		}
	case desiredKind == weatherdelay.KindCancelNight:
		rec = current
		rec.Kind, rec.StartedBy, rec.StartedByName, rec.Revision = weatherdelay.KindCancelNight, startedBy, startedByName, nextRevision
		saveErr = h.deps.WeatherDelay.SetWeatherDelayState(ctx, rec)
		event = "changed_to_cancel_night"
	default:
		// desiredKind is delay while cancelNight is already active: the
		// cancellation stays set (decision 3); re-affirm it rather than
		// downgrade it.
		if keeper, ok := h.deps.WeatherDelay.(*WeatherDelayStateKeeper); ok {
			saveErr = keeper.SaveUnsaved(ctx)
		}
		message = weatherDelayAlreadyCancelledMessage
	}
	if saveErr != nil {
		h.logWarn("weather delay start: failed to store the active state; holding it in this process and stopping everything anyway", "error", saveErr)
	}

	payload, _, _, _, err := resolveWeatherDelayConfig(ctx, h.deps.Config)
	if err != nil {
		h.logWarn("weather delay start: failed to resolve show.weatherdelay config; proceeding with no alert plan", "error", err)
		payload = config.WeatherDelayDefaultPayload
	}
	plan, planErr := h.buildWeatherDelayPlan(ctx, payload.Alert)
	if planErr != nil {
		h.logWarn("weather delay start: failed to build the alert plan; publishing with an empty plan", "error", planErr)
	}

	h.publishWeatherDelayState(ctx, "start", rec, plan, now)

	planNodeIDs, err := h.weatherDelayPlanNodeIDs(ctx, payload.Alert.NodeIDs)
	if err != nil {
		h.logWarn("weather delay start: failed to resolve plan node ids; no node command could be dispatched", "error", err)
		planNodeIDs = nil
	}

	var (
		wg                                                                        sync.WaitGroup
		fppOutcomes, resolumeOutcomes, renderOutcomes, nodeOutcomes, gateOutcomes []v1.WeatherDelayTargetOutcome
	)
	gate := newStopReadGate()
	wg.Add(5)
	go func() {
		defer wg.Done()
		outcomes, _, _ := h.emergencyStopAllInstances(ctx, now, idempotencyKey, ac, clientAddr, gate)
		fppOutcomes = weatherDelayWireOutcomes(outcomes)
	}()
	go func() {
		defer wg.Done()
		resolumeOutcomes = weatherDelayWireOutcomes(h.emergencyStopAllResolumeInstances(ctx, now, gate))
	}()
	go func() {
		defer wg.Done()
		gate.wait()
		renderOutcomes = weatherDelayWireOutcomes(h.blackoutAllRenderSurfaces(ctx, now, idempotencyKey, issuerID, ac.result.Principal.Name, ac.result.Form, ac.result.CredentialID, clientAddr, gate))
	}()
	go func() {
		defer wg.Done()
		gate.wait()
		nodeOutcomes = h.weatherDelayDispatchToNodes(ctx, now, "weatherdelay.start", rec.Kind, idempotencyKey, plan, planNodeIDs, ac, clientAddr, true)
	}()
	// The gate close runs beside the node dispatch; the alert never waits on it.
	go func() {
		defer wg.Done()
		gateOutcomes = h.weatherDelayCloseGatesOnAllInstances(ctx, now, rec.Revision)
	}()

	// Plan nodes never get audio.node.silence: it would race their own
	// weatherdelay.start and could silence the alert.
	var silenceOutcomes []v1.WeatherDelayTargetOutcome
	wg.Add(1)
	go func() {
		defer wg.Done()
		gate.wait()
		silenceOutcomes = weatherDelayWireOutcomes(h.weatherDelaySilenceNonPlanNodes(ctx, now, idempotencyKey, planNodeIDs, ac, clientAddr))
	}()

	wg.Wait()

	targets := make([]v1.WeatherDelayTargetOutcome, 0, len(fppOutcomes)+len(resolumeOutcomes)+len(renderOutcomes)+len(nodeOutcomes)+len(silenceOutcomes)+len(gateOutcomes))
	targets = append(targets, fppOutcomes...)
	targets = append(targets, resolumeOutcomes...)
	targets = append(targets, renderOutcomes...)
	targets = append(targets, silenceOutcomes...)
	targets = append(targets, nodeOutcomes...)
	targets = append(targets, gateOutcomes...)

	result := v1.WeatherDelayActionResult{
		Kind: rec.Kind, IdempotencyKey: idempotencyKey, Active: true,
		StartedAt: formatTime(rec.StartedAt), StartedBy: rec.StartedBy, StartedByName: rec.StartedByName, Revision: rec.Revision,
		Targets: targets, Message: message,
	}
	auditParams := map[string]any{"targets": len(targets), "revision": rec.Revision, "kind": rec.Kind}
	if saveErr != nil {
		result.NotSaved, result.NotSavedMessage = true, weatherDelayNotSavedMessage
		auditParams["notSaved"], auditParams["notSavedMessage"] = true, weatherDelayNotSavedMessage
	}

	entry := identity.AuditEntry{
		Timestamp: now, PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
		Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: clientAddr,
		Action: auditAction, Target: rec.Kind, IdempotencyKey: idempotencyKey,
		Kind: identity.AuditOutcome, Params: auditParams,
	}
	eventSummary := "started"
	if adopt != nil {
		entry.Target, entry.Outcome, entry.OutcomeReason = adopt.nodeID, outcomeWordConfirmed, adopt.summary(current.Active)
		auditParams["nodeId"] = adopt.nodeID
		if !adopt.report.StartedAt.IsZero() {
			auditParams["nodeStartedAt"] = formatTime(adopt.report.StartedAt)
		}
		eventSummary = adopt.eventSummary(current.Active)
	}
	h.writeBestEffortAuditBounded(ctx, now, degradedAttributionReasonPostDispatch, entry)
	h.appendWeatherDelayChangedEvent(ctx, now, eventSummary)
	if event != "" {
		h.weatherDelayNotify(ctx, event, rec.Kind, true, rec.StartedAt, rec.StartedBy, now)
	}
	h.notifyStreamHub()

	if afterDispatch != nil {
		afterDispatch(rec, planNodeIDs)
	}
	return result
}

// handleWeatherDelayResume always takes full effect, even when the stored
// state is already not active: a node can be delayed without this
// coordinator knowing, and clears only on a newer revision or the resume
// operation, which goes to every node over MQTT only.
func (h *handlers) handleWeatherDelayResume(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	asked := h.nightStops().askStart()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(weatherDelayHandlerWriteDeadline()))
	ctx := context.WithoutCancel(r.Context())

	idempotencyKey, problem := decodeWeatherDelayActionRequestBody(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	ac := authFromContext(r.Context())
	clientAddr := h.clientAddr(r)

	// A resume answers an outstanding trigger question too: nothing starts
	// from it afterwards.
	h.weatherDelayDismissPendingDecisionOnResume(ctx, now, ac, clientAddr)

	current, err := h.deps.WeatherDelay.GetWeatherDelayState(ctx)
	if err != nil {
		h.writeInternalError(w, now, "get weather delay state", err)
		return
	}

	// The night session is rewound while the delay still holds the night
	// loop. Clearing a cancelled night never touches the night session.
	nightOutcome, message := "untouched: no weather delay was active", ""
	switch {
	case current.Active && current.Kind == weatherdelay.KindCancelNight:
		nightOutcome = "untouched: clearing a cancelled night does not restart or touch the night session"
	case current.Active:
		var stopped bool
		if nightOutcome, stopped = h.weatherDelayResumeNightSession(ctx, now, asked); stopped {
			message = weatherDelayResumeStoppedMessage
		}
	}

	clearedKind := current.Kind
	rec := store.WeatherDelayStateRecord{Active: false, Revision: current.Revision + 1}
	if err := h.deps.WeatherDelay.SetWeatherDelayState(ctx, rec); err != nil {
		h.writeInternalError(w, now, "set weather delay state", err)
		return
	}

	payload, _, _, _, err := resolveWeatherDelayConfig(ctx, h.deps.Config)
	if err != nil {
		h.logWarn("weather delay resume: failed to resolve show.weatherdelay config; proceeding with no alert plan", "error", err)
		payload = config.WeatherDelayDefaultPayload
	}
	plan, planErr := h.buildWeatherDelayPlan(ctx, payload.Alert)
	if planErr != nil {
		h.logWarn("weather delay resume: failed to build the alert plan; publishing with an empty plan", "error", planErr)
	}
	h.publishWeatherDelayState(ctx, "resume", rec, plan, now)

	nodeIDs := h.weatherDelayResumeNodeIDs(ctx, now, payload.Alert.NodeIDs)
	var (
		wg                         sync.WaitGroup
		nodeOutcomes, gateOutcomes []v1.WeatherDelayTargetOutcome
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		nodeOutcomes = h.weatherDelayDispatchToNodes(ctx, now, "weatherdelay.resume", "", idempotencyKey, mqttproto.WeatherDelayPlan{}, nodeIDs, ac, clientAddr, false)
	}()
	go func() {
		defer wg.Done()
		gateOutcomes = h.weatherDelayOpenGatesOnAllInstances(ctx, now, rec.Revision)
	}()
	wg.Wait()
	targets := make([]v1.WeatherDelayTargetOutcome, 0, len(nodeOutcomes)+len(gateOutcomes))
	targets = append(targets, nodeOutcomes...)
	targets = append(targets, gateOutcomes...)

	h.writeBestEffortAuditBounded(ctx, now, degradedAttributionReasonPostDispatch, identity.AuditEntry{
		Timestamp: now, PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
		Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: clientAddr,
		Action: identity.AuditActionShowWeatherDelayResume, Target: "resume", IdempotencyKey: idempotencyKey,
		Kind: identity.AuditOutcome, Params: map[string]any{"targets": len(targets), "revision": rec.Revision, "wasActive": current.Active, "nightSession": nightOutcome},
	})
	if message != "" {
		h.appendWeatherDelayEvent(ctx, now, message)
	} else {
		h.appendWeatherDelayChangedEvent(ctx, now, "resumed")
	}
	if current.Active {
		event := "resumed"
		if clearedKind == weatherdelay.KindCancelNight {
			event = "cleared"
		}
		h.weatherDelayNotify(ctx, event, clearedKind, false, current.StartedAt, current.StartedBy, now)
	}
	h.notifyStreamHub()

	jsonWrite(w, v1.WeatherDelayActionResponse{ServerTime: formatTime(now), Result: v1.WeatherDelayActionResult{
		Kind: "resume", IdempotencyKey: idempotencyKey, Active: false, Revision: rec.Revision,
		Targets: targets, Message: message,
	}})
}

// publishWeatherDelayState publishes rec retained, bounded by
// [weatherDelayRetainedPublishTimeout]; a failure is logged, never fatal.
func (h *handlers) publishWeatherDelayState(ctx context.Context, op string, rec store.WeatherDelayStateRecord, plan mqttproto.WeatherDelayPlan, now time.Time) {
	kind, startedAt, startedBy := "", time.Time{}, ""
	if rec.Active {
		kind, startedAt, startedBy = rec.Kind, rec.StartedAt, rec.StartedBy
	}
	msg, err := mqttproto.NewWeatherDelayMessage(rec.Active, kind, startedAt, startedBy, rec.Revision, plan, now)
	if err != nil {
		h.logWarn("weather delay "+op+": refusing to publish an invalid state message", "error", err)
		return
	}
	payloadBytes, err := mqttproto.EncodeWeatherDelayMessage(msg)
	if err != nil {
		h.logWarn("weather delay "+op+": failed to encode the state message", "error", err)
		return
	}
	pubCtx, cancel := context.WithTimeout(ctx, weatherDelayRetainedPublishTimeout)
	defer cancel()
	if err := h.deps.WeatherDelayPublisher.Publish(pubCtx, mqttproto.WeatherDelayTopic(), mqttproto.WeatherDelayDeliveryPolicy.QoS, mqttproto.WeatherDelayDeliveryPolicy.Retain, payloadBytes); err != nil {
		h.logWarn("weather delay "+op+": failed to publish the retained state", "error", err)
	}
}

// weatherDelayResumeNodeIDs is every node that could hold a delay: the
// plan's nodes, every declared audio node, and every node in inventory.
func (h *handlers) weatherDelayResumeNodeIDs(ctx context.Context, now time.Time, configured []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ids ...string) {
		for _, id := range ids {
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	add(configured...)
	if declared, err := h.declaredAudioNodeIDs(ctx); err != nil {
		h.logWarn("weather delay resume: failed to list declared audio.node ids", "error", err)
	} else {
		add(declared...)
	}
	if views, err := h.deps.Nodes.Snapshot(ctx, now); err != nil {
		h.logWarn("weather delay resume: failed to list inventory nodes", "error", err)
	} else {
		for _, v := range views {
			add(v.NodeID)
		}
	}
	return out
}

// weatherDelayInterruptedCycleReason is recorded when a delay stopped a
// live show; resume starts that show again from the top as a new cycle.
const weatherDelayInterruptedCycleReason = "A weather delay stopped the show before its last sequence played. The show starts again from the top when the delay ends."

const weatherDelayResumeStoppedMessage = "The weather delay ended, but Stop was pressed, so no show was started. Check the night's state, then start or resume the show if it is still wanted."

// weatherDelayResumeNightSession returns an active night session to where
// it should be after a delay: a show that was live or about to start goes
// back to the start of its transition into the show, as start-night enters
// it; preshow and resting restart their resting playlist from the top.
// Other states and degraded sessions are left alone. asked is the resume's number:
// a stop pressed after it leaves the session and its hold as they are, and stopped is true.
func (h *handlers) weatherDelayResumeNightSession(ctx context.Context, now time.Time, asked int64) (result string, stopped bool) {
	var (
		closeCycle   int64
		closeCycleID string
	)
	err := h.nightSessionInTx(ctx, func(ctx context.Context, tx *store.Tx, withEvents bool) error {
		closeCycle, closeCycleID, stopped = 0, "", false
		cur, ok, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return err
		}
		if !ok {
			result = "none"
			return nil
		}
		if stopped = h.nightStops().stoppedSince(asked); stopped {
			result = "untouched: a stop was pressed after this resume"
			return nil
		}
		// One resume clears a stop hold the delay superseded (ADR-054).
		held := cur.StopHold != nil
		if cur.Degraded {
			result = "untouched: session " + cur.ID + " is degraded"
			return h.clearStopHoldOnly(ctx, tx, cur, held, now, withEvents)
		}
		next := cur
		next.StopHold = nil
		switch cur.State {
		case nightStateLive, nightStateTransitionToShow:
			payload, err := h.getPinnedNightSessionPayloadTx(ctx, tx, cur)
			if err != nil {
				return err
			}
			if cur.State == nightStateLive {
				closeCycle, closeCycleID = cur.Cycle, cur.ID
			}
			boundaryE := now.Add(time.Duration(nightEnterShowLeadMs(payload.EnterShow.Cues)) * time.Millisecond)
			lastTick := now
			next.State = nightStateTransitionToShow
			next.ArmedShowID = uuid.NewString()
			next.ShowCommitted = false
			next.Cycle = cur.Cycle + 1
			next.ContentAnchorJSON = ""
			next.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick,
				Reason: fmt.Sprintf("The show starts again from the top after a weather delay, expected at %s.", boundaryE.Format(time.RFC3339))})
		case nightStatePreshow, nightStateRestingIntershow:
			next.ContentAnchorJSON = ""
			next.BoundaryJSON = ""
		default:
			result = "untouched: session " + cur.ID + " is " + cur.State
			return h.clearStopHoldOnly(ctx, tx, cur, held, now, withEvents)
		}
		next.StateEnteredAt = now
		result = "session " + cur.ID + " moved from " + cur.State + " to " + next.State
		return h.nightUpdateSessionTx(ctx, tx, next, now, withEvents)
	})
	if err != nil {
		h.logWarn("weather delay resume: failed to return the night session to its show transition", "error", err)
		return "failed: " + err.Error(), stopped
	}
	if !stopped {
		h.nightStops().started(asked)
	}
	if closeCycleID != "" {
		if err := h.deps.NightSessions.CloseNightCycleOutcome(ctx, closeCycleID, closeCycle, now, store.NightCycleOutcomeInterrupted, weatherDelayInterruptedCycleReason); err != nil && err != store.ErrNightCycleOutcomeNotFound {
			h.logWarn("weather delay resume: failed to close the interrupted night cycle outcome", "sessionId", closeCycleID, "cycle", closeCycle, "error", err)
		}
	}
	return result, stopped
}

func (h *handlers) clearStopHoldOnly(ctx context.Context, tx *store.Tx, cur store.NightSessionRecord, held bool, now time.Time, withEvents bool) error {
	if !held {
		return nil
	}
	cur.StopHold = nil
	return h.nightUpdateSessionTx(ctx, tx, cur, now, withEvents)
}

// buildWeatherDelayPlan resolves show.weatherdelay's alert config into the
// wire plan every retained state message carries.
func (h *handlers) buildWeatherDelayPlan(ctx context.Context, alert config.WeatherDelayAlertPayload) (mqttproto.WeatherDelayPlan, error) {
	plan := mqttproto.WeatherDelayPlan{RepeatCount: alert.RepeatCount, NodeIDs: alert.NodeIDs}
	if alert.DelayAssetID != "" {
		ref, err := h.weatherDelayAssetRef(ctx, alert.DelayAssetID)
		if err != nil {
			return plan, err
		}
		plan.Delay = ref
	}
	if alert.CancelNightAssetID != "" {
		ref, err := h.weatherDelayAssetRef(ctx, alert.CancelNightAssetID)
		if err != nil {
			return plan, err
		}
		plan.CancelNight = ref
	}
	return plan, nil
}

func (h *handlers) weatherDelayAssetRef(ctx context.Context, assetID string) (*mqttproto.WeatherDelayAlertAssetRef, error) {
	rec, err := h.deps.Assets.GetAsset(ctx, assetID)
	if err != nil {
		return nil, fmt.Errorf("get asset %q: %w", assetID, err)
	}
	return &mqttproto.WeatherDelayAlertAssetRef{AssetID: rec.ID, ContentHash: rec.ContentHash, Filename: rec.RuntimeFilename}, nil
}

// weatherDelaySilenceNonPlanNodes dispatches audio.node.silence to every
// declared audio.node OUTSIDE planNodeIDs, concurrently, mirroring
// [handlers.emergencyStopAllAudioNodes]'s identical dispatch shape one
// file over, narrowed to the complement of the plan.
func (h *handlers) weatherDelaySilenceNonPlanNodes(ctx context.Context, now time.Time, idempotencyKey string, planNodeIDs []string, ac authContext, clientAddr string) []v1.EmergencyStopInstanceOutcome {
	all, err := h.declaredAudioNodeIDs(ctx)
	if err != nil {
		h.logWarn("weather delay start: failed to list declared audio.node ids; no silence could be dispatched to non-plan nodes", "error", err)
		return []v1.EmergencyStopInstanceOutcome{{
			InstanceID: emergencyStopNodeListUnavailableID, TargetKind: v1.EmergencyStopTargetKindNode,
			Outcome: "failed", OutcomeReason: fmt.Sprintf("could not list declared audio.node ids: %v", err),
		}}
	}
	inPlan := make(map[string]bool, len(planNodeIDs))
	for _, id := range planNodeIDs {
		inPlan[id] = true
	}
	var nonPlan []string
	for _, id := range all {
		if !inPlan[id] {
			nonPlan = append(nonPlan, id)
		}
	}
	if len(nonPlan) == 0 {
		return []v1.EmergencyStopInstanceOutcome{}
	}

	out := make([]v1.EmergencyStopInstanceOutcome, len(nonPlan))
	var wg sync.WaitGroup
	for i, nodeID := range nonPlan {
		wg.Add(1)
		go func(i int, nodeID string) {
			defer wg.Done()
			result, problem, err := h.executeAudioNodeSilenceDispatch(ctx, now, AudioNodeSilenceDispatchInput{
				NodeID: nodeID, IdempotencyKey: emergencyStopNodeIdempotencyKey(idempotencyKey, nodeID),
				IssuerID: ac.result.Principal.ID, IssuerName: ac.result.Principal.Name,
				IssuerForm: ac.result.Form, IssuerCredentialID: ac.result.CredentialID, ClientAddr: clientAddr,
			})
			switch {
			case err != nil:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: nodeID, TargetKind: v1.EmergencyStopTargetKindNode, Outcome: "failed", OutcomeReason: "This silence could not be sent. Try again."}
			case problem != nil:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: nodeID, TargetKind: v1.EmergencyStopTargetKindNode, Outcome: "refused", OutcomeReason: problem.Detail}
			default:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: nodeID, TargetKind: v1.EmergencyStopTargetKindNode, Outcome: result.Outcome, OutcomeReason: result.Reason, DispatchedAt: nonEmptyStrPtr(result.DispatchedAt), Replay: result.Replay}
			}
		}(i, nodeID)
	}
	wg.Wait()
	return out
}

// weatherDelayDispatchToNodes dispatches action ("weatherdelay.start" or
// "weatherdelay.resume") to every id in nodeIDs, CONCURRENTLY, over MQTT
// and, for start only, per ADR-053 decision 9, the direct signed HTTP
// path in parallel with it, never as a fallback. A node reached by either
// path counts as reached.
func (h *handlers) weatherDelayDispatchToNodes(ctx context.Context, now time.Time, action, kind, idempotencyKey string, plan mqttproto.WeatherDelayPlan, nodeIDs []string, ac authContext, clientAddr string, allowHTTP bool) []v1.WeatherDelayTargetOutcome {
	if len(nodeIDs) == 0 {
		return []v1.WeatherDelayTargetOutcome{}
	}
	out := make([]v1.WeatherDelayTargetOutcome, len(nodeIDs))
	var wg sync.WaitGroup
	for i, nodeID := range nodeIDs {
		wg.Add(1)
		go func(i int, nodeID string) {
			defer wg.Done()
			out[i] = h.dispatchWeatherDelayNodeCommand(ctx, now, action, kind, idempotencyKey, plan, nodeID, ac, clientAddr, allowHTTP)
		}(i, nodeID)
	}
	wg.Wait()
	return out
}

// dispatchWeatherDelayNodeCommand runs one node's own MQTT command and
// (when allowHTTP) direct signed HTTP request CONCURRENTLY with each
// other, so neither ever waits on the other's confirmation or timeout.
func (h *handlers) dispatchWeatherDelayNodeCommand(ctx context.Context, now time.Time, action, kind, idempotencyKey string, plan mqttproto.WeatherDelayPlan, nodeID string, ac authContext, clientAddr string, allowHTTP bool) v1.WeatherDelayTargetOutcome {
	var (
		mqttOK, httpOK                     bool
		mqttReason                         string
		mqttDispatchedAt                   *string
		mqttAlertPlaying, httpAlertPlaying bool
		mqttAlertReason, httpAlertReason   string
		httpAttempted                      bool
	)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		mqttOK, mqttReason, mqttDispatchedAt, mqttAlertPlaying, mqttAlertReason = h.weatherDelayMQTTNodeCommand(ctx, now, action, kind, idempotencyKey, plan, nodeID, ac, clientAddr)
	}()

	if allowHTTP {
		if addr, ok := h.deps.WeatherDelayNodeAddrs.InboundListener(nodeID); ok && addr != "" {
			httpAttempted = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				httpOK, httpAlertPlaying, httpAlertReason = h.weatherDelayHTTPNodeStart(ctx, kind, addr)
			}()
		}
	}
	wg.Wait()

	deliveredVia := "none"
	switch {
	case mqttOK && httpOK:
		deliveredVia = "both"
	case mqttOK:
		deliveredVia = "mqtt"
	case httpOK:
		deliveredVia = "http"
	}

	reached := mqttOK || httpOK
	outcome := "failed"
	reason := mqttReason
	if reached {
		outcome = "confirmed"
		reason = "reached via " + deliveredVia
	} else if !httpAttempted {
		reason = mqttReason + "; no reported inbound listener for the direct HTTP path"
	}

	// The MQTT result carries the node's own full detail, so it wins when
	// it has any. The direct-HTTP body answers only a short fixed sentence,
	// and is the fallback when MQTT reported nothing about the alert.
	alertPlaying, alertReason := httpAlertPlaying, httpAlertReason
	if mqttOK && (mqttAlertPlaying || mqttAlertReason != "") {
		alertPlaying, alertReason = mqttAlertPlaying, mqttAlertReason
	}

	return v1.WeatherDelayTargetOutcome{
		InstanceID: nodeID, TargetKind: v1.WeatherDelayTargetKindNodeCommand,
		Outcome: outcome, OutcomeReason: reason, DeliveredVia: deliveredVia, DispatchedAt: mqttDispatchedAt,
		AlertPlaying: alertPlaying, AlertReason: alertReason,
	}
}

// weatherDelayAlertOutcomeFromValue reads the alertPlaying/alertReason
// fields an agent's weatherdelay.start operation reports on read-back
// (internal/agent/weatherdelayops.go's OperationResult.Value, carried onto
// the wire as mqttproto.ResultEvidence.Value); a value with neither key
// (weatherdelay.resume's, which has no alert to report) or a nil evidence
// answers false, "".
func weatherDelayAlertOutcomeFromValue(value any) (playing bool, reason string) {
	m, ok := value.(map[string]any)
	if !ok {
		return false, ""
	}
	if v, ok := m["alertPlaying"].(bool); ok {
		playing = v
	}
	if v, ok := m["alertReason"].(string); ok {
		reason = v
	}
	return playing, reason
}

func (h *handlers) weatherDelayMQTTNodeCommand(ctx context.Context, now time.Time, action, kind, idempotencyKey string, plan mqttproto.WeatherDelayPlan, nodeID string, ac authContext, clientAddr string) (ok bool, reason string, dispatchedAt *string, alertPlaying bool, alertReason string) {
	commandID := uuid.NewString()
	params := map[string]any{}
	if kind != "" {
		params["kind"] = kind
	}
	// The plan travels in the command's own params too, not only on the
	// retained state topic, so a node that never received that retained
	// message still learns what to play.
	if action == "weatherdelay.start" {
		params["plan"] = plan
	}

	cmdTopic, err := mqttproto.CmdTopic(nodeID)
	if err != nil {
		return false, fmt.Sprintf("build cmd topic: %v", err), nil, false, ""
	}
	resultTopic, err := mqttproto.ResultTopic(nodeID, commandID)
	if err != nil {
		return false, fmt.Sprintf("build result topic: %v", err), nil, false, ""
	}
	payload := mqttproto.CmdPayload{
		CommandID: commandID, IdempotencyKey: idempotencyKey, Action: action,
		Target: mqttproto.CmdTarget{Kind: "node", ID: nodeID}, Params: params,
		Issuer:             mqttproto.CmdIssuer{PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name},
		ConfirmationMethod: "evidence",
	}
	env, err := mqttproto.NewCmdEnvelope(func() time.Time { return now }, nodeID, payload)
	if err != nil {
		return false, fmt.Sprintf("build cmd envelope: %v", err), nil, false, ""
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		return false, fmt.Sprintf("marshal cmd envelope: %v", err), nil, false, ""
	}

	dispatchedAtStr := formatTime(now)
	awaitCtx, cancel := context.WithTimeout(ctx, weatherDelayRetainedPublishTimeout+weatherDelayNodeCommandConfirmDeadline)
	defer cancel()
	msg, err := h.deps.WeatherDelayPublisher.AwaitResponse(awaitCtx, broker.ResponseRequest{
		PublishTopic: cmdTopic, PublishPayload: rawEnv,
		PublishQoS: mqttproto.CmdDeliveryPolicy.QoS, PublishRetain: mqttproto.CmdDeliveryPolicy.Retain,
		ResponseTopic: resultTopic, ResponseQoS: mqttproto.ResultDeliveryPolicy.QoS,
		Deadline: weatherDelayNodeCommandConfirmDeadline,
		Match: func(m broker.Message) bool {
			return audioResultCorrelates(m.Payload, nodeID, commandID, idempotencyKey, action)
		},
	})
	if err != nil {
		if errors.Is(err, broker.ErrResponseFailedBeforePublish) {
			return false, fmt.Sprintf("publish failed: %v", err), nil, false, ""
		}
		// The command WAS published, see [broker.ResponseRequest]'s doc
		// comment: AwaitResponse subscribes then publishes, so a deadline
		// exceeded past this point still means the command reached the
		// broker. That is enough to count this node as reached over MQTT:
		// the plan's ordinary confirmation path (this same result topic)
		// is separate best-effort evidence, not this outcome's own gate.
		return true, fmt.Sprintf("published, but no result was confirmed before the deadline: %v", err), &dispatchedAtStr, false, ""
	}
	env2, err := mqttproto.DecodeEnvelope(msg.Payload)
	if err != nil {
		return true, "published; result payload did not decode", &dispatchedAtStr, false, ""
	}
	res, err := mqttproto.DecodeResultPayload(env2)
	if err != nil {
		return true, "published; result payload did not decode", &dispatchedAtStr, false, ""
	}
	if res.Evidence != nil {
		alertPlaying, alertReason = weatherDelayAlertOutcomeFromValue(res.Evidence.Value)
	}
	return true, res.Reason, &dispatchedAtStr, alertPlaying, alertReason
}

// weatherDelayHTTPNodeStart POSTs a signed start directly to addr's
// showmesh/v1/weather-delay/start, in parallel with the MQTT path, never
// as its fallback (ADR-053 decision 8). false on any failure to sign,
// build, or send the request, or a non-2xx response, this path is
// evidence, not a requirement; MQTT alone can still deliver the start.
// alertPlaying/alertReason carry the node's own response body fields
// (handleWeatherDelayStart's own "alertPlaying"/"alertReason"), decoded
// best-effort: a response that fails to decode still counts the node
// reached, just with nothing to report about its alert.
func (h *handlers) weatherDelayHTTPNodeStart(ctx context.Context, kind, addr string) (ok bool, alertPlaying bool, alertReason string) {
	req := weatherdelay.StartRequest{Kind: kind, IssuedAt: h.now(), Nonce: uuid.NewString()}
	signed, err := weatherdelay.Sign(req, h.deps.WeatherDelaySigner)
	if err != nil {
		h.logWarn("weather delay start: failed to sign the direct-HTTP start request", "addr", addr, "error", err)
		return false, false, ""
	}
	body, err := json.Marshal(signed)
	if err != nil {
		h.logWarn("weather delay start: failed to encode the direct-HTTP start request", "addr", addr, "error", err)
		return false, false, ""
	}
	url := "http://" + addr + "/showmesh/v1/weather-delay/start"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		h.logWarn("weather delay start: failed to build the direct-HTTP start request", "addr", addr, "error", err)
		return false, false, ""
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := weatherDelayHTTPClient.Do(httpReq)
	if err != nil {
		h.logWarn("weather delay start: direct-HTTP start request failed", "addr", addr, "error", err)
		return false, false, ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		h.logWarn("weather delay start: direct-HTTP start request refused", "addr", addr, "status", resp.StatusCode)
		return false, false, ""
	}
	var decoded struct {
		AlertPlaying bool   `json:"alertPlaying"`
		AlertReason  string `json:"alertReason"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxWeatherDelayHTTPNodeStartResponseBytes)).Decode(&decoded); err != nil {
		h.logWarn("weather delay start: direct-HTTP start response did not decode; the node was still reached", "addr", addr, "error", err)
		return true, false, ""
	}
	return true, decoded.AlertPlaying, decoded.AlertReason
}

// weatherDelayWireOutcomes maps [v1.EmergencyStopInstanceOutcome] (this
// package's shared target-kind dispatch shape) onto
// [v1.WeatherDelayTargetOutcome], the wire shape weather delay's own
// endpoints answer with.
func weatherDelayWireOutcomes(in []v1.EmergencyStopInstanceOutcome) []v1.WeatherDelayTargetOutcome {
	out := make([]v1.WeatherDelayTargetOutcome, len(in))
	for i, o := range in {
		out[i] = v1.WeatherDelayTargetOutcome{
			InstanceID: o.InstanceID, TargetKind: o.TargetKind, Outcome: o.Outcome,
			OutcomeReason: o.OutcomeReason, DispatchedAt: o.DispatchedAt,
		}
	}
	return out
}

// appendWeatherDelayChangedEvent records [v1.EventKindWeatherDelayChanged]
// in the durable events table, best
// effort: a failure to append is logged and never turns a successful
// start/resume into an error.
func (h *handlers) appendWeatherDelayChangedEvent(ctx context.Context, now time.Time, summary string) {
	h.appendWeatherDelayEvent(ctx, now, "weather delay "+summary)
}

func (h *handlers) appendWeatherDelayEvent(ctx context.Context, now time.Time, summary string) {
	if h.deps.WeatherDelayEvents == nil {
		return
	}
	_, err := h.deps.WeatherDelayEvents.AppendEvent(ctx, store.EventRecord{
		Source:   "weather-delay",
		Resource: observation.ResourceRef{Kind: observation.ResourceCoordinator, ID: "weather-delay"},
		Category: v1.EventKindWeatherDelayChanged, Severity: "info",
		Summary: summary, OccurredAt: &now,
	})
	if err != nil {
		h.logWarn("weather delay: failed to append change-stream event", "error", err)
	}
}
