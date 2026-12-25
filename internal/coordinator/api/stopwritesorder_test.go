package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// stickAuditWritesSQL makes an audit entry's insert run for seconds unless something
// interrupts it. A node's silence is left out: its write comes first and has no limit.
const stickAuditWritesSQL = slowRowsSQL + `
	CREATE TRIGGER slow_audit BEFORE INSERT ON audit_log WHEN NEW.action <> '` + audioNodeSilenceAction + `'
	BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE a.n + b.n + c.n = NEW.id; END;
`

func TestStopWrites_AStuckAuditWriteDoesNotHoldUpTheStop(t *testing.T) {
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.api.h.fppCommandConfirmDeadline, r.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
			r.createLiveSession()
			execRawSQL(t, r.storeDir, stickAuditWritesSQL)

			waited := r.fireEmergencyStop(level, nil)
			t.Logf("sent after %s", waited)
			if waited >= 100*time.Millisecond {
				t.Fatalf("the player waited %s for its stop, want under 100ms", waited)
			}
			// The same key again answers from the stop's command row, which was saved without its audit entry.
			if level == "stop" {
				if _, err := r.st.GetCommandByIdempotencyKey(context.Background(), emergencyStopInstanceIdempotencyKey("stop-1", "player-01")); err != nil {
					t.Fatalf("the stop's command row: %v, want it saved", err)
				}
			}
		})
	}
}

func TestStopWrites_TheAnswerReportsALostAuditEntry(t *testing.T) {
	for _, route := range []string{"stop", "stop-power-down", "hard-stop/fire"} {
		t.Run(route, func(t *testing.T) {
			r := newResumeHarness(t)
			r.api.h.fppCommandConfirmDeadline, r.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
			r.createLiveSession()
			execRawSQL(t, r.storeDir, `CREATE TRIGGER fail_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT, 'injected'); END;`)

			if out := postEmergencyStop(t, r.api, r.token, route); out == nil || out.Error != "" || out.Reason != stopAuditUnsavedReason {
				t.Fatalf("night step = %+v, want the lost audit entry reported and no error", out)
			}
		})
	}
}

func TestStopWrites_TheAnswerReportsALostAuditEntryWithNoNight(t *testing.T) {
	f := newEmergencyStopFixture(t, time.Now())
	execRawSQL(t, f.storeDir, `CREATE TRIGGER fail_dispatch_audit BEFORE INSERT ON audit_log WHEN NEW.kind = 'dispatch'
		BEGIN SELECT RAISE(ABORT, 'injected'); END;`)
	if out := postEmergencyStop(t, f.api, f.adminToken, "stop"); out == nil || out.Present || out.Reason != stopAuditUnsavedReason {
		t.Fatalf("night step = %+v, want no night and the player's lost audit entry reported", out)
	}
}

func TestStopWrites_TheNightStepIsStillAudited(t *testing.T) {
	for route, action := range map[string]string{
		"stop-power-down": "night." + nightCommandPowerDownPresentation,
		"hard-stop/fire":  "night." + nightCommandEndSession,
		"cancel night":    "night." + nightCommandPowerDownPresentation,
	} {
		t.Run(route, func(t *testing.T) {
			fastCancelShutdownPoll(t)
			r := newWeatherDelayCancelShutdownHarness(t)
			r.startLiveSession()
			if route == "cancel night" {
				r.cancelNight()
				weatherDelayCancelShutdownBackground.Wait()
			} else {
				postEmergencyStop(t, r.api, r.token, route)
			}
			entries, err := r.st.ListAuditEntries(context.Background(), 0, 0)
			if err != nil {
				t.Fatalf("list audit entries: %v", err)
			}
			if !slices.ContainsFunc(entries, func(e store.AuditRecord) bool { return e.Action == action && e.Target == "sess-1" }) {
				t.Fatalf("no %s entry in %+v", action, entries)
			}
		})
	}
}

// slowFPPLister gives another target time to start writing before a player's own reads.
type slowFPPLister struct{ *fakeFPPLister }

func (l slowFPPLister) ListInstances(ctx context.Context) ([]FPPInstanceView, error) {
	time.Sleep(15 * time.Millisecond)
	return l.fakeFPPLister.ListInstances(ctx)
}

func TestStopWrites_OneTargetsWritesDoNotHoldUpAnotherPlayersStop(t *testing.T) {
	const players = 4
	reached := make(chan time.Time, players)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached <- time.Now()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	fpp := &fakeFPPLister{}
	for _, id := range []string{"player-01", "player-02", "player-03", "player-04"} {
		fpp.views = append(fpp.views, FPPInstanceView{InstanceID: id, Endpoint: srv.URL})
	}
	pub := &fakeAudioPublisher{result: mqttproto.ResultPayload{Outcome: mqttproto.OutcomeConfirmed}}
	f := newEmergencyStopFixtureWithDeps(t, time.Now(), slowFPPLister{fpp}, nil, nil, pub, "player-01")
	putConfigForTest(t, f.st, config.AudioNodeConfigKind, "node-a", `{}`)
	// The node's own write holds the database for about a second.
	execRawSQL(t, f.storeDir, slowRowsSQL+`
		CREATE TRIGGER slow_silence BEFORE INSERT ON audit_log WHEN NEW.action = '`+audioNodeSilenceAction+`'
		BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE c.n <= 40 AND a.n + b.n + c.n = NEW.id; END;
	`)

	start := time.Now()
	resp, body := doRawRequest(t, f.api.Handler, newJSONRequest(t, http.MethodPost, "/api/v1/emergency-stop/stop", `{"idempotencyKey":"stop-1"}`,
		map[string]string{"Authorization": "Bearer " + f.adminToken}))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", resp.StatusCode, body)
	}
	for i := range players {
		select {
		case at := <-reached:
			t.Logf("sent after %s", at.Sub(start))
			if waited := at.Sub(start); waited >= 100*time.Millisecond {
				t.Fatalf("stop %d arrived after %s, want under 100ms", i+1, waited)
			}
		default:
			t.Fatalf("%d stops arrived, want %d", i, players)
		}
	}
}

func TestStopWrites_AStuckHistoryCloseDoesNotHoldUpTheShutdownSequence(t *testing.T) {
	r := newResumeHarness(t)
	r.api.h.fppCommandConfirmDeadline, r.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
	resolume := &timedResolume{sent: make(chan time.Time, 8), fakeResolumeActionDispatcher: &fakeResolumeActionDispatcher{
		results: map[string]ResolumeActionResult{"blackout": resolumeConfirmed("dark", r.now)},
	}}
	r.api.h.deps.ResolumeActions = resolume
	putNightAction(t, r.st, "lamps-off", config.ShowActionPayload{
		Show: "halloween-2026", Label: "Lamps off", SafetyClass: config.ShowSafetyClassNone,
		Target: config.ShowActionTarget{Integration: config.ShowActionIntegrationResolume, Action: "blackout", Ref: map[string]any{}},
	})
	putConfigForTest(t, r.st, config.ShowSitePowerConfigKind, config.ShowSitePowerConfigObjectID,
		`{"shutdownSequences":[{"id":"lamps","label":"Lamps","steps":[{"action":"lamps-off"},{"action":"lamps-off"},{"action":"lamps-off"}]}]}`)
	r.createLiveSession()
	execRawSQL(t, r.storeDir, slowRowsSQL+`
		CREATE TRIGGER slow_close BEFORE UPDATE ON night_cycle_outcomes
		BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE a.n + b.n + c.n = NEW.cycle + 5000; END;
	`)

	start := time.Now()
	r.fireEmergencyStop("hard-stop", nil)
	r.api.h.sitePowerRuns.Wait()
	for i := range 3 {
		select {
		case at := <-resolume.sent:
			t.Logf("sent after %s", at.Sub(start))
			if waited := at.Sub(start); waited >= 100*time.Millisecond {
				t.Fatalf("step %d was sent after %s, want under 100ms", i+1, waited)
			}
		default:
			t.Fatalf("%d steps were sent, want 3", i)
		}
	}
}
