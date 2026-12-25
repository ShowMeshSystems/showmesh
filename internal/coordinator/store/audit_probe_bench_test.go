package store

import (
	"context"
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A probe must fail on the real INSERT, which the closed-store test cannot show because it fails at BeginTx.
// Read-only comes from a second connection with mode=ro, not chmod, because root ignores file permissions.
// If mode=ro stops failing the INSERT on some platform, say so here rather than forcing the test green.
func TestProbeAuditWriteFailsAgainstARealReadOnlyDatabaseFile(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := open(ctx, dir, nil, time.Now)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	dbPath := filepath.Join(dir, dbFileName)
	roDSN := "file:" + dbPath + "?" + url.Values{
		"mode":          {"ro"},
		"_journal_mode": {"WAL"},
		"_foreign_keys": {"on"},
		"_busy_timeout": {"5000"},
	}.Encode()
	roDB, err := sql.Open("sqlite", roDSN)
	if err != nil {
		t.Fatalf("sql.Open mode=ro: %v", err)
	}
	t.Cleanup(func() { _ = roDB.Close() })
	roDB.SetMaxOpenConns(1)
	if err := roDB.PingContext(ctx); err != nil {
		t.Fatalf("ping mode=ro connection failed, before ProbeAuditWrite ever ran: %v "+
			"(this is not the failure this test means to exercise; if this is now expected on this platform, "+
			"say so rather than working around it)", err)
	}

	// A bare literal, not open()/Open(): the only thing this test needs
	// from Store is db and now, and going through open() would run
	// migrate(), which itself may need to write.
	roStore := &Store{db: roDB, now: time.Now}

	err = roStore.ProbeAuditWrite(ctx)
	if err == nil {
		t.Fatal("ProbeAuditWrite against a mode=ro connection = nil error, want a real write failure; " +
			"a degenerate probe (a PRAGMA check, a scratch table, a no-op transaction) could pass every other " +
			"test in this file while returning nil here")
	}
	if !strings.Contains(err.Error(), "readonly") {
		t.Errorf("ProbeAuditWrite error = %q, want it to name the real cause (readonly database); "+
			"a generic failure here would not distinguish a real write attempt from a connectivity check", err.Error())
	}
}

// TestProbeAuditWriteDoesNotConsumeTheCountPruneTrigger proves a rolled-back probe leaves the prune counter and
// timestamp alone. Probes run far more often than real audit writes, so a probe that advanced them would
// consume prune triggers and delay real pruning.
func TestProbeAuditWriteDoesNotConsumeTheCountPruneTrigger(t *testing.T) {
	st := openTestStore(t, nil, WithMaxAuditRows(1), WithMaxAuditAge(0))
	ctx := context.Background()

	for i := 0; i < 99; i++ {
		if _, err := st.AppendAuditEntry(ctx, AuditRecord{Kind: "admin", Action: "x"}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if err := st.ProbeAuditWrite(ctx); err != nil {
		t.Fatalf("ProbeAuditWrite: %v", err)
	}
	// The probe must not have moved the count-based prune trigger: this,
	// the 100th REAL append, is what should fire it.
	if _, err := st.AppendAuditEntry(ctx, AuditRecord{Kind: "admin", Action: "the-100th-real-append"}); err != nil {
		t.Fatalf("100th real append: %v", err)
	}
	got, err := st.ListAuditEntries(ctx, 0, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("after 99 real appends, 1 probe, then the 100th real append (maxAuditRows=1): len(got) = %d, want 1. "+
			"A probe that silently consumed the count-based prune trigger would leave this unbounded until the 200th real append instead.", len(got))
	}
	if got[0].Action != "the-100th-real-append" {
		t.Fatalf("surviving row action = %q, want %q (the newest)", got[0].Action, "the-100th-real-append")
	}
}

// BenchmarkProbeAuditWrite measures the probe's cost against an empty store, which understates production.
// BenchmarkProbeAuditWriteAgainstPopulatedTable is the number that matters.
func BenchmarkProbeAuditWrite(b *testing.B) {
	ctx := context.Background()
	dir := b.TempDir()
	st, err := open(ctx, dir, nil, time.Now)
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.ProbeAuditWrite(ctx); err != nil {
			b.Fatalf("ProbeAuditWrite: %v", err)
		}
	}
}

// BenchmarkProbeAuditWriteAgainstPopulatedTable measures the probe against 50,000 rows. The pool has one
// connection, so every other database access waits for it. The probe never prunes, so its cost should track
// a plain INSERT.
func BenchmarkProbeAuditWriteAgainstPopulatedTable(b *testing.B) {
	ctx := context.Background()
	dir := b.TempDir()
	st, err := open(ctx, dir, nil, time.Now, WithMaxAuditRows(1_000_000), WithMaxAuditAge(0))
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	const seedRows = 50_000
	for i := 0; i < seedRows; i++ {
		if _, err := st.AppendAuditEntry(ctx, AuditRecord{Kind: "admin", Action: "seed"}); err != nil {
			b.Fatalf("seed append %d: %v", i, err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.ProbeAuditWrite(ctx); err != nil {
			b.Fatalf("ProbeAuditWrite: %v", err)
		}
	}
}
