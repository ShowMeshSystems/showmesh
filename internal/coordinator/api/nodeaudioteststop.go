package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	// nodeAudioTestStopStateID is the audio session row that holds a node's
	// stop state. No command can name it: a session id never contains "/".
	nodeAudioTestStopStateID = nodeAudioTestSessionID + "/stop"

	nodeAudioTestStopByOperator  = "operator"
	nodeAudioTestStopByAutomatic = "automatic"
)

// nodeAudioTestStopState is what the coordinator knows about stops of one
// node's test. Since is nil unless a stop is unconfirmed.
type nodeAudioTestStopState struct {
	Since *time.Time `json:"since,omitempty"`
	By    string     `json:"by,omitempty"`

	// LastSentAt is when the latest unconfirmed stop was sent. Only evidence
	// newer than it clears the state.
	LastSentAt time.Time `json:"lastSentAt"`

	// ConfirmedAt is when the latest confirmed stop was sent, so an older
	// stop that times out later does not set the state again.
	ConfirmedAt time.Time `json:"confirmedAt"`
}

// nodeAudioTestStopMu guards every read-then-write of a stop state. It is
// shared because several handlers instances use one store.
var nodeAudioTestStopMu sync.Mutex

func nodeAudioTestStopReason(nodeID, by string) string {
	if by == nodeAudioTestStopByAutomatic {
		return fmt.Sprintf("Node %s did not confirm the automatic stop of its audio test, so the test may still be playing. Stop it again, or silence the node.", nodeID)
	}
	return fmt.Sprintf("Node %s did not confirm that its audio test stopped, so the test may still be playing. Stop it again, or silence the node.", nodeID)
}

// readNodeAudioTestStop returns the node's stop state and its stored revision.
func (h *handlers) readNodeAudioTestStop(ctx context.Context, nodeID string) (nodeAudioTestStopState, uint64, error) {
	var state nodeAudioTestStopState
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestStopStateID)
	if errors.Is(err, store.ErrAudioSessionNotFound) {
		return state, 0, nil
	}
	if err != nil {
		return state, 0, err
	}
	if err := json.Unmarshal([]byte(rec.DesiredJSON), &state); err != nil {
		return state, rec.Revision, fmt.Errorf("decode audio test stop state: %w", err)
	}
	return state, rec.Revision, nil
}

// changeNodeAudioTestStop applies change, which reports whether it changed
// anything, and records an event when a stop becomes unconfirmed or stops
// being so. clearedSummary is the text of the second event.
func (h *handlers) changeNodeAudioTestStop(ctx context.Context, nodeID, clearedSummary string, change func(*nodeAudioTestStopState) bool) {
	// A caller that left, or a coordinator shutting down, must not lose this.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbWriteTimeout)
	defer cancel()
	nodeAudioTestStopMu.Lock()
	defer nodeAudioTestStopMu.Unlock()

	state, revision, err := h.readNodeAudioTestStop(ctx, nodeID)
	if err != nil {
		h.logWarn("audio test: failed to read whether a stop is confirmed", "nodeId", nodeID, "error", err)
		return
	}
	was := state.Since != nil
	if !change(&state) {
		return
	}
	raw, err := json.Marshal(state)
	if err == nil {
		err = h.deps.AudioSessions.PutAudioSession(ctx, store.AudioSessionRecord{
			ID: nodeAudioTestStopStateID, NodeID: nodeID, DesiredJSON: string(raw), Revision: revision + 1,
		})
	}
	if err != nil {
		h.logWarn("audio test: failed to record whether a stop is confirmed", "nodeId", nodeID, "error", err)
		return
	}
	switch is := state.Since != nil; {
	case is && !was:
		h.recordNodeAudioTestEvent(ctx, nodeID, eventCategoryNodeAudioTestStopUnconfirmed, "warning", nodeAudioTestStopReason(nodeID, state.By))
	case was && !is:
		h.recordNodeAudioTestEvent(ctx, nodeID, eventCategoryNodeAudioTestStopped, "informational", clearedSummary)
	}
}

// executeAudioSessionDispatch sends one audio session command. Every stop of
// a node's audio test passes here, whichever route sent it, so this is where
// an unconfirmed one is recorded and a confirmed one clears it.
func (h *handlers) executeAudioSessionDispatch(ctx context.Context, now time.Time, in AudioDispatchInput) (v1.AudioSessionCommandResult, *v1.Problem, error) {
	stop := in.Action == string(pkgaudio.OperationSessionStop)
	if in.SessionID != nodeAudioTestSessionID || (!stop && in.Action != string(pkgaudio.OperationSessionClear)) {
		return h.sendAudioSessionCommand(ctx, now, in)
	}
	mayPlay := stop && h.nodeAudioTestStopMatters(ctx, now, in.NodeID)
	result, problem, err := h.sendAudioSessionCommand(ctx, now, in)
	switch {
	case problem != nil || result.Replay:
		// Nothing was sent now, so this says nothing new about the test.
	case err == nil && nodeAudioTestStopSettled(result):
		h.confirmNodeAudioTestStop(ctx, in.NodeID, now)
	case mayPlay:
		by := nodeAudioTestStopByOperator
		if in.nodeAudioTestAutomatic {
			by = nodeAudioTestStopByAutomatic
		}
		h.failNodeAudioTestStop(ctx, in.NodeID, now, by)
	}
	return result, problem, err
}

// executeAudioNodeSilenceDispatch silences one node. A confirmed Silence also
// stopped the node's audio test.
func (h *handlers) executeAudioNodeSilenceDispatch(ctx context.Context, now time.Time, in AudioNodeSilenceDispatchInput) (v1.AudioNodeSilenceResult, *v1.Problem, error) {
	result, problem, err := h.sendAudioNodeSilence(ctx, now, in)
	if err == nil && problem == nil && !result.Replay && result.Outcome == mqttproto.OutcomeConfirmed {
		h.confirmNodeAudioTestStop(ctx, in.NodeID, now)
	}
	return result, problem, err
}

func (h *handlers) confirmNodeAudioTestStop(ctx context.Context, nodeID string, sentAt time.Time) {
	h.changeNodeAudioTestStop(ctx, nodeID, fmt.Sprintf("Node %s confirmed that its audio test is stopped.", nodeID), func(s *nodeAudioTestStopState) bool {
		if sentAt.After(s.ConfirmedAt) {
			s.ConfirmedAt = sentAt
		}
		if !sentAt.Before(s.LastSentAt) {
			s.Since, s.By = nil, ""
		}
		return true
	})
}

func (h *handlers) failNodeAudioTestStop(ctx context.Context, nodeID string, sentAt time.Time, by string) {
	h.changeNodeAudioTestStop(ctx, nodeID, "", func(s *nodeAudioTestStopState) bool {
		if s.ConfirmedAt.After(sentAt) || h.nodeAudioTestReportedOverSince(h.now(), nodeID, sentAt) {
			return false
		}
		if s.Since == nil {
			s.Since, s.By = &sentAt, by
		}
		if sentAt.After(s.LastSentAt) {
			s.LastSentAt = sentAt
		}
		return true
	})
}

// nodeAudioTestStopMatters reports whether nodeID may have a test for a stop
// to end: one was sent to it since the last confirmed stop, or it reports one.
// Without this, a stop sent to a node that never ran a test would warn.
func (h *handlers) nodeAudioTestStopMatters(ctx context.Context, now time.Time, nodeID string) bool {
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestSessionID)
	if err != nil && !errors.Is(err, store.ErrAudioSessionNotFound) {
		return true
	}
	var sent struct {
		Media json.RawMessage `json:"media"`
	}
	if err == nil && (json.Unmarshal([]byte(rec.DesiredJSON), &sent) != nil || sent.Media != nil) {
		return true
	}
	over, stateAt := nodeAudioTestReportedOver(h.deps.Audio.NodeAudioObservations(nodeID), now)
	return !over && (err != nil || stateAt.After(rec.UpdatedAt.Add(nodeAudioTestReportMargin)))
}

// nodeAudioTestReportedOver reports whether the node's report lists its test
// as over or not at all, and when the listed state arrived. An old state, or
// a full report without the test, is not proof that it is over.
func nodeAudioTestReportedOver(obs []observation.Observation, now time.Time) (bool, time.Time) {
	for _, o := range obs {
		if o.Signal != audioSessionStateSignalID || o.Resource.Kind != observation.ResourceAudioSession || o.Resource.ID != nodeAudioTestSessionID {
			continue
		}
		state, _ := o.Value.(string)
		if o.StateAt(now) != observation.StateCurrent {
			return false, o.CollectedAt
		}
		switch pkgaudio.State(state) {
		case pkgaudio.StateStopped, pkgaudio.StateCompleted, pkgaudio.StateFailed:
			return true, o.CollectedAt
		}
		return false, o.CollectedAt
	}
	return !nodeAudioTestReportFull(obs), time.Time{}
}

// nodeAudioTestReportedOverSince reports whether a current report, measured by
// the node after sentAt and received well after it, shows the test over. Both
// times count: a report queued on the node arrives late but describes the past.
func (h *handlers) nodeAudioTestReportedOverSince(now time.Time, nodeID string, sentAt time.Time) bool {
	obs := h.deps.Audio.NodeAudioObservations(nodeID)
	if _, current := nodeAudioTestReportCollectedAt(obs, now); !current {
		return false
	}
	for _, o := range obs {
		engine := o.Signal == audioEngineStateSignalID && o.Resource.Kind == observation.ResourceNode
		test := o.Signal == audioSessionStateSignalID && o.Resource.ID == nodeAudioTestSessionID
		if (engine || test) && (o.ObservedAt == nil || !o.ObservedAt.After(sentAt) || !o.CollectedAt.After(sentAt.Add(nodeAudioTestReportMargin))) {
			return false
		}
	}
	over, _ := nodeAudioTestReportedOver(obs, now)
	return over
}

// clearNodeAudioTestStopOnReport ends an unconfirmed stop when the report that
// just arrived shows the test over. It works in the background.
func (h *handlers) clearNodeAudioTestStopOnReport(ctx context.Context, nodeID string) {
	h.nodeAudioTestStops.Add(1)
	go func() {
		defer h.nodeAudioTestStops.Done()
		// Most reports find nothing to clear, so they never take the lock.
		if state, _, err := h.readNodeAudioTestStop(ctx, nodeID); err != nil || state.Since == nil {
			return
		}
		h.changeNodeAudioTestStop(ctx, nodeID, fmt.Sprintf("Node %s reports that its audio test is over.", nodeID), func(s *nodeAudioTestStopState) bool {
			if s.Since == nil || !h.nodeAudioTestReportedOverSince(h.now(), nodeID, s.LastSentAt) {
				return false
			}
			s.Since, s.By = nil, ""
			return true
		})
	}()
}
