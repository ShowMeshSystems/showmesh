package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
)

const cueNodeStartStoppedReason = "The show was stopped before this cue's audio and video started. Start the cue again if it is still wanted."

type cueStopCountKey struct{}

// withCueStopCount marks ctx as cue work beginning now. An emergency stop
// after this holds every action and node start sent under ctx.
func (h *handlers) withCueStopCount(ctx context.Context) context.Context {
	return context.WithValue(ctx, cueStopCountKey{}, h.nightStops().count.Load())
}

// cueStopCount is the stop count when ctx's cue work began, or the count now
// when ctx is not marked.
func (h *handlers) cueStopCount(ctx context.Context) int64 {
	if n, ok := ctx.Value(cueStopCountKey{}).(int64); ok {
		return n
	}
	return h.nightStops().count.Load()
}

// cueStopped reports whether an emergency stop fired since ctx's cue work began.
func (h *handlers) cueStopped(ctx context.Context) bool {
	return h.nightStops().count.Load() != h.cueStopCount(ctx)
}

// holdCueNodeStart resolves an already-recorded cue.activate as refused
// without sending it, so a repeat tick replays the refusal and starts nothing.
func (h *handlers) holdCueNodeStart(ctx context.Context, now time.Time, nodeID, commandID string, act cueactivation.Activation, issuer cueActivationIssuer) cueActivationDispatchOutcome {
	resolvedAt := h.now()
	result, _ := json.Marshal(cueActivationResultPayload{Outcome: outcomeWordRefused, Reason: cueNodeStartStoppedReason})
	if err := h.updateCommandOutcomeBounded(ctx, commandID, store.CommandOutcomeUpdate{
		ResolvedAt: &resolvedAt, State: strPtr("resolved"), ResultJSON: strPtr(string(result)),
		OutcomeState: strPtr(outcomeWordRefused), OutcomeReason: strPtr(cueNodeStartStoppedReason),
	}); err != nil {
		h.logWarn("cue activation dispatch: failed to record a held node start", "commandId", commandID, "nodeId", nodeID, "error", err)
	}
	h.writeCueActivationOutcomeAudit(ctx, now, nodeID, act, issuer, outcomeWordRefused, cueNodeStartStoppedReason)
	h.logWarn("cue activation dispatch: the show was stopped before this node was started; not starting it", "nodeId", nodeID, "cueId", act.CueID)
	return cueActivationDispatchOutcome{NodeID: nodeID, HeldReason: cueNodeStartStoppedReason}
}
