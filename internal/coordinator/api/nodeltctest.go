package api

import (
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
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	// nodeLTCTestStartID is the audio session row that holds when a node's
	// last timecode test was sent. No command can name it: a session id never
	// contains "/".
	nodeLTCTestStartID = "ltc-test/start"

	// nodeLTCTestOverAfter is how long after its start a test may still run:
	// the node's own limit, plus time for the command to arrive.
	nodeLTCTestOverAfter = pkgaudio.LTCTestLimit + 2*time.Minute

	audioSessionLTCClaimHeld = "held"

	eventCategoryNodeLTCTestStopUnconfirmed = "audio.ltc_test.stop_unconfirmed"
	eventCategoryNodeLTCTestStopped         = "audio.ltc_test.stopped"
)

const (
	audioSessionLTCClaimStateSignalID observation.SignalID = "audio_session.ltc.claim.state"
	nodeLTCTestRunningSignalID        observation.SignalID = "node.audio.ltc.test.running"
)

const (
	nodeLTCTestShowModeReason        = "Show mode is on, so timecode tests are off. Switch to program mode to run a test."
	nodeLTCTestModeUnreadableReason  = "The show mode could not be read, so timecode tests are off. Check the coordinator, then try again."
	nodeLTCTestNightOpenReason       = "A night session is open, so timecode tests are off. End the night session to run a test."
	nodeLTCTestNightUnreadableReason = "The night session could not be read, so timecode tests are off. Check the coordinator, then try again."
	nodeLTCTestWeatherReason         = "A weather delay is active, so timecode tests are off. Resume the show to run a test."
	nodeLTCTestWeatherUnreadable     = "The weather delay state could not be read, so timecode tests are off. Check the coordinator, then try again."
	nodeLTCTestNoNodeReason          = "No node is set to send timecode. Give one node a timecode output in its audio settings, then try again."
	nodeLTCTestBodyReason            = "The request is not a timecode test. Send only startTimecode and frameRate, both as text and both optional."
)

// nodeLTCTestClosedReasons is the audio test's own gate in the words of a
// timecode test, so the two can never disagree about when tests are open.
var nodeLTCTestClosedReasons = map[string]string{
	nodeAudioTestShowModeReason:        nodeLTCTestShowModeReason,
	nodeAudioTestModeUnreadableReason:  nodeLTCTestModeUnreadableReason,
	nodeAudioTestNightOpenReason:       nodeLTCTestNightOpenReason,
	nodeAudioTestNightUnreadableReason: nodeLTCTestNightUnreadableReason,
}

func (h *handlers) nodeLTCTestClosedReason(ctx context.Context) string {
	reason := h.nodeAudioTestClosedReason(ctx)
	if own, ok := nodeLTCTestClosedReasons[reason]; ok {
		return own
	}
	return reason
}

func nodeLTCTestRefusedProblem(detail string) *v1.Problem {
	return &v1.Problem{Type: ProblemTypeConflict, Title: "Timecode test refused", Status: http.StatusConflict, Detail: detail}
}

// nodeLTCTestNotOffered reports whether view's node said what it can do and test
// timecode was not in it. A node that has never said so is not known to be.
func nodeLTCTestNotOffered(view inventory.NodeView) bool {
	if view.Hello == nil {
		return false
	}
	_, ok := view.Hello.Capabilities.Lookup(capability.AudioLTCTest)
	return !ok
}

func nodeLTCTestNotOfferedReason(nodeID string) string {
	return fmt.Sprintf("Node %s does not offer timecode tests. Check that its audio settings have reached it, and that its ShowMesh is up to date.", nodeID)
}

// nodeLTCTestNotAllowedReason says why view's node may not start a timecode
// test now, empty when it may.
func (h *handlers) nodeLTCTestNotAllowedReason(ctx context.Context, now time.Time, view inventory.NodeView) (string, error) {
	roles, err := h.audioNodeRoles(ctx)
	if err != nil {
		return "", err
	}
	if roles[view.NodeID] != config.AudioNodeRoleProgramLTC {
		for nodeID, role := range roles {
			if role == config.AudioNodeRoleProgramLTC {
				return fmt.Sprintf("Node %s does not send timecode. Run the test on node %s.", view.NodeID, nodeID), nil
			}
		}
		return nodeLTCTestNoNodeReason, nil
	}
	if hasOutput, err := h.nodeHasLTCOutput(ctx, view.NodeID); err != nil {
		return "", err
	} else if !hasOutput {
		return pkgaudio.LTCTestNoOutputReason, nil
	}
	if reason := h.nodeLTCTestClosedReason(ctx); reason != "" {
		return reason, nil
	}
	delayed, err := h.weatherDelayActive(ctx)
	switch {
	case err != nil:
		h.logWarn("timecode test: failed to read the weather delay state", "error", err)
		return nodeLTCTestWeatherUnreadable, nil
	case delayed:
		return nodeLTCTestWeatherReason, nil
	case nodeLTCTestNotOffered(view):
		return nodeLTCTestNotOfferedReason(view.NodeID), nil
	case view.Liveness != inventory.LivenessOnline || view.Hello == nil:
		return fmt.Sprintf("Node %s is not online. Check the node, then try again.", view.NodeID), nil
	}
	for _, o := range h.deps.Audio.NodeAudioObservations(view.NodeID) {
		if o.Signal == audioSessionLTCClaimStateSignalID && o.Value == audioSessionLTCClaimHeld && o.StateAt(now) == observation.StateCurrent {
			return fmt.Sprintf("Audio session %s is sending timecode on node %s. Stop it or let it finish, then try again.", o.Resource.ID, view.NodeID), nil
		}
	}
	return "", nil
}

func (h *handlers) nodeHasLTCOutput(ctx context.Context, nodeID string) (bool, error) {
	rev, _, problem, err := h.getActiveShowConfigRevision(ctx, config.AudioNodeConfigKind, nodeID)
	if err != nil || problem != nil {
		return false, err
	}
	payload, verr := config.DecodeAudioNodePayload(rev.PayloadJSON)
	if verr != nil {
		return false, fmt.Errorf("stored audio.node %q does not decode: %s", nodeID, verr.Detail)
	}
	return payload.LTCChannel != 0, nil
}

// nodeLTCTestRunning is what the node's current report says, nil when it has
// not said.
func (h *handlers) nodeLTCTestRunning(now time.Time, nodeID string) *bool {
	for _, o := range h.deps.Audio.NodeAudioObservations(nodeID) {
		if o.Signal == nodeLTCTestRunningSignalID && o.StateAt(now) == observation.StateCurrent {
			if running, ok := o.Value.(bool); ok {
				return &running
			}
		}
	}
	return nil
}

// nodeLTCTestStart is the timecode and rate one test starts with.
type nodeLTCTestStart struct {
	timecode pkgaudio.LTCTimecode
	rate     pkgaudio.LTCFrameRate
}

// decodeNodeLTCTestStart reads the request, fills absent fields from the audio
// settings, and refuses a start the node could not run.
func (h *handlers) decodeNodeLTCTestStart(ctx context.Context, body io.Reader) (nodeLTCTestStart, *v1.Problem, error) {
	var req v1.NodeLTCTestStartRequest
	dec := json.NewDecoder(io.LimitReader(body, maxNodeAudioTestBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil {
		err = dec.Decode(&struct{}{})
	}
	if !errors.Is(err, io.EOF) {
		p := invalidParameterProblem(nodeLTCTestBodyReason)
		return nodeLTCTestStart{}, &p, nil
	}
	settings, err := h.alignedStartSettings(ctx)
	if err != nil {
		return nodeLTCTestStart{}, nil, err
	}
	start := nodeLTCTestStart{
		timecode: pkgaudio.LTCTimecode(settings.LTCDefaultStartOffset), rate: pkgaudio.LTCFrameRate(settings.LTCFrameRate),
	}
	if req.StartTimecode != nil {
		start.timecode = pkgaudio.LTCTimecode(*req.StartTimecode)
	}
	if req.FrameRate != nil {
		start.rate = pkgaudio.LTCFrameRate(*req.FrameRate)
	}
	if reason := pkgaudio.LTCStartProblem(start.timecode, start.rate); reason != "" {
		p := invalidParameterProblem(reason)
		return nodeLTCTestStart{}, &p, nil
	}
	return start, nil, nil
}

// handleGetNodeLTCTest serves GET /api/v1/nodes/{nodeId}/audio/ltc-test.
func (h *handlers) handleGetNodeLTCTest(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	view, problem, err := h.nodeAudioTestNode(r.Context(), now, r.PathValue("nodeId"))
	reason := ""
	if err == nil && problem == nil {
		reason, err = h.nodeLTCTestNotAllowedReason(r.Context(), now, view)
	}
	switch {
	case err != nil:
		h.writeInternalError(w, now, "read whether a timecode test is allowed", err)
	case problem != nil:
		writeProblem(w, h.logger, now, *problem)
	default:
		jsonWrite(w, v1.NodeLTCTestResponse{
			ServerTime: formatTime(now), NodeID: view.NodeID, Allowed: reason == "", NotAllowedReason: reason,
			TimeLimitSeconds: int(pkgaudio.LTCTestLimit.Seconds()), TestRunning: h.nodeLTCTestRunning(now, view.NodeID),
		})
	}
}

// handleStartNodeLTCTest serves POST /api/v1/nodes/{nodeId}/audio/ltc-test/start.
func (h *handlers) handleStartNodeLTCTest(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	// Two commands: the start, and the stop when tests closed meanwhile.
	setNodeAudioTestWriteDeadline(w, now, 2)
	result, problem, err := h.startNodeLTCTest(r, now)
	h.writeNodeLTCTestResult(w, now, result, problem, err)
}

func (h *handlers) startNodeLTCTest(r *http.Request, now time.Time) (v1.NodeLTCTestCommandResult, *v1.Problem, error) {
	var none v1.NodeLTCTestCommandResult
	view, problem, err := h.nodeAudioTestNode(r.Context(), now, r.PathValue("nodeId"))
	if err != nil || problem != nil {
		return none, problem, err
	}
	start, problem, err := h.decodeNodeLTCTestStart(r.Context(), r.Body)
	if err != nil || problem != nil {
		return none, problem, err
	}
	reason, err := h.nodeLTCTestNotAllowedReason(r.Context(), now, view)
	if err != nil {
		return none, nil, err
	}
	if reason != "" {
		return none, nodeLTCTestRefusedProblem(reason), nil
	}

	// Once the command is sent, a caller that leaves must not skip the closing
	// check. The start is stored first, so that a night opening at any point
	// from here on, or a restarted coordinator, knows there is a test to stop.
	ctx := context.WithoutCancel(r.Context())
	if err := h.recordNodeLTCTestStart(ctx, view.NodeID); err != nil {
		return none, nil, fmt.Errorf("record timecode test start: %w", err)
	}
	issuer := h.nodeAudioTestIssuer(r)
	limit := int(pkgaudio.LTCTestLimit.Seconds())
	issuer.OnEvidence = func(v map[string]any) {
		if s, ok := v[pkgaudio.LTCTestTimeLimitSeconds].(float64); ok && s > 0 {
			limit = int(s)
		}
	}
	result, problem, err := h.dispatchNodeLTCTest(ctx, issuer, view.NodeID, pkgaudio.OperationLTCTestStart, map[string]any{
		pkgaudio.LTCTestStartTimecode: string(start.timecode), pkgaudio.LTCTestFrameRate: string(start.rate),
	})
	result.StartTimecode, result.FrameRate, result.TimeLimitSeconds = string(start.timecode), string(start.rate), limit
	if closed := h.nodeLTCTestClosedReason(ctx); closed != "" {
		if !h.stopNodeLTCTest(ctx, h.nodeAudioTestIssuer(r), view.NodeID) {
			closed = fmt.Sprintf("Timecode tests closed while this one was starting, and node %s did not confirm that it stopped. Stop the test again.", view.NodeID)
		}
		return none, nodeLTCTestRefusedProblem(closed), nil
	}
	return result, problem, err
}

// handleStopNodeLTCTest serves POST /api/v1/nodes/{nodeId}/audio/ltc-test/stop.
// The show mode, the night and the node's state never refuse it. Only an agent
// that cannot run a test, and so has none, is not sent the command.
func (h *handlers) handleStopNodeLTCTest(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	setNodeAudioTestWriteDeadline(w, now, 1)
	nodeID := r.PathValue("nodeId")
	if err := mqttproto.ValidateNodeID(nodeID); err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem("nodeId is not a syntactically valid node ID: "+err.Error()))
		return
	}
	// A node that cannot be looked up is still sent the stop.
	if view, problem, err := h.nodeAudioTestNode(r.Context(), now, nodeID); err == nil && problem == nil && nodeLTCTestNotOffered(view) {
		writeProblem(w, h.logger, now, *nodeLTCTestRefusedProblem(nodeLTCTestNotOfferedReason(nodeID)))
		return
	}
	result, problem, err := h.sendNodeLTCTestStop(context.WithoutCancel(r.Context()), h.nodeAudioTestIssuer(r), nodeID, false)
	h.writeNodeLTCTestResult(w, now, result, problem, err)
}

func (h *handlers) writeNodeLTCTestResult(w http.ResponseWriter, now time.Time, result v1.NodeLTCTestCommandResult, problem *v1.Problem, err error) {
	switch {
	case err != nil:
		h.writeInternalError(w, now, "dispatch timecode test command", err)
	case problem != nil:
		writeProblem(w, h.logger, now, *problem)
	default:
		jsonWrite(w, v1.NodeLTCTestCommandResponse{ServerTime: formatTime(h.now()), Command: result})
	}
}

// dispatchNodeLTCTest sends one timecode test command through the shared audio
// dispatcher, which records and audits it.
func (h *handlers) dispatchNodeLTCTest(ctx context.Context, issuer AudioDispatchInput, nodeID string, op pkgaudio.Operation, params map[string]any) (v1.NodeLTCTestCommandResult, *v1.Problem, error) {
	in := issuer
	in.Action, in.NodeID, in.IdempotencyKey, in.Params = string(op), nodeID, uuid.NewString(), params
	if in.Params == nil {
		in.Params = map[string]any{}
	}
	sent, problem, err := h.executeAudioSessionDispatch(ctx, h.now(), in)
	result := v1.NodeLTCTestCommandResult{
		CommandID: sent.CommandID, Action: sent.Action, NodeID: sent.NodeID,
		Outcome: sent.Outcome, Reason: sent.Reason,
		DispatchedAt: sent.DispatchedAt, ResolvedAt: sent.ResolvedAt, AttributionDegraded: sent.AttributionDegraded,
	}
	if op == pkgaudio.OperationLTCTestStart && sent.Outcome == string(pkgaudio.OutcomeUnconfirmable) && sent.ResolvedAt == nil {
		result.Reason = fmt.Sprintf("Node %s did not answer in time, so test timecode may be running. Stop the test, or it ends by itself within %d minutes.",
			nodeID, int(pkgaudio.LTCTestLimit.Minutes()))
	}
	return result, problem, err
}

// sendNodeLTCTestStop sends one stop and keeps on record whether an automatic
// one went unconfirmed.
func (h *handlers) sendNodeLTCTestStop(ctx context.Context, issuer AudioDispatchInput, nodeID string, automatic bool) (v1.NodeLTCTestCommandResult, *v1.Problem, error) {
	sentAt := h.now()
	result, problem, err := h.dispatchNodeLTCTest(ctx, issuer, nodeID, pkgaudio.OperationLTCTestStop, nil)
	confirmed := err == nil && problem == nil && result.Outcome == string(pkgaudio.OutcomeStopped)
	if confirmed || automatic {
		h.noteNodeLTCTestStop(ctx, nodeID, sentAt, confirmed)
	}
	return result, problem, err
}

// stopNodeLTCTest sends one automatic stop and reports whether the node
// confirmed it.
func (h *handlers) stopNodeLTCTest(ctx context.Context, issuer AudioDispatchInput, nodeID string) bool {
	result, problem, err := h.sendNodeLTCTestStop(ctx, issuer, nodeID, true)
	if err == nil && problem == nil && result.Outcome == string(pkgaudio.OutcomeStopped) {
		return true
	}
	h.logWarn("timecode test: the node did not confirm that its test stopped", "nodeId", nodeID, "outcome", result.Outcome, "reason", result.Reason, "error", err)
	return false
}

// nodeLTCTestState is what the coordinator knows about the last timecode test
// it sent to one node.
type nodeLTCTestState struct {
	SentAt time.Time `json:"sentAt"`

	// StopUnconfirmedSince is set while an automatic stop is unconfirmed, and
	// StopConfirmedAt is when the latest confirmed stop was sent.
	StopUnconfirmedSince *time.Time `json:"stopUnconfirmedSince,omitempty"`
	StopConfirmedAt      time.Time  `json:"stopConfirmedAt"`
}

// noteStop applies one stop's answer and returns the event it calls for, empty
// when it changes nothing the operator was told.
func (s *nodeLTCTestState) noteStop(sentAt time.Time, confirmed bool) string {
	if confirmed {
		if sentAt.After(s.StopConfirmedAt) {
			s.StopConfirmedAt = sentAt
		}
		if s.StopUnconfirmedSince == nil || sentAt.Before(*s.StopUnconfirmedSince) {
			return ""
		}
		s.StopUnconfirmedSince = nil
		return eventCategoryNodeLTCTestStopped
	}
	// One warning per test: an unconfirmed stop from before this test's start
	// belongs to an earlier one.
	warned := s.StopUnconfirmedSince != nil && !s.StopUnconfirmedSince.Before(s.SentAt)
	if warned || s.StopConfirmedAt.After(sentAt) || sentAt.Before(s.SentAt) {
		return ""
	}
	s.StopUnconfirmedSince = &sentAt
	return eventCategoryNodeLTCTestStopUnconfirmed
}

// nodeLTCTestStateLock guards every read-then-write of a test state: one value
// in it means locked. A channel, so that waiting for it can time out.
var nodeLTCTestStateLock = make(chan struct{}, 1)

// changeNodeLTCTestState applies change, which reports whether there is anything
// to store, and hands the result to save.
func (h *handlers) changeNodeLTCTestState(ctx context.Context, nodeID string, change func(state *nodeLTCTestState, found bool) bool, save func(context.Context, store.AudioSessionRecord) error) error {
	select {
	case nodeLTCTestStateLock <- struct{}{}:
		defer func() { <-nodeLTCTestStateLock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	var state nodeLTCTestState
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeLTCTestStartID)
	if err != nil && !errors.Is(err, store.ErrAudioSessionNotFound) {
		return err
	}
	// An unreadable row is no reason to refuse the next test, which replaces it.
	found := err == nil && json.Unmarshal([]byte(rec.DesiredJSON), &state) == nil
	if !change(&state, found) {
		return nil
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return save(ctx, store.AudioSessionRecord{
		ID: nodeLTCTestStartID, NodeID: nodeID, DesiredJSON: string(raw), Revision: rec.Revision + 1,
	})
}

func (h *handlers) recordNodeLTCTestStart(ctx context.Context, nodeID string) error {
	ctx, cancel := context.WithTimeout(ctx, nodeAudioTestStateTimeout)
	defer cancel()
	now := h.now()
	return h.changeNodeLTCTestState(ctx, nodeID, func(state *nodeLTCTestState, _ bool) bool {
		state.SentAt = now
		return true
	}, h.deps.AudioSessions.PutAudioSession)
}

// noteNodeLTCTestStop records whether the node confirmed a stop, together with
// the event that tells the operator, or neither. Its writes are bounded like a
// night's own: a stuck one would hold the store's only connection.
func (h *handlers) noteNodeLTCTestStop(ctx context.Context, nodeID string, sentAt time.Time, confirmed bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nodeAudioTestStateTimeout)
	defer cancel()
	var events []store.EventRecord
	err := h.changeNodeLTCTestState(ctx, nodeID, func(state *nodeLTCTestState, found bool) bool {
		if found {
			events = nodeLTCTestStopEvents(nodeID, state.noteStop(sentAt, confirmed), h.now())
		}
		return found
	}, func(ctx context.Context, rec store.AudioSessionRecord) error {
		return h.deps.NightSessions.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
			ctx, cancel := context.WithTimeout(ctx, nightEventWriteLimit)
			defer cancel()
			if err := tx.PutAudioSession(ctx, rec); err != nil {
				return err
			}
			return h.appendNightEventsTx(ctx, tx, events)
		})
	})
	if err != nil {
		h.logWarn("timecode test: failed to record whether a stop is confirmed", "nodeId", nodeID, "error", err)
	}
}

// noteNodeLTCTestSilenced settles an unconfirmed stop once the node confirms a
// Silence, which ends its test. An emergency stop silences too, so this never
// makes the caller wait.
func (h *handlers) noteNodeLTCTestSilenced(ctx context.Context, nodeID string, sentAt time.Time) {
	h.nodeAudioTestStops.Add(1)
	go func() {
		defer h.nodeAudioTestStops.Done()
		h.noteNodeLTCTestStop(ctx, nodeID, sentAt, true)
	}()
}

func nodeLTCTestStopEvents(nodeID, category string, now time.Time) []store.EventRecord {
	ev := store.EventRecord{
		Source: "timecode-test", Resource: observation.ResourceRef{Kind: observation.ResourceNode, ID: nodeID},
		Category: category, OccurredAt: &now,
	}
	switch category {
	case eventCategoryNodeLTCTestStopUnconfirmed:
		ev.Severity = "warning"
		ev.Summary = fmt.Sprintf("Node %s did not confirm the automatic stop of its timecode test, so test timecode may still be running. Stop the test again, or silence the node.", nodeID)
	case eventCategoryNodeLTCTestStopped:
		ev.Severity = "informational"
		ev.Summary = fmt.Sprintf("Node %s confirmed that its timecode test is stopped.", nodeID)
	default:
		return nil
	}
	return []store.EventRecord{ev}
}

// nodeLTCTestMayBeRunning reports whether a test sent to view's node may not
// have reached its own time limit yet, or has a stop the node never confirmed.
// A stop it does not need changes nothing. Only a node that can run a test is
// ever assumed to have one.
func (h *handlers) nodeLTCTestMayBeRunning(ctx context.Context, view inventory.NodeView) bool {
	if nodeLTCTestNotOffered(view) {
		return false
	}
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, view.NodeID, nodeLTCTestStartID)
	if err != nil {
		return !errors.Is(err, store.ErrAudioSessionNotFound) && view.Hello != nil
	}
	var state nodeLTCTestState
	return json.Unmarshal([]byte(rec.DesiredJSON), &state) != nil || state.StopUnconfirmedSince != nil ||
		h.now().Before(state.SentAt.Add(nodeLTCTestOverAfter))
}

// stopNodeLTCTests stops every node's timecode test when a night opens or the
// mode becomes show, in the background like [handlers.stopNodeAudioTests].
func (h *handlers) stopNodeLTCTests(ctx context.Context) {
	h.nodeAudioTestStops.Add(1)
	go func() {
		defer h.nodeAudioTestStops.Done()
		views, err := h.deps.Nodes.Snapshot(ctx, h.now())
		if err != nil {
			h.logWarn("timecode test: failed to list nodes, so running tests were not stopped", "error", err)
			return
		}
		var wg sync.WaitGroup
		for _, view := range views {
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.stopNodeLTCTestIfRunning(ctx, view)
			}()
		}
		wg.Wait()
	}()
}

// stopNodeLTCTestOnHello stops a reconnected node's test. A node that cannot be
// looked up is stopped only when a test is on record for it.
func (h *handlers) stopNodeLTCTestOnHello(ctx context.Context, nodeID string) {
	view, problem, err := h.nodeAudioTestNode(ctx, h.now(), nodeID)
	if err != nil || problem != nil {
		view = inventory.NodeView{NodeID: nodeID}
	}
	h.stopNodeLTCTestIfRunning(ctx, view)
}

// stopNodeLTCTestIfRunning retries an unanswered stop a few times, and gives
// up early if tests have opened again. After that the node's next hello tries
// again, and the node ends the test itself at its limit.
func (h *handlers) stopNodeLTCTestIfRunning(ctx context.Context, view inventory.NodeView) {
	issuer := AudioDispatchInput{IssuerID: "system:node-ltc-test", IssuerName: "timecode test", IssuerForm: identity.FormCLI}
	for attempt := 1; h.nodeLTCTestMayBeRunning(ctx, view); attempt++ {
		if h.stopNodeLTCTest(ctx, issuer, view.NodeID) || attempt == nodeAudioTestStopAttempts {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(nodeAudioTestStopRetryDelay):
		}
		if h.nodeLTCTestClosedReason(ctx) == "" {
			return
		}
	}
}
