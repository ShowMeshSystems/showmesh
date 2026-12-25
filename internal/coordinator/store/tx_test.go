package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestInTxCommitsOnSuccess proves the ordinary path: fn's writes are
// visible after InTx returns nil.
func TestInTxCommitsOnSuccess(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	err := st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.DeclareNode(ctx, NodeDeclarationRecord{NodeID: "node-a", Label: "A"})
		return err
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}

	rec, err := st.GetNodeDeclaration(ctx, "node-a")
	if err != nil {
		t.Fatalf("get node declaration after commit: %v", err)
	}
	if rec.Label != "A" {
		t.Errorf("Label = %q, want %q", rec.Label, "A")
	}
}

// TestInTxRollsBackOnError proves the other half: a write inside a closure
// that goes on to return an error is NOT visible afterward — the whole
// point of InTx existing (ADR-024 decision 11's same-transaction rule).
// Broken deliberately (by making fn return an error after a real write) to
// confirm this test would fail if InTx silently committed anyway.
func TestInTxRollsBackOnError(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	sentinel := errors.New("boom")
	err := st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.DeclareNode(ctx, NodeDeclarationRecord{NodeID: "node-b", Label: "B"}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("InTx error = %v, want it to wrap the sentinel", err)
	}

	if _, err := st.GetNodeDeclaration(ctx, "node-b"); !errors.Is(err, ErrNodeDeclarationNotFound) {
		t.Errorf("node declaration exists after its transaction returned an error: err = %v, want ErrNodeDeclarationNotFound", err)
	}
}

// TestInTxCommitFailureIsWrappedInErrCommitFailed proves a COMMIT that fails after fn succeeded is reported as
// ErrCommitFailed, which audit callers treat like an append failure (ADR-024 decision 11). It uses a real
// failure: defer_foreign_keys=ON moves an FK violation from the INSERT to COMMIT.
func TestInTxCommitFailureIsWrappedInErrCommitFailed(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	err := st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx,
			"INSERT INTO node_lwt (node_id, online, provenance, updated_at) VALUES (?, ?, ?, ?)",
			"no-such-node", 1, "test", "2026-01-01T00:00:00Z",
		); err != nil {
			t.Fatalf("INSERT into node_lwt failed immediately (want it deferred to COMMIT): %v", err)
		}
		return nil
	})
	if !errors.Is(err, ErrCommitFailed) {
		t.Fatalf("InTx error = %v, want it to wrap ErrCommitFailed", err)
	}
}

// TestInTxRollsBackOnPanic proves the panic half of InTx's contract: a
// panic inside fn must not leave a partial write committed, and InTx must
// re-panic rather than swallow it (recovered here only so the test itself
// can assert on the aftermath).
func TestInTxRollsBackOnPanic(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatalf("InTx did not re-panic")
			}
		}()
		_ = st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
			if _, err := tx.DeclareNode(ctx, NodeDeclarationRecord{NodeID: "node-c", Label: "C"}); err != nil {
				t.Fatalf("declare node: %v", err)
			}
			panic("deliberate panic inside InTx closure")
		})
	}()

	if _, err := st.GetNodeDeclaration(ctx, "node-c"); !errors.Is(err, ErrNodeDeclarationNotFound) {
		t.Errorf("node declaration exists after its transaction's closure panicked: err = %v, want ErrNodeDeclarationNotFound", err)
	}
}

// TestStoreMethodCalledInsideInTxPanics is acceptance criterion 3: a
// *Store method called from inside an InTx closure must panic naming the
// method, rather than hanging forever on the single-connection pool (see
// guardNotInTx's doc comment in tx.go). It bounds itself with a context
// timeout, matching TestNestedInTxPanicsRatherThanHanging and identity's
// TestCreateSessionInsideAuditedWriteClosurePanicsRatherThanHanging
// immediately below it. Without guardNotInTx, calling a *Store method from
// inside an already-open InTx blocks forever trying to acquire the same
// single-connection pool's one connection — measured: the package binary
// dies at go test's own -timeout watchdog (10 minutes by default in CI)
// with a goroutine dump and no named test failure, and this is NOT the
// last test store's suite happens to run alphabetically, so a hang here
// prevents every test after it — including
// TestNestedInTxPanicsRatherThanHanging itself — from ever reporting.
// Bounding this test the same way its two siblings already are turns that
// into a clean, named FAILURE in about 4 seconds instead.
func TestStoreMethodCalledInsideInTxPanics(t *testing.T) {
	st := openTestStore(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	var panicMsg string
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicMsg, _ = r.(string)
			}
		}()
		_ = st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
			// Calling the *Store form (not the *Tx form) from inside this
			// closure is exactly the programming error guardNotInTx exists
			// to catch — ctx here carries InTx's marker.
			_, err := st.ListNodeDeclarations(ctx)
			return err
		})
	}()

	if ctx.Err() != nil {
		t.Fatalf("Store.ListNodeDeclarations called from inside InTx hung until the test's own timeout instead of panicking (ctx.Err() = %v) — this is exactly the coordinator-wedging defect this test exists to catch", ctx.Err())
	}
	if panicMsg == "" {
		t.Fatalf("Store.ListNodeDeclarations called from inside InTx did not panic")
	}
	if !strings.Contains(panicMsg, "Store.ListNodeDeclarations") {
		t.Errorf("panic message = %q, want it to name Store.ListNodeDeclarations", panicMsg)
	}
	if !strings.Contains(panicMsg, "Tx") {
		t.Errorf("panic message = %q, want it to point at the (*Tx) method to use instead", panicMsg)
	}
}

// TestNestedInTxPanicsRatherThanHanging proves a nested InTx panics via guardNotInTx instead of blocking forever
// on the single-connection pool. The context timeout makes a regression to hanging fail quickly.
func TestNestedInTxPanicsRatherThanHanging(t *testing.T) {
	st := openTestStore(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	var panicMsg string
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicMsg, _ = r.(string)
			}
		}()
		_ = st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
			// The nested call: InTx called AGAIN with a context already
			// carrying the outer InTx's marker. This must panic rather than
			// block on the connection the outer transaction already holds.
			return st.InTx(ctx, func(ctx context.Context, tx *Tx) error {
				return nil
			})
		})
	}()

	if ctx.Err() != nil {
		t.Fatalf("nested InTx call hung until the test's own timeout instead of panicking (ctx.Err() = %v) — this is exactly the coordinator-wedging defect this test exists to catch", ctx.Err())
	}
	if panicMsg == "" {
		t.Fatalf("nested Store.InTx call did not panic")
	}
	if !strings.Contains(panicMsg, "Store.InTx") {
		t.Errorf("panic message = %q, want it to name Store.InTx", panicMsg)
	}
}

// TestGuardNotInTxAllowsOrdinaryContext proves guardNotInTx does NOT fire
// for a context that never went through InTx — the common case every
// other test in this package's suite already exercises implicitly, made
// explicit here so a future change to the marker's zero-value handling
// cannot silently start panicking on every ordinary call.
func TestGuardNotInTxAllowsOrdinaryContext(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("guardNotInTx panicked on an ordinary (non-InTx) context: %v", r)
		}
	}()
	guardNotInTx(context.Background(), "Store.Whatever")
}
