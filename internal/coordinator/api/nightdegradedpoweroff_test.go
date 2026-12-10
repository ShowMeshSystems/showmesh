package api

import (
	"context"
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

func TestNightTick_DegradedPowerDownParkedBeforeStartupIsLeftAlone(t *testing.T) {
	for _, emergencyMarker := range []bool{false, true} {
		now := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
		f, res := newPowerDownFallbackFixture(t, &now, degradedStoppedPowerDown(now.Add(-48*time.Hour)))
		f.h.nightLoopStartedAt = now
		ctx := context.Background()
		if emergencyMarker {
			if err := f.h.nightMarkEmergencySelection(ctx, now.Add(-48*time.Hour), mustGetCurrentSession(t, f.store)); err != nil {
				t.Fatalf("mark emergency selection: %v", err)
			}
		}

		f.h.nightTick(ctx, now)
		now = now.Add(2 * nightShutdownStopConfirmDeadline)
		f.h.nightTick(ctx, now)

		got := mustGetCurrentSession(t, f.store)
		if res.callCount() != 0 || len(f.sentCommands()) != 0 || got.PowerPhase != nightPowerPhaseConfiguredNotDispatched {
			t.Fatalf("emergency marker %v: sequence calls %d, FPP commands %v, powerPhase %q; want a night parked before startup left alone",
				emergencyMarker, res.callCount(), f.sentCommands(), got.PowerPhase)
		}
	}
}

func TestNightTick_DegradedPowerDownStoppedAfterStartupStillPowersDown(t *testing.T) {
	now := time.Date(2026, 10, 31, 23, 0, 0, 0, time.UTC)
	rec := fadingOutSession(now, "power-down")
	rec.Degraded, rec.DegradedReason = true, "FPP stopped reporting."
	f, res := newPowerDownFallbackFixture(t, &now, rec)
	f.h.nightLoopStartedAt = now.Add(-time.Minute)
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
		f.h.nightLoopStartedAt = now

		f.h.nightTick(context.Background(), now)
		if res.callCount() != 1 {
			t.Fatalf("sequence calls = %d, want the power down resumed", res.callCount())
		}
	})
	t.Run("step already sent", func(t *testing.T) {
		now := time.Date(2026, 10, 31, 23, 10, 0, 0, time.UTC)
		f, _ := newPowerDownFallbackFixture(t, &now, degradedStoppedPowerDown(now.Add(-time.Minute)))
		f.h.nightLoopStartedAt = now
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
