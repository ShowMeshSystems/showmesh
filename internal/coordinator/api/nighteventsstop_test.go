package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// slowRowsSQL creates the rows a trigger joins with themselves to run for seconds.
const slowRowsSQL = `
		CREATE TABLE slow_rows (n INTEGER);
		WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < 300) INSERT INTO slow_rows SELECT n FROM c;
`

// stickNightStateEvents makes every state event insert run for several seconds
// unless something interrupts it.
func (r *resumeHarness) stickNightStateEvents() {
	r.t.Helper()
	execRawSQL(r.t, r.storeDir, slowRowsSQL+`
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

// timedResolume records when each action was sent.
type timedResolume struct {
	*fakeResolumeActionDispatcher
	sent chan time.Time
}

func (d *timedResolume) Dispatch(ctx context.Context, action string, params map[string]any, now time.Time) (ResolumeActionResult, error) {
	d.sent <- time.Now()
	return d.fakeResolumeActionDispatcher.Dispatch(ctx, action, params, now)
}

func TestNightEvents_AStuckEventDoesNotHoldUpWhatAnEmergencyStopSendsNext(t *testing.T) {
	const followUp = `{"stop":{"actions":[]},"stopPowerDown":{"actions":["lamps-off"]},"hardStop":{"actions":["lamps-off"]}}`
	const sequence = `{"shutdownSequences":[{"id":"lamps","label":"Lamps","steps":[{"action":"lamps-off"}]}]}`
	for _, tc := range []struct {
		name, level, kind, object, body string
		limit                           time.Duration
	}{
		{"level 2 follow-up", "stop-power-down", config.ShowEmergencyStopConfigKind, config.ShowEmergencyStopConfigObjectID, followUp, 250 * time.Millisecond},
		{"level 3 follow-up", "hard-stop", config.ShowEmergencyStopConfigKind, config.ShowEmergencyStopConfigObjectID, followUp, 250 * time.Millisecond},
		// A sequence runs in the background and can wait once for each stuck event write.
		{"level 2 sequence", "stop-power-down", config.ShowSitePowerConfigKind, config.ShowSitePowerConfigObjectID, sequence, 2 * time.Second},
		{"level 3 sequence", "hard-stop", config.ShowSitePowerConfigKind, config.ShowSitePowerConfigObjectID, sequence, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newResumeHarness(t)
			r.h.fppCommandConfirmDeadline, r.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
			resolume := &timedResolume{sent: make(chan time.Time, 8), fakeResolumeActionDispatcher: &fakeResolumeActionDispatcher{
				results: map[string]ResolumeActionResult{"blackout": resolumeConfirmed("dark", r.now)},
			}}
			r.api.h.deps.ResolumeActions, r.h.deps.ResolumeActions = resolume, resolume
			putNightAction(t, r.st, "lamps-off", config.ShowActionPayload{
				Show: "halloween-2026", Label: "Lamps off", SafetyClass: config.ShowSafetyClassNone,
				Target: config.ShowActionTarget{Integration: config.ShowActionIntegrationResolume, Action: "blackout", Ref: map[string]any{}},
			})
			putConfigForTest(t, r.st, tc.kind, tc.object, tc.body)
			r.createLiveSession()
			r.stickNightStateEvents()

			start := time.Now()
			r.fireEmergencyStop(tc.level, nil)
			if tc.name == "level 2 sequence" {
				// With a night open, the night loop runs level 2's sequences.
				r.fadeToStopped()
				r.tick()
			}
			r.api.h.sitePowerRuns.Wait()
			select {
			case at := <-resolume.sent:
				t.Logf("sent after %s", at.Sub(start))
				if waited := at.Sub(start); waited >= tc.limit {
					t.Fatalf("sent after %s, want under %s", waited, tc.limit)
				}
			default:
				t.Fatal("the action was never sent")
			}
		})
	}
}

func TestNightEvents_RecordingAfterAStopGivesUpOnABusyDatabase(t *testing.T) {
	r := newResumeHarness(t)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = r.st.InTx(context.Background(), func(context.Context, *store.Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	start := time.Now()
	r.h.recordNightEvents(context.Background(), []store.EventRecord{nightEventRecord(r.now, eventCategoryNightStateChanged, "informational", "The night ended.", nil)})
	waited := time.Since(start)
	close(release)
	<-done
	if waited >= 4*time.Second {
		t.Fatalf("recording waited %s for the database, want about 2s", waited)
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

	r.h.weatherDelayResumeNightSession(context.Background(), r.now, r.h.nightStops().askStart())
	open, err := r.st.ListOpenNightCycleOutcomes(context.Background())
	if err != nil || len(open) != 1 {
		t.Fatalf("open cycles = %+v (err %v), want the cycle left for the stop to close", open, err)
	}
}
