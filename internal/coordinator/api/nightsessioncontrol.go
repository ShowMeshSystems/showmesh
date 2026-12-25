package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fppreconcile"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

// Track F seam F2: the persisted night-session lifecycle controller
// (RESTING-MODE.md §3/§4/§11, ADR-038). transition-to-show, live, and
// transition-to-resting are modeled and persisted, but nothing here
// advances a session out of transition-to-show or transition-to-resting -
// that needs FPP playback evidence and cue dispatch (seams F3/F4).
//
// No wall-clock scheduling anywhere: every deadline check is relative to
// h.now().

// Night lifecycle states - RESTING-MODE.md §3, exactly.
const (
	nightStateInactive            = "inactive"
	nightStatePreparing           = "preparing"
	nightStatePreshow             = "preshow"
	nightStateTransitionToShow    = "transition-to-show"
	nightStateLive                = "live"
	nightStateTransitionToResting = "transition-to-resting"
	nightStateRestingIntershow    = "resting-intershow"
	nightStateEndOfNightResting   = "end-of-night-resting"
	nightStateFadingOut           = "fading-out"
	nightStateStopped             = "stopped"
)

// Night lifecycle commands - RESTING-MODE.md §4. The path segment IS the
// command name. end-session is a provisional operator-recovery action
// (owner ADR question queued separately, not yet part of ADR-038's own
// closed vocabulary).
const (
	nightCommandPrepareSite           = "prepare-site"
	nightCommandRunReadiness          = "run-readiness"
	nightCommandStartPreshow          = "start-preshow"
	nightCommandStartNight            = "start-night"
	nightCommandRequestFinalShow      = "request-final-show"
	nightCommandFadeOutNight          = "fade-out-night"
	nightCommandPowerDownPresentation = "power-down-presentation"
	nightCommandEndSession            = "end-session"
	nightCommandResumeShow            = "resume-show"
)

var validNightCommands = map[string]bool{
	nightCommandPrepareSite:           true,
	nightCommandRunReadiness:          true,
	nightCommandStartPreshow:          true,
	nightCommandStartNight:            true,
	nightCommandRequestFinalShow:      true,
	nightCommandFadeOutNight:          true,
	nightCommandPowerDownPresentation: true,
	nightCommandEndSession:            true,
	nightCommandResumeShow:            true,
}

// nightExemptFromDegradedGate: these three, plus end-session (handled on
// its own path), are direction-safe and never gated on the session's OWN
// Degraded flag: a refusal here would be strictly worse than no
// coordinator at all, since it is a successful conversation that fires no
// fallback. This is unrelated to a configured interlock: fade-out-night
// and power-down-presentation CAN still be withheld by a "block" rule
// declared for their own phase (Track F seam F6); see
// [handlers.nightFadeOutNight] and [handlers.nightPowerDownPresentation]'s
// own doc comments for what remains available when one does.
var nightExemptFromDegradedGate = map[string]bool{
	nightCommandFadeOutNight:          true,
	nightCommandPowerDownPresentation: true,
	nightCommandRequestFinalShow:      true,
}

const (
	nightOutcomeApplied        = "applied"
	nightOutcomeIdempotentNoOp = "idempotent_no_op"
)

// errNightCommandRefused is the sentinel a Tx closure returns to signal
// "roll back, no error occurred - a *v1.Problem describes the refusal",
// distinguishing that from a genuine store/internal error.
var errNightCommandRefused = errors.New("api: night command refused")

// errNightEventUnsaved rolls a night session write back so it can run again without its events.
var errNightEventUnsaved = errors.New("api: night event not saved")

// nightShutdownOrdinary and nightShutdownForced are
// [applyNightShutdownEffect]'s and [handlers.nightPowerDownPresentationApply]'s
// own force argument, named at every call site rather than passed as a bare
// true/false literal. See applyNightShutdownEffect's own doc comment for
// why.
const (
	nightShutdownOrdinary = false // the normal path: defer a live/committed show, evaluate interlocks
	nightShutdownForced   = true  // an operator's own explicit emergency command: never defer, never interlock
)

// nightShutdownIntentRank orders the two shutdown intents: power-down is
// the stronger, terminal intent (invariant 1) and a later fade-out-night
// must never downgrade it.
func nightShutdownIntentRank(intent string) int {
	switch intent {
	case "power-down":
		return 2
	case "fade-out":
		return 1
	default:
		return 0
	}
}

// nightCommandOutcome is what every per-command decide function produces.
type nightCommandOutcome struct {
	result  store.NightSessionRecord
	outcome string
	persist string // "" | "create" | "update"

	// readiness, when non-nil, is a night_readiness_results row decide
	// wants created alongside persist. Review round 5, finding 1: decide
	// used to call tx.CreateNightReadiness directly, invisibly to
	// nightRunGated, so on an audit failure the fallback (which only
	// knows about persist) redid the night_sessions write pointing at a
	// readiness_id whose row had been rolled back with the failed
	// transaction and never recreated - a false "applied" outcome with a
	// dangling reference nothing errors on, worse than the refusal it
	// replaced. nightRunGated now performs this write itself, in both the
	// transactional path and the fallback path, so a decide function
	// describes it as data here rather than issuing it directly.
	readiness *store.NightReadinessRecord
	// readinessFailed names the checks that did not pass, for the readiness event.
	readinessFailed []string

	// auditParams, when non-nil, is folded into this command's own audit
	// entry (ADR-024's Params field). Track F seam F6's only user: an
	// applied interlock override, which RESTING-MODE.md §10.1 requires the
	// audit entry to identify by rule, phase, reason, and bounded scope.
	auditParams map[string]any

	// closeCycleOutcome, when non-nil, is a night_cycle_outcomes row decide
	// wants closed alongside persist: the operator commands that stop a
	// live show (nightPowerDownPresentationApply, nightEndSessionDecide)
	// describe it as data here rather than calling tx.CloseNightCycleOutcome
	// directly (decidewriteboundary_test.go enforces this). The runners never
	// write it either: the caller passes it to nightCloseCommandCycle once
	// everything that stops, silences or darkens has gone out.
	closeCycleOutcome *nightCloseCycleOutcome

	// reason, when non-empty, is reported to the caller as
	// NightCommandResult.Reason.
	reason string

	// These are set by the runners, never by decide: the command applied, but
	// its audit entry, its event or the end of its show was not saved.
	auditUnsaved bool
	eventUnsaved bool
	cycleUnsaved bool
}

// nightCloseCycleOutcome is [nightCommandOutcome.closeCycleOutcome]'s
// payload: the exact arguments [store.Store.CloseNightCycleOutcome] needs.
type nightCloseCycleOutcome struct {
	sessionID string
	cycle     int64
	endedAt   time.Time
	outcome   string
	reason    string
}

// --- HTTP handlers ---

func (h *handlers) handleGetNightLifecycle(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	rec, ok, err := h.deps.NightSessions.GetCurrentNightSession(r.Context())
	if err != nil {
		h.writeInternalError(w, now, "get current night session", err)
		return
	}
	if !ok {
		rec = nightSyntheticInactiveSession(now)
	}
	jsonWrite(w, v1.NightSessionResponse{ServerTime: formatTime(now), Session: mapNightSessionState(r.Context(), h.deps, rec, now, h.nightReadinessMaxAge, true)})
}

func (h *handlers) handleGetNightLifecycleByID(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	rec, err := h.deps.NightSessions.GetNightSession(r.Context(), id)
	if err != nil {
		if err == store.ErrNightSessionNotFound {
			writeProblem(w, h.logger, now, resourceNotFoundProblem("That night session does not exist. Check the id."))
			return
		}
		h.writeInternalError(w, now, "get night session", err)
		return
	}
	// current=false: this record may not be the currently active session
	// (RESTING-MODE.md's own "look up any past session by id" surface),
	// so pinnedMaxGainDb is never gated to a running state here - see
	// [mapNightSessionState]'s own doc comment.
	jsonWrite(w, v1.NightSessionResponse{ServerTime: formatTime(now), Session: mapNightSessionState(r.Context(), h.deps, rec, now, h.nightReadinessMaxAge, false)})
}

const maxNightCommandRequestBodyBytes = 4 << 10

// nightCommandHTTPWriteDeadlineMargin matches fppcommand_handler.go's own
// 30s margin: slack over the work the deadline below already counts, for
// the AuditedWrite transaction nightRunExempt/nightRunGated runs after the
// live interlock dispatch has returned.
const nightCommandHTTPWriteDeadlineMargin = 30 * time.Second

// nightCommandHTTPWriteDeadline bounds handleNightCommand's own HTTP write
// deadline, set before dispatch, so the shared http.Server.WriteTimeout
// cannot sever the connection under a still-working command (the same
// hazard emergencyStopHTTPWriteDeadline guards). prepare-site is the
// worst case: its live interlock dispatch, then the announcement reset
// pass plus one in-flight audio confirmation, then an FPP stop that waits
// one FPP confirmation deadline (the instances are stopped concurrently).
// Every term is the configured bound itself, never a copy of its value.
func (h *handlers) nightCommandHTTPWriteDeadline() time.Duration {
	return nightInterlockAggregateDispatchBudget +
		nightAnnouncementResetAtPrepareSiteBudget + audioCommandConfirmDeadline +
		h.fppCommandConfirmDeadline +
		nightCommandHTTPWriteDeadlineMargin
}

// decodeNightCommandBody reads the optional {"idempotencyKey": string,
// "interlockOverrides": [{"rule": string, "reason": string}]?,
// "skipEnterShowLead": bool?} body. An absent or empty body is valid:
// every field is optional. skipEnterShowLead is honored only by
// start-night, the same way idempotencyKey is honored only by
// prepare-site; every other command ignores it. stopFppPlayback is
// honored only by prepare-site, too. force is honored only by
// power-down-presentation and refused on every other command.
// interlockOverrides is Track F seam F6's own addition
// (RESTING-MODE.md §10.1): naming a rule here is the caller's request to
// override it, and is honored only where that rule itself declares
// overridePolicy "authorized-operator", the caller separately holds
// [identity.ScopeNightOverride], and the rule is actually withholding the
// phase this command is entering (nightEvaluatePhaseInterlockGate).
// nightCommandsConsultingNoInterlock names the two commands that declare
// no interlock phase at all (RESTING-MODE.md §10.1's nine-phase enum
// does not include either): request-final-show and end-session.
// decodeNightCommandBody refuses interlockOverrides on either rather than
// silently dropping a value the caller believed would do something:
// found by review, this seam's safety review round: silently ignoring it
// was the worst of the three options (reject, silently ignore, silently
// apply).
var nightCommandsConsultingNoInterlock = map[string]bool{
	nightCommandRequestFinalShow: true,
	nightCommandEndSession:       true,
	nightCommandResumeShow:       true,
}

func decodeNightCommandBody(r *http.Request, cmd string) (idempotencyKey string, overrides []nightInterlockOverrideRequest, skipEnterShowLead, stopFPPPlayback, force bool, problem *v1.Problem) {
	if r.ContentLength == 0 {
		return "", nil, false, false, false, nil
	}
	var body struct {
		IdempotencyKey     string                          `json:"idempotencyKey"`
		InterlockOverrides []nightInterlockOverrideRequest `json:"interlockOverrides"`
		SkipEnterShowLead  bool                            `json:"skipEnterShowLead"`
		StopFPPPlayback    bool                            `json:"stopFppPlayback"`
		Force              bool                            `json:"force"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxNightCommandRequestBodyBytes+1))
	// Strict decoding, found by review this seam's safety review round: a
	// misspelled "interlockOverride" (missing the trailing "s") previously
	// decoded silently as zero overrides, and the caller then saw a 409
	// with no hint the override never arrived at all.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && err != io.EOF {
		p := invalidParameterProblem("The body must be JSON. Allowed fields: idempotencyKey, interlockOverrides, skipEnterShowLead, stopFppPlayback, force.")
		return "", nil, false, false, false, &p
	}
	for _, o := range body.InterlockOverrides {
		if o.Rule == "" || o.Reason == "" {
			p := invalidParameterProblem("Every override needs a safety check name and a reason. Fill in both.")
			return "", nil, false, false, false, &p
		}
	}
	if len(body.InterlockOverrides) > 0 && nightCommandsConsultingNoInterlock[cmd] {
		p := invalidParameterProblem(fmt.Sprintf("%s takes no override. Send it without one.", inWords(cmd)))
		return "", nil, false, false, false, &p
	}
	if body.Force && cmd != nightCommandPowerDownPresentation {
		p := invalidParameterProblem(fmt.Sprintf("Only power down can be forced, and %s cannot. Send it without force.", inWords(cmd)))
		return "", nil, false, false, false, &p
	}
	return body.IdempotencyKey, body.InterlockOverrides, body.SkipEnterShowLead, body.StopFPPPlayback, body.Force, nil
}

// handleNightCommand serves POST /api/v1/night/commands/{command}, behind
// writeGuard. A stop that leaves a show's ending to save can also wait up to 2 s
// for the night loop to send the stop, then up to 2 s for the ending to be saved.
func (h *handlers) handleNightCommand(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(h.nightCommandHTTPWriteDeadline()))
	ctx := r.Context()
	cmd := r.PathValue("command")
	if !validNightCommands[cmd] {
		writeProblem(w, h.logger, now, invalidParameterProblem("That is not a night command. Check its spelling against the night command list."))
		return
	}
	idempotencyKey, interlockOverrides, skipEnterShowLead, stopFPPPlayback, force, problem := decodeNightCommandBody(r, cmd)
	if problem != nil {
		h.refuseNightCommand(w, ctx, now, cmd, *problem)
		return
	}

	// ADR-053 decision 3: the night lifecycle commands that start output
	// are refused while a weather delay is active; every stop-direction
	// command (fade-out, power-down, end-session) stays available, per
	// decision 13. A cancelled night gets its own sentence: it stays
	// refused until an operator clears it, not merely resumes it.
	if cmd == nightCommandStartPreshow || cmd == nightCommandStartNight || cmd == nightCommandResumeShow {
		wdRec, err := h.deps.WeatherDelay.GetWeatherDelayState(ctx)
		if err != nil {
			h.writeInternalError(w, now, "check weather delay state", err)
			return
		} else if wdRec.Active && wdRec.Kind == weatherdelay.KindCancelNight {
			h.appendWeatherDelayChangedEvent(ctx, now, "Start night was refused because tonight's show was cancelled for weather. Clear the cancellation to start.")
			h.refuseNightCommand(w, ctx, now, cmd, weatherDelayActiveProblem("Tonight's show was cancelled for weather. Clear the cancellation to start a show."))
			return
		} else if wdRec.Active {
			h.refuseNightCommand(w, ctx, now, cmd, weatherDelayActiveProblem("A weather delay is active. Resume the show to start it."))
			return
		}
	}

	ac := authFromContext(ctx)
	issuer := identity.AuditEntry{
		Timestamp: now, PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
		Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: h.clientAddr(r),
	}

	var out nightCommandOutcome
	var attributionDegraded bool
	var opErr error

	callerHasOverrideScope := nightCallerHasOverrideScope(ac)

	switch {
	case cmd == nightCommandEndSession:
		out, problem, opErr = h.nightRunExempt(ctx, now, cmd, issuer, &attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightEndSessionResolvePowerPhase(ctx, tx, current, h.nightEndSessionDecide(now, current)), nil, nil
		})
		// end-session must leave no background audio playing, independent
		// of the tick loop's own Degraded guard - see
		// [handlers.nightClearBackgroundAudioAtEndSession]'s own doc
		// comment. Only after the session record has durably reached
		// stopped; never a reason to fail end-session itself.
		if opErr == nil && problem == nil {
			h.nightClearBackgroundAudioAtEndSession(ctx, now, out.result)
		}
	case cmd == nightCommandRunReadiness:
		// Runs its own FPP/asset work, and its own phase="run-readiness"
		// interlock evidence, outside any transaction; see
		// [handlers.nightRunReadinessCommand]'s own doc comment.
		out, problem, opErr = h.nightRunReadinessCommand(ctx, now, issuer, nightRecordApplied, interlockOverrides, callerHasOverrideScope, nightTrackLengthAsk)
	case cmd == nightCommandPrepareSite:
		// Its own phase="prepare-site" interlock evidence is dispatched
		// live, outside any transaction; see
		// [handlers.nightPrepareSiteCommand]'s own doc comment for why
		// prepare-site cannot be routed through nightRunGated directly the
		// way start-preshow and start-night are.
		out, problem, opErr = h.nightPrepareSiteCommand(ctx, now, issuer, idempotencyKey, interlockOverrides, callerHasOverrideScope, stopFPPPlayback)
	case cmd == nightCommandFadeOutNight:
		// Its own phase="fade-out-night" interlock evidence is dispatched
		// live, outside any transaction; see
		// [handlers.nightFadeOutNightCommand]'s own doc comment.
		out, problem, opErr = h.nightFadeOutNightCommand(ctx, now, issuer, &attributionDegraded, interlockOverrides, callerHasOverrideScope)
	case cmd == nightCommandStartNight:
		// May run a fresh run-readiness pass live, outside any transaction,
		// before entering its own transaction; see
		// [handlers.nightStartNightCommand]'s own doc comment for when and
		// why.
		out, problem, opErr = h.nightStartNightCommand(ctx, now, issuer, interlockOverrides, callerHasOverrideScope, skipEnterShowLead)
	case cmd == nightCommandResumeShow:
		out, problem, opErr = h.nightRunGated(ctx, now, cmd, issuer, nightRecordApplied, func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightResumeShowTx(ctx, tx, now, current)
		})
	case cmd == nightCommandPowerDownPresentation:
		// Its own phase="power-down-presentation" interlock evidence is
		// dispatched live, outside any transaction; see
		// [handlers.nightPowerDownPresentationCommand]'s own doc comment.
		out, problem, opErr = h.nightPowerDownPresentationCommand(ctx, now, issuer, &attributionDegraded, interlockOverrides, callerHasOverrideScope, force)
		if force && opErr == nil && problem == nil && out.outcome == nightOutcomeApplied {
			h.nightWakeLoop()
		}
	case nightExemptFromDegradedGate[cmd]:
		// Only request-final-show remains here: it declares no interlock
		// phase (RESTING-MODE.md §10.1's nine-phase enum does not include
		// it) and takes no overrides at all.
		out, problem, opErr = h.nightRunExempt(ctx, now, cmd, issuer, &attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightDecideExemptCommand(ctx, tx, cmd, now, current, interlockOverrides, callerHasOverrideScope)
		})
	default:
		out, problem, opErr = h.nightRunGated(ctx, now, cmd, issuer, nightRecordApplied, func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightDecideGatedCommand(ctx, tx, cmd, now, current, idempotencyKey, interlockOverrides, callerHasOverrideScope)
		})
	}

	if opErr != nil {
		h.writeInternalError(w, now, "apply night command "+cmd, opErr)
		return
	}
	if problem != nil {
		h.refuseNightCommand(w, ctx, now, cmd, *problem)
		return
	}
	if out.closeCycleOutcome != nil {
		if nightFirstStopPending(out.result) {
			h.nightWakeLoop()
			h.nightWaitStopSent(ctx, out.result.ID)
		}
		out.cycleUnsaved = !h.nightCloseCommandCycle(ctx, out.closeCycleOutcome)
	}
	// The session's own flag stays set once any command loses its audit
	// entry; the command's flag is about this command alone.
	attributionDegraded = attributionDegraded || out.auditUnsaved
	out.reason = strings.TrimSpace(out.reason + " " + nightUnsavedReason(out))
	// Pre-show's first steps start now rather than at the loop's next tick.
	if cmd == nightCommandStartPreshow && out.outcome == nightOutcomeApplied {
		h.nightWakeLoop()
	}

	state := mapNightSessionState(ctx, h.deps, out.result, now, h.nightReadinessMaxAge, true)

	// 202: the command is accepted, never confirmed by anything downstream
	// at this layer (invariant 7). jsonWrite always answers 200, so this
	// route writes its own status line.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	jsonEncode(w, v1.NightCommandResponse{
		ServerTime: formatTime(now),
		Command:    v1.NightCommandResult{Command: cmd, Outcome: out.outcome, Reason: out.reason, AttributionDegraded: attributionDegraded},
		Session:    state,
	})
}

// nightDecideExemptCommand dispatches to the three degraded-gate-exempt
// commands' own decide functions. request-final-show declares no
// interlock phase (RESTING-MODE.md §10.1's nine-phase enum does not
// include it) and so takes no overrides at all.
func (h *handlers) nightDecideExemptCommand(ctx context.Context, tx *store.Tx, cmd string, now time.Time, current *store.NightSessionRecord, interlockOverrides []nightInterlockOverrideRequest, callerHasOverrideScope bool) (nightCommandOutcome, *v1.Problem, error) {
	switch cmd {
	case nightCommandRequestFinalShow:
		return h.nightRequestFinalShow(now, current)
	}
	return nightCommandOutcome{}, nil, fmt.Errorf("api: no exempt decide function for %q", cmd)
}

// nightDecideGatedCommand applies invariant 4 (a degraded, non-terminal
// session refuses every gated command) and then dispatches to
// start-preshow, which gates its own declared phase against a STORED,
// trusted readiness result ([handlers.nightGatePhaseTx]/
// [nightEvaluatePhaseInterlockGate]) since it already runs inside this
// transaction. run-readiness and prepare-site are NOT here: both need
// live evidence dispatched outside any transaction, so handleNightCommand
// routes them to [handlers.nightRunReadinessCommand] and
// [handlers.nightPrepareSiteCommand] directly instead. start-night is
// also not here, for the identical reason as of this seam's own fix: it
// may need a live run-readiness pass first, so handleNightCommand routes
// it to [handlers.nightStartNightCommand] directly; that command still
// reaches [handlers.nightStartNightTx] (this same STORED-gate shape)
// inside its own transaction once any needed live pass has completed.
func (h *handlers) nightDecideGatedCommand(ctx context.Context, tx *store.Tx, cmd string, now time.Time, current *store.NightSessionRecord, idempotencyKey string, interlockOverrides []nightInterlockOverrideRequest, callerHasOverrideScope bool) (nightCommandOutcome, *v1.Problem, error) {
	if current != nil && current.Degraded && current.State != nightStateStopped {
		p := nightAmbiguousProblem(nightDegradedDetail(current.DegradedReason))
		return nightCommandOutcome{}, &p, nil
	}
	switch cmd {
	case nightCommandStartPreshow:
		return h.nightStartPreshow(ctx, tx, now, current, interlockOverrides, callerHasOverrideScope)
	}
	return nightCommandOutcome{}, nil, fmt.Errorf("api: no gated decide function for %q", cmd)
}

// nightApplyExempt is nightRunExempt without its audit write: it returns the entry
// for a caller that has a stop to send first, or nil when nothing was applied.
func (h *handlers) nightApplyExempt(ctx context.Context, now time.Time, cmd string, issuer identity.AuditEntry, applied nightAppliedEvent,
	decide func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error),
) (nightCommandOutcome, *identity.AuditEntry, *v1.Problem, error) {
	var out nightCommandOutcome
	var problem *v1.Problem
	eventFailed := false
	txErr := h.deps.NightSessions.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
		current, hasCurrent, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return err
		}
		var curPtr *store.NightSessionRecord
		if hasCurrent {
			curPtr = &current
		}
		var derr error
		out, problem, derr = decide(ctx, tx, curPtr)
		if derr != nil {
			return derr
		}
		if problem != nil {
			return nil
		}
		if out.readiness != nil {
			// No exempt decide function sets this today. nightRunExempt has
			// no ADR-024 decision 11 audit-failure fallback of its own to
			// make performing this write here safe the way nightRunGated's
			// own out.readiness handling is (this path's audit write is
			// best-effort, after commit, never a reason to redo anything).
			// Fail loudly rather than silently commit a session referencing
			// a readiness row nobody wrote - the exact trap review round 5
			// finding 1 fixed one function over.
			return fmt.Errorf("api: night command %q's decide function set nightCommandOutcome.readiness, which nightRunExempt does not know how to persist", cmd)
		}
		switch out.persist {
		case "create":
			out.result.Issuer = nightIssuerFromAudit(issuer, cmd, now)
			if err := h.nightCreateSessionTx(ctx, tx, out.result, now, applied != nightOmitEvents); err != nil {
				return err
			}
		case "update":
			out.result.Issuer = nightIssuerFromAudit(issuer, cmd, now)
			if err := h.nightUpdateSessionTx(ctx, tx, out.result, now, applied != nightOmitEvents); err != nil {
				return err
			}
		}
		if applied == nightRecordApplied {
			eventFailed = !h.appendNightAppliedTx(ctx, tx, now, cmd, out)
		}
		return nil
	})
	if applied != nightOmitEvents && (errors.Is(txErr, errNightEventUnsaved) || errors.Is(txErr, store.ErrCommitFailed)) {
		// An event may be what broke the transaction, and it must never fail the command. Run once more without events.
		out, entry, problem, err := h.nightApplyExempt(ctx, now, cmd, issuer, nightOmitEvents, decide)
		out.eventUnsaved = err == nil && problem == nil
		return out, entry, problem, err
	}
	if txErr != nil {
		return nightCommandOutcome{}, nil, nil, txErr
	}
	if problem != nil {
		return nightCommandOutcome{}, nil, problem, nil
	}
	out.eventUnsaved = eventFailed

	issuer.Timestamp = now
	issuer.Action = "night." + cmd
	issuer.Target = out.result.ID
	issuer.Kind = identity.AuditOutcome
	issuer.OutcomeState = string(observation.StateCurrent)
	issuer.OutcomeReason = out.outcome
	if out.auditParams != nil {
		// D3, this seam's safety review round: nightRunExempt built its
		// own issuer and never read out.auditParams, while nightRunGated
		// did. fade-out-night and power-down-presentation both set
		// auditParams for an accepted interlock override and both route
		// through this function, so an accepted override on exactly the
		// two commands where a bypass matters most was never audited at
		// all (RESTING-MODE.md §10.1 requires rule, phase, reason, and
		// bounded scope in the audit log).
		issuer.Params = out.auditParams
	}
	return out, &issuer, nil, nil
}

// nightRunExempt wraps decide in one store transaction and, on success,
// a best-effort (never-blocking) audit write (ADR-024 decision 11's
// exemption, extended here to fade-out-night, power-down-presentation,
// request-final-show, and end-session). *attributionDegraded reports
// whether that audit write failed. The caller must hand a returned
// closeCycleOutcome to nightCloseCommandCycle.
func (h *handlers) nightRunExempt(ctx context.Context, now time.Time, cmd string, issuer identity.AuditEntry, attributionDegraded *bool, applied nightAppliedEvent,
	decide func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error),
) (nightCommandOutcome, *v1.Problem, error) {
	out, entry, problem, err := h.nightApplyExempt(ctx, now, cmd, issuer, applied, decide)
	if err != nil || problem != nil {
		return out, problem, err
	}
	if h.writeBestEffortAuditBounded(ctx, now, degradedAttributionReasonPostDispatch, *entry) {
		*attributionDegraded = true
		out.result.AttributionDegraded = true
		h.nightMarkAuditLost(ctx, out.result.ID)
	}
	return out, nil, nil
}

// nightMarkAuditLost sets only the flag: another request may have changed the
// session since the command's own commit.
func (h *handlers) nightMarkAuditLost(ctx context.Context, sessionID string) {
	if err := h.deps.NightSessions.MarkNightSessionAttributionDegraded(ctx, sessionID); err != nil {
		h.logWarn("failed to persist attributionDegraded on night session", "sessionId", sessionID, "error", err)
	}
}

// nightCycleCloseTimeout is how long one close may hold the store's only connection.
const nightCycleCloseTimeout = 2 * time.Second

// nightCloseCommandCycle records how a stopped show ended and reports whether that
// was saved. Call it after everything that stops, silences or darkens has gone out.
// It still runs when the caller has disconnected, because nothing repeats it.
func (h *handlers) nightCloseCommandCycle(ctx context.Context, c *nightCloseCycleOutcome) bool {
	if c == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nightCycleCloseTimeout)
	defer cancel()
	err := h.deps.NightSessions.CloseNightCycleOutcome(ctx, c.sessionID, c.cycle, c.endedAt, c.outcome, c.reason)
	if err != nil && !errors.Is(err, store.ErrNightCycleOutcomeNotFound) {
		h.logWarn("night command: failed to close night cycle outcome record", "sessionId", c.sessionID, "cycle", c.cycle, "error", err)
		return false
	}
	return true
}

// nightRunGated runs decide, its writes and its audit entry in one transaction. When
// an event or the audit entry cannot be saved, the whole command runs again without
// it against a fresh read, so neither can fail the command (ADR-024 decision 11).
func (h *handlers) nightRunGated(ctx context.Context, now time.Time, cmd string, issuer identity.AuditEntry, applied nightAppliedEvent,
	decide func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error),
) (nightCommandOutcome, *v1.Problem, error) {
	var out nightCommandOutcome
	var problem *v1.Problem
	apply := func(ctx context.Context, tx *store.Tx) error {
		current, hasCurrent, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return err
		}
		var curPtr *store.NightSessionRecord
		if hasCurrent {
			curPtr = &current
		}
		out, problem, err = decide(ctx, tx, curPtr)
		if err != nil {
			return err
		}
		if problem != nil {
			return errNightCommandRefused
		}
		if out.readiness != nil {
			if err := tx.CreateNightReadiness(ctx, *out.readiness); err != nil {
				return err
			}
			if applied != nightOmitEvents {
				if _, err := tx.AppendEvent(ctx, nightReadinessEventRecord(now, out.readiness.SessionID, out.readiness.Outcome, out.readinessFailed)); err != nil {
					h.logWarn("night events: failed to append readiness event", "error", err)
					return errNightEventUnsaved
				}
			}
		}
		if out.closeCycleOutcome != nil {
			// No gated decide function sets this today: every command that
			// stops a live show (nightPowerDownPresentationApply,
			// nightEndSessionDecide) is exempt and routes through
			// nightRunExempt instead, which does know how to persist it.
			return fmt.Errorf("api: night command %q's decide function set nightCommandOutcome.closeCycleOutcome, which nightRunGated does not know how to persist", cmd)
		}
		switch out.persist {
		case "create":
			out.result.Issuer = nightIssuerFromAudit(issuer, cmd, now)
			if err := h.nightCreateSessionTx(ctx, tx, out.result, now, applied != nightOmitEvents); err != nil {
				return err
			}
		case "update":
			out.result.Issuer = nightIssuerFromAudit(issuer, cmd, now)
			if err := h.nightUpdateSessionTx(ctx, tx, out.result, now, applied != nightOmitEvents); err != nil {
				return err
			}
		}
		if applied == nightRecordApplied && !h.appendNightAppliedTx(ctx, tx, now, cmd, out) {
			return errNightEventUnsaved
		}
		return nil
	}
	var entry identity.AuditEntry
	audited := func() error {
		return h.deps.Identity.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
			if err := apply(ctx, tx); err != nil {
				return identity.AuditEntry{}, err
			}
			entry = issuer
			entry.Timestamp = now
			entry.Action = nightCommandAuditAction(cmd)
			entry.Target = out.result.ID
			entry.Kind = identity.AuditOutcome
			entry.OutcomeState = string(observation.StateCurrent)
			entry.OutcomeReason = out.outcome
			if out.auditParams != nil {
				entry.Params = out.auditParams
			}
			return entry, nil
		})
	}
	unaudited := func() error { return h.deps.NightSessions.InTx(ctx, apply) }

	eventUnsaved := false
	// A failed event ends its transaction: later writes could land without the earlier
	// ones. A failed commit may be the event's doing, so it also runs again without events.
	withoutFailedEvents := func(run func() error) error {
		err := run()
		if applied != nightOmitEvents && (errors.Is(err, errNightEventUnsaved) || errors.Is(err, store.ErrCommitFailed)) {
			eventUnsaved, applied = true, nightOmitEvents
			err = run()
		}
		return err
	}

	err := withoutFailedEvents(audited)
	var auditErr error
	if errors.Is(err, identity.ErrAuditWrite) {
		auditErr = err
		err = withoutFailedEvents(unaudited)
	}
	if errors.Is(err, errNightCommandRefused) {
		return nightCommandOutcome{}, problem, nil
	}
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}
	out.eventUnsaved = eventUnsaved
	if auditErr != nil {
		entry.Target = out.result.ID
		h.reportDegradedAttribution(now, entry, auditErr, degradedAttributionReasonAuditNeverBlocks)
		out.auditUnsaved = true
		out.result.AttributionDegraded = true
		if uerr := h.deps.NightSessions.MarkNightSessionAttributionDegraded(ctx, out.result.ID); uerr != nil {
			h.logWarn("failed to persist attributionDegraded on night session", "sessionId", out.result.ID, "error", uerr)
		}
	}
	return out, nil, nil
}

// --- per-command logic ---

// nightSyntheticInactiveSession is what a GET reports and every exempt
// command decides for when no session has EVER been created - never
// persisted.
func nightSyntheticInactiveSession(now time.Time) store.NightSessionRecord {
	return store.NightSessionRecord{State: nightStateInactive, StateEnteredAt: now}
}

// nightPrepareSiteTx is prepare-site's decide function. idempotencyKey,
// checked first, replays the original session rather than creating a
// second one.
// nightPrepareSiteTx is prepare-site's own tx-bound decide function,
// invoked by [handlers.nightPrepareSiteCommand] with gateObjectID/
// gateRevision already resolved and cleared against phase="prepare-site"
// interlocks OUTSIDE this transaction. gateObjectID is "" when that
// precheck determined no NEW epoch could possibly be created (an
// idempotent replay or an already-open session), in which case no
// consistency check runs here either. When gateObjectID is set, this
// still re-resolves the active configuration itself, inside the SAME
// transaction that persists the new session, and refuses rather than
// silently using stale interlock evidence if the two disagree, the
// identical race the pre-tx/short-tx split in
// [handlers.nightRunReadinessCommand] already accepts and names for the
// identical reason.
func (h *handlers) nightPrepareSiteTx(ctx context.Context, tx *store.Tx, now time.Time, current *store.NightSessionRecord, idempotencyKey, gateObjectID string, gateRevision int64) (nightCommandOutcome, *v1.Problem, error) {
	if idempotencyKey != "" {
		existing, err := tx.GetNightSessionByIdempotencyKey(ctx, idempotencyKey)
		if err == nil {
			return nightCommandOutcome{result: existing, outcome: nightOutcomeIdempotentNoOp}, nil, nil
		}
		if !errors.Is(err, store.ErrNightSessionNotFound) {
			return nightCommandOutcome{}, nil, err
		}
	}
	if current != nil && current.State != nightStateStopped {
		if current.State == nightStateFadingOut {
			p := nightStateRejectedProblem("The night is ending, so the site cannot be prepared yet. Run End session first.")
			return nightCommandOutcome{}, &p, nil
		}
		// Duplicate within the same preparation or active session:
		// idempotent no-op, never a second epoch (invariant 3).
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	}

	objectID, revision, problem, err := h.resolveActiveNightSessionConfigTx(ctx, tx)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}
	if problem != nil {
		return nightCommandOutcome{}, problem, nil
	}
	if gateObjectID != "" && (objectID != gateObjectID || revision != gateRevision) {
		p := nightNotReadyProblem("The night settings changed while Prepare site was running. Run Prepare site again.")
		return nightCommandOutcome{}, &p, nil
	}
	if check := nightShowMatch(ctx, tx, nil); check.cause != nil {
		return nightCommandOutcome{}, nil, check.cause
	} else if p := nightShowMatchRefusal(check); p != nil {
		return nightCommandOutcome{}, p, nil
	}

	rec := store.NightSessionRecord{
		ID: uuid.NewString(), ConfigObjectID: objectID, ConfigRevision: revision,
		State: nightStatePreparing, StateEnteredAt: now, PrepareSiteIdempotencyKey: idempotencyKey,
	}
	return nightCommandOutcome{result: rec, outcome: nightOutcomeApplied, persist: "create"}, nil, nil
}

// nightPrepareSiteCommand is prepare-site's own top-level entry, mirroring
// [handlers.nightRunReadinessCommand]'s shape: any interlock evidence
// read for phase "prepare-site" must dispatch live and OUTSIDE any store
// transaction, since prepare-site's own persist step already holds the
// store's one connection ([handlers.nightRunGated] wraps
// [handlers.nightPrepareSiteTx] in one transaction). An idempotent
// replay or an already-open session creates no new epoch, so it consults
// no interlock at all: nothing is being "entered."
func (h *handlers) nightPrepareSiteCommand(ctx context.Context, now time.Time, issuer identity.AuditEntry, idempotencyKey string, overrides []nightInterlockOverrideRequest, callerHasOverrideScope, stopFPPPlayback bool) (nightCommandOutcome, *v1.Problem, error) {
	current, hasCurrent, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}

	willAttemptNewEpoch := !hasCurrent || current.State == nightStateStopped
	if willAttemptNewEpoch && idempotencyKey != "" {
		if _, err := h.deps.NightSessions.GetNightSessionByIdempotencyKey(ctx, idempotencyKey); err == nil {
			willAttemptNewEpoch = false
		} else if !errors.Is(err, store.ErrNightSessionNotFound) {
			return nightCommandOutcome{}, nil, err
		}
	}

	var gateObjectID string
	var gateRevision int64
	var overrideAuditParams []map[string]any
	var newEpochPayload config.NightSessionPayload
	if willAttemptNewEpoch {
		objectID, revision, payload, problem, err := h.nightResolveActiveConfigForGate(ctx)
		if err != nil {
			return nightCommandOutcome{}, nil, err
		}
		if problem != nil {
			return nightCommandOutcome{}, problem, nil
		}
		if check := nightShowMatch(ctx, h.deps.Config, nil); check.cause != nil {
			return nightCommandOutcome{}, nil, check.cause
		} else if p := nightShowMatchRefusal(check); p != nil {
			return nightCommandOutcome{}, p, nil
		}
		dispatchCtx, cancel := nightBoundInterlockDispatch(ctx)
		gate := h.nightLiveEvaluatePhaseGate(dispatchCtx, payload, config.NightInterlockPhasePrepareSite, overrides, callerHasOverrideScope)
		cancel()
		if len(gate.Withheld) > 0 {
			p := nightInterlockRefusal(config.NightInterlockPhasePrepareSite, gate.Withheld)
			return nightCommandOutcome{}, &p, nil
		}
		gateObjectID, gateRevision = objectID, revision
		newEpochPayload = payload
		if len(gate.Overridden) > 0 {
			overrideAuditParams = nightInterlockOverrideAuditParams(gate.Overridden)
		}
	}

	out, problem, err := h.nightRunGated(ctx, now, nightCommandPrepareSite, issuer, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		if cur != nil && cur.Degraded && cur.State != nightStateStopped {
			p := nightAmbiguousProblem(nightDegradedDetail(cur.DegradedReason))
			return nightCommandOutcome{}, &p, nil
		}
		out, problem, err := h.nightPrepareSiteTx(ctx, tx, now, cur, idempotencyKey, gateObjectID, gateRevision)
		if err == nil && problem == nil && len(overrideAuditParams) > 0 {
			out.auditParams = map[string]any{"interlockOverrides": overrideAuditParams}
		}
		return out, problem, err
	})
	// Item 3: prepare-site is where this coordinator gets the site into a
	// known state, so a genuinely NEW epoch (never an idempotent replay or
	// an already-open session - see nightPrepareSiteTx) resets every
	// announcement cue's own audio session. Only after nightRunGated has
	// durably committed the new session: this dispatches live, WARN AND
	// PROCEED (nightResetAnnouncementSessionsAtPrepareSite's own doc
	// comment), and must never affect whether prepare-site itself
	// succeeded.
	if err == nil && problem == nil && out.outcome == nightOutcomeApplied {
		h.stopNodeAudioTests(context.WithoutCancel(ctx))
		h.nightResetAnnouncementSessionsAtPrepareSite(ctx, now, out.result, newEpochPayload)
		h.nightRunPrepareSiteActions(ctx, out.result, newEpochPayload)
	}
	if err == nil && problem == nil && stopFPPPlayback {
		// Only a prepare-site that actually prepared the night may stop
		// FPP: on an open session FPP may be playing the night's own show.
		if out.outcome == nightOutcomeApplied {
			out.reason = h.nightStopFPPAtPrepareSite(ctx, now, issuer, idempotencyKey, out.result)
		} else {
			out.reason = nightPrepareSiteAlreadyPreparedReason
		}
	}
	return out, problem, err
}

// nightAnnouncementResetAtPrepareSiteBudget bounds, to at most itself
// plus one in-flight audioCommandConfirmDeadline, the TOTAL real
// wall-clock time nightResetAnnouncementSessionsAtPrepareSite's own pass
// may add to prepare-site, regardless of how many distinct announcement
// sessions the active night.session configures. Checked BEFORE each
// distinct session's own audio.session.clear
// (nightResetAnnouncementCueSessionOnce), not derived from ctx: that
// dispatch (executeAudioSessionDispatch) awaits its result on
// context.WithoutCancel(ctx) (audiodispatch.go's own "bgCtx cutover" —
// deliberate, so a caller walking away can never abort a dispatch that is
// already durably recorded), so nightBoundInterlockDispatch's own ctx
// deadline cannot cut a stalled await short here the way it can for a
// live interlock read elsewhere in this file. Without this, an
// unreachable node costs this pass a full audioCommandConfirmDeadline
// (15s) PER distinct session, unbounded by session count.
//
// Read from h.now(), so a test drives the budget by advancing Options.Clock;
// a clock that never advances only means the budget never runs out.
//
// A var, not a const, so a test can drive it to prove the bound the way
// nightInterlockAggregateDispatchBudget already is.
var nightAnnouncementResetAtPrepareSiteBudget = 2 * audioCommandConfirmDeadline

// nightResetAnnouncementSessionsAtPrepareSite issues Item 3's reset: an
// audio.session.clear against every announcement cue's own audio session
// in the epoch just opened, so a node still holding whatever a PREVIOUS
// night session left cannot make this session's first announcement play
// against stale desired state. This runs at prepare-site, never at
// run-readiness - readiness is a verification step and must stay free of
// side effects (nightRunReadinessCommand's own doc comment); prepare-site
// is already the "get the site into a known state" moment.
//
// WARN AND PROCEED, BOUNDED: the night must never block on an unreachable
// node, and proceeding here is not free. This pass adds at most
// nightAnnouncementResetAtPrepareSiteBudget plus one in-flight
// audioCommandConfirmDeadline to prepare-site's own latency - never more,
// because the budget is checked before each dispatch and a dispatch
// already under way is never interrupted - regardless of how many
// announcement sessions are configured: once the budget is spent, every
// remaining distinct (node, session) pair is SKIPPED rather than
// dispatched. A skipped session keeps whatever a previous night session
// left on its node until a later prepare-site, or until the night loop's
// own per-cycle clear reaches it once that cue actually runs. Every
// failure here - skipped, unacknowledged, or refused - only logs a
// warning and continues; none is ever returned to the caller, and none
// is ever a reason to fail prepare-site itself.
//
// No node-reported revision is read or trusted here (RULED: deriving the
// floor from what the node currently reports computes desired state from
// observed state and fails exactly when the node is unreachable, per
// nightAnnouncementRevisions's own doc comment). The revision this clear
// carries is computed the SAME way the night loop's own per-cycle clear
// is (nightAnnouncementRevisions over the persisted audio_sessions row),
// so this reset counts as that floor's next advance rather than a second,
// disagreeing source of truth for the same session.
func (h *handlers) nightResetAnnouncementSessionsAtPrepareSite(ctx context.Context, now time.Time, rec store.NightSessionRecord, payload config.NightSessionPayload) {
	dispatchCtx, cancel := nightBoundInterlockDispatch(ctx)
	defer cancel()
	budgetDeadline := h.now().Add(nightAnnouncementResetAtPrepareSiteBudget)
	seen := map[string]bool{}
	skipped := 0
	for _, cue := range payload.EnterShow.Cues {
		skipped += h.nightResetAnnouncementCueSessionOnce(dispatchCtx, now, rec, cue, seen, budgetDeadline)
	}
	for _, cue := range payload.EnterResting.Cues {
		skipped += h.nightResetAnnouncementCueSessionOnce(dispatchCtx, now, rec, cue, seen, budgetDeadline)
	}
	for _, cue := range nightCustomEndOfNightCues(payload) {
		skipped += h.nightResetAnnouncementCueSessionOnce(dispatchCtx, now, rec, cue, seen, budgetDeadline)
	}
	if skipped > 0 {
		h.logWarn("night loop: prepare-site: announcement session reset budget exhausted; skipping the rest so prepare-site is never blocked on an unreachable node - each skipped session keeps whatever a previous night session left until a later prepare-site or the night loop's own per-cycle clear reaches it",
			"sessionId", rec.ID, "skipped", skipped, "budget", nightAnnouncementResetAtPrepareSiteBudget)
	}
}

// nightResetAnnouncementCueSessionOnce resolves cue's own announcement
// session, if any, and clears it - skipping a (node, session) pair
// already reset this pass so a cue reused across enterShow/enterResting
// (or two cues bound to the same session) never dispatches the same
// clear twice. Also skips - and reports as skipped via its own return
// value - a pair reached after budgetDeadline: see
// nightAnnouncementResetAtPrepareSiteBudget's own doc comment for why
// that check happens here, against h.now(), rather than through
// ctx.
func (h *handlers) nightResetAnnouncementCueSessionOnce(ctx context.Context, now time.Time, rec store.NightSessionRecord, cue config.NightSessionCue, seen map[string]bool, budgetDeadline time.Time) (skipped int) {
	target, _, ok := h.nightAnnouncementSessionTarget(ctx, rec, cue)
	if !ok {
		return 0
	}
	for _, nodeID := range target.AudioNodeIDs {
		skipped += h.nightResetAnnouncementNodeSessionOnce(ctx, now, rec, cue, nodeID, target.AudioSessionID, seen, budgetDeadline)
	}
	return skipped
}

// nightResetAnnouncementNodeSessionOnce is
// [handlers.nightResetAnnouncementCueSessionOnce]'s own per-node body: one
// (node, session) pair's own reset, skipped independently of every other
// node's own outcome or budget standing.
func (h *handlers) nightResetAnnouncementNodeSessionOnce(ctx context.Context, now time.Time, rec store.NightSessionRecord, cue config.NightSessionCue, nodeID, sessionID string, seen map[string]bool, budgetDeadline time.Time) (skipped int) {
	key := nodeID + "/" + sessionID
	if seen[key] {
		return 0
	}
	seen[key] = true

	if !h.now().Before(budgetDeadline) {
		return 1
	}

	persisted := h.nightAudioSessionPersistedRevision(ctx, nodeID, sessionID)
	clearRevision, _, _ := nightAnnouncementRevisions(persisted)
	idemKey := fmt.Sprintf("night-prepare-site-reset:%s:%s:%s", rec.ID, nodeID, sessionID)
	result, problem, err := h.executeAudioSessionDispatch(ctx, now, AudioDispatchInput{
		Action: "audio.session.clear", NodeID: nodeID, SessionID: sessionID,
		Params: map[string]any{
			"sessionId": sessionID, "invocationId": idemKey, "revision": uint64(clearRevision),
		},
		Revision: uint64(clearRevision), IdempotencyKey: idemKey,
		IssuerID: "night-controller", IssuerName: "night controller",
	})
	if err != nil {
		h.logWarn("night loop: prepare-site: announcement session reset was not acknowledged", "sessionId", sessionID, "nodeId", nodeID, "cue", cue.Name, "error", err)
		return
	}
	if problem != nil {
		h.logWarn("night loop: prepare-site: announcement session reset was refused", "sessionId", sessionID, "nodeId", nodeID, "cue", cue.Name, "reason", problem.Detail)
		return
	}
	if nightAudioCueOutcome(result.Outcome) != nightCueOutcomeConfirmed {
		h.logWarn("night loop: prepare-site: announcement session reset did not confirm", "sessionId", sessionID, "nodeId", nodeID, "cue", cue.Name, "outcome", result.Outcome, "reason", result.Reason)
	}
	return 0
}

// nightResolveActiveConfigForGate is [handlers.resolveActiveNightSessionConfigTx]'s
// non-tx twin, for [handlers.nightPrepareSiteCommand]'s own pre-transaction
// interlock precheck: a plain read, never held alongside the store's one
// connection the way [handlers.nightPrepareSiteTx]'s own resolution
// (inside the transaction) already is. Also returns the decoded payload,
// since the precheck needs it and re-decoding it a second time inside the
// transaction would be wasted work for the common case where nothing
// changed in between.
func (h *handlers) nightResolveActiveConfigForGate(ctx context.Context) (objectID string, revision int64, payload config.NightSessionPayload, problem *v1.Problem, err error) {
	activeObj, aerr := h.deps.Config.GetConfigObject(ctx, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID)
	if aerr != nil {
		if errors.Is(aerr, store.ErrConfigObjectNotFound) {
			p := nightNotReadyProblem(nightNoDefinitionReason)
			return "", 0, config.NightSessionPayload{}, &p, nil
		}
		return "", 0, config.NightSessionPayload{}, nil, aerr
	}
	if activeObj.CurrentRevision == 0 {
		p := nightNotReadyProblem(nightNoDefinitionReason)
		return "", 0, config.NightSessionPayload{}, &p, nil
	}
	activeRev, aerr := h.deps.Config.GetConfigRevision(ctx, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID, activeObj.CurrentRevision)
	if aerr != nil {
		return "", 0, config.NightSessionPayload{}, nil, aerr
	}
	var activePayload config.NightSessionActivePayload
	if err := jsonUnmarshalStrict(activeRev.PayloadJSON, &activePayload); err != nil {
		return "", 0, config.NightSessionPayload{}, nil, fmt.Errorf("api: decode night.session.active payload: %w", err)
	}
	if activePayload.Session == "" {
		p := nightNotReadyProblem(nightNoDefinitionReason)
		return "", 0, config.NightSessionPayload{}, &p, nil
	}

	obj, oerr := h.deps.Config.GetConfigObject(ctx, config.NightSessionConfigKind, activePayload.Session)
	if oerr != nil || obj.CurrentRevision == 0 {
		if oerr != nil && !errors.Is(oerr, store.ErrConfigObjectNotFound) {
			return "", 0, config.NightSessionPayload{}, nil, oerr
		}
		p := nightNotReadyProblem(fmt.Sprintf("The active night definition %s no longer exists. Activate another, then run Prepare site.", activePayload.Session))
		return "", 0, config.NightSessionPayload{}, &p, nil
	}
	rev, rerr := h.deps.Config.GetConfigRevision(ctx, config.NightSessionConfigKind, activePayload.Session, obj.CurrentRevision)
	if rerr != nil {
		return "", 0, config.NightSessionPayload{}, nil, rerr
	}
	var sessionPayload config.NightSessionPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &sessionPayload); err != nil {
		return "", 0, config.NightSessionPayload{}, nil, fmt.Errorf("api: decode night.session payload: %w", err)
	}
	return activePayload.Session, obj.CurrentRevision, sessionPayload, nil, nil
}

// nightStartPreshow gates phase="start-preshow" against the most recent
// TRUSTED readiness result ([handlers.nightGatePhaseTx]): a live
// dispatch is not safe here, since this decide function already runs
// inside nightRunGated's own transaction.
func (h *handlers) nightStartPreshow(ctx context.Context, tx *store.Tx, now time.Time, current *store.NightSessionRecord, overrides []nightInterlockOverrideRequest, callerHasOverrideScope bool) (nightCommandOutcome, *v1.Problem, error) {
	if current == nil {
		p := nightStateRejectedProblem("Prepare site has not run since the last preshow. Run Prepare site first.")
		return nightCommandOutcome{}, &p, nil
	}
	switch current.State {
	case nightStatePreparing:
		if p, err := h.nightPinnedShowMatchTx(ctx, tx, *current); err != nil || p != nil {
			return nightCommandOutcome{}, p, err
		}
		gateProblem, auditParams := h.nightGatePhaseTx(ctx, tx, now, *current, config.NightInterlockPhaseStartPreshow, overrides, callerHasOverrideScope)
		if gateProblem != nil {
			return nightCommandOutcome{}, gateProblem, nil
		}
		next := *current
		next.State = nightStatePreshow
		next.StateEnteredAt = now
		out := nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update"}
		if len(auditParams) > 0 {
			out.auditParams = map[string]any{"interlockOverrides": auditParams}
		}
		return out, nil, nil
	case nightStatePreshow, nightStateTransitionToShow, nightStateLive, nightStateTransitionToResting, nightStateRestingIntershow, nightStateEndOfNightResting:
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	default: // fading-out, stopped
		p := nightStateRejectedProblem("Prepare site has not run since the last preshow. Run Prepare site first.")
		return nightCommandOutcome{}, &p, nil
	}
}

// nightStartNightTx encodes RESTING-MODE.md §4.4's table exactly, plus
// Track F seam F6's own interlock gate for phase "start-night": a
// "block" rule for that phase currently withholding it (per the SAME
// stored readiness result the freshness check just accepted) refuses
// start-night unless every withholding rule is covered by a valid,
// authorized override in interlockOverrides.
//
// skipEnterShowLead, when true, is the operator's own request to start a
// late night without waiting out the enterShow lead (see boundaryE
// below): an announcement still dispatches, but the show itself launches
// immediately rather than the usual lead later.
func (h *handlers) nightStartNightTx(ctx context.Context, tx *store.Tx, now time.Time, current *store.NightSessionRecord, interlockOverrides []nightInterlockOverrideRequest, callerHasOverrideScope bool, skipEnterShowLead bool) (nightCommandOutcome, *v1.Problem, error) {
	if current == nil {
		p := nightNotReadyProblem("The night is not prepared. Run Prepare site, Run readiness and Start preshow first.")
		return nightCommandOutcome{}, &p, nil
	}
	switch current.State {
	case nightStatePreshow:
		if p, err := h.nightPinnedShowMatchTx(ctx, tx, *current); err != nil || p != nil {
			return nightCommandOutcome{}, p, err
		}
		readiness, err := tx.GetLatestNightReadiness(ctx, current.ID)
		if err != nil {
			if err == store.ErrNightReadinessNotFound {
				p := nightNotReadyProblem(nightReadinessNotRunReason)
				return nightCommandOutcome{}, &p, nil
			}
			return nightCommandOutcome{}, nil, err
		}
		if readiness.EpochID != current.ID {
			p := nightNotReadyProblem("Readiness ran before the site was last prepared. Run readiness again, then Start night.")
			return nightCommandOutcome{}, &p, nil
		}
		// Wall-clock, not monotonic: an NTP step backwards can trip the
		// negative-age branch and reject start-night. That is the safe
		// direction and is deliberately left as-is.
		age := now.Sub(readiness.CompletedAt)
		if age < 0 || age > h.nightReadinessMaxAge {
			p := nightNotReadyProblem("The readiness result is too old to start on. Run readiness again, then Start night.")
			return nightCommandOutcome{}, &p, nil
		}

		payload, err := h.getPinnedNightSessionPayloadTx(ctx, tx, *current)
		if err != nil {
			return nightCommandOutcome{}, nil, err
		}
		var storedChecks []v1.NightReadinessCheck
		_ = json.Unmarshal([]byte(readiness.ChecksJSON), &storedChecks)
		gate := nightEvaluatePhaseInterlockGate(payload, config.NightInterlockPhaseStartNight, nightDecodeWireChecks(storedChecks), age, interlockOverrides, callerHasOverrideScope)
		if len(gate.Withheld) > 0 {
			p := nightInterlockRefusal(config.NightInterlockPhaseStartNight, gate.Withheld)
			return nightCommandOutcome{}, &p, nil
		}

		next := *current
		next.StopHold = nil
		next.State = nightStateTransitionToShow
		next.StateEnteredAt = now
		next.ArmedShowID = uuid.NewString()
		next.ShowCommitted = false
		next.Cycle = current.Cycle + 1
		next.ContentAnchorJSON = ""
		// Pre-show's resting playback has no end to lead from, so E is
		// placed the transition lead ahead of now: the largest enterShow
		// cue lead or the lights fade-out ([nightTransitionLeadMs]). With
		// neither the show launches immediately. skipEnterShowLead is the
		// operator's own request to skip that wait for a late start.
		lead := time.Duration(nightTransitionLeadMs(payload)) * time.Millisecond
		if skipEnterShowLead {
			lead = 0
		}
		boundaryE := now.Add(lead)
		// LastTickAt is the clock-jump guard's own checkpoint
		// (nightboundary.go's nightBoundary doc comment, nightloop.go's
		// resync branch): it must read "now", the instant this was
		// committed, never boundaryE itself - a future LastTickAt trips
		// the guard's backstep check on the very next tick for any lead
		// past nightClockBackstepTolerance, discarding this Reason for
		// "resynchronized after a clock discontinuity" on a healthy
		// clock.
		lastTick := now
		reason := "The show starts at this time."
		next.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, Reason: reason})
		out := nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update"}
		if len(gate.Overridden) > 0 {
			out.auditParams = map[string]any{"interlockOverrides": nightInterlockOverrideAuditParams(gate.Overridden)}
		}
		return out, nil, nil
	case nightStateRestingIntershow, nightStateTransitionToShow, nightStateLive, nightStateTransitionToResting:
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	case nightStateEndOfNightResting:
		p := nightStateRejectedProblem("The night is ending, so no new show starts. Run Prepare site for the next night.")
		return nightCommandOutcome{}, &p, nil
	case nightStateFadingOut, nightStateStopped:
		p := nightStateRejectedProblem("This night has closed. Run Prepare site, Run readiness and Start preshow again.")
		return nightCommandOutcome{}, &p, nil
	default: // preparing
		p := nightNotReadyProblem("The night is not ready to start. Run readiness, then Start preshow.")
		return nightCommandOutcome{}, &p, nil
	}
}

// nightStartNightCommand is start-night's own top-level entry, mirroring
// [handlers.nightPrepareSiteCommand] and [handlers.nightRunReadinessCommand]'s
// own shape: it may dispatch live evidence, outside any store transaction,
// before entering the transaction [handlers.nightRunGated] wraps
// [handlers.nightStartNightTx] in.
//
// Ordinarily nothing here dispatches anything: no current session, every
// state but preshow, a missing readiness result, a prior epoch's
// readiness result, and an already-fresh readiness result are all still
// decided entirely inside nightStartNightTx's own transaction, unchanged.
// The one case this adds is a preshow epoch whose own trusted readiness
// result has gone stale (age past h.nightReadinessMaxAge, and never the
// negative-age clock-step case, which stays nightStartNightTx's own
// refusal exactly as before), the bug this seam fixes: a pre-show of one
// to two hours is the normal case, and refusing outright once a
// maximum-age measured in minutes had passed made that normal case fail.
// This runs a fresh run-readiness pass instead, live and outside this
// transaction for the identical reason
// [handlers.nightRunReadinessCommand]'s own doc comment gives, mirroring
// exactly what an operator re-running run-readiness by hand before
// retrying start-night would produce, including that command's own audit
// entry and its own phase="run-readiness" interlock gate. A fresh pass
// that itself refuses or errors is reported here as THAT failure, never
// the staleness message it replaced; a fresh pass that succeeds leaves a
// new, zero-age readiness result for nightStartNightTx's own unchanged
// age and phase="start-night" gate checks to evaluate next.
//
// This pre-check reads current state and the stored readiness result
// without a transaction, so a concurrent write can race it exactly the
// way nightPrepareSiteTx's own doc comment already names and accepts:
// nightStartNightTx re-reads both, inside its own transaction, before
// acting on either.
func (h *handlers) nightStartNightCommand(ctx context.Context, now time.Time, issuer identity.AuditEntry, interlockOverrides []nightInterlockOverrideRequest, callerHasOverrideScope bool, skipEnterShowLead bool) (nightCommandOutcome, *v1.Problem, error) {
	current, hasCurrent, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}
	if hasCurrent && !current.Degraded && current.State == nightStatePreshow {
		readiness, rerr := h.deps.NightSessions.GetLatestNightReadiness(ctx, current.ID)
		switch {
		case rerr == nil && readiness.EpochID == current.ID:
			age := now.Sub(readiness.CompletedAt)
			if age > 0 && age > h.nightReadinessMaxAge {
				if _, problem, err := h.nightRunReadinessCommand(ctx, now, issuer, nightOmitApplied, interlockOverrides, callerHasOverrideScope, nightTrackLengthReuse); err != nil {
					return nightCommandOutcome{}, nil, err
				} else if problem != nil {
					return nightCommandOutcome{}, problem, nil
				}
			}
		case rerr != nil && !errors.Is(rerr, store.ErrNightReadinessNotFound):
			return nightCommandOutcome{}, nil, rerr
		}
	}

	return h.nightRunGated(ctx, now, nightCommandStartNight, issuer, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		if cur != nil && cur.Degraded && cur.State != nightStateStopped {
			p := nightAmbiguousProblem(nightDegradedDetail(cur.DegradedReason))
			return nightCommandOutcome{}, &p, nil
		}
		return h.nightStartNightTx(ctx, tx, now, cur, interlockOverrides, callerHasOverrideScope, skipEnterShowLead)
	})
}

func (h *handlers) nightRequestFinalShow(now time.Time, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
	if current == nil {
		p := nightStateRejectedProblem("No night is prepared or running, so there is no final show to request. Run Prepare site.")
		return nightCommandOutcome{}, &p, nil
	}
	switch current.State {
	case nightStateLive, nightStateRestingIntershow, nightStatePreshow, nightStateTransitionToShow, nightStateTransitionToResting:
		if current.FinalShowRequested {
			return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
		}
		next := *current
		next.FinalShowRequested = true
		t := now
		next.FinalShowRequestedAt = &t
		return nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update"}, nil, nil
	case nightStateEndOfNightResting, nightStateFadingOut, nightStateStopped:
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	default: // preparing
		p := nightStateRejectedProblem("No night is prepared or running, so there is no final show to request. Run Prepare site.")
		return nightCommandOutcome{}, &p, nil
	}
}

// applyNightShutdownEffect is fade-out-night's and power-down-
// presentation's shared core: close admission, record the (monotonic)
// shutdown intent, and either defer (a live or already-committed show
// finishes first - RESTING-MODE.md §7.1.1) or enter the fade/shutdown
// path. It never reaches stopped on its own: stopped requires an issued
// FPP stop and fresh idle evidence, which the night loop's own
// fading-out tick owns (nightshutdown.go).
//
// force, when true, skips the deferral entirely and always enters the
// fade/shutdown path immediately, even from nightStateLive. The emergency-stop feature's own
// emergency-stop level 2 is the one caller that sets it: RESTING-MODE.md's
// own words ("Only an explicitly configured and invoked emergency/force
// operation may interrupt playback or remove power immediately") and
// end-session's existing precedent (nightEndSessionDecide, never deferred,
// never interlocked) both already carve out exactly this case: an
// operator's own explicit emergency command is what ADR-038 reserves the
// exception for, and playout has already been stopped immediately by the
// caller before this ever runs.
//
// Every call site passes [nightShutdownOrdinary] or [nightShutdownForced],
// never a bare true/false literal. That is this repo's own convention for
// a bool this shape (see callerHasOverrideScope, threaded through roughly
// ten signatures in this same file and nightinterlock.go): a bare bool
// TYPE, never a named bool type (none exists anywhere in this repo), but
// always a named value at the call site, so a reader never has to look up
// what a literal true or false means here.
// nightShowStartUnconfirmed is true when the show playlist was started but
// FPP never reported it playing, so there is no show for a shutdown to wait on.
func nightShowStartUnconfirmed(rec store.NightSessionRecord, now time.Time) bool {
	a, ok := decodeNightContentAnchor(rec.ContentAnchorJSON)
	return ok && a.Purpose == nightAnchorPurposeShow && nightStartUnconfirmed(a, now)
}

func applyNightShutdownEffect(now time.Time, rec store.NightSessionRecord, intent string, force bool) (store.NightSessionRecord, bool) {
	changed := false
	if !rec.AdmissionClosed {
		rec.AdmissionClosed = true
		t := now
		rec.AdmissionClosedAt = &t
		changed = true
	}
	if nightShutdownIntentRank(intent) > nightShutdownIntentRank(rec.ShutdownIntent) {
		rec.ShutdownIntent = intent
		changed = true
	}

	deferring := !force && (rec.State == nightStateLive || (rec.State == nightStateTransitionToShow && rec.ShowCommitted && !nightShowStartUnconfirmed(rec, now)))
	switch {
	case rec.State == nightStateFadingOut || rec.State == nightStateStopped:
		// Nothing left to fade.
	case deferring:
		if !rec.FinalShowRequested {
			rec.FinalShowRequested = true
			t := now
			rec.FinalShowRequestedAt = &t
			changed = true
		}
	default: // preparing, preshow, uncommitted transition-to-show, transition-to-resting, resting-intershow, end-of-night-resting
		rec.ArmedShowID = ""
		rec.ShowCommitted = false
		rec.StopHold = nil
		rec.State = nightStateFadingOut
		rec.StateEnteredAt = now
		rec.ContentAnchorJSON = ""
		rec.BoundaryJSON = encodeNightBoundary(nightBoundary{
			State:  nightBoundaryStateInvalid,
			Reason: "A shutdown was requested, so the next show start was cancelled.",
		})
		changed = true
	}
	return rec, changed
}

// nightFadeOutNightCommand is fade-out-night's own top-level entry,
// mirroring nightPrepareSiteCommand and nightRunReadinessCommand: its own
// phase="fade-out-night" interlock evidence is dispatched LIVE, at the
// instant this command runs, outside any transaction.
//
// This replaces an earlier stored-readiness gate for the identical
// reason prepare-site and run-readiness already dispatch live: a night
// runs for hours and run-readiness runs once, near the start, so by the
// time fade-out-night or power-down-presentation actually runs, a
// stored-evidence gate almost always finds no trusted result at all
// (nightTrustedReadinessChecksTx discards anything older than
// h.nightReadinessMaxAge) and reports every rule "evidence unavailable"
// regardless of what is actually true at the site. On these two phases
// specifically that is a genuine trap, not a conservative default: with
// onUnavailable "block" the rule withholds forever, and with
// onUnavailable "allow" it is silently inert, since "unavailable" was
// the only condition it could ever see. Reviewer-confirmed, this
// review round: live dispatch removes the trap instead of papering over
// it.
//
// A "block" rule can still make this command refuse if the site
// genuinely reports condition-false, or if its own signal is
// unreachable and it declares onUnavailable: block. Neither can strand
// the night: nightsitecontrol.go's own write-time validation now refuses
// a "block" rule on this phase that declares overridePolicy: none, so
// every such rule has an authorized-operator override path, and
// end-session (a wholly separate decide path, declared for no interlock
// phase) always reaches stopped regardless.
func (h *handlers) nightFadeOutNightCommand(ctx context.Context, now time.Time, issuer identity.AuditEntry, attributionDegraded *bool, overrides []nightInterlockOverrideRequest, callerHasOverrideScope bool) (nightCommandOutcome, *v1.Problem, error) {
	current, hasCurrent, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}
	if !hasCurrent {
		return h.nightRunExempt(ctx, now, nightCommandFadeOutNight, issuer, attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightFadeOutNightApply(cur, now, nil)
		})
	}

	heldForFallback := h.nightSessionPlayerHeld(ctx, now, current)
	_, changed := applyNightShutdownEffect(now, current, "fade-out", nightShutdownOrdinary)
	var overrideAuditParams []map[string]any
	if changed {
		payload, err := h.getPinnedNightSessionPayload(ctx, current)
		if err != nil {
			return nightCommandOutcome{}, nil, err
		}
		dispatchCtx, cancel := nightBoundInterlockDispatch(ctx)
		gate := h.nightLiveEvaluatePhaseGate(dispatchCtx, payload, config.NightInterlockPhaseFadeOutNight, overrides, callerHasOverrideScope)
		cancel()
		if len(gate.Withheld) > 0 {
			p := nightInterlockRefusal(config.NightInterlockPhaseFadeOutNight, gate.Withheld)
			return nightCommandOutcome{}, &p, nil
		}
		if len(gate.Overridden) > 0 {
			overrideAuditParams = nightInterlockOverrideAuditParams(gate.Overridden)
		}
	}

	// The interlock decision above is NOT re-validated against a fresh
	// read here, unlike prepare-site's own identical-looking precheck:
	// prepare-site's own race is about which CONFIGURATION revision gets
	// pinned, which can genuinely change between the precheck and the
	// transaction. A running session's own interlocks are pinned once,
	// at prepare-site time, and never change for the life of the
	// session, so the only thing that can move between this precheck and
	// the transaction below is the session's own lifecycle state, and
	// nightFadeOutNightApply already recomputes applyNightShutdownEffect
	// fresh from whatever that state actually is when the transaction
	// runs, idempotently no-op'ing if nothing is left to do. Refusing on
	// a state-only mismatch here would rediscover the exact defect a
	// concurrency test already guards: fade-out-night must never be lost
	// to a race with another command.
	return h.nightRunExempt(ctx, now, nightCommandFadeOutNight, issuer, attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		return h.nightFadeOutNightApply(nightDropUnlaunchedShowForHold(cur, heldForFallback), now, overrideAuditParams)
	})
}

// nightFadeOutNightApply is the tx-bound apply step, gate-free: every
// interlock decision has already been made by
// [handlers.nightFadeOutNightCommand] before this runs.
func (h *handlers) nightFadeOutNightApply(current *store.NightSessionRecord, now time.Time, overrideAuditParams []map[string]any) (nightCommandOutcome, *v1.Problem, error) {
	if current == nil {
		return nightCommandOutcome{result: nightSyntheticInactiveSession(now), outcome: nightOutcomeIdempotentNoOp}, nil, nil
	}
	next, changed := applyNightShutdownEffect(now, *current, "fade-out", nightShutdownOrdinary)
	if !changed {
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	}
	out := nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update"}
	if len(overrideAuditParams) > 0 {
		out.auditParams = map[string]any{"interlockOverrides": overrideAuditParams}
	}
	return out, nil, nil
}

// nightPowerPhaseConfiguredNotDispatched marks a configured
// presentationPowerOff whose removal sequence (nightpoweroff.go) has not
// yet reached a terminal outcome; nightAdvancePowerOff overwrites
// rec.PowerPhase with the final one once it has.
const nightPowerPhaseConfiguredNotDispatched = "configured_not_dispatched"

// nightPowerDownPresentationCommand is power-down-presentation's own
// top-level entry, mirroring [handlers.nightFadeOutNightCommand]: its own
// phase="power-down-presentation" interlock evidence is dispatched LIVE,
// at the instant this command runs, outside any transaction, for the
// identical staleness reason that function's own doc comment states in
// full.
//
// Invariant 6, extended by Track F seam F6: with no power configuration,
// reaching stopped still records "not_configured" for the optional
// phase; with siteControl.presentationPowerOff configured, it records
// [nightPowerPhaseConfiguredNotDispatched] instead of a false claim. That
// resolution is purely bookkeeping (never a dispatch of its own) and is
// never gated: only the FIRST call that actually closes admission or
// raises the shutdown intent consults the interlock.
//
// force, the operator's forced power down, skips waiting for a live show
// and the fade, but is gated by the same interlocks as an ordinary one.
func (h *handlers) nightPowerDownPresentationCommand(ctx context.Context, now time.Time, issuer identity.AuditEntry, attributionDegraded *bool, overrides []nightInterlockOverrideRequest, callerHasOverrideScope, force bool) (nightCommandOutcome, *v1.Problem, error) {
	current, hasCurrent, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}
	if !hasCurrent {
		return h.nightRunExempt(ctx, now, nightCommandPowerDownPresentation, issuer, attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightPowerDownPresentationApply(ctx, tx, cur, now, nil, nightShutdownOrdinary)
		})
	}
	if current.State == nightStateStopped && current.PowerPhase != "" {
		return h.nightRunExempt(ctx, now, nightCommandPowerDownPresentation, issuer, attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
			return h.nightPowerDownPresentationApply(ctx, tx, cur, now, nil, nightShutdownOrdinary)
		})
	}

	heldForFallback := h.nightSessionPlayerHeld(ctx, now, current)
	_, shutdownChanged := applyNightShutdownEffect(now, current, "power-down", force)
	var overrideAuditParams []map[string]any
	if shutdownChanged || (force && current.State != nightStateStopped) {
		payload, err := h.getPinnedNightSessionPayload(ctx, current)
		if err != nil {
			return nightCommandOutcome{}, nil, err
		}
		dispatchCtx, cancel := nightBoundInterlockDispatch(ctx)
		gate := h.nightLiveEvaluatePhaseGate(dispatchCtx, payload, config.NightInterlockPhasePowerDownPresentation, overrides, callerHasOverrideScope)
		cancel()
		if len(gate.Withheld) > 0 {
			p := nightInterlockRefusal(config.NightInterlockPhasePowerDownPresentation, gate.Withheld)
			return nightCommandOutcome{}, &p, nil
		}
		if len(gate.Overridden) > 0 {
			overrideAuditParams = nightInterlockOverrideAuditParams(gate.Overridden)
		}
	}

	// See nightFadeOutNightCommand's own identical comment: this
	// session's own interlocks are pinned at prepare-site time and never
	// change, so only the session's own lifecycle state can move between
	// this precheck and the transaction below, and
	// nightPowerDownPresentationApply already recomputes fresh from
	// whatever that state actually is.
	return h.nightRunExempt(ctx, now, nightCommandPowerDownPresentation, issuer, attributionDegraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, cur *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		if force {
			return h.nightPowerDownPresentationApplyWith(ctx, tx, nightDropUnlaunchedShowForHold(cur, heldForFallback), now, overrideAuditParams, nightShutdownForced, nightPowerDownSkipFade)
		}
		return h.nightPowerDownPresentationApply(ctx, tx, nightDropUnlaunchedShowForHold(cur, heldForFallback), now, overrideAuditParams, nightShutdownOrdinary)
	})
}

// nightPowerDownPresentationApply is the tx-bound apply step, gate-free:
// every interlock decision on the shutdown transition itself has already
// been made by [handlers.nightPowerDownPresentationCommand] before this
// runs. The PowerPhase resolution below is bookkeeping, not a dispatch,
// and consults no interlock.
func (h *handlers) nightPowerDownPresentationApply(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord, now time.Time, overrideAuditParams []map[string]any, force bool) (nightCommandOutcome, *v1.Problem, error) {
	return h.nightPowerDownPresentationApplyWith(ctx, tx, current, now, overrideAuditParams, force, nightPowerDownFade)
}

// nightPowerDownFade and nightPowerDownSkipFade name
// nightPowerDownPresentationApplyWith's skipFade argument at each call site.
const (
	nightPowerDownFade     = false
	nightPowerDownSkipFade = true // the operator's forced power down: stopped at once, stop unconfirmed
)

func (h *handlers) nightPowerDownPresentationApplyWith(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord, now time.Time, overrideAuditParams []map[string]any, force, skipFade bool) (nightCommandOutcome, *v1.Problem, error) {
	if current == nil {
		return nightCommandOutcome{result: nightSyntheticInactiveSession(now), outcome: nightOutcomeIdempotentNoOp}, nil, nil
	}
	if current.State == nightStateStopped && current.PowerPhase != "" {
		// Already stopped AND the power phase already resolved - truly
		// nothing left to do. A session that reached stopped via
		// fade-out-night has State==stopped but PowerPhase=="",
		// and must still be allowed through below to resolve it.
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	}
	next, changed := applyNightShutdownEffect(now, *current, "power-down", force)
	var closeCycleOutcome *nightCloseCycleOutcome
	if current.State == nightStateLive && next.State == nightStateFadingOut {
		closeCycleOutcome = &nightCloseCycleOutcome{
			sessionID: current.ID, cycle: current.Cycle, endedAt: now,
			outcome: store.NightCycleOutcomeStopped,
			reason:  "The operator stopped the show before it finished.",
		}
	}
	if next.State == nightStateFadingOut {
		stopID := h.nightShutdownStopTargetTx(ctx, tx, *current)
		switch {
		case skipFade:
			next = nightForcedStop(next, now, stopID)
			changed = true
		case current.State != nightStateFadingOut && nightShowRunning(*current) && stopID != "":
			next.ContentAnchorJSON = encodeNightContentAnchor(nightContentAnchor{Purpose: nightAnchorPurposeShutdownStop, FPPInstanceID: stopID})
		}
	}
	if next.State == nightStateStopped && next.PowerPhase == "" {
		next.PowerPhase = h.nightResolvePowerPhaseTx(ctx, tx, next)
		changed = true
	}
	if !changed {
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}, nil, nil
	}
	out := nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update", closeCycleOutcome: closeCycleOutcome}
	if len(overrideAuditParams) > 0 || skipFade {
		out.auditParams = map[string]any{}
		if len(overrideAuditParams) > 0 {
			out.auditParams["interlockOverrides"] = overrideAuditParams
		}
		if skipFade {
			out.auditParams["force"] = true
		}
	}
	return out, nil, nil
}

// nightForcedStop moves a fading-out power down straight to stopped.
// The stop to stopID is sent by the stopped tick's resend, which keeps
// sending it until FPP reports idle.
func nightForcedStop(rec store.NightSessionRecord, now time.Time, stopID string) store.NightSessionRecord {
	rec.State = nightStateStopped
	rec.StateEnteredAt = now
	rec.ArmedShowID = ""
	rec.ShowCommitted = false
	rec.ContentAnchorJSON = ""
	rec.BoundaryJSON = ""
	if stopID != "" {
		rec.BoundaryJSON = encodeNightBoundary(nightStopUnconfirmedBoundary(nightStopForcedFact, stopID, nil))
	}
	return rec
}

// nightShowRunning reports a session whose show is playing or committed to start.
func nightShowRunning(rec store.NightSessionRecord) bool {
	return rec.State == nightStateLive || (rec.State == nightStateTransitionToShow && rec.ShowCommitted)
}

// nightShutdownStopTargetTx names the FPP a power down of rec must stop:
// the one a stop in flight already targets, else the show's FPP while a
// show is running, else the resting FPP. Empty when none is configured.
func (h *handlers) nightShutdownStopTargetTx(ctx context.Context, tx *store.Tx, rec store.NightSessionRecord) string {
	if a, ok := decodeNightContentAnchor(rec.ContentAnchorJSON); ok && a.Purpose == nightAnchorPurposeShutdownStop && a.FPPInstanceID != "" {
		return a.FPPInstanceID
	}
	payload, err := h.getPinnedNightSessionPayloadTx(ctx, tx, rec)
	if err != nil {
		return ""
	}
	return nightShutdownStopInstanceFor(payload, nightShowRunning(rec))
}

// nightResolvePowerPhaseTx is a stopped power down's first power phase:
// configured_not_dispatched when any sequence exists, else not_configured.
func (h *handlers) nightResolvePowerPhaseTx(ctx context.Context, tx *store.Tx, rec store.NightSessionRecord) string {
	if payload, err := h.getPinnedNightSessionPayloadTx(ctx, tx, rec); err == nil {
		// Any sequence at all counts: the loop resolves an empty
		// selection to not_configured once it reads the skip list.
		if global, gerr := sitePowerSequencesTx(ctx, tx); gerr == nil && (len(global) > 0 || len(payload.SiteActions.PowerDownSequences(nil)) > 0) {
			return nightPowerPhaseConfiguredNotDispatched
		}
	}
	return nightShutdownPowerPhaseNotConfigured
}

// nightEndSessionResolvePowerPhase lets the operator's End Session run a
// requested power down: a stopped power down with no power phase gets
// one, so its sequences run before the end session actions. A show still
// playing gets the same unconfirmed stop a forced power down records.
func (h *handlers) nightEndSessionResolvePowerPhase(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord, out nightCommandOutcome) nightCommandOutcome {
	if current == nil || out.result.State != nightStateStopped || out.result.ShutdownIntent != "power-down" || out.result.PowerPhase != "" {
		return out
	}
	out.result.PowerPhase = h.nightResolvePowerPhaseTx(ctx, tx, out.result)
	if nightShowRunning(*current) {
		if id := h.nightShutdownStopTargetTx(ctx, tx, *current); id != "" {
			out.result.BoundaryJSON = encodeNightBoundary(nightStopUnconfirmedBoundary(nightStopEndSessionFact, id, nil))
		}
	}
	out.outcome = nightOutcomeApplied
	out.persist = "update"
	return out
}

// nightEndSessionDecide is the operator-recovery action: abandons
// the current session, reaches stopped, launches nothing. It deliberately
// leaves Degraded unchanged - resuming a session ShowMesh cannot confirm
// is the guess ADR-038 forbids, so recovery is a fresh prepare-site, not a
// clear-and-continue.
func (h *handlers) nightEndSessionDecide(now time.Time, current *store.NightSessionRecord) nightCommandOutcome {
	if current == nil {
		return nightCommandOutcome{result: nightSyntheticInactiveSession(now), outcome: nightOutcomeIdempotentNoOp}
	}
	if current.State == nightStateStopped {
		return nightCommandOutcome{result: *current, outcome: nightOutcomeIdempotentNoOp}
	}
	next := *current
	next.State = nightStateStopped
	next.StateEnteredAt = now
	next.ArmedShowID = ""
	next.ShowCommitted = false
	next.StopHold = nil
	if !next.AdmissionClosed {
		next.AdmissionClosed = true
		t := now
		next.AdmissionClosedAt = &t
	}
	out := nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update"}
	if current.State == nightStateLive {
		out.closeCycleOutcome = &nightCloseCycleOutcome{
			sessionID: current.ID, cycle: current.Cycle, endedAt: now,
			outcome: store.NightCycleOutcomeStopped,
			reason:  "The operator ended the night session before the show finished.",
		}
	}
	return out
}

// --- readiness ---

// nightCheckState is one readiness check's own state - a superset of
// observation.Health, adding nightCheckStateNotVerifiable for a check that
// is structurally incapable of ever reporting anything else (owner
// ruling, ADR-029 decision 4's rule applied to readiness: an indicator
// that can never change colour teaches the operator to ignore it, and a
// check that is always "unknown" is that defect wearing the honest
// label). A not_verifiable check is excluded from the aggregate outcome
// below but always listed, so "ready" means "everything checkable checked
// out, and here is what is not checkable" rather than being permanently
// unreachable.
// The two resting-playlist check name prefixes. A readiness result names
// which configured playlist a check was about, since the two can differ.
const (
	nightCheckPrefixResting    = "resting"
	nightCheckPrefixEndOfNight = "resting-end-of-night"
)

type nightCheckState string

const (
	nightCheckStateNotVerifiable nightCheckState = "not_verifiable"

	// nightCheckStateNotConfigured is RESTING-MODE.md section 13's own
	// distinction from not_verifiable: absent OPTIONAL configuration
	// (nothing was ever asked for) is a different fact from a check this
	// coordinator is structurally incapable of ever verifying. Excluded
	// from the aggregate outcome the same way not_verifiable is.
	nightCheckStateNotConfigured nightCheckState = "not_configured"
)

type nightReadinessCheck struct {
	name   string
	health nightCheckState
	// reason is a check's one message. reasons replaces it when the check
	// has one message for each cue or node.
	reason  string
	reasons []string
	// cause is the error behind a fixed message. It is logged, never shown.
	cause error
	// candidate is the one night session that would fix this check.
	candidate *v1.NightSessionCandidate
}

// nightRunReadinessCommand computes readiness OUTSIDE any store
// transaction and persists the result inside a short one: FPP HTTP reads
// and the asset blob copy inside nightComputeReadinessChecks can each
// take seconds, and the store's single connection (SetMaxOpenConns(1))
// must never be held across that or every other request stalls. Its own
// phase="run-readiness" interlocks are dispatched live, for the identical
// reason: a rule that withholds this phase refuses the command before
// anything else is computed or persisted.
func (h *handlers) nightRunReadinessCommand(ctx context.Context, now time.Time, issuer identity.AuditEntry, applied nightAppliedEvent, overrides []nightInterlockOverrideRequest, callerHasOverrideScope bool, trackLengths nightTrackLengthSource) (nightCommandOutcome, *v1.Problem, error) {
	current, ok, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}
	if problem := nightValidateReadinessEpoch(&current, ok); problem != nil {
		return nightCommandOutcome{}, problem, nil
	}

	payload, err := h.getPinnedNightSessionPayload(ctx, current)
	if err != nil {
		return nightCommandOutcome{}, nil, err
	}

	// D4, this seam's safety review round: a phase="run-readiness" rule's
	// signal action was previously dispatched TWICE per call, once here
	// (to decide the gate) and once more inside nightComputeReadinessChecks
	// (to populate the displayed check), which is both a real duplicate
	// message to the site and a correctness defect: the gate acted on the
	// first read while the operator saw the second, so the displayed
	// check was never the evidence the command actually acted on. Every
	// configured rule is now dispatched exactly once, here, and the same
	// result feeds both the gate and the displayed readiness checks.
	dispatchCtx, cancel := nightBoundInterlockDispatch(ctx)
	interlockChecks := h.nightComputeInterlockChecks(dispatchCtx, payload.Interlocks)
	cancel()
	// age is zero: interlockChecks was just dispatched live, above, so it
	// is always at least as fresh as any rule's own freshnessSeconds could
	// require.
	gate := nightEvaluatePhaseInterlockGate(payload, config.NightInterlockPhaseRunReadiness, interlockChecks, 0, overrides, callerHasOverrideScope)
	if len(gate.Withheld) > 0 {
		p := nightInterlockRefusal(config.NightInterlockPhaseRunReadiness, gate.Withheld)
		return nightCommandOutcome{}, &p, nil
	}
	var overrideAuditParams []map[string]any
	if len(gate.Overridden) > 0 {
		overrideAuditParams = nightInterlockOverrideAuditParams(gate.Overridden)
	}

	checks, outcome := h.nightComputeReadinessChecks(ctx, now, current.ConfigObjectID, payload, interlockChecks, trackLengths)
	for _, c := range checks {
		if c.cause != nil {
			h.logWarn("night readiness: a check could not finish", "sessionId", current.ID, "check", c.name, "error", c.cause)
		}
	}
	checksJSON, err := json.Marshal(nightEncodeChecks(checks))
	if err != nil {
		return nightCommandOutcome{}, nil, fmt.Errorf("api: encode night readiness checks: %w", err)
	}

	return h.nightRunGated(ctx, now, nightCommandRunReadiness, issuer, applied, func(ctx context.Context, tx *store.Tx, curTx *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		var curVal store.NightSessionRecord
		if curTx != nil {
			curVal = *curTx
		}
		if problem := nightValidateReadinessEpoch(&curVal, curTx != nil); problem != nil {
			return nightCommandOutcome{}, problem, nil
		}
		if curTx.ID != current.ID {
			p := nightNotReadyProblem("Prepare site ran again during the readiness check. Run readiness again.")
			return nightCommandOutcome{}, &p, nil
		}
		rec := store.NightReadinessRecord{
			ID: uuid.NewString(), SessionID: curTx.ID, EpochID: curTx.ID,
			CompletedAt: now, Outcome: outcome, ChecksJSON: string(checksJSON),
		}
		next := *curTx
		next.ReadinessID = rec.ID
		out := nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update", readiness: &rec, readinessFailed: nightFailingCheckNames(checks)}
		if len(overrideAuditParams) > 0 {
			out.auditParams = map[string]any{"interlockOverrides": overrideAuditParams}
		}
		return out, nil, nil
	})
}

// nightValidateReadinessEpoch is run-readiness's own state gate (invariant
// 2), shared by the pre-read and the tx-bound re-check.
func nightValidateReadinessEpoch(current *store.NightSessionRecord, ok bool) *v1.Problem {
	if !ok || current == nil {
		p := nightNotReadyProblem("The site is not prepared, so readiness cannot run. Run Prepare site first.")
		return &p
	}
	if current.Degraded && current.State != nightStateStopped {
		p := nightAmbiguousProblem(nightDegradedDetail(current.DegradedReason))
		return &p
	}
	switch current.State {
	case nightStateInactive, nightStateStopped, nightStateFadingOut:
		p := nightNotReadyProblem("The site is not prepared, so readiness cannot run. Run Prepare site first.")
		return &p
	}
	return nil
}

// nightComputeReadinessChecks runs fpp.reachable for every FPP instance
// the pinned night.session revision references, plus the FPP-facing
// checks in nightasset.go: the pinned resting FSEQ asset's duration, the
// resting playlist's idle-read shape, the show playlist's presence, and
// whether the exact deployed FSEQ variant can be confirmed
// (not_verifiable, excluded from outcome - see [nightCheckState]). None
// of this touches the store transactionally; every read here is the
// ordinary non-tx form.
//
// nightcatalogreadiness.go's own per-participating-node catalog-currency
// check runs here too: every node holding an unacknowledged catalog
// revision for the active show fails readiness, naming both revisions,
// unless a deploy is currently held safely pending for it, in which case
// it warns instead of failing.
//
// nightinstanceparticipation.go's own per-participating-instance check
// runs here too: an FPP or Resolume instance the active show selects is
// checked, and one it does not select is not checked at all.
func (h *handlers) nightComputeReadinessChecks(ctx context.Context, now time.Time, pinnedSessionID string, payload config.NightSessionPayload, interlockChecks []nightReadinessCheck, trackLengths nightTrackLengthSource) ([]nightReadinessCheck, string) {
	pinned := nightNamedSession{id: pinnedSessionID, label: payload.Label, show: payload.Show}
	checks := []nightReadinessCheck{nightShowMatch(ctx, h.deps.Config, &pinned)}
	instanceIDs := map[string]bool{payload.ShowPlaylist.FPPInstanceID: true, payload.Resting.FPPInstanceID: true}
	for id := range instanceIDs {
		if id == "" {
			continue
		}
		checks = append(checks, h.nightCheckFPPReachable(ctx, now, id))
	}
	checks = append(checks, h.nightCheckFPPPluginReportsRefused(ctx, instanceIDs))

	cueOffsets := append(nightParseCueOffsets(payload.EnterShow.Cues), nightParseCueOffsets(payload.EnterResting.Cues)...)
	checks = append(checks, nightCheckRestingAssetDuration(ctx, h.deps, h.deps.Assets, payload.Show, payload.Resting.TimelineAsset, cueOffsets))
	// The end-of-night playlist is dispatched by the same controller and so
	// gets the same checks, under its own names. It defaults to the
	// ordinary resting playlist, so it is only checked separately when the
	// operator actually configured a different one.
	type restingPlaylistCheck struct {
		prefix, playlist string
		// The inter-show playlist must be a single item, because the show
		// boundary is derived from that item's length. The end-of-night
		// loop has no boundary and may hold several.
		singleItem bool
	}
	restingPlaylists := []restingPlaylistCheck{{nightCheckPrefixResting, payload.Resting.Playlist, true}}
	if payload.Resting.EndOfNightPlaylist != "" && payload.Resting.EndOfNightPlaylist != payload.Resting.Playlist {
		restingPlaylists = append(restingPlaylists, restingPlaylistCheck{nightCheckPrefixEndOfNight, payload.Resting.EndOfNightPlaylist, false})
	}
	restingEndpoint, restingEndpointOK, restingEndpointErr := h.resolveFPPEndpoint(ctx, payload.Resting.FPPInstanceID)
	for _, p := range restingPlaylists {
		if restingEndpointErr == nil && restingEndpointOK {
			checks = append(checks, nightCheckRestingPlaylistShape(ctx, restingEndpoint, p.prefix, p.playlist, p.singleItem))
		} else {
			checks = append(checks, nightReadinessCheck{name: p.prefix + ":playlist-shape:" + p.playlist, health: nightHealthUnknown(), reason: fmt.Sprintf(nightNoFPPForPlaylistReason, p.playlist)})
		}
	}
	if endpoint, ok, err := h.resolveFPPEndpoint(ctx, payload.ShowPlaylist.FPPInstanceID); err == nil && ok {
		checks = append(checks, nightCheckShowPlaylistPresent(ctx, endpoint, payload.ShowPlaylist.Playlist))
	} else {
		checks = append(checks, nightReadinessCheck{name: "show:playlist-present:" + payload.ShowPlaylist.Playlist, health: nightHealthUnknown(), reason: fmt.Sprintf(nightNoFPPForPlaylistReason, payload.ShowPlaylist.Playlist)})
	}
	for _, p := range restingPlaylists {
		checks = append(checks, nightCheckRestingAssetExactVariant(p.prefix, p.playlist))
	}
	checks = append(checks, h.nightCheckCatalogCurrent(ctx, now, payload.Show)...)
	checks = append(checks, h.nightCheckShowCueAudioTargets(ctx, payload.Show)...)
	checks = append(checks, h.nightCheckShowCueStartTriggers(ctx, payload.Show)...)
	checks = append(checks, h.nightCheckRestingRender(ctx, payload)...)
	checks = append(checks, h.nightCheckSequenceTestFiles(ctx, payload.Show)...)
	checks = append(checks, h.nightCheckShowInstanceParticipation(ctx, now, payload.Show)...)
	checks = append(checks, h.nightCheckFirstOutwardCueConfirmable(ctx, payload.EnterShow.Cues))
	checks = append(checks, nightCheckBrightnessComposition("enterShow", payload.EnterShow.Cues))
	checks = append(checks, nightCheckBrightnessComposition("enterResting", payload.EnterResting.Cues))
	if cues := nightCustomEndOfNightCues(payload); len(cues) > 0 {
		checks = append(checks, nightCheckBrightnessComposition("enterEndOfNight", cues))
	}
	checks = append(checks, nightCheckEndOfNightCues(payload))
	checks = append(checks, h.nightCheckLightsFades(ctx, payload)...)
	// Track F seam F6: every configured interlock, disabled ones included,
	// gets its own check regardless of which phase this preparation epoch
	// is actually about to enter, per RESTING-MODE.md §13: "configured
	// observe-only interlocks report their current outcome without
	// blocking" and "blocking interlocks for the phase being entered have
	// fresh passing evidence... other-phase failures remain visible but do
	// not block." interlockChecks is computed exactly once by the caller
	// (nightRunReadinessCommand), shared with its own phase="run-readiness"
	// gate, and never recomputed here; see that caller's own comment for
	// why a second live dispatch of the same signal is a real defect, not
	// a redundant safety margin.
	checks = append(checks, interlockChecks...)

	// Track F seam F5: resting.backgroundAudio's own readiness (RESTING-
	// MODE.md §13), only when it is configured at all.
	if ba := payload.Resting.BackgroundAudio; ba != nil {
		checks = append(checks, h.nightCheckBackgroundAudioReadiness(ctx, now, payload.Show, ba, trackLengths)...)
	}
	// Program-to-LTC drift beyond audio.settings' driftIgnoreThresholdMs
	// warns here rather than staying invisible until showtime. Runs for
	// every configured audio.node, not gated on backgroundAudio being
	// configured: alignment is a node-level fact.
	checks = append(checks, h.nightCheckAudioAlignment(ctx, now)...)
	checks = append(checks, h.nightCheckAudioClock(ctx, now)...)
	allCues := append(append(append([]config.NightSessionCue{}, payload.EnterShow.Cues...), payload.EnterResting.Cues...), nightCustomEndOfNightCues(payload)...)
	checks = append(checks, h.nightCheckAnnouncementAssets(ctx, allCues, payload))
	checks = append(checks, h.nightCheckAnnouncementPolicyEnforceable(ctx, allCues, payload))

	return checks, nightOutcomeFromChecks(checks)
}

// nightOutcomeFromChecks maps a computed checks list to the aggregate
// NightReadiness.outcome string: the worst health among checks that
// participate in the aggregate (nightHealthSeverity's own ranking; a
// not_verifiable or not_configured check never participates, matching
// nightComputeReadinessChecks' own prior behaviour before this was pulled
// out as its own function), then straight to the wire vocabulary.
// ready_with_warnings is degraded's own wire name: the night can still
// start (only the epoch/freshness gate in nightStartNightCommand withholds
// start-night, never outcome itself), but a real, non-blocking condition
// wants an operator's eye rather than reading as fully healthy.
func nightOutcomeFromChecks(checks []nightReadinessCheck) string {
	worst := nightHealthHealthy()
	for _, c := range checks {
		if c.health == nightCheckStateNotVerifiable || c.health == nightCheckStateNotConfigured {
			continue
		}
		if nightHealthSeverity(c.health) > nightHealthSeverity(worst) {
			worst = c.health
		}
	}
	switch worst {
	case nightHealthHealthy():
		return "ready"
	case nightHealthUnknown():
		return "unknown"
	case nightHealthDegraded():
		return "ready_with_warnings"
	default:
		return "not_ready"
	}
}

func nightHealthSeverity(h nightCheckState) int {
	switch h {
	case nightCheckState(observation.HealthFailed):
		return 3
	case nightCheckState(observation.HealthDegraded):
		return 2
	case nightCheckState(observation.HealthUnknown):
		return 1
	default:
		return 0
	}
}

func nightEncodeChecks(checks []nightReadinessCheck) []v1.NightReadinessCheck {
	out := make([]v1.NightReadinessCheck, 0, len(checks))
	for _, c := range checks {
		out = append(out, v1.NightReadinessCheck{
			Name: c.name, Label: nightCheckLabel(c.name), State: string(c.health),
			StateLabel: nightCheckStateLabel(c.health), Reasons: c.messages(), Reason: strings.Join(c.messages(), " "),
			NightSessionCandidate: c.candidate,
		})
	}
	return out
}

// nightCheckFPPReachable checks exactly one signal, fpp.reachable, for one
// FPP instance. It is one of several checks nightRunReadinessTx now runs
// (Track F seam F3 added the others in nightasset.go) - see the OpenAPI
// NightReadinessCheck schema for the full, current list; a caller must
// not read a healthy result on THIS check as evidence any other check
// passed.
func (h *handlers) nightCheckFPPReachable(ctx context.Context, now time.Time, instanceID string) nightReadinessCheck {
	kind := observation.ResourceFPP
	signal := observation.SignalID("fpp.reachable")
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{
		ResourceKind: &kind, ResourceID: &instanceID, Signal: &signal,
	})
	name := "fpp:" + instanceID + ":reachable"
	if err != nil {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err,
			reason: "The coordinator could not read whether FPP is reachable. Run readiness again."}
	}
	if len(obs) == 0 {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: "FPP has not reported whether it is reachable. Check that it is on."}
	}
	health := observation.DeriveHealth(obs[0], now, func(v any) observation.Health {
		if b, ok := v.(bool); ok && b {
			return observation.HealthHealthy
		}
		return observation.HealthFailed
	})
	reason := ""
	if health != observation.HealthHealthy {
		reason = "FPP is not reachable. Check that it is on and on the network."
		if obs[0].StateAt(now) != observation.StateCurrent {
			reason = "The coordinator has no current report from FPP. Check that it is on and on the network."
		}
	}
	return nightReadinessCheck{name: name, health: nightCheckState(health), reason: reason}
}

// nightCheckFPPPluginReportsRefused is fpp-plugin-reports-refused: one
// fleet-wide check, failing when any bound instance carries a refused
// playlist-entry observation, naming every refused instance in reason.
func (h *handlers) nightCheckFPPPluginReportsRefused(ctx context.Context, instanceIDs map[string]bool) nightReadinessCheck {
	const name = "fpp-plugin-reports-refused"
	views, err := h.deps.FPP.ListInstances(ctx)
	if err != nil {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err, reason: "The coordinator could not read its FPP list. Run readiness again."}
	}
	var reasons []string
	for _, v := range views {
		if !instanceIDs[v.InstanceID] || v.PlaylistObservationRefused == nil {
			continue
		}
		reasons = append(reasons, v.PlaylistObservationRefused.Reason)
	}
	if len(reasons) == 0 {
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	}
	return nightReadinessCheck{name: name, health: nightHealthFailed(), reasons: reasons}
}

// nightCheckSequenceTestFiles is sequence-test-file-claimed (ADR-067). It
// warns and never fails; a show with no saved test list gets no check.
func (h *handlers) nightCheckSequenceTestFiles(ctx context.Context, show string) []nightReadinessCheck {
	if h.deps.AssetManifests == nil {
		return nil
	}
	name := string(fppreconcile.ReadinessSequenceTestFileClaimed)
	mappings, err := assetsync.SequenceTestMappings(ctx, h.deps.AssetManifests, show)
	if err == nil && len(mappings) == 0 {
		return nil
	}
	var warnings []string
	if err == nil {
		warnings, err = assetsync.SequenceTestClaimWarnings(ctx, h.deps.AssetManifests, show)
	}
	switch {
	case err != nil:
		// Degraded, not unknown: a warning-only check never reads as unchecked.
		return []nightReadinessCheck{{name: name, health: nightHealthDegraded(), cause: err,
			reason: assetsync.SequenceTestUncheckedWarning}}
	case len(warnings) > 0:
		return []nightReadinessCheck{{name: name, health: nightHealthDegraded(), reasons: warnings}}
	}
	return []nightReadinessCheck{{name: name, health: nightHealthHealthy()}}
}

// getPinnedNightSessionPayloadTx is [handlers.getPinnedNightSessionPayload]
// (nightloop.go) read through tx instead of h.deps.Config, necessary so a
// gated decide function (which already holds the store's one connection
// via tx; resolveActiveNightSessionConfigTx's own doc comment states the
// identical reason) never tries to acquire a second one and deadlock the
// single-connection pool.
func (h *handlers) getPinnedNightSessionPayloadTx(ctx context.Context, tx *store.Tx, rec store.NightSessionRecord) (config.NightSessionPayload, error) {
	rev, err := tx.GetConfigRevision(ctx, config.NightSessionConfigKind, rec.ConfigObjectID, rec.ConfigRevision)
	if err != nil {
		return config.NightSessionPayload{}, fmt.Errorf("api: get pinned night.session revision (tx) %s/%d: %w", rec.ConfigObjectID, rec.ConfigRevision, err)
	}
	var payload config.NightSessionPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		return config.NightSessionPayload{}, fmt.Errorf("api: decode pinned night.session payload (tx): %w", err)
	}
	return payload, nil
}

// nightDecodeWireChecks converts a stored readiness result's own decoded
// wire checks back into this package's internal [nightReadinessCheck]
// shape, the only shape [nightEvaluatePhaseInterlockGate] accepts. A
// malformed or missing entry simply is not found by name, which
// nightEvaluatePhaseInterlockGate already treats as evidence-unavailable.
func nightDecodeWireChecks(wire []v1.NightReadinessCheck) []nightReadinessCheck {
	out := make([]nightReadinessCheck, 0, len(wire))
	for _, w := range wire {
		out = append(out, nightReadinessCheck{name: w.Name, health: nightCheckState(w.State), reasons: w.Reasons})
	}
	return out
}

// --- config resolution ---

// resolveActiveNightSessionConfigTx reads night.session.active and, when
// it names a session, that session's current revision, both via tx -
// necessary so the whole prepare-site decision shares one transaction
// without deadlocking the single-connection pool against a
// Store-level read.
func (h *handlers) resolveActiveNightSessionConfigTx(ctx context.Context, tx *store.Tx) (objectID string, revision int64, problem *v1.Problem, err error) {
	activeObj, aerr := tx.GetConfigObject(ctx, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID)
	if aerr != nil {
		if errors.Is(aerr, store.ErrConfigObjectNotFound) {
			p := nightNotReadyProblem(nightNoDefinitionReason)
			return "", 0, &p, nil
		}
		return "", 0, nil, aerr
	}
	if activeObj.CurrentRevision == 0 {
		p := nightNotReadyProblem(nightNoDefinitionReason)
		return "", 0, &p, nil
	}
	activeRev, aerr := tx.GetConfigRevision(ctx, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID, activeObj.CurrentRevision)
	if aerr != nil {
		return "", 0, nil, aerr
	}
	var activePayload config.NightSessionActivePayload
	if err := jsonUnmarshalStrict(activeRev.PayloadJSON, &activePayload); err != nil {
		return "", 0, nil, fmt.Errorf("api: decode night.session.active payload: %w", err)
	}
	if activePayload.Session == "" {
		p := nightNotReadyProblem(nightNoDefinitionReason)
		return "", 0, &p, nil
	}

	obj, oerr := tx.GetConfigObject(ctx, config.NightSessionConfigKind, activePayload.Session)
	if oerr != nil || obj.CurrentRevision == 0 {
		if oerr != nil && !errors.Is(oerr, store.ErrConfigObjectNotFound) {
			return "", 0, nil, oerr
		}
		p := nightNotReadyProblem(fmt.Sprintf("The active night definition %s no longer exists. Activate another, then run Prepare site.", activePayload.Session))
		return "", 0, &p, nil
	}
	return activePayload.Session, obj.CurrentRevision, nil, nil
}

// --- wire mapping ---

// current distinguishes the "current session" call sites (GET
// /night/session, the SSE hub's nightSession.changed frame, and a night
// command's own response) from GET /night/sessions/{id}: only the former
// gate pinnedMaxGainDb to a running state. The by-id endpoint's whole
// purpose is looking at a past night, so it reports that record's own
// pinned ceiling regardless of state (owner ruling 2026-08-30) - the
// dishonesty the gate prevents (a dead session's ceiling read back as if
// it were live) cannot happen there, because the value is already scoped
// to the specific record the caller asked for.
func mapNightSessionState(ctx context.Context, deps Dependencies, rec store.NightSessionRecord, now time.Time, maxAge time.Duration, current bool) v1.NightSessionState {
	out := v1.NightSessionState{
		ID: rec.ID, ConfigObjectID: rec.ConfigObjectID, ConfigRevision: rec.ConfigRevision,
		State: rec.State, StateLabel: nightStateLabel(rec.State), StateEnteredAt: formatTime(rec.StateEnteredAt), Cycle: rec.Cycle,
		FinalShowRequested: rec.FinalShowRequested, FinalShowRequestedAt: formatTimePtr(rec.FinalShowRequestedAt),
		AdmissionClosed: rec.AdmissionClosed, AdmissionClosedAt: formatTimePtr(rec.AdmissionClosedAt),
		ShutdownIntent: rec.ShutdownIntent, ArmedShowID: rec.ArmedShowID, ShowCommitted: rec.ShowCommitted,
		Degraded: rec.Degraded, AttributionDegraded: rec.AttributionDegraded,
		Transition: mapNightTransition(rec),
		Boundary:   mapNightBoundary(rec),
	}
	if rec.Degraded {
		out.DegradedReason = nightDegradedDetail(rec.DegradedReason)
	}
	if !rec.UpdatedAt.IsZero() {
		out.UpdatedAt = formatTime(rec.UpdatedAt)
	} else {
		out.UpdatedAt = formatTime(now)
	}

	if current {
		out.FallbackHold = mapNightFallbackHold(ctx, deps, rec, now)
	}
	out.Authorization = mapNightAuthorization(rec)
	out.PowerPhase = mapNightPowerPhase(rec)
	out.Readiness = mapNightReadiness(ctx, deps, rec, now, maxAge)
	out.Cues = mapNightCues(ctx, deps, rec)
	out.BackgroundAudio = mapNightBackgroundAudio(ctx, deps, rec, now, current)
	out.BackgroundAudio.Plan = mapNightBackgroundAudioPlan(ctx, deps, rec)
	out.FinishedCycles = mapNightFinishedCycles(ctx, deps, rec)
	if nightStopHoldStands(rec) {
		out.StopHold = &v1.NightStopHold{Reason: rec.StopHold.Reason, At: formatTime(rec.StopHold.At), Principal: rec.StopHold.Principal}
	}
	return out
}

// mapNightFinishedCycles reports every cycle rec has already completed,
// oldest first, excluding the current still-open one (Cycle above). A read
// failure reports no finished cycles rather than a partial or stale list:
// the current cycle rail (Cycle, Transition, Boundary) is unaffected either
// way, so this never blocks the rest of the response.
func mapNightFinishedCycles(ctx context.Context, deps Dependencies, rec store.NightSessionRecord) []v1.NightCycleOutcome {
	out := []v1.NightCycleOutcome{}
	if rec.ID == "" {
		return out
	}
	rows, err := deps.NightSessions.ListNightCycleOutcomes(ctx, rec.ID)
	if err != nil {
		return out
	}
	for _, row := range rows {
		if row.EndedAt == nil {
			continue
		}
		out = append(out, v1.NightCycleOutcome{
			Cycle: row.Cycle, StartedAt: formatTime(row.ShowStartedAt), EndedAt: formatTime(*row.EndedAt),
			Outcome: row.Outcome, Reason: row.Reason,
		})
	}
	return out
}

// nightSessionIsRunning reports whether rec.State is one where the night
// session is actually presenting, as opposed to "inactive" (no session),
// "preparing" (site prep, before the session presents anything to an
// audience), or "stopped" (the night has already ended). pinnedMaxGainDb
// is gated on this only when current is true (mapNightBackgroundAudio):
// the owner ruling (2026-08-28, refined 2026-08-30) is that the CURRENT-
// session views never read back a stale ceiling as live once the night
// has ended or before it has begun; GET /night/sessions/{id} has no such
// gate, because that value is already scoped to the specific historical
// record requested.
func nightSessionIsRunning(state string) bool {
	switch state {
	case nightStatePreshow, nightStateTransitionToShow, nightStateLive,
		nightStateTransitionToResting, nightStateRestingIntershow,
		nightStateEndOfNightResting, nightStateFadingOut:
		return true
	default:
		return false
	}
}

// nightBedIsMeantToBePlaying names the states the resting bed is supposed
// to be audible in, which is exactly the set nightTick advances it in
// (nightloop.go): preshow, the resting gap between shows, and the resting
// state at the end of the night. Every other running state either holds
// the bed down for a show or is on its way into one, so a speaker that is
// not playing there is not a speaker that dropped out.
//
// resting-intershow past the fade lead is the one case this cannot see
// from the state alone; a node already faded down and suspended there is
// excluded by [nightBedNodeDeliberatelySuspended] instead.
func nightBedIsMeantToBePlaying(state string) bool {
	switch state {
	case nightStatePreshow, nightStateRestingIntershow, nightStateEndOfNightResting:
		return true
	default:
		return false
	}
}

// mapNightBackgroundAudio is RESTING-MODE.md section 14's own surface for
// Track F seam F5's background-audio/announcement steps
// (nightbackgroundaudio.go's own durable log), on the SAME "read failure
// states its own reason, never a silently empty list" rule mapNightCues
// already follows. Empty Steps with State Recorded is a legitimate
// reading (backgroundAudio not configured, or never started this
// cycle), distinct from a read failure.
//
// pinnedMaxGainDb is a strictly additive field on top of that step log: a
// failure reading it (or, when current, the session simply not being in a
// running state) must never hide the step log an operator needs to see a
// stuck or refused announcement clear - so unlike the two step-log reads
// above, a pinnedMaxGainDb read failure stays State Recorded with the
// steps already read, nil PinnedMaxGainDb, and its own Reason (found by
// review: an earlier version flipped the whole block to Unknown on this
// failure, which drops the entire step log an operator needs from an
// unrelated config-read hiccup). current selects which of the two
// endpoint behaviors applies to pinnedMaxGainDb - see
// [mapNightSessionState]'s own doc comment.
func mapNightBackgroundAudio(ctx context.Context, deps Dependencies, rec store.NightSessionRecord, now time.Time, current bool) v1.NightBackgroundAudio {
	if rec.ID == "" {
		return v1.NightBackgroundAudio{State: v1.NightEvidenceUnknown, Reason: nightNoSessionReason, Steps: []v1.NightBackgroundAudioStep{}, NodesNotPlaying: []v1.NightBedNodeNotPlaying{}}
	}
	rows, err := deps.NightSessions.ListNightCueOutboxRowsForPhasePrefix(ctx, rec.ID, nightPhaseRestingBackground)
	if err != nil {
		slog.Default().Warn("night session: the background audio record could not be read", "session", rec.ID, "error", err)
		return v1.NightBackgroundAudio{State: v1.NightEvidenceUnknown, Reason: nightAudioRecordUnreadReason, Steps: []v1.NightBackgroundAudioStep{}, NodesNotPlaying: []v1.NightBedNodeNotPlaying{}}
	}
	// The announcement-session sequence is read here too, under its own
	// phase family and tagged with its own sequence name. Its clear and
	// start steps are as durable as background audio's and carry the same
	// class of failure - a refused clear means a previous announcement may
	// still be playing and still holding the bed ducked - so surfacing one
	// sequence and not the other would leave that reachable from nothing
	// but a log line (ADR-039).
	announcementRows, err := deps.NightSessions.ListNightCueOutboxRowsForPhasePrefix(ctx, rec.ID, nightPhaseAnnouncementSession)
	if err != nil {
		slog.Default().Warn("night session: the announcement record could not be read", "session", rec.ID, "error", err)
		return v1.NightBackgroundAudio{State: v1.NightEvidenceUnknown, Reason: nightAudioRecordUnreadReason, Steps: []v1.NightBackgroundAudioStep{}, NodesNotPlaying: []v1.NightBedNodeNotPlaying{}}
	}
	out := make([]v1.NightBackgroundAudioStep, 0, len(rows)+len(announcementRows))
	for _, row := range rows {
		step, nodeID, ok := nightParseBackgroundAudioRow(row)
		if !ok {
			continue
		}
		out = append(out, nightMapAudioStep(row, v1.NightAudioSequenceBackground, step.Kind, nodeID))
	}
	for _, row := range announcementRows {
		kind, nodeID, ok := nightParseAnnouncementRow(row)
		if !ok {
			continue
		}
		out = append(out, nightMapAudioStep(row, v1.NightAudioSequenceAnnouncement, kind, nodeID))
	}
	out = append(out, mapNightAnnouncementPrimaryApplySteps(ctx, deps, rec)...)

	notPlaying := []v1.NightBedNodeNotPlaying{}
	if current && nightBedIsMeantToBePlaying(rec.State) {
		notPlaying = nightBedNodesNotPlaying(ctx, deps, rec, now, rows)
	}

	if current && !nightSessionIsRunning(rec.State) {
		return v1.NightBackgroundAudio{State: v1.NightEvidenceRecorded, Steps: out, NodesNotPlaying: notPlaying}
	}

	pinnedMaxGainDb, reason, err := nightPinnedBackgroundMaxGainDb(ctx, deps, rec)
	if err != nil {
		slog.Default().Warn("night session: the volume ceiling could not be read", "session", rec.ID, "error", err)
		return v1.NightBackgroundAudio{State: v1.NightEvidenceRecorded, Reason: "The volume ceiling for this night could not be read. Reload the page.", Steps: out, NodesNotPlaying: notPlaying}
	}
	return v1.NightBackgroundAudio{State: v1.NightEvidenceRecorded, Reason: reason, Steps: out, PinnedMaxGainDb: pinnedMaxGainDb, NodesNotPlaying: notPlaying}
}

// nightPinnedBackgroundMaxGainDb reads rec's own pinned night.session
// revision's resting.backgroundAudio.maxGainDb; it makes no judgment on
// whether rec was ever the running session, so the caller decides that.
// A nil gain with a non-empty reason and a nil error means the pinned
// revision configures no background audio at all - not a read failure.
func nightPinnedBackgroundMaxGainDb(ctx context.Context, deps Dependencies, rec store.NightSessionRecord) (gain *float64, reason string, err error) {
	if rec.ConfigObjectID == "" {
		return nil, "", nil
	}
	payload, err := nightPinnedNightSessionPayload(ctx, deps, rec)
	if err != nil {
		return nil, "", err
	}
	ba := payload.Resting.BackgroundAudio
	if ba == nil {
		return nil, "Background audio is not configured for this night.", nil
	}
	if ba.MediaPlaylist != "" {
		mp, _, ok := nightResolveMediaPlaylist(ctx, deps, ba.MediaPlaylist)
		if !ok {
			return nil, fmt.Sprintf("Media playlist %s is missing or was deleted. Pick another in the night definition.", ba.MediaPlaylist), nil
		}
		g := mp.MaxGainDb
		return &g, "", nil
	}
	g := ba.MaxGainDb
	return &g, "", nil
}

// mapNightAnnouncementPrimaryApplySteps mirrors each announcement cue's
// own bound-action apply outcome - already recorded in cues[] via the
// generic per-cue engine (nightRunCue), under no node suffix at all, for
// reasons unrelated to this array (barrier satisfaction gates on that
// same row) - into backgroundAudio.steps[], tagged with that action's
// own FIRST target node. Owner ruling: every node a cue's own action
// names, including its first, is answerable from backgroundAudio.steps[]
// alone; this never dispatches anything, it only projects a row
// [mapNightCues] and barrier evaluation already depend on, unchanged,
// into this array too.
func mapNightAnnouncementPrimaryApplySteps(ctx context.Context, deps Dependencies, rec store.NightSessionRecord) []v1.NightBackgroundAudioStep {
	if rec.ID == "" || rec.ConfigObjectID == "" {
		return nil
	}
	rev, err := deps.Config.GetConfigRevision(ctx, config.NightSessionConfigKind, rec.ConfigObjectID, rec.ConfigRevision)
	if err != nil {
		return nil
	}
	var payload config.NightSessionPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		return nil
	}
	rows, err := deps.NightSessions.ListNightCueOutboxRows(ctx, rec.ID, rec.Cycle)
	if err != nil {
		return nil
	}
	byKey := make(map[string]store.NightCueOutboxRecord, len(rows))
	for _, row := range rows {
		byKey[row.Phase+"\x00"+row.CueName] = row
	}

	type phaseCues struct {
		phase string
		cues  []config.NightSessionCue
	}
	lists := []phaseCues{
		{nightPhaseEnterShow, payload.EnterShow.Cues},
		{nightPhaseEnterResting, payload.EnterResting.Cues},
		{nightPhaseEnterEndOfNight, nightCustomEndOfNightCues(payload)},
		// fadeOut replays the enterShow cue definitions under its own
		// phase, mirroring mapNightCues' own appendDispatchedNightCues.
		{nightPhaseFadeOut, payload.EnterShow.Cues},
	}

	var out []v1.NightBackgroundAudioStep
	for _, list := range lists {
		for _, cue := range list.cues {
			if cue.Role != config.NightSessionCueRoleAnnouncement {
				continue
			}
			row, has := byKey[list.phase+"\x00"+cue.Name]
			if !has {
				continue
			}
			action, _, err := nightResolveShowAction(ctx, deps.Config, cue.Action)
			if err != nil || !nightAnnouncementTargetDeclarable(action.Target) || len(action.Target.AudioNodeIDs) == 0 {
				continue
			}
			out = append(out, nightMapAudioStep(row, v1.NightAudioSequenceAnnouncement, nightAnnouncementStepApply, action.Target.AudioNodeIDs[0]))
		}
	}
	return out
}

// mapNightCues fills RESTING-MODE.md §14's per-cue outcome. A read
// failure at any step reports NightEvidenceUnknown with its own reason,
// never a claim about any individual cue's state.
func mapNightCues(ctx context.Context, deps Dependencies, rec store.NightSessionRecord) v1.NightCues {
	unreadable := func(reason string) v1.NightCues {
		return v1.NightCues{State: v1.NightEvidenceUnknown, Reason: reason, Cues: []v1.NightCue{}}
	}
	if rec.ID == "" || rec.ConfigObjectID == "" {
		return unreadable(nightNoSessionReason)
	}
	const unread = "The cues for this night could not be read. Reload the page."
	rev, err := deps.Config.GetConfigRevision(ctx, config.NightSessionConfigKind, rec.ConfigObjectID, rec.ConfigRevision)
	if err != nil {
		slog.Default().Warn("night session: the night definition could not be read", "session", rec.ID, "error", err)
		return unreadable(unread)
	}
	var payload config.NightSessionPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		slog.Default().Warn("night session: the night definition could not be read", "session", rec.ID, "error", err)
		return unreadable(unread)
	}
	rows, err := deps.NightSessions.ListNightCueOutboxRows(ctx, rec.ID, rec.Cycle)
	if err != nil {
		slog.Default().Warn("night session: the cue record could not be read", "session", rec.ID, "error", err)
		return unreadable(unread)
	}
	byKey := make(map[string]store.NightCueOutboxRecord, len(rows))
	for _, row := range rows {
		byKey[row.Phase+"\x00"+row.CueName] = row
	}

	out := make([]v1.NightCue, 0, len(payload.EnterShow.Cues)+len(payload.EnterResting.Cues))
	out = appendMappedNightCues(out, nightPhaseEnterShow, sortedNightCues(payload.EnterShow.Cues), byKey)
	out = appendMappedNightCues(out, nightPhaseEnterResting, sortedNightCues(payload.EnterResting.Cues), byKey)
	out = appendMappedNightCues(out, nightPhaseEnterEndOfNight, sortedNightCues(nightCustomEndOfNightCues(payload)), byKey)
	// The fade-out phase replays the enterShow definitions, so it is only
	// listed once rows for it exist rather than always showing a second,
	// permanently not_dispatched copy of that list.
	out = appendDispatchedNightCues(out, nightPhaseFadeOut, sortedNightCues(payload.EnterShow.Cues), byKey)
	return v1.NightCues{State: v1.NightEvidenceRecorded, Cues: out}
}

func appendMappedNightCues(out []v1.NightCue, phase string, cues []config.NightSessionCue, byKey map[string]store.NightCueOutboxRecord) []v1.NightCue {
	for _, cue := range cues {
		row, has := byKey[phase+"\x00"+cue.Name]
		out = append(out, mapNightCue(phase, cue, row, has))
	}
	return out
}

// appendDispatchedNightCues lists only the cues of phase that already have
// an outbox row in this cycle.
func appendDispatchedNightCues(out []v1.NightCue, phase string, cues []config.NightSessionCue, byKey map[string]store.NightCueOutboxRecord) []v1.NightCue {
	for _, cue := range cues {
		row, has := byKey[phase+"\x00"+cue.Name]
		if !has {
			continue
		}
		out = append(out, mapNightCue(phase, cue, row, true))
	}
	return out
}

// mapNightCue joins one configured cue against its outbox row, if any.
func mapNightCue(phase string, cue config.NightSessionCue, row store.NightCueOutboxRecord, hasRow bool) v1.NightCue {
	out := v1.NightCue{Name: cue.Name, Phase: phase, Role: cue.Role, Action: cue.Action}
	if !hasRow {
		out.State = nightCueStateNotDispatched
		out.Reason = "This cue has not run this cycle."
		return out
	}
	rev := row.ActionRevision
	out.ActionRevision = &rev
	out.State = row.State
	out.Outcome = row.Outcome
	out.Reason = nightOperatorReason(row.OutcomeReason)
	out.DispatchedAt = formatTimePtr(row.DispatchedAt)
	out.ResolvedAt = formatTimePtr(row.ResolvedAt)
	return out
}

func mapNightAuthorization(rec store.NightSessionRecord) v1.NightAuthorization {
	if rec.Issuer.IsZero() {
		return v1.NightAuthorization{
			State:  v1.NightEvidenceUnknown,
			Reason: "No command from a user is on record for this night. Automatic actions still run and are logged.",
		}
	}
	return v1.NightAuthorization{
		State:         v1.NightEvidenceRecorded,
		PrincipalID:   rec.Issuer.PrincipalID,
		PrincipalName: rec.Issuer.PrincipalName,
		Command:       rec.Issuer.Command,
		RecordedAt:    formatTimePtr(rec.Issuer.RecordedAt),
	}
}

// mapNightPowerPhase: a power-down whose phase has not resolved yet must
// say why it is still pending, not repeat the "has not been requested"
// text that is only true before any shutdown was requested at all.
func mapNightPowerPhase(rec store.NightSessionRecord) v1.NightPhaseEvidence {
	switch rec.PowerPhase {
	case "":
		if rec.ShutdownIntent == "power-down" {
			return v1.NightPhaseEvidence{State: v1.NightEvidenceUnknown, Reason: "Power down was requested. It waits until FPP is seen stopped, for 90 seconds at most."}
		}
		return v1.NightPhaseEvidence{State: v1.NightEvidenceUnknown, Reason: "Power down has not been requested."}
	case "not_configured":
		return v1.NightPhaseEvidence{State: v1.NightEvidenceNotConfigured, Reason: "This night has no power down step."}
	case nightPowerPhaseConfiguredNotDispatched:
		// nightpoweroff.go's own removal-policy runtime is running: this
		// value is overwritten with a final, terminal outcome (the default
		// case below) once it succeeds or a step stops it.
		return v1.NightPhaseEvidence{
			State:  v1.NightEvidenceUnknown,
			Reason: "Power down is running. Power is not confirmed off yet.",
		}
	default:
		return v1.NightPhaseEvidence{State: v1.NightEvidenceRecorded, Reason: rec.PowerPhase}
	}
}

// mapNightReadiness: a store error is distinguished from
// "no result exists yet", and a corrupt checks_json blob states the
// decode failure rather than silently rendering as zero checks.
func mapNightReadiness(ctx context.Context, deps Dependencies, rec store.NightSessionRecord, now time.Time, maxAge time.Duration) v1.NightReadiness {
	empty := v1.NightReadiness{Checks: []v1.NightReadinessCheck{}}
	if rec.ID == "" {
		empty.State = v1.NightEvidenceUnknown
		empty.Reason = nightNoSessionReason
		return empty
	}
	readiness, err := deps.NightSessions.GetLatestNightReadiness(ctx, rec.ID)
	if errors.Is(err, store.ErrNightReadinessNotFound) {
		empty.State = v1.NightEvidenceUnknown
		empty.Reason = nightReadinessNotRunReason
		return empty
	}
	if err != nil {
		empty.State = v1.NightEvidenceUnknown
		slog.Default().Warn("night readiness: the result could not be read", "session", rec.ID, "error", err)
		empty.Reason = "The coordinator could not read the readiness result. Reload the page."
		return empty
	}
	var stored []nightStoredCheck
	decodeReason := ""
	if jerr := json.Unmarshal([]byte(readiness.ChecksJSON), &stored); jerr != nil {
		slog.Default().Warn("night readiness: the stored checks could not be read", "session", rec.ID, "error", jerr)
		stored = nil
		decodeReason = "The saved checks could not be read. Run readiness again."
	}
	checks := make([]v1.NightReadinessCheck, 0, len(stored))
	for _, c := range stored {
		checks = append(checks, c.wire())
	}
	age := now.Sub(readiness.CompletedAt)
	return v1.NightReadiness{
		State: v1.NightEvidenceRecorded, Reason: decodeReason, Outcome: readiness.Outcome,
		OutcomeLabel: nightOutcomeLabels[readiness.Outcome],
		EpochID:      readiness.EpochID, CompletedAt: formatTime(readiness.CompletedAt),
		SameEpoch: readiness.EpochID == rec.ID,
		Fresh:     age >= 0 && age <= maxAge,
		Checks:    checks,
	}
}

// --- problems ---

const (
	ProblemTypeNightNotReady      = problemBaseURI + "night-not-ready"
	ProblemTypeNightStateRejected = problemBaseURI + "night-state-rejected"
	ProblemTypeNightAmbiguous     = problemBaseURI + "night-ambiguous"
)

// nightNotReadyProblem is showmeshctl's exitNightNotReady (26).
func nightNotReadyProblem(detail string) v1.Problem {
	return v1.Problem{Type: ProblemTypeNightNotReady, Title: "Night session not ready", Status: http.StatusConflict, Detail: detail}
}

// nightStateRejectedProblem is showmeshctl's exitNightStateRejected (27).
func nightStateRejectedProblem(detail string) v1.Problem {
	return v1.Problem{Type: ProblemTypeNightStateRejected, Title: "Night command rejected by current state", Status: http.StatusConflict, Detail: detail}
}

// nightAmbiguousProblem is showmeshctl's exitNightAmbiguous (28).
func nightAmbiguousProblem(detail string) v1.Problem {
	return v1.Problem{Type: ProblemTypeNightAmbiguous, Title: "Night session is degraded", Status: http.StatusConflict, Detail: detail}
}

// reconcileOpenNightCycleOutcomesOnStartup closes every night_cycle_outcomes
// row this build finds still open. The cycle its session is still playing was
// interrupted by the restart. Any other open row, including one stopped by a
// hold, belongs to a show that ended without its ending being saved, so it
// closes as unknown, between its own start and the next show's. Runs unconditionally,
// even when no current night session exists or it is already degraded,
// because a stale open row can outlive the session that opened it.
func reconcileOpenNightCycleOutcomesOnStartup(ctx context.Context, deps Dependencies, at time.Time, logger *slog.Logger) error {
	open, err := deps.NightSessions.ListOpenNightCycleOutcomes(ctx)
	if err != nil {
		return fmt.Errorf("list open night cycle outcomes: %w", err)
	}
	for _, rec := range open {
		outcome, reason, endedAt := store.NightCycleOutcomeInterrupted, "The coordinator restarted while the show was in progress.", at
		if sess, err := deps.NightSessions.GetNightSession(ctx, rec.SessionID); err == nil {
			playing := sess.State == nightStateLive && sess.Cycle == rec.Cycle
			held := playing && nightStopHoldStands(sess)
			if !playing || held {
				outcome, reason, endedAt = store.NightCycleOutcomeUnknown, nightCycleEndingLostReason, sess.StateEnteredAt
			}
			if held {
				endedAt = sess.StopHold.At
			}
		}
		rows, err := deps.NightSessions.ListNightCycleOutcomes(ctx, rec.SessionID)
		if err != nil {
			return fmt.Errorf("list night cycle outcomes %s: %w", rec.SessionID, err)
		}
		for _, next := range rows {
			if next.Cycle > rec.Cycle && next.ShowStartedAt.Before(endedAt) {
				endedAt = next.ShowStartedAt
			}
		}
		if err := deps.NightSessions.CloseNightCycleOutcome(ctx, rec.SessionID, rec.Cycle, endedAt, outcome, reason); err != nil && err != store.ErrNightCycleOutcomeNotFound {
			return fmt.Errorf("close night cycle outcome %s/%d: %w", rec.SessionID, rec.Cycle, err)
		}
		if logger != nil {
			logger.Warn("night cycle outcome reconciliation: closed a cycle left open", "sessionId", rec.SessionID, "cycle", rec.Cycle, "outcome", outcome)
		}
	}
	return nil
}

// ReconcileNightSessionOnStartup runs once, synchronously, before the
// coordinator starts serving requests (see [ReconcileStrandedFPPCommands]
// for the identical timing rationale). Pending cue outbox rows are
// resolved first, then the session's own state is reconciled against fresh
// FPP evidence. A state this build cannot confirm safe to resume is marked
// degraded rather than resumed by guess; end-session remains the way out.
func ReconcileNightSessionOnStartup(ctx context.Context, deps Dependencies, now func() time.Time, logger *slog.Logger) error {
	deps = deps.withDefaults()
	at := now()
	if err := reconcileOpenNightCycleOutcomesOnStartup(ctx, deps, at, logger); err != nil {
		return fmt.Errorf("api: reconcile night session on startup: %w", err)
	}

	rec, ok, err := deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		return fmt.Errorf("api: reconcile night session on startup: %w", err)
	}
	if !ok || rec.Degraded {
		return nil
	}
	h := &handlers{deps: deps, clock: now, logger: logger}

	if err := h.nightReconcileCueOutbox(ctx, at, rec); err != nil {
		return fmt.Errorf("api: reconcile night session on startup: %w", err)
	}

	reason := h.nightStartupDegradeReason(ctx, at, rec)
	if reason == "" {
		return nil
	}
	if err := h.nightSessionInTx(ctx, func(ctx context.Context, tx *store.Tx, withEvents bool) error {
		cur, ok, err := tx.GetCurrentNightSession(ctx)
		if err != nil || !ok || cur.ID != rec.ID {
			return err
		}
		cur.Degraded = true
		cur.DegradedReason = reason
		return h.nightUpdateSessionTx(ctx, tx, cur, at, withEvents)
	}); err != nil {
		return fmt.Errorf("api: reconcile night session on startup: mark degraded: %w", err)
	}
	if logger != nil {
		logger.Warn("night session reconciliation: session marked degraded on startup", "sessionId", rec.ID, "state", rec.State, "reason", reason)
	}
	return nil
}

// nightStartupDegradeReason returns "" when rec may resume, or the reason
// it may not. RESTING-MODE.md §11's three resumable cases are live
// playback, the exact one-shot resting item, and end-of-night repeat; a
// session caught mid-transition is not among them.
func (h *handlers) nightStartupDegradeReason(ctx context.Context, now time.Time, rec store.NightSessionRecord) string {
	switch rec.State {
	case nightStateLive:
		return h.nightStartupReconcilePlayback(ctx, now, rec, nightAnchorPurposeShow,
			nightDegradedRestartShowFact)
	case nightStateRestingIntershow:
		return h.nightStartupReconcilePlayback(ctx, now, rec, nightAnchorPurposeRestingOneShot,
			nightDegradedRestartRestingFact)
	case nightStateEndOfNightResting:
		return h.nightStartupReconcilePlayback(ctx, now, rec, nightAnchorPurposeRestingRepeat,
			nightDegradedRestartEndNightFact)
	case nightStateTransitionToShow, nightStateTransitionToResting:
		return nightDegradedReason(nightDegradedRestartMidFact)
	}
	return ""
}

// nightStartupReconcilePlayback checks rec's persisted anchor against fresh
// FPP evidence. Agreement resumes observation and launches nothing;
// disagreement, or evidence this coordinator cannot read at all, degrades
// with a stated reason.
func (h *handlers) nightStartupReconcilePlayback(ctx context.Context, now time.Time, rec store.NightSessionRecord, purpose, subject string) string {
	anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON)
	if !has || anchor.Purpose != purpose {
		return nightDegradedReason("%s", subject)
	}
	if anchor.ObservedAt.IsZero() {
		// Dispatched but never confirmed before the restart: the loop's own
		// pending-observation path re-derives it from fresh evidence.
		return ""
	}

	obs := nightObservePlayback(ctx, h.deps.Observations, anchor.FPPInstanceID, time.Time{}, now)
	if !obs.Current {
		return nightDegradedReason("%s", subject)
	}

	if bad, reason := nightBoundaryContradicted(anchor, obs, now); bad {
		h.logWarn("night session reconciliation: playback does not match the saved session", "sessionId", rec.ID, "reason", reason)
		return nightDegradedReason(nightDegradedRestartMismatchFact)
	}
	return ""
}

// nightCueActionIDs maps every configured cue's phase and name to the
// show.action it invokes. The fade-out phase replays the enterShow list.
func nightCueActionIDs(payload config.NightSessionPayload) map[string]string {
	out := make(map[string]string, 2*len(payload.EnterShow.Cues)+len(payload.EnterResting.Cues))
	for _, cue := range payload.EnterShow.Cues {
		out[nightPhaseEnterShow+"\x00"+cue.Name] = cue.Action
		out[nightPhaseFadeOut+"\x00"+cue.Name] = cue.Action
	}
	for _, cue := range payload.EnterResting.Cues {
		out[nightPhaseEnterResting+"\x00"+cue.Name] = cue.Action
	}
	for _, cue := range nightCustomEndOfNightCues(payload) {
		out[nightPhaseEnterEndOfNight+"\x00"+cue.Name] = cue.Action
	}
	return out
}

// nightCustomEndOfNightCues is enterEndOfNight's own cue list: empty
// unless its mode is custom, because the other modes run no cues of their own.
func nightCustomEndOfNightCues(payload config.NightSessionPayload) []config.NightSessionCue {
	if payload.EndOfNightMode() != config.NightSessionEndOfNightModeCustom {
		return nil
	}
	return payload.EnterEndOfNight.Cues
}

// nightReconcileCueOutbox resolves the current cycle's outbox before any
// boundary is reconstructed: a row left mid-dispatch by the restart, whose
// action carries no stable retry identity, becomes terminally ambiguous
// rather than being retried into a possible duplicate.
func (h *handlers) nightReconcileCueOutbox(ctx context.Context, now time.Time, rec store.NightSessionRecord) error {
	if rec.ID == "" {
		return nil
	}
	rows, err := h.deps.NightSessions.ListNightCueOutboxRows(ctx, rec.ID, rec.Cycle)
	if err != nil {
		return fmt.Errorf("list night cue outbox rows: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		return fmt.Errorf("read the pinned night.session revision: %w", err)
	}
	actionByCue := nightCueActionIDs(payload)

	for _, row := range rows {
		if row.State != nightCueStateDispatched {
			continue
		}
		actionID, known := actionByCue[row.Phase+"\x00"+row.CueName]
		if !known {
			continue
		}
		action, aerr := nightResolveShowActionRevision(ctx, h.deps.Config, actionID, row.ActionRevision)
		if aerr != nil || nightCueRetryableByIdentity(action.Target) {
			continue
		}
		row.State = nightCueStateAmbiguous
		row.Outcome = nightCueOutcomeAmbiguous
		row.OutcomeReason = nightCueStrandedReason
		resolvedAt := now
		row.ResolvedAt = &resolvedAt
		if uerr := h.deps.NightSessions.UpdateNightCueOutboxRow(ctx, row); uerr != nil {
			return fmt.Errorf("resolve stranded night cue row: %w", uerr)
		}
	}
	return nil
}

// nightMapAudioStep is one durable audio step's wire shape, shared by the
// background-audio and announcement-session sequences.
func nightMapAudioStep(row store.NightCueOutboxRecord, sequence, kind, nodeID string) v1.NightBackgroundAudioStep {
	return v1.NightBackgroundAudioStep{
		Sequence: sequence, Phase: row.Phase, CueName: row.CueName, NodeID: nodeID, Kind: kind,
		ActionRevision: row.ActionRevision,
		State:          row.State, Outcome: row.Outcome, Reason: nightOperatorReason(row.OutcomeReason),
		DispatchedAt: formatTimePtr(row.DispatchedAt), ResolvedAt: formatTimePtr(row.ResolvedAt),
	}
}
