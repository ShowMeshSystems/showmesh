package identity

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// fakeLastUsedStore counts writes, then runs before (if set) and falls
// through to the real store only when before returns nil.
type fakeLastUsedStore struct {
	st     *store.Store
	before func(ctx context.Context) error

	mu     sync.Mutex
	writes int
}

func (f *fakeLastUsedStore) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}

func (f *fakeLastUsedStore) enter(ctx context.Context) error {
	f.mu.Lock()
	f.writes++
	f.mu.Unlock()
	if f.before != nil {
		return f.before(ctx)
	}
	return nil
}

func (f *fakeLastUsedStore) TouchToken(ctx context.Context, id string, now time.Time) error {
	if err := f.enter(ctx); err != nil {
		return err
	}
	return f.st.TouchToken(ctx, id, now)
}

func (f *fakeLastUsedStore) TouchSession(ctx context.Context, id string, now time.Time) error {
	if err := f.enter(ctx); err != nil {
		return err
	}
	return f.st.TouchSession(ctx, id, now)
}

type lastUsedFixture struct {
	clock  *fakeClock
	fake   *fakeLastUsedStore
	logs   *bytes.Buffer
	svc    *svc
	secret string
	id     string
	auth   func(ctx context.Context) (Authenticated, error)
	stored func() time.Time
}

// forEachCredential runs fn once for a token and once for a session. Both
// start with a use recorded at the clock's current time.
func forEachCredential(t *testing.T, fn func(t *testing.T, f *lastUsedFixture)) {
	for _, form := range []CredentialForm{FormToken, FormSession} {
		t.Run(string(form), func(t *testing.T) {
			ctx := context.Background()
			f := &lastUsedFixture{
				clock: &fakeClock{t: mustTime(t, "2026-01-01T00:00:00Z")},
				logs:  &bytes.Buffer{},
			}
			service, st, _ := newTestService(t, f.clock, WithLogger(slog.New(slog.NewTextHandler(f.logs, nil))))
			f.svc = service.(*svc)
			p, err := service.CreatePrincipal(ctx, "operator", KindHuman, RoleOperator, "password")
			if err != nil {
				t.Fatalf("create principal: %v", err)
			}
			if form == FormToken {
				tok, err := service.IssueToken(ctx, p.ID, "cli", nil)
				if err != nil {
					t.Fatalf("issue token: %v", err)
				}
				f.secret, f.id = tok.Value, tok.ID
				f.auth = func(ctx context.Context) (Authenticated, error) { return service.AuthenticateToken(ctx, f.secret) }
				f.stored = func() time.Time {
					rec, err := st.GetTokenByDigest(ctx, HashToken(f.secret))
					if err != nil || rec.LastUsedAt == nil {
						t.Fatalf("read token last used: %+v, %v", rec.LastUsedAt, err)
					}
					return *rec.LastUsedAt
				}
			} else {
				sess, secret, err := service.CreateSession(ctx, p.ID, p.Name, "phone", "", f.clock.now())
				if err != nil {
					t.Fatalf("create session: %v", err)
				}
				f.secret, f.id = secret, sess.ID
				f.auth = func(ctx context.Context) (Authenticated, error) {
					return service.AuthenticateSession(ctx, f.secret, f.clock.now())
				}
				f.stored = func() time.Time {
					rec, err := st.GetSessionByDigest(ctx, hashSessionSecret(f.secret))
					if err != nil {
						t.Fatalf("read session last used: %v", err)
					}
					return rec.LastUsedAt
				}
			}
			if _, err := f.auth(ctx); err != nil {
				t.Fatalf("authenticate during setup: %v", err)
			}
			f.fake = &fakeLastUsedStore{st: st}
			f.svc.lastUsed = f.fake
			fn(t, f)
		})
	}
}

func TestFailedLastUsedWriteStillAuthenticates(t *testing.T) {
	forEachCredential(t, func(t *testing.T, f *lastUsedFixture) {
		f.fake.before = func(context.Context) error { return errors.New("disk is full") }
		f.clock.advance(time.Hour)

		got, err := f.auth(context.Background())
		if err != nil {
			t.Fatalf("authenticate with a failing last used write: %v, want success", err)
		}
		if got.CredentialID != f.id || got.Principal.Name != "operator" {
			t.Errorf("authenticated as %+v, want credential %q for operator", got, f.id)
		}
		logs := f.logs.String()
		if n := strings.Count(logs, "level=WARN"); n != 1 {
			t.Errorf("got %d warnings for one failure, want 1:\n%s", n, logs)
		}
		if !strings.Contains(logs, f.id) || !strings.Contains(logs, "disk is full") {
			t.Errorf("warning does not name the credential id and cause:\n%s", logs)
		}
		if strings.Contains(logs, f.secret) {
			t.Error("warning contains the credential secret")
		}
	})
}

// The fake blocks without holding the store's one connection, so this covers
// authentication only, not the rest of a request behind a stuck database.
func TestStuckLastUsedWriteDoesNotHoldAuthentication(t *testing.T) {
	forEachCredential(t, func(t *testing.T, f *lastUsedFixture) {
		f.svc.lastUsedLimit = NewService(f.svc.st, nil, "").(*svc).lastUsedLimit
		if f.svc.lastUsedLimit != lastUsedWriteLimit {
			t.Fatalf("default limit = %v, want %v", f.svc.lastUsedLimit, lastUsedWriteLimit)
		}
		release := make(chan struct{})
		returned := make(chan struct{}, 2)
		f.fake.before = func(context.Context) error {
			<-release
			returned <- struct{}{}
			return errors.New("released")
		}
		defer func() {
			close(release)
			for range f.fake.count() {
				<-returned
			}
		}()
		f.clock.advance(time.Hour)

		answered := make(chan error, 1)
		authenticate := func() {
			_, err := f.auth(context.Background())
			answered <- err
		}
		await := func(which string) {
			t.Helper()
			select {
			case err := <-answered:
				if err != nil {
					t.Errorf("%s request: %v, want success", which, err)
				}
			case <-time.After(lastUsedWriteLimit + 5*time.Second):
				t.Fatalf("%s request is still waiting for the last used write", which)
			}
		}

		go authenticate()
		await("first")
		if n := strings.Count(f.logs.String(), "level=WARN"); n != 1 {
			t.Errorf("got %d warnings for one timed out write, want 1:\n%s", n, f.logs)
		}
		// Past the hold-off, only the write still in flight prevents another.
		f.clock.advance(lastUsedHoldOff)
		go authenticate()
		await("second")
		if n := f.fake.count(); n != 1 {
			t.Errorf("%d writes started while the first was stuck, want 1", n)
		}
	})
}

func TestLastUsedWriteOutlivesTheRequestAndHasItsOwnDeadline(t *testing.T) {
	forEachCredential(t, func(t *testing.T, f *lastUsedFixture) {
		ctx, endRequest := context.WithCancel(context.Background())
		defer endRequest()
		f.fake.before = func(writeCtx context.Context) error {
			endRequest()
			if _, ok := writeCtx.Deadline(); !ok {
				t.Error("the last used write has no deadline")
			}
			return writeCtx.Err()
		}
		f.clock.advance(time.Hour)
		if _, err := f.auth(ctx); err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		if got := f.stored(); !got.Equal(f.clock.now()) {
			t.Errorf("last used = %v, want %v even though the request ended", got, f.clock.now())
		}
	})
}

func TestLastUsedIsWrittenAtMostOncePerInterval(t *testing.T) {
	forEachCredential(t, func(t *testing.T, f *lastUsedFixture) {
		use := func(wantWrites int) {
			t.Helper()
			if _, err := f.auth(context.Background()); err != nil {
				t.Fatalf("authenticate: %v", err)
			}
			if n := f.fake.count(); n != wantWrites {
				t.Errorf("got %d writes, want %d", n, wantWrites)
			}
		}
		f.clock.advance(lastUsedInterval)
		use(1)
		written := f.clock.now()
		f.clock.advance(lastUsedInterval - time.Second)
		use(1)
		if got := f.stored(); !got.Equal(written) {
			t.Errorf("last used = %v inside the interval, want %v", got, written)
		}
		f.clock.advance(time.Second)
		use(2)
		if got := f.stored(); !got.Equal(f.clock.now()) {
			t.Errorf("last used = %v after the interval, want %v", got, f.clock.now())
		}

		// A stored time ahead of the clock is corrected at once.
		f.clock.advance(-time.Hour)
		use(3)
	})
}

func TestFailedLastUsedWriteIsHeldOffBeforeTheNextAttempt(t *testing.T) {
	failures := map[string]func(ctx context.Context) error{
		"error": func(context.Context) error { return errors.New("disk is full") },
		"timeout": func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
		"panic": func(context.Context) error { panic("driver bug") },
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			forEachCredential(t, func(t *testing.T, f *lastUsedFixture) {
				f.svc.lastUsedLimit = 20 * time.Millisecond
				f.fake.before = fail
				use := func(wantWrites int) {
					t.Helper()
					if _, err := f.auth(context.Background()); err != nil {
						t.Fatalf("authenticate: %v", err)
					}
					// A timed out write can return just after its request does.
					for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
						if _, busy := f.svc.lastUsedInFlight.Load(f.id); !busy {
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("the credential is still marked as having a write in flight")
						}
					}
					if n := f.fake.count(); n != wantWrites {
						t.Errorf("got %d writes, want %d", n, wantWrites)
					}
					if n := strings.Count(f.logs.String(), "level=WARN"); n != wantWrites {
						t.Errorf("got %d warnings, want %d:\n%s", n, wantWrites, f.logs)
					}
				}
				f.clock.advance(time.Hour)
				use(1)
				if name == "panic" && !strings.Contains(f.logs.String(), "driver bug") {
					t.Errorf("warning does not give the panic:\n%s", f.logs)
				}
				f.clock.advance(lastUsedHoldOff - time.Second)
				use(1)
				f.clock.advance(time.Second)
				use(2)

				// The write is tried again and succeeds once the fault clears.
				f.fake.before = nil
				f.svc.lastUsedLimit = time.Minute
				f.clock.advance(lastUsedHoldOff)
				if _, err := f.auth(context.Background()); err != nil {
					t.Fatalf("authenticate after the fault cleared: %v", err)
				}
				if got := f.stored(); !got.Equal(f.clock.now()) {
					t.Errorf("last used = %v after the fault cleared, want %v", got, f.clock.now())
				}
			})
		})
	}
}

func TestSteadilyUsedSessionOutlivesTheIdleWindowAndAnIdleOneExpires(t *testing.T) {
	clock := &fakeClock{t: mustTime(t, "2026-01-01T00:00:00Z")}
	svc, _, _ := newTestService(t, clock)
	ctx := context.Background()
	p, err := svc.CreatePrincipal(ctx, "operator", KindHuman, RoleOperator, "password")
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	_, secret, err := svc.CreateSession(ctx, p.ID, p.Name, "phone", "", clock.now())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Each day ends with a use inside the interval, which writes nothing.
	start := clock.now()
	for clock.now().Sub(start) <= SessionMaxIdle+10*24*time.Hour {
		for _, step := range []time.Duration{24 * time.Hour, lastUsedInterval / 2} {
			clock.advance(step)
			if _, err := svc.AuthenticateSession(ctx, secret, clock.now()); err != nil {
				t.Fatalf("session used every day was rejected after %v: %v", clock.now().Sub(start), err)
			}
		}
	}

	clock.advance(SessionMaxIdle + time.Second)
	if _, err := svc.AuthenticateSession(ctx, secret, clock.now()); !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("session idle past the window: error = %v, want ErrInvalidCredential", err)
	}
}

func TestFailedCredentialReadStillRejects(t *testing.T) {
	forEachCredential(t, func(t *testing.T, f *lastUsedFixture) {
		if err := f.svc.st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		if got, err := f.auth(context.Background()); err == nil {
			t.Errorf("authenticated as %+v with an unreadable store, want an error", got)
		}
	})
}
