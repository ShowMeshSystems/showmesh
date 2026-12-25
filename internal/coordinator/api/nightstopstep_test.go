package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/sendsignal"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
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
	pressed := r.api.h.nightStops().pressStop()
	r.levelOneStop()
	if code, body := r.post("/api/v1/night/commands/resume-show", ``); code != 202 {
		t.Fatalf("resume-show: %d %s", code, body)
	}
	if out, _ := r.api.h.nightEmergencyStopHold(context.Background(), r.now, r.api.h.emergencyStopIssuer(r.now, authContext{}, ""), pressed); out.Error != "" {
		t.Fatalf("late hold: %+v", out)
	}
	if got := mustGetCurrentSession(t, r.st); got.StopHold != nil {
		t.Fatalf("hold = %+v, want none after the resume", got.StopHold)
	}
}

func TestStopStep_AClockSetBackDoesNotSkipTheHold(t *testing.T) {
	for _, failedAttempts := range []int{0, 1} {
		t.Run(fmt.Sprintf("after %d failed attempts", failedAttempts), func(t *testing.T) {
			r := newResumeHarness(t)
			r.createLiveSession()
			r.levelOneStop()
			if code, body := r.post("/api/v1/night/commands/resume-show", ``); code != 202 {
				t.Fatalf("resume-show: %d %s", code, body)
			}
			r.now = r.now.Add(-time.Minute)
			calls := 0
			step := r.api.h.startNightStopStep(context.Background(), func(ctx context.Context, step *nightStopStep) nightStopResult {
				if calls++; calls <= failedAttempts {
					return nightStopResult{out: v1.EmergencyStopNightSessionOutcome{Error: nightStopUnsavedError}}
				}
				out, _ := r.api.h.nightEmergencyStopHold(ctx, r.now, identity.AuditEntry{PrincipalName: "operator-1"}, step.pressed)
				return nightStopResult{out: out}
			})
			defer step.release()
			step.stopsSent(context.Background())
			if out, _ := step.finish(context.Background()); out.Error != "" || out.Outcome != nightOutcomeApplied {
				t.Fatalf("outcome = %+v, want the hold applied", out)
			}
			if got := mustGetCurrentSession(t, r.st); got.StopHold == nil {
				t.Fatal("the stop after the resume did not hold the night")
			}
		})
	}
}

// gatedIdentity holds a resume inside its write, before or after its change.
type gatedIdentity struct {
	identity.Service
	before          bool
	reached, resume chan struct{}
}

func (g *gatedIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	wait := func() {
		close(g.reached)
		<-g.resume
	}
	if g.before {
		wait()
	}
	return g.Service.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		e, err := fn(ctx, tx)
		if !g.before {
			wait()
		}
		return e, err
	})
}

func TestStopStep_AStopPressedDuringAResumeKeepsItsHold(t *testing.T) {
	for _, tc := range []struct {
		name       string
		before     bool
		resumeCode int
	}{
		{"the resume commits first", false, 202},
		{"the stop finds the old hold first", true, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newResumeHarness(t)
			r.fastConfirm()
			r.createLiveSession()
			r.levelOneStop()
			signal := r.api.h.nightStops()
			stopsBefore := signal.count.Load()

			gate := &gatedIdentity{Service: r.h.deps.Identity, before: tc.before, reached: make(chan struct{}), resume: make(chan struct{})}
			r.h.deps.Identity = gate // The stop goes through r.api, which is not held.
			resumed := make(chan int, 1)
			go func() {
				req := httptest.NewRequest("POST", "/api/v1/night/commands/resume-show", nil)
				req.SetPathValue("command", nightCommandResumeShow)
				w := httptest.NewRecorder()
				r.h.handleNightCommand(w, req)
				resumed <- w.Code
			}()
			<-gate.reached

			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				req := httptest.NewRequest("POST", "/api/v1/emergency-stop/stop", strings.NewReader(`{"idempotencyKey":"stop-2"}`))
				w := httptest.NewRecorder()
				r.api.h.handleEmergencyStop(w, req)
				if w.Code != 200 {
					t.Errorf("stop: %d %s", w.Code, w.Body)
				}
			}()
			for signal.count.Load() == stopsBefore {
				time.Sleep(time.Millisecond)
			}
			if tc.before {
				<-stopped
			}
			close(gate.resume)
			if code := <-resumed; code != tc.resumeCode {
				t.Errorf("resume-show = %d, want %d", code, tc.resumeCode)
			}
			<-stopped
			r.h.deps.Identity = gate.Service

			if got := mustGetCurrentSession(t, r.st); got.StopHold == nil {
				t.Error("the stop pressed during the resume did not hold the night")
			}
			r.tickIdle(3)
			if starts := r.startPlaylistArgs(); len(starts) != 0 {
				t.Errorf("Start Playlist sent after the stop: %v", starts)
			}
		})
	}
}

// endingNightStore lets the step find and end the session while night reads it.
type endingNightStore struct {
	NightSessionStore
	onRead func()
}

func (e endingNightStore) GetCurrentNightSession(context.Context) (store.NightSessionRecord, bool, error) {
	e.onRead()
	return store.NightSessionRecord{ID: "sess-1", State: nightStateStopped}, true, nil
}

func TestStopStep_TheNightIsTheOneReadBeforeTheStepEndedIt(t *testing.T) {
	for _, during := range []string{"wait", "read"} {
		t.Run(during, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				step := &nightStopStep{settled: make(chan struct{})}
				find := func() { step.foundNight(store.NightSessionRecord{ID: "sess-1", State: nightStateLive}) }
				onRead := find
				if during == "wait" {
					time.AfterFunc(nightStopNightReadLimit/2, find)
					onRead = func() { t.Error("the session was read again") }
				}
				step.h = &handlers{logger: testLogger(), deps: Dependencies{NightSessions: endingNightStore{onRead: onRead}}}
				if rec := step.night(context.Background()); rec == nil || rec.State != nightStateLive {
					t.Fatalf("night = %+v, want the session as first read", rec)
				}
			})
		})
	}
}

// blockedObservations answers nothing until open is closed, so no stop is confirmed before then.
type blockedObservations struct {
	mutableObservationLister
	open chan struct{}
}

func (b *blockedObservations) ListObservations(ctx context.Context, f ObservationFilter) ([]observation.Observation, error) {
	<-b.open
	return b.mutableObservationLister.ListObservations(ctx, f)
}

func TestStopStep_TheStepIsSavedWithoutWaitingForConfirmations(t *testing.T) {
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.fastConfirm()
			r.createLiveSession()
			obs := &blockedObservations{open: make(chan struct{})}
			r.api.h.deps.Observations = obs
			r.stickNightSessionWrites()
			saved := make(chan bool, 1)
			first := true
			r.fireEmergencyStop(level, func() {
				if !first {
					return
				}
				first = false
				r.releaseNightSessionWrites()
				go func() {
					defer close(obs.open)
					for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
						rec, _, err := r.st.GetCurrentNightSession(context.Background())
						if err == nil && nightStepSaved(level, rec) && !r.h.nightStops().active() {
							saved <- true
							return
						}
					}
					saved <- false
				}()
			})
			if !<-saved {
				t.Fatal("the step was not saved and the loops released while the stop was unconfirmed")
			}
		})
	}
}

func TestStopStep_ASaveRightAtTheLimitCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		step := (&handlers{logger: testLogger()}).startNightStopStep(context.Background(), func(ctx context.Context, _ *nightStopStep) nightStopResult {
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
	})
}

// countedNightStore counts the night step's attempts to save.
type countedNightStore struct {
	NightSessionStore
	saves atomic.Int64
}

func (c *countedNightStore) InTx(ctx context.Context, fn func(context.Context, *store.Tx) error) error {
	c.saves.Add(1)
	return c.NightSessionStore.InTx(ctx, fn)
}

type hookedAudioPublisher struct {
	*fakeAudioPublisher
	onPublish func()
}

func (p hookedAudioPublisher) AwaitResponse(ctx context.Context, req broker.ResponseRequest) (broker.Message, error) {
	p.onPublish()
	return p.fakeAudioPublisher.AwaitResponse(ctx, req)
}

func TestStopStep_TheRetryWaitsForTheNodesSilence(t *testing.T) {
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.fastConfirm()
			r.createLiveSession()
			r.stickNightSessionWrites()
			night := &countedNightStore{NightSessionStore: r.api.h.deps.NightSessions}
			r.api.h.deps.NightSessions = night
			// The node's own write takes long enough for an early retry to start.
			r.api.h.deps.Identity = slowSilenceIdentity{r.api.h.deps.Identity}
			var before atomic.Int64
			r.api.h.deps.AudioPublisher = hookedAudioPublisher{
				&fakeAudioPublisher{result: mqttproto.ResultPayload{Outcome: mqttproto.OutcomeConfirmed}},
				func() { before.Store(night.saves.Load()) },
			}
			r.fireEmergencyStop(level, nil)
			if got := before.Load(); got != 1 {
				t.Fatalf("%d attempts to save had started when the node was silenced, want only the first", got)
			}
			if got := night.saves.Load(); got < 2 {
				t.Fatalf("%d attempts to save, want a retry after the node was silenced", got)
			}
		})
	}
}

// The send itself ends the wait: a target that has yet to confirm does not hold the retry.
func TestStopStep_ASentTargetNoLongerHoldsTheRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newStopReadGate()
		ctx, done := gate.target(context.Background())
		defer done()
		for _, started := range []func(){gate.fppListed, gate.nodesStarted, gate.resolumeStarted, gate.rendersStarted} {
			started()
		}
		start := time.Now()
		go func() {
			time.Sleep(time.Second)
			sendsignal.Sent(context.WithoutCancel(ctx))
		}()
		gate.waitSent()
		if waited := time.Since(start); waited != time.Second {
			t.Fatalf("waited %s, want exactly until the send", waited)
		}
	})
}

type slowSilenceIdentity struct{ identity.Service }

func (i slowSilenceIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	return i.Service.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		e, err := fn(ctx, tx)
		if e.Action == audioNodeSilenceAction {
			time.Sleep(200 * time.Millisecond)
		}
		return e, err
	})
}

func TestStopStep_AHardStopRunsTheNightsOwnSequencesWhileItsWriteIsStuck(t *testing.T) {
	r := newResumeHarness(t)
	r.fastConfirm()
	r.createLiveSession()
	execRawSQL(t, r.storeDir, `UPDATE config_revisions SET payload_json = json_set(payload_json, '$.siteActions',
		json('{"powerDown":{"additionalSequences":[{"id":"porch","label":"Porch","steps":[{"action":"porch-off"}]}]}}')) WHERE kind = '`+config.NightSessionConfigKind+`'`)
	r.api.h.deps.FPP = &fakeFPPLister{}
	r.stickNightSessionWrites()
	_, armed := r.post("/api/v1/emergency-stop/hard-stop/arm", `{"idempotencyKey":"arm-1"}`)
	token, _ := decodeMap(t, []byte(armed))["armToken"].(string)
	code, body := r.post("/api/v1/emergency-stop/hard-stop/fire", fmt.Sprintf(`{"idempotencyKey":"stop-1","armToken":%q}`, token))
	if code != 200 || !strings.Contains(body, `"shutdownSequences":["porch"]`) {
		t.Fatalf("hard stop: %d %s, want the night's own sequence run", code, body)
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
