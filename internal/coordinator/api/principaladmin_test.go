package api

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/enrollment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
)

// barrierIdentity holds each administrator write until two have arrived, so
// two requests that both pass a lockout check both write.
type barrierIdentity struct {
	identity.Service
	mu      sync.Mutex
	arrived int
	both    chan struct{}
}

func (b *barrierIdentity) hold() {
	b.mu.Lock()
	b.arrived++
	if b.arrived == 2 {
		close(b.both)
	}
	b.mu.Unlock()
	select {
	case <-b.both:
	case <-time.After(500 * time.Millisecond):
	}
}

func (b *barrierIdentity) DeletePrincipal(ctx context.Context, id string) error {
	b.hold()
	return b.Service.DeletePrincipal(ctx, id)
}

func (b *barrierIdentity) SetDisabled(ctx context.Context, id string, disabled bool) (identity.Principal, error) {
	b.hold()
	return b.Service.SetDisabled(ctx, id, disabled)
}

func (b *barrierIdentity) SetRole(ctx context.Context, id string, role identity.Role) (identity.Principal, error) {
	b.hold()
	return b.Service.SetRole(ctx, id, role)
}

func (b *barrierIdentity) RevokeToken(ctx context.Context, id string) error {
	b.hold()
	return b.Service.RevokeToken(ctx, id)
}

func TestDeleteRacingAnotherAdministratorWriteKeepsOneAdministrator(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"disable", http.MethodPost, "/disable", ""},
		{"role change", http.MethodPut, "/role", `{"role":"viewer"}`},
		{"token revoke", http.MethodDelete, "/tokens/", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestIdentityService(t, fixedClock(testNow))
			// A signs in only with its token, so revoking it leaves A unable to.
			a, err := svc.CreatePrincipal(context.Background(), "admin-a", identity.KindMachine, identity.RoleAdmin, "")
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			aToken := mustIssueToken(t, svc, a.ID)
			b := mustCreatePrincipal(t, svc, "admin-b", identity.RoleAdmin)
			bToken := mustIssueToken(t, svc, b.ID)
			path := "/api/v1/principals/" + a.ID + tc.path
			if tc.path == "/tokens/" {
				tokens, err := svc.ListTokens(context.Background(), a.ID)
				if err != nil {
					t.Fatalf("list tokens: %v", err)
				}
				path += tokens[0].ID
			}
			barrier := &barrierIdentity{Service: svc, both: make(chan struct{})}
			api := New(authTestDeps(barrier), Options{Clock: fixedClock(testNow), Logger: testLogger()})

			requests := []*http.Request{
				newJSONRequest(t, http.MethodDelete, "/api/v1/principals/"+b.ID, `{"confirm":true}`, bearer(aToken)),
				newJSONRequest(t, tc.method, path, tc.body, bearer(bToken)),
			}
			statuses := make([]int, len(requests))
			var wg sync.WaitGroup
			for i, req := range requests {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, _ := doRawRequest(t, api.Handler, req)
					statuses[i] = resp.StatusCode
				}()
			}
			wg.Wait()

			refused := 0
			for _, status := range statuses {
				// 401 when the delete already removed this request's caller.
				if status == http.StatusConflict || status == http.StatusUnauthorized {
					refused++
				}
			}
			h := &handlers{deps: authTestDeps(svc)}
			locked, err := h.wouldLockOutAdministration(context.Background(), testNow, "", "")
			if err != nil {
				t.Fatalf("lockout check: %v", err)
			}
			if locked || refused != 1 {
				t.Fatalf("statuses = %v, locked out = %v; want one refusal and an administrator left", statuses, locked)
			}
		})
	}
}

// enrollNode redeems a code for render-01 and returns its account id.
func enrollNode(t *testing.T, h *enrollHarness) string {
	t.Helper()
	minted, _ := h.mint(t, `{"nodeId":"render-01"}`, http.StatusCreated)
	if resp, raw := h.redeem(t, minted.Code); resp.StatusCode != http.StatusOK {
		t.Fatalf("redeem: %d %s", resp.StatusCode, raw)
	}
	principals, err := h.ids.ListPrincipals(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, p := range principals {
		if p.Name == "render-01 agent" {
			return p.ID
		}
	}
	t.Fatal("no account for render-01")
	return ""
}

func brokerFilesText(t *testing.T, dir string) (passwd, acl string) {
	t.Helper()
	p, err := os.ReadFile(filepath.Join(dir, "passwd"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(filepath.Join(dir, "acl.generated.conf"))
	if err != nil {
		t.Fatal(err)
	}
	return string(p), string(a)
}

func TestDeletingANodeAccountRemovesItsBrokerLogin(t *testing.T) {
	dir := newBrokerConfigDir(t, "")
	h := newEnrollHarness(t, enrollment.Config{}, dir)
	id := enrollNode(t, h)
	before, _ := brokerFilesText(t, dir)

	if status, body := deletePrincipalRequest(t, h.api.Handler, id, `{"confirm":true}`, h.admin); status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", status, body)
	}
	passwd, acl := brokerFilesText(t, dir)
	if strings.Contains(passwd, "render-01:") || strings.Contains(acl, "user render-01") {
		t.Fatalf("broker login survived.\npasswd:\n%s\nacl:\n%s", passwd, acl)
	}
	for _, line := range strings.Split(before, "\n") {
		if !strings.HasPrefix(line, "render-01:") && !strings.Contains(passwd, line) {
			t.Errorf("fixed role line %q was lost", line)
		}
	}
}

func TestDeletingANodeAccountIsRefusedWhenBrokerFilesCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := newBrokerConfigDir(t, "")
	h := newEnrollHarness(t, enrollment.Config{}, dir)
	id := enrollNode(t, h)
	passwdBefore, aclBefore := brokerFilesText(t, dir)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	status, body := deletePrincipalRequest(t, h.api.Handler, id, `{"confirm":true}`, h.admin)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "was not deleted") || strings.Contains(body, dir) {
		t.Fatalf("delete: %d %s; want 503 with no path", status, body)
	}
	if _, err := h.ids.GetPrincipal(context.Background(), id); err != nil {
		t.Fatalf("account removed: %v", err)
	}
	if passwd, acl := brokerFilesText(t, dir); passwd != passwdBefore || acl != aclBefore {
		t.Fatal("broker files changed by a refused delete")
	}
}

// failPrincipalDelete makes the database refuse to delete any account.
func failPrincipalDelete(t *testing.T, storeDir string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(storeDir, "showmesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(context.Background(), `CREATE TRIGGER fail_delete BEFORE DELETE ON principals
		BEGIN SELECT RAISE(ABORT, 'injected delete failure'); END;`); err != nil {
		t.Fatal(err)
	}
}

func TestFailedAccountDeleteRestoresTheBrokerLogin(t *testing.T) {
	dir := newBrokerConfigDir(t, "")
	h := newEnrollHarness(t, enrollment.Config{}, dir)
	id := enrollNode(t, h)
	passwdBefore, aclBefore := brokerFilesText(t, dir)

	pending, _ := h.mint(t, `{"nodeId":"render-01","reenroll":true}`, http.StatusCreated)
	failPrincipalDelete(t, h.storeDir)

	if status, body := deletePrincipalRequest(t, h.api.Handler, id, `{"confirm":true}`, h.admin); status != http.StatusInternalServerError {
		t.Fatalf("delete: %d %s, want 500", status, body)
	}
	if states := h.listStates(t); states[pending.ID] != enrollment.StatePending {
		t.Errorf("code state = %q, want still pending", states[pending.ID])
	}
	if passwd, acl := brokerFilesText(t, dir); passwd != passwdBefore || acl != aclBefore {
		t.Fatal("broker files were not restored")
	}
}

func TestDeletingAPairingAccountNeverLetsTheClaimRecreateIt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deleteAs  string
		wantState string
	}{
		// Deleting behind the API leaves the pending entry for the claim to meet.
		{"account gone, pairing still pending", "service", fppPairingStateWaiting},
		{"deleted through the API", "api", fppPairingStateNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, setup, token := pairingAPI(t, fixedClock(testNow))
			secret := pairingSecret(7)
			_, body := doRawRequest(t, api.Handler, startPairingRequest(t, "bench-fpp", `{"code":"`+pairingCodeFor(t, secret)+`"}`, token))
			var started pairingStartForTest
			mustDecodeJSON(t, body, &started)
			if tc.deleteAs == "api" {
				if status, body := deletePrincipalRequest(t, api.Handler, started.PrincipalID, `{"confirm":true}`, bearer(token)); status != http.StatusNoContent {
					t.Fatalf("delete: %d %s", status, body)
				}
			} else if err := setup.svc.DeletePrincipal(context.Background(), started.PrincipalID); err != nil {
				t.Fatalf("delete: %v", err)
			}
			if got := pairingState(t, api, token); got != tc.wantState {
				t.Errorf("state after delete = %q, want %q", got, tc.wantState)
			}

			resp, body := doRawRequest(t, api.Handler, claimRequest(t, `{"secret":"`+secret+`"}`))
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("claim: %d %s, want 404", resp.StatusCode, body)
			}
			principals, err := setup.svc.ListPrincipals(context.Background())
			if err != nil || len(principals) != 1 {
				t.Fatalf("principals = %v (err %v), want only the administrator", principals, err)
			}
		})
	}
}

func TestDeletingAPairedAccountStopsItReadingPaired(t *testing.T) {
	api, _, token := pairingAPI(t, fixedClock(testNow))
	secret := pairingSecret(8)
	_, body := doRawRequest(t, api.Handler, startPairingRequest(t, "bench-fpp", `{"code":"`+pairingCodeFor(t, secret)+`"}`, token))
	var started pairingStartForTest
	mustDecodeJSON(t, body, &started)
	if resp, body := doRawRequest(t, api.Handler, claimRequest(t, `{"secret":"`+secret+`"}`)); resp.StatusCode != http.StatusOK {
		t.Fatalf("claim: %d %s", resp.StatusCode, body)
	}
	if status, body := deletePrincipalRequest(t, api.Handler, started.PrincipalID, `{"confirm":true}`, bearer(token)); status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", status, body)
	}
	if got := pairingState(t, api, token); got != fppPairingStateNone {
		t.Fatalf("state = %q, want %q", got, fppPairingStateNone)
	}
}

func TestDeletingAnAccountCancelsItsPendingEnrollmentCodes(t *testing.T) {
	h := newEnrollHarness(t, enrollment.Config{}, newBrokerConfigDir(t, ""))
	nodeAccount := enrollNode(t, h)
	other := mustCreatePrincipal(t, h.ids, "admin-2", identity.RoleAdmin)
	asOther := &enrollHarness{api: h.api, admin: bearer(mustIssueToken(t, h.ids, other.ID))}

	byOther, _ := asOther.mint(t, `{"nodeId":"render-02"}`, http.StatusCreated)
	forNode, _ := h.mint(t, `{"nodeId":"render-01","reenroll":true}`, http.StatusCreated)
	unrelated, _ := h.mint(t, `{"nodeId":"render-03"}`, http.StatusCreated)

	for _, tc := range []struct{ account, code, id string }{
		{other.ID, byOther.Code, byOther.ID},
		{nodeAccount, forNode.Code, forNode.ID},
	} {
		if status, body := deletePrincipalRequest(t, h.api.Handler, tc.account, `{"confirm":true}`, h.admin); status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", status, body)
		}
		if states := h.listStates(t); states[tc.id] != enrollment.StateCancelled || states[unrelated.ID] != enrollment.StatePending {
			t.Fatalf("states = %v, want %s cancelled and %s pending", states, tc.id, unrelated.ID)
		}
		if got := deleteOutcomeCancelled(t, h.ids, tc.account); !strings.Contains(got, tc.id) || strings.Contains(got, unrelated.ID) {
			t.Fatalf("audited cancelledIds = %s, want %s only", got, tc.id)
		}
		if resp, raw := h.redeem(t, tc.code); resp.StatusCode != http.StatusGone {
			t.Fatalf("redeem after delete: %d %s, want 410", resp.StatusCode, raw)
		}
	}
}

func TestDeletingAnAdministratorDropsThePairingsItOpened(t *testing.T) {
	api, setup, token := pairingAPI(t, fixedClock(testNow))
	other := mustCreatePrincipal(t, setup.svc, "admin-2", identity.RoleAdmin)
	secret := pairingSecret(9)
	resp, body := doRawRequest(t, api.Handler, startPairingRequest(t, "bench-fpp",
		`{"code":"`+pairingCodeFor(t, secret)+`"}`, mustIssueToken(t, setup.svc, other.ID)))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}

	if status, body := deletePrincipalRequest(t, api.Handler, other.ID, `{"confirm":true}`, bearer(token)); status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", status, body)
	}
	if got := pairingState(t, api, token); got != fppPairingStateNone {
		t.Errorf("state = %q, want %q", got, fppPairingStateNone)
	}
	if resp, body := doRawRequest(t, api.Handler, claimRequest(t, `{"secret":"`+secret+`"}`)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("claim: %d %s, want 404", resp.StatusCode, body)
	}
}

// A request authenticated before its account was deleted must leave nothing behind.
func TestStartingAsADeletedAccountOpensNothing(t *testing.T) {
	svc := newTestIdentityService(t, fixedClock(testNow))
	h := &handlers{deps: authTestDeps(svc), clock: fixedClock(testNow), logger: testLogger()}
	req := newJSONRequest(t, http.MethodPost, "/", "", nil)
	req = req.WithContext(withAuthContext(req.Context(), authContext{ok: true,
		result: identity.Authenticated{Principal: identity.Principal{ID: "gone"}}}))
	rec := httptest.NewRecorder()
	if _, ok := h.lockCallerAccount(rec, req, testNow); ok || rec.Code != http.StatusUnauthorized {
		t.Fatalf("ok = %v, status = %d; want refused with 401", ok, rec.Code)
	}
	if !h.principalAdminMu.TryLock() {
		t.Fatal("the lock was left held")
	}
}

// cancellingEnrollment cancels the caller's request just before the delete runs.
type cancellingEnrollment struct {
	NodeEnrollmentService
	cancel context.CancelFunc
}

func (c cancellingEnrollment) DeletePrincipal(ctx context.Context, id string, now time.Time) ([]string, error) {
	c.cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.NodeEnrollmentService.DeletePrincipal(ctx, id, now)
}

func TestDeleteFinishesAndRecordsItsOutcomeWhenTheRequestIsCancelled(t *testing.T) {
	dir := newBrokerConfigDir(t, "")
	h := newEnrollHarness(t, enrollment.Config{}, dir)
	id := enrollNode(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := h.deps
	deps.NodeEnrollment = cancellingEnrollment{deps.NodeEnrollment, cancel}
	api := New(deps, Options{Clock: h.clock.now, Logger: testLogger()})

	req := newJSONRequest(t, http.MethodDelete, "/api/v1/principals/"+id, `{"confirm":true}`, h.admin).WithContext(ctx)
	if resp, body := doRawRequest(t, api.Handler, req); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	if passwd, _ := brokerFilesText(t, dir); strings.Contains(passwd, "render-01:") {
		t.Error("broker login is live for a deleted account")
	}
	entries, err := h.ids.ListAudit(context.Background(), 0, 100)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	for _, e := range entries {
		if e.Action == "principal.delete" && e.Kind == identity.AuditOutcome && e.Outcome == "succeeded" {
			return
		}
	}
	t.Fatal("no succeeded outcome entry for the delete")
}

// heldBody blocks on its first read, after the request has been authenticated.
type heldBody struct {
	reading, release chan struct{}
	once             sync.Once
	data             io.Reader
}

func (b *heldBody) Read(p []byte) (int, error) {
	b.once.Do(func() {
		close(b.reading)
		<-b.release
	})
	return b.data.Read(p)
}

// holdBodyMidRequest sends req, runs meanwhile while its body is held, then
// releases the body and returns the response.
func holdBodyMidRequest(t *testing.T, api *API, req *http.Request, body string, meanwhile func()) *httptest.ResponseRecorder {
	t.Helper()
	held := &heldBody{reading: make(chan struct{}), release: make(chan struct{}), data: strings.NewReader(body)}
	req.Body = io.NopCloser(held)
	req.ContentLength = int64(len(body))
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		api.Handler.ServeHTTP(rec, req)
	}()
	select {
	case <-held.reading:
	case <-done:
		t.Fatalf("answered without reading the body: %d %s", rec.Code, rec.Body)
	}
	meanwhile()
	close(held.release)
	<-done
	return rec
}

// afterAuthentication runs do once token has authenticated, for requests whose
// handler reads no body to hold.
type afterAuthentication struct {
	identity.Service
	token string
	do    *func()
}

func (s afterAuthentication) AuthenticateToken(ctx context.Context, token string) (identity.Authenticated, error) {
	res, err := s.Service.AuthenticateToken(ctx, token)
	if token == s.token && *s.do != nil {
		do := *s.do
		*s.do = nil
		do()
	}
	return res, err
}

type callerLoses struct {
	name string
	do   func(ctx context.Context, ids identity.Service, caller string) error
}

var callerIsDeleted = callerLoses{"deleted", func(ctx context.Context, ids identity.Service, id string) error {
	return ids.DeletePrincipal(ctx, id)
}}

func TestARequestInFlightWhenItsCallerIsDeletedIsRefused(t *testing.T) {
	testCallerLosingAccessMidRequest(t, callerIsDeleted)
}

func TestARequestInFlightWhenItsCallerLosesAccessIsRefused(t *testing.T) {
	testCallerLosingAccessMidRequest(t,
		callerLoses{"disabled", func(ctx context.Context, ids identity.Service, id string) error {
			_, err := ids.SetDisabled(ctx, id, true)
			return err
		}},
		callerLoses{"demoted", func(ctx context.Context, ids identity.Service, id string) error {
			_, err := ids.SetRole(ctx, id, identity.RoleViewer)
			return err
		}},
		callerLoses{"password reset", func(ctx context.Context, ids identity.Service, id string) error {
			_, err := ids.SetPassword(ctx, id, "a-different-password")
			return err
		}},
	)
}

func testCallerLosingAccessMidRequest(t *testing.T, losses ...callerLoses) {
	t.Helper()
	code := pairingCodeFor(t, pairingSecret(5))
	const password = `{"password":"long-enough-password"}`
	// An empty body marks a handler that reads none.
	rows := []struct{ name, method, path, body string }{
		{"mint enrollment code", http.MethodPost, "/api/v1/node-enrollments", `{"nodeId":"render-09"}`},
		{"start pairing", http.MethodPost, "/api/v1/fpp/bench-fpp/pairing", `{"code":"` + code + `"}`},
		{"create account", http.MethodPost, "/api/v1/principals", `{"name":"late-admin","kind":"human","role":"admin","password":"long-enough-password"}`},
		{"issue token", http.MethodPost, "/api/v1/principals/{keeper}/tokens", `{"label":"late"}`},
		{"reset password", http.MethodPost, "/api/v1/principals/{keeper}/password", password},
		{"promote", http.MethodPut, "/api/v1/principals/{viewer}/role", `{"role":"admin"}`},
		{"set own role", http.MethodPut, "/api/v1/principals/{caller}/role", `{"role":"admin"}`},
		{"delete", http.MethodDelete, "/api/v1/principals/{viewer}", `{"confirm":true}`},
		{"enable", http.MethodPost, "/api/v1/principals/{off}/enable", ""},
		{"disable", http.MethodPost, "/api/v1/principals/{viewer}/disable", ""},
		{"revoke token", http.MethodDelete, "/api/v1/principals/{keeper}/tokens/{token}", ""},
	}
	for _, loss := range losses {
		for _, tc := range rows {
			t.Run(loss.name+"/"+tc.name, func(t *testing.T) {
				ctx := context.Background()
				h := newEnrollHarness(t, enrollment.Config{}, newBrokerConfigDir(t, ""))
				keeper, err := h.ids.AuthenticateToken(ctx, strings.TrimPrefix(h.admin["Authorization"], "Bearer "))
				if err != nil {
					t.Fatal(err)
				}
				caller := mustCreatePrincipal(t, h.ids, "admin-2", identity.RoleAdmin)
				callerToken := mustIssueToken(t, h.ids, caller.ID)
				viewer := mustCreatePrincipal(t, h.ids, "viewer-1", identity.RoleViewer)
				off := mustCreatePrincipal(t, h.ids, "off-1", identity.RoleViewer)
				if _, err := h.ids.SetDisabled(ctx, off.ID, true); err != nil {
					t.Fatal(err)
				}

				var hook func()
				deps := h.deps
				deps.FPP = &fakeFPPLister{views: []FPPInstanceView{{InstanceID: "bench-fpp", Endpoint: "http://fpp.invalid"}}}
				deps.Identity = afterAuthentication{h.ids, callerToken, &hook}
				api := New(deps, Options{Clock: h.clock.now, Logger: testLogger()})

				snapshot := func() string {
					principals, err := h.ids.ListPrincipals(ctx)
					if err != nil {
						t.Fatal(err)
					}
					tokens, err := h.ids.ListTokens(ctx, keeper.Principal.ID)
					if err != nil {
						t.Fatal(err)
					}
					out := fmt.Sprint(h.listStates(t), pairingState(t, api, strings.TrimPrefix(h.admin["Authorization"], "Bearer ")))
					for _, p := range principals {
						out += fmt.Sprintf(" %s/%s/%v/%d", p.Name, p.Role, p.Disabled, p.Generation)
					}
					for _, tok := range tokens {
						out += fmt.Sprintf(" %+v", tok)
					}
					return out
				}
				tokens, err := h.ids.ListTokens(ctx, keeper.Principal.ID)
				if err != nil {
					t.Fatal(err)
				}
				path := strings.NewReplacer("{keeper}", keeper.Principal.ID, "{caller}", caller.ID,
					"{viewer}", viewer.ID, "{off}", off.ID, "{token}", tokens[0].ID).Replace(tc.path)
				req := newJSONRequest(t, tc.method, path, "", bearer(callerToken))

				var before string
				lose := func() {
					if err := loss.do(ctx, h.ids, caller.ID); err != nil {
						t.Errorf("%s: %v", loss.name, err)
					}
					before = snapshot()
				}
				var rec *httptest.ResponseRecorder
				if tc.body == "" {
					hook = lose
					rec = httptest.NewRecorder()
					api.Handler.ServeHTTP(rec, req)
				} else {
					rec = holdBodyMidRequest(t, api, req, tc.body, lose)
				}

				if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "no longer has access, and nothing was changed") {
					t.Fatalf("status = %d, want the lost-access 401; body: %s", rec.Code, rec.Body)
				}
				if after := snapshot(); after != before {
					t.Errorf("state changed:\nbefore %s\nafter  %s", before, after)
				}
			})
		}
	}
}

func TestARedeemThatOutlivesItsCodeCannotRestoreADeletedNode(t *testing.T) {
	dir := newBrokerConfigDir(t, "")
	h := newEnrollHarness(t, enrollment.Config{}, dir)
	id := enrollNode(t, h)
	minted, _ := h.mint(t, `{"nodeId":"render-01","reenroll":true,"expiresInSeconds":60}`, http.StatusCreated)

	h.clock.t = testNow.Add(55 * time.Second)
	req := newJSONRequest(t, http.MethodPost, "/api/v1/node-enrollments/redeem", "", nil)
	rec := holdBodyMidRequest(t, h.api, req, `{"code":"`+minted.Code+`"}`, func() {
		h.clock.t = testNow.Add(61 * time.Second)
		if status, body := deletePrincipalRequest(t, h.api.Handler, id, `{"confirm":true}`, h.admin); status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", status, body)
		}
	})

	if rec.Code != http.StatusGone {
		t.Fatalf("redeem: %d %s, want 410", rec.Code, rec.Body)
	}
	if passwd, _ := brokerFilesText(t, dir); strings.Contains(passwd, "render-01:") {
		t.Error("the broker login is back")
	}
	principals, err := h.ids.ListPrincipals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range principals {
		if p.Name == "render-01 agent" {
			t.Error("the node account is back")
		}
	}
}

func TestAClaimThatOutlivesItsPairingIsRefused(t *testing.T) {
	clock := &movableClock{t: testNow}
	api, _, token := pairingAPI(t, clock.now)
	secret := pairingSecret(7)
	resp, body := doRawRequest(t, api.Handler, startPairingRequest(t, "bench-fpp", `{"code":"`+pairingCodeFor(t, secret)+`"}`, token))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}

	rec := holdBodyMidRequest(t, api, claimRequest(t, ""), `{"secret":"`+secret+`"}`, func() {
		clock.t = testNow.Add(24 * time.Hour)
	})

	if rec.Code != http.StatusNotFound {
		t.Fatalf("claim: %d %s, want 404", rec.Code, rec.Body)
	}
}

// waitUntilWaitingForALock returns once a goroutine inside fn is parked on a
// mutex.
func waitUntilWaitingForALock(t *testing.T, fn string) {
	t.Helper()
	buf := make([]byte, 1<<22)
	for giveUp := time.Now().Add(10 * time.Second); time.Now().Before(giveUp); runtime.Gosched() {
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if strings.Contains(g, "[sync.Mutex.Lock") && strings.Contains(g, fn) {
				return
			}
		}
	}
	t.Fatalf("%s never waited for a lock", fn)
}

// slowDelete holds a delete, and so the account lock, until release is closed.
type slowDelete struct {
	identity.Service
	started, release chan struct{}
}

func (s slowDelete) DeletePrincipal(ctx context.Context, id string) error {
	close(s.started)
	<-s.release
	return s.Service.DeletePrincipal(ctx, id)
}

func TestAClaimWaitingForTheAccountLockLeavesThePairingOpen(t *testing.T) {
	setup := newFPPCommandTestSetup(t, fixedClock(testNow))
	setup.fppLister.views = []FPPInstanceView{{InstanceID: "bench-fpp", Endpoint: "http://fpp.invalid"}}
	admin := mustCreatePrincipal(t, setup.svc, "admin-1", identity.RoleAdmin)
	token := mustIssueToken(t, setup.svc, admin.ID)
	other := mustCreatePrincipal(t, setup.svc, "unrelated", identity.RoleViewer)
	slow := slowDelete{setup.svc, make(chan struct{}), make(chan struct{})}
	deps := setup.deps()
	deps.Identity = slow
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})
	secret := pairingSecret(6)
	resp, body := doRawRequest(t, api.Handler, startPairingRequest(t, "bench-fpp", `{"code":"`+pairingCodeFor(t, secret)+`"}`, token))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}

	var wg sync.WaitGroup
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		wg.Add(1)
		go func() {
			defer wg.Done()
			api.Handler.ServeHTTP(rec, req)
		}()
		return rec
	}
	serve(newJSONRequest(t, http.MethodDelete, "/api/v1/principals/"+other.ID, `{"confirm":true}`, bearer(token)))
	<-slow.started
	claimed := serve(claimRequest(t, `{"secret":"`+secret+`"}`))
	waitUntilWaitingForALock(t, "handleClaimFPPPairing")
	if got := pairingState(t, api, token); got != fppPairingStateWaiting {
		t.Errorf("state = %q while the claim waits, want %q", got, fppPairingStateWaiting)
	}
	close(slow.release)
	wg.Wait()
	if claimed.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", claimed.Code, claimed.Body)
	}
}

func TestRedeemNeverDemotesTheLastAdministrator(t *testing.T) {
	h := newEnrollHarness(t, enrollment.Config{}, newBrokerConfigDir(t, ""))
	nodeAccount := enrollNode(t, h)
	ctx := context.Background()
	if _, err := h.ids.SetRole(ctx, nodeAccount, identity.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	asNode := &enrollHarness{api: h.api, admin: bearer(mustIssueToken(t, h.ids, nodeAccount))}
	minted, _ := asNode.mint(t, `{"nodeId":"render-01","reenroll":true}`, http.StatusCreated)
	principals, err := h.ids.ListPrincipals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var first string
	for _, p := range principals {
		if p.Name == "admin-1" {
			first = p.ID
		}
	}
	if status, body := deletePrincipalRequest(t, h.api.Handler, first, `{"confirm":true}`, asNode.admin); status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", status, body)
	}

	resp, raw := h.redeem(t, minted.Code)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(problemDetail(t, raw), "Make another account an administrator") {
		t.Fatalf("redeem: %d %s, want 409", resp.StatusCode, raw)
	}
	if p, err := h.ids.GetPrincipal(ctx, nodeAccount); err != nil || p.Role != identity.RoleAdmin {
		t.Fatalf("account = %+v, %v; want still admin", p, err)
	}

	mustIssueToken(t, h.ids, mustCreatePrincipal(t, h.ids, "admin-3", identity.RoleAdmin).ID)
	if resp, raw := h.redeem(t, minted.Code); resp.StatusCode != http.StatusOK {
		t.Fatalf("redeem with another administrator: %d %s", resp.StatusCode, raw)
	}
}

func deleteOutcomeCancelled(t *testing.T, ids identity.Service, account string) string {
	t.Helper()
	entries, err := ids.ListAudit(context.Background(), 0, 200)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	for _, e := range entries {
		if e.Action == "principal.delete" && e.Kind == identity.AuditOutcome && e.Target == account {
			return fmt.Sprint(e.Params["cancelledIds"])
		}
	}
	return ""
}
