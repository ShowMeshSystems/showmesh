package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// stickAuditWritesSQL makes an audit entry's insert run for seconds unless something
// interrupts it. A node's silence is left out: its write does not wait for the players' stops.
const stickAuditWritesSQL = slowRowsSQL + `
	CREATE TRIGGER slow_audit BEFORE INSERT ON audit_log WHEN NEW.action <> '` + audioNodeSilenceAction + `'
	BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE a.n + b.n + c.n = NEW.id; END;
`

// stopBackstop only catches a hang. What these tests check is the order of events,
// because a slow test machine can delay any send.
const stopBackstop = 5 * time.Second

// writeLog records when the writes a stop must not wait for start and finish.
type writeLog struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func (l *writeLog) note(what string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = map[string]time.Time{}
	}
	if _, ok := l.seen[what]; !ok {
		l.seen[what] = time.Now()
	}
}

func (l *writeLog) at(what string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seen[what]
}

const auditStarted, silenceDone, closeStarted = "audit started", "silence done", "close started"

type loggedIdentity struct {
	identity.Service
	log *writeLog
}

func (i loggedIdentity) WriteAudit(ctx context.Context, e identity.AuditEntry) error {
	i.log.note(auditStarted)
	return i.Service.WriteAudit(ctx, e)
}

func (i loggedIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	var action string
	err := i.Service.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		e, err := fn(ctx, tx)
		if action = e.Action; action != audioNodeSilenceAction {
			i.log.note(auditStarted)
		}
		return e, err
	})
	if action == audioNodeSilenceAction {
		i.log.note(silenceDone)
	}
	return err
}

type loggedNightStore struct {
	NightSessionStore
	log *writeLog
}

func (s loggedNightStore) CloseNightCycleOutcome(ctx context.Context, id string, cycle int64, at time.Time, outcome, reason string) error {
	s.log.note(closeStarted)
	return s.NightSessionStore.CloseNightCycleOutcome(ctx, id, cycle, at, outcome, reason)
}

func TestStopWrites_AStuckAuditWriteDoesNotHoldUpTheStop(t *testing.T) {
	for _, level := range []string{"stop", "stop-power-down", "hard-stop"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			r := newResumeHarness(t)
			r.api.h.fppCommandConfirmDeadline, r.api.h.fppCommandPollInterval = 50*time.Millisecond, 10*time.Millisecond
			r.createLiveSession()
			execRawSQL(t, r.storeDir, stickAuditWritesSQL)
			log := &writeLog{}
			r.api.h.deps.Identity = loggedIdentity{r.api.h.deps.Identity, log}

			waited := r.fireEmergencyStop(level, func() {
				if !log.at(auditStarted).IsZero() {
					t.Error("an audit write started before the stop reached the player")
				}
			})
			t.Logf("sent after %s", waited)
			if waited >= stopBackstop {
				t.Fatalf("the player waited %s for its stop", waited)
			}
			if log.at(auditStarted).IsZero() {
				t.Fatal("no audit write was attempted after the stop")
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

			want := stopAuditUnsavedReason
			if route == "stop-power-down" {
				want = nightNothingRanUnsavedReason // This night also has nothing to power off.
			}
			if out := postEmergencyStop(t, r.api, r.token, route); out == nil || out.Error != "" || out.Reason != want {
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
	log := &writeLog{}
	f.api.h.deps.Identity = loggedIdentity{f.api.h.deps.Identity, log}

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
			if done := log.at(silenceDone); done.IsZero() || !at.Before(done) || at.Sub(start) >= stopBackstop {
				t.Fatalf("stop %d arrived after %s, want it before the node's write finished", i+1, at.Sub(start))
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
	log := &writeLog{}
	r.api.h.deps.NightSessions = loggedNightStore{r.api.h.deps.NightSessions, log}

	start := time.Now()
	r.fireEmergencyStop("hard-stop", nil)
	r.api.h.sitePowerRuns.Wait()
	for i := range 3 {
		select {
		case at := <-resolume.sent:
			t.Logf("sent after %s", at.Sub(start))
			if closed := log.at(closeStarted); closed.IsZero() || !at.Before(closed) || at.Sub(start) >= stopBackstop {
				t.Fatalf("step %d was sent after %s, want it before the history close started", i+1, at.Sub(start))
			}
		default:
			t.Fatalf("%d steps were sent, want 3", i)
		}
	}
}

func TestStopWrites_ALossIsAddedToTheReasonAlreadyThere(t *testing.T) {
	for name, tc := range map[string]struct {
		reason               string
		auditLost, cycleLost bool
		want                 string
	}{
		"nothing lost":                  {nightNothingToRunReason, false, false, nightNothingToRunReason},
		"nothing to run, cycle lost":    {nightNothingToRunReason, false, true, nightNothingToRunUnsavedReason},
		"nothing to run, audit lost":    {nightNothingToRunReason, true, false, nightNothingRanUnsavedReason},
		"nothing to run, both lost":     {nightNothingToRunReason, true, true, nightNothingRanUnsavedReason},
		"already finished, cycle lost":  {nightNothingRanFinishedReason, false, true, nightNothingRanUnsavedReason},
		"sequences unread, audit lost":  {nightSequencesUnreadReason, true, false, nightUnreadUnsavedReason},
		"no earlier reason, cycle lost": {"", false, true, nightCycleUnsavedReason},
	} {
		t.Run(name, func(t *testing.T) {
			r := newResumeHarness(t)
			r.createLiveSession()
			if tc.cycleLost {
				execRawSQL(t, r.storeDir, `CREATE TRIGGER fail_close BEFORE UPDATE ON night_cycle_outcomes BEGIN SELECT RAISE(ABORT, 'injected'); END;`)
			}
			out := v1.EmergencyStopNightSessionOutcome{Present: true, Reason: tc.reason}
			r.api.h.saveEmergencyStopHistory(context.Background(), r.now, &out, nightStopHistory{auditLost: tc.auditLost,
				cycle: &nightCloseCycleOutcome{sessionID: "sess-1", cycle: 3, endedAt: r.now, outcome: store.NightCycleOutcomeStopped, reason: nightStopHoldCycleReason}},
				identity.AuditEntry{Timestamp: r.now, Action: auditActionEmergencyStop, Target: "stop", Kind: identity.AuditOutcome})
			if out.Reason != tc.want {
				t.Fatalf("reason = %q, want %q", out.Reason, tc.want)
			}
			if v := copycheck.Check(out.Reason); len(v) != 0 {
				t.Errorf("reason %q breaks the copy rules: %+v", out.Reason, v)
			}
		})
	}
}
