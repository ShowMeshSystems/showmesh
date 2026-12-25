package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fppreconcile"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

func TestSequenceTestSaveRefusesAFilenameAPlaylistPlaysForAnotherCue(t *testing.T) {
	c := newOpenAPICompiler(t)
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	token := mustIssueToken(t, svc, admin.ID)
	auth := map[string]string{"Authorization": "Bearer " + token}
	api := New(assetManifestTestDeps(t, svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	mustPutShow(t, api, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutCue(t, api, token, "thriller", validCueBody)
	mustPutCue(t, api, token, "other", `{"show":"halloween-2026","name":"Other","outputs":{"render":{"sequence":"other"}}}`)
	playlist := `{
		"show": "halloween-2026", "name": "Main show", "runner": "fpp",
		"fpp": {"instanceUuid": "u1", "playlistName": "p1", "playlistHash": "` + playlistHash64 + `"},
		"entries": [{"id": "e1", "cue": "thriller", "fpp": {"section": "main", "position": 0, "expectedSequenceFilename": "Thriller.fseq"}}]
	}`
	if resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/show.playlist/main", playlist, auth)); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed playlist: status = %d; body: %s", resp.StatusCode, body)
	}

	_, defaultBody := doRequest(t, api.Handler, "GET", "/api/v1/config/show.sequencetest/halloween-2026", auth)
	assertMatchesSchema(t, c, "SequenceTestConfigResponse", defaultBody)

	put := func(body string) (int, string) {
		resp, b := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/show.sequencetest/halloween-2026", body, auth))
		return resp.StatusCode, string(b)
	}
	if code, body := put(`{"entries":[{"sequenceFilename":"Thriller.fseq","cue":"other"}]}`); code != http.StatusBadRequest || !strings.Contains(body, "already plays cue thriller") {
		t.Fatalf("claimed filename: status = %d, want 400; body: %s", code, body)
	}
	code, body := put(`{"entries":[{"sequenceFilename":"Thriller.fseq","cue":"thriller"},{"sequenceFilename":"Other.fseq","cue":"other"}]}`)
	if code != http.StatusOK {
		t.Fatalf("valid list: status = %d; body: %s", code, body)
	}
	assertMatchesSchema(t, c, "SequenceTestConfigResponse", []byte(body))
	if !strings.Contains(body, `"revision":1`) || !strings.Contains(body, `"Other.fseq"`) || !strings.Contains(body, `"running":false`) {
		t.Fatalf("PUT body = %s", body)
	}
}

func TestFPPSequencesListsTheUnionAndNamesAnUnreachableFPP(t *testing.T) {
	c := newOpenAPICompiler(t)
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	token := mustIssueToken(t, svc, admin.ID)
	fpp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/files/sequences" || r.URL.Query().Get("nameOnly") != "1" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`["NewSong.fseq","sub/Thriller.fseq"]`))
	}))
	t.Cleanup(fpp.Close)
	deps := assetManifestTestDeps(t, svc, st)
	deps.FPP = &fakeFPPLister{views: []FPPInstanceView{
		{InstanceID: "player-01", Endpoint: fpp.URL},
		{InstanceID: "player-02", Endpoint: "http://127.0.0.1:1"},
	}}
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})

	resp, body := doRequest(t, api.Handler, "GET", "/api/v1/fpp/sequences", map[string]string{"Authorization": "Bearer " + token})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body: %s", resp.StatusCode, body)
	}
	assertMatchesSchema(t, c, "FPPSequenceListResponse", body)
	var got v1.FPPSequenceListResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sequences) != 2 || got.Sequences[0].Filename != "NewSong.fseq" || got.Sequences[1].Filename != "sub/Thriller.fseq" || got.Sequences[0].Instances[0] != "player-01" {
		t.Fatalf("sequences = %+v", got.Sequences)
	}
	if len(got.Instances) != 2 || got.Instances[0].Error != "" || got.Instances[1].Error == "" {
		t.Fatalf("instances = %+v, want player-02 to carry an error", got.Instances)
	}
}

func TestSequenceTestSaveRefusesAnotherCuesRenderFileAndAStaleSave(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	token := mustIssueToken(t, svc, admin.ID)
	api := New(assetManifestTestDeps(t, svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	mustPutShow(t, api, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutCue(t, api, token, "thriller", validCueBody)
	mustPutCue(t, api, token, "other", `{"show":"halloween-2026","name":"Other","outputs":{"render":{"sequence":"other"}}}`)
	if _, err := st.DeclareNode(context.Background(), store.NodeDeclarationRecord{NodeID: "render-01", Label: "render-01"}); err != nil {
		t.Fatal(err)
	}
	surface, err := config.EncodeShowSurfacePayload(config.ShowSurfacePayload{
		Show: "halloween-2026", Name: "roof", Node: "render-01",
		ChannelRange: config.ShowSurfaceChannelRange{StartChannel: 1, ChannelCount: 12},
		Geometry:     config.ShowSurfaceGeometry{Width: 2, Height: 2, PixelFormat: config.ShowSurfacePixelFormatRGB},
		FrameRate:    40,
		Output:       config.ShowSurfaceOutput{Transport: config.ShowSurfaceTransportNDI, NDI: &config.ShowSurfaceNDIOutput{SourceName: "test"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/show.surface/roof", surface, map[string]string{"Authorization": "Bearer " + token})); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed surface: status = %d; body: %s", resp.StatusCode, body)
	}
	if _, _, err := st.CreateAsset(context.Background(), store.AssetRecord{
		ID: "a1", ShowID: "halloween-2026", SequenceID: "other", TargetKind: store.AssetTargetKindNode, TargetID: "render-01",
		MediaType: "fseq", ContentHash: "h1", RuntimeFilename: "Other.fseq", SizeBytes: 1, Backend: "volume", StorageKey: "h1",
	}); err != nil {
		t.Fatal(err)
	}

	put := func(body string, header, value string) (int, string) {
		headers := map[string]string{"Authorization": "Bearer " + token}
		if header != "" {
			headers[header] = value
		}
		resp, b := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/show.sequencetest/halloween-2026", body, headers))
		return resp.StatusCode, string(b)
	}
	// "other" reaches a node through its own row, so its render file is its own.
	code, body := put(`{"entries":[{"sequenceFilename":"Alt.fseq","cue":"other"},{"sequenceFilename":"Other.fseq","cue":"thriller"}]}`, "If-None-Match", "*")
	if code != http.StatusBadRequest || !strings.Contains(body, "Other.fseq is the render file of cue other") {
		t.Fatalf("another cue's render file: status = %d; body: %s", code, body)
	}
	same := `{"entries":[{"sequenceFilename":"Other.fseq","cue":"other"}]}`
	if code, body := put(same, "If-None-Match", "*"); code != http.StatusOK {
		t.Fatalf("same cue: status = %d; body: %s", code, body)
	}
	if code, body := put(`{"entries":[]}`, "If-None-Match", "*"); code != http.StatusConflict {
		t.Fatalf("second first save: status = %d; body: %s", code, body)
	}
	if code, body := put(same, "If-Match", `"1"`); code != http.StatusOK {
		t.Fatalf("current revision: status = %d; body: %s", code, body)
	}
	if code, body := put(`{"entries":[]}`, "If-Match", `"1"`); code != http.StatusConflict {
		t.Fatalf("stale revision: status = %d; body: %s", code, body)
	}

	h := &handlers{deps: assetManifestTestDeps(t, svc, st)}
	checks := h.nightCheckSequenceTestFiles(context.Background(), "halloween-2026")
	if len(checks) != 1 || checks[0].health != nightHealthHealthy() {
		t.Fatalf("clean list: checks = %+v, want one passing check", checks)
	}
	// Another cue now renders the saved file.
	mustPutCue(t, api, token, "late", `{"show":"halloween-2026","name":"Late","outputs":{"render":{"sequence":"other"}}}`)
	playlist := `{
		"show": "halloween-2026", "name": "Main show", "runner": "fpp",
		"fpp": {"instanceUuid": "u1", "playlistName": "p1", "playlistHash": "` + playlistHash64 + `"},
		"entries": [{"id": "e1", "cue": "late", "fpp": {"section": "main", "position": 0}}]
	}`
	auth := map[string]string{"Authorization": "Bearer " + token}
	if resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/show.playlist/main", playlist, auth)); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed playlist: status = %d; body: %s", resp.StatusCode, body)
	}
	const want = "Cue late renders Other.fseq. Change or remove the row for Other.fseq on the Sequence testing page."
	checks = h.nightCheckSequenceTestFiles(context.Background(), "halloween-2026")
	if len(checks) != 1 || checks[0].name != "sequence-test-file-claimed" || !slices.Equal(checks[0].reasons, []string{want}) {
		t.Fatalf("claimed file: checks = %+v", checks)
	}
	if outcome := nightOutcomeFromChecks(checks); outcome != "ready_with_warnings" {
		t.Fatalf("outcome = %q, want ready_with_warnings", outcome)
	}
	report, err := fppreconcile.PlaylistReadiness(context.Background(), st, testLogger(), nil, "main", 1, config.ShowPlaylistPayload{
		Show: "halloween-2026", Runner: config.ShowPlaylistRunnerFPP,
		FPP: &config.ShowPlaylistFPPBinding{InstanceUUID: "u1", PlaylistName: "p1", PlaylistHash: playlistHash64},
	})
	if err != nil || !slices.Contains(report.Warnings, want) || report.FailingCondition == fppreconcile.ReadinessSequenceTestFileClaimed {
		t.Fatalf("playlist readiness = %+v, err = %v", report, err)
	}
	_, got := doRequest(t, api.Handler, "GET", "/api/v1/config/show.sequencetest/halloween-2026", map[string]string{"Authorization": "Bearer " + token})
	if !strings.Contains(string(got), `"warnings":["Cue late renders Other.fseq.`) {
		t.Fatalf("GET carries no warning: %s", got)
	}
	if !strings.Contains(string(got), `"revision":2`) || !strings.Contains(string(got), "Other.fseq") {
		t.Fatalf("refused saves changed the list: %s", got)
	}
}

// A failed read warns on every path and replaces no other answer.
func TestSequenceTestUnreadableCueWarnsOnGetAndNightReadiness(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	token := mustIssueToken(t, svc, admin.ID)
	deps := assetManifestTestDeps(t, svc, st)
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})
	h := &handlers{deps: deps}
	ctx := context.Background()
	mustPutShow(t, api, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutCue(t, api, token, "thriller", validCueBody)
	if checks := h.nightCheckSequenceTestFiles(ctx, "halloween-2026"); len(checks) != 0 {
		t.Fatalf("no saved list: checks = %+v, want none", checks)
	}
	auth := map[string]string{"Authorization": "Bearer " + token}
	list := `{"entries":[{"sequenceFilename":"Thriller.fseq","cue":"thriller"}]}`
	if resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/show.sequencetest/halloween-2026", list, auth)); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed list: status = %d; body: %s", resp.StatusCode, body)
	}
	if _, err := st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
		Kind: config.ShowCueConfigKind, ObjectID: "thriller", Revision: 2, PayloadJSON: `{`, Source: "api",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ActivateConfigRevision(ctx, config.ShowCueConfigKind, "thriller", 2); err != nil {
		t.Fatal(err)
	}

	resp, got := doRequest(t, api.Handler, "GET", "/api/v1/config/show.sequencetest/halloween-2026", auth)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), "The saved test sequences could not be checked. Reload the page to try again.") {
		t.Fatalf("GET: status = %d; body: %s", resp.StatusCode, got)
	}
	checks := h.nightCheckSequenceTestFiles(ctx, "halloween-2026")
	if len(checks) != 1 || !slices.Equal(checks[0].messages(), []string{"The saved test sequences could not be checked. Run readiness again."}) {
		t.Fatalf("night: checks = %+v", checks)
	}
	if outcome := nightOutcomeFromChecks(checks); outcome != "ready_with_warnings" {
		t.Fatalf("outcome = %q, want ready_with_warnings", outcome)
	}
}
