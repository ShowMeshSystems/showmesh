package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// stickNightStateEvents makes every state event insert run for several seconds
// unless something interrupts it.
func (r *resumeHarness) stickNightStateEvents() {
	r.t.Helper()
	execRawSQL(r.t, r.storeDir, `
		CREATE TABLE slow_rows (n INTEGER);
		WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < 300) INSERT INTO slow_rows SELECT n FROM c;
		CREATE TRIGGER slow_event BEFORE INSERT ON events WHEN NEW.category = '`+eventCategoryNightStateChanged+`'
		BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE a.n + b.n + c.n = NEW.seq; END;
	`)
}

// fireEmergencyStop sends one level's stop and returns how long the player waited for it.
func (r *resumeHarness) fireEmergencyStop(level string, atStop func()) time.Duration {
	r.t.Helper()
	path, body := level, `{"idempotencyKey":"stop-1"}`
	if level == "hard-stop" {
		code, armed := r.post("/api/v1/emergency-stop/hard-stop/arm", `{"idempotencyKey":"arm-1"}`)
		token, _ := decodeMap(r.t, []byte(armed))["armToken"].(string)
		if token == "" {
			r.t.Fatalf("arm: %d %s", code, armed)
		}
		path, body = "hard-stop/fire", fmt.Sprintf(`{"idempotencyKey":"stop-1","armToken":%q}`, token)
	}
	reached := make(chan time.Time, 16)
	r.onStop = func() {
		if atStop != nil {
			atStop()
		}
		select {
		case reached <- time.Now():
		default:
		}
	}
	start := time.Now()
	if code, resp := r.post("/api/v1/emergency-stop/"+path, body); code != http.StatusOK {
		r.t.Fatalf("%s: %d %s, want 200", level, code, resp)
	}
	select {
	case at := <-reached:
		return at.Sub(start)
	default:
		r.t.Fatalf("%s: no stop reached the player", level)
		return 0
	}
}

func TestNightEvents_EmergencyStopIsSentBeforeItsEventIsWritten(t *testing.T) {
	for level, want := range map[string]struct{ state, summary string }{
		"stop-power-down": {nightStateFadingOut, "The night is fading out."},
		"hard-stop":       {nightStateStopped, "The night ended."},
	} {
		t.Run(level, func(t *testing.T) {
			r := newResumeHarness(t)
			r.createLiveSession()
			var events int
			r.fireEmergencyStop(level, func() {
				all, _, err := r.st.ListEvents(context.Background(), 0, 1000)
				if err != nil {
					t.Errorf("list events: %v", err)
				}
				events = len(all)
			})
			if events != 0 {
				t.Fatalf("events when the stop reached the player = %d, want 0", events)
			}
			assertNightSummaries(t, r.st, eventCategoryNightStateChanged, []string{want.summary})
		})
		t.Run(level+" with a stuck event write", func(t *testing.T) {
			r := newResumeHarness(t)
			r.createLiveSession()
			r.stickNightStateEvents()
			if waited := r.fireEmergencyStop(level, nil); waited >= 250*time.Millisecond {
				t.Fatalf("the stop reached the player after %s, so it waited for the event write", waited)
			}
			if got := mustGetCurrentSession(t, r.st); got.State != want.state {
				t.Fatalf("state = %q, want %q", got.State, want.state)
			}
			assertNightSummaries(t, r.st, eventCategoryNightStateChanged, nil)
		})
	}
}

// signalingNightStore closes inside once a transaction holds the only connection.
type signalingNightStore struct {
	NightSessionStore
	inside chan struct{}
}

func (s *signalingNightStore) InTx(ctx context.Context, fn func(context.Context, *store.Tx) error) error {
	return s.NightSessionStore.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
		if s.inside != nil {
			close(s.inside)
			s.inside = nil
		}
		return fn(ctx, tx)
	})
}

func TestNightEvents_LevelOneStopIsNotHeldUpByAStuckLoopEvent(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	r.stickNightStateEvents()
	inside, done := make(chan struct{}), make(chan struct{})
	r.h.deps.NightSessions = &signalingNightStore{NightSessionStore: r.st, inside: inside}
	go func() {
		defer close(done)
		r.h.nightCommit(context.Background(), r.now, "sess-1", nightStateLive, func(cur store.NightSessionRecord) store.NightSessionRecord {
			cur.State = nightStateTransitionToResting
			return cur
		})
	}()
	<-inside

	waited := r.fireEmergencyStop("stop", nil)
	<-done
	if limit := time.Second; waited >= limit {
		t.Fatalf("the stop reached the player after %s, want under %s", waited, limit)
	}
	got := mustGetCurrentSession(t, r.st)
	if got.State != nightStateTransitionToResting || got.StopHold == nil {
		t.Fatalf("state = %q, hold = %+v, want both the loop's change and the hold", got.State, got.StopHold)
	}
	assertNightSummaries(t, r.st, eventCategoryNightStateChanged, nil)
}

// commitFailsOnceStore rolls the first transaction back as a failed commit, then
// runs between before the caller can try again.
type commitFailsOnceStore struct {
	NightSessionStore
	between func()
}

func (s *commitFailsOnceStore) InTx(ctx context.Context, fn func(context.Context, *store.Tx) error) error {
	if s.between == nil {
		return s.NightSessionStore.InTx(ctx, fn)
	}
	err := s.NightSessionStore.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		return store.ErrCommitFailed
	})
	between := s.between
	s.between = nil
	between()
	return err
}

func TestNightCommitFirstCue_AStopBetweenItsTwoRunsLeavesItUncommitted(t *testing.T) {
	h, st := nightCueTestHandlers(t)
	rec := mustCreateTransitionToShowSession(t, st, "sess-1", 1, testNow)
	h.deps.NightSessions = &commitFailsOnceStore{NightSessionStore: st, between: func() {
		held := rec
		held.StopHold = &store.NightSessionStopHold{Reason: nightStopHoldReason, At: testNow, Principal: "op"}
		if err := st.UpdateNightSession(context.Background(), held, testNow); err != nil {
			t.Fatalf("hold the session: %v", err)
		}
	}}

	committed, err := h.nightCommitFirstCue(context.Background(), testNow, rec, nightPhaseEnterShow, "lights", 3)
	if err != nil || committed {
		t.Fatalf("committed = %v, err = %v, want not committed because the stop landed first", committed, err)
	}
	if row, err := st.GetNightCueOutboxRow(context.Background(), rec.ID, 1, nightPhaseEnterShow, "lights"); err == nil {
		t.Fatalf("cue row = %+v, want none", row)
	}
}

func TestWeatherDelayResume_AStopBetweenItsTwoRunsClosesNoCycle(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	r.h.deps.NightSessions = &commitFailsOnceStore{NightSessionStore: r.st, between: func() {
		ended := mustGetCurrentSession(t, r.st)
		ended.State = nightStateStopped
		if err := r.st.UpdateNightSession(context.Background(), ended, r.now); err != nil {
			t.Fatalf("end the session: %v", err)
		}
	}}

	r.h.weatherDelayResumeNightSession(context.Background(), r.now)
	open, err := r.st.ListOpenNightCycleOutcomes(context.Background())
	if err != nil || len(open) != 1 {
		t.Fatalf("open cycles = %+v (err %v), want the cycle left for the stop to close", open, err)
	}
}
