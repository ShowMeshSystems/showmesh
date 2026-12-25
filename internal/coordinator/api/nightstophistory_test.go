package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

const (
	lostEventText = "event history has no entry for this command"
	lostCycleText = "history does not show how this show ended"
)

// newLiveNightRig is a night whose show is playing, with its cycle row open.
func newLiveNightRig(t *testing.T) *nightEventRig {
	t.Helper()
	ctx := context.Background()
	rig := newNightEventRig(t, nil)
	mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
	rec := rig.session(t)
	rec.State, rec.Cycle, rec.ShowCommitted = nightStateLive, 1, true
	if err := rig.st.UpdateNightSession(ctx, rec, time.Now()); err != nil {
		t.Fatalf("make the session live: %v", err)
	}
	if err := rig.st.OpenNightCycleOutcome(ctx, rec.ID, rec.Cycle, time.Now()); err != nil {
		t.Fatalf("open cycle: %v", err)
	}
	return rig
}

// failCycleClose breaks closing a cycle row: raise is ABORT, ROLLBACK or nightFailAtCommit.
func (r *nightEventRig) failCycleClose(t *testing.T, raise string) {
	t.Helper()
	if raise == nightFailAtCommit {
		r.execRaw(t, `
			CREATE TABLE cycle_probe (node_id TEXT REFERENCES nodes (node_id) DEFERRABLE INITIALLY DEFERRED);
			CREATE TRIGGER fail_cycle AFTER UPDATE ON night_cycle_outcomes
			BEGIN INSERT INTO cycle_probe VALUES ('no-such-node'); END;
		`)
		return
	}
	r.execRaw(t, `
		CREATE TRIGGER fail_cycle BEFORE UPDATE ON night_cycle_outcomes
		BEGIN SELECT RAISE(`+raise+`, 'injected cycle failure'); END;
	`)
}

func (r *nightEventRig) onlyCycle(t *testing.T) store.NightCycleOutcomeRecord {
	t.Helper()
	rows, err := r.st.ListNightCycleOutcomes(context.Background(), r.session(t).ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("cycle rows = %+v, error = %v, want exactly one", rows, err)
	}
	return rows[0]
}

type liveStop struct {
	name, state string
	command     string // "" for an emergency stop step, which records no event
	run         func(*testing.T, *nightEventRig) (outcome, reason string)
}

func liveStops() []liveStop {
	command := func(cmd, body string) func(*testing.T, *nightEventRig) (string, string) {
		return func(t *testing.T, r *nightEventRig) (string, string) {
			t.Helper()
			resp, raw := nightCommandRawBody(t, r.api, r.token, cmd, body)
			var out v1.NightCommandResponse
			if err := json.Unmarshal(raw, &out); err != nil || resp.StatusCode != http.StatusAccepted {
				t.Fatalf("status = %d, decode error = %v; body: %s", resp.StatusCode, err, raw)
			}
			if out.Command.AttributionDegraded {
				t.Fatalf("command = %+v, want its audit entry saved", out.Command)
			}
			return out.Command.Outcome, out.Command.Reason
		}
	}
	emergency := func(step func(*handlers, context.Context, time.Time, identity.AuditEntry) v1.EmergencyStopNightSessionOutcome) func(*testing.T, *nightEventRig) (string, string) {
		return func(t *testing.T, r *nightEventRig) (string, string) {
			t.Helper()
			out := step(r.api.h, context.Background(), time.Now(), identity.AuditEntry{PrincipalID: "operator-1", Form: identity.FormToken})
			if out.Error != "" {
				t.Fatalf("outcome = %+v, want no error", out)
			}
			return out.Outcome, out.Reason
		}
	}
	return []liveStop{
		{"end session", nightStateStopped, nightCommandEndSession, command(nightCommandEndSession, `{}`)},
		{"forced power down", nightStateStopped, nightCommandPowerDownPresentation, command(nightCommandPowerDownPresentation, `{"force":true}`)},
		{"emergency power down", nightStateFadingOut, "", emergency((*handlers).nightEmergencyPowerDown)},
		{"emergency end session", nightStateStopped, "", emergency((*handlers).nightEmergencyEndSession)},
	}
}

func TestNightStopHistory_LostHistoryNeverFailsAStop(t *testing.T) {
	failures := []string{"", "ABORT", "ROLLBACK", nightFailAtCommit}
	for _, stop := range liveStops() {
		for _, cycleFails := range failures {
			for _, eventFails := range failures {
				if stop.command == "" && eventFails != "" {
					continue
				}
				t.Run(stop.name+"/cycle "+cycleFails+"/event "+eventFails, func(t *testing.T) {
					t.Parallel()
					rig := newLiveNightRig(t)
					if cycleFails != "" {
						rig.failCycleClose(t, cycleFails)
					}
					if eventFails != "" {
						rig.failAppliedEvents(t, eventFails)
					}

					outcome, reason := stop.run(t, rig)
					if outcome != nightOutcomeApplied {
						t.Fatalf("outcome = %q, want %q", outcome, nightOutcomeApplied)
					}
					if got := rig.sessionState(t); got != stop.state {
						t.Fatalf("state = %q, want %q", got, stop.state)
					}
					if got, want := strings.Contains(reason, lostCycleText), cycleFails != ""; got != want {
						t.Fatalf("reason = %q, want the lost ending reported: %v", reason, want)
					}
					if got, want := strings.Contains(reason, lostEventText), eventFails != ""; got != want {
						t.Fatalf("reason = %q, want the lost event reported: %v", reason, want)
					}
					// Losing one kind of history must not lose the other.
					if row := rig.onlyCycle(t); (row.EndedAt == nil) != (cycleFails != "") {
						t.Fatalf("cycle row = %+v, want it left open: %v", row, cycleFails != "")
					} else if row.EndedAt != nil && row.Outcome != store.NightCycleOutcomeStopped {
						t.Fatalf("cycle outcome = %q, want %q", row.Outcome, store.NightCycleOutcomeStopped)
					}
					if stop.command != "" {
						want := 1
						if eventFails != "" {
							want = 0
						}
						if got := len(rig.appliedFor(t, stop.command)); got != want {
							t.Fatalf("applied events = %d, want %d", got, want)
						}
					}
				})
			}
		}
	}
}

// cancelAfterCommitStore ends the caller's context once a transaction has committed.
type cancelAfterCommitStore struct {
	NightSessionStore
	cancel context.CancelFunc
}

func (s cancelAfterCommitStore) InTx(ctx context.Context, fn func(context.Context, *store.Tx) error) error {
	defer s.cancel()
	return s.NightSessionStore.InTx(ctx, fn)
}

func TestNightStopHistory_CycleClosesAfterTheCallerDisconnects(t *testing.T) {
	rig := newLiveNightRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	rig.api.h.deps.NightSessions = cancelAfterCommitStore{rig.st, cancel}

	rig.api.h.nightEmergencyEndSession(ctx, time.Now(), identity.AuditEntry{PrincipalID: "operator-1", Form: identity.FormToken})
	if got := rig.sessionState(t); got != nightStateStopped {
		t.Fatalf("state = %q, want %q", got, nightStateStopped)
	}
	if row := rig.onlyCycle(t); row.EndedAt == nil {
		t.Fatalf("cycle row = %+v, want it closed", row)
	}
}

func TestNightStopHistory_StartupClosesALostEndingAsUnknown(t *testing.T) {
	ctx := context.Background()
	rig := newLiveNightRig(t)
	rig.failCycleClose(t, "ABORT")
	stopped := mustNightCommand(t, rig.api, rig.token, nightCommandEndSession)
	if len(stopped.Session.FinishedCycles) != 0 {
		t.Fatalf("finished cycles = %+v, want none while the ending is not saved", stopped.Session.FinishedCycles)
	}
	rig.dropTrigger(t, "fail_cycle")

	deps := Dependencies{NightSessions: rig.st}.withDefaults()
	if err := reconcileOpenNightCycleOutcomesOnStartup(ctx, deps, time.Now().Add(48*time.Hour), testLogger()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	row := rig.onlyCycle(t)
	if row.EndedAt == nil || row.Outcome != store.NightCycleOutcomeUnknown || row.Reason != nightCycleEndingLostReason {
		t.Fatalf("cycle row = %+v, want it closed as unknown", row)
	}
	if want := rig.session(t).StateEnteredAt; !row.EndedAt.Equal(want) {
		t.Fatalf("ended at = %v, want when the session stopped, %v", row.EndedAt, want)
	}
}

func TestNightStopHistory_StartupClosesAShowStillLiveAsInterrupted(t *testing.T) {
	rig := newLiveNightRig(t)
	deps := Dependencies{NightSessions: rig.st}.withDefaults()
	if err := reconcileOpenNightCycleOutcomesOnStartup(context.Background(), deps, time.Now(), testLogger()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if row := rig.onlyCycle(t); row.EndedAt == nil || row.Outcome != store.NightCycleOutcomeInterrupted {
		t.Fatalf("cycle row = %+v, want it closed as interrupted", row)
	}
}
