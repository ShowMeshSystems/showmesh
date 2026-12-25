package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
)

// An administrator whose only token no longer signs in is not one who can
// keep administration reachable.
func TestLockoutCheckIgnoresATokenThatNoLongerSignsIn(t *testing.T) {
	stale := map[string]func(context.Context, identity.Service, string) error{
		"promoted to administrator": func(ctx context.Context, ids identity.Service, id string) error {
			_, err := ids.SetRole(ctx, id, identity.RoleAdmin)
			return err
		},
		"disabled then enabled": func(ctx context.Context, ids identity.Service, id string) error {
			if _, err := ids.SetRole(ctx, id, identity.RoleAdmin); err != nil {
				return err
			}
			// Issued after the promotion, so only the disable makes it stale.
			if _, err := ids.IssueToken(ctx, id, "after promotion", nil); err != nil {
				return err
			}
			if _, err := ids.SetDisabled(ctx, id, true); err != nil {
				return err
			}
			_, err := ids.SetDisabled(ctx, id, false)
			return err
		},
	}
	writes := []struct{ name, method, path, body string }{
		{"demote", http.MethodPut, "/role", `{"role":"viewer"}`},
		{"disable", http.MethodPost, "/disable", ""},
		{"revoke token", http.MethodDelete, "/tokens/", ""},
	}
	for how, makeStale := range stale {
		for _, tc := range writes {
			t.Run(how+"/"+tc.name, func(t *testing.T) {
				ctx := context.Background()
				svc := newTestIdentityService(t, fixedClock(testNow))
				// Both sign in with tokens only.
				admin, err := svc.CreatePrincipal(ctx, "admin", identity.KindMachine, identity.RoleAdmin, "")
				if err != nil {
					t.Fatal(err)
				}
				adminToken := mustIssueToken(t, svc, admin.ID)
				other, err := svc.CreatePrincipal(ctx, "other", identity.KindMachine, identity.RoleViewer, "")
				if err != nil {
					t.Fatal(err)
				}
				otherToken := mustIssueToken(t, svc, other.ID)
				if err := makeStale(ctx, svc, other.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := svc.AuthenticateToken(ctx, otherToken); err == nil {
					t.Fatal("the other account's token still signs in")
				}
				path := "/api/v1/principals/" + admin.ID + tc.path
				if tc.name == "revoke token" {
					tokens, err := svc.ListTokens(ctx, admin.ID)
					if err != nil {
						t.Fatal(err)
					}
					path += tokens[0].ID
				}
				api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})
				send := func() (int, []byte) {
					resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, tc.method, path, tc.body, bearer(adminToken)))
					return resp.StatusCode, body
				}

				if status, body := send(); status != http.StatusConflict {
					t.Fatalf("status = %d, want 409; body: %s", status, body)
				}
				mustIssueToken(t, svc, other.ID)
				if status, body := send(); status >= http.StatusMultipleChoices {
					t.Fatalf("with a working token for the other administrator: %d %s", status, body)
				}
			})
		}
	}
}
