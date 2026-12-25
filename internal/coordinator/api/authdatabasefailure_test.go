package api

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
)

// authAuditRecorder counts audit entries itself, because the store under
// test is closed and could not hold them.
type authAuditRecorder struct {
	identity.Service
	mu      sync.Mutex
	entries []identity.AuditEntry
}

func (r *authAuditRecorder) WriteAudit(_ context.Context, e identity.AuditEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	return nil
}

func (r *authAuditRecorder) recorded() []identity.AuditEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]identity.AuditEntry(nil), r.entries...)
}

type authDatabaseFixture struct {
	st         *store.Store
	audit      *authAuditRecorder
	api        *API
	clock      *fakeLoginClock
	sleeps     *recordingSleep
	logs       *strings.Builder
	principal  identity.Principal
	credential map[string]map[string]string
}

func newAuthDatabaseFixture(t *testing.T, opts Options) *authDatabaseFixture {
	t.Helper()
	ctx := context.Background()
	f := &authDatabaseFixture{clock: &fakeLoginClock{t: testNow}, sleeps: &recordingSleep{}, logs: &strings.Builder{}}
	dir := t.TempDir()
	st, err := openTestStore(ctx, filepath.Join(dir, "db"), nil, store.WithClock(f.clock.now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f.st = st
	f.audit = &authAuditRecorder{Service: identity.NewService(st, f.clock.now, filepath.Join(dir, "data"), identity.WithLogger(testLogger()))}

	f.principal = mustCreatePrincipal(t, f.audit, "operator-1", identity.RoleAdmin)
	_, secret, err := f.audit.CreateSession(ctx, f.principal.ID, f.principal.Name, "phone", "", testNow)
	if err != nil {
		t.Fatal(err)
	}
	f.credential = map[string]map[string]string{
		"token":   bearer(mustIssueToken(t, f.audit, f.principal.ID)),
		"session": {"Cookie": sessionCookieName + "=" + secret, "Sec-Fetch-Site": "same-origin"},
	}

	opts.Clock, opts.Logger = f.clock.now, slogTestLogger(f.logs)
	f.api = New(authTestDeps(f.audit), opts)
	f.api.h.loginLimiter.sleep = f.sleeps.fn
	return f
}

func (f *authDatabaseFixture) closeDatabase(t *testing.T) {
	t.Helper()
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
}

func (f *authDatabaseFixture) send(t *testing.T, method, path string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	return doRawRequest(t, f.api.Handler, newJSONRequest(t, method, path, `{"idempotencyKey":"key-1"}`, headers))
}

func (f *authDatabaseFixture) delay(t *testing.T) time.Duration {
	t.Helper()
	return f.api.h.loginLimiter.currentDelay(loginSource(newJSONRequest(t, http.MethodGet, "/", "", nil)))
}

func assertSignInNotChecked(t *testing.T, resp *http.Response, body []byte) {
	t.Helper()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body: %s", resp.StatusCode, body)
	}
	m := decodeMap(t, body)
	if m["type"] == ProblemTypeUnauthorized {
		t.Errorf("type = %v, want anything but unauthorized", m["type"])
	}
	detail, _ := m["detail"].(string)
	if want := "The coordinator could not check your sign-in because its database did not answer. Try again in a moment."; detail != want {
		t.Errorf("detail = %q, want %q", detail, want)
	}
	if v := copycheck.Check(detail); len(v) != 0 || utf8.RuneCountInString(detail) > 160 {
		t.Errorf("detail %q breaks the operator copy rules: %v", detail, v)
	}
}

// A valid credential the database could not look up is refused with 503 on
// every route that needs it, and is never treated as a failed sign-in.
func TestAuthDatabaseFailureIsNotAnInvalidCredential(t *testing.T) {
	routes := []struct {
		name, method, path string
		closeReads         bool
	}{
		{"session check", http.MethodGet, "/api/v1/session", false},
		{"scoped read", http.MethodGet, "/api/v1/principals", false},
		{"any-scope read", http.MethodGet, "/api/v1/config/show.action", false},
		{"write", http.MethodPost, "/api/v1/emergency-stop/stop", false},
		{"closed read", http.MethodGet, "/api/v1/nodes", true},
	}
	for _, form := range []string{"token", "session"} {
		for _, route := range routes {
			t.Run(form+"/"+route.name, func(t *testing.T) {
				f := newAuthDatabaseFixture(t, Options{CloseReads: route.closeReads})
				f.api.h.loginLimiter.recordFailure(loginSource(newJSONRequest(t, http.MethodGet, "/", "", nil)))
				before := f.delay(t)
				f.closeDatabase(t)

				resp, body := f.send(t, route.method, route.path, f.credential[form])

				if n, _ := f.sleeps.calls(); n != 0 {
					t.Errorf("the request was delayed %d times, want 0", n)
				}
				if got := f.audit.recorded(); len(got) != 0 {
					t.Errorf("audit entries = %+v, want none", got)
				}
				if after := f.delay(t); after != before {
					t.Errorf("the address's delay went from %v to %v, want no change", before, after)
				}
				assertSignInNotChecked(t, resp, body)
			})
		}
	}
}

func TestAuthDatabaseFailureLeavesOpenReadsAnswering(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run(form, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			f.closeDatabase(t)
			resp, body := f.send(t, http.MethodGet, "/api/v1/nodes", f.credential[form])
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status = %d, want 200; body: %s", resp.StatusCode, body)
			}
			if got := f.audit.recorded(); len(got) != 0 {
				t.Errorf("audit entries = %+v, want none", got)
			}
			if d := f.delay(t); d != 0 {
				t.Errorf("delay = %v, want 0", d)
			}
		})
	}
}

func TestAuthDatabaseFailureIsLoggedOnceAMinute(t *testing.T) {
	f := newAuthDatabaseFixture(t, Options{})
	f.closeDatabase(t)
	const line = "could not check a credential"
	for range 3 {
		f.send(t, http.MethodGet, "/api/v1/nodes", f.credential["token"])
	}
	if n := strings.Count(f.logs.String(), line); n != 1 {
		t.Errorf("warnings after three requests = %d, want 1; log: %s", n, f.logs)
	}
	f.clock.t = testNow.Add(time.Minute)
	f.send(t, http.MethodGet, "/api/v1/nodes", f.credential["token"])
	if n := strings.Count(f.logs.String(), line); n != 2 {
		t.Errorf("warnings a minute later = %d, want 2; log: %s", n, f.logs)
	}
}

// A caller that hung up cancels its own lookup, which says nothing about the
// credential or the database.
func TestAuthCancelledRequestIsNotAFailedSignIn(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run(form, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			req := newJSONRequest(t, http.MethodGet, "/api/v1/principals", "", f.credential[form]).WithContext(ctx)
			resp, body := doRawRequest(t, f.api.Handler, req)
			if got := f.audit.recorded(); len(got) != 0 {
				t.Errorf("audit entries = %+v, want none", got)
			}
			if d := f.delay(t); d != 0 {
				t.Errorf("delay = %v, want 0", d)
			}
			if strings.Contains(f.logs.String(), "could not check a credential") {
				t.Errorf("a cancelled request was logged as a database failure: %s", f.logs)
			}
			assertSignInNotChecked(t, resp, body)
		})
	}
}

func TestAuthInvalidCredentialIsStillAuditedAndDelayed(t *testing.T) {
	for _, tc := range []struct {
		name, form, reason string
		advance            time.Duration
		headers            map[string]string
	}{
		{name: "wrong token", form: "token", reason: "invalid_token", headers: bearer(identity.TokenPrefix + "wrong")},
		{name: "unknown session", form: "session", reason: "invalid_session", headers: map[string]string{"Cookie": sessionCookieName + "=wrong"}},
		{name: "expired session", form: "session", reason: "invalid_session", advance: identity.SessionMaxIdle + time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			f.clock.t = testNow.Add(tc.advance)
			headers := tc.headers
			if headers == nil {
				headers = f.credential[tc.form]
			}
			for i := range 2 {
				resp, body := f.send(t, http.MethodGet, "/api/v1/principals", headers)
				if resp.StatusCode != http.StatusUnauthorized || decodeMap(t, body)["type"] != ProblemTypeUnauthorized {
					t.Fatalf("request %d: status = %d, want 401 unauthorized; body: %s", i, resp.StatusCode, body)
				}
			}
			entries := f.audit.recorded()
			if len(entries) != 2 {
				t.Fatalf("audit entries = %+v, want one per request", entries)
			}
			e := entries[0]
			if e.Kind != identity.AuditAuthFail || e.Action != "credential.resolve" || string(e.Form) != tc.form || e.Params["reason"] != tc.reason {
				t.Errorf("audit entry = %+v, want a %s credential.resolve failure with reason %s", e, tc.form, tc.reason)
			}
			if n, _ := f.sleeps.calls(); n != 1 {
				t.Errorf("delays = %d, want 1, on the second request", n)
			}
			if f.delay(t) == 0 {
				t.Error("the failures were not counted against the address")
			}
			if resp, body := f.send(t, http.MethodGet, "/api/v1/nodes", headers); resp.StatusCode != http.StatusOK {
				t.Errorf("open read status = %d, want 200; body: %s", resp.StatusCode, body)
			}
		})
	}
}

func TestAuthDatabaseFailureWithNoCredentialIsUnchanged(t *testing.T) {
	f := newAuthDatabaseFixture(t, Options{})
	f.closeDatabase(t)
	for path, want := range map[string]int{
		"/api/v1/principals": http.StatusUnauthorized,
		"/api/v1/session":    http.StatusOK,
		"/api/v1/nodes":      http.StatusOK,
	} {
		if resp, body := f.send(t, http.MethodGet, path, nil); resp.StatusCode != want {
			t.Errorf("%s: status = %d, want %d; body: %s", path, resp.StatusCode, want, body)
		}
	}
	if got := f.audit.recorded(); len(got) != 0 {
		t.Errorf("audit entries = %+v, want none", got)
	}
}
