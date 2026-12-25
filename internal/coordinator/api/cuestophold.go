package api

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
)

const (
	cueNodeStartStoppedReason = "The show was stopped before this cue's audio and video started. Start the cue again if it is still wanted."
	audioStartStoppedReason   = "The show was stopped before this audio started. Start it again if it is still wanted."
)

type cueStopCountKey struct{}

// withCueStopCount marks ctx as work beginning now. An emergency stop after
// this holds every action, node start and audio start sent under ctx.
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

// cueNodeStartHeld returns the refusal reason after an emergency stop or in a
// weather delay, and "" otherwise. A failed read does not hold the node: the
// refusal is replayed for the whole entry, so one bad read would silence it.
func (h *handlers) cueNodeStartHeld(ctx context.Context) string {
	if h.cueStopped(ctx) {
		return cueNodeStartStoppedReason
	}
	delayed, err := h.weatherDelayActive(ctx)
	if err != nil {
		h.logWarn("cue activation dispatch: failed to read weather delay state; starting this node's cue anyway", "error", err)
		return ""
	}
	if delayed {
		return cueActionWeatherDelayReason
	}
	return ""
}

// audioStartHeld reports whether action would start sound under work an
// emergency stop has overtaken. Unmarked work is never held.
func (h *handlers) audioStartHeld(ctx context.Context, action string) bool {
	return (action == "audio.session.start" || action == "audio.session.resume") && h.cueStopped(ctx)
}

// cueEntryArrivals holds, per player, the stop count when the entry it is on
// was first reported. It is kept in memory, like the stop count itself.
type cueEntryArrivals struct {
	mu       sync.Mutex
	byPlayer map[string]cueEntryArrival
}

type cueEntryArrival struct{ occurrence, stops int64 }

// cueEntryArrivalsByStore gives the API and the loop, which have handlers of
// their own, one record per observation store.
var cueEntryArrivalsByStore sync.Map

var unkeyedCueEntryArrivals cueEntryArrivals

func (h *handlers) cueEntryArrivals() *cueEntryArrivals {
	if h.deps.FPPObservations == nil || !reflect.TypeOf(h.deps.FPPObservations).Comparable() {
		return &unkeyedCueEntryArrivals
	}
	v, _ := cueEntryArrivalsByStore.LoadOrStore(h.deps.FPPObservations, &cueEntryArrivals{})
	return v.(*cueEntryArrivals)
}

func (a *cueEntryArrivals) note(player string, occurrence, stops int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.byPlayer == nil {
		a.byPlayer = map[string]cueEntryArrival{}
	}
	a.byPlayer[player] = cueEntryArrival{occurrence: occurrence, stops: stops}
}

func (a *cueEntryArrivals) stopsAt(player string, occurrence int64) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	arrival, ok := a.byPlayer[player]
	return arrival.stops, ok && arrival.occurrence == occurrence
}

// withCueEntryStopCount marks ctx as work that began when obs's entry was
// reported. ok is false for an entry reported after a stop this pass began
// before: the next pass takes it, so it is not held by that stop.
func (h *handlers) withCueEntryStopCount(ctx context.Context, obs store.FPPPlaylistEntryObservationRecord) (_ context.Context, ok bool) {
	stops, known := h.cueEntryArrivals().stopsAt(obs.InstanceUUID, obs.EntryOccurrenceSequence)
	if !known {
		return ctx, true
	}
	if stops > h.cueStopCount(ctx) {
		return ctx, false
	}
	return context.WithValue(ctx, cueStopCountKey{}, stops), true
}

// holdCueNodeStart resolves an already-recorded cue.activate as refused
// without sending it, so a repeat tick replays the refusal and starts nothing.
func (h *handlers) holdCueNodeStart(ctx context.Context, now time.Time, nodeID, commandID string, act cueactivation.Activation, issuer cueActivationIssuer, reason string) cueActivationDispatchOutcome {
	resolvedAt := h.now()
	result, _ := json.Marshal(cueActivationResultPayload{Outcome: outcomeWordRefused, Reason: reason})
	if err := h.updateCommandOutcomeBounded(ctx, commandID, store.CommandOutcomeUpdate{
		ResolvedAt: &resolvedAt, State: strPtr("resolved"), ResultJSON: strPtr(string(result)),
		OutcomeState: strPtr(outcomeWordRefused), OutcomeReason: strPtr(reason),
	}); err != nil {
		h.logWarn("cue activation dispatch: failed to record a held node start", "commandId", commandID, "nodeId", nodeID, "error", err)
	}
	h.writeCueActivationOutcomeAudit(ctx, now, nodeID, act, issuer, outcomeWordRefused, reason)
	h.logWarn("cue activation dispatch: this node's start was held; not starting it", "nodeId", nodeID, "cueId", act.CueID, "reason", reason)
	return cueActivationDispatchOutcome{NodeID: nodeID, HeldReason: reason}
}
