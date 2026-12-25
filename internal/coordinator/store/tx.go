package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ADR-024 decision 11: a coordinator-local state change and its audit entry are written in the same
// transaction, so the two succeed or fail together.

// querier is what *sql.DB and *sql.Tx share. Repository methods that manage no transaction are written
// against it, so each statement is defined once for both [Store] and [Tx] and the two cannot diverge.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Tx is a [Store.InTx] transaction handle whose methods run the same SQL as their [Store] siblings.
// Only this package can construct one. A closure can keep it past InTx, but every later use then
// fails with database/sql's "already committed or rolled back" error.
type Tx struct {
	tx *sql.Tx
	s  *Store

	// hooks queues the prune-trigger bookkeeping (an in-memory counter Add,
	// or a last-prune-time Store) that appendEvent/appendAuditEntry/
	// insertCommand/startDiscoveryRun/createMacroRun register instead of
	// mutating those fields directly. InTx below runs the queue only after
	// sqlTx.Commit succeeds, so a caller composing a write through this Tx
	// and later returning an error (or the commit itself failing) leaves
	// every counter and timestamp exactly where it was: see [commitHook]'s
	// doc comment for why.
	hooks pruneHooks
}

// after implements [commitHook]: Tx queues, it never runs immediately,
// because the *sql.Tx it wraps is owned by whatever [Store.InTx] caller is
// composing this write with others and is not yet known to have committed.
func (t *Tx) after(fn func()) {
	t.hooks.after(fn)
}

// inTxMarkerKey is the unexported context key [Store.InTx] stamps onto the
// context it passes to its closure, and [guardNotInTx] checks for.
// Unexported so no other package can construct a colliding key or forge
// the marker from outside this package.
type inTxMarkerKey struct{}

// InTx runs fn in one transaction: commit on nil, rollback on error or panic. fn holds the only
// connection, so it must do no slow work or network I/O. Inside fn use the [Tx], never a *Store method
// or a nested InTx. A command sent outward is committed before it is dispatched (ADR-024 decision 11).
func (s *Store) InTx(ctx context.Context, fn func(context.Context, *Tx) error) (err error) {
	guardNotInTx(ctx, "Store.InTx")

	sqlTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = sqlTx.Rollback() // no-op once Commit has succeeded; also fires on a panic in fn
		}
	}()

	txCtx := context.WithValue(ctx, inTxMarkerKey{}, true)
	tx := &Tx{tx: sqlTx, s: s}

	if ferr := fn(txCtx, tx); ferr != nil {
		return ferr
	}
	if cerr := sqlTx.Commit(); cerr != nil {
		return fmt.Errorf("%w: %v", ErrCommitFailed, cerr)
	}
	committed = true
	tx.hooks.run()
	return nil
}

// ErrCommitFailed wraps a failure of the COMMIT statement itself, after fn
// already returned nil (so every write fn made was accepted by the
// database up to that point). This is a distinct failure mode from an
// error fn returns directly: fn's own error means fn decided not to
// proceed, or hit a problem making one specific write; ErrCommitFailed
// means every write fn made was individually fine and the failure is in
// making them durable together, atomically, e.g. a disk that fills
// between the last write and the fsync COMMIT performs. A caller that
// treats "the append inside fn failed" and "the whole transaction could
// not be made durable at commit" as the same class of event (ADR-024
// decision 11: neither can be attributed) checks for this with errors.Is,
// the same way it already checks for a sentinel fn itself might return.
var ErrCommitFailed = errors.New("store: commit failed")

// commitHook defers or runs prune-trigger bookkeeping, which is in memory and does not roll back.
// Inside a transaction it must run only after commit ([pruneHooks]); a write made straight on *sql.DB
// is already committed, so it runs at once (immediateHook).
type commitHook interface {
	after(fn func())
}

// pruneHooks is the zero-value-ready [commitHook] that queues instead of
// running immediately. [Tx] embeds one (see its after method); a Store
// method that manages its own transaction (e.g. [Store.AppendEvent])
// declares a local pruneHooks, passes it to the shared append/insert body,
// and calls run itself right after its own sqlTx.Commit succeeds.
type pruneHooks struct {
	fns []func()
}

func (h *pruneHooks) after(fn func()) {
	h.fns = append(h.fns, fn)
}

// run executes every queued function, in the order they were queued. Only
// ever called after the transaction that produced them has committed.
func (h *pruneHooks) run() {
	for _, fn := range h.fns {
		fn()
	}
}

// immediateHook is the [commitHook] for a write with no enclosing
// transaction to roll back: see [commitHook]'s doc comment for exactly
// which Store methods use it and why that is safe.
type immediateHook struct{}

func (immediateHook) after(fn func()) { fn() }

// guardNotInTx panics on a *Store call made with InTx's context, which would otherwise block forever on
// the only connection. [Store.Readiness] takes no context and is unguarded: called inside InTx, its
// ping times out and reports a busy store as not ready.
func guardNotInTx(ctx context.Context, method string) {
	if v, _ := ctx.Value(inTxMarkerKey{}).(bool); v {
		hint := "use the equivalent (*Tx) method instead"
		if method == "Store.InTx" {
			hint = "compose your write using the *Tx already passed to your fn instead of opening a second, nested transaction"
		}
		panic(fmt.Sprintf(
			"store: %s called with a context derived from inside Store.InTx; this package's connection pool "+
				"is capped at 1 (see store.go's open()), so this call would block forever waiting for the "+
				"connection the open transaction already holds — %s",
			method, hint))
	}
}
