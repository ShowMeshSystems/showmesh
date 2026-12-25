package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/command"
)

// Three emergency-stop levels, each dispatching CONCURRENTLY, immediately,
// to four target kinds - stopPlaylist to every configured FPP instance,
// audio.node.silence to every declared audio.node, resolume.blackout to
// every configured Resolume instance, and render.surface.blackout to every
// declared render surface (ADR-053 decision 6; see
// [v1.EmergencyStopTargetKindFPP] and its siblings) - each with its own
// OPTIONAL, best-effort follow-up
// show.action list (show.emergencystop.go handles that configuration
// kind's own GET/PUT/revisions; this file is the four trigger routes).
// Every one of those three families lands in StopOutcomes carrying which
// kind of target it was: a failed blackout or a refusing node FAILS the
// operation exactly the way a failed FPP stop already did, instead of
// sitting unnoticed in the best-effort FollowUps array.
//
//   - stop            (level 1): the immediate stop, PLUS holding the
//     active night session so its loop starts nothing until resume-show
//     (ADR-054, nightEmergencyStopHold), plus its own follow-ups.
//   - stop-power-down (level 2): the immediate stop, PLUS forcing the
//     active night session's own existing graceful-shutdown sequence to
//     start now instead of deferring (see nightEmergencyPowerDown's own
//     doc comment), plus its own follow-ups.
//   - hard-stop       (level 3): the immediate stop, PLUS abandoning the
//     active night session straight to stopped with no wait (reusing
//     nightEndSessionDecide unchanged), plus its own follow-ups. Gated by
//     the arm/fire pair below. This is "the big red button," the one
//     level a retry or a redelivered command must never be able to fire
//     twice.
//
// A follow-up action's own failure is reported per-action and NEVER turns
// a successful stop into a reported failure (this build's own
// degrade-safely rule): [v1.EmergencyStopResult] carries StopOutcomes and
// FollowUps as two separate arrays with no combined boolean, and a
// caller's exit code is driven by StopOutcomes alone (cmd_emergency_stop.go).
//
// The deliberate-intent gate lives here, in the API, not the UI alone
// (standing rule: operator capabilities are API-first, showmeshctl at
// practical parity. A UI-only gate would let showmeshctl hard-stop the
// show with one command and no gate at all). It is a two-call arm/fire
// sequence: arm has no side effect on the show and is freely retryable;
// fire atomically consumes a single-use, short-lived, one-per-principal
// token before it dispatches anything, so neither an accidental retry nor
// a redelivered command can fire twice. showmeshctl exposes arm and fire
// as two distinct subcommands that are NEVER chained by one command.
// That IS the gate; see cmd_emergency_stop.go's own doc comment.

// scopeShowEmergencyStopInvoke exists only so api.go's route registration
// can take its address. See scopeActionInvoke's identical pattern.
var scopeShowEmergencyStopInvoke = identity.ScopeShowEmergencyStopInvoke

const maxEmergencyStopRequestBodyBytes = 1024

// maxEmergencyStopIdempotencyKeyLength bounds the ACCEPTED top-level
// idempotencyKey, strictly tighter than command.MaxIdempotencyKeyLength
// (200): every per-instance and per-action key derived below prefixes and
// suffixes this value ("emergencystop:"+key+":fpp:"+instanceID or
// ":action:"+actionID), roughly 22 bytes of fixed overhead before the
// instance or action id itself. A caller-supplied key long enough to push
// a derived key over 200 bytes must be refused here, at the boundary,
// rather than silently reported as a per-instance "refused" once dispatch
// already re-validates it. 64 leaves well over 100 bytes of margin for
// the longest realistic instance or action id; showmeshctl's own 36-byte
// UUID fits with room to spare.
const maxEmergencyStopIdempotencyKeyLength = 64

// emergencyStopInstanceListUnavailableID is the synthetic instanceId used
// for the ONE outcome entry [handlers.emergencyStopAllInstances] returns
// when the configured FPP instance list itself could not be read: never a
// real instance id, and never mistaken for one. emergencyStopNodeListUnavailableID
// and emergencyStopResolumeListUnavailableID are its siblings for the
// other two target kinds, the identical "a read failure is one synthetic
// failed entry, never a silently empty result" rule applied to each.
const (
	emergencyStopInstanceListUnavailableID = "(fpp-instance-list)"
	emergencyStopNodeListUnavailableID     = "(audio-node-list)"
	emergencyStopResolumeListUnavailableID = "(resolume-instance-list)"
)

// The three level names on the wire, in URL paths, and in this build's own
// three minted audit action strings, deliberately the SAME spelling in
// all three places (config/emergencystop.go's own doc comment states the
// identical reason for its JSON field names).
const (
	emergencyStopLevelStop          = "stop"
	emergencyStopLevelStopPowerDown = "stop-power-down"
	emergencyStopLevelHardStop      = "hard-stop"
)

// The three minted audit action strings (docs/build/IDENTIFIER-REGISTER.md),
// this build's own register update.
const (
	auditActionEmergencyStop          = "show.emergencystop.stop"
	auditActionEmergencyStopPowerDown = "show.emergencystop.stop_power_down"
	auditActionEmergencyStopHardStop  = "show.emergencystop.hard_stop"
)

// ProblemTypeEmergencyStopHardStopNotArmed is fire's own refusal when the
// caller presents no valid, unexpired, unconsumed arm token: never armed,
// the wrong token, or the token expired. Distinct from [ProblemTypeConflict]
// (both are 409s) because the remedy differs: arm again and fire promptly,
// vs. someone else already consumed THIS token and the operator should
// check whether the hard stop already happened before retrying blindly.
// cmd/showmeshctl/problem.go's own exitCodeForProblem maps this type to
// exitActionRefused, on the Night* problem types' own precedent one
// section above it (orchestrator ruling: "a refused arm is an action
// refusal"). The compare-and-swap race case below reuses the ordinary,
// already-wired [ProblemTypeConflict] -> exitConflict path and mints
// nothing new for it.
const ProblemTypeEmergencyStopHardStopNotArmed = problemBaseURI + "emergency-stop-hard-stop-not-armed"

func emergencyStopHardStopNotArmedProblem(detail string) v1.Problem {
	return v1.Problem{
		Type:   ProblemTypeEmergencyStopHardStopNotArmed,
		Title:  "Hard stop is not armed",
		Status: http.StatusConflict,
		Detail: detail,
	}
}

// --- the arm/fire token store ---

// emergencyStopArmTTL bounds how long an armed token stays fireable.
// Eric's own example ("2x presses within 5 seconds or something") was
// explicitly offered as an example, not a specification, and is a UI
// presentation choice layered on top of this server-side limit, which does
// not have to match it: the UI is free to require its own faster
// double-press within this window. 10s is chosen as workable for two
// separate showmeshctl invocations typed by hand, which a UI's own faster
// requirement does not have to use up.
const emergencyStopArmTTL = 10 * time.Second

// emergencyStopArmEntry is one principal's own current arm token.
type emergencyStopArmEntry struct {
	token     string
	expiresAt time.Time
	consumed  bool
}

// emergencyStopArmStore holds AT MOST ONE live token per principal:
// arming again before a principal's own previous token is consumed or
// expired invalidates that previous token immediately (orchestrator
// ruling, endorsed hardening). Arming is evidence of a RECENT deliberate
// act; several live tokens per principal would let a caller fire on an
// act that is no longer recent, defeating the gate while every individual
// check still passes. In-memory and unpersisted, deliberately: a
// coordinator restart invalidating every outstanding arm is the CORRECT
// behavior for a token whose entire purpose is proving recent intent, not
// a durability gap to fix.
type emergencyStopArmStore struct {
	mu      sync.Mutex
	entries map[string]*emergencyStopArmEntry // keyed by principal ID
}

func newEmergencyStopArmStore() *emergencyStopArmStore {
	return &emergencyStopArmStore{entries: make(map[string]*emergencyStopArmEntry)}
}

// arm mints a fresh single-use token for principalID, discarding any
// previous live token for that principal.
func (s *emergencyStopArmStore) arm(principalID string, now time.Time) (token string, expiresAt time.Time, err error) {
	token = uuid.NewString()
	expiresAt = now.Add(emergencyStopArmTTL)
	s.mu.Lock()
	s.entries[principalID] = &emergencyStopArmEntry{token: token, expiresAt: expiresAt}
	s.mu.Unlock()
	return token, expiresAt, nil
}

// emergencyStopArmConsumeResult is consume's own closed outcome, so its
// caller never has to infer "which kind of refusal" from a generic error.
type emergencyStopArmConsumeResult int

const (
	emergencyStopArmConsumeOK emergencyStopArmConsumeResult = iota
	emergencyStopArmConsumeNotArmed
	emergencyStopArmConsumeAlreadyConsumed
)

// consume atomically checks and, only on success, marks principalID's own
// current token consumed, a single mutex-guarded compare-and-set, so two
// concurrent fire calls presenting the identical token can never both
// succeed: the second always observes consumed==true already. A caller
// that armed, let the token expire, and presents it anyway gets
// emergencyStopArmConsumeNotArmed, the same as never having armed at all.
// The two are indistinguishable on purpose, since the remedy ("arm again")
// is identical either way.
func (s *emergencyStopArmStore) consume(principalID, token string, now time.Time) emergencyStopArmConsumeResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[principalID]
	if !ok || e.token != token || token == "" {
		return emergencyStopArmConsumeNotArmed
	}
	if e.consumed {
		return emergencyStopArmConsumeAlreadyConsumed
	}
	if !now.Before(e.expiresAt) {
		return emergencyStopArmConsumeNotArmed
	}
	e.consumed = true
	return emergencyStopArmConsumeOK
}

// --- request/idempotency-key plumbing shared by all four routes ---

func decodeEmergencyStopIdempotencyKeyBody(r *http.Request, maxBytes int64) (idempotencyKey string, problem *v1.Problem) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		p := invalidParameterProblem(fmt.Sprintf("reading request body: %v", err))
		return "", &p
	}
	if int64(len(body)) > maxBytes {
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
		if k != "idempotencyKey" && k != "armToken" {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		p := invalidParameterProblem(fmt.Sprintf("request body contains unrecognized key(s): %v", unknown))
		return "", &p
	}
	if raw, ok := top["idempotencyKey"]; ok {
		_ = json.Unmarshal(raw, &idempotencyKey)
	}
	if err := emergencyStopValidateIdempotencyKey(idempotencyKey); err != nil {
		p := invalidParameterProblem("idempotencyKey: " + err.Error())
		return "", &p
	}
	return idempotencyKey, nil
}

// emergencyStopValidateIdempotencyKey applies command.ValidateIdempotencyKey
// first (the general contract every write in this API shares), then this
// endpoint's own tighter [maxEmergencyStopIdempotencyKeyLength] bound, so
// every derived per-instance/per-action key built from it stays within
// dispatchFPPCommand's/dispatchActionTarget's own 200-byte limit.
func emergencyStopValidateIdempotencyKey(idempotencyKey string) error {
	if err := command.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return err
	}
	if len(idempotencyKey) > maxEmergencyStopIdempotencyKeyLength {
		return fmt.Errorf("got %d bytes, want at most %d for this endpoint", len(idempotencyKey), maxEmergencyStopIdempotencyKeyLength)
	}
	return nil
}

// --- dispatching the immediate stop across every configured FPP instance ---

// emergencyStopAllInstances dispatches [fppActionStopPlaylist] to every
// configured FPP instance CONCURRENTLY, and reports in auditLost a stop whose audit
// entry was not saved. An emergency stop must not let
// instance N+1's dispatch wait on instance N's own confirm deadline, which
// existing per-command dispatch can take tens of seconds to reach.
// idempotencyKey derives a stable, deterministic per-instance idempotency
// key so a retried emergency-stop request (the SAME top-level
// idempotencyKey) reproduces the SAME per-instance key and hits
// dispatchFPPCommand's own existing replay handling instead of dispatching
// a second stop, the identical protection a broker redelivery gets for
// free from the SAME mechanism.
//
// noInstancesConfigured is the ONLY honest source of "nothing to stop [on
// FPP]": a failure to READ the configured instance list is a different
// fact from a confirmed empty list, and the two must never be
// wire-identical. A read failure returns ONE synthetic "failed" outcome
// entry instead (never a nil or empty slice), so the returned slice is
// empty if and only if noInstancesConfigured is true - satisfying
// [v1.EmergencyStopResult]'s own required, never-null stopOutcomes array
// either way. This method's own return value covers ONLY the fpp target
// kind; [handlers.emergencyStopAllAudioNodes] and
// [handlers.emergencyStopAllResolumeInstances] are its siblings for the
// other two, combined into one StopOutcomes array by
// [handlers.emergencyStopDispatchAllTargets].
func (h *handlers) emergencyStopAllInstances(ctx context.Context, now time.Time, idempotencyKey string, ac authContext, clientAddr string, gate *stopReadGate) (outcomes []v1.EmergencyStopInstanceOutcome, noInstancesConfigured, auditLost bool) {
	defer gate.fppListed()
	endpoints, err := currentFPPEndpoints(ctx, h.deps.FPP)
	if err != nil {
		h.logWarn("emergency stop: failed to list configured FPP instances; no stop could be dispatched", "error", err)
		return []v1.EmergencyStopInstanceOutcome{{
			InstanceID:    emergencyStopInstanceListUnavailableID,
			TargetKind:    v1.EmergencyStopTargetKindFPP,
			Outcome:       "failed",
			OutcomeReason: "FPP stop commands not sent: the FPP list could not be read. Stop each FPP manually.",
		}}, false, false
	}
	if len(endpoints) == 0 {
		return []v1.EmergencyStopInstanceOutcome{}, true, false
	}

	out := make([]v1.EmergencyStopInstanceOutcome, len(endpoints))
	var wg sync.WaitGroup
	var lost atomic.Bool
	for i, ep := range endpoints {
		wg.Add(1)
		readsDone, sendDone := gate.reader(), gate.sender()
		go func(i int, instanceID string) {
			defer wg.Done()
			defer readsDone()
			defer sendDone()
			outcome, problem, err := h.dispatchFPPCommand(ctx, now, FPPCommandInput{
				InstanceID:     instanceID,
				Action:         fppActionStopPlaylist,
				IdempotencyKey: emergencyStopInstanceIdempotencyKey(idempotencyKey, instanceID),
				Issuer: FPPCommandIssuer{
					PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
					Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: clientAddr,
				},
				NeverWithholdOnAuditFailure: true,
				readsDone:                   readsDone,
				beforeWrites:                func() { sendDone(); gate.wait() },
			})
			switch {
			case err != nil:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: instanceID, TargetKind: v1.EmergencyStopTargetKindFPP, Outcome: "failed", OutcomeReason: "ShowMesh could not send the stop command. Stop this FPP manually."}
			case problem != nil:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: instanceID, TargetKind: v1.EmergencyStopTargetKindFPP, Outcome: "refused", OutcomeReason: problem.Detail}
			case outcome.DispatchFailed:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: instanceID, TargetKind: v1.EmergencyStopTargetKindFPP, Outcome: "failed", OutcomeReason: fmt.Sprintf("The stop never reached %s. Stop it by hand.", instanceID), DispatchedAt: formatTimePtr(outcome.DispatchedAt), Replay: outcome.Replay}
			default:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: instanceID, TargetKind: v1.EmergencyStopTargetKindFPP, Outcome: outcome.Outcome, OutcomeReason: outcome.OutcomeReason, DispatchedAt: formatTimePtr(outcome.DispatchedAt), Replay: outcome.Replay}
			}
			if outcome.AttributionDegraded {
				lost.Store(true)
			}
		}(i, ep.ID)
	}
	gate.fppListed()
	wg.Wait()
	return out, false, lost.Load()
}

func emergencyStopInstanceIdempotencyKey(idempotencyKey, instanceID string) string {
	return "emergencystop:" + idempotencyKey + ":fpp:" + instanceID
}

// --- dispatching audio.node.silence across every declared audio.node ---

// declaredAudioNodeIDs lists every "audio.node" config object's own id
// with an active revision - this coordinator's own record of which audio
// nodes are DECLARED, independent of whether any of them is currently
// online or even reachable (mirrors listAudioNodeSummaries' identical
// ListConfigObjects walk, audionode.go, narrowed to ids only: the
// emergency stop does not need each node's own payload, only which ids to
// dispatch audio.node.silence to).
func (h *handlers) declaredAudioNodeIDs(ctx context.Context) ([]string, error) {
	objs, err := h.deps.Config.ListConfigObjects(ctx, config.AudioNodeConfigKind)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(objs))
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		out = append(out, obj.ID)
	}
	return out, nil
}

// emergencyStopAllAudioNodes dispatches audio.node.silence
// (h.executeAudioNodeSilenceDispatch, the SAME core dispatch
// POST /nodes/{nodeId}/audio/silence uses - audionodesilence.go) to every
// declared audio.node CONCURRENTLY, mirroring
// [handlers.emergencyStopAllInstances]'s identical "one target must never
// wait on another" reasoning and its identical read-failure-vs-genuinely-
// empty distinction (a list-read failure is ONE synthetic "failed" entry,
// never a silently empty result). audio.node.silence is exempt from
// ADR-024 decision 11's safety class (audiodispatch.go's
// audioSafetyExemptActions) and carries no wire staleness deadline
// (executeAudioNodeSilenceDispatch's own doc comment) - this method adds
// no gate of its own on top of that.
func (h *handlers) emergencyStopAllAudioNodes(ctx context.Context, now time.Time, idempotencyKey string, ac authContext, clientAddr string, gate *stopReadGate) []v1.EmergencyStopInstanceOutcome {
	defer gate.nodesStarted()
	nodeIDs, err := h.declaredAudioNodeIDs(ctx)
	if err != nil {
		h.logWarn("emergency stop: failed to list declared audio.node ids; no silence could be dispatched", "error", err)
		return []v1.EmergencyStopInstanceOutcome{{
			InstanceID:    emergencyStopNodeListUnavailableID,
			TargetKind:    v1.EmergencyStopTargetKindNode,
			Outcome:       "failed",
			OutcomeReason: fmt.Sprintf("could not list declared audio.node ids, so no silence was sent to any of them: %v", err),
		}}
	}
	if len(nodeIDs) == 0 {
		return []v1.EmergencyStopInstanceOutcome{}
	}

	out := make([]v1.EmergencyStopInstanceOutcome, len(nodeIDs))
	var wg sync.WaitGroup
	for i, nodeID := range nodeIDs {
		wg.Add(1)
		ctx, sendDone := gate.target(ctx)
		go func(i int, nodeID string) {
			defer wg.Done()
			defer sendDone()
			result, problem, err := h.executeAudioNodeSilenceDispatch(ctx, now, AudioNodeSilenceDispatchInput{
				NodeID: nodeID, IdempotencyKey: emergencyStopNodeIdempotencyKey(idempotencyKey, nodeID),
				IssuerID: ac.result.Principal.ID, IssuerName: ac.result.Principal.Name,
				IssuerForm: ac.result.Form, IssuerCredentialID: ac.result.CredentialID, ClientAddr: clientAddr,
			})
			switch {
			case err != nil:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: nodeID, TargetKind: v1.EmergencyStopTargetKindNode, Outcome: "failed", OutcomeReason: "ShowMesh could not send the silence command. Silence this node manually."}
			case problem != nil:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: nodeID, TargetKind: v1.EmergencyStopTargetKindNode, Outcome: "refused", OutcomeReason: problem.Detail}
			default:
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: nodeID, TargetKind: v1.EmergencyStopTargetKindNode, Outcome: result.Outcome, OutcomeReason: result.Reason, DispatchedAt: nonEmptyStrPtr(result.DispatchedAt), Replay: result.Replay}
			}
		}(i, nodeID)
	}
	gate.nodesStarted()
	wg.Wait()
	return out
}

func emergencyStopNodeIdempotencyKey(idempotencyKey, nodeID string) string {
	return "emergencystop:" + idempotencyKey + ":node:" + nodeID
}

// --- dispatching resolume.blackout across every configured Resolume instance ---

// emergencyStopResolumeBlackoutAction is the wire action name
// [ResolumeActionDispatcher.Dispatch] and [resolumeActionAuditNames]
// ("blackout": "resolume.blackout") both already use - not a new name
// minted here, this endpoint's own copy of the existing literal so the
// dispatch call site below does not repeat it inline.
const emergencyStopResolumeBlackoutAction = "blackout"

// emergencyStopAllResolumeInstances dispatches "blackout"
// (h.deps.ResolumeActions.Dispatch, the SAME dispatch seam a configured
// follow-up action's own Resolume step already calls -
// dispatchActionTarget's config.ShowActionIntegrationResolume case,
// actioninvoke.go) to every configured Resolume instance CONCURRENTLY,
// mirroring [handlers.emergencyStopAllInstances]'s identical
// read-failure-vs-genuinely-empty distinction. blackout is exempt from
// ADR-024 decision 11's safety class (resolumeaction_interfaces.go) - this
// method adds no gate of its own on top of that, and - like the follow-up
// path it mirrors - dispatches directly through the interface method
// rather than through POST /resolume/actions' own idempotency-keyed
// command-row bookkeeping, which that HTTP surface owns and this
// installation-wide stop does not need: blackout is naturally idempotent
// (disconnecting every already-disconnected layer again is a no-op).
// Dispatch bounds itself (resolume.ActionDispatcher's own internal
// baseline/write/confirm phase budgets), so this method adds no deadline
// of its own on top of that either.
func (h *handlers) emergencyStopAllResolumeInstances(ctx context.Context, now time.Time, gate *stopReadGate) []v1.EmergencyStopInstanceOutcome {
	defer gate.resolumeStarted()
	instanceIDs, err := currentResolumeInstanceIDs(ctx, h.deps.Resolume)
	gate.resolumeListed()
	if err != nil {
		h.logWarn("emergency stop: failed to list configured Resolume instances; no blackout could be dispatched", "error", err)
		return []v1.EmergencyStopInstanceOutcome{{
			InstanceID:    emergencyStopResolumeListUnavailableID,
			TargetKind:    v1.EmergencyStopTargetKindResolume,
			Outcome:       "failed",
			OutcomeReason: fmt.Sprintf("could not list configured Resolume instances, so no blackout was sent to any of them: %v", err),
		}}
	}
	if len(instanceIDs) == 0 {
		return []v1.EmergencyStopInstanceOutcome{}
	}

	out := make([]v1.EmergencyStopInstanceOutcome, len(instanceIDs))
	var wg sync.WaitGroup
	for i, instanceID := range instanceIDs {
		wg.Add(1)
		ctx, sendDone := gate.target(ctx)
		go func(i int, instanceID string) {
			defer wg.Done()
			defer sendDone()
			result, err := h.deps.ResolumeActions.Dispatch(ctx, emergencyStopResolumeBlackoutAction, map[string]any{}, now)
			if err != nil {
				out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: instanceID, TargetKind: v1.EmergencyStopTargetKindResolume, Outcome: "failed", OutcomeReason: "ShowMesh could not send the blackout command. Black out Resolume manually."}
				return
			}
			out[i] = v1.EmergencyStopInstanceOutcome{InstanceID: instanceID, TargetKind: v1.EmergencyStopTargetKindResolume, Outcome: mapResolumeOutcomeWord(result.Outcome), OutcomeReason: result.Reason, DispatchedAt: formatTimePtr(result.DispatchedAt)}
		}(i, instanceID)
	}
	gate.resolumeStarted()
	wg.Wait()
	return out
}

// --- combining every target kind's own outcomes into one StopOutcomes array ---

// emergencyStopDispatchAllTargets runs every target kind's own dispatch
// (emergencyStopAllInstances, emergencyStopAllAudioNodes,
// emergencyStopAllResolumeInstances) CONCURRENTLY WITH EACH OTHER, not
// merely internally concurrent within its own kind: one slow or wedged
// target of any kind must never delay another kind's own dispatch. The
// three returned slices are concatenated into one StopOutcomes array in a
// fixed fpp/node/resolume order, for a deterministic response shape - the
// dispatch itself has already completed by the time this order is
// applied, so it affects nothing but readability.
func (h *handlers) emergencyStopDispatchAllTargets(ctx context.Context, now time.Time, idempotencyKey string, ac authContext, clientAddr string, step *nightStopStep) (outcomes []v1.EmergencyStopInstanceOutcome, noInstancesConfigured, auditLost bool) {
	// Raised again after the night step, so a cue that started during it is held too.
	h.nightStops().count.Add(1)
	var fppOutcomes, nodeOutcomes, resolumeOutcomes, renderOutcomes []v1.EmergencyStopInstanceOutcome
	gate := newStopReadGate()
	go func() {
		gate.waitSent()
		step.stopsSent(ctx)
	}()
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		fppOutcomes, noInstancesConfigured, auditLost = h.emergencyStopAllInstances(ctx, now, idempotencyKey, ac, clientAddr, gate)
	}()
	go func() {
		defer wg.Done()
		gate.wait()
		nodeOutcomes = h.emergencyStopAllAudioNodes(ctx, now, idempotencyKey, ac, clientAddr, gate)
	}()
	go func() {
		defer wg.Done()
		resolumeOutcomes = h.emergencyStopAllResolumeInstances(ctx, now, gate)
	}()
	go func() {
		defer wg.Done()
		gate.wait()
		renderOutcomes = h.blackoutAllRenderSurfaces(ctx, now, idempotencyKey, ac.result.Principal.ID, ac.result.Principal.Name, ac.result.Form, ac.result.CredentialID, clientAddr, gate)
	}()
	wg.Wait()

	outcomes = make([]v1.EmergencyStopInstanceOutcome, 0, len(fppOutcomes)+len(nodeOutcomes)+len(resolumeOutcomes)+len(renderOutcomes))
	outcomes = append(outcomes, fppOutcomes...)
	outcomes = append(outcomes, nodeOutcomes...)
	outcomes = append(outcomes, resolumeOutcomes...)
	outcomes = append(outcomes, renderOutcomes...)
	return outcomes, noInstancesConfigured, auditLost
}

// --- dispatching one level's own optional, best-effort follow-up actions ---

// emergencyStopRunFollowUps invokes each configured show.action id, IN
// ORDER, best-effort: one action's own failure is recorded and dispatch
// continues to the next rather than aborting the list, and no failure
// here is ever allowed to change what emergencyStopAllInstances already
// reported. cmdID is derived the same deterministic way the per-instance
// stop's own idempotency key is, so a retried top-level request reproduces
// the same per-action dispatch identity instead of re-firing it. See
// [handlers.dispatchActionTarget]'s own use of cmdID to derive its child
// dispatch's idempotency key.
func (h *handlers) emergencyStopRunFollowUps(ctx context.Context, idempotencyKey string, actionIDs []string, ac authContext, clientAddr string) []v1.EmergencyStopFollowUpResult {
	out := make([]v1.EmergencyStopFollowUpResult, 0, len(actionIDs))
	for _, actionID := range actionIDs {
		out = append(out, h.emergencyStopRunOneFollowUp(ctx, idempotencyKey, actionID, ac, clientAddr))
	}
	return out
}

func (h *handlers) emergencyStopRunOneFollowUp(ctx context.Context, idempotencyKey, actionID string, ac authContext, clientAddr string) v1.EmergencyStopFollowUpResult {
	rev, _, problem, err := h.getActiveShowConfigRevision(ctx, config.ShowActionConfigKind, actionID)
	if err != nil {
		h.logWarn("emergency stop: failed to resolve follow-up action", "actionId", actionID, "error", err)
		return v1.EmergencyStopFollowUpResult{ActionID: actionID, OutcomeReason: "ShowMesh could not run the follow-up action. Run it manually."}
	}
	if problem != nil {
		return v1.EmergencyStopFollowUpResult{ActionID: actionID, OutcomeReason: "this follow-up action no longer exists: " + problem.Detail}
	}
	payload, err := decodeShowActionPayloadForRead(rev.PayloadJSON)
	if err != nil {
		h.logWarn("emergency stop: failed to decode follow-up action payload", "actionId", actionID, "error", err)
		return v1.EmergencyStopFollowUpResult{ActionID: actionID, OutcomeReason: "this follow-up action's stored configuration could not be decoded"}
	}

	auditExempt := payload.SafetyClass != config.ShowSafetyClassNone
	cmdID := emergencyStopFollowUpCommandID(idempotencyKey, actionID)
	outcome, _, outcomeReason, _, _ := h.dispatchActionTarget(ctx, payload, cmdID, strconv.FormatInt(rev.Revision, 10), rev.Revision, ac, clientAddr, auditExempt)
	return v1.EmergencyStopFollowUpResult{ActionID: actionID, Label: payload.Label, Outcome: outcome, OutcomeReason: outcomeReason}
}

func emergencyStopFollowUpCommandID(idempotencyKey, actionID string) string {
	return "emergencystop:" + idempotencyKey + ":action:" + actionID
}

// --- the night-session side effects levels 2 and 3 force (level 1's hold
// is nightEmergencyStopHold, nightstophold.go) ---

// nightEmergencyPowerDown is level stop-power-down's own "standard
// graceful shutdown" component: RESTING-MODE.md's own words ("Only an
// explicitly configured and invoked emergency/force operation may
// interrupt playback or remove power immediately") are why this forces
// the SAME power-down-presentation apply step every ordinary
// power-down-presentation command already runs, immediately, bypassing
// both the ordinary live-show deferral (applyNightShutdownEffect's own
// force parameter) and interlock evaluation entirely, mirroring
// end-session's own existing precedent, "never deferred, never
// interlocked", for an operator's own explicit emergency command. Reuses
// nightCommandPowerDownPresentation as its own audit command name (no new
// audit action minted for this side effect: it IS a power-down-
// presentation, just forced rather than ordinarily scheduled), so it
// appears in the audit log as "night.power-down-presentation" exactly
// like an operator calling that command directly would.
//
// Returns present=false when no night session is active: a real, valid,
// non-degraded outcome, not a failure to report. THIS COMPONENT NEVER
// ABORTS THE STOP: a store read failure, a transaction failure, or an
// unexpected internal refusal is logged and folded into the returned
// outcome's own Error field rather than propagated as an error this
// method's caller would have to decide whether to abort on. The stop
// itself does not need this component to have succeeded.
//
// release is true only for an operator's own request for power down; see
// [nightPowerDownKeepParked].
//
// After its last stop, sequence send and follow-up, the caller saves the returned
// history with saveEmergencyStopHistory.
func (h *handlers) nightEmergencyPowerDown(ctx context.Context, now time.Time, issuer identity.AuditEntry, release bool) (v1.EmergencyStopNightSessionOutcome, nightStopHistory) {
	current, hasCurrent, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		h.logWarn("emergency stop: could not read the current night session; the stop still proceeded", "error", err)
		return v1.EmergencyStopNightSessionOutcome{Error: nightStopUnsavedError}, nightStopHistory{}
	}
	if !hasCurrent {
		return v1.EmergencyStopNightSessionOutcome{Present: false}, nightStopHistory{}
	}

	// A power down this call leaves alone keeps the night's own sequences.
	if !release && current.Degraded && nightPowerDownWaiting(current) {
		h.logInfo("night power down left waiting for an operator's own request", "sessionId", current.ID)
	} else if err := h.nightMarkEmergencySelection(ctx, now, current); err != nil {
		h.logWarn("emergency stop: could not mark the power down as forced by emergency stop", "sessionId", current.ID, "error", err)
	}
	before := current
	out, audit, problem, err := h.nightApplyExempt(ctx, now, nightCommandPowerDownPresentation, issuer, nightOmitEvents, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		if cur != nil {
			before = *cur
		}
		return h.nightPowerDownPresentationApplyWith(ctx, tx, cur, now, nil, nightShutdownForced, nightPowerDownFade, release)
	})
	if err != nil {
		h.logWarn("emergency stop: night session power-down step failed; the stop still proceeded", "sessionId", current.ID, "error", err)
		return v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: current.ID, Error: nightStopUnsavedError}, nightStopHistory{}
	}
	if problem != nil {
		// nightPowerDownPresentationApply is gate-free and never returns a
		// problem; a non-nil problem here would be this package's own
		// internal-contract violation, not a caller-facing refusal.
		h.logWarn("emergency stop: unexpected refusal forcing night session power-down; the stop still proceeded", "sessionId", current.ID, "detail", problem.Detail)
		return v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: current.ID, Error: nightStopUnsavedError}, nightStopHistory{}
	}
	return v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: current.ID, Outcome: out.outcome},
		nightStopHistory{audit: audit, events: nightChangeEvents(before, out.result, now), cycle: out.closeCycleOutcome}
}

// nightEmergencyEndSession is level hard-stop's own "no wait time" night-
// session component: reuses nightEndSessionDecide UNCHANGED. It is the
// existing operator-recovery action that "abandons the current session,
// reaches stopped, launches nothing", already never deferred and never
// interlocked (docs/build/IDENTIFIER-REGISTER.md: "end-session... is
// always the unconditional way to reach stopped"). It sets State directly
// to stopped with no wait for idle evidence, which is exactly hard-stop's
// own "no wait time" requirement, unlike stop-power-down, which still
// waits on the night loop's own fading-out tick and its fresh idle
// evidence (RESTING-MODE.md §4.6/§4.7). Mints no new audit action: this
// reuses nightCommandEndSession, appearing as "night.end-session".
// THIS COMPONENT NEVER ABORTS THE STOP, on the identical reasoning
// [handlers.nightEmergencyPowerDown]'s own doc comment states in full: a
// failure here is logged and folded into the returned outcome's own Error
// field, never propagated as an error the caller would have to decide
// whether to abort on. The returned history is saved as
// [handlers.nightEmergencyPowerDown] describes. found is given the session before it ends.
func (h *handlers) nightEmergencyEndSession(ctx context.Context, now time.Time, issuer identity.AuditEntry, found func(store.NightSessionRecord)) (v1.EmergencyStopNightSessionOutcome, nightStopHistory) {
	current, hasCurrent, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		h.logWarn("emergency stop: could not read the current night session; the stop still proceeded", "error", err)
		return v1.EmergencyStopNightSessionOutcome{Error: nightStopUnsavedError}, nightStopHistory{}
	}
	if !hasCurrent {
		return v1.EmergencyStopNightSessionOutcome{Present: false}, nightStopHistory{}
	}

	found(current)

	// Marked before the session ends, so the night loop never sees a
	// stopped night it could run end session actions for.
	if err := h.nightSkipEndSessionActions(ctx, now, current); err != nil {
		h.logWarn("emergency stop: could not mark end session actions as skipped", "sessionId", current.ID, "error", err)
	}
	before := current
	out, audit, problem, err := h.nightApplyExempt(ctx, now, nightCommandEndSession, issuer, nightOmitEvents, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		if cur != nil {
			before = *cur
		}
		return h.nightEndSessionDecide(now, cur), nil, nil
	})
	if err != nil {
		h.logWarn("emergency stop: night session end-session step failed; the stop still proceeded", "sessionId", current.ID, "error", err)
		return v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: current.ID, Error: nightStopUnsavedError}, nightStopHistory{}
	}
	if problem != nil {
		h.logWarn("emergency stop: unexpected refusal forcing night session end-session; the stop still proceeded", "sessionId", current.ID, "detail", problem.Detail)
		return v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: current.ID, Error: nightStopUnsavedError}, nightStopHistory{}
	}
	return v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: current.ID, Outcome: out.outcome},
		nightStopHistory{audit: audit, events: nightChangeEvents(before, out.result, now), cycle: out.closeCycleOutcome}
}

// --- resolving this kind's own configured follow-up lists ---

func (h *handlers) resolveEmergencyStopPayload(ctx context.Context) (config.EmergencyStopPayload, error) {
	obj, err := h.deps.Config.GetConfigObject(ctx, config.ShowEmergencyStopConfigKind, config.ShowEmergencyStopConfigObjectID)
	switch {
	case errors.Is(err, store.ErrConfigObjectNotFound):
		return config.EmergencyStopDefaultPayload, nil
	case err != nil:
		return config.EmergencyStopPayload{}, fmt.Errorf("api: get show.emergencystop config object: %w", err)
	case obj.CurrentRevision == 0:
		return config.EmergencyStopDefaultPayload, nil
	}
	rev, err := h.deps.Config.GetConfigRevision(ctx, config.ShowEmergencyStopConfigKind, config.ShowEmergencyStopConfigObjectID, obj.CurrentRevision)
	if err != nil {
		return config.EmergencyStopPayload{}, fmt.Errorf("api: get show.emergencystop config revision %d: %w", obj.CurrentRevision, err)
	}
	payload, verr := config.DecodeEmergencyStopPayload(rev.PayloadJSON, func(string) bool { return true })
	if verr != nil {
		// A stored row this package never wrote in this shape is a
		// store-integrity error, not a validation outcome to recover
		// from. The resolver is a no-op here because a value already
		// accepted at write time never needs re-validating at read time.
		return config.EmergencyStopPayload{}, fmt.Errorf("api: decode show.emergencystop payload: %s", verr.Error())
	}
	return payload, nil
}

// resolveEmergencyStopPayloadDegrading wraps resolveEmergencyStopPayload
// for every trigger route: THE STOP DOES NOT NEED THIS CONFIGURATION. An
// unreadable config object, an unreadable revision, or an undecodable
// stored row (the shape a downgrade or a forward-compatible writer can
// leave behind) degrades to [config.EmergencyStopDefaultPayload] (no
// follow-up actions for any level) rather than aborting the stop the
// operator is waiting on. configErr is non-empty exactly when this
// degraded, for the caller to report alongside the result.
func (h *handlers) resolveEmergencyStopPayloadDegrading(ctx context.Context) (payload config.EmergencyStopPayload, configErr string) {
	payload, err := h.resolveEmergencyStopPayload(ctx)
	if err != nil {
		h.logWarn("emergency stop: could not resolve show.emergencystop config; proceeding with no follow-up actions for this dispatch", "error", err)
		return config.EmergencyStopDefaultPayload, "follow-up actions could not be read: " + err.Error()
	}
	return payload, ""
}

// emergencyStopHTTPWriteDeadlineMargin is what [handlers.emergencyStopHTTPWriteDeadline]
// adds on top of the longest of the three concurrently-dispatched target
// families, for this handler's own sequential work AFTER they finish
// (best-effort follow-ups, the outcome audit write) - sized like
// fppcommand_handler.go's own 30s margin over its single final jsonWrite,
// the closest precedent for "one write deadline, not a series of resets."
const emergencyStopHTTPWriteDeadlineMargin = 30 * time.Second

// emergencyStopHTTPWriteDeadline bounds this endpoint's own HTTP write
// deadline, set before the request body is even read (mirroring
// fppcommand_handler.go/audiodispatch.go/resolumeaction.go's identical
// reasoning for the identical hazard: internal/coordinator/httpapi.NewServer's
// shared http.Server.WriteTimeout would otherwise silently sever the
// connection out from under a still-working dispatch, discovered on THIS
// endpoint specifically once audio.node.silence and resolume.blackout
// joined stopPlaylist as concurrently-dispatched families - see the PR
// this landed in).
//
// emergencyStopDispatchAllTargets runs its three families CONCURRENTLY,
// so the bound is the MAX of their own worst-case budgets, never the sum:
// one slow family does not stack its own wait on top of another's. Each
// term is drawn from the SAME source its own site already uses to guard
// itself, never a fixed constant re-derived here - an operator who
// configures a larger FPPCommandConfirmDeadline must not silently
// reintroduce the connection-severed defect fppcommand_handler.go's own
// doc comment names in full:
//
//   - fpp:      fppMaxConfirmDeadline(h.fppCommandConfirmDeadline) - the
//     ACTUALLY CONFIGURED base, exactly as fppcommand_handler.go itself
//     derives its own deadline, even though this endpoint only ever
//     dispatches stopPlaylist (never every registered primitive): reusing
//     the shared max-over-primitives helper costs nothing and stays
//     correct if stopPlaylist's own ConfirmDeadline function ever stops
//     being fppConfirmDeadlineUnchanged.
//   - node:     audioHandlerWriteDeadline() - already carries its own
//     margin (audioCommandConfirmDeadline + audioHandlerWriteDeadlineMargin),
//     included here as one arm of a max(), never summed with anything
//     else, so that margin is never double-counted.
//   - resolume: resolumeActionMaxDispatchDuration alone, NOT the wider
//     resolumeActionHTTPWriteDeadline: that constant additionally covers
//     POST /resolume/actions' own TWO post-dispatch writes (the
//     commands-row outcome update and its own outcome audit entry, each
//     resolumeActionBookkeepingBudget), neither of which
//     emergencyStopAllResolumeInstances performs - it calls Dispatch
//     directly, exactly as a configured follow-up action's own Resolume
//     step already does (dispatchActionTarget's own
//     ShowActionIntegrationResolume case), with no per-instance
//     bookkeeping write of its own. Adding that budget here would be
//     double-counting a write this endpoint never makes.
func (h *handlers) emergencyStopHTTPWriteDeadline() time.Duration {
	longest := fppMaxConfirmDeadline(h.fppCommandConfirmDeadline)
	if d := audioHandlerWriteDeadline(); d > longest {
		longest = d
	}
	if resolumeActionMaxDispatchDuration > longest {
		longest = resolumeActionMaxDispatchDuration
	}
	return longest + emergencyStopHTTPWriteDeadlineMargin + nightStopEventLimit + nightStopStepLimit + nightStopNightReadLimit + sequenceSendWait + 4*nightStopRetryWait
}

// --- the four trigger routes ---

func (h *handlers) emergencyStopIssuer(now time.Time, ac authContext, clientAddr string) identity.AuditEntry {
	return identity.AuditEntry{
		Timestamp: now, PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
		Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: clientAddr,
	}
}

// handleEmergencyStop serves POST .../emergency-stop/stop (level 1):
// immediate stop, holding the active night session (ADR-054,
// nightEmergencyStopHold), plus its own configured follow-ups. NOTHING
// BELOW THE IDEMPOTENCY-KEY CHECK MAY ABORT: the FPP instance list, the
// night-session hold, and this level's own follow-up configuration, each
// degrade and are reported alongside the stop rather than turning a stop
// that could otherwise proceed into a 500.
func (h *handlers) handleEmergencyStop(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(h.emergencyStopHTTPWriteDeadline()))
	ctx := context.WithoutCancel(r.Context())
	idempotencyKey, problem := decodeEmergencyStopIdempotencyKeyBody(r, maxEmergencyStopRequestBodyBytes)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	ac := authFromContext(r.Context())
	clientAddr := h.clientAddr(r)
	issuer := h.emergencyStopIssuer(now, ac, clientAddr)

	// The hold is set first so the night loop cannot see the stopped
	// player as a finished show and restart the resting playlist. A step
	// that is not done in time never holds the stops back.
	step := h.startNightStopStep(ctx, func(ctx context.Context, step *nightStopStep) nightStopResult {
		out, cycle := h.nightEmergencyStopHold(ctx, now, issuer, step.pressed)
		return nightStopResult{out: out, history: nightStopHistory{cycle: cycle}}
	})
	defer step.release()
	stopOutcomes, noInstancesConfigured, auditLost := h.emergencyStopDispatchAllTargets(ctx, now, idempotencyKey, ac, clientAddr, step)
	payload, configErr := h.resolveEmergencyStopPayloadDegrading(ctx)
	followUps := h.emergencyStopRunFollowUps(ctx, idempotencyKey, payload.Stop.Actions, ac, clientAddr)
	nightOutcome, history := step.finish(ctx)

	entry := emergencyStopAuditEntry(issuer, auditActionEmergencyStop, idempotencyKey, emergencyStopLevelStop, stopOutcomes, followUps, &nightOutcome, configErr)
	if nightOutcome.Present && nightOutcome.Error == "" {
		entry.Params["stopHold"] = map[string]any{"sessionId": nightOutcome.SessionID, "outcome": nightOutcome.Outcome}
	}
	history.auditLost = auditLost
	h.saveEmergencyStopHistory(ctx, now, &nightOutcome, history, entry)

	jsonWrite(w, v1.EmergencyStopResponse{ServerTime: formatTime(now), Result: v1.EmergencyStopResult{
		Level: emergencyStopLevelStop, IdempotencyKey: idempotencyKey, StopOutcomes: stopOutcomes,
		NoInstancesConfigured: noInstancesConfigured, NightSession: &nightOutcome, FollowUps: followUps, FollowUpConfigError: configErr,
		ShutdownSequences: []string{},
	}})
}

// handleEmergencyStopPowerDown serves POST .../emergency-stop/stop-power-down
// (level 2): immediate stop, forcing the active night session's own
// existing graceful-shutdown sequence to start now (nightEmergencyPowerDown),
// plus its own configured follow-ups. NOTHING BELOW THE IDEMPOTENCY-KEY
// CHECK MAY ABORT: the FPP instance list, the night-session step, and this
// level's own follow-up configuration, each degrade and are reported
// alongside the stop rather than turning a stop that could otherwise
// proceed into a 500.
func (h *handlers) handleEmergencyStopPowerDown(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(h.emergencyStopHTTPWriteDeadline()))
	ctx := context.WithoutCancel(r.Context())
	idempotencyKey, problem := decodeEmergencyStopIdempotencyKeyBody(r, maxEmergencyStopRequestBodyBytes)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	ac := authFromContext(r.Context())
	clientAddr := h.clientAddr(r)
	issuer := h.emergencyStopIssuer(now, ac, clientAddr)

	// The night session changes first so the night loop cannot see the
	// stopped player as a finished show and start the next thing.
	step := h.startNightStopStep(ctx, func(ctx context.Context, step *nightStopStep) nightStopResult {
		out, history := h.nightEmergencyPowerDown(ctx, now, issuer, nightPowerDownRelease)
		return nightStopResult{out: out, history: history}
	})
	defer step.release()
	stopOutcomes, noInstancesConfigured, auditLost := h.emergencyStopDispatchAllTargets(ctx, now, idempotencyKey, ac, clientAddr, step)
	// Finished here, because it decides who runs the shutdown sequences.
	nightOutcome, history := step.finish(ctx)
	payload, configErr := h.resolveEmergencyStopPayloadDegrading(ctx)
	// With a night open, its own power down runs the sequences level 2
	// picked (nightPowerDownSequences). Without one, they run from here.
	var sequences []string
	var sequencesSent <-chan struct{}
	if nightOutcome.Present && nightOutcome.Error == "" {
		sequences, nightOutcome.Reason = h.nightPowerDownSequenceIDs(ctx)
	} else {
		sequences, sequencesSent = h.startShutdownSequencesBackground(ctx, h.emergencyStopSequences(ctx, payload.StopPowerDown.SkipSequences, nil), false, "emergencystop:"+idempotencyKey, emergencyStopLevelStopPowerDown, ac, clientAddr, issuer)
	}
	followUps := h.emergencyStopRunFollowUps(ctx, idempotencyKey, payload.StopPowerDown.Actions, ac, clientAddr)

	waitForSends(sequencesSent)
	history.auditLost = auditLost
	h.saveEmergencyStopHistory(ctx, now, &nightOutcome, history, emergencyStopAuditEntry(
		issuer, auditActionEmergencyStopPowerDown, idempotencyKey, emergencyStopLevelStopPowerDown, stopOutcomes, followUps, &nightOutcome, configErr))

	jsonWrite(w, v1.EmergencyStopResponse{ServerTime: formatTime(now), Result: v1.EmergencyStopResult{
		Level: emergencyStopLevelStopPowerDown, IdempotencyKey: idempotencyKey, StopOutcomes: stopOutcomes,
		NoInstancesConfigured: noInstancesConfigured, NightSession: &nightOutcome, FollowUps: followUps, FollowUpConfigError: configErr,
		ShutdownSequences: nonNilStrings(sequences),
	}})
}

// handleEmergencyStopArm serves POST .../emergency-stop/hard-stop/arm: the
// deliberate-intent gate's first call. No side effect on the show.
func (h *handlers) handleEmergencyStopArm(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_, problem := decodeEmergencyStopIdempotencyKeyBody(r, maxEmergencyStopRequestBodyBytes)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	ac := authFromContext(r.Context())
	token, expiresAt, err := h.emergencyStopArms.arm(ac.result.Principal.ID, now)
	if err != nil {
		h.writeInternalError(w, now, "arm emergency stop hard-stop", err)
		return
	}
	jsonWrite(w, v1.EmergencyStopArmResponse{ServerTime: formatTime(now), ArmToken: token, ExpiresAt: formatTime(expiresAt)})
}

// handleEmergencyStopFire serves POST .../emergency-stop/hard-stop/fire
// (level 3): the deliberate-intent gate's second call, then immediate
// stop, abandoning the active night session straight to stopped with no
// wait (nightEmergencyEndSession), plus its own configured follow-ups.
//
// THE ARM TOKEN IS CONSUMED ONLY ONCE THE REQUEST IS PROVEN EXECUTABLE:
// every check that can refuse the request outright (body decode, the
// idempotency-key contract) runs BEFORE consume, and every step AFTER
// consume (the stop dispatch, the night-session step, resolving this
// level's own follow-up configuration) is a component that degrades and
// reports rather than aborting - so once consume succeeds, this handler
// is guaranteed to reach a 200 response. Moving consume later than the
// arm/fire gate's very first version does NOT weaken the gate itself: the
// compare-and-swap inside consume is still what decides which of two
// concurrent fires wins, this only moves what runs BEFORE that decision.
// A caller whose fire keeps failing this validation never even reaches
// consume, so it can never be locked out by burning tokens on a request
// that was never going to execute.
func (h *handlers) handleEmergencyStopFire(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(h.emergencyStopHTTPWriteDeadline()))
	body, err := io.ReadAll(io.LimitReader(r.Body, maxEmergencyStopRequestBodyBytes+1))
	if err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem(fmt.Sprintf("reading request body: %v", err)))
		return
	}
	if len(body) > maxEmergencyStopRequestBodyBytes {
		// Checked BEFORE json.Unmarshal, mirroring
		// decodeEmergencyStopIdempotencyKeyBody's identical check: an
		// oversized body reaching io.LimitReader's own cap arrives here
		// truncated, which json.Unmarshal would otherwise reject with a
		// generic "not valid JSON" error - "too large" is what actually
		// happened, so it is what gets said.
		writeProblem(w, h.logger, now, invalidParameterProblem("request body too large"))
		return
	}
	// A typed struct, deliberately UNLIKE decodeEmergencyStopIdempotencyKeyBody's
	// own explicit unknown-key sweep used by every sibling route: fire is
	// the "big red button" route, and silently ignoring a stray field here
	// is better than refusing an emergency stop over one. This tolerance
	// is intentional, not an oversight this file's sibling routes simply
	// forgot to apply.
	var top struct {
		IdempotencyKey string `json:"idempotencyKey"`
		ArmToken       string `json:"armToken"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &top); err != nil {
			writeProblem(w, h.logger, now, invalidParameterProblem(`request body must be a JSON object matching {"idempotencyKey":string,"armToken":string}`))
			return
		}
	}
	if err := emergencyStopValidateIdempotencyKey(top.IdempotencyKey); err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem("idempotencyKey: "+err.Error()))
		return
	}

	ac := authFromContext(r.Context())
	clientAddr := h.clientAddr(r)
	issuer := h.emergencyStopIssuer(now, ac, clientAddr)

	switch h.emergencyStopArms.consume(ac.result.Principal.ID, top.ArmToken, now) {
	case emergencyStopArmConsumeNotArmed:
		writeProblem(w, h.logger, now, emergencyStopHardStopNotArmedProblem(
			"The hard stop is not ready to fire. Arm it again, then fire it right away."))
		return
	case emergencyStopArmConsumeAlreadyConsumed:
		writeProblem(w, h.logger, now, v1.Problem{
			Type:   ProblemTypeConflict,
			Title:  "Hard stop already fired",
			Status: http.StatusConflict,
			Detail: "this arm token was already consumed by an earlier fire request; if the hard stop did not actually happen, arm again",
		})
		return
	}

	// Past this point nothing may refuse the request: the token is spent,
	// and every remaining step degrades rather than aborting.
	ctx := context.WithoutCancel(r.Context())
	// The session ends first so the night loop cannot see the stopped
	// player as a finished show and restart the resting playlist. A step
	// that is not done in time never holds the stops back.
	step := h.startNightStopStep(ctx, func(ctx context.Context, step *nightStopStep) nightStopResult {
		out, history := h.nightEmergencyEndSession(ctx, now, issuer, step.foundNight)
		return nightStopResult{out: out, history: history}
	})
	defer step.release()
	stopOutcomes, noInstancesConfigured, auditLost := h.emergencyStopDispatchAllTargets(ctx, now, top.IdempotencyKey, ac, clientAddr, step)
	payload, configErr := h.resolveEmergencyStopPayloadDegrading(ctx)
	night := step.night(ctx)
	// Hard stop skips every wait: each action goes out at once (ADR-065 decision 8).
	sequences, sequencesSent := h.startShutdownSequencesBackground(ctx, h.emergencyStopSequences(ctx, payload.HardStop.SkipSequences, night), true, "emergencystop:"+top.IdempotencyKey, emergencyStopLevelHardStop, ac, clientAddr, issuer)
	followUps := h.emergencyStopRunFollowUps(ctx, top.IdempotencyKey, payload.HardStop.Actions, ac, clientAddr)

	waitForSends(sequencesSent)
	nightOutcome, history := step.finish(ctx)
	// Before the history, so the loop has little time to send the sequences again.
	if night != nil && len(sequences) > 0 {
		h.nightRecordHardStopPowerDown(ctx, now, *night)
	}
	history.auditLost = auditLost
	h.saveEmergencyStopHistory(ctx, now, &nightOutcome, history, emergencyStopAuditEntry(
		issuer, auditActionEmergencyStopHardStop, top.IdempotencyKey, emergencyStopLevelHardStop, stopOutcomes, followUps, &nightOutcome, configErr))

	jsonWrite(w, v1.EmergencyStopResponse{ServerTime: formatTime(now), Result: v1.EmergencyStopResult{
		Level: emergencyStopLevelHardStop, IdempotencyKey: top.IdempotencyKey, StopOutcomes: stopOutcomes,
		NoInstancesConfigured: noInstancesConfigured, NightSession: &nightOutcome, FollowUps: followUps, FollowUpConfigError: configErr,
		ShutdownSequences: sequences,
	}})
}

// emergencyStopAuditEntry records every degraded component alongside the
// stop it never blocked: nightOutcome and configErr are included in Params
// exactly when they carry something worth an operator reading the audit
// log later, never only "it worked".
func emergencyStopAuditEntry(issuer identity.AuditEntry, action, idempotencyKey, level string, stopOutcomes []v1.EmergencyStopInstanceOutcome, followUps []v1.EmergencyStopFollowUpResult, nightOutcome *v1.EmergencyStopNightSessionOutcome, configErr string) identity.AuditEntry {
	issuer.Action = action
	issuer.Target = level
	issuer.IdempotencyKey = idempotencyKey
	issuer.Kind = identity.AuditOutcome
	params := map[string]any{
		"level":         level,
		"stopInstances": len(stopOutcomes),
		"followUps":     followUps,
	}
	if nightOutcome != nil && nightOutcome.Error != "" {
		params["nightSessionError"] = nightOutcome.Error
	}
	if configErr != "" {
		params["followUpConfigError"] = configErr
	}
	issuer.Params = params
	return issuer
}
