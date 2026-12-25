package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	// nodeAudioTestSessionID is the one session id every node's test uses.
	nodeAudioTestSessionID = string(pkgaudio.NodeTestSessionID)

	// nodeAudioTestExpiresInMs makes the stored session already expired, so
	// a restarted agent deletes it. It never ends a session that is running,
	// and it backs up the agent's own rule that a test is never restored.
	nodeAudioTestExpiresInMs = 1

	maxNodeAudioTestBodyBytes = 1024

	// nodeAudioTestPlayCommands is the most commands one play waits for:
	// clear, apply, start, and the stop when tests closed meanwhile.
	nodeAudioTestPlayCommands = 4

	nodeAudioTestStopAttempts = 3

	// nodeAudioTestReportMargin is how much newer than the last command a
	// node's report must be before it proves the test is over.
	nodeAudioTestReportMargin = 10 * time.Second
)

// nodeAudioTestStopRetryDelay is a variable so a test need not wait for it.
var nodeAudioTestStopRetryDelay = 5 * time.Second

const (
	nodeAudioTestShowModeReason        = "Show mode is on, so audio tests are off. Switch to program mode to run a test."
	nodeAudioTestModeUnreadableReason  = "The show mode could not be read, so audio tests are off. Check the coordinator, then try again."
	nodeAudioTestNightOpenReason       = "A night session is open, so audio tests are off. End the night session to run a test."
	nodeAudioTestNightUnreadableReason = "The night session could not be read, so audio tests are off. Check the coordinator, then try again."
	nodeAudioTestWeatherReason         = "A weather delay is active, so audio tests are off. Resume the show to run a test."
	nodeAudioTestWeatherUnreadable     = "The weather delay state could not be read, so audio tests are off. Check the coordinator, then try again."
	nodeAudioTestNotLoadedReason       = "No audio test is loaded on this node. Play a file to start one."
	nodeAudioTestReservedReason        = "The session name node-test is reserved for audio tests. Use another name, or play the file as an audio test."
)

const (
	eventCategoryNodeAudioTestStopUnconfirmed = "audio.test.stop_unconfirmed"
	eventCategoryNodeAudioTestStopped         = "audio.test.stopped"

	// nodeAudioTestStoppedDesired replaces the stored state of a test the
	// node confirmed is over. Any later command stores more than this.
	nodeAudioTestStoppedDesired = "{}"
)

// nodeAudioTestSharedActions are the general session commands still accepted
// for the test session: they quiet it or change its level, and none starts it.
var nodeAudioTestSharedActions = map[string]bool{
	string(pkgaudio.OperationSessionPause): true, string(pkgaudio.OperationSessionStop): true,
	string(pkgaudio.OperationSessionClear): true, string(pkgaudio.OperationGainSet): true,
	string(pkgaudio.OperationGainFade): true, string(pkgaudio.OperationOutputMute): true,
	string(pkgaudio.OperationOutputUnmute): true,
}

// nodeAudioTestExtensions marks a held file no asset record explains as audio.
var nodeAudioTestExtensions = map[string]bool{
	".wav": true, ".mp3": true, ".flac": true, ".ogg": true, ".opus": true,
	".m4a": true, ".aac": true, ".aif": true, ".aiff": true,
}

// nodeAudioTestNodeReasons replaces the node's own words for a command that
// found no test in the right state.
var nodeAudioTestNodeReasons = map[string]string{
	"session does not exist":      nodeAudioTestNotLoadedReason,
	"no active playback to pause": "No audio test is playing on this node. Play a file to start one.",
	"session is not paused":       "The audio test on this node is not paused. Pause it before you resume it.",
}

func nodeAudioTestRefusedProblem(detail string) v1.Problem {
	return v1.Problem{Type: ProblemTypeConflict, Title: "Audio test refused", Status: http.StatusConflict, Detail: detail}
}

// nodeAudioTestClosedReason says why no node may run a test now, empty when
// tests are open. A mode or night that cannot be read closes them.
func (h *handlers) nodeAudioTestClosedReason(ctx context.Context) string {
	mode, _, _, _, err := resolveShowMode(ctx, h.deps.Config)
	switch {
	case err != nil:
		h.logWarn("audio test: failed to read the show mode", "error", err)
		return nodeAudioTestModeUnreadableReason
	case mode.Mode == config.ShowModeShow:
		return nodeAudioTestShowModeReason
	}
	if h.deps.AssetManifests == nil {
		return nodeAudioTestNightUnreadableReason
	}
	open, err := assetsync.NightSessionOpen(ctx, h.deps.AssetManifests)
	switch {
	case err != nil:
		h.logWarn("audio test: failed to read the night session", "error", err)
		return nodeAudioTestNightUnreadableReason
	case open:
		return nodeAudioTestNightOpenReason
	}
	return ""
}

// nodeAudioTestNotAllowedReason says why view's node may not start or resume
// a test now, empty when it may.
func (h *handlers) nodeAudioTestNotAllowedReason(ctx context.Context, now time.Time, view inventory.NodeView) string {
	if reason := h.nodeAudioTestClosedReason(ctx); reason != "" {
		return reason
	}
	delayed, err := h.weatherDelayActive(ctx)
	switch {
	case err != nil:
		h.logWarn("audio test: failed to read the weather delay state", "error", err)
		return nodeAudioTestWeatherUnreadable
	case delayed:
		return nodeAudioTestWeatherReason
	}
	if view.Liveness != inventory.LivenessOnline {
		return fmt.Sprintf("Node %s is not online. Check the node, then try again.", view.NodeID)
	}
	return nodeAudioTestOtherAudioReason(h.deps.Audio.NodeAudioObservations(view.NodeID), now, view.NodeID)
}

// nodeAudioTestOtherAudioReason refuses unless a current report shows no other
// session that is active. A missing, old or full report proves nothing, so it
// refuses.
func nodeAudioTestOtherAudioReason(obs []observation.Observation, now time.Time, nodeID string) string {
	if _, current := nodeAudioTestReportCollectedAt(obs, now); !current {
		return fmt.Sprintf("Node %s has no recent audio report, so other audio may be playing. Wait for a new report, then try again.", nodeID)
	}
	unknown := ""
	for _, o := range obs {
		if o.Signal != audioSessionStateSignalID || o.Resource.Kind != observation.ResourceAudioSession || o.Resource.ID == nodeAudioTestSessionID {
			continue
		}
		state, _ := o.Value.(string)
		if o.StateAt(now) != observation.StateCurrent {
			state = string(pkgaudio.StateUnknown)
		}
		switch pkgaudio.State(state) {
		case pkgaudio.StateReady, pkgaudio.StateStopped, pkgaudio.StateCompleted, pkgaudio.StateFailed:
		case pkgaudio.StatePreparing, pkgaudio.StatePlaying, pkgaudio.StatePaused, pkgaudio.StateStopping, pkgaudio.StateRestorePending:
			return fmt.Sprintf("Other audio is active on node %s in session %s. Stop it or let it finish, then try again.", nodeID, o.Resource.ID)
		default:
			unknown = o.Resource.ID
		}
	}
	if unknown != "" {
		return fmt.Sprintf("Node %s cannot say whether audio session %s is playing. Stop that session or silence the node, then try again.", nodeID, unknown)
	}
	if nodeAudioTestReportFull(obs) {
		return fmt.Sprintf("Node %s lists as many audio sessions as it can, so ShowMesh cannot tell if other audio is playing. Clear unneeded sessions, then try again.", nodeID)
	}
	return ""
}

// nodeAudioTestReportFull reports whether the node listed as many sessions as
// one report holds, so it may have left some out.
func nodeAudioTestReportFull(obs []observation.Observation) bool {
	seen := map[string]bool{}
	for _, o := range obs {
		if o.Resource.Kind == observation.ResourceAudioSession {
			seen[o.Resource.ID] = true
		}
	}
	return len(seen) >= nightBedSessionReportLimit
}

// nodeAudioTestReportCollectedAt is when the node's latest audio report
// arrived, and whether that report is still current.
func nodeAudioTestReportCollectedAt(obs []observation.Observation, now time.Time) (time.Time, bool) {
	for _, o := range obs {
		if o.Signal == audioEngineStateSignalID && o.Resource.Kind == observation.ResourceNode {
			return o.CollectedAt, o.StateAt(now) == observation.StateCurrent
		}
	}
	return time.Time{}, false
}

func (h *handlers) nodeAudioTestNode(ctx context.Context, now time.Time, nodeID string) (inventory.NodeView, *v1.Problem, error) {
	if err := mqttproto.ValidateNodeID(nodeID); err != nil {
		p := invalidParameterProblem("nodeId is not a syntactically valid node ID: " + err.Error())
		return inventory.NodeView{}, &p, nil
	}
	views, err := h.deps.Nodes.Snapshot(ctx, now)
	if err != nil {
		return inventory.NodeView{}, nil, fmt.Errorf("snapshot nodes: %w", err)
	}
	for _, view := range views {
		if view.NodeID == nodeID {
			return view, nil, nil
		}
	}
	p := resourceNotFoundProblem(fmt.Sprintf("Node %s is not known to this coordinator. Check the node ID.", nodeID))
	return inventory.NodeView{}, &p, nil
}

// nodeAudioTestHeldFile is one held audio file and the asset it came from.
type nodeAudioTestHeldFile struct {
	v1.NodeAudioTestFile
	assetID string
}

// nodeAudioTestHeld is what a node's last file report says it holds, plus the
// name of every audio asset by the hashes a caller may know it by.
type nodeAudioTestHeld struct {
	files      []nodeAudioTestHeldFile
	reportedAt *time.Time
	reason     string

	names       map[string]string
	renditionOf map[string]string
}

// find returns the held file hash names: the held hash itself, or the
// uploaded file's hash when the node holds its rendition.
func (held nodeAudioTestHeld) find(hash string) (nodeAudioTestHeldFile, bool) {
	for _, want := range []string{hash, held.renditionOf[hash]} {
		for _, f := range held.files {
			if want != "" && f.ContentHash == want {
				return f, true
			}
		}
	}
	return nodeAudioTestHeldFile{}, false
}

func (h *handlers) nodeAudioTestHeldFiles(ctx context.Context, nodeID string) (nodeAudioTestHeld, error) {
	held := nodeAudioTestHeld{names: map[string]string{}, renditionOf: map[string]string{}}
	st := h.deps.AssetManifests
	if st == nil {
		return held, errors.New("no asset store is configured")
	}
	rep, err := st.GetNodeAssetReport(ctx, nodeID)
	switch {
	case errors.Is(err, store.ErrNodeAssetReportNotFound):
		held.reason = fmt.Sprintf("Node %s has not reported its files yet. Wait for its first report, then try again.", nodeID)
	case err != nil:
		return held, err
	default:
		held.reportedAt = &rep.ReportedAt
		if !rep.Complete {
			held.reason = fmt.Sprintf("Node %s could not read all of its files, so this list may be out of date. Check the node's asset folder.", nodeID)
		}
	}
	rows, err := st.GetNodeAssetInventory(ctx, nodeID)
	if err != nil {
		return held, err
	}
	assets, err := st.ListAssets(ctx, store.AssetFilter{})
	if err != nil {
		return held, err
	}
	// Current uploads name a file before superseded ones do.
	sort.SliceStable(assets, func(i, j int) bool {
		return assets[i].SupersededAt == nil && assets[j].SupersededAt != nil
	})
	assetIDs := map[string]string{}
	otherMedia := map[string]bool{}
	name := func(hash string, a store.AssetRecord) {
		if _, ok := assetIDs[hash]; !ok {
			assetIDs[hash], held.names[hash] = a.ID, a.RuntimeFilename
		}
	}
	for _, a := range assets {
		if a.MediaType != "audio" {
			otherMedia[a.ContentHash] = true
			continue
		}
		if _, seen := assetIDs[a.ContentHash]; seen {
			continue
		}
		media, err := assetsync.ResolveAudioMedia(ctx, st, a.ID, a.ContentHash, a.RuntimeFilename, a.SizeBytes)
		if err != nil {
			return held, err
		}
		name(a.ContentHash, a)
		name(media.ContentHash, a)
		if media.ContentHash != a.ContentHash {
			held.renditionOf[a.ContentHash] = media.ContentHash
		}
	}
	for _, row := range rows {
		file := nodeAudioTestHeldFile{
			NodeAudioTestFile: v1.NodeAudioTestFile{
				ContentHash: row.ContentHash, Name: held.names[row.ContentHash],
				Filename: row.RuntimeFilename, SizeBytes: row.SizeBytes,
			},
			assetID: assetIDs[row.ContentHash],
		}
		if file.assetID == "" {
			if otherMedia[row.ContentHash] || !nodeAudioTestExtensions[strings.ToLower(filepath.Ext(row.RuntimeFilename))] {
				continue
			}
			file.Name, file.assetID = row.RuntimeFilename, row.ContentHash
		}
		held.files = append(held.files, file)
	}
	sort.Slice(held.files, func(i, j int) bool {
		a, b := held.files[i], held.files[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ContentHash < b.ContentHash
	})
	return held, nil
}

// handleGetNodeAudioTest serves GET /api/v1/nodes/{nodeId}/audio/test.
func (h *handlers) handleGetNodeAudioTest(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ctx := r.Context()
	view, problem, err := h.nodeAudioTestNode(ctx, now, r.PathValue("nodeId"))
	if err != nil {
		h.writeInternalError(w, now, "read node for audio test", err)
		return
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	held, err := h.nodeAudioTestHeldFiles(ctx, view.NodeID)
	if err != nil {
		h.writeInternalError(w, now, "list audio files for audio test", err)
		return
	}
	reason := h.nodeAudioTestNotAllowedReason(ctx, now, view)
	files := make([]v1.NodeAudioTestFile, 0, len(held.files))
	for _, f := range held.files {
		files = append(files, f.NodeAudioTestFile)
	}
	jsonWrite(w, v1.NodeAudioTestResponse{
		ServerTime: formatTime(now), NodeID: view.NodeID, SessionID: nodeAudioTestSessionID,
		Allowed: reason == "", NotAllowedReason: reason,
		FilesReportedAt: formatTimePtr(held.reportedAt), FilesReason: held.reason, Files: files,
	})
}

// decodeNodeAudioTestPlayRequest reports false unless body is exactly one file.
func decodeNodeAudioTestPlayRequest(body io.Reader) (v1.NodeAudioTestPlayRequest, bool) {
	var req v1.NodeAudioTestPlayRequest
	dec := json.NewDecoder(io.LimitReader(body, maxNodeAudioTestBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	return req, err == nil && req.ContentHash != "" && errors.Is(dec.Decode(&struct{}{}), io.EOF)
}

// nodeAudioTestIssuer is the caller every command of one test request names.
func (h *handlers) nodeAudioTestIssuer(r *http.Request) AudioDispatchInput {
	ac := authFromContext(r.Context())
	in := AudioDispatchInput{
		IssuerID: ac.result.Principal.ID, IssuerName: ac.result.Principal.Name,
		IssuerForm: ac.result.Form, IssuerCredentialID: ac.result.CredentialID, ClientAddr: h.clientAddr(r),
	}
	if in.IssuerID == "" {
		in.IssuerID = "unknown"
	}
	return in
}

// nodeAudioTestRevision is a revision above every one this coordinator has
// sent for the node's test, even when its clock has stepped back.
func (h *handlers) nodeAudioTestRevision(ctx context.Context, nodeID string) uint64 {
	revision := cueactivation.AudioSessionRevision(h.now(), 0)
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestSessionID)
	if err == nil && rec.Revision >= revision {
		revision = rec.Revision + 1
	}
	return revision
}

// dispatchNodeAudioTest sends one command for nodeID's test session through
// the shared audio dispatcher, which records and audits it.
func (h *handlers) dispatchNodeAudioTest(ctx context.Context, issuer AudioDispatchInput, nodeID string, op pkgaudio.Operation, revision uint64, params map[string]any) (v1.AudioSessionCommandResult, *v1.Problem, error) {
	in := issuer
	in.Action, in.NodeID, in.SessionID, in.nodeAudioTest = string(op), nodeID, nodeAudioTestSessionID, true
	in.Revision, in.IdempotencyKey = revision, uuid.NewString()
	in.Params = map[string]any{"sessionId": nodeAudioTestSessionID, "invocationId": in.IdempotencyKey, "revision": revision}
	for k, v := range params {
		in.Params[k] = v
	}
	result, problem, err := h.executeAudioSessionDispatch(ctx, h.now(), in)
	if reason, ok := nodeAudioTestNodeReasons[result.Reason]; ok {
		result.Reason = reason
	}
	return result, problem, err
}

// stopNodeAudioTest sends one stop. When the node confirms it, the stored
// test is marked over at the next revision, which a newer play always exceeds.
func (h *handlers) stopNodeAudioTest(ctx context.Context, issuer AudioDispatchInput, nodeID string) (v1.AudioSessionCommandResult, *v1.Problem, error) {
	revision := h.nodeAudioTestRevision(ctx, nodeID)
	result, problem, err := h.dispatchNodeAudioTest(ctx, issuer, nodeID, pkgaudio.OperationSessionStop, revision, nil)
	if err != nil || problem != nil || !nodeAudioTestStopSettled(result) {
		return result, problem, err
	}
	if err := h.deps.AudioSessions.PutAudioSession(ctx, store.AudioSessionRecord{
		ID: nodeAudioTestSessionID, NodeID: nodeID, DesiredJSON: nodeAudioTestStoppedDesired, Revision: revision + 1,
	}); err != nil {
		h.logWarn("audio test: failed to record that a test stopped", "nodeId", nodeID, "error", err)
	}
	if _, was := h.nodeAudioTestUnstopped.LoadAndDelete(nodeID); was {
		h.recordNodeAudioTestEvent(ctx, nodeID, eventCategoryNodeAudioTestStopped, "informational",
			fmt.Sprintf("Node %s confirmed that its audio test is stopped.", nodeID))
	}
	return result, nil, nil
}

func (h *handlers) recordNodeAudioTestEvent(ctx context.Context, nodeID, category, severity, summary string) {
	if h.deps.WeatherDelayEvents == nil {
		return
	}
	now := h.now()
	if _, err := h.deps.WeatherDelayEvents.AppendEvent(ctx, store.EventRecord{
		Source: "audio-test", Resource: observation.ResourceRef{Kind: observation.ResourceNode, ID: nodeID},
		Category: category, Severity: severity, Summary: summary, OccurredAt: &now,
	}); err != nil {
		h.logWarn("audio test: failed to record an event", "nodeId", nodeID, "category", category, "error", err)
	}
}

func (h *handlers) writeNodeAudioTestResult(w http.ResponseWriter, now time.Time, result v1.AudioSessionCommandResult, problem *v1.Problem, err error) {
	switch {
	case err != nil:
		h.writeInternalError(w, now, "dispatch audio test command", err)
	case problem != nil:
		writeProblem(w, h.logger, now, *problem)
	default:
		jsonWrite(w, v1.AudioSessionCommandResponse{ServerTime: formatTime(h.now()), Command: result})
	}
}

// stopNodeAudioTestIfClosed stops a test that tests closed on while it was
// being started, and returns the refusal. It returns nil when tests are open.
func (h *handlers) stopNodeAudioTestIfClosed(ctx context.Context, issuer AudioDispatchInput, nodeID string) *v1.Problem {
	reason := h.nodeAudioTestClosedReason(ctx)
	if reason == "" {
		return nil
	}
	result, problem, err := h.stopNodeAudioTest(ctx, issuer, nodeID)
	if err != nil || problem != nil || !nodeAudioTestStopSettled(result) {
		reason = fmt.Sprintf("Audio tests closed while this one was starting, and node %s did not confirm that it stopped. Stop the test again.", nodeID)
	}
	p := nodeAudioTestRefusedProblem(reason)
	return &p
}

func setNodeAudioTestWriteDeadline(w http.ResponseWriter, now time.Time, commands int) {
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(time.Duration(commands)*audioCommandConfirmDeadline + audioHandlerWriteDeadlineMargin))
}

// handlePlayNodeAudioTest serves POST /api/v1/nodes/{nodeId}/audio/test/play.
// It clears the node's test session first, so a new file always replaces the
// old one and starts from its beginning.
func (h *handlers) handlePlayNodeAudioTest(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	setNodeAudioTestWriteDeadline(w, now, nodeAudioTestPlayCommands)
	req, ok := decodeNodeAudioTestPlayRequest(r.Body)
	if !ok {
		writeProblem(w, h.logger, now, invalidParameterProblem("The request does not name one audio file. Send only contentHash, with a value from the audio test list."))
		return
	}
	view, ok := h.admitNodeAudioTest(w, r, now)
	if !ok {
		return
	}
	held, err := h.nodeAudioTestHeldFiles(r.Context(), view.NodeID)
	if err != nil {
		h.writeInternalError(w, now, "find audio file for audio test", err)
		return
	}
	file, ok := held.find(req.ContentHash)
	if !ok {
		name := held.names[req.ContentHash]
		if name == "" {
			name = req.ContentHash
		}
		writeProblem(w, h.logger, now, resourceNotFoundProblem(fmt.Sprintf(
			"Node %s does not hold the audio file %s. Send the file to the node, then try again.", view.NodeID, name)))
		return
	}

	// Once the first command is sent, a caller that leaves must not strand
	// the sequence before its closing check.
	ctx := context.WithoutCancel(r.Context())
	issuer := h.nodeAudioTestIssuer(r)
	revision := h.nodeAudioTestRevision(ctx, view.NodeID)
	steps := []struct {
		op     pkgaudio.Operation
		want   pkgaudio.Outcome
		params map[string]any
	}{
		{op: pkgaudio.OperationSessionClear, want: pkgaudio.OutcomeStopped},
		{op: pkgaudio.OperationSessionApply, want: pkgaudio.OutcomePosition, params: map[string]any{
			"sourceRole":  string(pkgaudio.SourceRoleManual),
			"mixPolicy":   string(pkgaudio.MixPolicyMix),
			"expiresInMs": nodeAudioTestExpiresInMs,
			"media": map[string]any{
				"assetId": file.assetID, "contentHash": file.ContentHash,
				"filename": file.Filename, "sizeBytes": file.SizeBytes,
			},
		}},
		{op: pkgaudio.OperationSessionStart, want: pkgaudio.OutcomeStarted},
	}
	var result v1.AudioSessionCommandResult
	var problem *v1.Problem
	for i, step := range steps {
		result, problem, err = h.dispatchNodeAudioTest(ctx, issuer, view.NodeID, step.op, revision+uint64(i), step.params)
		if err != nil || problem != nil || result.Outcome != string(step.want) {
			break
		}
	}
	if closed := h.stopNodeAudioTestIfClosed(ctx, issuer, view.NodeID); closed != nil {
		problem, err = closed, nil
	}
	h.writeNodeAudioTestResult(w, now, result, problem, err)
}

// admitNodeAudioTest resolves the node and refuses when a test may not play
// on it now. It has written the response when it returns false.
func (h *handlers) admitNodeAudioTest(w http.ResponseWriter, r *http.Request, now time.Time) (inventory.NodeView, bool) {
	view, problem, err := h.nodeAudioTestNode(r.Context(), now, r.PathValue("nodeId"))
	if err != nil {
		h.writeInternalError(w, now, "read node for audio test", err)
		return view, false
	}
	if problem == nil {
		if reason := h.nodeAudioTestNotAllowedReason(r.Context(), now, view); reason != "" {
			p := nodeAudioTestRefusedProblem(reason)
			problem = &p
		}
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return view, false
	}
	return view, true
}

// handleResumeNodeAudioTest serves POST /api/v1/nodes/{nodeId}/audio/test/resume.
func (h *handlers) handleResumeNodeAudioTest(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	setNodeAudioTestWriteDeadline(w, now, 2)
	view, ok := h.admitNodeAudioTest(w, r, now)
	if !ok {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	issuer := h.nodeAudioTestIssuer(r)
	result, problem, err := h.dispatchNodeAudioTest(ctx, issuer, view.NodeID, pkgaudio.OperationSessionResume, h.nodeAudioTestRevision(ctx, view.NodeID), nil)
	if closed := h.stopNodeAudioTestIfClosed(ctx, issuer, view.NodeID); closed != nil {
		problem, err = closed, nil
	}
	h.writeNodeAudioTestResult(w, now, result, problem, err)
}

// handlePauseNodeAudioTest serves POST /api/v1/nodes/{nodeId}/audio/test/pause.
func (h *handlers) handlePauseNodeAudioTest(w http.ResponseWriter, r *http.Request) {
	h.quietNodeAudioTest(w, r, pkgaudio.OperationSessionPause)
}

// handleStopNodeAudioTest serves POST /api/v1/nodes/{nodeId}/audio/test/stop.
func (h *handlers) handleStopNodeAudioTest(w http.ResponseWriter, r *http.Request) {
	h.quietNodeAudioTest(w, r, pkgaudio.OperationSessionStop)
}

// quietNodeAudioTest pauses or stops a test. Nothing but a malformed node ID
// refuses it here: the show mode, the night and the node's state never do.
func (h *handlers) quietNodeAudioTest(w http.ResponseWriter, r *http.Request, op pkgaudio.Operation) {
	now := h.now()
	setNodeAudioTestWriteDeadline(w, now, 1)
	nodeID := r.PathValue("nodeId")
	if err := mqttproto.ValidateNodeID(nodeID); err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem("nodeId is not a syntactically valid node ID: "+err.Error()))
		return
	}
	ctx := r.Context()
	issuer := h.nodeAudioTestIssuer(r)
	if op == pkgaudio.OperationSessionStop {
		result, problem, err := h.stopNodeAudioTest(context.WithoutCancel(ctx), issuer, nodeID)
		h.writeNodeAudioTestResult(w, now, result, problem, err)
		return
	}
	result, problem, err := h.dispatchNodeAudioTest(ctx, issuer, nodeID, op, h.nodeAudioTestRevision(ctx, nodeID), nil)
	h.writeNodeAudioTestResult(w, now, result, problem, err)
}

// nodeAudioTestStopSettled reports whether the node itself answered that its
// test is stopped or that it has none.
func nodeAudioTestStopSettled(result v1.AudioSessionCommandResult) bool {
	return result.Outcome == string(pkgaudio.OutcomeStopped) ||
		(result.Outcome == string(pkgaudio.OutcomeRefused) && result.Reason == nodeAudioTestNotLoadedReason)
}

// nodeAudioTestMayBeRunning reports whether nodeID may have a test to stop.
// Only a report newer than the last command proves that it has none.
func (h *handlers) nodeAudioTestMayBeRunning(ctx context.Context, now time.Time, nodeID string) bool {
	obs := h.deps.Audio.NodeAudioObservations(nodeID)
	state := ""
	var stateAt time.Time
	for _, o := range obs {
		if o.Signal == audioSessionStateSignalID && o.Resource.Kind == observation.ResourceAudioSession && o.Resource.ID == nodeAudioTestSessionID {
			state, _ = o.Value.(string)
			stateAt = o.CollectedAt
			if o.StateAt(now) != observation.StateCurrent {
				state = string(pkgaudio.StateUnknown)
			}
		}
	}
	over := (state == "" && !nodeAudioTestReportFull(obs)) || state == string(pkgaudio.StateStopped) || state == string(pkgaudio.StateCompleted) || state == string(pkgaudio.StateFailed)
	rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestSessionID)
	if errors.Is(err, store.ErrAudioSessionNotFound) {
		return !over
	}
	if err == nil && rec.DesiredJSON == nodeAudioTestStoppedDesired {
		return !over && stateAt.After(rec.UpdatedAt.Add(nodeAudioTestReportMargin))
	}
	collectedAt, current := nodeAudioTestReportCollectedAt(obs, now)
	return err != nil || !over || !current || !collectedAt.After(rec.UpdatedAt.Add(nodeAudioTestReportMargin))
}

// stopNodeAudioTests stops every node's test when a night opens or the mode
// becomes show. It works in the background, so it never delays or fails either;
// ctx must outlive the request that called it.
func (h *handlers) stopNodeAudioTests(ctx context.Context) {
	h.nodeAudioTestStops.Add(1)
	go func() {
		defer h.nodeAudioTestStops.Done()
		now := h.now()
		views, err := h.deps.Nodes.Snapshot(ctx, now)
		if err != nil {
			h.logWarn("audio test: failed to list nodes, so running tests were not stopped", "error", err)
			return
		}
		var wg sync.WaitGroup
		for _, view := range views {
			if !h.nodeAudioTestMayBeRunning(ctx, now, view.NodeID) {
				continue
			}
			h.nodeAudioTestUnstopped.Delete(view.NodeID)
			wg.Add(1)
			go func(nodeID string) {
				defer wg.Done()
				h.stopNodeAudioTestUntilSettled(ctx, nodeID)
			}(view.NodeID)
		}
		wg.Wait()
	}()
}

// stopNodeAudioTestOnHello stops a reconnected node's test in the background
// when tests are closed. A report queued while the node was away may be old,
// so only a confirmed stop, never a report, excuses a node with a stored test.
func (h *handlers) stopNodeAudioTestOnHello(ctx context.Context, nodeID string) {
	h.nodeAudioTestStops.Add(1)
	go func() {
		defer h.nodeAudioTestStops.Done()
		if h.nodeAudioTestClosedReason(ctx) == "" {
			return
		}
		rec, err := h.deps.AudioSessions.GetAudioSession(ctx, nodeID, nodeAudioTestSessionID)
		unsettled := err == nil && rec.DesiredJSON != nodeAudioTestStoppedDesired
		if unsettled || h.nodeAudioTestMayBeRunning(ctx, h.now(), nodeID) {
			h.stopNodeAudioTestUntilSettled(ctx, nodeID)
		}
	}()
}

// stopNodeAudioTestUntilSettled retries an unanswered stop a few times, and
// gives up early if tests have opened again. Giving up records a warning
// event; the node's next hello tries again.
func (h *handlers) stopNodeAudioTestUntilSettled(ctx context.Context, nodeID string) {
	issuer := AudioDispatchInput{IssuerID: "system:node-audio-test", IssuerName: "audio test", IssuerForm: identity.FormCLI}
	for attempt := 1; ; attempt++ {
		result, problem, err := h.stopNodeAudioTest(ctx, issuer, nodeID)
		if err == nil && problem == nil && nodeAudioTestStopSettled(result) {
			return
		}
		if attempt == nodeAudioTestStopAttempts {
			h.logWarn("audio test: the node did not confirm that its test stopped", "nodeId", nodeID, "outcome", result.Outcome, "reason", result.Reason, "error", err)
			if _, recorded := h.nodeAudioTestUnstopped.LoadOrStore(nodeID, true); !recorded {
				h.recordNodeAudioTestEvent(ctx, nodeID, eventCategoryNodeAudioTestStopUnconfirmed, "warning", fmt.Sprintf(
					"Node %s did not confirm that its audio test stopped, so the test may still be playing. Check the node; the stop is sent again when it reconnects.", nodeID))
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(nodeAudioTestStopRetryDelay):
		}
		if h.nodeAudioTestClosedReason(ctx) == "" {
			h.nodeAudioTestUnstopped.Delete(nodeID)
			return
		}
	}
}
