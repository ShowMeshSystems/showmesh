package api

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
)

// authAuditRecorder counts audit entries itself, because the store under
// test is closed and could not hold them.
type authAuditRecorder struct {
	identity.Service
	hasAnyErr error
	// stall, when set, holds every credential check until it is closed,
	// ignoring the context, and then reports the credential as valid.
	stall   chan struct{}
	checks  atomic.Int32
	mu      sync.Mutex
	entries []identity.AuditEntry
}

func (r *authAuditRecorder) check(real func() (identity.Authenticated, error)) (identity.Authenticated, error) {
	r.checks.Add(1)
	if r.stall != nil {
		<-r.stall
		return identity.Authenticated{Principal: identity.Principal{ID: "late", Role: identity.RoleAdmin}, Form: identity.FormToken}, nil
	}
	return real()
}

func (r *authAuditRecorder) AuthenticateToken(ctx context.Context, token string) (identity.Authenticated, error) {
	return r.check(func() (identity.Authenticated, error) { return r.Service.AuthenticateToken(ctx, token) })
}

func (r *authAuditRecorder) AuthenticateSession(ctx context.Context, secret string, now time.Time) (identity.Authenticated, error) {
	return r.check(func() (identity.Authenticated, error) { return r.Service.AuthenticateSession(ctx, secret, now) })
}

func (r *authAuditRecorder) RevalidateToken(ctx context.Context, token string) (identity.Authenticated, error) {
	return r.check(func() (identity.Authenticated, error) { return r.Service.RevalidateToken(ctx, token) })
}

func (r *authAuditRecorder) RevalidateSession(ctx context.Context, secret string, now time.Time) (identity.Authenticated, error) {
	return r.check(func() (identity.Authenticated, error) { return r.Service.RevalidateSession(ctx, secret, now) })
}

func (r *authAuditRecorder) HasAnyPrincipal(ctx context.Context) (bool, error) {
	if r.hasAnyErr != nil {
		return false, r.hasAnyErr
	}
	return r.Service.HasAnyPrincipal(ctx)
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
	db         *sql.DB
	dataDir    string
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
	f.dataDir = filepath.Join(dir, "data")
	f.audit = &authAuditRecorder{Service: identity.NewService(st, f.clock.now, f.dataDir, identity.WithLogger(testLogger()))}
	if f.db, err = sql.Open("sqlite", filepath.Join(dir, "db", testStoreFileName)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.db.Close() })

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
		{"closed stream", http.MethodGet, "/api/v1/stream", true},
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

func (f *authDatabaseFixture) renameTable(t *testing.T, from, to string) {
	t.Helper()
	if _, err := f.db.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
		t.Fatal(err)
	}
}

// A stream stays open while its credential cannot be checked, and a
// credential revoked meanwhile closes it at the first check that works.
func TestStreamRevalidationSurvivesADatabaseFailure(t *testing.T) {
	for _, form := range []identity.CredentialForm{identity.FormToken, identity.FormSession} {
		for _, revoked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/revoked=%v", form, revoked), func(t *testing.T) {
				ctx := context.Background()
				f := newAuthDatabaseFixture(t, Options{})
				secret := strings.TrimPrefix(f.credential["token"]["Authorization"], "Bearer ")
				if form == identity.FormSession {
					secret = strings.TrimPrefix(f.credential["session"]["Cookie"], sessionCookieName+"=")
				}
				id, sub := f.api.Hub.subscribe(false, &streamCredential{form: form, secret: secret})
				defer f.api.Hub.unsubscribe(id)

				f.renameTable(t, "principals", "principals_away")
				for range 3 {
					f.api.Hub.revalidateSubscribers(ctx, testNow)
				}
				select {
				case reason := <-sub.reset:
					t.Fatalf("the stream was closed with %q while the database could not be read", reason)
				default:
				}
				if n := strings.Count(f.logs.String(), "could not check a stream's credential"); n != 1 {
					t.Errorf("warnings after three failed checks = %d, want 1; log: %s", n, f.logs)
				}

				f.renameTable(t, "principals_away", "principals")
				if revoked {
					if err := f.audit.RevokeAllSessions(ctx, f.principal.ID); err != nil {
						t.Fatal(err)
					}
				}
				f.api.Hub.revalidateSubscribers(ctx, testNow)
				select {
				case reason := <-sub.reset:
					if !revoked || reason != "credential_invalidated" {
						t.Errorf("the stream was closed with %q, revoked = %v", reason, revoked)
					}
				default:
					if revoked {
						t.Error("the stream stayed open after its credential was revoked and the database answered")
					}
				}
			})
		}
	}
}

// The account check alone failing must never read as "first setup needed".
func TestGetSessionNeverClaimsBootstrapAfterAFailedAccountRead(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run("signed in with a "+form, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			f.audit.hasAnyErr = errors.New("disk I/O error")
			resp, body := f.send(t, http.MethodGet, "/api/v1/session", f.credential[form])
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", resp.StatusCode, body)
			}
			if m := decodeMap(t, body); m["authenticated"] != true || m["bootstrapRequired"] != false {
				t.Errorf("authenticated = %v, bootstrapRequired = %v, want true and false", m["authenticated"], m["bootstrapRequired"])
			}
		})
	}
	for name, headers := range map[string]map[string]string{
		"no credential":      nil,
		"invalid credential": bearer(identity.TokenPrefix + "wrong"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			f.audit.hasAnyErr = errors.New("disk I/O error")
			resp, body := f.send(t, http.MethodGet, "/api/v1/session", headers)
			assertSignInNotChecked(t, resp, body)
		})
	}
}

// A database failure never lets a bootstrap claim through, whichever read or
// write it hits.
func TestBootstrapClaimIsRefusedWhenTheDatabaseFails(t *testing.T) {
	claim := func(t *testing.T, f *authDatabaseFixture, code string) (*http.Response, []byte) {
		t.Helper()
		return doRawRequest(t, f.api.Handler, newJSONRequest(t, http.MethodPost, "/api/v1/bootstrap",
			`{"code":"`+code+`","name":"intruder","password":"a-strong-password-1","deviceLabel":"x"}`,
			map[string]string{"Sec-Fetch-Site": "same-origin"}))
	}
	assertRefused := func(t *testing.T, resp *http.Response, body []byte, want int) {
		t.Helper()
		if resp.StatusCode != want {
			t.Errorf("status = %d, want %d; body: %s", resp.StatusCode, want, body)
		}
		if len(resp.Cookies()) != 0 {
			t.Errorf("a refused claim set cookies: %v", resp.Cookies())
		}
	}
	accounts := func(t *testing.T, f *authDatabaseFixture) int {
		t.Helper()
		var n int
		if err := f.db.QueryRow("SELECT count(*) FROM principals").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("account check fails and an account exists", func(t *testing.T) {
		f := newAuthDatabaseFixture(t, Options{})
		before := accounts(t, f)
		f.renameTable(t, "principals", "principals_away")
		if err := f.audit.EnsureBootstrap(context.Background()); err == nil {
			t.Error("EnsureBootstrap succeeded without reading the accounts")
		}
		if _, err := os.Stat(filepath.Join(f.dataDir, identity.BootstrapFileName)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a bootstrap code was issued after a failed account read: %v", err)
		}
		f.renameTable(t, "principals_away", "principals")
		f.audit.hasAnyErr = errors.New("disk I/O error")
		resp, body := claim(t, f, "guess")
		assertRefused(t, resp, body, http.StatusUnauthorized)
		if after := accounts(t, f); after != before {
			t.Errorf("accounts went from %d to %d", before, after)
		}
	})
	for _, table := range []string{"bootstrap", "principals"} {
		t.Run("the "+table+" table cannot be used", func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			if _, err := f.db.Exec("DELETE FROM principals"); err != nil {
				t.Fatal(err)
			}
			mustEnsureBootstrap(t, f.audit)
			code := readBootstrapCode(t, f.dataDir)
			f.renameTable(t, table, "away")
			resp, body := claim(t, f, code)
			assertRefused(t, resp, body, http.StatusInternalServerError)
			f.renameTable(t, "away", table)
			if n := accounts(t, f); n != 0 {
				t.Errorf("accounts = %d, want 0", n)
			}
		})
	}
}

// subscribeStreams opens n subscriptions that all hold the token.
func (f *authDatabaseFixture) subscribeStreams(t *testing.T, n int) {
	t.Helper()
	cred := &streamCredential{form: identity.FormToken, secret: strings.TrimPrefix(f.credential["token"]["Authorization"], "Bearer ")}
	for range n {
		id, _ := f.api.Hub.subscribe(false, cred)
		t.Cleanup(func() { f.api.Hub.unsubscribe(id) })
	}
}

func TestStreamRevalidationStopsThePassAtTheFirstFailedRead(t *testing.T) {
	f := newAuthDatabaseFixture(t, Options{})
	f.subscribeStreams(t, 5)
	f.renameTable(t, "principals", "principals_away")
	for pass := int32(1); pass <= 2; pass++ {
		f.api.Hub.revalidateSubscribers(context.Background(), testNow)
		if n := f.audit.checks.Load(); n != pass {
			t.Fatalf("checks after pass %d = %d, want one per pass", pass, n)
		}
	}
	f.renameTable(t, "principals_away", "principals")
	f.audit.checks.Store(0)
	f.api.Hub.revalidateSubscribers(context.Background(), testNow)
	if n := f.audit.checks.Load(); n != 5 {
		t.Errorf("checks once the database answers = %d, want 5", n)
	}
}

func TestStreamRevalidationPassHasADeadline(t *testing.T) {
	f := newAuthDatabaseFixture(t, Options{})
	f.subscribeStreams(t, 5)
	synctest.Test(t, func(t *testing.T) {
		stall := make(chan struct{})
		f.audit.stall = stall
		time.AfterFunc(time.Minute, func() { close(stall) })
		start := time.Now()
		f.api.Hub.revalidateSubscribers(context.Background(), testNow)
		if took := time.Since(start); took != 2*time.Second {
			t.Errorf("a pass over a stalled database took %v, want 2s", took)
		}
		if n := f.audit.checks.Load(); n != 1 {
			t.Errorf("checks = %d, want 1", n)
		}
		time.Sleep(time.Minute)
	})
}

// A stream opened while its credential could not be checked still carries
// that credential, so the first working check can close it.
func TestStreamOpenedDuringADatabaseFailureIsCheckedLater(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run(form, func(t *testing.T) {
			ctx := context.Background()
			f := newAuthDatabaseFixture(t, Options{})
			srv := httptest.NewServer(f.api.Handler)
			defer srv.Close()
			f.renameTable(t, "principals", "principals_away")

			req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/stream", nil)
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range f.credential[form] {
				req.Header.Set(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			r := bufio.NewReader(resp.Body)
			if event, data := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
				t.Fatalf("first event = %q, want stream.start; data: %s", event, data)
			}
			checks := f.audit.checks.Load()
			f.api.Hub.revalidateSubscribers(ctx, testNow)
			if n := f.audit.checks.Load() - checks; n != 1 {
				t.Fatalf("checks of the open stream = %d, want 1", n)
			}

			f.renameTable(t, "principals_away", "principals")
			f.api.Hub.revalidateSubscribers(ctx, testNow)
			if err := f.audit.RevokeAllSessions(ctx, f.principal.ID); err != nil {
				t.Fatal(err)
			}
			f.api.Hub.revalidateSubscribers(ctx, testNow)
			event, data := readEventWithTimeout(t, r, 5*time.Second)
			if event != "stream.reset" || !strings.Contains(data, "credential_invalidated") {
				t.Errorf("event = %q, data = %s, want one credential_invalidated reset", event, data)
			}
		})
	}
}

// The read ignores its deadline and later reports a valid credential: the
// request is refused on time and the late answer signs nobody in.
func TestAuthStalledReadIsRefusedInsideTheLimit(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run(form, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			synctest.Test(t, func(t *testing.T) {
				stall := make(chan struct{})
				f.audit.stall = stall
				time.AfterFunc(time.Minute, func() { close(stall) })
				start := time.Now()
				resp, body := f.send(t, http.MethodGet, "/api/v1/principals", f.credential[form])
				if took := time.Since(start); took != credentialReadLimit {
					t.Errorf("the request took %v, want %v", took, credentialReadLimit)
				}
				assertSignInNotChecked(t, resp, body)
				time.Sleep(time.Minute)
				if got := f.audit.recorded(); len(got) != 0 {
					t.Errorf("audit entries = %+v, want none", got)
				}
				if d := f.delay(t); d != 0 {
					t.Errorf("delay = %v, want 0", d)
				}
			})
		})
	}
}

// The store's only connection is held by a write, so the real credential
// read waits for it.
func TestAuthReadBlockedInTheStoreGivesUpAtTheLimit(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run(form, func(t *testing.T) {
			f := newAuthDatabaseFixture(t, Options{})
			held, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				_ = f.audit.AuditedWrite(context.Background(), func(context.Context, *store.Tx) (identity.AuditEntry, error) {
					close(held)
					<-release
					return identity.AuditEntry{}, errors.New("roll back")
				})
			}()
			<-held
			timer := time.AfterFunc(5*time.Second, func() { close(release) })
			req := newJSONRequest(t, http.MethodGet, "/api/v1/principals", "", f.credential[form])
			ac, failure := resolveCredential(context.Background(), f.audit, req, testNow, 50*time.Millisecond, testLogger())
			if timer.Stop() {
				close(release)
			} else {
				t.Error("the read waited until the store was released")
			}
			<-done
			if ac.ok || ac.result != (identity.Authenticated{}) {
				t.Errorf("signed in as %+v, want nobody", ac.result)
			}
			if !errors.Is(ac.notChecked, identity.ErrCredentialNotChecked) || failure != nil {
				t.Errorf("notChecked = %v, failure = %+v, want only ErrCredentialNotChecked", ac.notChecked, failure)
			}
		})
	}
}

// A credential that is not valid gets an unchecked stream the same frames as
// a stream with no credential, until the first working check closes it.
func TestStreamOpenedWithAnInvalidCredentialDuringADatabaseFailure(t *testing.T) {
	for _, form := range []string{"token", "session"} {
		t.Run(form, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			f := newAuthDatabaseFixture(t, Options{StreamTickInterval: time.Hour, StreamKeepaliveInterval: time.Hour})
			go f.api.Hub.Run(ctx)
			srv := httptest.NewServer(f.api.Handler)
			// Close waits for open streams, so end them first.
			defer func() { cancel(); srv.Close() }()
			if err := f.audit.RevokeAllSessions(ctx, f.principal.ID); err != nil {
				t.Fatal(err)
			}
			f.renameTable(t, "principals", "principals_away")

			open := func(headers map[string]string) *bufio.Reader {
				t.Helper()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/stream", nil)
				if err != nil {
					t.Fatal(err)
				}
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = resp.Body.Close() })
				r := bufio.NewReader(resp.Body)
				if event, data := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
					t.Fatalf("first event = %q, want stream.start; data: %s", event, data)
				}
				return r
			}
			invalid, anonymous := open(f.credential[form]), open(nil)
			nodes := f.api.Hub.deps.Nodes.(*fakeNodeLister)
			assertSameFrame := func(views []inventory.NodeView, want string) {
				t.Helper()
				nodes.setViews(views)
				f.api.Hub.Notify()
				event, data := readEventWithTimeout(t, invalid, 5*time.Second)
				wantEvent, wantData := readEventWithTimeout(t, anonymous, 5*time.Second)
				if event != want || event != wantEvent || data != wantData {
					t.Fatalf("frames differ or are not %s: %q %s, without a credential %q %s", want, event, data, wantEvent, wantData)
				}
			}
			assertSameFrame([]inventory.NodeView{onlineNodeFixture(t)}, "node.changed")
			f.api.Hub.revalidateSubscribers(ctx, testNow)
			changed := onlineNodeFixture(t)
			changed.NodeID = "another-node"
			assertSameFrame([]inventory.NodeView{onlineNodeFixture(t), changed}, "node.changed")

			f.renameTable(t, "principals_away", "principals")
			f.api.Hub.revalidateSubscribers(ctx, testNow)
			event, data := readEventWithTimeout(t, invalid, 5*time.Second)
			if event != "stream.reset" || !strings.Contains(data, "credential_invalidated") {
				t.Errorf("event = %q, data = %s, want a credential_invalidated reset", event, data)
			}
		})
	}
}

func TestAuthCheckThatPanicsAfterTheLimitIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := &strings.Builder{}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		auth, err := checkCredential(ctx, slogTestLogger(logs), func(context.Context) (identity.Authenticated, error) {
			time.Sleep(time.Minute)
			panic("late failure")
		})
		if auth != (identity.Authenticated{}) || !errors.Is(err, identity.ErrCredentialNotChecked) {
			t.Errorf("result = %+v, %v, want nobody and ErrCredentialNotChecked", auth, err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := strings.Count(logs.String(), "late failure"); n != 1 {
			t.Errorf("log lines naming the panic = %d, want 1; log: %s", n, logs)
		}
	})
}

func TestAuthCheckThatPanicsInTimeReachesTheCaller(t *testing.T) {
	logs := &strings.Builder{}
	defer func() {
		if p := recover(); p != "prompt failure" {
			t.Errorf("recovered %v, want the check's own panic", p)
		}
		if logs.Len() != 0 {
			t.Errorf("a panic the caller received was also logged: %s", logs)
		}
	}()
	_, _ = checkCredential(context.Background(), slogTestLogger(logs), func(context.Context) (identity.Authenticated, error) {
		panic("prompt failure")
	})
}
