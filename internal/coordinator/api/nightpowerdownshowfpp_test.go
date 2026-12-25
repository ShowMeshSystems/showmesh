package api

import (
	"context"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// With the resting and show playlists on different FPPs, a power down that
// interrupts a live show stops the show's FPP and waits for it to report
// idle, not the resting FPP, which is already idle during a show.

const splitShowFPP = "player-show"

func newSplitFPPLiveFixture(t *testing.T, now *time.Time, rec store.NightSessionRecord) (*nightShutdownFixture, *fakeResolumeActionDispatcher) {
	t.Helper()
	payload := nightShutdownPayload()
	payload.ShowPlaylist.FPPInstanceID = splitShowFPP
	payload.SiteActions = nightOnlySequences(config.ShutdownSequence{ID: "fm", Label: "FM transmitter", Steps: []config.ShutdownStep{powerCut("fm-off")}})
	f := newNightShutdownFixture(t, now, payload, rec)
	f.h.deps.FPP = &fakeFPPLister{views: []FPPInstanceView{
		{InstanceID: "player-01", Endpoint: f.endpoint},
		{InstanceID: splitShowFPP, Endpoint: f.endpoint},
	}}
	res := &fakeResolumeActionDispatcher{results: map[string]ResolumeActionResult{"blackout": resolumeConfirmed("fm off", *now)}}
	f.h.deps.ResolumeActions = res
	putNightAction(t, f.store, "fm-off", config.ShowActionPayload{
		Show: "halloween-2026", Label: "fm-off", SafetyClass: config.ShowSafetyClassNone,
		Target: config.ShowActionTarget{Integration: config.ShowActionIntegrationResolume, Action: "blackout", Ref: map[string]any{}},
	})
	return f, res
}

func splitFPPLiveSession(now time.Time) store.NightSessionRecord {
	rec := fadingOutSession(now, "")
	rec.State = nightStateLive
	rec.ArmedShowID = "show-1"
	rec.ShowCommitted = true
	rec.AdmissionClosed = false
	return rec
}

func setFPPIdle(f *nightShutdownFixture, instanceID string, at time.Time) {
	f.obs.set([]observation.Observation{
		statusObservation(instanceID, fppStatusValueIdle, at),
		playlistNameObservation(instanceID, "", at),
	})
}

// assertStopResendWaitsForShowFPP runs the stopped tick and checks that the
// resting FPP's idle report does not clear the stop, and the show FPP's does.
func assertStopResendWaitsForShowFPP(t *testing.T, f *nightShutdownFixture, now *time.Time) {
	t.Helper()
	ctx := context.Background()
	b, ok := stopUnconfirmedBoundary(t, mustGetCurrentSession(t, f.store))
	if !ok || b.FPPInstanceID != splitShowFPP {
		t.Fatalf("boundary = %+v, want the unconfirmed stop recorded against %s", b, splitShowFPP)
	}
	f.h.nightAdvancePowerOff(ctx, *now, mustGetCurrentSession(t, f.store))
	if cmds := f.sentCommands(); len(cmds) == 0 {
		t.Fatal("the stopped tick sent no FPP stop")
	}

	*now = now.Add(time.Second)
	setFPPIdle(f, "player-01", *now)
	f.h.nightAdvancePowerOff(ctx, *now, mustGetCurrentSession(t, f.store))
	if _, ok := stopUnconfirmedBoundary(t, mustGetCurrentSession(t, f.store)); !ok {
		t.Fatal("the resting FPP reporting idle cleared the stop while the show FPP was still playing")
	}

	setFPPIdle(f, splitShowFPP, *now)
	f.h.nightAdvancePowerOff(ctx, *now, mustGetCurrentSession(t, f.store))
	if _, ok := stopUnconfirmedBoundary(t, mustGetCurrentSession(t, f.store)); ok {
		t.Fatal("the stop is still recorded after the show FPP reported idle")
	}
}

func TestNightPowerDownForce_SplitFPPsStopsTheShowFPP(t *testing.T) {
	now := time.Date(2026, 10, 31, 21, 0, 0, 0, time.UTC)
	f, _ := newSplitFPPLiveFixture(t, &now, splitFPPLiveSession(now))
	var degraded bool
	issuer := identity.AuditEntry{Timestamp: now, PrincipalID: "op", PrincipalName: "op"}

	if _, problem, err := f.h.nightPowerDownPresentationCommand(context.Background(), now, issuer, &degraded, nil, true, true); err != nil || problem != nil {
		t.Fatalf("forced power down: err = %v, problem = %+v", err, problem)
	}
	if got := mustGetCurrentSession(t, f.store); got.State != nightStateStopped {
		t.Fatalf("state = %q, want stopped", got.State)
	}
	assertStopResendWaitsForShowFPP(t, f, &now)
}

func TestNightEmergencyPowerDown_SplitFPPsWaitsForTheShowFPP(t *testing.T) {
	now := time.Date(2026, 10, 31, 21, 0, 0, 0, time.UTC)
	f, _ := newSplitFPPLiveFixture(t, &now, splitFPPLiveSession(now))
	ctx := context.Background()

	out, _, _ := f.h.nightEmergencyPowerDown(ctx, now, identity.AuditEntry{Timestamp: now, PrincipalID: "op", PrincipalName: "op"}, nightPowerDownRelease)
	if out.Error != "" {
		t.Fatalf("emergency power down: %s", out.Error)
	}
	f.h.nightAdvanceFadingOut(ctx, now, mustGetCurrentSession(t, f.store))
	got := mustGetCurrentSession(t, f.store)
	anchor, ok := decodeNightContentAnchor(got.ContentAnchorJSON)
	if got.State != nightStateFadingOut || !ok || anchor.FPPInstanceID != splitShowFPP || anchor.DispatchedAt.IsZero() {
		t.Fatalf("state = %q, anchor = %+v, want fading out with the stop sent to %s", got.State, anchor, splitShowFPP)
	}

	now = now.Add(time.Second)
	setFPPIdle(f, "player-01", now)
	f.h.nightAdvanceFadingOut(ctx, now, mustGetCurrentSession(t, f.store))
	if got := mustGetCurrentSession(t, f.store); got.State != nightStateFadingOut {
		t.Fatalf("state = %q after only the resting FPP reported idle, want still fading out", got.State)
	}

	setFPPIdle(f, splitShowFPP, now)
	f.h.nightAdvanceFadingOut(ctx, now, mustGetCurrentSession(t, f.store))
	if got := mustGetCurrentSession(t, f.store); got.State != nightStateStopped {
		t.Fatalf("state = %q after the show FPP reported idle, want stopped", got.State)
	}
}

func TestNightEndSession_LiveShowWithPendingPowerDownSendsTheStop(t *testing.T) {
	now := time.Date(2026, 10, 31, 21, 0, 0, 0, time.UTC)
	rec := splitFPPLiveSession(now)
	rec.AdmissionClosed = true
	rec.ShutdownIntent = "power-down"
	rec.FinalShowRequested = true
	f, res := newSplitFPPLiveFixture(t, &now, rec)
	ctx := context.Background()
	var degraded bool
	issuer := identity.AuditEntry{Timestamp: now, PrincipalID: "op", PrincipalName: "op"}

	if _, problem, err := f.h.nightRunExempt(ctx, now, nightCommandEndSession, issuer, &degraded, nightRecordApplied, func(ctx context.Context, tx *store.Tx, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
		return f.h.nightEndSessionResolvePowerPhase(ctx, tx, current, f.h.nightEndSessionDecide(now, current)), nil, nil
	}); err != nil || problem != nil {
		t.Fatalf("end session: err = %v, problem = %+v", err, problem)
	}
	got := mustGetCurrentSession(t, f.store)
	if got.State != nightStateStopped || got.PowerPhase != nightPowerPhaseConfiguredNotDispatched {
		t.Fatalf("state = %q, powerPhase = %q, want stopped with the power down pending", got.State, got.PowerPhase)
	}
	assertStopResendWaitsForShowFPP(t, f, &now)
	if res.callCount() == 0 {
		t.Fatal("the power down sequences did not start")
	}
}
