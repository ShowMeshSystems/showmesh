package identity

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type credentialCheck struct {
	service   Service
	clock     *fakeClock
	db        *sql.DB
	principal Principal
	secret    string
	check     map[string]func(ctx context.Context, secret string) (Authenticated, error)
}

// forEachCredentialCheck runs fn for the authenticate and revalidate methods
// of both credential forms, each over its own database.
func forEachCredentialCheck(t *testing.T, fn func(t *testing.T, form CredentialForm, c credentialCheck, check func(context.Context, string) (Authenticated, error))) {
	for _, form := range []CredentialForm{FormToken, FormSession} {
		for _, method := range []string{"authenticate", "revalidate"} {
			t.Run(string(form)+"/"+method, func(t *testing.T) {
				ctx := context.Background()
				c := credentialCheck{clock: &fakeClock{t: mustTime(t, "2026-01-01T00:00:00Z")}}
				service, _, dataDir := newTestService(t, c.clock)
				c.service = service
				p, err := service.CreatePrincipal(ctx, "operator", KindHuman, RoleOperator, "password")
				if err != nil {
					t.Fatal(err)
				}
				c.principal = p
				if form == FormToken {
					expires := c.clock.now().Add(48 * time.Hour)
					tok, err := service.IssueToken(ctx, p.ID, "cli", &expires)
					if err != nil {
						t.Fatal(err)
					}
					c.secret = tok.Value
					c.check = map[string]func(context.Context, string) (Authenticated, error){
						"authenticate": service.AuthenticateToken, "revalidate": service.RevalidateToken,
					}
				} else {
					_, secret, err := service.CreateSession(ctx, p.ID, p.Name, "phone", "", c.clock.now())
					if err != nil {
						t.Fatal(err)
					}
					c.secret = secret
					c.check = map[string]func(context.Context, string) (Authenticated, error){
						"authenticate": func(ctx context.Context, s string) (Authenticated, error) {
							return service.AuthenticateSession(ctx, s, c.clock.now())
						},
						"revalidate": func(ctx context.Context, s string) (Authenticated, error) {
							return service.RevalidateSession(ctx, s, c.clock.now())
						},
					}
				}
				c.db, err = sql.Open("sqlite", filepath.Join(filepath.Dir(dataDir), "db", "showmesh.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = c.db.Close() })
				if _, err := c.check[method](ctx, c.secret); err != nil {
					t.Fatalf("the credential is not valid during setup: %v", err)
				}
				fn(t, form, c, c.check[method])
			})
		}
	}
}

func assertNotChecked(t *testing.T, got Authenticated, err error) {
	t.Helper()
	if !errors.Is(err, ErrCredentialNotChecked) {
		t.Errorf("error = %v, want ErrCredentialNotChecked", err)
	}
	if errors.Is(err, ErrInvalidCredential) || errors.Is(err, ErrDisabled) {
		t.Errorf("error = %v, also says the credential is not valid", err)
	}
	if got != (Authenticated{}) {
		t.Errorf("authenticated as %+v, want nobody", got)
	}
}

func TestCredentialNotCheckedWhenTheDatabaseFails(t *testing.T) {
	forEachCredentialCheck(t, func(t *testing.T, form CredentialForm, c credentialCheck, check func(context.Context, string) (Authenticated, error)) {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		got, err := check(cancelled, c.secret)
		assertNotChecked(t, got, err)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want it to keep its cause", err)
		}

		// The credential row reads; the account it belongs to does not.
		rename(t, c.db, "principals", "principals_away")
		got, err = check(context.Background(), c.secret)
		assertNotChecked(t, got, err)
		rename(t, c.db, "principals_away", "principals")

		rename(t, c.db, map[CredentialForm]string{FormToken: "principal_tokens", FormSession: "principal_sessions"}[form], "away")
		got, err = check(context.Background(), c.secret)
		assertNotChecked(t, got, err)
	})
}

func rename(t *testing.T, db *sql.DB, from, to string) {
	t.Helper()
	if _, err := db.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidCredentialIsNeverReportedAsNotChecked(t *testing.T) {
	invalid := map[string]func(t *testing.T, c *credentialCheck){
		"unknown":   func(_ *testing.T, c *credentialCheck) { c.secret += "x" },
		"empty":     func(_ *testing.T, c *credentialCheck) { c.secret = "" },
		"malformed": func(_ *testing.T, c *credentialCheck) { c.secret = "\x00\xff'; --" },
		"expired":   func(_ *testing.T, c *credentialCheck) { c.clock.advance(SessionMaxIdle + time.Hour) },
		"old generation": func(t *testing.T, c *credentialCheck) {
			if err := c.service.RevokeAllSessions(context.Background(), c.principal.ID); err != nil {
				t.Fatal(err)
			}
		},
		"disabled": func(t *testing.T, c *credentialCheck) {
			if _, err := c.service.SetDisabled(context.Background(), c.principal.ID, true); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, spoil := range invalid {
		t.Run(name, func(t *testing.T) {
			forEachCredentialCheck(t, func(t *testing.T, form CredentialForm, c credentialCheck, check func(context.Context, string) (Authenticated, error)) {
				spoil(t, &c)
				got, err := check(context.Background(), c.secret)
				want := ErrInvalidCredential
				if name == "disabled" && form == FormSession {
					want = ErrDisabled
				}
				if !errors.Is(err, want) || errors.Is(err, ErrCredentialNotChecked) {
					t.Errorf("error = %v, want only %v", err, want)
				}
				if got != (Authenticated{}) {
					t.Errorf("authenticated as %+v, want nobody", got)
				}
			})
		})
	}
}
