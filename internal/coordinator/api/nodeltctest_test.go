package api

import (
	"context"
	"encoding/json"
	"errors"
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
	f := nodeLTCTestFixture{newNodeAudioTestFixtureAt(t, now, change)}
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
		{name: "night open", setup: func(t *testing.T, f nodeLTCTestFixture) { f.openNight(t) }, want: nodeLTCTestNightOpenReason},
		{name: "weather delay", setup: func(t *testing.T, f nodeLTCTestFixture) { setWeatherDelayActive(t, f.st) }, want: nodeLTCTestWeatherReason},
		{name: "offline", setup: func(_ *testing.T, f nodeLTCTestFixture) {
			view := ltcNodeView(capability.AudioLTCTest)
			view.Liveness = inventory.LivenessOffline
			f.nodes.setViews([]inventory.NodeView{view})
		}, want: "Node node-a is not online."},
		{name: "old agent", setup: func(_ *testing.T, f nodeLTCTestFixture) {
			f.nodes.setViews([]inventory.NodeView{ltcNodeView("cue.testtriggers")})
		}, want: "Update ShowMesh on the node.", noStop: true},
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

func TestNodeLTCTestStopsWhenANightOpens(t *testing.T) {
	f := newNodeLTCTestFixture(t, nil)
	f.send(t, "start", "")
	f.openNight(t)
	f.api.h.stopNodeAudioTests(context.Background())
	f.api.h.nodeAudioTestStops.Wait()
	if got := f.sent(); got != "start,stop" {
		t.Errorf("commands = %s, want the test stopped", got)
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
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	check(http.MethodPost, "/start", "NodeLtcTestCommandResponse")
	f.openNight(t)
	check(http.MethodGet, "", "NodeLtcTestResponse")
	check(http.MethodPost, "/start", "Problem")
}
