package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
	"github.com/showmeshsystems/showmesh/pkg/fppidentity"
)

// reportEntry posts player's entry the way its plugin does. The report that
// ends a run is action "stop" and names the same entry as the ones before it.
func (r *cueNodeStopRig) reportEntry(token, player string, sequence int64, action string) {
	r.t.Helper()
	r.reportEntryAt(token, player, sequence, action, 0, 0)
}

func (r *cueNodeStopRig) reportEntryAt(token, player string, sequence int64, action string, pass, position int) {
	r.t.Helper()
	id := fppidentity.EntryIdentity{InstanceUUID: player, PlaylistName: "Main-" + player, PlaylistHash: hash64ForTest("a1"), Section: "mainPlaylist", Position: position}
	key, err := fppidentity.DeriveEntryKey(id)
	if err != nil {
		r.t.Fatalf("derive entry key: %v", err)
	}
	raw, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "instanceUuid": player, "action": action, "sequence": sequence,
		"observedAtMillis": testNow.UnixMilli() + sequence, "coalescedSincePreviousAcknowledged": 0,
		"playlistName": id.PlaylistName, "playlistHash": id.PlaylistHash, "section": id.Section,
		"position": position, "entryKey": key, "playlistLoop": pass,
	})
	if err != nil {
		r.t.Fatalf("encode observation: %v", err)
	}
	if resp, got := doRawRequest(r.t, r.api.Handler, newFPPObservationRequest(r.t, string(raw), token)); resp.StatusCode != http.StatusOK {
		r.t.Fatalf("report entry: status %d, body %s", resp.StatusCode, got)
	}
}

func (r *cueNodeStopRig) assertCueStarts(when string, want int) {
	r.t.Helper()
	if cues, _ := r.sentToNode(); len(cues) != want {
		r.t.Fatalf("%s: cues started on the node = %v, want %d", when, cues, want)
	}
	launches := 0
	for _, a := range resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher) {
		if a == "launchColumn" {
			launches++
		}
	}
	if launches != want {
		r.t.Fatalf("%s: the cue's action was sent %d times, want %d", when, launches, want)
	}
}

func (r *cueNodeStopRig) pluginToken() string {
	r.t.Helper()
	return mustIssueToken(r.t, r.setup.svc, mustCreatePrincipal(r.t, r.setup.svc, "plugin-1", identity.RoleScheduler).ID)
}

func TestLoopEntryReportedBeforeAStopStartsNothingAfterIt(t *testing.T) {
	for _, tc := range []struct {
		name, route string
		nightOpen   bool
	}{
		{"stop/no night open", "stop", false},
		{"stop-power-down/night open", "stop-power-down", true},
		{"hard-stop/night open", "hard-stop/fire", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
			if tc.nightOpen {
				openNightForCueStop(t, r.setup.st)
			}
			plugin := r.pluginToken()
			r.reportEntry(plugin, "player-a", 9, "stop")
			r.reportEntry(plugin, "player-a", 10, "playing")
			r.stopped.Store(true)
			postEmergencyStop(t, r.api, r.token, tc.route)
			r.tick()
			r.tick()
			r.assertNoNodeStart()
			if got := resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher); slices.Contains(got, "launchColumn") {
				t.Fatalf("resolume calls = %v, want the cue's action held", got)
			}
			if n := r.heldNodeStarts(); n != 1 {
				t.Fatalf("held node starts audited = %d, want 1", n)
			}

			r.reportEntry(plugin, "player-a", 11, "stop")
			r.tick()
			r.reportEntry(plugin, "player-a", 12, "playing")
			r.tick()
			if cues, _ := r.sentToNode(); len(cues) != 1 {
				t.Fatalf("cues started on the node = %v, want the one started again after the stop", cues)
			}
			if got := resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher); !slices.Contains(got, "launchColumn") {
				t.Fatalf("resolume calls = %v, want the action of the cue started again", got)
			}
		})
	}
}

func TestLoopCueThatRanBeforeAStopStartsOnceOnTheRestart(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	plugin := r.pluginToken()
	r.reportEntry(plugin, "player-a", 10, "playing")
	r.tick()
	r.assertCueStarts("first run", 1)
	postEmergencyStop(t, r.api, r.token, "stop")
	r.reportEntry(plugin, "player-a", 11, "stop")
	r.tick()
	r.assertCueStarts("after the stop", 1)
	for sequence := int64(12); sequence < 15; sequence++ {
		r.reportEntry(plugin, "player-a", sequence, "playing")
		r.tick()
		r.assertCueStarts("restarted", 2)
	}
}

func TestLoopFirstEntryStartsAfterStopAndResumeShow(t *testing.T) {
	for _, ranBefore := range []bool{true, false} {
		t.Run(map[bool]string{true: "cue ran before the stop", false: "cue only reported before the stop"}[ranBefore], func(t *testing.T) {
			r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
			putConfigForTest(t, r.setup.st, config.NightSessionConfigKind, "halloween-main", "{}")
			openNightForCueStop(t, r.setup.st)
			plugin := r.pluginToken()
			r.reportEntry(plugin, "player-a", 10, "playing")
			started := 0
			if ranBefore {
				r.tick()
				started = 1
			}
			r.assertCueStarts("before the stop", started)
			postEmergencyStop(t, r.api, r.token, "stop")
			r.reportEntry(plugin, "player-a", 11, "stop")
			r.tick()
			auth := map[string]string{"Authorization": "Bearer " + r.token}
			if resp, body := doRawRequest(t, r.api.Handler, newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/resume-show", "", auth)); resp.StatusCode != http.StatusAccepted {
				t.Fatalf("resume-show: %d %s, want 202", resp.StatusCode, body)
			}
			r.tick()
			r.assertCueStarts("resumed, player not started yet", started)
			r.reportEntry(plugin, "player-a", 12, "playing")
			r.tick()
			r.tick()
			r.assertCueStarts("first entry playing again", started+1)
		})
	}
}

func TestLoopSingleEntryStartsItsCueOncePerRun(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	plugin := r.pluginToken()
	for i, step := range []struct {
		action string
		pass   int
		starts int
	}{
		{"playing", 0, 1}, {"playing", 0, 1}, {"query_next", 0, 1}, {"playing", 1, 2}, {"playing", 1, 2}, {"stop", 1, 2},
		{"playing", 0, 3}, {"playing", 0, 3}, {"stop", 0, 3}, {"stop", 0, 3},
		{"playing", 0, 4}, {"playing", 0, 4},
	} {
		r.reportEntryAt(plugin, "player-a", int64(10+i), step.action, step.pass, 0)
		r.tick()
		r.assertCueStarts(fmt.Sprintf("report %d, %s on pass %d", i, step.action, step.pass), step.starts)
	}
}

func TestLoopEntryAnnouncedWithStartStartsItsCueOncePerRun(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	plugin := r.pluginToken()
	for i, step := range []struct {
		action string
		starts int
	}{
		{"start", 1}, {"playing", 1}, {"playing", 1}, {"stop", 1}, {"start", 2}, {"playing", 2}, {"playing", 2},
	} {
		r.reportEntry(plugin, "player-a", int64(10+i), step.action)
		r.tick()
		r.assertCueStarts(fmt.Sprintf("report %d, %s", i, step.action), step.starts)
	}
}

// withSecondEntry gives player's playlist a second entry with its own cue.
// That cue sends blackout as its action.
func (r *cueNodeStopRig) withSecondEntry(player string) {
	r.t.Helper()
	st := r.setup.st
	cue := "cue-second"
	payload, err := config.EncodeShowCuePayload(config.ShowCuePayload{
		Show: cueStopShow, Name: cue,
		Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "asset-" + cue}, Actions: []string{"blackout-now"}},
	})
	if err != nil {
		r.t.Fatalf("encode show.cue: %v", err)
	}
	putConfigForTest(r.t, st, config.ShowCueConfigKind, cue, payload)
	putAuthorizedAudioAssetForTest(r.t, st, cueStopShow, cue, cueStopNode, testNow)
	var held []store.NodeAssetInventoryRecord
	for _, c := range []string{"cue-" + player, cue} {
		held = append(held, store.NodeAssetInventoryRecord{NodeID: cueStopNode, ContentHash: "sha256:authorized-" + c, RuntimeFilename: "Authorized-" + c + ".wav", SizeBytes: 1024, VerifiedAt: testNow})
	}
	if err := st.ReplaceNodeAssetInventory(context.Background(), cueStopNode, held, store.NodeAssetReportRecord{NodeID: cueStopNode, ReportedAt: testNow, Complete: true}); err != nil {
		r.t.Fatalf("replace node asset inventory: %v", err)
	}
	playlist := cueStopPlaylist(player)
	playlist.Entries = append(playlist.Entries, config.ShowPlaylistEntry{ID: "entry-2", Cue: cue, FPP: &config.ShowPlaylistEntryFPP{Section: "mainPlaylist", Position: 1}})
	r.revisePlaylist(player, playlist)
}

func (r *cueNodeStopRig) revisePlaylist(player string, playlist config.ShowPlaylistPayload) {
	r.t.Helper()
	payload, err := config.EncodeShowPlaylistPayload(playlist)
	if err != nil {
		r.t.Fatalf("encode show.playlist: %v", err)
	}
	putStoredRevision(r.t, r.setup.st, config.ShowPlaylistConfigKind, "playlist-"+player, 2, payload)
}

func TestLoopStopReportNamingAnEntryNeverSeenPlayingStartsNothing(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	r.withSecondEntry("player-a")
	plugin := r.pluginToken()
	r.reportEntry(plugin, "player-a", 10, "playing")
	r.tick()
	r.assertCueStarts("first entry playing", 1)

	r.reportEntryAt(plugin, "player-a", 11, "stop", 0, 1)
	r.tick()
	r.tick()
	r.assertCueStarts("stopped on the second entry", 1)
	if got := resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher); slices.Contains(got, "blackout") {
		t.Fatalf("resolume calls = %v, want none for the second entry's cue", got)
	}

	r.reportEntryAt(plugin, "player-a", 12, "playing", 0, 1)
	r.tick()
	r.tick()
	if cues, _ := r.sentToNode(); len(cues) != 2 || cues[1] != "cue-second" {
		t.Fatalf("cues started on the node = %v, want the second entry's cue once it plays", cues)
	}
}

func TestLoopStopReportForAnEntryTheLoopNeverSawPlayingStartsNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reports []string
	}{
		{"playing then stop", []string{"playing", "stop"}},
		{"stop, playing, stop", []string{"stop", "playing", "stop"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
			plugin := r.pluginToken()
			sequence := int64(10)
			for _, action := range tc.reports {
				r.reportEntry(plugin, "player-a", sequence, action)
				sequence++
			}
			r.tick()
			r.tick()
			r.assertCueStarts("stopped before the loop saw it", 0)
			r.reportEntry(plugin, "player-a", sequence, "playing")
			r.tick()
			r.tick()
			r.assertCueStarts("playing again", 1)
		})
	}
}

func TestLoopStopReportFromAnotherPlaylistStillStopsTheCue(t *testing.T) {
	for _, policy := range []string{config.ShowPlaylistMismatchPolicyBlackAndSilence, config.ShowPlaylistMismatchPolicyHold} {
		t.Run(policy, func(t *testing.T) {
			r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
			playlist := cueStopPlaylist("player-a")
			playlist.MismatchPolicy = policy
			r.revisePlaylist("player-a", playlist)
			r.reportEntry(r.pluginToken(), "player-a", 10, "playing")
			r.tick()
			r.assertCueStarts("playing", 1)

			obs, err := r.setup.st.GetFPPPlaylistEntryObservation(context.Background(), "player-a")
			if err != nil {
				t.Fatalf("read observation: %v", err)
			}
			obs.Action, obs.Sequence, obs.EntryOccurrenceSequence = "stop", 11, 11
			obs.PlaylistName, obs.PlaylistHash, obs.EntryKey = "Other", hash64ForTest("b2"), "another-entry"
			if err := r.setup.st.PutFPPPlaylistEntryObservation(context.Background(), obs); err != nil {
				t.Fatalf("store the stop: %v", err)
			}
			r.tick()
			if _, others := r.sentToNode(); !slices.Contains(others, "audio.session.stop") {
				t.Fatalf("other commands sent to the node = %v, want the cue's audio stopped", others)
			}
			r.assertCueStarts("stopped on another playlist", 1)
		})
	}
}

func TestLoopEntryReportedAfterAStopWaitsForThePassAfterIt(t *testing.T) {
	r := newCueNodeStopRig(t, nil, "player-a")
	plugin := r.pluginToken()
	r.reportEntry(plugin, "player-a", 9, "stop")
	pass := r.loop.h.withCueStopCount(context.Background())
	r.stopNow()
	r.reportEntry(plugin, "player-a", 10, "playing")
	r.loop.h.cueActivationTick(pass, testNow, nil, &r.loop.held)
	if n := r.heldNodeStarts(); n != 0 {
		t.Fatalf("held node starts audited = %d, want none for an entry that began after the stop", n)
	}
	r.assertNoNodeStart()
	r.tick()
	if cues, _ := r.sentToNode(); len(cues) != 1 {
		t.Fatalf("cues started on the node = %v, want the one that began after the stop", cues)
	}
}

func (r *cueNodeStopRig) setWeatherDelay(active bool, revision int64) {
	r.t.Helper()
	if err := r.setup.st.SetWeatherDelayState(context.Background(), store.WeatherDelayStateRecord{
		Active: active, Kind: "delay", StartedAt: testNow, StartedBy: "op-1", Revision: revision,
	}); err != nil {
		r.t.Fatalf("set weather delay: %v", err)
	}
}

func TestLoopCueStartedBeforeAWeatherDelayStartsNoNode(t *testing.T) {
	for _, during := range []string{"actions", "send"} {
		t.Run(during, func(t *testing.T) {
			r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
			plugin := r.pluginToken()
			r.reportEntry(plugin, "player-a", 10, "playing")
			delay := func() { r.setWeatherDelay(true, 1) }
			if during == "actions" {
				r.resolume.onDispatch = delay
			} else {
				r.loop.h.deps.Identity = &stopOnNodeStartAudit{Service: r.setup.svc, stop: delay}
			}
			r.tick()
			if cues, others := r.sentToNode(); len(cues) != 0 || len(others) != 0 {
				t.Fatalf("cues started on the node during the weather delay = %v, other commands = %v, want none", cues, others)
			}
			if n := r.heldNodeStartsFor(cueActionWeatherDelayReason); n != 1 {
				t.Fatalf("node starts audited as held by the weather delay = %d, want 1", n)
			}

			r.resolume.onDispatch = nil
			r.loop.h.deps.Identity = r.setup.svc
			r.setWeatherDelay(false, 2)
			r.reportEntry(plugin, "player-a", 11, "stop")
			r.reportEntry(plugin, "player-a", 12, "playing")
			r.tick()
			if cues, _ := r.sentToNode(); len(cues) != 1 {
				t.Fatalf("cues started on the node = %v, want the one that began after the weather delay", cues)
			}
		})
	}
}

// breakableWeatherDelay fails every read once broken is set.
type breakableWeatherDelay struct {
	WeatherDelayStore
	broken atomic.Bool
}

func (b *breakableWeatherDelay) GetWeatherDelayState(ctx context.Context) (store.WeatherDelayStateRecord, error) {
	if b.broken.Load() {
		return unreadableWeatherDelayStore{}.GetWeatherDelayState(ctx)
	}
	return b.WeatherDelayStore.GetWeatherDelayState(ctx)
}

func TestLoopCueStartsItsNodeWhenTheWeatherDelayCannotBeRead(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column", "blackout-now"}, "player-a")
	weather := &breakableWeatherDelay{WeatherDelayStore: r.setup.st}
	r.loop.h.deps.WeatherDelay = weather
	r.resolume.onDispatch = func() { weather.broken.Store(true) }
	r.tick()
	if cues, _ := r.sentToNode(); len(cues) != 1 {
		t.Fatalf("cues started on the node = %v, want the cue started when the weather delay cannot be read", cues)
	}
	if got := resolumeCallActions(&r.resolume.fakeResolumeActionDispatcher); len(got) != 1 {
		t.Fatalf("resolume calls = %v, want the second action still held", got)
	}
}

func TestLoopCueStoppedWhileTheWeatherDelayCannotBeReadStartsNoNode(t *testing.T) {
	r := newCueNodeStopRig(t, []string{"song-one-column"}, "player-a")
	weather := &breakableWeatherDelay{WeatherDelayStore: r.setup.st}
	r.loop.h.deps.WeatherDelay = weather
	r.resolume.onDispatch = func() {
		weather.broken.Store(true)
		r.stopNow()
	}
	r.tick()
	r.assertNoNodeStart()
}

// restingRenderNight is an open night whose player is seen playing the
// resting sequence, with nothing sent to the render node yet.
func restingRenderNight(t *testing.T) (*handlers, *audioDispatchTestSetup) {
	t.Helper()
	setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
	h := restingRenderDispatchFixture(t, setup, testNow)
	setup.pub.result = cueActivationNodeResultPayload(true, cueActivationNodeOutcomeAuthorized)
	started := testNow.Add(-time.Minute)
	anchor := nightContentAnchor{Purpose: nightAnchorPurposeRestingRepeat, FPPInstanceID: "fpp-main", Playlist: "resting", DispatchedAt: started, ObservedAt: started}
	rec := store.NightSessionRecord{
		ID: "sess-1", ConfigObjectID: "night", ConfigRevision: 1, State: nightStateEndOfNightResting,
		StateEnteredAt: started, Cycle: 1, ContentAnchorJSON: encodeNightContentAnchor(anchor),
	}
	if err := setup.st.CreateNightSession(context.Background(), rec, testNow); err != nil {
		t.Fatalf("create night session: %v", err)
	}
	playing := nightPlayingObservations("fpp-main", "resting", testNow)
	item := playing[0]
	item.Signal, item.Value = nightSignalSequenceName, "RestingLoop.fseq"
	h.deps.NightSessions = setup.st
	h.deps.Observations = &fakeObservationLister{obs: append(playing, item)}
	h.nightRestingRenders = map[string]*nightRestingRender{
		nightRestingRenderKey(rec, anchor): {fppFilename: "RestingLoop.fseq", done: map[string]bool{}},
	}
	return h, setup
}

func TestNightRestingRenderStoppedJustBeforeTheSendStartsNoNode(t *testing.T) {
	h, setup := restingRenderNight(t)
	stopped := false
	h.deps.Identity = &stopOnNodeStartAudit{Service: setup.svc, stop: func() {
		stopped = true
		h.nightStops().begin()()
	}}
	h.nightTick(context.Background(), testNow)
	h.nightRestingRenderWG.Wait()
	if !stopped {
		t.Fatal("the stop was never pressed")
	}
	if n := setup.pub.count(); n != 0 {
		t.Fatalf("commands sent to the render node after the stop = %d, last %q, want none", n, setup.pub.lastAction)
	}
}

func TestNightRestingRenderBegunAfterAStopStartsItsNode(t *testing.T) {
	h, setup := restingRenderNight(t)
	h.nightStops().begin()()
	h.nightTick(context.Background(), testNow)
	h.nightRestingRenderWG.Wait()
	if n := setup.pub.count(); n != 1 || setup.pub.lastAction != "cue.activate" {
		t.Fatalf("commands sent to the render node = %d, last %q, want the resting video started", n, setup.pub.lastAction)
	}
}

// bedStartsAfterTick runs one tick that takes a two-node bed from nothing to
// its start. before runs first; duringTiming presses stop while the shared
// start time is being read.
func bedStartsAfterTick(t *testing.T, before func(h *handlers, stop func()), duringTiming bool) (starts int, latest store.NightCueOutboxRecord) {
	t.Helper()
	h, st, pub, _ := nightBackgroundAudioTestHandlers(t)
	rec := twoNodeBedForStart(t, st, pub, nightStatePreshow)
	stop := func() { h.nightStops().begin()() }
	if before != nil {
		before(h, stop)
	}
	if duringTiming {
		pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.session.prepare": stop}
	}
	h.nightTick(context.Background(), testNow)
	for _, nodeID := range []string{"node-a", "node-b"} {
		for _, action := range bedActionsForNode(pub, nodeID) {
			if action == "audio.session.start" {
				starts++
			}
		}
	}
	history, err := h.nightBackgroundAudioHistory(context.Background(), rec)
	if err != nil {
		t.Fatalf("read bed history: %v", err)
	}
	step, _ := nightBackgroundAudioLatestStepForNode(history, "node-a")
	return starts, step.Row
}

func TestNightRestingAudioStoppedWhileItsStartIsTimedStartsNoNode(t *testing.T) {
	starts, latest := bedStartsAfterTick(t, nil, true)
	if starts != 0 {
		t.Fatalf("resting audio starts sent after the stop = %d, want none", starts)
	}
	if latest.State != nightCueStateResolved || latest.Outcome != nightCueOutcomeRefused || !strings.Contains(latest.OutcomeReason, audioStartStoppedReason) {
		t.Fatalf("held start = %+v, want it resolved as refused so no later tick sends it", latest)
	}
	if !strings.Contains(latest.OutcomeReason, nightReasonNoteSeparator) {
		t.Fatalf("stored reason = %q, want the start's schedule note after it", latest.OutcomeReason)
	}
	if got := nightOperatorReason(latest.OutcomeReason); got != audioStartStoppedReason {
		t.Fatalf("reason shown to the operator = %q, want %q", got, audioStartStoppedReason)
	}
}

func TestNightRestingAudioBegunAfterAStopStartsItsNodes(t *testing.T) {
	starts, _ := bedStartsAfterTick(t, func(_ *handlers, stop func()) { stop() }, false)
	if starts != 2 {
		t.Fatalf("resting audio starts sent = %d, want one for each node", starts)
	}
}

func TestAudioStartStoppedReasonMeetsTheCopyStandard(t *testing.T) {
	const want = "The show was stopped before this audio started. Start it again if it is still wanted."
	if audioStartStoppedReason != want {
		t.Errorf("reason = %q, want %q", audioStartStoppedReason, want)
	}
	if v := copycheck.Check(audioStartStoppedReason); len(v) != 0 {
		t.Errorf("%q breaks the copy standard: %+v", audioStartStoppedReason, v)
	}
}
