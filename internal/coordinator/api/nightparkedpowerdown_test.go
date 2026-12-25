package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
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
			got := n.emergencyLevel("stop-power-down", "stop-2")
			if got.ShutdownSequences == nil || len(got.ShutdownSequences) != 0 || got.NightSession.Reason != nightNothingRanFinishedReason {
				t.Fatalf("after the power down finished: shutdownSequences = %v, night = %+v; want an empty list and why", got.ShutdownSequences, got.NightSession)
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

// A weather cancel is about the weather, so on every route it leaves site power
// to an operator's own request.
func TestParkedPowerDown_AWeatherCancelLeavesItParked(t *testing.T) {
	for name, cancel := range map[string]func(n *lightsNight){
		"stored before the restart": func(n *lightsNight) {
			if err := n.st.SetWeatherDelayState(context.Background(), store.WeatherDelayStateRecord{
				Active: true, Kind: weatherdelay.KindCancelNight, StartedAt: n.now.Add(-time.Hour), StartedBy: "p1", Revision: 4,
			}); err != nil {
				n.t.Fatal(err)
			}
			deps := n.h.deps
			deps.WeatherDelay = n.st
			ResumeWeatherDelayCancelNightShutdown(context.Background(), deps, Options{Clock: n.h.clock, Logger: testLogger()})
		},
		"reported by a node": func(n *lightsNight) {
			NewWeatherDelayAdopter(n.h.deps, Options{Clock: n.h.clock, Logger: testLogger()}).
				adoptLocked(context.Background(), "render-01", mqttproto.HealthWeatherDelay{Active: true, Kind: weatherdelay.KindCancelNight})
		},
		"pressed after the restart": func(n *lightsNight) {
			resp, body := doRawRequest(n.t, n.api.Handler, newJSONRequest(n.t, http.MethodPost, "/api/v1/weather-delay/cancel-night", `{"idempotencyKey":"cancel-1"}`, map[string]string{"Authorization": "Bearer " + n.token}))
			if resp.StatusCode != http.StatusOK {
				n.t.Fatalf("cancel-night: %d %s", resp.StatusCode, body)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			fastCancelShutdownPoll(t)
			n := newParkedPowerDown(t)
			before := n.session()
			cancel(n)
			weatherDelayCancelShutdownBackground.Wait()
			events, _, err := n.st.ListEvents(context.Background(), 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			said := 0
			for _, e := range events {
				if strings.Contains(e.Summary, "shutting down for the night") {
					t.Fatalf("Activity says %q on a night that stays as it is", e.Summary)
				}
				if strings.Contains(e.Summary, "turned no power off") {
					said++
				}
			}
			if said != 1 {
				t.Fatalf("Activity says %d times that no power was turned off, want once", said)
			}
			if got := countCancelNightShutdownAudits(t, n.st); got != 1 {
				t.Fatalf("weather cancel shutdowns = %d, want 1, or this test proves nothing", got)
			}
			n.mustStayParked()
			if got := n.session(); !got.StateEnteredAt.Equal(before.StateEnteredAt) {
				t.Fatalf("state entered at %v, want it unchanged at %v", got.StateEnteredAt, before.StateEnteredAt)
			}
			if rows, err := n.st.ListNightCueOutboxRowsForPhase(context.Background(), before.ID, nightPhaseShutdownStep); err != nil || len(rows) != 0 {
				t.Fatalf("power rows = %+v, err %v; want none", rows, err)
			}
			n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
			n.mustFinishPowerDown()
		})
	}
}

// newUnstoppedPowerDown is a degraded night, playing its show or resting, whose
// power down was asked for before a restart.
func newUnstoppedPowerDown(t *testing.T, state string) *lightsNight {
	t.Helper()
	n := newLightsNight(t, parkedPowerDownActions)
	n.api.h.fppCommandConfirmDeadline, n.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
	n.openToFirstShow()
	n.update(func(r *store.NightSessionRecord) {
		r.State, r.ShutdownIntent, r.AdmissionClosed = state, "power-down", true
		r.Degraded, r.DegradedReason = true, nightDegradedReason(nightDegradedNoReasonFact)
	})
	return n
}

func TestParkedPowerDown_EndSessionOnANightNotStoppedYet(t *testing.T) {
	for _, state := range []string{nightStateLive, nightStateRestingIntershow} {
		t.Run(state, func(t *testing.T) {
			n := newUnstoppedPowerDown(t, state)
			n.restart(time.Minute)
			stops := n.count("stop")
			n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeApplied)
			if got := n.powerReason(); got != nightPowerDownParkedReason {
				t.Fatalf("reason right after End session = %q, want that the power down did not run", got)
			}
			if state == nightStateLive {
				n.tick()
				if n.count("stop") == stops || n.powerDownBegan() {
					t.Fatalf("stops %d to %d, power down began=%v; want the show stopped and power left on", stops, n.count("stop"), n.powerDownBegan())
				}
			}
			n.mustStayParked()
			n.restart(time.Minute)
			n.mustStayParked()
			n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeApplied)
			n.mustFinishPowerDown()
		})
	}
	t.Run("restarted before the stop was sent", func(t *testing.T) {
		n := newUnstoppedPowerDown(t, nightStateLive)
		n.restart(time.Minute)
		n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeApplied)
		stops := n.count("stop")
		n.restart(time.Minute)
		n.mustStayParked()
		if n.count("stop") == stops {
			t.Fatal("the show was never stopped")
		}
	})
	t.Run("power down asked for again since", func(t *testing.T) {
		n := newUnstoppedPowerDown(t, nightStateLive)
		n.restart(time.Minute)
		n.emergencyLevel("stop-power-down", "stop-1")
		n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeApplied)
		n.mustFinishPowerDown()
	})
	t.Run("the command given again changes nothing but counts", func(t *testing.T) {
		n := newUnstoppedPowerDown(t, nightStateLive)
		n.update(func(r *store.NightSessionRecord) {
			at := n.now
			r.FinalShowRequested, r.FinalShowRequestedAt = true, &at
		})
		n.restart(time.Minute)
		n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeIdempotentNoOp)
		n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeApplied)
		n.mustFinishPowerDown()
	})
	t.Run("stop and power down while fading out counts", func(t *testing.T) {
		n := newUnstoppedPowerDown(t, nightStateFadingOut)
		n.restart(time.Minute)
		if got := n.emergencyLevel("stop-power-down", "stop-1").NightSession.Outcome; got != nightOutcomeIdempotentNoOp {
			t.Fatalf("outcome = %q, want nothing changed, or this test proves nothing", got)
		}
		n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeApplied)
		n.mustFinishPowerDown()
	})
	t.Run("no restart", func(t *testing.T) {
		n := newUnstoppedPowerDown(t, nightStateLive)
		n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeApplied)
		n.mustFinishPowerDown()
	})
}

func TestEmergencyStopPowerDown_SaysWhyNoSequenceRan(t *testing.T) {
	for name, c := range map[string]struct{ phase, want string }{
		"none set up":   {nightShutdownPowerPhaseNotConfigured, nightNothingToRunReason},
		"stopped early": {"Power down stopped early in FM, so some power may still be on. Check it by hand.", nightNothingRanEndedReason},
	} {
		t.Run(name, func(t *testing.T) {
			n := newParkedPowerDown(t)
			n.update(func(r *store.NightSessionRecord) { r.PowerPhase = c.phase })
			got := n.emergencyLevel("stop-power-down", "stop-1")
			if len(got.ShutdownSequences) != 0 || got.NightSession.Reason != c.want {
				t.Fatalf("sequences %v, night %+v; want none and %q", got.ShutdownSequences, got.NightSession, c.want)
			}
		})
	}
}

// The hard stop already sent every power off action, so nothing may invite the
// operator to send them again.
func TestHardStop_OnADegradedNightNotStoppedYetSettlesItsPowerDown(t *testing.T) {
	for _, state := range []string{nightStateLive, nightStateRestingIntershow, nightStateFadingOut} {
		t.Run(state, func(t *testing.T) {
			n := newUnstoppedPowerDown(t, state)
			n.restart(time.Minute)
			if got := n.emergencyLevel("hard-stop", "stop-1").ShutdownSequences; !reflect.DeepEqual(got, []string{"fm"}) {
				t.Fatalf("shutdownSequences = %v, want fm", got)
			}
			n.api.h.sitePowerRuns.Wait()
			n.mustCommandOutcome(nightCommandEndSession, `{}`, nightOutcomeIdempotentNoOp)
			n.mustCommandOutcome(nightCommandPowerDownPresentation, `{}`, nightOutcomeIdempotentNoOp)
			if got := n.emergencyLevel("stop-power-down", "stop-2").ShutdownSequences; len(got) != 0 {
				t.Fatalf("shutdownSequences after the hard stop = %v, want none", got)
			}
			n.runFor(15*time.Second, n.host.setIdle)
			if n.powerDownBegan() || n.powerReason() != nightHardStopPowerReason {
				t.Fatalf("began=%v, reason %q; want only the hard stop's own sends", n.powerDownBegan(), n.powerReason())
			}
		})
	}
}

// On a night still running, asking again is what lets End session run the power
// down, so a refused request must not count.
func TestPowerDownAskedAgain_BeforeTheNightStopsObeysInterlocks(t *testing.T) {
	api, brokers, token, _, _ := setupNightInterlockRawFixture(t, nightBlockInterlockJSON("cooldown", "power-down-presentation"))
	st := api.h.deps.NightSessions.(*store.Store)
	mustNightCommand(t, api, token, nightCommandPrepareSite)
	rec := mustGetCurrentSession(t, st)
	at := testNow.Add(-time.Hour)
	rec.State, rec.ShutdownIntent, rec.Degraded, rec.AdmissionClosed = nightStateLive, "power-down", true, true
	rec.FinalShowRequested, rec.FinalShowRequestedAt = true, &at
	if err := st.UpdateNightSession(context.Background(), rec, testNow); err != nil {
		t.Fatal(err)
	}
	nightNotePowerDownAskedBefore(api.h.deps, NightRestart{}.leaving(rec))

	brokers.msg = broker.Message{Payload: []byte("false")}
	if status, problem := nightCommandProblem(t, api, token, nightCommandPowerDownPresentation); status != http.StatusConflict {
		t.Fatalf("status = %d, want 409; problem: %+v", status, problem)
	}
	if !nightPowerDownAskedBefore(api.h.deps, rec.ID) {
		t.Fatal("a refused request counted as asking again")
	}
	brokers.msg = broker.Message{Payload: []byte("true")}
	mustNightCommand(t, api, token, nightCommandPowerDownPresentation)
	if nightPowerDownAskedBefore(api.h.deps, rec.ID) {
		t.Fatal("an accepted request did not count")
	}
}
