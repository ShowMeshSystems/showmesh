package store

import (
	"context"
	"testing"
	"time"
)

func TestCloseNightCycleOutcomeNeverEndsAShowBeforeItStarted(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	started := time.Date(2026, 10, 31, 20, 0, 0, 500, time.UTC)
	for cycle, tc := range map[int64]struct{ ended, want time.Time }{
		1: {started.Add(-time.Nanosecond), started},
		2: {started.Add(time.Nanosecond), started.Add(time.Nanosecond)},
	} {
		if err := st.OpenNightCycleOutcome(ctx, "sess-1", cycle, started); err != nil {
			t.Fatalf("open cycle %d: %v", cycle, err)
		}
		if err := st.CloseNightCycleOutcome(ctx, "sess-1", cycle, tc.ended, NightCycleOutcomeStopped, "stopped"); err != nil {
			t.Fatalf("close cycle %d: %v", cycle, err)
		}
		rows, err := st.ListNightCycleOutcomes(ctx, "sess-1")
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if got := rows[len(rows)-1]; got.EndedAt == nil {
			t.Fatalf("cycle row = %+v, want it closed", got)
		}
		for _, row := range rows {
			if row.Cycle == cycle && !row.EndedAt.Equal(tc.want) {
				t.Fatalf("cycle %d ended at %v, want %v", cycle, row.EndedAt, tc.want)
			}
		}
	}
}
