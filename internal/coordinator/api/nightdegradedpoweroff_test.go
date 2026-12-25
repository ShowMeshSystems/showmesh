package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

func degradedStoppedPowerDown(stoppedAt time.Time) store.NightSessionRecord {
	rec := fadingOutSession(stoppedAt, "power-down")
	rec.State = nightStateStopped
	rec.PowerPhase = nightPowerPhaseConfiguredNotDispatched
	rec.Degraded, rec.DegradedReason = true, "FPP stopped reporting."
	return rec
}

// restartNight starts a new process over f's store at at. An unread session is
// one the startup read failed for.
func restartNight(t *testing.T, f *nightShutdownFixture, at time.Time, unread bool) {
	t.Helper()
	deps := f.h.deps
	if unread {
		deps.NightSessions = unreadableNightStore{deps.NightSessions}
	}
	restart, err := ReconcileNightSessionOnStartup(context.Background(), deps, fixedClock(at), testLogger())
	if (err != nil) != unread || restart.SessionUnread != unread {
		t.Fatalf("reconcile: %+v, %v", restart, err)
	}
	f.h.nightLoopStartedAt = at
	(&NightLoop{h: f.h}).CheckRestart(restart)
}

// clockAfterRestart is how far the clock moved from the stop to the restart.
var clockAfterRestart = map[string]time.Duration{"back": -time.Hour, "unchanged": 0, "forward": 48 * time.Hour}

func TestNightTick_DegradedPowerDownParkedBeforeStartupIsLeftAlone(t *testing.T) {
	stoppedAt := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
	for clock, moved := range clockAfterRestart {
		for _, unread := range []bool{false, true} {
			for _, emergencyMarker := range []bool{false, true} {
				t.Run(fmt.Sprintf("clock %s/unread=%v/emergency=%v", clock, unread, emergencyMarker), func(t *testing.T) {
					now := stoppedAt.Add(moved)
					f, res := newPowerDownFallbackFixture(t, &now, degradedStoppedPowerDown(stoppedAt))
					ctx := context.Background()
					if emergencyMarker {
						if err := f.h.nightMarkEmergencySelection(ctx, stoppedAt, mustGetCurrentSession(t, f.store)); err != nil {
							t.Fatalf("mark emergency selection: %v", err)
						}
					}
					restartNight(t, f, now, unread)

					f.h.nightTick(ctx, now)
					now = now.Add(2 * nightShutdownStopConfirmDeadline)
					f.h.nightTick(ctx, now)

					got := mustGetCurrentSession(t, f.store)
					if res.callCount() != 0 || len(f.sentCommands()) != 0 || got.PowerPhase != nightPowerPhaseConfiguredNotDispatched {
						t.Fatalf("sequence calls %d, FPP commands %v, powerPhase %q; want a night parked before startup left alone",
							res.callCount(), f.sentCommands(), got.PowerPhase)
					}
				})
			}
		}
	}
}

func TestNightTick_DegradedPowerDownAskedForAfterStartupRuns(t *testing.T) {
	enteredAt := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
	for clock, moved := range clockAfterRestart {
		for _, state := range []string{nightStateStopped, nightStateEndOfNightResting} {
			t.Run("clock "+clock+"/"+state, func(t *testing.T) {
				now := enteredAt.Add(moved)
				rec := degradedStoppedPowerDown(enteredAt)
				rec.State, rec.ShutdownIntent, rec.PowerPhase = state, "", ""
				f, res := newPowerDownFallbackFixture(t, &now, rec)
				restartNight(t, f, now, false)
				ctx := context.Background()
				f.h.nightTick(ctx, now)

				if err := f.store.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
					cur, _, err := tx.GetCurrentNightSession(ctx)
					if err != nil {
						return err
					}
					out, _, err := f.h.nightPowerDownPresentationApply(ctx, tx, &cur, now, nil, nightShutdownOrdinary, nightPowerDownRelease)
					if err != nil {
						return err
					}
					return tx.UpdateNightSession(ctx, out.result, now)
				}); err != nil {
					t.Fatalf("ask for the power down: %v", err)
				}
				for range 4 {
					now = now.Add(nightShutdownStopConfirmDeadline + time.Second)
					f.h.nightTick(ctx, now)
				}
				if res.callCount() != 1 {
					t.Fatalf("sequence calls = %d (session %+v), want the power down the operator asked for", res.callCount(), mustGetCurrentSession(t, f.store))
				}
			})
		}
	}
}

// A fast clock corrected after startup leaves the stop earlier than the start.
func TestNightTick_DegradedPowerDownRunsAfterTheClockIsCorrected(t *testing.T) {
	now := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
	rec := degradedStoppedPowerDown(now)
	rec.State, rec.PowerPhase = nightStateFadingOut, ""
	f, res := newPowerDownFallbackFixture(t, &now, rec)
	now = now.Add(time.Hour)
	restartNight(t, f, now, false)
	now = now.Add(-30 * time.Minute)
	for range 4 {
		f.h.nightTick(context.Background(), now)
		now = now.Add(nightShutdownStopConfirmDeadline + time.Second)
	}
	if res.callCount() != 1 {
		t.Fatalf("sequence calls = %d (session %+v), want the power down started", res.callCount(), mustGetCurrentSession(t, f.store))
	}
}

func TestNightTick_DegradedPowerDownStoppedAfterStartupStillPowersDown(t *testing.T) {
	now := time.Date(2026, 10, 31, 23, 0, 0, 0, time.UTC)
	rec := fadingOutSession(now, "power-down")
	rec.Degraded, rec.DegradedReason = true, "FPP stopped reporting."
	f, res := newPowerDownFallbackFixture(t, &now, rec)
	restartNight(t, f, now.Add(-time.Minute), false)
	ctx := context.Background()

	f.h.nightTick(ctx, now)
	now = now.Add(nightShutdownStopConfirmDeadline + time.Second)
	f.h.nightTick(ctx, now)
	if got := mustGetCurrentSession(t, f.store); got.State != nightStateStopped {
		t.Fatalf("state = %q, want stopped after the confirm deadline", got.State)
	}
	now = now.Add(time.Second)
	f.h.nightTick(ctx, now)
	if res.callCount() != 1 {
		t.Fatalf("sequence calls = %d, want the power down started after the fallback", res.callCount())
	}
}

func TestNightTick_DegradedPowerDownBegunBeforeRestartResumes(t *testing.T) {
	t.Run("unconfirmed stop", func(t *testing.T) {
		now := time.Date(2026, 10, 31, 23, 10, 0, 0, time.UTC)
		rec := degradedStoppedPowerDown(now.Add(-time.Minute))
		sentAt := now.Add(-time.Minute)
		rec.BoundaryJSON = encodeNightBoundary(nightStopUnconfirmedBoundary(nightStopUnconfirmedFact, "player-01", &sentAt))
		f, res := newPowerDownFallbackFixture(t, &now, rec)
		restartNight(t, f, now, false)

		f.h.nightTick(context.Background(), now)
		if res.callCount() != 1 {
			t.Fatalf("sequence calls = %d, want the power down resumed", res.callCount())
		}
	})
	t.Run("step already sent", func(t *testing.T) {
		now := time.Date(2026, 10, 31, 23, 10, 0, 0, time.UTC)
		f, _ := newPowerDownFallbackFixture(t, &now, degradedStoppedPowerDown(now.Add(-time.Minute)))
		restartNight(t, f, now, false)
		ctx := context.Background()
		resolvedAt := now.Add(-30 * time.Second)
		if err := f.store.InsertNightCueOutboxRow(ctx, store.NightCueOutboxRecord{
			ID: "row-1", SessionID: "sess-1", Cycle: 1, Phase: nightPhaseShutdownStep, CueName: nightShutdownStepName("night", "fm", 0),
			State: nightCueStateResolved, Outcome: nightCueOutcomeConfirmed, ResolvedAt: &resolvedAt,
		}, resolvedAt); err != nil {
			t.Fatalf("insert outbox row: %v", err)
		}

		f.h.nightTick(ctx, now)
		if got := mustGetCurrentSession(t, f.store); got.PowerPhase != "Power down finished." {
			t.Fatalf("powerPhase = %q, want the power down finished after the restart", got.PowerPhase)
		}
	})
}
