package store

import (
	"context"
	"testing"
	"time"
)

func TestMigrationV51AppliesOnADatabaseAtV50(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	buildStoreAtVersion(t, dir, 50)
	st, err := open(ctx, dir, nil, time.Now)
	if err != nil {
		t.Fatalf("open (should apply migration 51): %v", err)
	}
	defer func() { _ = st.Close() }()
	if recs, err := st.ListCompanionStatuses(ctx); err != nil || len(recs) != 0 {
		t.Fatalf("ListCompanionStatuses after v51 = %+v, err %v; want none", recs, err)
	}
}

func TestCompanionStatusKeepsOneRowPerAccountAndCompanion(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	for _, id := range []string{"p1", "p2"} {
		if _, err := st.CreatePrincipal(ctx, PrincipalRecord{ID: id, Name: id, Kind: "machine", Role: "companion"}); err != nil {
			t.Fatalf("CreatePrincipal: %v", err)
		}
	}
	at := time.Date(2026, 12, 24, 20, 0, 1, 500, time.UTC)
	rec := CompanionStatusRecord{PrincipalID: "p1", CompanionID: "booth", PrincipalName: "mac-1", Name: "Booth", LastReportAt: at, StatusJSON: `{"version":"1"}`}
	other := rec
	other.PrincipalID, other.PrincipalName = "p2", "mac-2"
	newer := rec
	newer.LastReportAt, newer.StatusJSON = at.Add(time.Minute), `{"version":"2"}`
	for _, r := range []CompanionStatusRecord{rec, other, newer} {
		if err := st.PutCompanionStatus(ctx, r); err != nil {
			t.Fatalf("PutCompanionStatus: %v", err)
		}
	}
	got, err := st.ListCompanionStatuses(ctx)
	if err != nil || len(got) != 2 || got[0] != newer || got[1] != other {
		t.Fatalf("ListCompanionStatuses = %+v, err %v; want %+v and %+v", got, err, newer, other)
	}
	if err := st.InTx(ctx, func(ctx context.Context, tx *Tx) error { return tx.DeleteCompanionStatus(ctx, "p1", "booth") }); err != nil {
		t.Fatalf("DeleteCompanionStatus: %v", err)
	}
	if got, err = st.ListCompanionStatuses(ctx); err != nil || len(got) != 1 || got[0] != other {
		t.Fatalf("after delete = %+v, err %v; want only %+v", got, err, other)
	}
	if err := st.DeletePrincipal(ctx, "p2"); err != nil {
		t.Fatalf("DeletePrincipal: %v", err)
	}
	if got, err = st.ListCompanionStatuses(ctx); err != nil || len(got) != 0 {
		t.Fatalf("after deleting the account = %+v, err %v; want none", got, err)
	}
	if err := st.PutCompanionStatus(ctx, other); err == nil {
		t.Fatal("a status for a deleted account was stored")
	}
	if err := st.PutCompanionStatus(ctx, CompanionStatusRecord{CompanionID: "booth"}); err == nil {
		t.Fatal("a status with no account was stored")
	}
}
