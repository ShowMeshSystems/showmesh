package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestInsertCommandDuplicateIdempotencyKeyReturnsDuplicateError proves the
// single-goroutine half of acceptance criterion 5: a second insert with an
// already-used idempotency_key never creates a second row and returns a
// *DuplicateCommandError carrying the pre-existing row, never a bare
// generic error a caller could not distinguish from any other failure.
func TestInsertCommandDuplicateIdempotencyKeyReturnsDuplicateError(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	first, err := st.InsertCommand(ctx, CommandRecord{
		ID: "cmd-1", IdempotencyKey: "idem-1", Action: "stop_playlist", State: "dispatched",
	})
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}

	_, err = st.InsertCommand(ctx, CommandRecord{
		ID: "cmd-2", IdempotencyKey: "idem-1", Action: "stop_playlist", State: "dispatched",
	})
	if err == nil {
		t.Fatalf("second insert with the same idempotency key succeeded, want a duplicate error")
	}
	if !errors.Is(err, ErrCommandIdempotencyKeyExists) {
		t.Fatalf("error = %v, want it to wrap ErrCommandIdempotencyKeyExists", err)
	}
	var dup *DuplicateCommandError
	if !errors.As(err, &dup) {
		t.Fatalf("error = %v, want errors.As to find a *DuplicateCommandError", err)
	}
	if dup.Existing.ID != first.ID {
		t.Errorf("DuplicateCommandError.Existing.ID = %q, want %q (the original row)", dup.Existing.ID, first.ID)
	}

	all, err := st.ListCommands(ctx, 0)
	if err != nil {
		t.Fatalf("list commands: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("len(all) = %d, want exactly 1 row after a duplicate insert attempt", len(all))
	}
}

// TestInsertCommandConcurrentDuplicateProducesExactlyOneRow is acceptance
// criterion 5, proven under real concurrency rather than only sequentially:
// "two concurrent inserts of the same idempotency_key produce exactly one
// row and a distinguishable duplicate error carrying the existing row."
// This package's connection pool is capped at 1 (store.go's open()), so
// the two goroutines' inserts are serialized by the driver itself — this
// test exists to prove the OUTCOME (one row, one error, no hang, no silent
// data loss) rather than to exercise any particular interleaving.
//
// It also checks each duplicate's Existing.ID names the winner, since a caller needs the original result and
// errors.Is alone cannot show that.
func TestInsertCommandConcurrentDuplicateProducesExactlyOneRow(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	const n = 8
	var wg sync.WaitGroup
	results := make([]error, n)
	records := make([]CommandRecord, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec, err := st.InsertCommand(ctx, CommandRecord{
				ID: idFor(i), IdempotencyKey: "idem-race", Action: "stop_playlist", State: "dispatched",
			})
			results[i] = err
			records[i] = rec
		}(i)
	}
	wg.Wait()

	var succeeded, duplicated int
	var winnerID string
	for i, err := range results {
		switch {
		case err == nil:
			succeeded++
			winnerID = records[i].ID
		case errors.Is(err, ErrCommandIdempotencyKeyExists):
			duplicated++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("succeeded = %d, want exactly 1", succeeded)
	}
	if duplicated != n-1 {
		t.Errorf("duplicated = %d, want %d", duplicated, n-1)
	}

	for i, err := range results {
		if err == nil {
			continue
		}
		var dup *DuplicateCommandError
		if !errors.As(err, &dup) {
			t.Errorf("goroutine %d: error = %v, want errors.As to find a *DuplicateCommandError", i, err)
			continue
		}
		if dup.Existing.ID != winnerID {
			t.Errorf("goroutine %d: DuplicateCommandError.Existing.ID = %q, want %q (the command that actually won the insert)", i, dup.Existing.ID, winnerID)
		}
		if dup.Existing.IdempotencyKey != "idem-race" {
			t.Errorf("goroutine %d: DuplicateCommandError.Existing.IdempotencyKey = %q, want %q", i, dup.Existing.IdempotencyKey, "idem-race")
		}
	}

	all, err := st.ListCommands(ctx, 0)
	if err != nil {
		t.Fatalf("list commands: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("len(all) = %d, want exactly 1 row after %d concurrent inserts of the same idempotency key", len(all), n)
	}
}

// idFor generates cmd-race-a, cmd-race-b, ... for
// TestInsertCommandConcurrentDuplicateProducesExactlyOneRow. F12 nit:
// string(rune('a'+i)) degrades silently past i=25 (wraps into punctuation
// and non-letter runes rather than erroring) — harmless today because the
// test's own n=8 never gets close, but worth flagging here rather than
// leaving a future reader to discover it by raising n past 26 and getting
// confusing IDs instead of a clear failure.
func idFor(i int) string {
	return "cmd-race-" + string(rune('a'+i))
}

// TestInsertCommandDispatchedResolvedNilOnInsert proves a new command is never dispatched or resolved (ARCHITECTURE
// §8.1), whatever the caller sets. It must pass non-nil DispatchedAt/ResolvedAt: with nil input it would pass
// even if InsertCommand did not clear them.
func TestInsertCommandDispatchedResolvedNilOnInsert(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	callerDispatchedAt := mustTime(t, "2020-01-01T00:00:00Z")
	callerResolvedAt := mustTime(t, "2020-01-02T00:00:00Z")
	rec, err := st.InsertCommand(ctx, CommandRecord{
		ID: "cmd-1", IdempotencyKey: "idem-1", Action: "stop_playlist", State: "dispatched",
		DispatchedAt: &callerDispatchedAt, ResolvedAt: &callerResolvedAt,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if rec.DispatchedAt != nil {
		t.Errorf("DispatchedAt = %v, want nil on insert (even though the caller passed a non-nil value in)", rec.DispatchedAt)
	}
	if rec.ResolvedAt != nil {
		t.Errorf("ResolvedAt = %v, want nil on insert (even though the caller passed a non-nil value in)", rec.ResolvedAt)
	}

	got, err := st.GetCommand(ctx, "cmd-1")
	if err != nil {
		t.Fatalf("get command: %v", err)
	}
	if got.DispatchedAt != nil || got.ResolvedAt != nil {
		t.Errorf("stored row has DispatchedAt=%v ResolvedAt=%v, want both nil", got.DispatchedAt, got.ResolvedAt)
	}
}

// TestPruneCommandsByRowCount exercises both pruneCommands deletes. Three inserts never reach
// pruneEveryNCommands, so advancing past pruneCheckInterval is what fires the pass that enforces the row bound.
func TestPruneCommandsByRowCount(t *testing.T) {
	clock := &fakeClock{t: mustTime(t, "2026-01-01T00:00:00Z")}
	st := openTestStore(t, clock, WithMaxCommandRows(2), WithMaxCommandAge(0))
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		id := idFor(i)
		if _, err := st.InsertCommand(ctx, CommandRecord{
			ID: id, IdempotencyKey: "idem-" + id, Action: "stop_playlist", State: "dispatched",
		}); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
		clock.advance(2 * time.Hour)
	}

	got, err := st.ListCommands(ctx, 0)
	if err != nil {
		t.Fatalf("list commands: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2 (maxCommandRows=2 keeps only the newest two — a prune pass must actually have fired)", len(got))
	}
}

// TestPruneCommandsByAge is TestPruneCommandsByRowCount's age-bound
// sibling, mirroring TestPruneAuditByAge exactly.
func TestPruneCommandsByAge(t *testing.T) {
	clock := &fakeClock{t: mustTime(t, "2026-01-01T00:00:00Z")}
	st := openTestStore(t, clock, WithMaxCommandAge(24*time.Hour), WithMaxCommandRows(1_000_000))
	ctx := context.Background()

	if _, err := st.InsertCommand(ctx, CommandRecord{
		ID: "cmd-old", IdempotencyKey: "idem-old", Action: "stop_playlist", State: "dispatched",
	}); err != nil {
		t.Fatalf("insert old: %v", err)
	}
	// Advance well past both maxCommandAge and pruneCheckInterval so the
	// next insert's age-triggered prune pass actually evicts the old row.
	clock.advance(48 * time.Hour)
	if _, err := st.InsertCommand(ctx, CommandRecord{
		ID: "cmd-new", IdempotencyKey: "idem-new", Action: "stop_playlist", State: "dispatched",
	}); err != nil {
		t.Fatalf("insert new: %v", err)
	}

	got, err := st.ListCommands(ctx, 0)
	if err != nil {
		t.Fatalf("list commands: %v", err)
	}
	if len(got) != 1 || got[0].ID != "cmd-new" {
		t.Fatalf("got = %+v, want only the command younger than maxCommandAge", got)
	}
}

// TestUpdateCommandOutcomeOnlyTouchesGivenFields proves
// [CommandOutcomeUpdate]'s partial-update contract: setting only
// DispatchedAt must leave State/ResolvedAt/etc. exactly as they were.
func TestUpdateCommandOutcomeOnlyTouchesGivenFields(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	if _, err := st.InsertCommand(ctx, CommandRecord{
		ID: "cmd-1", IdempotencyKey: "idem-1", Action: "stop_playlist", State: "pending",
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	now := st.now()
	if err := st.UpdateCommandOutcome(ctx, "cmd-1", CommandOutcomeUpdate{DispatchedAt: &now}); err != nil {
		t.Fatalf("update outcome: %v", err)
	}

	got, err := st.GetCommand(ctx, "cmd-1")
	if err != nil {
		t.Fatalf("get command: %v", err)
	}
	if got.DispatchedAt == nil {
		t.Fatalf("DispatchedAt still nil after update")
	}
	if got.State != "pending" {
		t.Errorf("State = %q, want it unchanged (\"pending\")", got.State)
	}
	if got.ResolvedAt != nil {
		t.Errorf("ResolvedAt = %v, want nil (not part of this update)", got.ResolvedAt)
	}
}

func TestGetLatestCommandByIdempotencyKeyPrefix(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()
	base := time.Date(2026, 10, 31, 20, 0, 0, 0, time.UTC)
	for i, key := range []string{"night:a:1:show:1", "night:a:1:show:2", "night:a:1:resting:3", "night:a:10:show:4", "operator"} {
		if _, err := st.InsertCommand(ctx, CommandRecord{ID: key, IdempotencyKey: key, Action: "start_playlist", State: "dispatched", CreatedAt: base.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := st.GetLatestCommandByIdempotencyKeyPrefix(ctx, "night:a:1:show:"); err != nil || got.ID != "night:a:1:show:2" {
		t.Fatalf("latest = %q (err %v), want the newest show start of cycle 1", got.ID, err)
	}
	if _, err := st.GetLatestCommandByIdempotencyKeyPrefix(ctx, "night:a:2:show:"); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("error = %v, want ErrCommandNotFound", err)
	}
}
