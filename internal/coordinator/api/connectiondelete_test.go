package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// The url carries a query and the entry an unknown field, so a rewrite that
// re-encoded entries would show.
const (
	storedFPPKept      = `{"id":"shed","url":"http://10.0.1.21/a?b=c","future":[1, 2]}`
	storedFPPKeptBytes = `{"id":"shed","url":"http://10.0.1.21/a?b=c","future":[1,2]}`
	storedFPPList      = `{"endpoints":[{"id":"barn","url":"http://10.0.1.20"},` + storedFPPKept + `]}`
	storedResolumeList = `{"instances":[{"id":"arena","url":"http://10.0.1.30:8080"}]}`
	deleteBarnPath     = "/api/v1/config/fpp.endpoints/barn"
	deleteArenaPath    = "/api/v1/config/resolume.instances/arena"
)

func putStoredRevision(t *testing.T, st *store.Store, kind, id string, revision int64, payload string) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{Kind: kind, ObjectID: id, Revision: revision, PayloadJSON: payload, Source: "api"}); err != nil {
		t.Fatalf("create %s/%s: %v", kind, id, err)
	}
	if _, err := st.ActivateConfigRevision(ctx, kind, id, revision); err != nil {
		t.Fatalf("activate %s/%s: %v", kind, id, err)
	}
}

func newConnectionDeleteTest(t *testing.T, adjust func(*Dependencies)) (*API, *store.Store, string) {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	putStoredRevision(t, st, config.FPPEndpointsConfigKind, config.FPPEndpointsConfigObjectID, 1, storedFPPList)
	putStoredRevision(t, st, config.ResolumeInstancesConfigKind, config.ResolumeInstancesConfigObjectID, 1, storedResolumeList)
	deps := configTestDeps(svc, st)
	if adjust != nil {
		adjust(&deps)
	}
	return New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()}), st, token
}

func deleteConnectionRequest(t *testing.T, api *API, token, path, body string, headers map[string]string) (int, []byte) {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + token}
	for k, v := range headers {
		h[k] = v
	}
	resp, out := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodDelete, path, body, h))
	return resp.StatusCode, out
}

func activeRevision(t *testing.T, st *store.Store, kind string) store.ConfigRevisionRecord {
	t.Helper()
	obj, err := st.GetConfigObject(context.Background(), kind, "default")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := st.GetConfigRevision(context.Background(), kind, "default", obj.CurrentRevision)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func TestDeleteFPPEndpointsEntryKeepsEveryOtherEntryAsStored(t *testing.T) {
	api, st, token := newConnectionDeleteTest(t, nil)
	status, body := deleteConnectionRequest(t, api, token, deleteBarnPath, `{"confirm":true}`, map[string]string{"If-Match": `"1"`})
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", status, body)
	}
	rev := activeRevision(t, st, config.FPPEndpointsConfigKind)
	if rev.Revision != 2 || rev.PayloadJSON != `{"endpoints":[`+storedFPPKeptBytes+`]}` {
		t.Errorf("active revision %d = %s, want revision 2 holding only shed as it was stored", rev.Revision, rev.PayloadJSON)
	}
	assertMatchesSchema(t, newOpenAPICompiler(t), "FPPEndpointsConfigResponse", body)

	entries, err := st.ListAuditEntries(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		found = found || e.Action == "config.delete" && e.Target == "fpp.endpoints/barn"
	}
	if !found {
		t.Error("the delete left no config.delete audit entry for fpp.endpoints/barn")
	}
}

func TestDeleteResolumeInstancesEntryLeavesAnEmptyList(t *testing.T) {
	api, st, token := newConnectionDeleteTest(t, nil)
	status, body := deleteConnectionRequest(t, api, token, deleteArenaPath, `{"confirm":true}`, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", status, body)
	}
	if got := activeRevision(t, st, config.ResolumeInstancesConfigKind).PayloadJSON; got != `{"instances":[]}` {
		t.Errorf("payload = %s, want an empty list", got)
	}
	assertMatchesSchema(t, newOpenAPICompiler(t), "ResolumeInstancesConfigResponse", body)
}

type connectionReference struct {
	name, path, kind, id, payload, want string
}

func connectionReferences(t *testing.T) []connectionReference {
	t.Helper()
	encode := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	action := func(target config.ShowActionTarget) string {
		return encode(config.ShowActionPayload{Show: "halloween", Label: "Lights up", SafetyClass: "none", Target: target})
	}
	group := func(g config.WeatherDelayPowerGroupPayload) string {
		g.ID, g.Label = "yard", "Yard power"
		return encode(config.WeatherDelayPayload{PowerGroups: []config.WeatherDelayPowerGroupPayload{g}})
	}
	return []connectionReference{
		{"FPP show", deleteBarnPath, config.ShowConfigKind, "halloween", encode(config.ShowPayload{Name: "Halloween", FPPInstances: &[]string{"shed", "barn"}}), `show Halloween`},
		{"FPP action", deleteBarnPath, config.ShowActionConfigKind, "lights-up", action(config.ShowActionTarget{Integration: "fpp", InstanceID: "barn", Primitive: "stopPlaylist"}), `action Lights up`},
		{"FPP night session show playlist", deleteBarnPath, config.NightSessionConfigKind, "main", encode(config.NightSessionPayload{Label: "Main night", ShowPlaylist: config.NightSessionFPPPlaylist{FPPInstanceID: "barn"}}), `night session Main night`},
		{"FPP night session resting", deleteBarnPath, config.NightSessionConfigKind, "main", encode(config.NightSessionPayload{Label: "Main night", Resting: config.NightSessionResting{FPPInstanceID: "barn"}}), `night session Main night`},
		{"FPP weather delay", deleteBarnPath, config.ShowWeatherDelayConfigKind, "default", group(config.WeatherDelayPowerGroupPayload{FPPInstanceIDs: []string{"barn"}}), `weather delay power group Yard power`},
		{"FPP event feed", deleteBarnPath, config.FPPMQTTConfigKind, "default", encode(config.FPPMQTTPayload{Hosts: map[string]string{"barn": "FPP-Barn"}}), `event feed host FPP-Barn`},
		{"Resolume show", deleteArenaPath, config.ShowConfigKind, "halloween", encode(config.ShowPayload{Name: "Halloween", ResolumeInstances: &[]string{"arena"}}), `show Halloween`},
		{"Resolume action, which names no instance", deleteArenaPath, config.ShowActionConfigKind, "lights-up", action(config.ShowActionTarget{Integration: "resolume", Action: "launchClip"}), `action Lights up`},
		{"Resolume weather delay", deleteArenaPath, config.ShowWeatherDelayConfigKind, "default", group(config.WeatherDelayPowerGroupPayload{ResolumeInstanceIDs: []string{"arena"}}), `weather delay power group Yard power`},
	}
}

func listKindForPath(path string) string {
	return strings.Split(strings.TrimPrefix(path, "/api/v1/config/"), "/")[0]
}

func TestDeleteFPPEndpointsAndResolumeInstancesRefusedWhileInUse(t *testing.T) {
	for _, ref := range connectionReferences(t) {
		t.Run(ref.name, func(t *testing.T) {
			api, st, token := newConnectionDeleteTest(t, nil)
			putStoredRevision(t, st, ref.kind, ref.id, 1, ref.payload)
			status, body := deleteConnectionRequest(t, api, token, ref.path, `{"confirm":true}`, nil)
			if status != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body: %s", status, body)
			}
			if !strings.Contains(string(body), ref.want) || !strings.Contains(string(body), "Change or remove each of those") {
				t.Errorf("body = %s, want it to name %s and say what to do", body, ref.want)
			}
			if rev := activeRevision(t, st, listKindForPath(ref.path)); rev.Revision != 1 {
				t.Errorf("active revision = %d after a refusal, want 1", rev.Revision)
			}
		})
	}
}

func TestDeleteFPPEndpointsAndResolumeInstancesIgnoreOldRevisionsAndDeletedObjects(t *testing.T) {
	for _, ref := range connectionReferences(t) {
		t.Run(ref.name+" in an old revision", func(t *testing.T) {
			api, st, token := newConnectionDeleteTest(t, nil)
			putStoredRevision(t, st, ref.kind, ref.id, 1, ref.payload)
			putStoredRevision(t, st, ref.kind, ref.id, 2, `{}`)
			if status, body := deleteConnectionRequest(t, api, token, ref.path, `{"confirm":true}`, nil); status != http.StatusOK {
				t.Errorf("status = %d, want 200; body: %s", status, body)
			}
		})
		t.Run(ref.name+" in a deleted object", func(t *testing.T) {
			api, st, token := newConnectionDeleteTest(t, nil)
			putStoredRevision(t, st, ref.kind, ref.id, 1, ref.payload)
			if _, err := st.TombstoneConfigObject(context.Background(), ref.kind, ref.id); err != nil {
				t.Fatal(err)
			}
			if status, body := deleteConnectionRequest(t, api, token, ref.path, `{"confirm":true}`, nil); status != http.StatusOK {
				t.Errorf("status = %d, want 200; body: %s", status, body)
			}
		})
	}
}

func TestDeleteFPPEndpointsNamesEveryUserAndIgnoresOtherPlayers(t *testing.T) {
	api, st, token := newConnectionDeleteTest(t, func(d *Dependencies) {
		d.FPPMQTTHostIDs = map[string]string{"barn": "FPP-Barn"}
	})
	putStoredRevision(t, st, config.ShowConfigKind, "a", 1, `{"name":"Halloween","fppInstances":["barn"]}`)
	putStoredRevision(t, st, config.ShowConfigKind, "b", 1, `{"name":"Christmas","fppInstances":["shed"]}`)
	putStoredRevision(t, st, config.ShowConfigKind, "c", 1, `{"name":"Easter"}`)
	_, body := deleteConnectionRequest(t, api, token, deleteBarnPath, `{"confirm":true}`, nil)
	want := `Not deleted: FPP barn is still used by show Halloween and event feed host FPP-Barn. Change or remove each of those, then try again.`
	if got := decodeMap(t, body)["detail"]; got != want {
		t.Errorf("detail = %v\nwant     %s", got, want)
	}
}

func TestDeleteFPPEndpointsAndResolumeInstancesOtherRefusals(t *testing.T) {
	envSet := func(d *Dependencies) { d.FPPEndpointsEnvVarSet, d.ResolumeInstancesEnvVarSet = true, true }
	deferred := func(d *Dependencies) {
		envSet(d)
		d.FPPEndpointsMigrationDeferred, d.ResolumeInstancesMigrationDeferred = true, true
	}
	for _, path := range []string{deleteBarnPath, deleteArenaPath} {
		kind := listKindForPath(path)
		for _, tc := range []struct {
			name, path, body, ifMatch string
			adjust                    func(*Dependencies)
			want                      int
		}{
			{"stale If-Match", path, `{"confirm":true}`, `"7"`, nil, http.StatusConflict},
			{"unknown id", path + "-2", `{"confirm":true}`, "", nil, http.StatusNotFound},
			{"no confirm", path, `{}`, "", nil, http.StatusBadRequest},
			{"variable still set", path, `{"confirm":true}`, "", envSet, http.StatusConflict},
			{"variable still set, migration deferred", path, `{"confirm":true}`, "", deferred, http.StatusConflict},
		} {
			t.Run(kind+" "+tc.name, func(t *testing.T) {
				api, st, token := newConnectionDeleteTest(t, tc.adjust)
				headers := map[string]string{}
				if tc.ifMatch != "" {
					headers["If-Match"] = tc.ifMatch
				}
				status, body := deleteConnectionRequest(t, api, token, tc.path, tc.body, headers)
				if status != tc.want {
					t.Fatalf("status = %d, want %d; body: %s", status, tc.want, body)
				}
				if rev := activeRevision(t, st, kind); rev.Revision != 1 {
					t.Errorf("active revision = %d after a refusal, want 1", rev.Revision)
				}
				if tc.adjust == nil {
					return
				}
				put, putBody := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/"+kind, `{}`,
					map[string]string{"Authorization": "Bearer " + token}))
				if put.StatusCode != status || decodeMap(t, putBody)["detail"] != decodeMap(t, body)["detail"] {
					t.Errorf("DELETE said %s\nPUT said    %s\nwant the same refusal", body, putBody)
				}
			})
		}
	}
}

func TestDeleteFPPEndpointsRequiresConfigWrite(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	putStoredRevision(t, st, config.FPPEndpointsConfigKind, config.FPPEndpointsConfigObjectID, 1, storedFPPList)
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator).ID)
	api := New(configTestDeps(svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	if status, body := deleteConnectionRequest(t, api, token, deleteBarnPath, `{"confirm":true}`, nil); status != http.StatusForbidden {
		t.Errorf("status = %d, want 403; body: %s", status, body)
	}
}
