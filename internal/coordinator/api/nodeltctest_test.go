package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

type nodeLTCTestFixture struct{ *nodeAudioTestFixture }

func ltcNodeView(caps ...capability.ID) inventory.NodeView {
	view := inventory.NodeView{NodeID: "node-a", Liveness: inventory.LivenessOnline, Hello: &store.HelloRecord{}}
	for _, id := range caps {
		view.Hello.Capabilities = append(view.Hello.Capabilities, capability.Capability{ID: id, Version: 1})
	}
	return view
}

func ltcTestResult(outcome, value, reason string) mqttproto.ResultPayload {
	return mqttproto.ResultPayload{Outcome: outcome, Reason: reason, Evidence: &mqttproto.ResultEvidence{
		Signal: "node.audio.ltc.generator.state",
		Value:  map[string]any{"outcome": value, "reason": reason, "timeLimitSeconds": 600},
	}}
}

func newNodeLTCTestFixtureAt(t *testing.T, now func() time.Time, change func(*Dependencies)) nodeLTCTestFixture {
	t.Helper()
	f := newNodeLTCTestFixtureWithoutRole(t, now, change)
	putAudioNodeForTest(t, f.st, "node-a")
	return f
}

func newNodeLTCTestFixtureWithoutRole(t *testing.T, now func() time.Time, change func(*Dependencies)) nodeLTCTestFixture {
	t.Helper()
	f := nodeLTCTestFixture{newNodeAudioTestFixtureAt(t, now, func(d *Dependencies) {
		d.NightSessions = d.AssetManifests
		if change != nil {
			change(d)
		}
	})}
	f.pub.resultsByAction["audio.ltc_test.start"] = ltcTestResult(mqttproto.OutcomeConfirmed, "started", "")
	f.pub.resultsByAction["audio.ltc_test.stop"] = ltcTestResult(mqttproto.OutcomeConfirmed, "stopped", "")
	f.nodes.setViews([]inventory.NodeView{ltcNodeView(capability.AudioLTCTest)})
	return f
}

func newNodeLTCTestFixture(t *testing.T, change func(*Dependencies)) nodeLTCTestFixture {
	t.Helper()
	return newNodeLTCTestFixtureAt(t, fixedClock(testNow), change)
}

func (f nodeLTCTestFixture) ltc(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, method, "/api/v1/nodes/node-a/audio/ltc-test"+path, body, f.token))
	return resp.StatusCode, string(raw)
}

func (f nodeLTCTestFixture) send(t *testing.T, op, body string) v1.NodeLTCTestCommandResult {
	t.Helper()
	status, raw := f.ltc(t, http.MethodPost, "/"+op, body)
	if status != http.StatusOK {
		t.Fatalf("%s: status = %d, want 200; body: %s", op, status, raw)
	}
	var resp v1.NodeLTCTestCommandResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Command
}

func (f nodeLTCTestFixture) sent() string {
	return strings.ReplaceAll(f.actions(), "audio.ltc_test.", "")
}

func TestNodeLTCTestStartSendsTimeAndRate(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	got := f.send(t, "start", `{"startTimecode":"05:00:00:24","frameRate":"25"}`)
	if got.Outcome != "started" || got.StartTimecode != "05:00:00:24" || got.FrameRate != "25" || got.TimeLimitSeconds != 600 {
		t.Errorf("start = %+v, want started with the time, rate and limit", got)
	}
	f.send(t, "start", "")
	sent := f.pub.dispatchedSnapshot()
	if p := sent[0].Params; len(p) != 2 || p["startTimecode"] != "05:00:00:24" || p["frameRate"] != "25" || sent[0].Deadline == nil {
		t.Errorf("command = %+v, want the two params and a deadline", sent[0])
	}
	if p := sent[1].Params; p["startTimecode"] != "00:00:00:00" || p["frameRate"] != "30" {
		t.Errorf("default params = %v, want the audio settings", p)
	}
	if got := f.send(t, "stop", ""); got.Outcome != "stopped" || got.TimeLimitSeconds != 0 {
		t.Errorf("stop = %+v, want stopped", got)
	}
	entries, err := f.svc.ListAudit(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Action] = true
	}
	if !seen["audio.ltc_test.start"] || !seen["audio.ltc_test.stop"] {
		t.Errorf("audit actions = %v, want both timecode test actions", seen)
	}
}

func TestNodeLTCTestRefusesABadRequest(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	for body, want := range map[string]string{
		`{"startTimecode":"1:00"}`:                         "not a valid timecode",
		`{"startTimecode":""}`:                             "not a valid timecode",
		`{"frameRate":"60"}`:                               "not supported",
		`{"startTimecode":"00:00:00:25","frameRate":"25"}`: "too high for frame rate 25",
		`{"rate":"25"}`:                                    "not a timecode test",
		`{} {}`:                                            "not a timecode test",
		`{`:                                                "not a timecode test",
	} {
		if status, raw := f.ltc(t, http.MethodPost, "/start", body); status != http.StatusBadRequest || !strings.Contains(raw, want) {
			t.Errorf("%s: status = %d, body = %s, want 400 with %q", body, status, raw, want)
		}
	}
	if f.pub.count() != 0 {
		t.Errorf("sent %s, want nothing", f.sent())
	}
}

func TestNodeLTCTestClosedStates(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Dependencies)
		setup  func(*testing.T, nodeLTCTestFixture)
		want   string
		noStop bool
		// ownRole is set when setup declares the node's role itself.
		ownRole bool
	}{
		{name: "show mode", setup: func(t *testing.T, f nodeLTCTestFixture) { putShowModeForTest(t, f.st, config.ShowModeShow) }, want: nodeLTCTestShowModeReason},
		{name: "mode unreadable", change: func(d *Dependencies) {
			d.Config = &showModeUnreadableStore{Store: d.AssetManifests}
		}, setup: func(*testing.T, nodeLTCTestFixture) {}, want: nodeLTCTestModeUnreadableReason},
		{name: "night unreadable", setup: func(t *testing.T, f nodeLTCTestFixture) {
			f.execSQL(t, `ALTER TABLE night_sessions RENAME TO night_sessions_gone`)
		}, want: nodeLTCTestNightUnreadableReason},
		{name: "weather unreadable", change: func(d *Dependencies) {
			d.WeatherDelay = &failingWeatherDelayStore{Store: d.AssetManifests, failRead: true}
		}, setup: func(*testing.T, nodeLTCTestFixture) {}, want: nodeLTCTestWeatherUnreadable},
		{name: "no timecode channel", setup: func(t *testing.T, f nodeLTCTestFixture) {
			raw, err := config.EncodeAudioNodePayload(config.AudioNodePayload{
				ProgramRoute: "usb-interface", ProgramChannels: []int{1, 2}, Role: config.AudioNodeRoleProgramLTC,
			})
			if err != nil {
				t.Fatal(err)
			}
			putConfigForTest(t, f.st, config.AudioNodeConfigKind, "node-a", raw)
		}, want: pkgaudio.LTCTestNoOutputReason, ownRole: true},
		{name: "night open", setup: func(t *testing.T, f nodeLTCTestFixture) { f.openNight(t) }, want: nodeLTCTestNightOpenReason},
		{name: "weather delay", setup: func(t *testing.T, f nodeLTCTestFixture) { setWeatherDelayActive(t, f.st) }, want: nodeLTCTestWeatherReason},
		{name: "offline", setup: func(_ *testing.T, f nodeLTCTestFixture) {
			view := ltcNodeView(capability.AudioLTCTest)
			view.Liveness = inventory.LivenessOffline
			f.nodes.setViews([]inventory.NodeView{view})
		}, want: "Node node-a is not online."},
		{name: "timecode test not offered", setup: func(_ *testing.T, f nodeLTCTestFixture) {
			f.nodes.setViews([]inventory.NodeView{ltcNodeView("cue.testtriggers")})
		}, want: "Node node-a does not offer timecode tests. Check that its audio settings have reached it", noStop: true},
		{name: "show holds timecode", setup: func(_ *testing.T, f nodeLTCTestFixture) {
			f.audio.setObservations("node-a", []observation.Observation{ltcClaim("held", testNow)})
		}, want: "Audio session show-1 is sending timecode on node node-a."},
		{name: "another node sends timecode", setup: func(t *testing.T, f nodeLTCTestFixture) {
			putAudioNodeNoLTCForTest(t, f.st, "node-a")
			putAudioNodeForTest(t, f.st, "node-b")
		}, want: "Run the test on node node-b.", ownRole: true},
		{name: "no node sends timecode", setup: func(t *testing.T, f nodeLTCTestFixture) {
			putAudioNodeNoLTCForTest(t, f.st, "node-a")
		}, want: nodeLTCTestNoNodeReason, ownRole: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newNodeLTCTestFixtureWithoutRole(t, fixedClock(testNow), tc.change)
			if !tc.ownRole {
				putAudioNodeForTest(t, f.st, "node-a")
			}
			tc.setup(t, f)
			_, raw := f.ltc(t, http.MethodGet, "", "")
			var got v1.NodeLTCTestResponse
			if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Allowed || !strings.Contains(got.NotAllowedReason, tc.want) || got.TimeLimitSeconds != 600 {
				t.Errorf("get = %s (err %v), want not allowed with %q", raw, err, tc.want)
			}
			if status, raw := f.ltc(t, http.MethodPost, "/start", ""); status != http.StatusConflict || !strings.Contains(raw, tc.want) {
				t.Errorf("start: status = %d, body = %s, want 409 with %q", status, raw, tc.want)
			}
			if f.pub.count() != 0 {
				t.Errorf("a refused start reached the node: %s", f.sent())
			}
			if tc.noStop {
				if status, raw := f.ltc(t, http.MethodPost, "/stop", ""); status != http.StatusConflict || !strings.Contains(raw, tc.want) || f.pub.count() != 0 {
					t.Errorf("stop: status = %d, sent %q, body = %s, want 409 and nothing sent", status, f.sent(), raw)
				}
			} else if got := f.send(t, "stop", ""); got.Outcome != "stopped" {
				t.Errorf("stop = %+v, want it sent", got)
			}
		})
	}
}

// showModeUnreadableStore fails only the show mode's own read.
type showModeUnreadableStore struct{ *store.Store }

func (s *showModeUnreadableStore) GetConfigObject(ctx context.Context, kind, id string) (store.ConfigObjectRecord, error) {
	if kind == config.ShowModeConfigKind {
		return store.ConfigObjectRecord{}, errors.New("disk")
	}
	return s.Store.GetConfigObject(ctx, kind, id)
}

func ltcClaim(value string, at time.Time) observation.Observation {
	return observation.Observation{
		Resource: observation.ResourceRef{Kind: observation.ResourceAudioSession, ID: "show-1"},
		Signal:   audioSessionLTCClaimStateSignalID, Value: value,
		ObservedAt: &at, CollectedAt: at, ValidFor: 45 * time.Second,
	}
}

func TestNodeLTCTestIgnoresAClaimNoLongerHeld(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	f.audio.setObservations("node-a", []observation.Observation{ltcClaim("none", testNow)})
	if got := f.send(t, "start", ""); got.Outcome != "started" {
		t.Errorf("start = %+v, want started", got)
	}
}

func TestNodeLTCTestSuccessNeedsTheNodesReply(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	f.pub.resultsByAction["audio.ltc_test.start"] = ltcTestResult(mqttproto.OutcomeUnconfirmed, "refused", "This node has no timecode output.")
	if got := f.send(t, "start", ""); got.Outcome != "refused" || got.Reason != "This node has no timecode output." {
		t.Errorf("start = %+v, want the node's own refusal", got)
	}
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	if got := f.send(t, "start", ""); got.Outcome != "unconfirmable" || !strings.Contains(got.Reason, "may be running. Stop the test, or it ends by itself within 10 minutes.") {
		t.Errorf("unanswered start = %+v, want unconfirmable and what to do", got)
	}
	if got := f.send(t, "stop", ""); got.Outcome != "unconfirmable" || got.Reason == "" {
		t.Errorf("unanswered stop = %+v, want unconfirmable with a reason", got)
	}
}

func TestNodeLTCTestStopsWhenTestsCloseDuringStart(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	f.pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.ltc_test.start": func() { f.openNight(t) }}
	status, raw := f.ltc(t, http.MethodPost, "/start", "")
	if status != http.StatusConflict || !strings.Contains(raw, "A night session is open") || f.sent() != "start,stop" {
		t.Errorf("status = %d, sent %s, body = %s, want 409 after a stop", status, f.sent(), raw)
	}
}

func TestNodeLTCTestStopsWhenShowModeTurnsOn(t *testing.T) {
	now := testNow
	f := newNodeLTCTestFixtureAt(t, func() time.Time { return now }, nil)
	f.saveShowMode(t, config.ShowModeShow)
	if f.pub.count() != 0 {
		t.Fatalf("sent %s to a node with no test", f.sent())
	}
	f.saveShowMode(t, config.ShowModeProgram)
	f.send(t, "start", "")
	f.saveShowMode(t, config.ShowModeShow)
	if got := f.sent(); got != "start,stop" {
		t.Fatalf("commands = %s, want the test stopped", got)
	}
	f.hello(t)
	if got := f.sent(); got != "start,stop,stop" {
		t.Errorf("commands = %s, want a returning node stopped again", got)
	}
	now = now.Add(nodeLTCTestOverAfter)
	f.hello(t)
	if got := f.sent(); got != "start,stop,stop" {
		t.Errorf("commands = %s, want none once the time limit has passed", got)
	}
}

// The stop goes unconfirmed at once and its warning cannot be saved until the
// night is open, so a night that waited for either would take seconds here.
// Not parallel: it holds the shared state lock and shortens the retry delay.
func TestNodeLTCTestStopsWhenANightOpens(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	deps, obs := nightControlTestDeps(svc, st)
	setHealthyFPPReachable(obs, testNow)
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	pub := &fakeAudioPublisher{resultsByAction: nodeTestResults()}
	pub.resultsByAction["audio.ltc_test.start"] = ltcTestResult(mqttproto.OutcomeConfirmed, "started", "")
	pub.resultsByAction["audio.ltc_test.stop"] = ltcTestResult(mqttproto.OutcomeUnconfirmed, "unconfirmable", "Test timecode may still be running on this node.")
	nodes := &fakeNodeLister{}
	nodes.setViews([]inventory.NodeView{ltcNodeView(capability.AudioLTCTest)})
	deps.AudioPublisher, deps.AudioSessions, deps.Audio, deps.Nodes = pub, st, &fakeNodeAudioLister{}, nodes
	deps.WeatherDelay, deps.AssetManifests = st, st
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger(), NightReadinessMaxAge: time.Hour})
	mustPutShow(t, api, admin, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutShowAction(t, api, admin, "lighting-fade-out", validShowActionFPPBody)
	mustCreateNightSessionAsset(t, st, "halloween-2026", "resting-loop", "player-01")
	mustPutNightSession(t, api, admin, "halloween-main", validNightSessionBody)
	mustActivateNightSession(t, api, admin, "halloween-main")
	putAudioNodeForTest(t, st, "node-a")

	resp, body := doRawRequest(t, api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/ltc-test/start", "", admin))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"outcome":"started"`) {
		t.Fatalf("start: status = %d; body: %s", resp.StatusCode, body)
	}
	f := nodeLTCTestFixture{&nodeAudioTestFixture{audioDispatchTestSetup: &audioDispatchTestSetup{st: st}}}
	nodeLTCTestStateLock <- struct{}{}
	begun := time.Now()
	got := mustNightCommand(t, api, admin, "prepare-site")
	took, early := time.Since(begun), f.ltcEvents(t)
	<-nodeLTCTestStateLock
	if got.Command.Outcome != "applied" || took >= nodeAudioTestStateTimeout || len(early) != 0 {
		t.Fatalf("prepare-site outcome = %q after %s with events %v, want applied without waiting for the warning", got.Command.Outcome, took, early)
	}
	api.h.nodeAudioTestStops.Wait()
	stops := 0
	for _, d := range pub.dispatchedSnapshot() {
		if d.Action == "audio.ltc_test.stop" && d.NodeID == "node-a" {
			stops++
		}
	}
	if stops != nodeAudioTestStopAttempts {
		t.Errorf("stops after the night opened = %d, want %d", stops, nodeAudioTestStopAttempts)
	}
	if got := f.ltcEvents(t); len(got) != 1 || got[0] != ltcStopUnconfirmedEvent {
		t.Errorf("events = %v, want one warning", got)
	}
}

const (
	ltcStopUnconfirmedEvent = "warning audio.ltc_test.stop_unconfirmed"
	ltcStoppedEvent         = "informational audio.ltc_test.stopped"
)

func (f nodeLTCTestFixture) wantLTCEvents(t *testing.T, step string, want ...string) {
	t.Helper()
	if got := f.ltcEvents(t); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s: events = %v, want %v", step, got, want)
	}
}

// loseAutomaticStop starts a test, then turns show mode on with the node silent.
func (f nodeLTCTestFixture) loseAutomaticStop(t *testing.T) {
	t.Helper()
	f.pub.awaitErr = nil
	f.send(t, "start", "")
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	f.saveShowMode(t, config.ShowModeShow)
}

func (f nodeLTCTestFixture) execSQL(t *testing.T, stmt string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(f.storeDir, "showmesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec(stmt); err != nil {
		t.Fatal(err)
	}
}

// Not parallel: these shorten the shared retry delay.
func TestNodeLTCTestWarnsAgainForANewerTest(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	now := testNow
	f := newNodeLTCTestFixtureAt(t, func() time.Time { return now }, nil)
	f.loseAutomaticStop(t)
	f.wantLTCEvents(t, "first test", ltcStopUnconfirmedEvent)
	now = now.Add(24 * time.Hour)
	f.saveShowMode(t, config.ShowModeProgram)
	f.loseAutomaticStop(t)
	f.wantLTCEvents(t, "next day's test", ltcStopUnconfirmedEvent, ltcStopUnconfirmedEvent)
}

func TestNodeLTCTestWarningEndsOnAConfirmedSilence(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	f := newNodeLTCTestFixture(t, nil)
	f.loseAutomaticStop(t)
	f.pub.awaitErr = nil
	silence := func(key, outcome string) {
		t.Helper()
		f.pub.resultsByAction[audioNodeSilenceAction] = audioNodeSilenceAgentEvidence(outcome, []map[string]any{})
		resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/silence", `{"idempotencyKey":"`+key+`"}`, f.token))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("silence: status = %d; %s", resp.StatusCode, raw)
		}
		f.api.h.nodeAudioTestStops.Wait()
	}
	silence("one", mqttproto.OutcomeUnconfirmed)
	f.wantLTCEvents(t, "unconfirmed silence", ltcStopUnconfirmedEvent)
	silence("two", mqttproto.OutcomeConfirmed)
	f.wantLTCEvents(t, "confirmed silence", ltcStopUnconfirmedEvent, ltcStoppedEvent)
	silence("three", mqttproto.OutcomeConfirmed)
	f.wantLTCEvents(t, "another silence", ltcStopUnconfirmedEvent, ltcStoppedEvent)
}

// Whichever of the two writes fails, neither is kept, so the next unconfirmed
// stop still warns, and only once.
func TestNodeLTCTestWarningSurvivesAFailedWrite(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	for name, on := range map[string]string{
		"event": "INSERT ON events WHEN NEW.category LIKE 'audio.ltc_test.%'",
		"state": "UPDATE ON audio_sessions WHEN NEW.desired_json LIKE '%stopUnconfirmedSince%'",
	} {
		t.Run(name, func(t *testing.T) {
			f := newNodeLTCTestFixture(t, nil)
			f.execSQL(t, "CREATE TRIGGER fail_note BEFORE "+on+" BEGIN SELECT RAISE(ABORT, 'injected'); END")
			f.loseAutomaticStop(t)
			f.wantLTCEvents(t, "while the write fails")
			f.execSQL(t, "DROP TRIGGER fail_note")
			f.hello(t)
			f.wantLTCEvents(t, "after it works again", ltcStopUnconfirmedEvent)
		})
	}
}

func (f nodeLTCTestFixture) ltcEvents(t *testing.T) (out []string) {
	t.Helper()
	events, _, err := f.st.ListEvents(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.HasPrefix(e.Category, "audio.ltc_test.") {
			if e.Resource.Kind != observation.ResourceNode || e.Resource.ID != "node-a" || !strings.Contains(e.Summary, "Node node-a ") {
				t.Errorf("event = %+v, want it to name node-a", e)
			}
			out = append(out, e.Severity+" "+e.Category)
		}
	}
	return out
}

// Not parallel: it shortens the shared retry delay.
func TestNodeLTCTestWarnsWhenAnAutomaticStopIsNotConfirmed(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	const unconfirmed, stopped = ltcStopUnconfirmedEvent, ltcStoppedEvent
	now := testNow
	f := newNodeLTCTestFixtureAt(t, func() time.Time { return now }, nil)
	want := func(step string, events ...string) { t.Helper(); f.wantLTCEvents(t, step, events...) }
	f.send(t, "start", "")
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	f.send(t, "stop", "")
	want("an operator's own unanswered stop")
	f.saveShowMode(t, config.ShowModeShow)
	if got := f.sent(); got != "start,stop,stop,stop,stop" {
		t.Errorf("commands = %s, want %d automatic stops", got, nodeAudioTestStopAttempts)
	}
	want("unanswered automatic stops", unconfirmed)

	now = now.Add(nodeLTCTestOverAfter)
	f.pub.awaitErr = nil
	f.hello(t)
	want("the node returned and confirmed", unconfirmed, stopped)
	f.hello(t)
	want("the node returned again", unconfirmed, stopped)
}

type unreadableAudioSessions struct{ *store.Store }

func (unreadableAudioSessions) GetAudioSession(context.Context, string, string) (store.AudioSessionRecord, error) {
	return store.AudioSessionRecord{}, errors.New("disk")
}

func TestNodeLTCTestAutomaticStopSkipsAgentsThatCannotRunOne(t *testing.T) {
	f := newNodeLTCTestFixture(t, func(d *Dependencies) { d.AudioSessions = unreadableAudioSessions{d.AssetManifests} })
	for want, view := range map[bool]inventory.NodeView{
		true:  ltcNodeView(capability.AudioLTCTest),
		false: ltcNodeView("cue.testtriggers"),
	} {
		if got := f.api.h.nodeLTCTestMayBeRunning(context.Background(), view); got != want {
			t.Errorf("capabilities %v: may be running = %v, want %v", view.Hello.Capabilities, got, want)
		}
	}
	if f.api.h.nodeLTCTestMayBeRunning(context.Background(), inventory.NodeView{NodeID: "node-a"}) {
		t.Error("a node that never said what it can do was assumed to run a test")
	}
}

func ltcTestRunning(running bool, at time.Time) observation.Observation {
	return observation.Observation{
		Resource: observation.ResourceRef{Kind: observation.ResourceNode, ID: "node-a"},
		Signal:   nodeLTCTestRunningSignalID, Value: running,
		ObservedAt: &at, CollectedAt: at, ValidFor: 45 * time.Second,
	}
}

func TestNodeLTCTestReportsWhetherOneIsRunning(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	for want, obs := range map[string][]observation.Observation{
		`"testRunning":true`:  {ltcTestRunning(true, testNow)},
		`"testRunning":false`: {ltcTestRunning(false, testNow)},
		`"testRunning":null`:  {ltcTestRunning(true, testNow.Add(-time.Hour))},
	} {
		f.audio.setObservations("node-a", obs)
		if _, body := f.ltc(t, http.MethodGet, "", ""); !strings.Contains(body, want) {
			t.Errorf("body = %s, want %s", body, want)
		}
	}
	f.audio.setObservations("node-a", nil)
	if _, body := f.ltc(t, http.MethodGet, "", ""); !strings.Contains(body, `"testRunning":null`) {
		t.Errorf("body = %s, want testRunning null with no report", body)
	}
}

func TestNodeLTCTestShowsTheNodesWeatherDelayRefusal(t *testing.T) {
	const reason = "A weather delay is active. Resume the show to test timecode."
	f := newNodeLTCTestFixture(t, nil)
	f.pub.resultsByAction["audio.ltc_test.start"] = ltcTestResult(mqttproto.OutcomeUnconfirmed, "refused", reason)
	if got := f.send(t, "start", ""); got.Outcome != "refused" || got.Reason != reason {
		t.Errorf("start = %+v, want the node's weather delay refusal", got)
	}
}

func TestNodeLTCTestRequiresAudioCommand(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	f.token = mustIssueToken(t, f.svc, mustCreatePrincipal(t, f.svc, "viewer-1", identity.RoleViewer).ID)
	for path, method := range map[string]string{"": http.MethodGet, "/start": http.MethodPost, "/stop": http.MethodPost} {
		if status, body := f.ltc(t, method, path, ""); status != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403; %s", method, path, status, body)
		}
	}
}

func TestOpenAPINodeLTCTestMatchesRealResponses(t *testing.T) {
	c := newOpenAPICompiler(t)
	if got := requestBodySchemaRef(t, "post", "/nodes/{nodeId}/audio/ltc-test/start"); got != "NodeLtcTestStartRequest" {
		t.Errorf("start request schema = %q", got)
	}
	f := newNodeLTCTestFixture(t, nil)
	check := func(method, path, schema string) {
		t.Helper()
		_, body := f.ltc(t, method, path, "")
		assertMatchesSchema(t, c, schema, []byte(body))
	}
	check(http.MethodGet, "", "NodeLtcTestResponse")
	check(http.MethodPost, "/start", "NodeLtcTestCommandResponse")
	check(http.MethodPost, "/stop", "NodeLtcTestCommandResponse")
	f.audio.setObservations("node-a", []observation.Observation{ltcTestRunning(true, testNow)})
	check(http.MethodGet, "", "NodeLtcTestResponse")
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	check(http.MethodPost, "/start", "NodeLtcTestCommandResponse")
	f.openNight(t)
	check(http.MethodGet, "", "NodeLtcTestResponse")
	check(http.MethodPost, "/start", "Problem")
}
