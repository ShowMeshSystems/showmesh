package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// A power down that a restart left waiting runs only when an operator asks for
// power down after that restart.

const parkedPowerDownActions = `"siteActions": {"powerDown": {"additionalSequences": [{"id": "fm", "label": "FM transmitter", "steps": [
	{"action": "lights-cue", "powerDomain": "presentation", "domainProvenance": "operator-declared"}, {"delayMs": 10000}]}]}}, `

func newParkedPowerDown(t *testing.T) *lightsNight {
	t.Helper()
	n := newLightsNight(t, parkedPowerDownActions)
	n.api.h.fppCommandConfirmDeadline, n.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
	n.prepareAndStartPreshow()
	n.update(func(r *store.NightSessionRecord) {
		r.State, r.StateEnteredAt = nightStateStopped, n.now
		r.ShutdownIntent, r.PowerPhase = "power-down", nightPowerPhaseConfiguredNotDispatched
		r.Degraded, r.DegradedReason = true, nightDegradedReason(nightDegradedNoReasonFact)
		r.ContentAnchorJSON, r.BoundaryJSON = "", ""
	})
	n.restart(time.Hour)
	n.mustStayParked()
	return n
}

func (n *lightsNight) powerDownBegan() bool {
	n.t.Helper()
	rec := n.session()
	_, err := n.st.GetNightCueOutboxRow(context.Background(), rec.ID, rec.Cycle, nightPhaseShutdownStep, nightShutdownStepName("night", "fm", 0))
	if err != nil && !errors.Is(err, store.ErrNightCueOutboxNotFound) {
		n.t.Fatal(err)
	}
	return err == nil
}

func (n *lightsNight) powerReason() string {
	return mustGetNightSession(n.t, n.api).Session.PowerPhase.Reason
}

func (n *lightsNight) mustStayParked() {
	n.t.Helper()
	n.runFor(5*time.Second, n.host.setIdle)
	if n.powerDownBegan() || n.powerReason() != nightPowerDownParkedReason {
		n.t.Fatalf("began=%v, reason %q; want the power down left alone and said to be", n.powerDownBegan(), n.powerReason())
	}
}

func (n *lightsNight) mustFinishPowerDown() {
	n.t.Helper()
	n.runFor(15*time.Second, n.host.setIdle)
	if !n.powerDownBegan() || n.powerReason() != "Power down finished." {
		n.t.Fatalf("began=%v, reason %q; want the power down finished", n.powerDownBegan(), n.powerReason())
	}
}

func (n *lightsNight) emergencyLevel(level, key string) v1.EmergencyStopResult {
	n.t.Helper()
	post := func(path, body string) []byte {
		resp, out := doRawRequest(n.t, n.api.Handler, newJSONRequest(n.t, http.MethodPost, "/api/v1/emergency-stop/"+path, body, map[string]string{"Authorization": "Bearer " + n.token}))
		if resp.StatusCode != http.StatusOK {
			n.t.Fatalf("%s: %d %s", path, resp.StatusCode, out)
		}
		return out
	}
	path, body := level, `{"idempotencyKey":"`+key+`"}`
	if level == "hard-stop" {
		token, _ := decodeMap(n.t, post("hard-stop/arm", `{"idempotencyKey":"arm-`+key+`"}`))["armToken"].(string)
		path, body = "hard-stop/fire", `{"idempotencyKey":"`+key+`","armToken":"`+token+`"}`
	}
	var out v1.EmergencyStopResponse
	if err := json.Unmarshal(post(path, body), &out); err != nil {
		n.t.Fatal(err)
	}
	return out.Result
}

func (n *lightsNight) mustCommandOutcome(command, body, want string) {
	n.t.Helper()
	if got := mustNightCommandBody(n.t, n.api, n.token, command, body); got.Command.Outcome != want {
		n.t.Fatalf("%s outcome = %q, want %q", command, got.Command.Outcome, want)
	}
}

func TestParkedPowerDown_AnOperatorRequestRunsIt(t *testing.T) {
	for name, ask := range map[string]func(n *lightsNight){
		"power down": func(n *lightsNight) {
			n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
		},
		"forced power down": func(n *lightsNight) {
			n.mustCommandOutcome(nightCommandPowerDownPresentation, `{"force":true}`, nightOutcomeApplied)
		},
		"stop and power down": func(n *lightsNight) {
			if got := n.emergencyLevel("stop-power-down", "stop-1").ShutdownSequences; !reflect.DeepEqual(got, []string{"fm"}) {
				n.t.Fatalf("shutdownSequences = %v, want fm", got)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			n := newParkedPowerDown(t)
			ask(n)
			if got := n.powerReason(); got == nightPowerDownParkedReason {
				t.Fatal("the night still says that the power down did not run")
			}
			n.mustFinishPowerDown()

			// Finished work is not repeated, and nothing claims that it will be.
			n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeIdempotentNoOp)
			n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeIdempotentNoOp)
			if got := n.emergencyLevel("stop-power-down", "stop-2").ShutdownSequences; got == nil || len(got) != 0 {
				t.Fatalf("shutdownSequences after the power down finished = %v, want an empty list", got)
			}
		})
	}
}

// End session is the first step of recovering a degraded night, so it never
// cuts power as a side effect.
func TestParkedPowerDown_EndSessionLeavesItParkedAndRecoverable(t *testing.T) {
	n := newParkedPowerDown(t)
	old := n.session()
	n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeIdempotentNoOp)
	n.mustStayParked()
	if rows, err := n.st.ListNightCueOutboxRowsForPhase(context.Background(), old.ID, nightPhaseShutdownStep); err != nil || len(rows) != 0 {
		t.Fatalf("power steps = %+v, err %v; want none", rows, err)
	}

	n.mustCommandOutcome(nightCommandPrepareSite, `{}`, nightOutcomeApplied)
	n.runFor(5*time.Second, n.host.setIdle)
	if rec := n.session(); rec.ID == old.ID || rec.State != nightStatePreparing || rec.Degraded || rec.ShutdownIntent != "" {
		t.Fatalf("session = %+v, want a new, healthy night being prepared", rec)
	}
	if rows, err := n.st.ListNightCueOutboxRowsForPhase(context.Background(), old.ID, nightPhaseShutdownStep); err != nil || len(rows) != 0 {
		t.Fatalf("power steps after Prepare site = %+v, err %v; want none", rows, err)
	}
}

func TestParkedPowerDown_EndSessionThenPowerDownRunsIt(t *testing.T) {
	n := newParkedPowerDown(t)
	n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeIdempotentNoOp)
	n.mustStayParked()
	n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
	n.mustFinishPowerDown()
}

func TestParkedPowerDown_LevelOneStopLeavesItParked(t *testing.T) {
	n := newParkedPowerDown(t)
	n.emergencyLevel("stop", "stop-1")
	n.mustStayParked()
}

func TestParkedPowerDown_HardStopRunsTheSequencesAndSaysSo(t *testing.T) {
	n := newParkedPowerDown(t)
	if got := n.emergencyLevel("hard-stop", "stop-1").ShutdownSequences; !reflect.DeepEqual(got, []string{"fm"}) {
		t.Fatalf("shutdownSequences = %v, want fm", got)
	}
	n.api.h.sitePowerRuns.Wait()
	n.runFor(5*time.Second, n.host.setIdle)
	if n.powerDownBegan() || n.powerReason() != nightHardStopPowerReason {
		t.Fatalf("began=%v, reason %q; want the hard stop's own run recorded", n.powerDownBegan(), n.powerReason())
	}
}

func TestParkedPowerDown_ASecondRestart(t *testing.T) {
	t.Run("not asked for", func(t *testing.T) {
		n := newParkedPowerDown(t)
		n.restart(time.Minute)
		n.mustStayParked()
	})
	t.Run("asked for, nothing sent yet", func(t *testing.T) {
		n := newParkedPowerDown(t)
		n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
		n.restart(time.Minute)
		n.mustStayParked()
	})
	t.Run("asked for and begun", func(t *testing.T) {
		n := newParkedPowerDown(t)
		n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
		n.advance(time.Second)
		n.tick()
		if !n.powerDownBegan() || n.powerReason() == "Power down finished." {
			t.Fatalf("began=%v, reason %q; want it begun and not finished", n.powerDownBegan(), n.powerReason())
		}
		n.restart(time.Second)
		n.mustFinishPowerDown()
	})
}

func TestParkedPowerDown_ANewNightRunsItsOwn(t *testing.T) {
	n := newParkedPowerDown(t)
	old := n.session().ID
	n.mustCommandOutcome(nightCommandPrepareSite, `{}`, nightOutcomeApplied)
	if n.session().ID == old {
		t.Fatal("Prepare site made no new night")
	}
	n.update(func(r *store.NightSessionRecord) {
		r.Degraded, r.DegradedReason = true, nightDegradedReason(nightDegradedNoReasonFact)
	})
	n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
	n.runFor(10*time.Second, n.host.setIdle)
	n.mustFinishPowerDown()
}

type noTxNightStore struct{ NightSessionStore }

func (noTxNightStore) InTx(context.Context, func(context.Context, *store.Tx) error) error {
	return context.DeadlineExceeded
}

func TestNightRestart_AShowWhoseReopenFailedIsStillRecordedByItsOwnEnding(t *testing.T) {
	n := newLightsNight(t, "")
	n.openToFirstShow()
	n.restart(time.Minute)
	saved := n.h.deps.NightSessions
	n.h.deps.NightSessions = noTxNightStore{saved}
	n.host.setPlaying("halloween-show", 61000)
	n.tick()
	n.h.deps.NightSessions = saved
	if got := n.onlyOutcome(); got.Reason != nightCycleRestartedReason {
		t.Fatalf("outcome = %+v, want the startup outcome while the reopen fails", got)
	}
	n.endShowIntoResting()
	if got := n.onlyOutcome(); got.Outcome != store.NightCycleOutcomeUnknown || got.Reason != nightCycleUnknownOutcomeReason {
		t.Fatalf("outcome = %+v, want the show's own ending", got)
	}
}

// Asking again starts real power off work, so it passes the same check as the
// first request.
func TestParkedPowerDown_AskingAgainStillObeysInterlocks(t *testing.T) {
	api, brokers, token, _, _ := setupNightInterlockRawFixture(t, nightBlockInterlockJSON("cooldown", "power-down-presentation"))
	st := api.h.deps.NightSessions.(*store.Store)
	mustNightCommand(t, api, token, nightCommandPrepareSite)
	rec := mustGetCurrentSession(t, st)
	rec.State, rec.ShutdownIntent, rec.PowerPhase, rec.Degraded = nightStateStopped, "power-down", nightPowerPhaseConfiguredNotDispatched, true
	rec.StateEnteredAt, rec.AdmissionClosed = testNow.Add(-time.Hour), true
	if err := st.UpdateNightSession(context.Background(), rec, testNow); err != nil {
		t.Fatal(err)
	}
	brokers.msg = broker.Message{Payload: []byte("false")}
	if status, problem := nightCommandProblem(t, api, token, nightCommandPowerDownPresentation); status != http.StatusConflict {
		t.Fatalf("status = %d, want 409; problem: %+v", status, problem)
	}
	if got := mustGetCurrentSession(t, st); !got.StateEnteredAt.Equal(rec.StateEnteredAt) {
		t.Fatal("a refused request released the power down")
	}
	brokers.msg = broker.Message{Payload: []byte("true")}
	if got := mustNightCommand(t, api, token, nightCommandPowerDownPresentation); got.Command.Outcome != nightOutcomeApplied {
		t.Fatalf("outcome = %q, want applied", got.Command.Outcome)
	}
}
