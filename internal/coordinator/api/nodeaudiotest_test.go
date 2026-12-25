package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	testAudioHash     = "sha256:song"
	testOriginalHash  = "sha256:carol-original"
	testRenditionHash = "sha256:carol-rendition"
)

type nodeAudioTestFixture struct {
	*audioDispatchTestSetup
	api   *API
	token string
	nodes *fakeNodeLister
	audio *fakeNodeAudioLister
}

func engineObservation(observedAt time.Time) observation.Observation {
	return observation.Observation{
		Resource: observation.ResourceRef{Kind: observation.ResourceNode, ID: "node-a"},
		Signal:   audioEngineStateSignalID, Value: "ready",
		ObservedAt: &observedAt, CollectedAt: observedAt, ValidFor: 45 * time.Second,
	}
}

func nodeTestResults() map[string]mqttproto.ResultPayload {
	return map[string]mqttproto.ResultPayload{
		"audio.session.clear":  confirmedResultForAction("clear", nodeAudioTestSessionID, "stopped"),
		"audio.session.apply":  confirmedResultForAction("apply", nodeAudioTestSessionID, "position"),
		"audio.session.start":  confirmedResultForAction("start", nodeAudioTestSessionID, "started"),
		"audio.session.pause":  confirmedResultForAction("pause", nodeAudioTestSessionID, "position"),
		"audio.session.resume": confirmedResultForAction("resume", nodeAudioTestSessionID, "started"),
		"audio.session.stop":   confirmedResultForAction("stop", nodeAudioTestSessionID, "stopped"),
	}
}

// nodeRefusal is the shape the agent answers a refused session command with.
func nodeRefusal(op, reason string) mqttproto.ResultPayload {
	return mqttproto.ResultPayload{
		Outcome: mqttproto.OutcomeRefused, Reason: reason,
		Evidence: &mqttproto.ResultEvidence{
			Signal: "node.audio_session." + op,
			Value:  map[string]any{"sessionId": nodeAudioTestSessionID, "outcome": "refused", "reason": reason},
		},
	}
}

func newNodeAudioTestFixture(t *testing.T, change func(*Dependencies)) *nodeAudioTestFixture {
	t.Helper()
	return newNodeAudioTestFixtureAt(t, fixedClock(testNow), change)
}

func newNodeAudioTestFixtureAt(t *testing.T, now func() time.Time, change func(*Dependencies)) *nodeAudioTestFixture {
	t.Helper()
	setup := newAudioDispatchTestSetup(t, now)
	f := &nodeAudioTestFixture{audioDispatchTestSetup: setup, nodes: &fakeNodeLister{}, audio: &fakeNodeAudioLister{}}
	setup.pub.resultsByAction = nodeTestResults()
	f.nodes.setViews([]inventory.NodeView{{NodeID: "node-a", Liveness: inventory.LivenessOnline}})
	f.audio.setObservations("node-a", []observation.Observation{engineObservation(testNow)})

	ctx := context.Background()
	for _, a := range []store.AssetRecord{
		{ID: "song", SequenceID: "seq-1", MediaType: "audio", ContentHash: testAudioHash, RuntimeFilename: "Song.wav", SizeBytes: 10},
		{ID: "carol", SequenceID: "seq-2", MediaType: "audio", ContentHash: testOriginalHash, RuntimeFilename: "Carol.mp3", SizeBytes: 20},
		{ID: "absent", SequenceID: "seq-3", MediaType: "audio", ContentHash: "sha256:absent", RuntimeFilename: "Absent.wav", SizeBytes: 30},
		{ID: "video", SequenceID: "seq-4", MediaType: "video", ContentHash: "sha256:video", RuntimeFilename: "Clip.mp4", SizeBytes: 40},
	} {
		a.ShowID, a.TargetKind, a.TargetID, a.Backend, a.StorageKey = "show", store.AssetTargetKindNode, "node-a", "volume", a.ContentHash
		if _, _, err := setup.st.CreateAsset(ctx, a); err != nil {
			t.Fatalf("create asset %s: %v", a.ID, err)
		}
	}
	if err := setup.st.SetAudioRenditionReady(ctx, testOriginalHash, store.AudioRenditionReady{ContentHash: testRenditionHash, SizeBytes: 25, DurationMillis: 1000, Format: "flac"}); err != nil {
		t.Fatalf("set rendition: %v", err)
	}
	held := func(hash, name string, size int64) store.NodeAssetInventoryRecord {
		return store.NodeAssetInventoryRecord{NodeID: "node-a", ContentHash: hash, RuntimeFilename: name, SizeBytes: size, VerifiedAt: testNow}
	}
	if err := setup.st.ReplaceNodeAssetInventory(ctx, "node-a", []store.NodeAssetInventoryRecord{
		held(testAudioHash, "Song.wav", 10), held(testRenditionHash, "Carol.flac", 25),
		held("sha256:video", "Clip.mp4", 40), held("sha256:loose", "Loose.wav", 50), held("sha256:notes", "notes.fseq", 60),
	}, store.NodeAssetReportRecord{NodeID: "node-a", ReportedAt: testNow, Complete: true}); err != nil {
		t.Fatalf("replace inventory: %v", err)
	}

	deps := setup.deps()
	deps.Nodes, deps.Audio, deps.AssetManifests, deps.WeatherDelay = f.nodes, f.audio, setup.st, setup.st
	deps.WeatherDelayEvents = setup.st
	if change != nil {
		change(&deps)
	}
	admin := mustCreatePrincipal(t, setup.svc, "admin-1", identity.RoleAdmin)
	f.token = mustIssueToken(t, setup.svc, admin.ID)
	f.api = New(deps, Options{Clock: now, Logger: testLogger()})
	return f
}

func (f *nodeAudioTestFixture) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, method, "/api/v1/nodes/node-a/audio/test"+path, body, f.token))
	return resp.StatusCode, string(raw)
}

func (f *nodeAudioTestFixture) command(t *testing.T, op, body string) v1.AudioSessionCommandResult {
	t.Helper()
	status, raw := f.do(t, http.MethodPost, "/"+op, body)
	if status != http.StatusOK {
		t.Fatalf("%s: status = %d, want 200; body: %s", op, status, raw)
	}
	var resp v1.AudioSessionCommandResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("decode %s: %v", op, err)
	}
	return resp.Command
}

func (f *nodeAudioTestFixture) list(t *testing.T) v1.NodeAudioTestResponse {
	t.Helper()
	status, raw := f.do(t, http.MethodGet, "", "")
	if status != http.StatusOK {
		t.Fatalf("list: status = %d; body: %s", status, raw)
	}
	var resp v1.NodeAudioTestResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	return resp
}

func (f *nodeAudioTestFixture) actions() string {
	var out []string
	for _, d := range f.pub.dispatchedSnapshot() {
		out = append(out, strings.TrimPrefix(d.Action, "audio.session."))
	}
	return strings.Join(out, ",")
}

func (f *nodeAudioTestFixture) openNight(t *testing.T) {
	t.Helper()
	if err := f.st.CreateNightSession(context.Background(), store.NightSessionRecord{
		ID: "sess-1", ConfigObjectID: "main", ConfigRevision: 1, State: nightStateLive, StateEnteredAt: testNow, Cycle: 1,
	}, testNow); err != nil {
		t.Fatalf("open night: %v", err)
	}
}

const playSong = `{"contentHash":"` + testAudioHash + `"}`

func TestNodeAudioTestListsHeldAudioFiles(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	got := f.list(t)
	if !got.Allowed || got.NotAllowedReason != "" {
		t.Fatalf("allowed = %v, reason = %q, want allowed", got.Allowed, got.NotAllowedReason)
	}
	want := []v1.NodeAudioTestFile{
		{ContentHash: testRenditionHash, Name: "Carol.mp3", Filename: "Carol.flac", SizeBytes: 25},
		{ContentHash: "sha256:loose", Name: "Loose.wav", Filename: "Loose.wav", SizeBytes: 50},
		{ContentHash: testAudioHash, Name: "Song.wav", Filename: "Song.wav", SizeBytes: 10},
	}
	if len(got.Files) != len(want) {
		t.Fatalf("files = %+v, want %+v", got.Files, want)
	}
	for i := range want {
		if got.Files[i] != want[i] {
			t.Errorf("file %d = %+v, want %+v", i, got.Files[i], want[i])
		}
	}
	if f.pub.count() != 0 {
		t.Errorf("the list sent %d commands, want none", f.pub.count())
	}
}

func TestNodeAudioTestPlaySendsOneSelfContainedTest(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	if got := f.command(t, "play", playSong); got.Outcome != "started" || got.SessionID != nodeAudioTestSessionID {
		t.Fatalf("play result = %+v, want started on %s", got, nodeAudioTestSessionID)
	}
	if got := f.actions(); got != "clear,apply,start" {
		t.Fatalf("commands = %s, want clear,apply,start", got)
	}
	sent := f.pub.dispatchedSnapshot()
	var last float64
	for _, d := range sent {
		revision, _ := d.Params["revision"].(float64)
		if d.Params["sessionId"] != nodeAudioTestSessionID || revision < last {
			t.Errorf("%s params = %v, want the test session and a rising revision", d.Action, d.Params)
		}
		last = revision
	}
	apply := sent[1].Params
	// Role manual and policy mix are what keep a test from lowering other
	// audio or driving timecode on the node.
	if apply["sourceRole"] != "manual" || apply["mixPolicy"] != "mix" || apply["expiresInMs"] != float64(1) {
		t.Errorf("apply params = %v, want manual, mix and an expiry of 1 ms", apply)
	}
	for _, key := range []string{"playlist", "outputs", "ltcStartOffset"} {
		if _, ok := apply[key]; ok {
			t.Errorf("apply carries %s, want it absent", key)
		}
	}
	media, _ := apply["media"].(map[string]any)
	if media["contentHash"] != testAudioHash || media["filename"] != "Song.wav" || media["assetId"] != "song" || media["sizeBytes"] != float64(10) {
		t.Errorf("media = %v, want the held file", media)
	}
	rec, err := f.st.GetAudioSession(context.Background(), "node-a", nodeAudioTestSessionID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if got := f.command(t, "play", `{"contentHash":"sha256:loose"}`); got.Outcome != "started" {
		t.Fatalf("second play = %+v, want started", got)
	}
	after, err := f.st.GetAudioSession(context.Background(), "node-a", nodeAudioTestSessionID)
	if err != nil || after.Revision <= rec.Revision {
		t.Errorf("second play revision = %d after %d (err %v), want it higher on an unmoved clock", after.Revision, rec.Revision, err)
	}
}

func TestNodeAudioTestPlaysHeldRendition(t *testing.T) {
	for _, hash := range []string{testRenditionHash, testOriginalHash} {
		f := newNodeAudioTestFixture(t, nil)
		f.command(t, "play", `{"contentHash":"`+hash+`"}`)
		media, _ := f.pub.dispatchedSnapshot()[1].Params["media"].(map[string]any)
		if media["contentHash"] != testRenditionHash || media["filename"] != "Carol.flac" || media["assetId"] != "carol" {
			t.Errorf("play %s sent media %v, want the held rendition", hash, media)
		}
	}
}

func TestNodeAudioTestRefusesFileNodeDoesNotHold(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	status, body := f.do(t, http.MethodPost, "/play", `{"contentHash":"sha256:absent"}`)
	if status != http.StatusNotFound || !strings.Contains(body, "Absent.wav") || !strings.Contains(body, "node-a") {
		t.Errorf("status = %d, body = %s, want 404 naming the file and node", status, body)
	}
	for _, bad := range []string{``, `{}`, `{"contentHash":"a","revision":1}`, playSong + playSong} {
		if status, body := f.do(t, http.MethodPost, "/play", bad); status != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400; %s", bad, status, body)
		}
	}
	if f.pub.count() != 0 {
		t.Errorf("sent %d commands, want none", f.pub.count())
	}
}

// fullReport is a report listing as many sessions as one can hold.
func fullReport(state string) []observation.Observation {
	obs := []observation.Observation{engineObservation(testNow)}
	for i := range nightBedSessionReportLimit {
		obs = append(obs, sessionStateObservation(fmt.Sprintf("bed-%d", i), state, testNow, testNow))
	}
	return obs
}

func TestNodeAudioTestClosedStates(t *testing.T) {
	otherSession := func(value string, age time.Duration) func(*testing.T, *nodeAudioTestFixture) {
		return func(_ *testing.T, f *nodeAudioTestFixture) {
			o := sessionStateObservation("night-bed", value, testNow.Add(-age), testNow)
			o.ValidFor = 45 * time.Second
			f.audio.setObservations("node-a", []observation.Observation{engineObservation(testNow), o})
		}
	}
	cases := []struct {
		name   string
		change func(*Dependencies)
		setup  func(*testing.T, *nodeAudioTestFixture)
		want   string
	}{
		{name: "show mode", setup: func(t *testing.T, f *nodeAudioTestFixture) { putShowModeForTest(t, f.st, config.ShowModeShow) }, want: nodeAudioTestShowModeReason},
		{name: "mode unreadable", change: func(d *Dependencies) {
			d.Config = &errInjectingConfigStore{Store: d.AssetManifests, getConfigRevisionErr: errors.New("disk")}
		}, setup: func(t *testing.T, f *nodeAudioTestFixture) { putShowModeForTest(t, f.st, config.ShowModeProgram) }, want: nodeAudioTestModeUnreadableReason},
		{name: "night open", setup: func(t *testing.T, f *nodeAudioTestFixture) { f.openNight(t) }, want: nodeAudioTestNightOpenReason},
		{name: "weather delay", setup: func(t *testing.T, f *nodeAudioTestFixture) { setWeatherDelayActive(t, f.st) }, want: nodeAudioTestWeatherReason},
		{name: "node offline", setup: func(_ *testing.T, f *nodeAudioTestFixture) {
			f.nodes.setViews([]inventory.NodeView{{NodeID: "node-a", Liveness: inventory.LivenessOffline}})
		}, want: "Node node-a is not online."},
		{name: "other audio playing", setup: otherSession("playing", 0), want: "Other audio is active on node node-a in session night-bed."},
		{name: "other audio paused", setup: otherSession("paused", 0), want: "Other audio is active"},
		{name: "other audio state unknown", setup: otherSession("unknown", 0), want: "cannot say whether audio session night-bed is playing. Stop that session or silence the node"},
		{name: "other audio state old", setup: otherSession("stopped", time.Hour), want: "cannot say whether audio session night-bed"},
		{name: "full report", setup: func(_ *testing.T, f *nodeAudioTestFixture) {
			f.audio.setObservations("node-a", fullReport("stopped"))
		}, want: "lists as many audio sessions as it can, so ShowMesh cannot tell if other audio is playing. Clear unneeded sessions"},
		{name: "no report", setup: func(_ *testing.T, f *nodeAudioTestFixture) { f.audio.setObservations("node-a", nil) }, want: "no recent audio report"},
		{name: "old report", setup: func(_ *testing.T, f *nodeAudioTestFixture) {
			f.audio.setObservations("node-a", []observation.Observation{engineObservation(testNow.Add(-time.Hour))})
		}, want: "no recent audio report"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newNodeAudioTestFixture(t, tc.change)
			tc.setup(t, f)
			if got := f.list(t); got.Allowed || !strings.Contains(got.NotAllowedReason, tc.want) {
				t.Errorf("list: allowed = %v, reason = %q, want %q", got.Allowed, got.NotAllowedReason, tc.want)
			}
			for op, body := range map[string]string{"play": playSong, "resume": ""} {
				if status, raw := f.do(t, http.MethodPost, "/"+op, body); status != http.StatusConflict || !strings.Contains(raw, tc.want) {
					t.Errorf("%s: status = %d, body = %s, want 409 with %q", op, status, raw, tc.want)
				}
			}
			if f.pub.count() != 0 {
				t.Errorf("refused commands reached the node: %s", f.actions())
			}
			if got := f.command(t, "pause", ""); got.Outcome != "position" {
				t.Errorf("pause = %+v, want it sent", got)
			}
			if got := f.command(t, "stop", ""); got.Outcome != "stopped" {
				t.Errorf("stop = %+v, want it sent", got)
			}
		})
	}
}

func TestNodeAudioTestAllowsFinishedOrOwnSession(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	f.audio.setObservations("node-a", []observation.Observation{
		engineObservation(testNow),
		sessionStateObservation("announcement-1", "completed", testNow, testNow),
		sessionStateObservation("cue-staged", "ready", testNow, testNow),
		sessionStateObservation(nodeAudioTestSessionID, "playing", testNow, testNow),
	})
	if got := f.list(t); !got.Allowed {
		t.Errorf("not allowed: %q", got.NotAllowedReason)
	}
}

func TestNodeAudioTestSuccessNeedsTheNodesReply(t *testing.T) {
	t.Run("node refuses a step", func(t *testing.T) {
		f := newNodeAudioTestFixture(t, nil)
		f.pub.resultsByAction["audio.session.apply"] = nodeRefusal("apply", "media is not available")
		if got := f.command(t, "play", playSong); got.Outcome != "refused" || got.Reason != "media is not available" {
			t.Errorf("play = %+v, want the node's refusal", got)
		}
		if got := f.actions(); got != "clear,apply" {
			t.Errorf("commands = %s, want no start after a refused apply", got)
		}
	})
	t.Run("no reply", func(t *testing.T) {
		f := newNodeAudioTestFixture(t, nil)
		f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
		for op, body := range map[string]string{"play": playSong, "resume": "", "pause": "", "stop": ""} {
			if got := f.command(t, op, body); got.Outcome != "unconfirmable" || got.Reason == "" {
				t.Errorf("%s = %+v, want unconfirmable with a reason", op, got)
			}
		}
	})
	t.Run("nothing to act on", func(t *testing.T) {
		f := newNodeAudioTestFixture(t, nil)
		for op, reason := range map[string]string{"pause": "no active playback to pause", "resume": "session is not paused", "stop": "session does not exist"} {
			f.pub.resultsByAction["audio.session."+op] = nodeRefusal(op, reason)
			if got := f.command(t, op, ""); got.Outcome != "refused" || got.Reason != nodeAudioTestNodeReasons[reason] {
				t.Errorf("%s = %+v, want %q", op, got, nodeAudioTestNodeReasons[reason])
			}
		}
	})
}

func TestNodeAudioTestStopsWhenTestsCloseDuringPlayOrResume(t *testing.T) {
	for _, tc := range []struct{ op, body, step string }{{"play", playSong, "start"}, {"resume", "", "resume"}} {
		t.Run(tc.op, func(t *testing.T) {
			f := newNodeAudioTestFixture(t, nil)
			f.pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.session." + tc.step: func() { f.openNight(t) }}
			status, body := f.do(t, http.MethodPost, "/"+tc.op, tc.body)
			if status != http.StatusConflict || !strings.Contains(body, nodeAudioTestNightOpenReason) {
				t.Errorf("status = %d, body = %s, want 409 for the open night", status, body)
			}
			if got := f.actions(); !strings.HasSuffix(got, tc.step+",stop") {
				t.Errorf("commands = %s, want a stop after %s", got, tc.step)
			}
		})
	}
	t.Run("stop not confirmed", func(t *testing.T) {
		f := newNodeAudioTestFixture(t, nil)
		f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "engine is busy")
		f.pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.session.start": func() { f.openNight(t) }}
		if _, body := f.do(t, http.MethodPost, "/play", playSong); !strings.Contains(body, "did not confirm that it stopped") {
			t.Errorf("body = %s, want it to say the stop was not confirmed", body)
		}
	})
}

func (f *nodeAudioTestFixture) saveShowMode(t *testing.T, mode string) {
	t.Helper()
	req := newJSONRequest(t, http.MethodPut, "/api/v1/config/show.mode", `{"mode":"`+mode+`"}`, map[string]string{"Authorization": "Bearer " + f.token})
	resp, body := doRawRequest(t, f.api.Handler, req)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT show.mode: status = %d; body: %s", resp.StatusCode, body)
	}
	f.api.h.nodeAudioTestStops.Wait()
}

func TestNodeAudioTestStopsWhenShowModeTurnsOn(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	f.saveShowMode(t, config.ShowModeShow)
	if f.pub.count() != 0 {
		t.Fatalf("sent %s to a node with no test", f.actions())
	}
	f.saveShowMode(t, config.ShowModeProgram)
	f.command(t, "play", playSong)
	f.saveShowMode(t, config.ShowModeProgram)
	if got := f.actions(); got != "clear,apply,start" {
		t.Fatalf("commands = %s, want program mode to leave the test alone", got)
	}
	f.saveShowMode(t, config.ShowModeShow)
	if got := f.actions(); got != "clear,apply,start,stop" {
		t.Errorf("commands = %s, want the test stopped", got)
	}
}

// Not parallel: it shortens the shared retry delay.
func TestNodeAudioTestStopRetriesUntilTheNodeAnswers(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })

	f := newNodeAudioTestFixture(t, nil)
	f.audio.setObservations("node-a", []observation.Observation{
		engineObservation(testNow), sessionStateObservation(nodeAudioTestSessionID, "playing", testNow, testNow),
	})
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	f.saveShowMode(t, config.ShowModeShow)
	if got := f.actions(); got != "stop,stop,stop" {
		t.Errorf("commands = %s, want %d stops", got, nodeAudioTestStopAttempts)
	}
}

func TestNodeAudioTestSkipsNodesWhoseTestIsOver(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	rec := store.AudioSessionRecord{ID: nodeAudioTestSessionID, NodeID: "node-a", DesiredJSON: `{"revision":1}`, Revision: 1}
	if err := f.st.PutAudioSession(context.Background(), rec); err != nil {
		t.Fatalf("put session: %v", err)
	}
	later := testNow.Add(time.Minute)
	report := func(state string) {
		f.audio.setObservations("node-a", []observation.Observation{
			engineObservation(later), sessionStateObservation(nodeAudioTestSessionID, state, later, later),
		})
	}
	for state, want := range map[string]bool{"playing": true, "paused": true, "unknown": true, "completed": false, "stopped": false} {
		report(state)
		if got := f.api.h.nodeAudioTestMayBeRunning(context.Background(), later, "node-a"); got != want {
			t.Errorf("state %s: may be running = %v, want %v", state, got, want)
		}
	}
	report("completed")
	if !f.api.h.nodeAudioTestMayBeRunning(context.Background(), later.Add(time.Hour), "node-a") {
		t.Error("an old report was taken as proof that the test is over")
	}
}

func TestNodeAudioTestStopsWhenANightOpens(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	deps, obs := nightControlTestDeps(svc, st)
	setHealthyFPPReachable(obs, testNow)
	pub := &fakeAudioPublisher{resultsByAction: nodeTestResults()}
	audio := &fakeNodeAudioLister{}
	audio.setObservations("node-a", []observation.Observation{
		engineObservation(testNow), sessionStateObservation(nodeAudioTestSessionID, "playing", testNow, testNow),
	})
	nodes := &fakeNodeLister{}
	nodes.setViews([]inventory.NodeView{{NodeID: "node-a", Liveness: inventory.LivenessOnline}})
	deps.AudioPublisher, deps.AudioSessions, deps.Audio, deps.Nodes = pub, st, audio, nodes
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger(), NightReadinessMaxAge: time.Hour})
	mustPutShow(t, api, admin, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutShowAction(t, api, admin, "lighting-fade-out", validShowActionFPPBody)
	mustCreateNightSessionAsset(t, st, "halloween-2026", "resting-loop", "player-01")
	mustPutNightSession(t, api, admin, "halloween-main", validNightSessionBody)
	mustActivateNightSession(t, api, admin, "halloween-main")

	stops := func() (n int) {
		api.h.nodeAudioTestStops.Wait()
		for _, d := range pub.dispatchedSnapshot() {
			if d.Action == "audio.session.stop" && d.Params["sessionId"] == nodeAudioTestSessionID {
				n++
			}
		}
		return n
	}
	if got := mustNightCommand(t, api, admin, "prepare-site"); got.Command.Outcome != "applied" {
		t.Fatalf("prepare-site outcome = %q, want applied", got.Command.Outcome)
	}
	if got := stops(); got != 1 {
		t.Fatalf("stops after the night opened = %d, want 1", got)
	}
	mustNightCommand(t, api, admin, "prepare-site")
	if got := stops(); got != 1 {
		t.Errorf("stops after repeating prepare-site on an open night = %d, want still 1", got)
	}
}

func TestNodeAudioTestRequiresAudioCommand(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	f.token = mustIssueToken(t, f.svc, mustCreatePrincipal(t, f.svc, "viewer-1", identity.RoleViewer).ID)
	for path, method := range map[string]string{"": http.MethodGet, "/play": http.MethodPost, "/pause": http.MethodPost, "/resume": http.MethodPost, "/stop": http.MethodPost} {
		if status, body := f.do(t, method, path, playSong); status != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403; %s", method, path, status, body)
		}
	}
}

func TestOpenAPINodeAudioTestMatchesRealResponses(t *testing.T) {
	c := newOpenAPICompiler(t)
	if got := requestBodySchemaRef(t, "post", "/nodes/{nodeId}/audio/test/play"); got != "NodeAudioTestPlayRequest" {
		t.Errorf("play request schema = %q", got)
	}
	f := newNodeAudioTestFixture(t, nil)
	_, body := f.do(t, http.MethodGet, "", "")
	assertMatchesSchema(t, c, "NodeAudioTestResponse", []byte(body))
	_, body = f.do(t, http.MethodPost, "/play", playSong)
	assertMatchesSchema(t, c, "AudioSessionCommandResponse", []byte(body))
	if err := f.st.ReplaceNodeAssetInventory(context.Background(), "node-a", nil, store.NodeAssetReportRecord{NodeID: "node-a", ReportedAt: testNow}); err != nil {
		t.Fatal(err)
	}
	f.openNight(t)
	_, body = f.do(t, http.MethodGet, "", "")
	assertMatchesSchema(t, c, "NodeAudioTestResponse", []byte(body))
	_, body = f.do(t, http.MethodPost, "/play", playSong)
	assertMatchesSchema(t, c, "Problem", []byte(body))
}

func (f *nodeAudioTestFixture) hello(t *testing.T) {
	t.Helper()
	f.api.NodeHello(context.Background(), "node-a")
}

func (f *nodeAudioTestFixture) testEvents(t *testing.T) (out []string) {
	t.Helper()
	events, _, err := f.st.ListEvents(context.Background(), 0, 100)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	for _, e := range events {
		if e.Source == "audio-test" {
			if e.Resource.Kind != observation.ResourceNode || e.Resource.ID != "node-a" {
				t.Errorf("event resource = %+v, want node-a", e.Resource)
			}
			out = append(out, e.Severity+" "+e.Category)
		}
	}
	return out
}

// Not parallel: it shortens the shared retry delay.
func TestNodeAudioTestIsStoppedWhenAnUnreachableNodeReturns(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	f := newNodeAudioTestFixture(t, nil)
	const failed, stopped = "warning audio.test.stop_unconfirmed", "informational audio.test.stopped"

	f.command(t, "play", playSong)
	f.hello(t)
	if got := f.actions(); got != "clear,apply,start" {
		t.Fatalf("commands = %s, want a hello in program mode to leave the test alone", got)
	}
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	f.saveShowMode(t, config.ShowModeShow)
	if got := f.testEvents(t); len(got) != 1 || got[0] != failed {
		t.Fatalf("events = %v, want one warning", got)
	}
	f.hello(t)
	if got := f.testEvents(t); len(got) != 1 {
		t.Fatalf("events = %v, want the same failure recorded once", got)
	}

	// A report that arrives with the hello, even one without the test, must
	// not excuse a node that never confirmed the stop.
	sent := f.pub.count()
	f.pub.awaitErr = nil
	f.hello(t)
	if got := f.pub.count(); got != sent+1 {
		t.Fatalf("the hello sent %d commands, want 1 stop", got-sent)
	}
	if got := f.testEvents(t); len(got) != 2 || got[1] != stopped {
		t.Errorf("events = %v, want the stop recorded", got)
	}
	f.hello(t)
	f.api.StopNodeAudioTestsIfClosed(context.Background())
	f.api.h.nodeAudioTestStops.Wait()
	if got := f.pub.count(); got != sent+1 {
		t.Errorf("a confirmed stop was sent again %d times", got-sent-1)
	}

	f.saveShowMode(t, config.ShowModeProgram)
	f.command(t, "play", playSong)
	f.pub.dispatched = nil
	f.openNight(t)
	f.api.StopNodeAudioTestsIfClosed(context.Background())
	f.api.h.nodeAudioTestStops.Wait()
	if got := f.actions(); got != "stop" {
		t.Errorf("commands at coordinator startup = %q, want a stop for the new test", got)
	}
}

func TestNodeAudioTestStopsOnHelloDuringANight(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	f.command(t, "play", playSong)
	f.openNight(t)
	f.hello(t)
	if got := f.actions(); got != "clear,apply,start,stop" {
		t.Errorf("commands = %s, want a stop", got)
	}
}

// Shutdown waits for a hello's work only while NodeHello itself is running.
func TestNodeHelloReturnsOnlyAfterItsStopIsRecorded(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	f.command(t, "play", playSong)
	f.openNight(t)
	f.api.NodeHello(context.Background(), "node-a")
	if got := f.actions(); got != "clear,apply,start,stop" {
		t.Errorf("commands when NodeHello returned = %s, want the stop sent", got)
	}
	rec, err := f.st.GetAudioSession(context.Background(), "node-a", nodeAudioTestSessionID)
	if err != nil || rec.DesiredJSON != nodeAudioTestStoppedDesired {
		t.Errorf("stored test when NodeHello returned = %s, %v, want it marked over", rec.DesiredJSON, err)
	}
}

func TestNodeAudioTestFullReportDoesNotProveTheTestIsOver(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	f.audio.setObservations("node-a", fullReport("stopped"))
	if !f.api.h.nodeAudioTestMayBeRunning(context.Background(), testNow, "node-a") {
		t.Error("a full report without the test was taken as proof that there is none")
	}
}

func TestGeneralAudioCommandsCannotStartTheTestSession(t *testing.T) {
	f := newNodeAudioTestFixture(t, nil)
	post := func(path, body string) (int, string) {
		resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/"+path, body, f.token))
		return resp.StatusCode, string(raw)
	}
	for _, op := range []string{"apply", "prepare", "start", "resume", "seek", "advance"} {
		status, body := post("nodes/node-a/audio/sessions/node-test/"+op, `{"revision":1}`)
		if status != http.StatusBadRequest || !strings.Contains(body, nodeAudioTestReservedReason) {
			t.Errorf("%s: status = %d, body = %s, want 400 for the reserved name", op, status, body)
		}
	}
	if status, body := post("audio/sessions/node-test/aligned-start", `{"nodeIds":["node-a"]}`); status != http.StatusBadRequest || !strings.Contains(body, nodeAudioTestReservedReason) {
		t.Errorf("aligned start: status = %d, body = %s, want 400 for the reserved name", status, body)
	}
	d := NewAudioActionDispatcher(f.deps(), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	_, problem, err := d.Dispatch(context.Background(), AudioDispatchInput{
		Action: "audio.session.apply", NodeID: "node-a", SessionID: nodeAudioTestSessionID, IdempotencyKey: "k", Revision: 1,
	})
	if err != nil || problem == nil || problem.Detail != nodeAudioTestReservedReason {
		t.Errorf("macro dispatch: problem = %+v, err = %v, want the reserved name refused", problem, err)
	}
	if f.pub.count() != 0 {
		t.Fatalf("sent %s, want nothing", f.actions())
	}
	if status, body := post("nodes/node-a/audio/sessions/node-test/stop", `{"revision":1}`); status != http.StatusOK {
		t.Errorf("stop: status = %d, body = %s, want it accepted", status, body)
	}
}
