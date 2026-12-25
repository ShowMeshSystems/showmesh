package api

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// stuckCloseStore holds the store's only connection for as long as a cycle close is
// allowed to run, and notes what had already gone out when the close began.
type stuckCloseStore struct {
	*store.Store
	goneOut func() bool
	calls   atomic.Int32
	early   atomic.Bool
	limit   atomic.Int64
}

func (s *stuckCloseStore) CloseNightCycleOutcome(ctx context.Context, _ string, _ int64, _ time.Time, _, _ string) error {
	s.calls.Add(1)
	if !s.goneOut() {
		s.early.Store(true)
	}
	if deadline, ok := ctx.Deadline(); ok {
		s.limit.Store(int64(time.Until(deadline)))
	}
	return s.InTx(ctx, func(ctx context.Context, _ *store.Tx) error {
		<-ctx.Done()
		return ctx.Err()
	})
}

func (s *stuckCloseStore) assertCloseCameLast(t *testing.T, reason string) {
	t.Helper()
	if s.calls.Load() != 1 {
		t.Fatalf("cycle closes = %d, want 1", s.calls.Load())
	}
	if s.early.Load() {
		t.Fatal("the cycle close began before the output was stopped")
	}
	if limit := time.Duration(s.limit.Load()); limit <= 0 || limit > 2*time.Second {
		t.Fatalf("cycle close limit = %v, want at most 2s", limit)
	}
	if !strings.Contains(reason, lostCycleText) {
		t.Fatalf("reason = %q, want the lost ending reported", reason)
	}
}

func runNightLoopFor(t *testing.T, deps Dependencies, clock func() time.Time) {
	t.Helper()
	loop := NewNightLoop(deps, Options{Clock: clock, Logger: testLogger(), NightLoopInterval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		loop.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func TestNightStopOrder_StuckCloseNeverDelaysTheFPPStop(t *testing.T) {
	emergency := func(route string) func(*testing.T, *resumeHarness) string {
		return func(t *testing.T, r *resumeHarness) string {
			t.Helper()
			return postEmergencyStop(t, r.api, r.token, route).Reason
		}
	}
	command := func(cmd, body string) func(*testing.T, *resumeHarness) string {
		return func(t *testing.T, r *resumeHarness) string {
			t.Helper()
			return mustNightCommandBody(t, r.api, r.token, cmd, body).Command.Reason
		}
	}
	for _, tc := range []struct {
		name, intent string
		run          func(*testing.T, *resumeHarness) string
	}{
		{"level 1", "", emergency("stop")},
		{"level 2", "", emergency("stop-power-down")},
		{"level 3", "", emergency("hard-stop/fire")},
		{"forced power down", "", command(nightCommandPowerDownPresentation, `{"force":true}`)},
		{"end session with a power down waiting", "power-down", command(nightCommandEndSession, `{}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.createLiveSession()
			if tc.intent != "" {
				rec := mustGetCurrentSession(t, r.st)
				rec.ShutdownIntent, rec.AdmissionClosed, rec.FinalShowRequested = tc.intent, true, true
				if err := r.st.UpdateNightSession(context.Background(), rec, r.now); err != nil {
					t.Fatalf("set the waiting power down: %v", err)
				}
			}
			stuck := &stuckCloseStore{Store: r.st, goneOut: func() bool {
				cmds, _ := r.fppCommands()
				for _, c := range cmds {
					if strings.HasPrefix(c, "Stop") {
						return true
					}
				}
				return false
			}}
			r.api.h.deps.NightSessions = stuck
			runNightLoopFor(t, r.api.h.deps, func() time.Time { return r.now })

			stuck.assertCloseCameLast(t, tc.run(t, r))
		})
	}
}

func TestNightStopOrder_StuckCloseNeverDelaysTheAudioClear(t *testing.T) {
	ctx := context.Background()
	h, st, pub, _ := nightBackgroundAudioTestHandlers(t)
	putBackgroundAudioAsset(t, st, "halloween", "bg-1", "node-a", "asset-1")
	putBackgroundAudioAsset(t, st, "halloween", "bg-2", "node-a", "asset-2")
	ba := twoItemBackgroundAudioConfig("node-a", config.NightSessionBackgroundRepeatPlaylist, config.NightSessionBackgroundResumeRestart, config.NightSessionItemTransitionSequential)
	rec := mustCreateRestingSessionWithBackgroundAudio(t, st, "sess-1", "node-a", ba, nightStateRestingIntershow)
	playThroughApplyGainStart(t, h, pub, rec)
	pub.result = confirmedResultForAction("clear", nightBackgroundAudioSessionID(rec), "stopped")
	rec.State = nightStateLive
	if err := st.UpdateNightSession(ctx, rec, testNow); err != nil {
		t.Fatalf("make the session live: %v", err)
	}
	if err := st.OpenNightCycleOutcome(ctx, rec.ID, rec.Cycle, testNow); err != nil {
		t.Fatalf("open cycle: %v", err)
	}
	operator := mustCreatePrincipal(t, h.deps.Identity, "operator-1", identity.RoleOperator)
	token := mustIssueToken(t, h.deps.Identity, operator.ID)

	stuck := &stuckCloseStore{Store: st, goneOut: func() bool {
		for _, d := range pub.dispatchedSnapshot() {
			if d.Action == "audio.session.clear" {
				return true
			}
		}
		return false
	}}
	h.deps.NightSessions = stuck
	api := New(h.deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})

	stuck.assertCloseCameLast(t, mustNightCommand(t, api, token, nightCommandEndSession).Command.Reason)
}

// disconnectOnStopStore ends the caller's context once the session is stopped.
type disconnectOnStopStore struct {
	*stuckCloseStore
	cancel context.CancelFunc
}

func (s *disconnectOnStopStore) InTx(ctx context.Context, fn func(context.Context, *store.Tx) error) error {
	err := s.stuckCloseStore.InTx(ctx, fn)
	if rec, ok, readErr := s.GetCurrentNightSession(context.Background()); readErr == nil && ok && rec.State == nightStateStopped {
		s.cancel()
	}
	return err
}

func TestNightStopOrder_ADisconnectedCallerDoesNotLetTheCloseGoFirst(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stuck := &stuckCloseStore{Store: r.st, goneOut: func() bool {
		cmds, _ := r.fppCommands()
		return len(cmds) > 0 && strings.HasPrefix(cmds[len(cmds)-1], "Stop")
	}}
	r.api.h.deps.NightSessions = &disconnectOnStopStore{stuck, cancel}
	runNightLoopFor(t, r.api.h.deps, func() time.Time { return r.now })

	req := newJSONRequest(t, http.MethodPost, "/api/v1/night/commands/"+nightCommandPowerDownPresentation, `{"force":true}`,
		map[string]string{"Authorization": "Bearer " + r.token})
	doRawRequest(t, r.api.Handler, req.WithContext(ctx))
	if ctx.Err() == nil {
		t.Fatal("the caller never disconnected")
	}
	stuck.assertCloseCameLast(t, lostCycleText)
}

func TestNightStopOrder_TheShowsEndingIsSavedBeforeTheStateEvent(t *testing.T) {
	for _, route := range []string{"stop-power-down", "hard-stop/fire", "cancel night"} {
		t.Run(route, func(t *testing.T) {
			fastCancelShutdownPoll(t)
			r := newWeatherDelayCancelShutdownHarness(t)
			r.startLiveSession()
			stateEvents := func() int {
				events, _, err := r.st.ListEvents(context.Background(), 0, 1000)
				if err != nil {
					t.Errorf("list events: %v", err)
				}
				n := 0
				for _, ev := range events {
					if ev.Category == eventCategoryNightStateChanged {
						n++
					}
				}
				return n
			}
			stuck := &stuckCloseStore{Store: r.st, goneOut: func() bool { return stateEvents() == 0 }}
			r.api.h.deps.NightSessions = stuck
			if route == "cancel night" {
				r.cancelNight()
				weatherDelayCancelShutdownBackground.Wait()
			} else {
				postEmergencyStop(t, r.api, r.token, route)
			}
			if stuck.calls.Load() != 1 || stuck.early.Load() {
				t.Fatalf("cycle closes = %d, after the state event = %v, want one before it", stuck.calls.Load(), stuck.early.Load())
			}
			if got := stateEvents(); got != 1 {
				t.Fatalf("state events = %d, want 1 even when the ending is not saved", got)
			}
		})
	}
}
