package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/enrollment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fppreconcile"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	ltcAudioNode     = `{"programRoute":"hw:0,0","ltcRoute":"hw:0,0","programChannels":[1,2],"ltcChannel":3,"role":"program+ltc"}`
	programAudioNode = `{"programRoute":"hw:0,0","programChannels":[1,2],"role":"program"}`
	barnNodePath     = "/api/v1/nodes/barn/declaration"
	barnAudioPath    = "/api/v1/config/audio.node/barn"
	bedTail          = `,"repeat":"playlist","resume":"resume","itemTransition":"sequential","maxGainDb":-6`
	nightHead        = `{"show":"halloween","label":"Main night","showPlaylist":{"fppInstanceId":"player","playlist":"show"},` +
		`"enterShow":{"cues":[],"blackoutHoldMs":0},"enterResting":{"cues":[],"blackoutAfterShowMs":0},"announcementDefaultPolicy":"duck","resting":{"fppInstanceId":"player","playlist":"rest","endOfNightPlaylist":"end","endOfNightRepeat":false,`
)

func timeline(target string) string {
	return `"timelineAsset":{"show":"halloween","sequence":"rest","target":"` + target + `"}`
}

func nightPayload(timelineTarget, bed string) string {
	return nightHead + timeline(timelineTarget) + `,"backgroundAudio":` + bed + `}}`
}

func surfacePayload(node string) string {
	return `{"show":"halloween","name":"Garage","node":"` + node + `","channelRange":{"startChannel":1,"channelCount":12},` +
		`"geometry":{"width":2,"height":2,"pixelFormat":"rgb8"},"output":{"transport":"hdmi","hdmi":{"display":""}}}`
}

type nodeDeleteTest struct {
	t     *testing.T
	api   *API
	st    *store.Store
	dir   string
	token string
	fpp   *fakeFPPLister
	audio *fakeNodeAudioLister
	// render is what the nodes report about their surfaces, by node id.
	render nodeRenderByID
}

type nodeRenderByID map[string][]observation.Observation

func (r nodeRenderByID) NodeRenderObservations(id string) []observation.Observation { return r[id] }

// pluginPlaying stores a player report that a playlist entry is playing.
func (f nodeDeleteTest) pluginPlaying(at time.Time) {
	f.t.Helper()
	if err := f.st.PutFPPPlaylistEntryObservation(context.Background(), store.FPPPlaylistEntryObservationRecord{
		InstanceUUID: "uuid-1", SchemaVersion: 1, Sequence: 1, ObservationJSON: `{}`, PlaylistName: "show", Action: "playing", ObservedAt: at, ReceivedAt: at,
	}); err != nil {
		f.t.Fatal(err)
	}
}

// newNodeDeleteTest declares barn, shed and yard. barn is the program+LTC
// node, shed plays audio too, yard does not.
func newNodeDeleteTest(t *testing.T) nodeDeleteTest {
	t.Helper()
	svc, st, dir := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	deps := configTestDeps(svc, st)
	fpp := &fakeFPPLister{views: []FPPInstanceView{{InstanceID: "player", Endpoint: "http://10.0.1.20"}}}
	audio, nodes := &fakeNodeAudioLister{}, &fakeNodeLister{}
	nodes.setViews([]inventory.NodeView{{NodeID: "barn"}, {NodeID: "shed"}, {NodeID: "yard"}})
	deps.FPP, deps.Audio, deps.Nodes, deps.FPPObservations = fpp, audio, nodes, st
	render := nodeRenderByID{}
	deps.Render = render
	deps.NodeEnrollment = enrollment.NewService(st, svc, nil, enrollment.Config{})
	deps.Discovery, deps.Assets, deps.NightSessions, deps.WeatherDelay = st, st, st, st
	f := nodeDeleteTest{t: t, st: st, dir: dir, token: token, fpp: fpp, audio: audio, render: render, api: New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})}
	for _, id := range []string{"barn", "shed", "yard"} {
		if _, err := st.DeclareNode(context.Background(), store.NodeDeclarationRecord{NodeID: id, DeclaredAt: testNow}); err != nil {
			t.Fatal(err)
		}
	}
	f.put(config.AudioNodeConfigKind, "barn", ltcAudioNode)
	f.put(config.AudioNodeConfigKind, "shed", programAudioNode)
	f.put(config.ShowConfigKind, "halloween", `{"name":"Halloween","notes":"n","audioNodes":["barn","shed"]}`)
	return f
}

func (f nodeDeleteTest) put(kind, id, payload string) {
	f.t.Helper()
	next := int64(1)
	if obj, err := f.st.GetConfigObject(context.Background(), kind, id); err == nil {
		next = obj.CurrentRevision + 1
	}
	putStoredRevision(f.t, f.st, kind, id, next, payload)
}

func (f nodeDeleteTest) upload(sequence, node, mediaType string) {
	f.t.Helper()
	id := sequence + "-" + node + "-" + mediaType
	if _, _, err := f.st.CreateAsset(context.Background(), store.AssetRecord{
		ID: id, ShowID: "halloween", SequenceID: sequence, TargetKind: store.AssetTargetKindNode, TargetID: node,
		MediaType: mediaType, ContentHash: "sha256:" + id, RuntimeFilename: id, SizeBytes: 1, Backend: "volume", StorageKey: id, CreatedAt: testNow,
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f nodeDeleteTest) request(method, path, body string) (int, []byte) {
	f.t.Helper()
	resp, out := doRawRequest(f.t, f.api.Handler, newJSONRequest(f.t, method, path, body, map[string]string{"Authorization": "Bearer " + f.token}))
	return resp.StatusCode, out
}

func (f nodeDeleteTest) preview(path string) v1.NodeDeletePreviewResponse {
	f.t.Helper()
	status, body := f.request(http.MethodGet, path+"/delete-preview", "")
	if status != http.StatusOK {
		f.t.Fatalf("preview status = %d; body: %s", status, body)
	}
	assertMatchesSchema(f.t, newOpenAPICompiler(f.t), "NodeDeletePreviewResponse", body)
	var out v1.NodeDeletePreviewResponse
	if err := json.Unmarshal(body, &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f nodeDeleteTest) delete(path string) {
	f.t.Helper()
	if status, body := f.request(http.MethodDelete, path, `{"confirm":true}`); status != http.StatusNoContent {
		f.t.Fatalf("delete status = %d, want 204; body: %s", status, body)
	}
}

// current returns the live payload of an object, or "" when it is deleted.
func (f nodeDeleteTest) current(kind, id string) string {
	f.t.Helper()
	obj, err := f.st.GetConfigObject(context.Background(), kind, id)
	if err != nil {
		return ""
	}
	rev, err := f.st.GetConfigRevision(context.Background(), kind, id, obj.CurrentRevision)
	if err != nil {
		f.t.Fatal(err)
	}
	return rev.PayloadJSON
}

func (f nodeDeleteTest) wantPayload(kind, id, want string) {
	f.t.Helper()
	var gotValue, wantValue any
	got := f.current(kind, id)
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		f.t.Fatalf("%s/%s = %q: %v", kind, id, got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		f.t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		f.t.Errorf("%s/%s =\n  %s\nwant\n  %s", kind, id, got, want)
	}
}

// savesAgain puts an object's stored payload back through its own save.
func (f nodeDeleteTest) savesAgain(kind, id string) {
	f.t.Helper()
	path := "/api/v1/config/" + kind
	if kind != config.ShowWeatherDelayConfigKind {
		path += "/" + id
	}
	if status, body := f.request(http.MethodPut, path, f.current(kind, id)); status != http.StatusOK {
		f.t.Errorf("saving %s/%s again = %d: %s", kind, id, status, body)
	}
}

func previewObject(t *testing.T, p v1.NodeDeletePreviewResponse, kind, id string) v1.NodeDeleteObject {
	t.Helper()
	for _, o := range p.Objects {
		if o.Kind == kind && o.ID == id {
			return o
		}
	}
	t.Fatalf("preview lists no %s %s: %+v", kind, id, p.Objects)
	return v1.NodeDeleteObject{}
}

func cuePayload(outputs string) string {
	return `{"show":"halloween","name":"Opening","outputs":{"render":{"sequence":"s1"},` + outputs + `}}`
}

func actionPayload(target string) string {
	return `{"show":"halloween","label":"Stop music","safetyClass":"none","target":{"integration":"audio",` + target +
		`"audioSessionId":"music","audioAction":"audio.session.pause"}}`
}

func weatherPayload(alert, render string) string {
	return `{"alert":{"delayAssetId":"","cancelNightAssetId":"","repeatCount":3,"nodeIds":` + alert + `},` +
		`"powerGroups":[{"id":"yard-power","label":"Yard","fppInstanceIds":["player"],"resolumeInstanceIds":[],"renderNodeIds":` + render + `,"heartbeat":{"enabled":false,"intervalSeconds":30}}],` +
		`"triggers":{"answerWindowSeconds":300,"cancelAnswerWindowSeconds":300,"restartMinutes":30,"dismissQuietMinutes":30,"nws":{"enabled":false,"latitude":0,"longitude":0,"contact":"","pollSeconds":60,"eventTypes":["Tornado Warning"]}},"notify":{"webhookUrl":""}}`
}

func TestDeleteNodeRemovesItFromEveryKind(t *testing.T) {
	playlist := func(items string) string {
		return `{"label":"Bed","show":"halloween","items":[` + items + `],"repeat":"playlist","resume":"resume","itemTransition":"sequential","maxGainDb":-6}`
	}
	for _, tc := range []struct {
		name, kind, id, before, after string
		show                          string
		says                          string
		// audioKeeps is true when an audio-only delete leaves it alone.
		audioKeeps bool
	}{
		{name: "show", kind: config.ShowConfigKind, id: "halloween",
			before: `{"name":"Halloween","notes":"n","fppInstances":["player"],"audioNodes":["barn","shed"]}`,
			after:  `{"name":"Halloween","notes":"n","fppInstances":["player"],"audioNodes":["shed"]}`,
			says:   "Audio that names no node plays on shed."},
		{name: "cue targets", kind: config.ShowCueConfigKind, id: "c1",
			before: cuePayload(`"audio":{"asset":"a1","startOffsetMillis":5,"targets":["barn","shed"]},"ltc":{"startOffsetMillis":7,"target":"barn"}`),
			after:  cuePayload(`"audio":{"asset":"a1","startOffsetMillis":5,"targets":["shed"]},"ltc":{"startOffsetMillis":7}`),
			says:   "The timecode has no node to play on."},
		{name: "cue announcement", kind: config.ShowCueConfigKind, id: "c1",
			before: cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0},"announcement":{"policy":"duck","duckGainDb":-9,"fadeMillis":200,"targets":["barn"]}`),
			after:  cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0},"announcement":{"policy":"duck","duckGainDb":-9,"fadeMillis":200}`),
			says:   "The announcement plays on shed."},
		{name: "cue announcement exclude", kind: config.ShowCueConfigKind, id: "c1",
			before: cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0},"announcement":{"policy":"duck","duckGainDb":-9,"fadeMillis":200,"excludeNodes":["barn"]}`),
			after:  cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0},"announcement":{"policy":"duck","duckGainDb":-9,"fadeMillis":200}`),
			says:   "The announcement plays on shed."},
		{name: "cue exclude", kind: config.ShowCueConfigKind, id: "c1",
			before: cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0,"excludeNodes":["barn"]}`),
			after:  cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0}`),
			says:   "The audio plays on shed."},
		{name: "cue that leaves out the only node left", kind: config.ShowCueConfigKind, id: "c1",
			before: cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0,"excludeNodes":["shed"]}`),
			after:  cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0}`),
			says:   "The audio plays on shed."},
		{name: "action target", kind: config.ShowActionConfigKind, id: "a1",
			before: actionPayload(`"audioNodeId":["barn"],`), after: actionPayload(``), says: "The action plays on shed."},
		{name: "action exclude", kind: config.ShowActionConfigKind, id: "a1",
			before: actionPayload(`"excludeNodes":["barn"],`), after: actionPayload(``), says: "The action plays on shed."},
		{name: "media playlist", kind: config.MediaPlaylistConfigKind, id: "m1",
			before: playlist(`{"kind":"asset","show":"halloween","sequence":"s1","target":"barn"},{"kind":"asset","show":"halloween","sequence":"s1","target":"shed"}`),
			after:  playlist(`{"kind":"asset","show":"halloween","sequence":"s1"},{"kind":"asset","show":"halloween","sequence":"s1","target":"shed"}`),
			says:   "Each of those items uses any uploaded copy of its sequence's audio."},
		{name: "night with a node list", kind: config.NightSessionConfigKind, id: "n1",
			before: nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1","target":"barn"}]`+bedTail+`,"targets":["barn","shed"]}`),
			after:  nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`,"targets":["shed"]}`),
			says:   "Background audio plays on shed."},
		{name: "night exclude", kind: config.NightSessionConfigKind, id: "n1",
			before: nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`,"excludeNodes":["barn"]}`),
			after:  nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`}`),
			says:   "Background audio plays on shed."},
		{name: "night whose items each name a node", kind: config.NightSessionConfigKind, id: "n1", show: `{"name":"Halloween","notes":""}`,
			before: nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1","target":"barn"},{"itemId":"i2","show":"halloween","sequence":"s1","target":"shed"}]`+bedTail+`}`),
			after:  nightPayload("shed", `{"items":[{"itemId":"i2","show":"halloween","sequence":"s1","target":"shed"}]`+bedTail+`}`),
			says:   "Background audio plays on shed."},
		{name: "night that played only here", kind: config.NightSessionConfigKind, id: "n1", show: `{"name":"Halloween","notes":""}`,
			before: nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1","target":"barn"}]`+bedTail+`}`),
			after:  nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`,"targets":["shed"]}`),
			says:   "Background audio plays on shed."},
		{name: "night resting sequence file", kind: config.NightSessionConfigKind, id: "n1", audioKeeps: true,
			before: nightPayload("barn", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`}`),
			after:  nightPayload("shed", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`}`),
			says:   "The resting sequence uses the file uploaded for shed."},
		{name: "weather alert", kind: config.ShowWeatherDelayConfigKind, id: "default",
			before: weatherPayload(`["barn"]`, `["yard"]`), after: weatherPayload(`[]`, `["yard"]`), says: "The weather alert plays on shed."},
		{name: "weather power group", kind: config.ShowWeatherDelayConfigKind, id: "default", audioKeeps: true,
			before: weatherPayload(`["shed"]`, `["barn","yard"]`), after: weatherPayload(`["shed"]`, `["yard"]`), says: "Power group Yard has yard as render nodes."},
		{name: "surface", kind: config.ShowSurfaceConfigKind, id: "garage", audioKeeps: true,
			before: surfacePayload("barn"), says: "Nothing is drawn on it until you add it again on another node."},
		{name: "clock settings", kind: config.NodeClockConfigKind, id: "barn", audioKeeps: true,
			before: `{"provider":"external"}`, says: "The node is sent nothing new and keeps the settings it has now."},
		{name: "audio settings", kind: config.AudioNodeConfigKind, id: "barn",
			before: ltcAudioNode, says: "Audio that names no node plays on shed."},
	} {
		for _, path := range []string{barnNodePath, barnAudioPath} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				f := newNodeDeleteTest(t)
				for _, node := range []string{"barn", "shed"} {
					f.upload("s1", node, "audio")
					f.upload("rest", node, "fseq")
				}
				if tc.show != "" {
					f.put(config.ShowConfigKind, "halloween", tc.show)
				}
				f.put(tc.kind, tc.id, tc.before)
				before := f.current(tc.kind, tc.id)
				obj, err := f.st.GetConfigObject(context.Background(), tc.kind, tc.id)
				if err != nil {
					t.Fatal(err)
				}
				preview := f.preview(path)

				if tc.audioKeeps && path == barnAudioPath {
					f.delete(path)
					f.wantPayload(tc.kind, tc.id, tc.before)
					return
				}
				if got := previewObject(t, preview, tc.kind, tc.id); !slices.Contains(got.After, tc.says) || len(got.Loses) == 0 {
					t.Errorf("preview says %+v, want it to include %q", got, tc.says)
				}
				f.delete(path)
				if tc.after == "" {
					if got := f.current(tc.kind, tc.id); got != "" {
						t.Errorf("%s/%s is still %s", tc.kind, tc.id, got)
					}
				} else {
					f.wantPayload(tc.kind, tc.id, tc.after)
					f.savesAgain(tc.kind, tc.id)
				}
				old, err := f.st.GetConfigRevision(context.Background(), tc.kind, tc.id, obj.CurrentRevision)
				if err != nil || old.PayloadJSON != before {
					t.Errorf("the earlier revision = %q, %v; want it unchanged", old.PayloadJSON, err)
				}
			})
		}
	}
}

// fullNodeDeleteTest names barn in one object of every kind.
func fullNodeDeleteTest(t *testing.T) nodeDeleteTest {
	t.Helper()
	f := newNodeDeleteTest(t)
	for _, node := range []string{"barn", "shed"} {
		f.upload("s1", node, "audio")
		f.upload("rest", node, "fseq")
	}
	f.put(config.NodeClockConfigKind, "barn", `{"provider":"external"}`)
	f.put(config.ShowSurfaceConfigKind, "garage", surfacePayload("barn"))
	f.put(config.ShowSurfaceConfigKind, "porch", surfacePayload("yard"))
	f.put(config.ShowCueConfigKind, "c1", cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["barn"]}`))
	f.put(config.ShowActionConfigKind, "a1", actionPayload(`"audioNodeId":["barn"],`))
	f.put(config.MediaPlaylistConfigKind, "m1", `{"label":"Bed","show":"halloween","items":[{"kind":"asset","show":"halloween","sequence":"s1","target":"barn"}],"repeat":"playlist","resume":"resume","itemTransition":"sequential","maxGainDb":-6}`)
	f.put(config.NightSessionConfigKind, "n1", nightPayload("barn", `{"mediaPlaylist":"m1","targets":["barn"]}`))
	f.put(config.ShowWeatherDelayConfigKind, "default", weatherPayload(`["barn"]`, `["barn"]`))
	return f
}

var nodeDeleteKinds = []string{
	config.AudioNodeConfigKind, config.NodeClockConfigKind, config.ShowConfigKind, config.ShowSurfaceConfigKind, config.ShowCueConfigKind,
	config.ShowActionConfigKind, config.MediaPlaylistConfigKind, config.NightSessionConfigKind, config.ShowWeatherDelayConfigKind,
}

// snapshot maps every live object to its revision and payload.
func (f nodeDeleteTest) snapshot() map[string]string {
	f.t.Helper()
	out := map[string]string{}
	for _, kind := range nodeDeleteKinds {
		objs, err := f.st.ListConfigObjects(context.Background(), kind)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, o := range objs {
			out[kind+"/"+o.ID] = f.current(kind, o.ID)
		}
	}
	decls, err := f.st.ListNodeDeclarations(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	for _, d := range decls {
		out["node/"+d.NodeID] = d.Label
	}
	return out
}

func TestNodeDeletePreviewIsWhatTheDeleteDoes(t *testing.T) {
	for _, path := range []string{barnNodePath, barnAudioPath} {
		t.Run(path, func(t *testing.T) {
			f := fullNodeDeleteTest(t)
			before := f.snapshot()
			preview := f.preview(path)
			if !reflect.DeepEqual(f.snapshot(), before) {
				t.Fatal("the preview changed something")
			}
			status, body := f.request(http.MethodDelete, path, `{"confirm":true,"previewFingerprint":"`+preview.Fingerprint+`"}`)
			if status != http.StatusNoContent {
				t.Fatalf("status = %d; body: %s", status, body)
			}

			after := f.snapshot()
			did := map[string]string{}
			for key, payload := range before {
				if left, ok := after[key]; !ok {
					did[key] = v1.NodeDeleteOutcomeDeleted
				} else if left != payload {
					did[key] = v1.NodeDeleteOutcomeChanged
				}
				if path == barnNodePath && strings.Contains(after[key], `"barn"`) {
					t.Errorf("%s still names barn: %s", key, after[key])
				}
			}
			listed := map[string]string{}
			for _, o := range preview.Objects {
				listed[o.Kind+"/"+o.ID] = o.Outcome
			}
			if !reflect.DeepEqual(did, listed) {
				t.Errorf("the delete did %v\nthe preview listed %v", did, listed)
			}

			entries, err := f.st.ListAuditEntries(context.Background(), 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, e := range entries {
				if e.Action != "node.declaration.delete" && e.Action != "config.delete" {
					continue
				}
				found++
				var params struct {
					Objects []struct{ Kind, ID, Outcome string }
				}
				if err := json.Unmarshal([]byte(e.ParamsJSON), &params); err != nil {
					t.Fatal(err)
				}
				audited := map[string]string{}
				for _, o := range params.Objects {
					audited[o.Kind+"/"+o.ID] = o.Outcome
				}
				if !reflect.DeepEqual(audited, listed) {
					t.Errorf("the audit entry lists %v, want %v", audited, listed)
				}
			}
			if found != 1 {
				t.Errorf("found %d audit entries for the delete, want 1", found)
			}
		})
	}
}

func TestDeleteAudioNodeKeepsSurfacesClockAndDeclaration(t *testing.T) {
	f := fullNodeDeleteTest(t)
	f.delete(barnAudioPath)
	after := f.snapshot()
	for _, key := range []string{"show.surface/garage", "node.clock/barn", "node/barn"} {
		if _, ok := after[key]; !ok {
			t.Errorf("%s was deleted with the audio settings", key)
		}
	}
}

func TestDeleteNodeFailingOnItsLastWriteChangesNothing(t *testing.T) {
	for _, tc := range []struct{ name, trigger string }{
		{"weather delay write", `CREATE TRIGGER fail_last BEFORE INSERT ON config_revisions WHEN NEW.kind = 'show.weatherdelay' BEGIN SELECT RAISE(ABORT, 'injected'); END;`},
		{"audit entry", `CREATE TRIGGER fail_last BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT, 'injected'); END;`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fullNodeDeleteTest(t)
			before := f.snapshot()
			raw, err := sql.Open("sqlite", "file:"+filepath.Join(f.dir, "showmesh.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.ExecContext(context.Background(), tc.trigger); err != nil {
				t.Fatal(err)
			}
			_ = raw.Close()
			if status, body := f.request(http.MethodDelete, barnNodePath, `{"confirm":true}`); status < 500 {
				t.Fatalf("status = %d, want a server error; body: %s", status, body)
			}
			if after := f.snapshot(); !reflect.DeepEqual(after, before) {
				t.Errorf("a failed delete left\n%v\nwant\n%v", after, before)
			}
		})
	}
}

func TestDeleteNodePushesTheShowChangeToEveryOtherNode(t *testing.T) {
	for _, path := range []string{barnNodePath, barnAudioPath} {
		f := newNodeDeleteTest(t)
		pub := &fakeRenderPublisher{}
		nodes := &fakeNodeLister{}
		nodes.setViews([]inventory.NodeView{{NodeID: "barn"}, {NodeID: "shed"}, {NodeID: "yard"}})
		svc := identity.NewService(f.st, fixedClock(testNow), t.TempDir(), identity.WithLogger(testLogger()))
		deps := configTestDeps(svc, f.st)
		deps.Nodes, deps.Discovery, deps.RenderPublisher = nodes, f.st, pub
		f.api = New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})
		f.delete(path)
		waitForPublishCount(t, pub, "fppconnect.configure", 2)
		time.Sleep(50 * time.Millisecond)
		pub.mu.Lock()
		if len(pub.topics) != 2 {
			t.Errorf("published to %q, want only shed and yard", pub.topics)
		}
		for _, topic := range pub.topics {
			if strings.Contains(topic, "barn") {
				t.Errorf("the deleted node was sent something: %s", topic)
			}
		}
		pub.mu.Unlock()
	}
}

func TestDeleteNodeStatesAShowLeftWithNoAudioNode(t *testing.T) {
	f := newNodeDeleteTest(t)
	f.put(config.ShowConfigKind, "halloween", `{"name":"Halloween","notes":"","audioNodes":["barn"]}`)
	want := "This show is left with no audio node set. Audio that names no node plays on shed."
	if got := f.preview(barnNodePath).ShowsWithoutAudioNode; len(got) != 1 || got[0].ID != "halloween" || got[0].Summary != want {
		t.Errorf("shows without an audio node = %+v, want halloween with %q", got, want)
	}
	f.delete("/api/v1/nodes/shed/declaration")
	want = "This show is left with no audio node set. Audio that names no node has no node to play on."
	if got := f.preview(barnNodePath).ShowsWithoutAudioNode; len(got) != 1 || got[0].Summary != want {
		t.Errorf("shows without an audio node = %+v, want %q", got, want)
	}
}

func TestReadinessPassesAfterEveryAudioNodeIsDeleted(t *testing.T) {
	f := newNodeDeleteTest(t)
	f.put(config.ShowConfigKind, "halloween", `{"name":"Halloween","notes":"","audioNodes":["barn"]}`)
	f.put(config.ShowCueConfigKind, "c1", cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["barn"]}`))
	readiness := func() (fppreconcile.ReadinessCondition, string) {
		t.Helper()
		cond, reason, _, err := fppreconcile.AudioTargetReadiness(context.Background(), f.st, testLogger(), config.ShowPlaylistPayload{
			Show: "halloween", Name: "Main", Runner: "showmesh", Entries: []config.ShowPlaylistEntry{{ID: "e1", Cue: "c1"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return cond, reason
	}
	f.delete(barnNodePath)
	if cond, reason := readiness(); cond != "" {
		t.Errorf("with shed left, readiness = %s %q, want it to pass", cond, reason)
	}
	f.delete("/api/v1/nodes/shed/declaration")
	if cond, reason := readiness(); cond != "" {
		t.Errorf("with no audio node left, readiness = %s %q, want it to pass", cond, reason)
	}
}

func TestDeleteTheLastAudioNodeKeepsTheNightsItems(t *testing.T) {
	f := newNodeDeleteTest(t)
	f.upload("s1", "barn", "audio")
	f.upload("rest", "barn", "fseq")
	f.delete("/api/v1/nodes/shed/declaration")
	f.put(config.NightSessionConfigKind, "n1", nightPayload("barn", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1","target":"barn"}]`+bedTail+`}`))
	got := previewObject(t, f.preview(barnNodePath), config.NightSessionConfigKind, "n1")
	for _, want := range []string{
		"Background audio has no node to play on.",
		"The resting sequence still uses the file uploaded for barn. Upload it for another node, then choose that one.",
	} {
		if !slices.Contains(got.After, want) {
			t.Errorf("preview says %q, want it to include %q", got.After, want)
		}
	}
	f.delete(barnNodePath)
	f.wantPayload(config.NightSessionConfigKind, "n1",
		nightPayload("barn", `{"items":[{"itemId":"i1","show":"halloween","sequence":"s1"}]`+bedTail+`}`))

	var night config.NightSessionPayload
	if err := json.Unmarshal([]byte(f.current(config.NightSessionConfigKind, "n1")), &night); err != nil {
		t.Fatal(err)
	}
	h := &handlers{deps: Dependencies{Config: f.st, Assets: f.st}}
	if check := h.nightCheckBackgroundAudioAssets(context.Background(), "halloween", night.Resting.BackgroundAudio); check.health == nightHealthHealthy() {
		t.Error("readiness passes background audio that has nowhere to play")
	}
}

func TestDeleteNodeRefusals(t *testing.T) {
	openNight := func(state string) func(nodeDeleteTest) {
		return func(f nodeDeleteTest) {
			f.put(config.NightSessionConfigKind, "other", nightPayload("shed", `{"mediaPlaylist":"m1"}`))
			if err := f.st.CreateNightSession(context.Background(), store.NightSessionRecord{
				ID: "sess-1", ConfigObjectID: "other", ConfigRevision: 1, State: state, StateEnteredAt: testNow, Cycle: 1,
			}, testNow); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, body, blocked string
		adjust              func(nodeDeleteTest)
		want                int
	}{
		{name: "no confirm", body: `{}`, want: http.StatusBadRequest},
		{name: "another preview", body: `{"confirm":true,"previewFingerprint":"old"}`, want: http.StatusConflict},
		{name: "open night", body: `{"confirm":true}`, adjust: openNight(nightStateLive), blocked: nodeDeleteNightOpenReason, want: http.StatusConflict},
		{name: "weather delay", body: `{"confirm":true}`, adjust: func(f nodeDeleteTest) { setWeatherDelayActive(f.t, f.st) }, blocked: nodeDeleteDelayReason, want: http.StatusConflict},
		{name: "unreadable cue that names it", body: `{"confirm":true}`, adjust: func(f nodeDeleteTest) {
			f.put(config.ShowCueConfigKind, "bad", `{"outputs":{"audio":{"targets":"barn"},"ltc":7}}`)
		}, want: http.StatusConflict},
		{name: "ended night", body: `{"confirm":true}`, adjust: openNight(nightStateStopped), want: http.StatusNoContent},
	} {
		for _, path := range []string{barnNodePath, barnAudioPath} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				f := fullNodeDeleteTest(t)
				if tc.adjust != nil {
					tc.adjust(f)
				}
				if !strings.HasPrefix(tc.name, "unreadable") {
					if got := f.preview(path).BlockedReason; got != tc.blocked {
						t.Errorf("preview blockedReason = %q, want %q", got, tc.blocked)
					}
				}
				before := f.snapshot()
				status, body := f.request(http.MethodDelete, path, tc.body)
				if status != tc.want {
					t.Fatalf("status = %d, want %d; body: %s", status, tc.want, body)
				}
				if changed := !reflect.DeepEqual(f.snapshot(), before); changed != (tc.want == http.StatusNoContent) {
					t.Errorf("changed = %v after status %d", changed, status)
				}
			})
		}
	}
}

func seenAt(at time.Time, kind observation.ResourceKind, id, signal, value string) observation.Observation {
	return observation.Observation{Resource: observation.ResourceRef{Kind: kind, ID: id}, Signal: observation.SignalID(signal), Value: value,
		ObservedAt: &at, CollectedAt: at, ValidFor: 45 * time.Second, Source: "test", Quality: observation.QualityDirect}
}

// surface adds what a surface on barn draws, as of at.
func (f nodeDeleteTest) surface(id, drawing string, at time.Time) {
	f.render["barn"] = append(f.render["barn"], seenAt(at, observation.ResourceSurface, id, "surface.output.mode", drawing))
}

// playing sets what FPP and barn report, as of at.
func (f nodeDeleteTest) playing(at time.Time, fppStatus, session, state string) {
	if fppStatus != "" {
		f.fpp.views[0].Observations = []observation.Observation{seenAt(at, observation.ResourceFPP, "player", fppStatusSignal, fppStatus)}
	}
	if session != "" {
		f.audio.setObservations("barn", []observation.Observation{seenAt(at, observation.ResourceAudioSession, session, "audio_session.state", state)})
	}
}

func TestDeleteNodeWhileSomethingPlays(t *testing.T) {
	stale := testNow.Add(-time.Hour)
	for _, tc := range []struct {
		name, blocked string
		adjust        func(nodeDeleteTest)
	}{
		{"FPP playing", nodeDeleteFPPReason, func(f nodeDeleteTest) { f.playing(testNow, "playing", "", "") }},
		{"FPP stopping", nodeDeleteFPPReason, func(f nodeDeleteTest) { f.playing(testNow, "stopping gracefully", "", "") }},
		{"plugin reports playing", nodeDeleteFPPReason, func(f nodeDeleteTest) { f.pluginPlaying(testNow) }},
		{"audio playing", nodeDeleteAudioReason, func(f nodeDeleteTest) { f.playing(testNow, "idle", "music", "playing") }},
		{"audio paused", nodeDeleteAudioReason, func(f nodeDeleteTest) { f.playing(testNow, "", "music", "paused") }},
		{"audio test playing", nodeDeleteAudioTestReason, func(f nodeDeleteTest) { f.playing(testNow, "", nodeAudioTestSessionID, "playing") }},
		{"unreadable playlist hides nothing", nodeDeleteAudioReason, func(f nodeDeleteTest) {
			f.put(config.ShowPlaylistConfigKind, "bad", `[]`)
			f.playing(testNow, "", "music", "playing")
		}},
		{"audio preparing", nodeDeleteAudioReason, func(f nodeDeleteTest) { f.playing(testNow, "", "music", "preparing") }},
		{"audio stopping", nodeDeleteAudioReason, func(f nodeDeleteTest) { f.playing(testNow, "", "music", "stopping") }},
		{"audio waiting to be restored", nodeDeleteAudioReason, func(f nodeDeleteTest) { f.playing(testNow, "", "music", "restore_pending") }},
		{"audio playing at an unknown position", nodeDeleteAudioReason, func(f nodeDeleteTest) {
			f.playing(testNow, "", "music", "playing")
			position, err := observation.NotCollected(observation.ResourceRef{Kind: observation.ResourceAudioSession, ID: "music"}, "audio_session.position_ms",
				"The position is not known yet.", observation.WithSource("test"), observation.WithCollectedAt(testNow.Add(time.Millisecond)))
			if err != nil {
				f.t.Fatal(err)
			}
			f.audio.setObservations("barn", append(f.audio.NodeAudioObservations("barn"), position))
		}},
		{"surface showing content", nodeDeleteSurfaceReason, func(f nodeDeleteTest) { f.surface("garage", "content", testNow) }},
		{"surface failing to show content", nodeDeleteSurfaceReason, func(f nodeDeleteTest) { f.surface("garage", "failure", testNow) }},
		{"second surface showing content", nodeDeleteSurfaceReason, func(f nodeDeleteTest) {
			f.surface("garage", "idle", testNow)
			f.surface("roof", "content", testNow)
		}},
		{"idle surface", "", func(f nodeDeleteTest) { f.surface("garage", "idle", testNow) }},
		{"blacked out surface", "", func(f nodeDeleteTest) { f.surface("garage", "blackout", testNow) }},
		{"stale surface", "", func(f nodeDeleteTest) { f.surface("garage", "content", stale) }},
		{"nothing playing", "", func(f nodeDeleteTest) { f.playing(testNow, "idle", "music", "stopped") }},
		{"unknown FPP status", "", func(f nodeDeleteTest) { f.playing(testNow, "unknown", "", "") }},
		{"stale evidence", "", func(f nodeDeleteTest) {
			f.playing(stale, "playing", "music", "playing")
			f.pluginPlaying(stale)
		}},
		{"unreadable FPP", "", func(f nodeDeleteTest) { f.fpp.err = errors.New("down") }},
	} {
		for _, path := range []string{barnNodePath, barnAudioPath} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				f := newNodeDeleteTest(t)
				tc.adjust(f)
				if got := f.preview(path).BlockedReason; got != tc.blocked {
					t.Errorf("preview blockedReason = %q, want %q", got, tc.blocked)
				}
				if tc.blocked == "" {
					f.delete(path)
					return
				}
				before := f.snapshot()
				status, body := f.request(http.MethodDelete, path, `{"confirm":true}`)
				if status != http.StatusConflict || !strings.Contains(string(body), tc.blocked) {
					t.Errorf("status = %d, want 409 with %q; body: %s", status, tc.blocked, body)
				}
				if !reflect.DeepEqual(f.snapshot(), before) {
					t.Error("a refused delete changed something")
				}
			})
		}
	}
	t.Run("audio on another node", func(t *testing.T) {
		f := newNodeDeleteTest(t)
		f.playing(testNow, "", "music", "playing")
		f.delete("/api/v1/nodes/shed/declaration")
	})
	t.Run("surface on another node", func(t *testing.T) {
		f := newNodeDeleteTest(t)
		f.surface("garage", "content", testNow)
		f.delete("/api/v1/nodes/shed/declaration")
	})
}

func TestDeleteNodeListsTimecodeThatNamesNoNode(t *testing.T) {
	for _, tc := range []struct{ name, shed, says string }{
		{"no LTC output left", programAudioNode, "The timecode has no node to play on."},
		{"another LTC output", `{"programRoute":"hw:0,0","ltcRoute":"hw:0,0","programChannels":[1,2],"ltcChannel":3,"role":"program"}`, "The timecode plays on shed."},
	} {
		for _, path := range []string{barnNodePath, barnAudioPath} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				f := newNodeDeleteTest(t)
				f.put(config.AudioNodeConfigKind, "shed", tc.shed)
				cue := cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0},"ltc":{"startOffsetMillis":0}`)
				f.put(config.ShowCueConfigKind, "c1", cue)
				f.put(config.ShowPlaylistConfigKind, "p1", `{"show":"halloween","name":"Main","runner":"showmesh-audio","entries":[{"id":"e1","cue":"c1"}]}`)
				got := previewObject(t, f.preview(path), config.ShowCueConfigKind, "c1")
				if got.Outcome != v1.NodeDeleteOutcomeKept || !slices.Contains(got.After, tc.says) {
					t.Errorf("preview says %+v, want it kept with %q", got, tc.says)
				}
				f.delete(path)
				f.wantPayload(config.ShowCueConfigKind, "c1", cue)

				catalog, err := assetsync.ResolveCueCatalog(context.Background(), f.st, assetsync.ActiveShow{Configured: true, ShowID: "halloween", Generation: 1}, "shed")
				if err != nil {
					t.Fatal(err)
				}
				if len(catalog.Entries) != 1 {
					t.Fatalf("shed's cue list = %+v, want c1", catalog.Entries)
				}
				plays := slices.ContainsFunc(catalog.Entries, func(e cuecatalog.Entry) bool { return e.Outputs.LTC != nil })
				if want := strings.Contains(tc.says, "shed"); plays != want {
					t.Errorf("shed's cue list has timecode = %v, want %v", plays, want)
				}
				cond, reason, _, err := fppreconcile.AudioTargetReadiness(context.Background(), f.st, testLogger(), config.ShowPlaylistPayload{
					Show: "halloween", Entries: []config.ShowPlaylistEntry{{ID: "e1", Cue: "c1"}},
				})
				if err != nil || (cond == "") != plays {
					t.Errorf("readiness = %q %q, %v; want a pass only when the timecode plays", cond, reason, err)
				}
			})
		}
	}
}

func TestDeleteNodeSaysWhereTimecodeComesFromWithTheAudio(t *testing.T) {
	const routed = `{"programRoute":"hw:0,0","ltcRoute":"hw:0,0","programChannels":[1,2],"ltcChannel":3,"role":"program"}`
	for _, tc := range []struct{ name, barn, shed, yard, outputs, loses, after, readiness string }{
		{
			"another node sends it after the delete", routed, `{"programRoute":"hw:0,0","programChannels":[1,2],"role":"program+ltc"}`, routed,
			`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["shed","yard"]},"ltc":{"startOffsetMillis":0,"target":"barn"}`,
			"The timecode no longer names barn.",
			"The timecode comes from yard at the default start offset, not the cue's own. Set the cue's LTC to yard.", "",
		},
		{
			"the deleted node sent it", ltcAudioNode, programAudioNode, programAudioNode,
			`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["barn","shed"]},"ltc":{"startOffsetMillis":0,"target":"shed"}`,
			"The timecode no longer plays on barn.", "The timecode has no node to play on.", "which has no LTC output",
		},
		{
			"the node it moves to does not play the audio", routed, programAudioNode, ltcAudioNode,
			`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["barn","shed"]},"ltc":{"startOffsetMillis":0,"target":"barn"}`,
			"The timecode no longer names barn.",
			"The timecode goes to yard, which does not play the cue's audio, so none is sent. Add yard to the cue's audio, or remove the LTC from the cue.",
			"node yard, which does not play the cue's audio",
		},
		{
			"another node playing the audio sends it", routed, routed, ltcAudioNode,
			`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["barn","shed"]},"ltc":{"startOffsetMillis":0,"target":"barn"}`,
			"The timecode no longer names barn.",
			"The timecode comes from shed at the default start offset, not the cue's own. Set the cue's LTC to shed.", "",
		},
	} {
		for _, path := range []string{barnNodePath, barnAudioPath} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				f := newNodeDeleteTest(t)
				f.put(config.AudioNodeConfigKind, "barn", tc.barn)
				f.put(config.AudioNodeConfigKind, "shed", tc.shed)
				f.put(config.AudioNodeConfigKind, "yard", tc.yard)
				f.put(config.ShowCueConfigKind, "c1", cuePayload(tc.outputs))
				got := previewObject(t, f.preview(path), config.ShowCueConfigKind, "c1")
				if !slices.Contains(got.Loses, tc.loses) || !slices.Contains(got.After, tc.after) {
					t.Errorf("preview says %+v, want %q then %q", got, tc.loses, tc.after)
				}
				f.delete(path)
				cond, reason, warnings, err := fppreconcile.AudioTargetReadiness(context.Background(), f.st, testLogger(), config.ShowPlaylistPayload{
					Show: "halloween", Entries: []config.ShowPlaylistEntry{{ID: "e1", Cue: "c1"}},
				})
				if err != nil {
					t.Fatal(err)
				}
				warned := strings.Contains(strings.Join(warnings, " "), "timecode comes from node")
				if (cond == "") != (tc.readiness == "") || !strings.Contains(reason, tc.readiness) || warned != (tc.readiness == "") {
					t.Errorf("readiness = %q %q, warnings %q; want it to agree with the preview", cond, reason, warnings)
				}
			})
		}
	}
}

func TestDeleteNodeLeavesAnItemWithoutAudio(t *testing.T) {
	const says = "Items left without audio: 1. Upload audio for their sequences, or remove the items."
	item := func(target string) string {
		return `{"items":[{"itemId":"i1","show":"halloween","sequence":"lights"` + target + `}]` + bedTail + `,"targets":["shed"]}`
	}
	list := func(target string) string {
		return `{"label":"Bed","show":"halloween","items":[{"kind":"asset","show":"halloween","sequence":"lights"` + target + `}],"repeat":"playlist","resume":"resume","itemTransition":"sequential","maxGainDb":-6}`
	}
	for _, path := range []string{barnNodePath, barnAudioPath} {
		f := newNodeDeleteTest(t)
		f.upload("lights", "barn", "fseq")
		f.upload("rest", "shed", "fseq")
		f.put(config.NightSessionConfigKind, "n1", nightPayload("shed", item(`,"target":"barn"`)))
		f.put(config.MediaPlaylistConfigKind, "m1", list(`,"target":"barn"`))
		f.savesAgain(config.NightSessionConfigKind, "n1")
		f.savesAgain(config.MediaPlaylistConfigKind, "m1")
		preview := f.preview(path)
		for kind, id := range map[string]string{config.NightSessionConfigKind: "n1", config.MediaPlaylistConfigKind: "m1"} {
			if got := previewObject(t, preview, kind, id); !slices.Contains(got.After, says) {
				t.Errorf("preview says %q, want it to include %q", got.After, says)
			}
		}
		f.delete(path)
		f.wantPayload(config.NightSessionConfigKind, "n1", nightPayload("shed", item("")))
		f.wantPayload(config.MediaPlaylistConfigKind, "m1", list(""))
	}
}

func TestDeleteNodeKeepsUnusedEnrollmentCodes(t *testing.T) {
	f := newNodeDeleteTest(t)
	add := func(id, node string, expires time.Time) {
		t.Helper()
		if err := f.st.InTx(context.Background(), func(ctx context.Context, tx *store.Tx) error {
			return tx.InsertNodeEnrollmentCode(ctx, store.NodeEnrollmentCodeRecord{ID: id, NodeID: node, CodeHash: id, CreatedBy: "p", CreatedAt: testNow.Add(-time.Hour), ExpiresAt: expires})
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("unused", "barn", testNow.Add(time.Hour))
	add("expired", "barn", testNow.Add(-time.Minute))
	add("other", "shed", testNow.Add(time.Hour))

	listed := func(p v1.NodeDeletePreviewResponse) (ids []string) {
		for _, o := range p.Objects {
			if o.Kind == nodeEnrollmentObjectKind && o.Outcome == v1.NodeDeleteOutcomeKept {
				ids = append(ids, o.ID)
			}
		}
		return ids
	}
	if got := listed(f.preview(barnAudioPath)); len(got) != 0 {
		t.Errorf("an audio settings delete lists codes %q, want none", got)
	}
	preview := f.preview(barnNodePath)
	if got := listed(preview); !slices.Equal(got, []string{"unused"}) {
		t.Errorf("preview lists codes %q, want only the unused one", got)
	}
	if status, body := f.request(http.MethodDelete, barnNodePath, `{"confirm":true,"previewFingerprint":"`+preview.Fingerprint+`"}`); status != http.StatusNoContent {
		t.Fatalf("status = %d; body: %s", status, body)
	}
	code, err := f.st.GetNodeEnrollmentCode(context.Background(), "unused")
	if err != nil || code.CancelledAt != nil {
		t.Errorf("the code after the delete = %+v, %v; want it untouched", code, err)
	}
}

func TestDeleteNodeRefusesAListThatChangedSinceThePreview(t *testing.T) {
	f := fullNodeDeleteTest(t)
	old := f.preview(barnNodePath).Fingerprint
	f.put(config.ShowCueConfigKind, "c2", cuePayload(`"audio":{"asset":"a1","startOffsetMillis":0,"targets":["barn"]}`))
	if status, body := f.request(http.MethodDelete, barnNodePath, `{"confirm":true,"previewFingerprint":"`+old+`"}`); status != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body: %s", status, body)
	}
}

func TestNodeDeletePreviewNotFoundAndScope(t *testing.T) {
	f := newNodeDeleteTest(t)
	for _, path := range []string{"/api/v1/nodes/nope/declaration", "/api/v1/config/audio.node/yard"} {
		if status, body := f.request(http.MethodGet, path+"/delete-preview", ""); status != http.StatusNotFound {
			t.Errorf("%s preview = %d, want 404; body: %s", path, status, body)
		}
		if status, body := f.request(http.MethodDelete, path, `{"confirm":true}`); status != http.StatusNotFound {
			t.Errorf("%s delete = %d, want 404; body: %s", path, status, body)
		}
	}
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator).ID)
	api := New(configTestDeps(svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	for _, path := range []string{barnNodePath, barnAudioPath} {
		resp, _ := doRequest(t, api.Handler, http.MethodGet, path+"/delete-preview", map[string]string{"Authorization": "Bearer " + token})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s as an operator = %d, want 403", path, resp.StatusCode)
		}
	}
}
