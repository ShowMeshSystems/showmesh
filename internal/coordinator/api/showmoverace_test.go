package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// gapIdentity runs inGap once, after a save is validated and before its
// write transaction opens.
type gapIdentity struct {
	identity.Service
	inGap func()
}

func (g *gapIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	if run := g.inGap; run != nil {
		g.inGap = nil
		run()
	}
	return g.Service.AuditedWrite(ctx, fn)
}

func putConfigForRace(t *testing.T, api *API, token, path, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + token}
	for k, v := range headers {
		h[k] = v
	}
	resp, raw := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut, "/api/v1/config/"+path, body, h))
	return resp.StatusCode, decodeMap(t, raw)
}

func mustPutConfigForRace(t *testing.T, api *API, token, path, body string) {
	t.Helper()
	if status, got := putConfigForRace(t, api, token, path, body, nil); status != http.StatusOK {
		t.Fatalf("PUT %s: status = %d, want 200; body: %v", path, status, got)
	}
}

func countConfigWriteAudits(t *testing.T, st *store.Store, target string) int {
	t.Helper()
	entries, err := st.ListAuditEntries(context.Background(), 0, 500)
	if err != nil {
		t.Fatalf("list audit entries: %v", err)
	}
	n := 0
	for _, e := range entries {
		if e.Action == "config.write" && e.Target == target {
			n++
		}
	}
	return n
}

func TestSaveRacingAnotherShowsSaveIsRefused(t *testing.T) {
	const cueChristmas = `{"show":"christmas-2026","name":"Sleigh Ride","outputs":{"render":{"sequence":"sleigh"}}}`
	inChristmas := func(body string) string { return strings.Replace(body, "halloween-2026", "christmas-2026", 1) }
	macroHalloween := validShowMacroBody("action-h")

	tests := []struct {
		kind, halloween, christmas string
	}{
		{config.ShowActionConfigKind, validShowActionFPPBody, validShowActionFPPBodyChristmas},
		{config.ShowMacroConfigKind, macroHalloween, strings.Replace(inChristmas(macroHalloween), "action-h", "action-c", 1)},
		{config.ShowCueConfigKind, validCueBody, cueChristmas},
		{
			config.ShowPlaylistConfigKind,
			`{"show":"halloween-2026","name":"Main","runner":"showmesh-audio","entries":[{"id":"e1","cue":"cue-h"}]}`,
			`{"show":"christmas-2026","name":"Main","runner":"showmesh-audio","entries":[{"id":"e1","cue":"cue-c"}]}`,
		},
		{
			config.MediaPlaylistConfigKind,
			validMediaPlaylistBody("halloween-2026", "halloween-2026", "seq1", "node1"),
			validMediaPlaylistBody("christmas-2026", "christmas-2026", "seq2", "node1"),
		},
		{config.ShowSurfaceConfigKind, validSurfaceBodyNDI, inChristmas(validSurfaceBodyNDI)},
	}
	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
			token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
			gap := &gapIdentity{Service: svc}
			opts := Options{Clock: fixedClock(testNow), Logger: testLogger()}
			competitor := New(mediaPlaylistTestDeps(svc, st), opts)
			api := New(mediaPlaylistTestDeps(gap, st), opts)

			mustPutShow(t, competitor, token, "halloween-2026", `{"name":"Halloween 2026"}`)
			mustPutShow(t, competitor, token, "christmas-2026", `{"name":"Christmas 2026"}`)
			mustDeclareNode(t, st, "render-01")
			putBackgroundAudioAsset(t, st, "halloween-2026", "seq1", "node1", "asset-halloween")
			putBackgroundAudioAsset(t, st, "christmas-2026", "seq2", "node1", "asset-christmas")
			mustPutConfigForRace(t, competitor, token, "show.action/action-h", validShowActionFPPBody)
			mustPutConfigForRace(t, competitor, token, "show.action/action-c", validShowActionFPPBodyChristmas)
			mustPutConfigForRace(t, competitor, token, "show.cue/cue-h", validCueBody)
			mustPutConfigForRace(t, competitor, token, "show.cue/cue-c", cueChristmas)

			assertStored := func(path string, revision float64) {
				t.Helper()
				_, raw := doRequest(t, competitor.Handler, http.MethodGet, "/api/v1/config/"+path, map[string]string{"Authorization": "Bearer " + token})
				got := decodeMap(t, raw)
				payload, _ := got["payload"].(map[string]any)
				if got["revision"] != revision || payload["show"] != "halloween-2026" {
					t.Errorf("stored %s = revision %v in show %v, want revision %v in halloween-2026", path, got["revision"], payload["show"], revision)
				}
				if n := countConfigWriteAudits(t, st, path); n != int(revision) {
					t.Errorf("audit entries for %s = %d, want %v", path, n, revision)
				}
			}

			raced := tt.kind + "/raced"
			gap.inGap = func() { mustPutConfigForRace(t, competitor, token, raced, tt.halloween) }
			status, problem := putConfigForRace(t, api, token, raced, tt.christmas, nil)
			if gap.inGap != nil {
				t.Fatal("the competing save never ran")
			}
			if status != http.StatusBadRequest || problem["type"] != showConfigValidationProblemTypes[config.ValidationCodeCrossShowReference] {
				t.Fatalf("raced save: status = %d, type = %v, want the 400 show refusal; body: %v", status, problem["type"], problem)
			}
			assertStored(raced, 1)

			// The refusal must read exactly as it does with no race.
			_, unraced := putConfigForRace(t, competitor, token, raced, tt.christmas, nil)
			for _, field := range []string{"status", "type", "title", "detail"} {
				if problem[field] != unraced[field] {
					t.Errorf("raced %s = %v, want %v", field, problem[field], unraced[field])
				}
			}

			gap.inGap = func() { mustPutConfigForRace(t, competitor, token, raced, tt.halloween) }
			status, problem = putConfigForRace(t, api, token, raced, tt.halloween, map[string]string{"If-Match": `"1"`})
			if status != http.StatusConflict || problem["type"] != ProblemTypeConfigRevisionPreconditionFailed {
				t.Errorf("If-Match made stale in the gap: status = %d, type = %v, want the 409 version conflict", status, problem["type"])
			}
			assertStored(raced, 2)
		})
	}
}

func TestSurfaceSaveRacingANodeChangePushesTheVacatedNode(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	gap := &gapIdentity{Service: svc}
	pub := &fakeRenderPublisher{}
	deps := showObjectsTestDeps(gap, st)
	deps.RenderPublisher = pub
	opts := Options{Clock: fixedClock(testNow), Logger: testLogger()}
	competitor := New(showObjectsTestDeps(svc, st), opts)
	api := New(deps, opts)

	for _, node := range []string{"render-01", "render-02", "render-03"} {
		mustDeclareNode(t, st, node)
	}
	mustPutShow(t, competitor, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	onNode := func(node string) string { return strings.Replace(validSurfaceBodyNDI, "render-01", node, 1) }
	putSurfaceBody(t, competitor, token, onNode("render-01"))

	gap.inGap = func() { putSurfaceBody(t, competitor, token, onNode("render-02")) }
	putSurfaceBody(t, api, token, onNode("render-03"))

	waitForPublishCount(t, pub, "fppconnect.configure", 2)
	got := fppConnectConfigureTargetNodeIDs(t, pub)
	sort.Strings(got)
	if strings.Join(got, ",") != "render-02,render-03" {
		t.Fatalf("pushed nodes = %v, want render-03 and the node it left, render-02", got)
	}
}

func TestSurfaceSaveRacingAGeometryChangeReappliesTheRunningSurface(t *testing.T) {
	renderCommandConfirmDeadline = 50 * time.Millisecond
	renderCommandPollInterval = 5 * time.Millisecond
	api, st, pub, live, token := surfaceEditFixture(t)
	defer func() {
		api.h.surfaceReapplyWG.Wait()
		renderCommandConfirmDeadline = 15 * time.Second
		renderCommandPollInterval = 250 * time.Millisecond
	}()
	svc := api.h.deps.Identity
	competitor := New(showObjectsTestDeps(svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})

	putSurfaceBody(t, competitor, token, validSurfaceBodyNDI)
	live.obs = []observation.Observation{surfacePipelineStateObs("render-01", "garage", "running", testNow, testNow)}

	api.h.deps.Identity = &gapIdentity{Service: svc, inGap: func() {
		putSurfaceBody(t, competitor, token, strings.Replace(validSurfaceBodyNDI, `"frameRate": 40`, `"frameRate": 20`, 1))
	}}
	putSurfaceBody(t, api, token, validSurfaceBodyNDI)
	waitForPublishCount(t, pub, "render.surface.apply", 1)
	if got := renderApplyPublishes(pub)[0].Payload.Params["frameRate"]; got != float64(40) {
		t.Errorf("re-applied frameRate = %v, want 40", got)
	}
}

func TestDeletedSurfaceCanBeCreatedAgainInAnotherShow(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	api := New(showObjectsTestDeps(svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	mustDeclareNode(t, st, "render-01")
	mustPutShow(t, api, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutShow(t, api, token, "christmas-2026", `{"name":"Christmas 2026"}`)
	putSurfaceBody(t, api, token, validSurfaceBodyNDI)
	req := newJSONRequest(t, http.MethodDelete, "/api/v1/config/show.surface/garage", `{"confirm":true}`, map[string]string{"Authorization": "Bearer " + token})
	if resp, body := doRawRequest(t, api.Handler, req); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204; body: %s", resp.StatusCode, body)
	}
	putSurfaceBody(t, api, token, strings.Replace(validSurfaceBodyNDI, "halloween-2026", "christmas-2026", 1))
}

func TestSurfaceSaveSucceedsWhenThePreviousNodeCannotBeRead(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	var logBuf bytes.Buffer
	api := New(showObjectsTestDeps(svc, st), Options{Clock: fixedClock(testNow), Logger: slog.New(slog.NewTextHandler(&logBuf, nil))})
	mustDeclareNode(t, st, "render-01")
	mustPutShow(t, api, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	err := st.InTx(context.Background(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
			Kind: config.ShowSurfaceConfigKind, ObjectID: "garage", Revision: 1, PayloadJSON: `{"show":"halloween-2026","node":5}`, Source: "test",
		}); err != nil {
			return err
		}
		_, err := tx.ActivateConfigRevision(ctx, config.ShowSurfaceConfigKind, "garage", 1)
		return err
	})
	if err != nil {
		t.Fatalf("store an unreadable surface: %v", err)
	}

	putSurfaceBody(t, api, token, validSurfaceBodyNDI)
	if !strings.Contains(logBuf.String(), "will not be pushed") || !strings.Contains(logBuf.String(), "garage") {
		t.Errorf("log = %q, want the skipped-push warning naming garage", logBuf.String())
	}
}

func TestPlaylistSaveRacingAnotherPlaylistsClaimIsRefused(t *testing.T) {
	fppPlaylist := func(cue string) string {
		return `{
			"show": "halloween-2026", "name": "Main", "runner": "fpp",
			"fpp": {"instanceUuid": "u-` + cue + `", "playlistName": "p", "playlistHash": "` + playlistHash64 + `"},
			"entries": [{"id": "e1", "cue": "` + cue + `", "fpp": {"section": "main", "position": 0, "expectedSequenceFilename": "Thriller.fseq"}}]
		}`
	}
	audioPlaylist := func(cue string) string {
		return `{"show":"halloween-2026","name":"Audio","runner":"showmesh-audio","entries":[{"id":"e1","cue":"` + cue + `"}]}`
	}
	tests := []struct {
		name          string
		body          func(cue string) string
		wantStatus    int
		wantType      string
		wantInMessage []string
	}{
		{"one sequence filename for two cues", fppPlaylist, http.StatusBadRequest, ProblemTypeSequenceFilenameClaimDuplicate, []string{"cue-a", "cue-b", "Thriller.fseq"}},
		{"two showmesh-audio playlists in one show", audioPlaylist, http.StatusConflict, ProblemTypeConflict, []string{"first", "second"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
			token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
			gap := &gapIdentity{Service: svc}
			opts := Options{Clock: fixedClock(testNow), Logger: testLogger()}
			competitor := New(assetManifestTestDeps(t, svc, st), opts)
			api := New(assetManifestTestDeps(t, gap, st), opts)
			mustPutShow(t, competitor, token, "halloween-2026", `{"name":"Halloween 2026"}`)
			mustPutCue(t, competitor, token, "cue-a", validCueBody)
			mustPutCue(t, competitor, token, "cue-b", validCueBody)

			gap.inGap = func() { mustPutConfigForRace(t, competitor, token, "show.playlist/first", tt.body("cue-a")) }
			status, problem := putConfigForRace(t, api, token, "show.playlist/second", tt.body("cue-b"), nil)
			if gap.inGap != nil {
				t.Fatal("the competing save never ran")
			}
			if status != tt.wantStatus || problem["type"] != tt.wantType {
				t.Fatalf("raced save: status = %d, type = %v, want %d %s; body: %v", status, problem["type"], tt.wantStatus, tt.wantType, problem)
			}
			detail, _ := problem["detail"].(string)
			if !containsAllSubstrings(detail, tt.wantInMessage...) {
				t.Errorf("detail = %q, want it to name %v", detail, tt.wantInMessage)
			}
			if _, err := st.GetConfigObject(context.Background(), config.ShowPlaylistConfigKind, "second"); !errors.Is(err, store.ErrConfigObjectNotFound) {
				t.Errorf("read refused playlist: err = %v, want not found", err)
			}
			if n := countConfigWriteAudits(t, st, "show.playlist/second"); n != 0 {
				t.Errorf("audit entries for the refused save = %d, want 0", n)
			}

			// The refusal must read exactly as it does with no race.
			_, unraced := putConfigForRace(t, competitor, token, "show.playlist/second", tt.body("cue-b"), nil)
			for _, field := range []string{"status", "type", "title", "detail"} {
				if problem[field] != unraced[field] {
					t.Errorf("raced %s = %v, want %v", field, problem[field], unraced[field])
				}
			}
			mustPutConfigForRace(t, competitor, token, "show.playlist/first", tt.body("cue-a"))
		})
	}
}
