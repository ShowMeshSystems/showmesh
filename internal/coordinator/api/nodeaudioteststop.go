package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

	// nodeAudioTestStateTimeout bounds all the bookkeeping after a stop. With
	// the 15 second wait for the node it must fit the HTTP write deadline.
	nodeAudioTestStateTimeout = 2 * time.Second
)

// nodeAudioTestStopState is what the coordinator knows about stops of one
// node's test. Since is nil unless a stop is unconfirmed.
type nodeAudioTestStopState struct {
	Since *time.Time `json:"since,omitempty"`
	By    string     `json:"by,omitempty"`

	// LastSentAt is when the latest unconfirmed stop was sent, and NodeTime
	// is what the node's own clock read then. NodeTime is nil until the node
	// reports. Only evidence newer than both clears the state.
	LastSentAt time.Time  `json:"lastSentAt"`
	NodeTime   *time.Time `json:"nodeTime,omitempty"`

	// ConfirmedAt is when the latest confirmed stop was sent, so an older
	// stop that times out later does not set the state again.
	ConfirmedAt time.Time `json:"confirmedAt"`

	// CommandNodeTime is the node's own time in the first report after the
	// test command stored at CommandRevision. A later one by the same clock is
	// news about that command; an earlier one is a report delivered again.
	CommandRevision uint64    `json:"commandRevision,omitempty"`
	CommandNodeTime time.Time `json:"commandNodeTime"`
}

// nodeAudioTestStopLock guards every read-then-write of a stop state: one
// value in it means locked. It is shared because several handlers instances
// use one store, and a channel so that waiting for it can time out.
var nodeAudioTestStopLock = make(chan struct{}, 1)

// nodeAudioTestStarts counts the Play and Resume requests now running for each
// node. Their later commands are not stored yet, so the store cannot say so.
type nodeAudioTestStarts struct {
	mu    sync.Mutex
	nodes map[string]int
}

// begin counts one request in and returns what counts it out.
func (s *nodeAudioTestStarts) begin(nodeID string) func() {
	s.add(nodeID, 1)
	return func() { s.add(nodeID, -1) }
}

func (s *nodeAudioTestStarts) add(nodeID string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nodes == nil {
		s.nodes = map[string]int{}
	}
	if s.nodes[nodeID] += n; s.nodes[nodeID] == 0 {
		delete(s.nodes, nodeID)
	}
}

func (s *nodeAudioTestStarts) running(nodeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nodes[nodeID] > 0
}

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
func (h *handlers) changeNodeAudioTestStop(ctx context.Context, nodeID, clearedSummary string, change func(context.Context, *nodeAudioTestStopState) bool) error {
	// A caller that left, or a coordinator shutting down, must not lose this.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nodeAudioTestStateTimeout)
	defer cancel()
	err := h.changeNodeAudioTestStopLocked(ctx, nodeID, clearedSummary, change)
	if err != nil {
		h.logWarn("audio test: failed to record whether a stop is confirmed", "nodeId", nodeID, "error", err)
	}
	return err
}

func (h *handlers) changeNodeAudioTestStopLocked(ctx context.Context, nodeID, clearedSummary string, change func(context.Context, *nodeAudioTestStopState) bool) error {
	select {
	case nodeAudioTestStopLock <- struct{}{}:
		defer func() { <-nodeAudioTestStopLock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	state, revision, err := h.readNodeAudioTestStop(ctx, nodeID)
	if err != nil {
		return err
	}
	was := state.Since != nil
	if !change(ctx, &state) {
		return nil
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := h.deps.AudioSessions.PutAudioSession(ctx, store.AudioSessionRecord{
		ID: nodeAudioTestStopStateID, NodeID: nodeID, DesiredJSON: string(raw), Revision: revision + 1,
	}); err != nil {
		return err
	}
	switch is := state.Since != nil; {
	case is && !was:
		h.recordNodeAudioTestEvent(ctx, nodeID, eventCategoryNodeAudioTestStopUnconfirmed, "warning", nodeAudioTestStopReason(nodeID, state.By))
	case was && !is:
		h.recordNodeAudioTestEvent(ctx, nodeID, eventCategoryNodeAudioTestStopped, "informational", clearedSummary)
	}
	return nil
}

// nodeAudioTestSentStop is one stop or Silence, as it stood when it was sent.
type nodeAudioTestSentStop struct {
	at       time.Time
	nodeTime *time.Time
	by       string
	mayPlay  bool
}

// noteNodeAudioTestStopSent starts reading what must be known from before the
// send: whether there is a test to stop, and what the node's clock reads. It
// returns at once, so a slow store never delays the stop; the result waits.
func (h *handlers) noteNodeAudioTestStopSent(ctx context.Context, nodeID, by string, now time.Time) func() nodeAudioTestSentStop {
	noted := make(chan nodeAudioTestSentStop, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nodeAudioTestStateTimeout)
		defer cancel()
		noted <- nodeAudioTestSentStop{
			at: now, by: by, nodeTime: h.nodeAudioTestNodeTime(nodeID, now),
			mayPlay: h.nodeAudioTestStopMatters(ctx, now, nodeID),
		}
	}()
	return func() nodeAudioTestSentStop { return <-noted }
}

// nodeAudioTestStopIssuedBy names who sent a stop. The coordinator's own
// issuers all start with "system:".
func nodeAudioTestStopIssuedBy(issuerID string, automatic bool) string {
	if automatic || strings.HasPrefix(issuerID, "system:") {
		return nodeAudioTestStopByAutomatic
	}
	return nodeAudioTestStopByOperator
}

// executeAudioSessionDispatch sends one audio session command. Every stop of
// a node's audio test passes here, whichever route sent it, so this is where
// an unconfirmed one is recorded and a confirmed one clears it.
func (h *handlers) executeAudioSessionDispatch(ctx context.Context, now time.Time, in AudioDispatchInput) (v1.AudioSessionCommandResult, *v1.Problem, error) {
	stop := in.Action == string(pkgaudio.OperationSessionStop)
	if in.SessionID != nodeAudioTestSessionID || (!stop && in.Action != string(pkgaudio.OperationSessionClear)) {
		return h.sendAudioSessionCommand(ctx, now, in)
	}
	var sent func() nodeAudioTestSentStop
	if stop {
		sent = h.noteNodeAudioTestStopSent(ctx, in.NodeID, nodeAudioTestStopIssuedBy(in.IssuerID, in.nodeAudioTestAutomatic), now)
	}
	result, problem, err := h.sendAudioSessionCommand(ctx, now, in)
	switch {
	case problem != nil || result.Replay:
		// Nothing was sent now, so this says nothing new about the test.
	case err == nil && nodeAudioTestStopSettled(result):
		h.confirmNodeAudioTestStop(ctx, in.NodeID, now)
	case stop:
		_ = h.failNodeAudioTestStop(ctx, in.NodeID, sent())
	}
	return result, problem, err
}

// executeAudioNodeSilenceDispatch silences one node. A Silence stops the
// node's audio and timecode tests too, so it is recorded like a stop.
func (h *handlers) executeAudioNodeSilenceDispatch(ctx context.Context, now time.Time, in AudioNodeSilenceDispatchInput) (v1.AudioNodeSilenceResult, *v1.Problem, error) {
	sent := h.noteNodeAudioTestStopSent(ctx, in.NodeID, nodeAudioTestStopIssuedBy(in.IssuerID, false), now)
	result, problem, err := h.sendAudioNodeSilence(ctx, now, in)
	switch {
	case problem != nil || result.Replay:
	case err == nil && result.Outcome == mqttproto.OutcomeConfirmed:
		h.confirmNodeAudioTestStop(ctx, in.NodeID, now)
		h.noteNodeLTCTestSilenced(ctx, in.NodeID, now)
	default:
		_ = h.failNodeAudioTestStop(ctx, in.NodeID, sent())
	}
	return result, problem, err
}

func (h *handlers) confirmNodeAudioTestStop(ctx context.Context, nodeID string, sentAt time.Time) {
	_ = h.changeNodeAudioTestStop(ctx, nodeID, fmt.Sprintf("Node %s confirmed that its audio test is stopped.", nodeID), func(_ context.Context, s *nodeAudioTestStopState) bool {
		if sentAt.After(s.ConfirmedAt) {
			s.ConfirmedAt = sentAt
		}
		if !sentAt.Before(s.LastSentAt) {
			s.Since, s.By = nil, ""
		}
		return true
	})
}

// failNodeAudioTestStop records a stop the node did not confirm. It looks for
// a test again, because one may have started since the stop was sent.
func (h *handlers) failNodeAudioTestStop(ctx context.Context, nodeID string, sent nodeAudioTestSentStop) error {
	return h.changeNodeAudioTestStop(ctx, nodeID, "", func(ctx context.Context, s *nodeAudioTestStopState) bool {
		if s.ConfirmedAt.After(sent.at) || (!sent.mayPlay && !h.nodeAudioTestStopMatters(ctx, h.now(), nodeID)) {
			return false
		}
		if s.Since == nil {
			s.Since, s.By = &sent.at, sent.by
		}
		if !sent.at.Before(s.LastSentAt) {
			s.LastSentAt, s.NodeTime = sent.at, sent.nodeTime
		}
		return true
	})
}

// nodeAudioTestStopMatters reports whether nodeID may have a test for a stop
// to end: one is starting, one was sent to it that is not known to be over, or
// it reports one. Without this, a stop on a node with no test would warn.
func (h *handlers) nodeAudioTestStopMatters(ctx context.Context, now time.Time, nodeID string) bool {
	if h.nodeAudioTestStarts.running(nodeID) {
		return true
	}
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

// nodeAudioTestNodeTime is what the node's own clock reads at now, by its last
// report. It is nil when there is no report. A report that was late makes this
// too early, but never earlier than that report.
func (h *handlers) nodeAudioTestNodeTime(nodeID string, now time.Time) *time.Time {
	for _, o := range h.deps.Audio.NodeAudioObservations(nodeID) {
		if o.Signal == audioEngineStateSignalID && o.Resource.Kind == observation.ResourceNode && o.ObservedAt != nil {
			at := o.ObservedAt.Add(max(0, now.Sub(o.CollectedAt)))
			return &at
		}
	}
	return nil
}

// nodeAudioTestEvidence is what a node's current report says about its test.
type nodeAudioTestEvidence struct {
	// reportAt and measuredAt are the node's own times for the report and for
	// the oldest reading in it that matters here; receivedAt is ours.
	reportAt, measuredAt, receivedAt time.Time
	over                             bool
}

// newerThan reports whether the evidence was measured after nodeTime, by the
// node's clock, and received well after sentAt, by ours. Reports are kept and
// delivered again, so the time of receipt alone proves nothing.
func (e nodeAudioTestEvidence) newerThan(nodeTime, sentAt time.Time) bool {
	return e.measuredAt.After(nodeTime) && e.receivedAt.After(sentAt.Add(nodeAudioTestReportMargin))
}

func (h *handlers) nodeAudioTestEvidence(nodeID string, now time.Time) (nodeAudioTestEvidence, bool) {
	var e nodeAudioTestEvidence
	obs := h.deps.Audio.NodeAudioObservations(nodeID)
	for _, o := range obs {
		if o.Signal == audioEngineStateSignalID && o.Resource.Kind == observation.ResourceNode {
			if o.StateAt(now) != observation.StateCurrent || o.ObservedAt == nil {
				return e, false
			}
			e.reportAt, e.receivedAt = *o.ObservedAt, o.CollectedAt
		}
	}
	e.measuredAt = e.reportAt
	for _, o := range obs {
		if o.Signal == audioSessionStateSignalID && o.Resource.ID == nodeAudioTestSessionID {
			if o.ObservedAt == nil {
				return e, false
			}
			if o.ObservedAt.Before(e.measuredAt) {
				e.measuredAt = *o.ObservedAt
			}
		}
	}
	e.over, _ = nodeAudioTestReportedOver(obs, now)
	return e, !e.reportAt.IsZero()
}

// checkNodeAudioTestReport reads the report that just arrived. When it proves
// the test over it ends an unconfirmed stop and marks the stored test over, so
// no later stop is sent or warned about. It works in the background.
func (h *handlers) checkNodeAudioTestReport(ctx context.Context, nodeID string) {
	h.nodeAudioTestStops.Add(1)
	go func() {
		defer h.nodeAudioTestStops.Done()
		// Most reports find nothing to do, so they never take the lock.
		rec, recErr := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestSessionID)
		state, _, err := h.readNodeAudioTestStop(ctx, nodeID)
		if err != nil || (state.Since == nil && (recErr != nil || rec.DesiredJSON == nodeAudioTestStoppedDesired)) {
			return
		}
		_ = h.changeNodeAudioTestStop(ctx, nodeID, fmt.Sprintf("Node %s reports that its audio test is over.", nodeID), func(ctx context.Context, s *nodeAudioTestStopState) bool {
			return h.applyNodeAudioTestReport(ctx, nodeID, s)
		})
	}()
}

func (h *handlers) applyNodeAudioTestReport(ctx context.Context, nodeID string, s *nodeAudioTestStopState) bool {
	report, ok := h.nodeAudioTestEvidence(nodeID, h.now())
	if !ok {
		return false
	}
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestSessionID)
	if err != nil && !errors.Is(err, store.ErrAudioSessionNotFound) {
		return false
	}
	// Checked after the read: a Play that begins later uses higher revisions
	// than the mark below, so the mark cannot hide it.
	if h.nodeAudioTestStarts.running(nodeID) {
		return false
	}
	stored := err == nil && rec.DesiredJSON != nodeAudioTestStoppedDesired
	// A report from before the stored command says nothing about its test.
	aboutCommand := s.CommandRevision == rec.Revision && report.newerThan(s.CommandNodeTime, rec.UpdatedAt)
	over := stored && report.over && aboutCommand

	changed := false
	if stored && s.CommandRevision != rec.Revision {
		s.CommandRevision, s.CommandNodeTime, changed = rec.Revision, report.reportAt, true
	}
	switch {
	case s.Since == nil:
	case s.NodeTime == nil:
		s.NodeTime, changed = &report.reportAt, true
	case report.over && (aboutCommand || !stored) && report.newerThan(*s.NodeTime, s.LastSentAt) && report.newerThan(*s.NodeTime, rec.UpdatedAt):
		s.Since, s.By, changed = nil, "", true
	}
	if over {
		if err := h.deps.AudioSessions.PutAudioSession(ctx, store.AudioSessionRecord{
			ID: nodeAudioTestSessionID, NodeID: nodeID, DesiredJSON: nodeAudioTestStoppedDesired, Revision: rec.Revision + 1,
		}); err != nil {
			h.logWarn("audio test: failed to record that a test is over", "nodeId", nodeID, "error", err)
		}
	}
	return changed
}
