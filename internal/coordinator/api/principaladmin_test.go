package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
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
				if status == http.StatusConflict {
					refused++
				}
			}
			h := &handlers{deps: authTestDeps(svc)}
			locked, err := h.wouldLockOutAdministration(context.Background(), testNow, "", "")
			if err != nil {
				t.Fatalf("lockout check: %v", err)
			}
			if locked || refused != 1 {
				t.Fatalf("statuses = %v, locked out = %v; want one 409 and an administrator left", statuses, locked)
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

type failingDelete struct{ identity.Service }

func (failingDelete) DeletePrincipal(context.Context, string) error {
	return errors.New("simulated database failure")
}

func TestFailedAccountDeleteRestoresTheBrokerLogin(t *testing.T) {
	dir := newBrokerConfigDir(t, "")
	h := newEnrollHarness(t, enrollment.Config{}, dir)
	id := enrollNode(t, h)
	passwdBefore, aclBefore := brokerFilesText(t, dir)

	svc := enrollment.NewService(h.st, failingDelete{h.ids}, enrollment.NewBrokerFiles(dir), enrollment.Config{})
	if err := svc.DeletePrincipal(context.Background(), id); err == nil {
		t.Fatal("delete succeeded, want the database failure")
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

// cancellingEnrollment cancels the caller's request just before the delete runs.
type cancellingEnrollment struct {
	NodeEnrollmentService
	cancel context.CancelFunc
}

func (c cancellingEnrollment) DeletePrincipal(ctx context.Context, id string) error {
	c.cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.NodeEnrollmentService.DeletePrincipal(ctx, id)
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
