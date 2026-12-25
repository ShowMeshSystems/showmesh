package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// This file is Track F seam F2's own conformance coverage, following
// openapi_nightsession_test.go's exact pattern one file over: every
// schema this seam added is validated against a REAL response from a
// real coordinator wiring, never hand-built JSON.

func TestOpenAPINightLifecycleDocumentIsWellFormed(t *testing.T) {
	c := newOpenAPICompiler(t)
	for _, name := range []string{
		"NightReadinessCheck", "NightReadiness", "NightPhaseEvidence",
		"NightCue", "NightCues", "NightWithheldCommand", "NightSessionState", "NightSessionResponse",
		"NightCommandRequest", "NightCommandResult", "NightCommandResponse",
	} {
		compileSchema(t, c, name)
	}
}

// TestOpenAPINightLifecycleResponsesMatchRealResponses drives the full
// seven-command vocabulary against a real coordinator wiring and validates
// every response — including all three 409 refusal classes — against the
// schemas this seam added.
func TestOpenAPINightLifecycleResponsesMatchRealResponses(t *testing.T) {
	c := newOpenAPICompiler(t)
	api, _, token, _, obs := setupNightControlFixture(t, time.Hour)
	auth := map[string]string{"Authorization": "Bearer " + token}

	// GET with no session ever created.
	_, noneBody := doRequest(t, api.Handler, "GET", "/api/v1/night/session", nil)
	assertMatchesSchema(t, c, "NightSessionResponse", noneBody)

	setHealthyFPPReachable(obs, testNow)

	prepReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/prepare-site", `{}`, auth)
	prepResp, prepBody := doRawRequest(t, api.Handler, prepReq)
	if prepResp.StatusCode != http.StatusAccepted {
		t.Fatalf("prepare-site: status = %d, want 202; body: %s", prepResp.StatusCode, prepBody)
	}
	assertMatchesSchema(t, c, "NightCommandResponse", prepBody)

	readyReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/run-readiness", `{}`, auth)
	_, readyBody := doRawRequest(t, api.Handler, readyReq)
	assertMatchesSchema(t, c, "NightCommandResponse", readyBody)

	preshowReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/start-preshow", `{}`, auth)
	_, preshowBody := doRawRequest(t, api.Handler, preshowReq)
	assertMatchesSchema(t, c, "NightCommandResponse", preshowBody)

	_, curBody := doRequest(t, api.Handler, "GET", "/api/v1/night/session", nil)
	assertMatchesSchema(t, c, "NightSessionResponse", curBody)

	startReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/start-night", `{}`, auth)
	_, startBody := doRawRequest(t, api.Handler, startReq)
	assertMatchesSchema(t, c, "NightCommandResponse", startBody)

	finalReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/request-final-show", `{}`, auth)
	_, finalBody := doRawRequest(t, api.Handler, finalReq)
	assertMatchesSchema(t, c, "NightCommandResponse", finalBody)

	fadeReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/fade-out-night", `{}`, auth)
	_, fadeBody := doRawRequest(t, api.Handler, fadeReq)
	assertMatchesSchema(t, c, "NightCommandResponse", fadeBody)

	powerReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/power-down-presentation", `{}`, auth)
	_, powerBody := doRawRequest(t, api.Handler, powerReq)
	assertMatchesSchema(t, c, "NightCommandResponse", powerBody)

	byIDReq, byIDBody := doRequest(t, api.Handler, "GET", "/api/v1/night/sessions/"+mustDecodeSessionID(t, curBody), nil)
	if byIDReq.StatusCode != http.StatusOK {
		t.Fatalf("GET night/sessions/{id}: status = %d, want 200; body: %s", byIDReq.StatusCode, byIDBody)
	}
	assertMatchesSchema(t, c, "NightSessionResponse", byIDBody)

	notFoundReq, notFoundBody := doRequest(t, api.Handler, "GET", "/api/v1/night/sessions/no-such-session", nil)
	if notFoundReq.StatusCode != http.StatusNotFound {
		t.Fatalf("GET night/sessions/{id} (unknown): status = %d, want 404; body: %s", notFoundReq.StatusCode, notFoundBody)
	}
	assertMatchesSchema(t, c, "Problem", notFoundBody)

	// The three 409 refusal classes.
	notReadyReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/run-readiness", `{}`, auth)
	notReadyResp, notReadyBody := doRawRequest(t, api.Handler, notReadyReq)
	if notReadyResp.StatusCode != http.StatusConflict {
		t.Fatalf("run-readiness after stopped: status = %d, want 409; body: %s", notReadyResp.StatusCode, notReadyBody)
	}
	assertMatchesSchema(t, c, "Problem", notReadyBody)

	stateRejectedReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/start-night", `{}`, auth)
	stateRejectedResp, stateRejectedBody := doRawRequest(t, api.Handler, stateRejectedReq)
	if stateRejectedResp.StatusCode != http.StatusConflict {
		t.Fatalf("start-night after stopped: status = %d, want 409; body: %s", stateRejectedResp.StatusCode, stateRejectedBody)
	}
	assertMatchesSchema(t, c, "Problem", stateRejectedBody)

	unsupportedReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/not-a-command", `{}`, auth)
	unsupportedResp, unsupportedBody := doRawRequest(t, api.Handler, unsupportedReq)
	if unsupportedResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unsupported command: status = %d, want 400; body: %s", unsupportedResp.StatusCode, unsupportedBody)
	}
	assertMatchesSchema(t, c, "Problem", unsupportedBody)

	endSessionReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/end-session", `{}`, auth)
	endSessionResp, endSessionBody := doRawRequest(t, api.Handler, endSessionReq)
	if endSessionResp.StatusCode != http.StatusAccepted {
		t.Fatalf("end-session: status = %d, want 202; body: %s", endSessionResp.StatusCode, endSessionBody)
	}
	assertMatchesSchema(t, c, "NightCommandResponse", endSessionBody)
}

// TestOpenAPINightAuditUnavailableResponseMatchesRealResponse proved the
// 503 fail-closed response (finding 9) against a real fail-audit trigger
// until ADR-024 decision 11 was amended 2026-08-26 (owner ruling): this
// endpoint no longer refuses on an audit-store failure, so this now
// proves the replacement behavior's response still matches
// NightCommandResponse (a normal `202`, not a `Problem`), with
// attributionDegraded true, following openapi_fppcommand_test.go's own
// precedent for this shape.
func TestOpenAPINightAuditUnavailableResponseMatchesRealResponse(t *testing.T) {
	c := newOpenAPICompiler(t)
	svc, st, storeDir := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	adminToken := mustIssueToken(t, svc, admin.ID)
	operator := mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator)
	opToken := mustIssueToken(t, svc, operator.ID)

	deps, _ := nightControlTestDeps(svc, st)
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger(), NightReadinessMaxAge: time.Hour})

	mustPutShow(t, api, adminToken, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutShowAction(t, api, adminToken, "lighting-fade-out", validShowActionFPPBody)
	mustCreateNightSessionAsset(t, st, "halloween-2026", "resting-loop", "player-01")
	mustPutNightSession(t, api, adminToken, "halloween-main", validNightSessionBody)
	mustActivateNightSession(t, api, adminToken, "halloween-main")
	installFailAuditTrigger(t, storeDir)

	req := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/prepare-site", `{}`, map[string]string{"Authorization": "Bearer " + opToken})
	resp, body := doRawRequest(t, api.Handler, req)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prepare-site with a failing audit write: status = %d, want 202 (ADR-024 decision 11 amended "+
			"2026-08-26: audit unavailability never blocks a night command); body: %s", resp.StatusCode, body)
	}
	assertMatchesSchema(t, c, "NightCommandResponse", body)

	m := decodeMap(t, body)
	cmd, _ := m["command"].(map[string]any)
	if cmd["attributionDegraded"] != true {
		t.Errorf("command.attributionDegraded = %v, want true", cmd["attributionDegraded"])
	}
}

// TestOpenAPINightCueResponseMatchesRealResponse drives a real
// dispatched-and-unconfirmed outbox row through the real store and
// asserts the GET response reports it distinctly from "failed".
func TestOpenAPINightCueResponseMatchesRealResponse(t *testing.T) {
	c := newOpenAPICompiler(t)
	api, st, token, _, obs := setupNightControlFixture(t, time.Hour)
	auth := map[string]string{"Authorization": "Bearer " + token}
	setHealthyFPPReachable(obs, testNow)

	prepReq := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/prepare-site", `{}`, auth)
	_, prepBody := doRawRequest(t, api.Handler, prepReq)
	assertMatchesSchema(t, c, "NightCommandResponse", prepBody)

	rec, ok, err := st.GetCurrentNightSession(context.Background())
	if !ok || err != nil {
		t.Fatalf("get current night session: ok=%v err=%v", ok, err)
	}

	// validNightSessionBody's own enterShow cue is "lighting-fade" — mark
	// it dispatched and confirmed directly in the store, matching what
	// nightDispatchAndPersistCue itself writes, without depending on the
	// night loop's own tick timing.
	rev := int64(1)
	dispatched := testNow
	resolved := testNow.Add(time.Second)
	if err := st.InsertNightCueOutboxRow(context.Background(), store.NightCueOutboxRecord{
		ID: "row-1", SessionID: rec.ID, Cycle: rec.Cycle, Phase: nightPhaseEnterShow, CueName: "lighting-fade",
		ActionRevision: rev, State: nightCueStateResolved, DispatchedAt: &dispatched, ResolvedAt: &resolved,
		Outcome: nightCueOutcomeUnconfirmed, OutcomeReason: "no confirming evidence arrived",
	}, testNow); err != nil {
		t.Fatalf("insert night cue outbox row: %v", err)
	}

	_, body := doRequest(t, api.Handler, "GET", "/api/v1/night/session", nil)
	assertMatchesSchema(t, c, "NightSessionResponse", body)

	var resp struct {
		Session struct {
			Cues struct {
				State  string `json:"state"`
				Reason string `json:"reason"`
				Cues   []struct {
					Name           string  `json:"name"`
					Phase          string  `json:"phase"`
					State          string  `json:"state"`
					Outcome        string  `json:"outcome"`
					Reason         string  `json:"reason"`
					ActionRevision *int64  `json:"actionRevision"`
					DispatchedAt   *string `json:"dispatchedAt"`
					ResolvedAt     *string `json:"resolvedAt"`
				} `json:"cues"`
			} `json:"cues"`
		} `json:"session"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Session.Cues.State != "recorded" {
		t.Fatalf("cues.state = %q, want %q; reason=%q", resp.Session.Cues.State, "recorded", resp.Session.Cues.Reason)
	}
	if len(resp.Session.Cues.Cues) != 1 {
		t.Fatalf("cues = %#v, want exactly the one configured cue", resp.Session.Cues.Cues)
	}
	got := resp.Session.Cues.Cues[0]
	if got.Name != "lighting-fade" || got.Phase != nightPhaseEnterShow {
		t.Fatalf("cue identity = %q/%q, want lighting-fade/%s", got.Name, got.Phase, nightPhaseEnterShow)
	}
	// The point of decision 3: state says the dispatch completed, outcome
	// says it was never confirmed — and outcome must read "unconfirmed",
	// never "failed", so a monitoring gap does not read as a broken cue.
	if got.State != nightCueStateResolved {
		t.Fatalf("cue state = %q, want %q", got.State, nightCueStateResolved)
	}
	if got.Outcome != nightCueOutcomeUnconfirmed {
		t.Fatalf("cue outcome = %q, want %q (never %q)", got.Outcome, nightCueOutcomeUnconfirmed, nightCueOutcomeFailed)
	}
	if got.ActionRevision == nil || *got.ActionRevision != rev {
		t.Fatalf("cue actionRevision = %v, want %d", got.ActionRevision, rev)
	}
	if got.DispatchedAt == nil || got.ResolvedAt == nil {
		t.Fatalf("cue timestamps = dispatchedAt=%v resolvedAt=%v, want both present", got.DispatchedAt, got.ResolvedAt)
	}
}

// mustDecodeSessionID pulls "session":{"id":"..."} out of a
// NightSessionResponse body without importing v1 (this test package
// already does; kept local and minimal rather than adding a shared helper
// for one call site).
func mustDecodeSessionID(t *testing.T, body []byte) string {
	t.Helper()
	var resp struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode session id: %v", err)
	}
	if resp.Session.ID == "" {
		t.Fatalf("session id is empty in body: %s", body)
	}
	return resp.Session.ID
}
