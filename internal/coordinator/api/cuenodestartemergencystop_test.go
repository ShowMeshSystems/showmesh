package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const wantCueNodeStartStopped = "The show was stopped before this cue's audio and video started. Start the cue again if it is still wanted."

const (
	cueStopShow = "halloween-2026"
	cueStopNode = "audio-01"
)

// cueNodeStopRig is a cue activation loop and an API built over the same
// dependencies. Each player's playlist holds one cue for the same node, and
// stopNow presses stop once, from inside whatever call the test hooks.
type cueNodeStopRig struct {
	t        *testing.T
	setup    *failToBlackComposedSetup
	resolume *hookedResolume
	audio    *hookedAudioLister
	loop     *CueActivationLoop
	api      *API
	token    string
	stopped  atomic.Bool
}

type hookedResolume struct {
	fakeResolumeActionDispatcher
	onDispatch func()
}

func (h *hookedResolume) Dispatch(ctx context.Context, action string, params map[string]any, now time.Time) (ResolumeActionResult, error) {
	if h.onDispatch != nil {
		h.onDispatch()
	}
	return h.fakeResolumeActionDispatcher.Dispatch(ctx, action, params, now)
}

type hookedAudioLister struct {
	fakeNodeAudioLister
	onRead func()
}

func (h *hookedAudioLister) NodeAudioObservations(nodeID string) []observation.Observation {
	if h.onRead != nil {
		h.onRead()
	}
	return h.fakeNodeAudioLister.NodeAudioObservations(nodeID)
}

func newCueNodeStopRig(t *testing.T, actions []string, players ...string) *cueNodeStopRig {
	t.Helper()
	now := testNow
	r := &cueNodeStopRig{
		t: t, setup: newFailToBlackComposedSetup(t, fixedClock(now)), audio: &hookedAudioLister{},
		resolume: &hookedResolume{fakeResolumeActionDispatcher: fakeResolumeActionDispatcher{results: map[string]ResolumeActionResult{
			"launchColumn": {Outcome: ResolumeOutcomeConfirmed}, "blackout": {Outcome: ResolumeOutcomeConfirmed},
		}}},
	}
	st := r.setup.st
	putShowForTest(t, st, cueStopShow, "Halloween 2026")
	putShowModeForTest(t, st, config.ShowModeProgram)
	putAudioNodeForTest(t, st, cueStopNode)
	declareNodeForTest(t, st, cueStopNode)
	putActiveShowForTest(t, st, cueStopShow)
	putAudioSettingsWithFallbackWindowForTest(t, st, 10)
	putConfigForTest(t, st, config.ShowActionConfigKind, "song-one-column", cueActionLaunchColumnBody)
	putConfigForTest(t, st, config.ShowActionConfigKind, "blackout-now", cueActionBlackoutBody)

	var held []store.NodeAssetInventoryRecord
	for _, player := range players {
		cue := "cue-" + player
		payload, err := config.EncodeShowCuePayload(config.ShowCuePayload{
			Show: cueStopShow, Name: cue,
			Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "asset-" + cue}, Actions: actions},
		})
		if err != nil {
			t.Fatalf("encode show.cue: %v", err)
		}
		putConfigForTest(t, st, config.ShowCueConfigKind, cue, payload)
		putPlaylistForTest(t, st, "playlist-"+player, cueStopPlaylist(player))
		putAuthorizedAudioAssetForTest(t, st, cueStopShow, cue, cueStopNode, now)
		held = append(held, store.NodeAssetInventoryRecord{NodeID: cueStopNode, ContentHash: "sha256:authorized-" + cue, RuntimeFilename: "Authorized-" + cue + ".wav", SizeBytes: 1024, VerifiedAt: now})
		r.playEntry(player, 1)
	}
	if err := st.ReplaceNodeAssetInventory(context.Background(), cueStopNode, held, store.NodeAssetReportRecord{NodeID: cueStopNode, ReportedAt: now, Complete: true}); err != nil {
		t.Fatalf("replace node asset inventory: %v", err)
	}

	r.setup.audioPub.result = cueActivationNodeResultPayload(true, cueActivationNodeOutcomeAuthorized)
	r.token = mustIssueToken(t, r.setup.svc, mustCreatePrincipal(t, r.setup.svc, "admin-1", identity.RoleAdmin).ID)
	deps := r.setup.deps()
	deps.ResolumeActions, deps.Audio, deps.NightSessions = r.resolume, r.audio, st
	deps.WeatherDelay = st
	opts := Options{Clock: fixedClock(now), Logger: testLogger()}
	r.loop, r.api = NewCueActivationLoop(deps, opts), New(deps, opts)
	return r
}

func cueStopPlaylist(player string) config.ShowPlaylistPayload {
	return config.ShowPlaylistPayload{
		Show: cueStopShow, Name: player, Runner: config.ShowPlaylistRunnerFPP, MismatchPolicy: config.ShowPlaylistMismatchPolicyHold,
		FPP:     &config.ShowPlaylistFPPBinding{InstanceUUID: player, PlaylistName: "Main-" + player, PlaylistHash: hash64ForTest("a1")},
		Entries: []config.ShowPlaylistEntry{{ID: "entry-1", Cue: "cue-" + player, FPP: &config.ShowPlaylistEntryFPP{Section: "mainPlaylist", Position: 0}}},
	}
}

// playEntry reports that player started its playlist entry for the
// occurrence-th time.
func (r *cueNodeStopRig) playEntry(player string, occurrence int64) {
	r.t.Helper()
	putFailToBlackObservation(r.t, r.setup.st, failToBlackFixture{instanceUUID: player, entryID: "entry-1"}, cueStopPlaylist(player), occurrence, occurrence, testNow)
}

func (r *cueNodeStopRig) stopNow() {
	if r.stopped.CompareAndSwap(false, true) {
		postEmergencyStop(r.t, r.api, r.token, "stop")
	}
}

func (r *cueNodeStopRig) tick() {
	r.loop.runTick(context.Background())
	r.loop.inFlight <- struct{}{}
	<-r.loop.inFlight
	r.loop.h.cueActivationFailToBlackWG.Wait()
}

// sentToNode lists the cues started on the node, and every other command
// sent to it except the stop's own silence.
func (r *cueNodeStopRig) sentToNode() (cues, others []string) {
	r.setup.audioPub.mu.Lock()
	defer r.setup.audioPub.mu.Unlock()
	for _, d := range r.setup.audioPub.dispatched {
		switch d.Action {
		case "cue.activate":
			cue, _ := d.Params["cueId"].(string)
			cues = append(cues, cue)
		case "audio.node.silence":
		default:
			others = append(others, d.Action)
		}
	}
	return cues, others
}

func (r *cueNodeStopRig) assertNoNodeStart() {
	r.t.Helper()
	if !r.stopped.Load() {
		r.t.Fatal("the stop was never pressed")
	}
	if cues, others := r.sentToNode(); len(cues) != 0 || len(others) != 0 {
		r.t.Fatalf("cues started on the node after the stop = %v, other commands = %v, want none", cues, others)
	}
}

// heldNodeStarts counts the cue.activate outcomes audited as held by the stop.
func (r *cueNodeStopRig) heldNodeStarts() int {
	r.t.Helper()
	return r.heldNodeStartsFor(wantCueNodeStartStopped)
}

func (r *cueNodeStopRig) heldNodeStartsFor(reason string) int {
	r.t.Helper()
	entries, err := r.setup.svc.ListAudit(context.Background(), 0, 500)
	if err != nil {
		r.t.Fatalf("list audit: %v", err)
	}
	n := 0
	for _, e := range entries {
		if e.Action == "cue.activate" && e.Target == "node:"+cueStopNode && e.Kind == identity.AuditOutcome && e.Outcome == outcomeWordRefused && e.OutcomeReason == reason {
			n++
		}
	}
	return n
}

func TestLoopCueStoppedDuringItsActionsStartsNoNode(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column", "blackout-now"}, "player-a")
	r.resolume.onDispatch = r.stopNow
	r.tick()
	r.assertNoNodeStart()
	if got := resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher); len(got) != 1 {
		t.Fatalf("resolume calls = %v, want only the action in flight when the stop was pressed", got)
	}
	if n := r.heldNodeStarts(); n != 1 {
		t.Fatalf("held node starts audited = %d, want 1", n)
	}
	r.tick()
	r.assertNoNodeStart()
	if n := r.heldNodeStarts(); n != 1 {
		t.Fatalf("held node starts audited after a repeat tick = %d, want still 1", n)
	}
}

func TestLoopCueStoppedDuringTheMultiSyncWaitStartsNoNode(t *testing.T) {
	r := newCueNodeStopRig(t, nil, "player-a")
	r.audio.onRead = r.stopNow
	r.tick()
	r.assertNoNodeStart()
	if n := r.heldNodeStarts(); n != 1 {
		t.Fatalf("held node starts audited = %d, want 1", n)
	}
}

// stopOnNodeStartAudit presses stop while a node start's dispatch audit is
// written, after the first stop check and before the send.
type stopOnNodeStartAudit struct {
	identity.Service
	stop func()
}

func (s *stopOnNodeStartAudit) WriteAudit(ctx context.Context, e identity.AuditEntry) error {
	if e.Kind == identity.AuditDispatch && e.Action == "cue.activate" {
		s.stop()
	}
	return s.Service.WriteAudit(ctx, e)
}

func TestLoopCueStoppedJustBeforeTheSendStartsNoNode(t *testing.T) {
	r := newCueNodeStopRig(t, nil, "player-a")
	r.loop.h.deps.Identity = &stopOnNodeStartAudit{Service: r.setup.svc, stop: r.stopNow}
	r.tick()
	r.assertNoNodeStart()
	if n := r.heldNodeStarts(); n != 1 {
		t.Fatalf("held node starts audited = %d, want 1", n)
	}
}

func TestLoopStopPartWayThroughATickHoldsTheNextPlayersCue(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a", "player-b")
	r.setup.audioPub.onAwaitResponseForNode = map[string]func(){cueStopNode + ":cue.activate": r.stopNow}
	assertOnlyFirst := func() {
		t.Helper()
		if !r.stopped.Load() {
			t.Fatal("the stop was never pressed")
		}
		if cues, others := r.sentToNode(); len(cues) != 1 || len(others) != 0 {
			t.Fatalf("cues started on the node = %v, other commands = %v, want only the first player's cue", cues, others)
		}
		if got := resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher); len(got) != 1 {
			t.Fatalf("resolume calls = %v, want only the first player's action", got)
		}
	}
	r.tick()
	assertOnlyFirst()
	if n := r.heldNodeStarts(); n != 1 {
		t.Fatalf("held node starts audited = %d, want 1", n)
	}
	r.tick()
	assertOnlyFirst()
}

func TestLoopCueStartedAfterAnEmergencyStopStartsItsNode(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	r.resolume.onDispatch = r.stopNow
	r.tick()
	r.assertNoNodeStart()
	r.playEntry("player-a", 2)
	r.tick()
	if cues, _ := r.sentToNode(); len(cues) != 1 || cues[0] != "cue-player-a" {
		t.Fatalf("cues started on the node = %v, want the cue that began after the stop", cues)
	}
}

func (r *cueNodeStopRig) fire(cue string) v1.CueActivateResponse {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.api.h.handleActivateCue(rec, newCueFireTestRequest(r.t, cue))
	if rec.Code != http.StatusAccepted {
		r.t.Fatalf("status = %d, want 202; body = %s", rec.Code, rec.Body.String())
	}
	assertMatchesSchema(r.t, newOpenAPICompiler(r.t), "CueActivateResponse", rec.Body.Bytes())
	var resp v1.CueActivateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		r.t.Fatalf("decode: %v", err)
	}
	return resp
}

func TestDirectCueFireStoppedDuringItsActionsStartsNoNode(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column", "blackout-now"}, "player-a")
	r.resolume.onDispatch = r.stopNow
	resp := r.fire("cue-player-a")
	waitForCueActionsAudit(t, r.setup.svc, "cue-player-a")
	r.assertNoNodeStart()
	if len(resp.Nodes) != 1 || resp.Nodes[0].Dispatched || resp.Nodes[0].Outcome != outcomeWordRefused || resp.Nodes[0].OutcomeReason != wantCueNodeStartStopped {
		t.Fatalf("nodes = %+v, want the node refused because the show was stopped", resp.Nodes)
	}

	resp = r.fire("cue-player-a")
	if len(resp.Nodes) != 1 || !resp.Nodes[0].Confirmed {
		t.Fatalf("nodes = %+v, want a cue fired after the stop to start", resp.Nodes)
	}
}

// reviseCue replaces the outputs of player's cue.
func (r *cueNodeStopRig) reviseCue(player string, outputs config.ShowCueOutputs) {
	r.t.Helper()
	ctx, cue := context.Background(), "cue-"+player
	payload, err := config.EncodeShowCuePayload(config.ShowCuePayload{Show: cueStopShow, Name: cue, Outputs: outputs})
	if err != nil {
		r.t.Fatalf("encode show.cue: %v", err)
	}
	if _, err := r.setup.st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{Kind: config.ShowCueConfigKind, ObjectID: cue, Revision: 2, PayloadJSON: payload, Source: "api"}); err != nil {
		r.t.Fatalf("create show.cue revision 2: %v", err)
	}
	if _, err := r.setup.st.ActivateConfigRevision(ctx, config.ShowCueConfigKind, cue, 2); err != nil {
		r.t.Fatalf("activate show.cue revision 2: %v", err)
	}
}

// newTwoNodeFireRig is a rig whose cue plays audio on two nodes, both with a
// usable clock reading for the shared start probes.
func newTwoNodeFireRig(t *testing.T) *cueNodeStopRig {
	t.Helper()
	const second = "audio-02"
	r := newCueNodeStopRig(t, nil, "player-a")
	putAudioNodeNoLTCForTest(t, r.setup.st, second)
	declareNodeForTest(t, r.setup.st, second)
	putAuthorizedAudioAssetForTest(t, r.setup.st, cueStopShow, "cue-player-a", second, testNow)
	r.reviseCue("player-a", config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "asset-cue-player-a", Targets: []string{cueStopNode, second}}})
	const reading = int64(1_700_000_000_000_000_000)
	r.setup.audioPub.resultsByNode = map[string]mqttproto.ResultPayload{
		cueStopNode + ":audio.session.prepare": scheduleProbeEvidenceResult(true, reading, ""),
		second + ":audio.session.prepare":      scheduleProbeEvidenceResult(true, reading, ""),
	}
	return r
}

func TestDirectCueFireStoppedDuringItsProbesIsNotReportedAligned(t *testing.T) {
	if resp := newTwoNodeFireRig(t).fire("cue-player-a"); len(resp.Nodes) != 2 || !resp.Aligned || resp.ScheduledAtNs == nil {
		t.Fatalf("response without a stop = %+v, want two nodes aligned at a shared start", resp)
	}

	r := newTwoNodeFireRig(t)
	r.setup.audioPub.onAwaitResponseForNode = map[string]func(){cueStopNode + ":audio.session.prepare": r.stopNow}
	resp := r.fire("cue-player-a")
	if !r.stopped.Load() {
		t.Fatal("the stop was never pressed")
	}
	if started, _ := r.sentToNode(); len(started) != 0 {
		t.Fatalf("cues started on the nodes = %v, want none after the stop", started)
	}
	if len(resp.Nodes) != 2 {
		t.Fatalf("nodes = %+v, want two", resp.Nodes)
	}
	for _, n := range resp.Nodes {
		if n.Outcome != outcomeWordRefused || n.OutcomeReason != wantCueNodeStartStopped {
			t.Fatalf("node = %+v, want refused because the show was stopped", n)
		}
	}
	if resp.Aligned || resp.ScheduledAtNs != nil || resp.UnalignedReason != wantCueNodeStartStopped {
		t.Fatalf("aligned = %v, scheduled = %v, unalignedReason = %q, want no shared start and the stop as the reason", resp.Aligned, resp.ScheduledAtNs != nil, resp.UnalignedReason)
	}
}

func TestLoopVideoOnlyCueStoppedDuringItsActionsStartsNoNode(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	renderPutSurface(t, r.setup.st, "surface-1", cueStopShow, cueStopNode)
	putAuthorizedRenderAndAudioAssetsForTest(t, r.setup.st, cueStopShow, "cue-player-a", cueStopNode, testNow)
	r.reviseCue("player-a", config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "seq-cue-player-a"}, Actions: []string{"song-one-column"}})
	r.resolume.onDispatch = r.stopNow
	r.tick()
	r.assertNoNodeStart()
	if n := r.heldNodeStarts(); n != 1 {
		t.Fatalf("held node starts audited = %d, want 1", n)
	}
	r.playEntry("player-a", 2)
	r.tick()
	if cues, _ := r.sentToNode(); len(cues) != 1 {
		t.Fatalf("cues started on the node = %v, want the video cue that began after the stop", cues)
	}
}

func TestCueNodeStartStoppedReasonMeetsTheCopyStandard(t *testing.T) {
	if v := copycheck.Check(cueNodeStartStoppedReason); len(v) != 0 {
		t.Errorf("%q breaks the copy standard: %+v", cueNodeStartStoppedReason, v)
	}
}
