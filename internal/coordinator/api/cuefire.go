package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync/atomic"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/cueactivate"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
)

// This file is the operator-fired cue-activation HTTP surface: POST /api/v1/cues/{id}/activate,
// an operator hand-firing one Cue directly from Live Control's
// Announcements control. It is the one path onto
// [handlers.dispatchOneCueActivation] (cueactivationdispatch.go) that does
// not run through the automatic FPP-observation-driven [CueActivationLoop]
// (cueactivationloop.go) at all - there is no FPP playlist entry behind
// this call, only an operator's own click.
//
// This handler calls [handlers.scheduleCueActivations] and
// dispatchCueActivationsConcurrently directly (cueactivationdispatch.go),
// never dispatchCueActivations itself: that wrapper also fires
// safeDispatchPrepareAheadAudio, which guesses the NEXT PLAYLIST entry -
// meaningless, and wrong, for a hand-fired announcement that has no
// playlist behind it at all. It still reaches the identical ADR-049
// decision 3 scheduling step and concurrent per-node dispatch that
// wrapper uses, per that ADR's own "not two implementations" rule -
// see cueactivationschedule.go's own doc comment.
//
// It always resolves live (pin == nil, ADR-033 program mode's own
// behavior): see [cueactivate.ResolveDirectCueActivations]'s own doc
// comment for why a hand-fired announcement has no frozen show-mode pin
// to reuse.

// cueFireProbeSteps is how many scheduleProbeStepTimeout-bounded waits a
// Fire's own scheduling round may pay before dispatch even starts: apply,
// prepare and clear (readScheduleProbe) plus awaitScheduleProbeIdle.
const cueFireProbeSteps = 4

// cueFireHTTPWriteDeadlineMargin matches audioHandlerWriteDeadlineMargin
// (audiodispatch.go), the same hazard one route over.
const cueFireHTTPWriteDeadlineMargin = 10 * time.Second

// cueFireHTTPWriteDeadline bounds this endpoint's own HTTP write deadline,
// set before scheduling: the server's shared WriteTimeout would otherwise
// sever the response out from under a still-working dispatch round.
func cueFireHTTPWriteDeadline() time.Duration {
	return cueFireProbeSteps*scheduleProbeStepTimeout + cueActivationConfirmDeadline + cueFireHTTPWriteDeadlineMargin
}

// scopeCueActivate exists only so api.go's route registration can take
// its address - see scopeActionInvoke's identical pattern (actioninvoke.go).
var scopeCueActivate = identity.ScopeCueActivate

// cueDirectActivationRunnerInstance is [cueactivation.Activation.
// RunnerInstance]'s fixed value for every directly-fired activation this
// route builds: there is no FPP instance behind a manual Fire click, so
// this names the origin plainly (distinct from any real FPP instance
// UUID) rather than leaving the field looking like one. WHO fired it is
// still recorded precisely, on the dispatch's own audit entry
// (cueActivationIssuer, cueactivationdispatch.go) - this constant only
// answers "what kind of thing reported this activation".
const cueDirectActivationRunnerInstance = "live-control"

// cueDirectActivationNonce is [cueactivate.ResolveDirectCueActivations]'s
// own occurrenceNonce source: an atomic, process-lifetime counter, added
// to the dispatch-time clock reading, so two operator clicks - however
// close together - never resolve to the same ActivationID and have the
// second mistaken for a replay of the first.
var cueDirectActivationNonce atomic.Int64

func nextCueDirectActivationNonce(now time.Time) int64 {
	return now.UnixNano() + cueDirectActivationNonce.Add(1)
}

// handleActivateCue serves POST /api/v1/cues/{id}/activate, behind
// writeGuard(&scopeCueActivate, ...). It takes no request body: a manual
// Fire is inherently a fresh operator action every time it is clicked,
// never a request this route should treat as a retry-replay of an
// earlier one, so there is no client-supplied idempotency key to accept -
// dispatchOneCueActivation's own act.ActivationID (minted fresh per call
// via [nextCueDirectActivationNonce]) is this route's only idempotency
// identity, exactly as it is for the automatic activation loop.
//
// 202 Accepted, never 200: the response's own per-node outcomes are this
// coordinator's own evidence, gathered synchronously (dispatchOneCueActivation
// awaits each node's own result before returning) before this response is
// written - never a claim of success, and never collapsed into one
// verdict across nodes.
//
// A request that would dispatch to ZERO nodes is refused outright (400),
// never answered 202 with an empty nodes array: an operator's explicit
// Fire click that reaches nothing is a refusal to act, not "nothing to
// report" - see the two invalidParameterProblem calls below, one per
// distinct reason (no active show at all, versus an active show whose
// Cue catalog resolves this Cue on no node).
func (h *handlers) handleActivateCue(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(cueFireHTTPWriteDeadline()))
	ctx := h.withCueStopCount(r.Context())
	cueID := r.PathValue("id")

	if active, err := h.weatherDelayActive(ctx); err != nil {
		h.writeInternalError(w, now, "check weather delay state", err)
		return
	} else if active {
		writeProblem(w, h.logger, now, weatherDelayActiveProblem("A weather delay is active. Resume the show to activate Cues."))
		return
	}

	if h.deps.AssetManifests == nil {
		h.writeInternalError(w, now, "activate cue", errors.New("no asset manifest store is configured on this coordinator"))
		return
	}

	if _, err := h.deps.AssetManifests.GetConfigObject(ctx, config.ShowCueConfigKind, cueID); err != nil {
		if errors.Is(err, store.ErrConfigObjectNotFound) {
			writeProblem(w, h.logger, now, resourceNotFoundProblem(fmt.Sprintf("no show.cue with id %q exists", cueID)))
			return
		}
		h.writeInternalError(w, now, "get show.cue for activation", err)
		return
	}

	// Checked here, before resolution, so the two empty-activations causes
	// below stay distinguishable: resolveActivationsForCue's own doc
	// comment already treats "no active show" as an unconditional empty
	// map, which would otherwise be indistinguishable from "an active
	// show whose catalog resolves this Cue on no node".
	active, err := assetsync.ResolveActiveShow(ctx, h.deps.AssetManifests)
	if err != nil {
		h.writeInternalError(w, now, "resolve active show", err)
		return
	}
	if !active.Configured {
		writeProblem(w, h.logger, now, invalidParameterProblem(
			fmt.Sprintf("no active show is configured; there is nothing to fire %q against", cueID)))
		return
	}

	nonce := nextCueDirectActivationNonce(now)
	activations, err := cueactivate.ResolveDirectCueActivations(ctx, h.deps.AssetManifests, now, cueID, cueDirectActivationRunnerInstance, nonce)
	if err != nil {
		h.writeInternalError(w, now, "resolve direct cue activations", err)
		return
	}
	if len(activations) == 0 {
		writeProblem(w, h.logger, now, invalidParameterProblem(
			fmt.Sprintf("%q resolves on no node: no node's own Cue catalog currently declares any output for it", cueID)))
		return
	}

	ac := authFromContext(ctx)
	issuer := cueActivationIssuer{
		PrincipalID:   ac.result.Principal.ID,
		PrincipalName: ac.result.Principal.Name,
		Form:          ac.result.Form,
		CredentialID:  ac.result.CredentialID,
	}

	// Never dispatchCueActivations - see this file's own doc comment for
	// why: that wrapper's own safeDispatchPrepareAheadAudio call guesses a
	// playlist entry that does not exist here. scheduleCueActivations and
	// dispatchCueActivationsConcurrently are called directly instead, so
	// this route reaches the identical ADR-049 decision 3 scheduling step
	// and concurrent per-node dispatch the Playlist path's own
	// dispatchCueActivations wraps, per that ADR's own "not two
	// implementations" rule.
	// The cue's show actions are sent before the node dispatch starts, up to
	// cueActionsSendBudget; the response carries their outcomes as known then.
	actionsCtx := context.WithoutCancel(ctx)
	actionsRun := h.startCueActions(actionsCtx, nil, activations, nonce, issuer)
	if actionsRun != nil {
		_ = http.NewResponseController(w).SetWriteDeadline(now.Add(cueFireHTTPWriteDeadline() + cueActionsSendBudget))
	}
	actionsRun.waitSent()
	ctx = withCueActionsRun(ctx, actionsRun)

	if !h.cueStopped(ctx) {
		h.scheduleCueActivations(ctx, now, activations, issuer, nil)
	}
	outcomes := dispatchCueActivationsConcurrently(activations, func(nodeID string, act cueactivation.Activation) cueActivationDispatchOutcome {
		return h.dispatchOneCueActivation(ctx, now, nodeID, act, issuer, nil)
	})
	actions := actionsRun.snapshot()
	if actionsRun != nil {
		go h.finishCueActions(actionsCtx, actionsRun, activations, nonce, issuer)
	}
	nodes := make([]v1.CueActivationNodeOutcome, len(outcomes))
	for i, outcome := range outcomes {
		nodes[i] = cueActivateWireOutcome(outcome)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })

	aligned, unalignedReason, scheduledAtNs := cueActivationAlignment(activations)
	if aligned {
		// The coordinator's own scheduling round (above) only ever sees
		// whether IT could pick and dispatch one shared instant; it has no
		// way to know whether a target node's own clock actually honored
		// that instant once the command reached it. A node's own confirmed
		// result carries UnalignedReason when it did not (cuefire.go's own
		// cueActivateWireOutcome, fed from cueActivationNodeUnalignedReasonFromResult),
		// covering both a missed instant and an unusable clock provider
		// alike, so a caller that only inspected the pre-dispatch schedule
		// would report "aligned" for a Cue that a real node never started
		// at the shared instant.
		if nodeID, reason, ok := firstConfirmedUnalignedReason(nodes); ok {
			aligned = false
			h.logWarn("cue activation: node did not honor the shared start time", "node", nodeID, "reason", reason)
			unalignedReason = fmt.Sprintf("Node %s did not start at the shared time. It started when the command arrived.", nodeID)
			scheduledAtNs = nil
		}
	}
	// A held node never started, so no shared start can be reported.
	for _, outcome := range outcomes {
		if outcome.HeldReason != "" {
			aligned, unalignedReason, scheduledAtNs = false, outcome.HeldReason, nil
			break
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	jsonEncode(w, v1.CueActivateResponse{
		ServerTime: formatTime(now), CueID: cueID, Nodes: nodes, Actions: actions,
		Aligned: aligned, UnalignedReason: unalignedReason, ScheduledAtNs: scheduledAtNs,
	})
}

// cueActivateWireOutcome renders one node's own [cueActivationDispatchOutcome]
// (cueactivationdispatch.go) onto the wire, in the shared "confirmed" |
// "unconfirmed" | "refused" | "failed" vocabulary (ADR-020,
// [outcomeWordConfirmed] and its siblings, actioninvoke.go) every other
// command route already reports outcomes in:
//
//   - Err != nil: this coordinator's own dispatch attempt failed before
//     any node result could ever exist - "failed".
//   - AuthorizeOutcome != "": THIS coordinator's own pre-dispatch refusal
//     (cueactivate.Authorize) - nothing was ever published - "refused".
//   - HeldReason != "": a stop or weather delay came first, nothing was sent -
//     "refused".
//   - Dispatched && Confirmed: the node's own result reported the
//     activation authorized and applied - "confirmed".
//   - Dispatched && a NodeOutcome was received: the node itself refused
//     or failed to apply it - "refused", carrying the node's own outcome
//     word as the reason.
//   - Dispatched with no NodeOutcome: published, but no confirmed result
//     arrived before the deadline - "unconfirmed", never conflated with
//     acceptance (ADR-003).
func cueActivateWireOutcome(o cueActivationDispatchOutcome) v1.CueActivationNodeOutcome {
	switch {
	case o.Err != nil:
		return v1.CueActivationNodeOutcome{NodeID: o.NodeID, Outcome: outcomeWordFailed, OutcomeReason: o.Err.Error()}
	case o.AuthorizeOutcome != "":
		reason := o.AuthorizeReason
		if reason == "" {
			reason = string(o.AuthorizeOutcome)
		}
		return v1.CueActivationNodeOutcome{NodeID: o.NodeID, Outcome: outcomeWordRefused, OutcomeReason: reason}
	case o.HeldReason != "":
		return v1.CueActivationNodeOutcome{NodeID: o.NodeID, Outcome: outcomeWordRefused, OutcomeReason: o.HeldReason}
	case o.Dispatched && o.Confirmed:
		return v1.CueActivationNodeOutcome{
			NodeID: o.NodeID, Dispatched: true, Confirmed: true, Outcome: outcomeWordConfirmed,
			UnalignedReason:         cueNodeUnalignedSentence(o.UnalignedReason),
			StartTrigger:            o.StartTrigger,
			TriggerSequenceFilename: o.TriggerSequenceFilename,
			TriggerArrivalNs:        o.TriggerArrivalNs,
			StartLeadMs:             o.StartLeadMs,
			PreparedLate:            o.PreparedLate,
		}
	case o.Dispatched && o.NodeOutcome != "":
		return v1.CueActivationNodeOutcome{NodeID: o.NodeID, Dispatched: true, Outcome: outcomeWordRefused, OutcomeReason: o.NodeOutcome}
	case o.Dispatched:
		return v1.CueActivationNodeOutcome{
			NodeID: o.NodeID, Dispatched: true, Outcome: outcomeWordUnconfirmed,
			OutcomeReason: "This node did not confirm in time. Check that the node is online.",
		}
	default:
		return v1.CueActivationNodeOutcome{NodeID: o.NodeID, Outcome: outcomeWordFailed, OutcomeReason: "No result was recorded for this node. Check that the node is online."}
	}
}

// firstConfirmedUnalignedReason returns the first (by NodeID, so
// deterministic against nodes already sorted by handleActivateCue) node
// that confirmed its activation but reported a non-empty UnalignedReason.
// ok is false when no node did.
func firstConfirmedUnalignedReason(nodes []v1.CueActivationNodeOutcome) (nodeID, reason string, ok bool) {
	for _, n := range nodes {
		if n.Confirmed && n.UnalignedReason != "" {
			return n.NodeID, n.UnalignedReason, true
		}
	}
	return "", "", false
}

// cueNodeUnalignedSentence replaces a node's own reason, which names agent
// internals, with one sentence an operator can act on.
func cueNodeUnalignedSentence(reason string) string {
	if reason == "" {
		return ""
	}
	return "This node started when the command arrived, not at the shared time."
}
