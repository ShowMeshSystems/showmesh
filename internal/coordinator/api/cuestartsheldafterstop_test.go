package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
	"github.com/showmeshsystems/showmesh/pkg/fppidentity"
)

// reportEntry posts player's entry the way its plugin does. An empty
// playlist name is the report FPP sends once it is idle.
func (r *cueNodeStopRig) reportEntry(token, player string, sequence int64, playing bool) {
	r.t.Helper()
	body := map[string]any{
		"schemaVersion": 1, "instanceUuid": player, "action": "playing", "sequence": sequence,
		"observedAtMillis": testNow.UnixMilli(), "coalescedSincePreviousAcknowledged": 0,
	}
	if playing {
		id := fppidentity.EntryIdentity{InstanceUUID: player, PlaylistName: "Main-" + player, PlaylistHash: hash64ForTest("a1"), Section: "mainPlaylist"}
		key, err := fppidentity.DeriveEntryKey(id)
		if err != nil {
			r.t.Fatalf("derive entry key: %v", err)
		}
		body["playlistName"], body["playlistHash"], body["section"] = id.PlaylistName, id.PlaylistHash, id.Section
		body["position"], body["entryKey"] = 0, key
	} else {
		body["action"], body["unavailable"] = "stop", string(fppidentity.UnavailableMissingPlaylistName)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		r.t.Fatalf("encode observation: %v", err)
	}
	if resp, got := doRawRequest(r.t, r.api.Handler, newFPPObservationRequest(r.t, string(raw), token)); resp.StatusCode != http.StatusOK {
		r.t.Fatalf("report entry: status %d, body %s", resp.StatusCode, got)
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
			r.reportEntry(plugin, "player-a", 9, false)
			r.reportEntry(plugin, "player-a", 10, true)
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

			r.reportEntry(plugin, "player-a", 11, false)
			r.tick()
			r.reportEntry(plugin, "player-a", 12, true)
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

func TestLoopEntryReportedAfterAStopWaitsForThePassAfterIt(t *testing.T) {
	r := newCueNodeStopRig(t, nil, "player-a")
	plugin := r.pluginToken()
	r.reportEntry(plugin, "player-a", 9, false)
	pass := r.loop.h.withCueStopCount(context.Background())
	r.stopNow()
	r.reportEntry(plugin, "player-a", 10, true)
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
			r.playEntry("player-a", 2)
			r.tick()
			if cues, _ := r.sentToNode(); len(cues) != 1 {
				t.Fatalf("cues started on the node = %v, want the one that began after the weather delay", cues)
			}
		})
	}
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
}

func TestNightRestingAudioBegunAfterAStopStartsItsNodes(t *testing.T) {
	starts, _ := bedStartsAfterTick(t, func(_ *handlers, stop func()) { stop() }, false)
	if starts != 2 {
		t.Fatalf("resting audio starts sent = %d, want one for each node", starts)
	}
}

func TestAudioStartStoppedReasonMeetsTheCopyStandard(t *testing.T) {
	if v := copycheck.Check(audioStartStoppedReason); len(v) != 0 {
		t.Errorf("%q breaks the copy standard: %+v", audioStartStoppedReason, v)
	}
}
