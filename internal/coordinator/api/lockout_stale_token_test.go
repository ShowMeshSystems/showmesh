package api

import (
	"context"
	"fmt"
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

// Setting the role an account already has must leave its tokens working.
func TestSettingTheSameAdministratorRoleAgainKeepsTokensWorking(t *testing.T) {
	for _, admins := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d token-only administrators", admins), func(t *testing.T) {
			ctx := context.Background()
			svc := newTestIdentityService(t, fixedClock(testNow))
			var ids, tokens []string
			for i := range admins {
				p, err := svc.CreatePrincipal(ctx, fmt.Sprintf("admin-%d", i), identity.KindMachine, identity.RoleAdmin, "")
				if err != nil {
					t.Fatal(err)
				}
				ids, tokens = append(ids, p.ID), append(tokens, mustIssueToken(t, svc, p.ID))
			}
			api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})
			setOwnRole := func(i int, role string) {
				t.Helper()
				resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPut,
					"/api/v1/principals/"+ids[i]+"/role", `{"role":"`+role+`"}`, bearer(tokens[i])))
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("set role: %d %s", resp.StatusCode, body)
				}
			}
			keeper := admins - 1
			if admins == 2 {
				setOwnRole(0, "viewer")
			}
			setOwnRole(keeper, "admin")

			if _, err := svc.AuthenticateToken(ctx, tokens[keeper]); err != nil {
				t.Fatalf("the remaining administrator cannot sign in: %v", err)
			}
		})
	}
}

func TestDeleteLockoutIgnoresATokenThatNoLongerSignsIn(t *testing.T) {
	ctx := context.Background()
	svc := newTestIdentityService(t, fixedClock(testNow))
	// A session is not counted as a way back in, so this caller is not either.
	caller, err := svc.CreatePrincipal(ctx, "session-only", identity.KindHuman, identity.RoleAdmin, "")
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := svc.CreateSession(ctx, caller.ID, caller.Name, "test", "", testNow)
	if err != nil {
		t.Fatal(err)
	}
	working := mustCreatePrincipal(t, svc, "working", identity.RoleAdmin)
	other, err := svc.CreatePrincipal(ctx, "other", identity.KindMachine, identity.RoleViewer, "")
	if err != nil {
		t.Fatal(err)
	}
	mustIssueToken(t, svc, other.ID)
	if _, err := svc.SetRole(ctx, other.ID, identity.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	api := New(authTestDeps(svc), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	headers := map[string]string{"Cookie": sessionCookieName + "=" + secret, "Sec-Fetch-Site": "same-origin"}

	if status, body := deletePrincipalRequest(t, api.Handler, working.ID, `{"confirm":true}`, headers); status != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body: %s", status, body)
	}
	mustIssueToken(t, svc, other.ID)
	if status, body := deletePrincipalRequest(t, api.Handler, working.ID, `{"confirm":true}`, headers); status != http.StatusNoContent {
		t.Fatalf("with a working token for the other administrator: %d %s", status, body)
	}
}
