package api

import (
	"context"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// stickNightSessionWrites makes every night session update run for seconds until released.
func (r *resumeHarness) stickNightSessionWrites() {
	r.t.Helper()
	execRawSQL(r.t, r.storeDir, slowRowsSQL+`
		CREATE TABLE stuck (n INTEGER);
		INSERT INTO stuck VALUES (1);
		CREATE TRIGGER slow_session BEFORE UPDATE ON night_sessions WHEN EXISTS (SELECT 1 FROM stuck)
		BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE a.n + b.n + c.n = NEW.cycle + 5000; END;
	`)
}

func (r *resumeHarness) releaseNightSessionWrites() {
	execRawSQL(r.t, r.storeDir, `PRAGMA busy_timeout = 5000; DELETE FROM stuck`)
}

func (r *resumeHarness) fastConfirm() {
	r.api.h.fppCommandConfirmDeadline, r.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
	r.h.fppCommandConfirmDeadline, r.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
}

func nightStepSaved(level string, rec store.NightSessionRecord) bool {
	switch level {
	case "stop":
		return rec.StopHold != nil
	case "stop-power-down":
		return rec.State == nightStateFadingOut
	default:
		return rec.State == nightStateStopped
	}
}

func TestStopStep_AStuckNightWriteDoesNotHoldUpTheStop(t *testing.T) {
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			r := newResumeHarness(t)
			r.fastConfirm()
			r.createLiveSession()
			r.stickNightSessionWrites()

			first := true
			waited := r.fireEmergencyStop(level, func() {
				if !first {
					return
				}
				first = false
				if nightStepSaved(level, mustGetCurrentSession(t, r.st)) {
					t.Error("the night step was saved before the stop, so its write was not stuck")
				}
				r.releaseNightSessionWrites()
			})
			t.Logf("sent after %s", waited)
			if waited >= stopBackstop {
				t.Fatalf("the player waited %s for its stop", waited)
			}
			if got := mustGetCurrentSession(t, r.st); !nightStepSaved(level, got) {
				t.Fatalf("session = %q hold %+v, want the night step saved once its write was released", got.State, got.StopHold)
			}
		})
	}
}

// createDueShow leaves the session one loop tick away from starting its show.
func (r *resumeHarness) createDueShow() {
	at := r.now
	r.createSession(store.NightSessionRecord{State: nightStateTransitionToShow, StateEnteredAt: at, Cycle: 4, ArmedShowID: "show-4",
		BoundaryJSON: encodeNightBoundary(nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &at, LastTickAt: &at})})
	r.obs.set([]observation.Observation{
		statusObservation("player-01", fppStatusValueIdle, at),
		playlistNameObservation("player-01", "", at),
	})
}

func TestStopStep_TheLoopStartsNothingBeforeTheLateNightStep(t *testing.T) {
	t.Run("without a stop the show starts", func(t *testing.T) {
		r := newResumeHarness(t)
		r.fastConfirm()
		r.createDueShow()
		r.h.nightTick(context.Background(), r.now)
		if starts := r.startPlaylistArgs(); len(starts) != 1 {
			t.Fatalf("Start Playlist = %v, want one", starts)
		}
	})
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			r := newResumeHarness(t)
			r.fastConfirm()
			r.createDueShow()
			r.stickNightSessionWrites()
			first := true
			r.fireEmergencyStop(level, func() {
				if !first {
					return
				}
				first = false
				r.releaseNightSessionWrites()
				r.h.nightTick(context.Background(), r.now)
				if held, err := r.h.nightStopHoldActive(context.Background()); err != nil || !held {
					t.Errorf("nightStopHoldActive = %v (err %v), want the cue activation loop held too", held, err)
				}
			})
			if got := mustGetCurrentSession(t, r.st); !nightStepSaved(level, got) {
				t.Fatalf("session = %q hold %+v, want the late night step saved", got.State, got.StopHold)
			}
			r.h.nightTick(context.Background(), r.now)
			if starts := r.startPlaylistArgs(); len(starts) != 0 {
				t.Fatalf("Start Playlist sent after the stop: %v", starts)
			}
		})
	}
}

func TestStopStep_TheAnswerSaysWhenTheNightStepIsNeverSaved(t *testing.T) {
	for _, route := range []string{"stop", "stop-power-down", "hard-stop/fire"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.fastConfirm()
			r.createLiveSession()
			r.stickNightSessionWrites()
			if out := postEmergencyStop(t, r.api, r.token, route); out == nil || out.Error != nightStopUnsavedError {
				t.Fatalf("night step = %+v, want the failure reported", out)
			}
			if r.h.nightStops().active() {
				t.Fatal("the stop is still marked as under way after its answer")
			}
		})
	}
}

// stoppingIdentity runs a stop between a start's own record being saved and its send.
type stoppingIdentity struct {
	identity.Service
	stop func()
}

func (i *stoppingIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	var action string
	err := i.Service.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		e, err := fn(ctx, tx)
		action = e.Action
		return e, err
	})
	if stop := i.stop; stop != nil && action == primitiveStartPlaylist.AuditAction {
		i.stop = nil
		stop()
	}
	return err
}

func TestStopStep_AStopOvertakesAStartThatIsNotSentYet(t *testing.T) {
	r := newResumeHarness(t)
	r.fastConfirm()
	r.createDueShow()
	id := &stoppingIdentity{Service: r.h.deps.Identity, stop: r.levelOneStop}
	r.h.deps.Identity = id
	r.h.nightTick(context.Background(), r.now)
	if id.stop != nil {
		t.Fatal("the tick never reached the start")
	}
	r.tickIdle(3)
	if starts := r.startPlaylistArgs(); len(starts) != 0 {
		t.Fatalf("Start Playlist sent after the stop: %v", starts)
	}
	if got := mustGetCurrentSession(t, r.st); got.StopHold == nil || got.Degraded {
		t.Fatalf("session hold %+v degraded %v, want held and not degraded", got.StopHold, got.Degraded)
	}
}

func TestStopStep_ALateHoldDoesNotHoldAShowResumedSince(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	r.levelOneStop()
	stoppedAt := r.now
	r.now = r.now.Add(time.Second)
	if code, body := r.post("/api/v1/night/commands/resume-show", ``); code != 202 {
		t.Fatalf("resume-show: %d %s", code, body)
	}
	if out, _ := r.api.h.nightEmergencyStopHold(context.Background(), stoppedAt, r.api.h.emergencyStopIssuer(stoppedAt, authContext{}, ""), true); out.Error != "" {
		t.Fatalf("late hold: %+v", out)
	}
	if got := mustGetCurrentSession(t, r.st); got.StopHold != nil {
		t.Fatalf("hold = %+v, want none after the resume", got.StopHold)
	}
}

func TestStopStep_AClockSetBackDoesNotSkipTheHold(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	r.levelOneStop()
	if code, body := r.post("/api/v1/night/commands/resume-show", ``); code != 202 {
		t.Fatalf("resume-show: %d %s", code, body)
	}
	r.now = r.now.Add(-time.Minute)
	if code, body := r.post("/api/v1/emergency-stop/stop", `{"idempotencyKey":"stop-2"}`); code != 200 {
		t.Fatalf("stop: %d %s", code, body)
	}
	if got := mustGetCurrentSession(t, r.st); got.StopHold == nil {
		t.Fatal("the stop after the resume did not hold the night")
	}
}

// The player's stop is never confirmed here, so the answer is seconds away when
// the step is checked.
func TestStopStep_TheStepIsSavedWithoutWaitingForConfirmations(t *testing.T) {
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.api.h.fppCommandConfirmDeadline, r.api.h.fppCommandPollInterval = 2*time.Second, 50*time.Millisecond
			r.createLiveSession()
			r.api.h.deps.Observations = &mutableObservationLister{}
			r.stickNightSessionWrites()
			savedFirst := make(chan bool, 1)
			answered := make(chan struct{})
			first := true
			r.fireEmergencyStop(level, func() {
				if !first {
					return
				}
				first = false
				r.releaseNightSessionWrites()
				go func() {
					for {
						rec, _, err := r.st.GetCurrentNightSession(context.Background())
						if err == nil && nightStepSaved(level, rec) && !r.h.nightStops().active() {
							break
						}
						select {
						case <-answered:
							savedFirst <- false
							return
						case <-time.After(10 * time.Millisecond):
						}
					}
					select {
					case <-answered:
						savedFirst <- false
					default:
						savedFirst <- true
					}
				}()
			})
			close(answered)
			if !<-savedFirst {
				t.Fatal("the step was not saved and the loops released until the answer")
			}
		})
	}
}

func TestStopStep_ASaveRightAtTheLimitCounts(t *testing.T) {
	r := newResumeHarness(t)
	calls := 0
	step := r.api.h.startNightStopStep(context.Background(), func(ctx context.Context, _ bool) nightStopResult {
		if calls++; calls < 3 {
			return nightStopResult{out: v1.EmergencyStopNightSessionOutcome{Error: nightStopUnsavedError}}
		}
		<-ctx.Done()
		return nightStopResult{out: v1.EmergencyStopNightSessionOutcome{Present: true, Outcome: nightOutcomeApplied}}
	})
	defer step.release()
	step.stopsSent(context.Background())
	if out, _ := step.finish(context.Background()); out.Error != "" || calls != 3 {
		t.Fatalf("outcome = %+v after %d attempts, want the last attempt's save", out, calls)
	}
}

func TestStopStep_ASentStopIsStoredWithItsSentTime(t *testing.T) {
	for name, stmt := range map[string]string{
		"with its audit entry":    "",
		"without its audit entry": `CREATE TRIGGER fail_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT, 'injected'); END;`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newResumeHarness(t)
			r.fastConfirm()
			// Nothing after the insert can be saved, like a coordinator that dies there.
			execRawSQL(t, r.storeDir, `CREATE TRIGGER fail_update BEFORE UPDATE ON commands BEGIN SELECT RAISE(ABORT, 'injected'); END;`+stmt)
			r.levelOneStop()
			rec, err := r.st.GetCommandByIdempotencyKey(context.Background(), emergencyStopInstanceIdempotencyKey("stop-1", "player-01"))
			if err != nil || rec.DispatchedAt == nil {
				t.Fatalf("command = %+v (err %v), want a sent time", rec, err)
			}
			execRawSQL(t, r.storeDir, `DROP TRIGGER fail_update`)
			if _, err := ReconcileStrandedFPPCommands(context.Background(), r.api.h.deps, func() time.Time { return r.now }, testLogger()); err != nil {
				t.Fatalf("reconcile: %v", err)
			}
			if rec, _ = r.st.GetCommand(context.Background(), rec.ID); strings.Contains(rec.OutcomeReason, "never sent") || strings.Contains(rec.OutcomeReason, "not known") {
				t.Fatalf("reason = %q, want it to treat the stop as sent", rec.OutcomeReason)
			}
		})
	}
}
