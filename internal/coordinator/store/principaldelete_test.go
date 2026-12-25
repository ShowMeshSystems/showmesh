package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDeletePrincipalCascadesTokensAndSessionsAndKeepsAudit(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()
	if _, err := st.CreatePrincipal(ctx, PrincipalRecord{ID: "p-gone", Name: "gone", Kind: "human", Role: "admin"}); err != nil {
		t.Fatalf("create principal: %v", err)
	}
	if _, err := st.CreateToken(ctx, TokenRecord{ID: "t1", PrincipalID: "p-gone", Digest: "d-token"}); err != nil {
		t.Fatalf("create token: %v", err)
	}
	if _, err := st.CreateSession(ctx, SessionRecord{ID: "s1", PrincipalID: "p-gone", Digest: "d-session"}, time.Now()); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := st.AppendAuditEntry(ctx, AuditRecord{
		Kind: "admin", Action: "session.create", PrincipalID: "p-gone", PrincipalName: "gone",
	}); err != nil {
		t.Fatalf("append audit: %v", err)
	}
	before, err := st.ListAuditEntries(ctx, 0, 0)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}

	if err := st.DeletePrincipal(ctx, "p-gone"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if _, err := st.GetPrincipal(ctx, "p-gone"); !errors.Is(err, ErrPrincipalNotFound) {
		t.Errorf("GetPrincipal err = %v, want ErrPrincipalNotFound", err)
	}
	if _, err := st.GetTokenByDigest(ctx, "d-token"); !errors.Is(err, ErrTokenNotFound) {
		t.Errorf("GetTokenByDigest err = %v, want ErrTokenNotFound", err)
	}
	if _, err := st.GetSessionByDigest(ctx, "d-session"); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("GetSessionByDigest err = %v, want ErrSessionNotFound", err)
	}
	after, err := st.ListAuditEntries(ctx, 0, 0)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if len(after) != len(before) || after[0] != before[0] {
		t.Errorf("audit rows changed: before %+v, after %+v", before, after)
	}
	if err := st.DeletePrincipal(ctx, "p-gone"); !errors.Is(err, ErrPrincipalNotFound) {
		t.Errorf("second delete err = %v, want ErrPrincipalNotFound", err)
	}
}
