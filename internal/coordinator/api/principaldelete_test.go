package api

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
)

func deletePrincipalRequest(t *testing.T, h http.Handler, id, body string, headers map[string]string) (int, string) {
	t.Helper()
	resp, out := doRawRequest(t, h, newJSONRequest(t, http.MethodDelete, "/api/v1/principals/"+id, body, headers))
	return resp.StatusCode, string(out)
}

func TestDeletePrincipalRevokesAccessAndFreesTheName(t *testing.T) {
	svc := newTestIdentityService(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	auth := bearer(mustIssueToken(t, svc, admin.ID))
	target := mustCreatePrincipal(t, svc, "leaving", identity.RoleAdmin)
	targetToken := mustIssueToken(t, svc, target.ID)
	api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	cookie := loginAndGetCookie(t, api.Handler, target.Name, testPassword)

	if status, body := deletePrincipalRequest(t, api.Handler, target.ID, `{"confirm":true}`, auth); status != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204; body: %s", status, body)
	}

	if resp, body := doRequest(t, api.Handler, http.MethodGet, "/api/v1/principals", bearer(targetToken)); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("deleted account's token: status = %d, want 401; body: %s", resp.StatusCode, body)
	}
	if resp, body := doRequest(t, api.Handler, http.MethodGet, "/api/v1/principals", map[string]string{"Cookie": sessionCookieName + "=" + cookie}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("deleted account's session: status = %d, want 401; body: %s", resp.StatusCode, body)
	}
	if status, body := deletePrincipalRequest(t, api.Handler, target.ID, `{"confirm":true}`, auth); status != http.StatusNotFound {
		t.Errorf("second delete status = %d, want 404; body: %s", status, body)
	}

	entries, err := svc.ListAudit(context.Background(), 0, 100)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	var dispatched, named bool
	for _, e := range entries {
		if e.Action == "principal.delete" && e.Target == target.ID && e.Kind == identity.AuditDispatch {
			dispatched = e.Params["name"] == "leaving" && e.PrincipalName == "admin-1"
		}
		if e.Action == "session.create" && e.PrincipalName == "leaving" {
			named = true
		}
	}
	if !dispatched || !named {
		t.Errorf("audit: delete entry = %v, earlier entry still named = %v; entries: %+v", dispatched, named, entries)
	}

	again := mustCreatePrincipal(t, svc, "leaving", identity.RoleViewer)
	if again.ID == target.ID {
		t.Errorf("recreated account reused id %s", again.ID)
	}
	tokens, err := svc.ListTokens(context.Background(), again.ID)
	if err != nil || len(tokens) != 0 {
		t.Errorf("recreated account tokens = %v (err %v), want none", tokens, err)
	}
	if _, err := svc.AuthenticateToken(context.Background(), targetToken); !errors.Is(err, identity.ErrInvalidCredential) {
		t.Errorf("old token after recreate: err = %v, want ErrInvalidCredential", err)
	}
}

func TestDeletePrincipalRefusals(t *testing.T) {
	svc := newTestIdentityService(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	auth := bearer(mustIssueToken(t, svc, admin.ID))
	viewer := mustCreatePrincipal(t, svc, "viewer-1", identity.RoleViewer)
	viewerAuth := bearer(mustIssueToken(t, svc, viewer.ID))
	if _, err := svc.EnsureReservedRecoveryPrincipal(context.Background()); err != nil {
		t.Fatalf("ensure reserved: %v", err)
	}
	api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})

	for _, tc := range []struct {
		name, id, body string
		headers        map[string]string
		status         int
		want           string
	}{
		{"no credential", viewer.ID, `{"confirm":true}`, nil, http.StatusUnauthorized, ""},
		{"no principal:write", admin.ID, `{"confirm":true}`, viewerAuth, http.StatusForbidden, ""},
		{"no body", viewer.ID, ``, auth, http.StatusBadRequest, "confirm"},
		{"confirm false", viewer.ID, `{"confirm":false}`, auth, http.StatusBadRequest, "confirm"},
		{"own account", admin.ID, `{"confirm":true}`, auth, http.StatusConflict, "Sign in as another administrator"},
		{"built-in account", identity.ReservedResolumeRecoveryPrincipalID, `{"confirm":true}`, auth, http.StatusBadRequest, "cannot be deleted"},
		{"unknown id", "no-such-id", `{"confirm":true}`, auth, http.StatusNotFound, "This account does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := deletePrincipalRequest(t, api.Handler, tc.id, tc.body, tc.headers)
			if status != tc.status || !strings.Contains(body, tc.want) {
				t.Fatalf("status = %d, want %d containing %q; body: %s", status, tc.status, tc.want, body)
			}
		})
	}
	all, err := svc.ListPrincipals(context.Background())
	if err != nil || len(all) != 3 {
		t.Fatalf("principals = %v (err %v), want all 3 left", all, err)
	}
}

// A caller whose account has a session but no password or token does not count
// as an administrator who can sign in.
func TestDeletePrincipalRefusesLastAdministratorWhoCanSignIn(t *testing.T) {
	svc := newTestIdentityService(t, fixedClock(testNow))
	caller, err := svc.CreatePrincipal(context.Background(), "session-only", identity.KindHuman, identity.RoleAdmin, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, secret, err := svc.CreateSession(context.Background(), caller.ID, caller.Name, "test", "", testNow)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	last := mustCreatePrincipal(t, svc, "last-admin", identity.RoleAdmin)
	api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})

	status, body := deletePrincipalRequest(t, api.Handler, last.ID, `{"confirm":true}`,
		map[string]string{"Cookie": sessionCookieName + "=" + secret, "Sec-Fetch-Site": "same-origin"})
	if status != http.StatusConflict || !strings.Contains(body, "last administrator who can sign in") {
		t.Fatalf("status = %d, want 409 lockout; body: %s", status, body)
	}
	if _, err := svc.GetPrincipal(context.Background(), last.ID); err != nil {
		t.Fatalf("last administrator was removed: %v", err)
	}
}

func TestDeletePrincipalAuditFailureLeavesAccount(t *testing.T) {
	svc, _, storeDir := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	auth := bearer(mustIssueToken(t, svc, admin.ID))
	target := mustCreatePrincipal(t, svc, "stays", identity.RoleViewer)
	targetToken := mustIssueToken(t, svc, target.ID)
	api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	installFailDispatchAuditTrigger(t, storeDir)

	if status, body := deletePrincipalRequest(t, api.Handler, target.ID, `{"confirm":true}`, auth); status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body: %s", status, body)
	}
	if _, err := svc.GetPrincipal(context.Background(), target.ID); err != nil {
		t.Fatalf("account removed despite audit failure: %v", err)
	}
	if _, err := svc.RevalidateToken(context.Background(), targetToken); err != nil {
		t.Fatalf("token removed despite audit failure: %v", err)
	}
}

// Deleting an account closes its open change stream the way disabling does.
func TestDeletePrincipalClosesOpenStream(t *testing.T) {
	svc := newTestIdentityService(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	auth := bearer(mustIssueToken(t, svc, admin.ID))
	target := mustCreatePrincipal(t, svc, "watching", identity.RoleOperator)
	targetToken := mustIssueToken(t, svc, target.ID)
	api := New(authTestDeps(svc), Options{
		Clock: fixedClock(testNow), Logger: testLogger(),
		StreamTickInterval: 10 * time.Millisecond, StreamKeepaliveInterval: time.Hour,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go api.Hub.Run(ctx)
	srv := httptest.NewServer(api.Handler)
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/stream", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+targetToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	if event, data := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
		t.Fatalf("first event = %q, want stream.start; data: %s", event, data)
	}

	if status, body := deletePrincipalRequest(t, api.Handler, target.ID, `{"confirm":true}`, auth); status != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204; body: %s", status, body)
	}
	event, data := readEventWithTimeout(t, r, 5*time.Second)
	if event != "stream.reset" || !strings.Contains(data, "credential_invalidated") {
		t.Fatalf("event = %q %s, want stream.reset credential_invalidated", event, data)
	}
}
