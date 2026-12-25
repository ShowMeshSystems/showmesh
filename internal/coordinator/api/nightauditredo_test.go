package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// auditGap runs between once, after a night command's failed audit write has
// returned and before the command reacts to it.
type auditGap struct {
	identity.Service
	between func()
}

func (g *auditGap) reach(err error) error {
	if run := g.between; err != nil && run != nil {
		g.between = nil
		run()
	}
	return err
}

func (g *auditGap) WriteAudit(ctx context.Context, entry identity.AuditEntry) error {
	return g.reach(g.Service.WriteAudit(ctx, entry))
}

func (g *auditGap) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	return g.reach(g.Service.AuditedWrite(ctx, fn))
}

// newAuditGapRig is a prepared night whose audit writes all fail.
func newAuditGapRig(t *testing.T) (*nightEventRig, *auditGap) {
	t.Helper()
	gap := &auditGap{}
	rig := newNightEventRig(t, func(d *Dependencies, _ *store.Store) {
		gap.Service = d.Identity
		d.Identity = gap
		d.FPP = nightWireFPPForReadiness(t)
	})
	mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
	mustNightCommand(t, rig.api, rig.token, nightCommandRunReadiness)
	installFailAuditTrigger(t, rig.storeDir)
	return rig, gap
}

func (r *nightEventRig) session(t *testing.T) store.NightSessionRecord {
	t.Helper()
	cur, ok, err := r.st.GetCurrentNightSession(context.Background())
	if err != nil || !ok {
		t.Fatalf("get current night session: present = %v, error = %v", ok, err)
	}
	return cur
}

func TestNightAuditRedo_ExemptCommandKeepsAnotherRequestsChange(t *testing.T) {
	rig, gap := newAuditGapRig(t)
	ran := false
	gap.between = func() {
		ran = true
		mustNightCommand(t, rig.api, rig.token, nightCommandEndSession)
	}

	out := mustNightCommand(t, rig.api, rig.token, nightCommandFadeOutNight)
	if !ran || !out.Command.AttributionDegraded {
		t.Fatalf("other request ran = %v, command = %+v, want the audit write to fail", ran, out.Command)
	}
	got := rig.session(t)
	if got.State != nightStateStopped || got.Issuer.Command != nightCommandEndSession {
		t.Fatalf("session = %q by %q, want the other request's end session to survive", got.State, got.Issuer.Command)
	}
	if !got.AttributionDegraded {
		t.Fatal("the session does not record that an audit entry was lost")
	}
}

func TestNightAuditRedo_ExemptCommandMarksItsOwnSession(t *testing.T) {
	rig, gap := newAuditGapRig(t)
	first := rig.session(t)
	gap.between = func() {
		if err := rig.st.CreateNightSession(context.Background(), store.NightSessionRecord{
			ID: "next-night", ConfigObjectID: first.ConfigObjectID, ConfigRevision: first.ConfigRevision,
			State: nightStatePreparing, StateEnteredAt: first.StateEnteredAt,
		}, first.CreatedAt.AddDate(0, 0, 1)); err != nil {
			t.Errorf("create the next session: %v", err)
		}
	}
	mustNightCommand(t, rig.api, rig.token, nightCommandEndSession)

	if next := rig.session(t); next.ID != "next-night" || next.State != nightStatePreparing || next.AttributionDegraded {
		t.Fatalf("next session = %+v, want it untouched", next)
	}
	ended, err := rig.st.GetNightSession(context.Background(), first.ID)
	if err != nil {
		t.Fatalf("get the ended session: %v", err)
	}
	if ended.State != nightStateStopped || !ended.AttributionDegraded {
		t.Fatalf("ended session = %+v, want stopped and marked", ended)
	}
}

func TestNightAuditRedo_GatedCommandKeepsAnotherRequestsChange(t *testing.T) {
	rig, gap := newAuditGapRig(t)
	before := rig.session(t).ReadinessID
	gap.between = func() { mustNightCommand(t, rig.api, rig.token, nightCommandStartPreshow) }

	out := mustNightCommand(t, rig.api, rig.token, nightCommandRunReadiness)
	if !out.Command.AttributionDegraded || out.Session.State != nightStatePreshow {
		t.Fatalf("command = %+v in state %q, want applied over the other request's preshow", out.Command, out.Session.State)
	}
	got := rig.session(t)
	if got.State != nightStatePreshow {
		t.Fatalf("state = %q, want the other request's %q", got.State, nightStatePreshow)
	}
	readiness, err := rig.st.GetLatestNightReadiness(context.Background(), got.ID)
	if err != nil || got.ReadinessID == before || got.ReadinessID != readiness.ID {
		t.Fatalf("session readiness = %q, latest = %q, before = %q, error = %v", got.ReadinessID, readiness.ID, before, err)
	}
}

func TestNightAuditRedo_GatedCommandIsRefusedWhenTheNightEnded(t *testing.T) {
	rig, gap := newAuditGapRig(t)
	gap.between = func() { mustNightCommand(t, rig.api, rig.token, nightCommandEndSession) }

	status, p := nightCommandProblem(t, rig.api, rig.token, nightCommandRunReadiness)
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409; problem: %+v", status, p)
	}
	if got := rig.session(t).State; got != nightStateStopped {
		t.Fatalf("state = %q, want the ended night to stay %q", got, nightStateStopped)
	}
}

func (r *nightEventRig) auditRows(t *testing.T, action string) int {
	t.Helper()
	recs, err := r.st.ListAuditEntriesNewestFirst(context.Background(), 0, store.MaxAuditPageSize)
	if err != nil {
		t.Fatalf("list audit entries: %v", err)
	}
	n := 0
	for _, rec := range recs {
		if rec.Action == action {
			n++
		}
	}
	return n
}

func TestNightCommandResponse_ReportsAuditAndEventSeparately(t *testing.T) {
	stops := map[string]bool{nightCommandEndSession: true, nightCommandFadeOutNight: true, nightCommandPowerDownPresentation: true}
	const missing = "The event history has no entry for this command."
	for _, command := range []string{nightCommandPrepareSite, nightCommandEndSession, nightCommandFadeOutNight, nightCommandPowerDownPresentation} {
		for _, tc := range []struct {
			name       string
			auditFails bool
			eventRaise string
		}{
			{"both saved", false, ""},
			{"audit saved, event failed", false, "ABORT"},
			{"audit saved, event rolled back", false, "ROLLBACK"},
			{"audit failed, event saved", true, ""},
			{"both failed", true, "ABORT"},
			{"both failed, event rolled back", true, "ROLLBACK"},
			{"audit saved, event breaks the commit", false, nightFailAtCommit},
			{"both failed, event breaks the commit", true, nightFailAtCommit},
		} {
			t.Run(command+" "+tc.name, func(t *testing.T) {
				rig := newNightEventRig(t, nil)
				if stops[command] {
					mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
				}
				if tc.eventRaise != "" {
					rig.failAppliedEvents(t, tc.eventRaise)
				}
				if tc.auditFails {
					installFailAuditTrigger(t, rig.storeDir)
				}

				resp, body := nightCommandRaw(t, rig.api, rig.token, command)
				var out v1.NightCommandResponse
				if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusAccepted {
					t.Fatalf("status = %d, decode error = %v; body: %s", resp.StatusCode, err, body)
				}
				if out.Command.Outcome != nightOutcomeApplied || out.Command.AttributionDegraded != tc.auditFails || out.Session.AttributionDegraded != tc.auditFails {
					t.Fatalf("command = %+v, session degraded = %v, want applied and %v", out.Command, out.Session.AttributionDegraded, tc.auditFails)
				}
				if got, want := strings.Contains(out.Command.Reason, missing), tc.eventRaise != ""; got != want {
					t.Fatalf("reason = %q, want the missing entry reported: %v", out.Command.Reason, want)
				}
				if got := rig.session(t); got.State != out.Session.State || got.AttributionDegraded != tc.auditFails {
					t.Fatalf("stored state = %q, degraded = %v, want %q and %v", got.State, got.AttributionDegraded, out.Session.State, tc.auditFails)
				}
				wantEvents, wantAudits := 1, 1
				if tc.eventRaise != "" {
					wantEvents = 0
				}
				if tc.auditFails {
					wantAudits = 0
				}
				if got := len(rig.appliedFor(t, command)); got != wantEvents {
					t.Fatalf("applied events = %d, want %d", got, wantEvents)
				}
				if got := rig.auditRows(t, nightCommandAuditAction(command)); got != wantAudits {
					t.Fatalf("audit rows = %d, want %d", got, wantAudits)
				}
			})
		}
	}
}

func TestNightCommandResponse_AnEarlierLostAuditEntryIsNotThisCommands(t *testing.T) {
	rig, _ := newAuditGapRig(t)
	mustNightCommand(t, rig.api, rig.token, nightCommandFadeOutNight)
	rig.dropTrigger(t, "fail_audit")

	out := mustNightCommand(t, rig.api, rig.token, nightCommandEndSession)
	if out.Command.AttributionDegraded || !out.Session.AttributionDegraded {
		t.Fatalf("command degraded = %v, session degraded = %v, want false and true",
			out.Command.AttributionDegraded, out.Session.AttributionDegraded)
	}
}

func TestNightCommandResponse_FailedReadinessEventDoesNotCountAsALostAudit(t *testing.T) {
	for _, raise := range []string{"ABORT", "ROLLBACK", nightFailAtCommit} {
		t.Run(raise, func(t *testing.T) { testFailedReadinessEvent(t, raise) })
	}
}

func testFailedReadinessEvent(t *testing.T, raise string) {
	rig := newNightEventRig(t, func(d *Dependencies, _ *store.Store) { d.FPP = nightWireFPPForReadiness(t) })
	mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
	rig.failEvents(t, eventCategoryNightReadinessComplete, raise)

	out := mustNightCommand(t, rig.api, rig.token, nightCommandRunReadiness)
	if out.Command.AttributionDegraded || out.Command.Reason != nightEventUnsavedReason {
		t.Fatalf("command = %+v, want the audit entry saved and the missing entry reported", out.Command)
	}
	got := rig.session(t)
	readiness, err := rig.st.GetLatestNightReadiness(context.Background(), got.ID)
	if err != nil || readiness.ID != got.ReadinessID {
		t.Fatalf("session readiness = %q, latest = %q, error = %v", got.ReadinessID, readiness.ID, err)
	}
	if n := rig.auditRows(t, nightCommandAuditAction(nightCommandRunReadiness)); n != 1 {
		t.Fatalf("audit rows = %d, want 1", n)
	}
}
