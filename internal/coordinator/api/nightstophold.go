package api

import (
	"context"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// ADR-054: a level 1 emergency stop holds the night session. While held the
// night loop and the cue activation loop start nothing; resume-show clears
// the hold and starts the show playlist from its first entry.

const (
	nightStopHoldReason          = "The show was stopped with Stop."
	nightStopHoldCycleReason     = "The operator stopped the show before it finished."
	nightResumeShowNoHoldDetail  = "No show is stopped and held, so there is nothing to resume."
	nightResumeShowStoppedDetail = "The show was stopped before it could resume. Check the night's state, then run Resume show if it is still held."
	nightStartNightStoppedDetail = "The show was stopped before the night could start. Check the night's state, then run Start night if it is still wanted."
	nightResumeShowPreshowDetail = "The night has not started yet. Run Start night to start the show."
)

// nightStopHoldStands reports whether rec carries a hold that still
// governs the loop. A session that has ended carries none.
func nightStopHoldStands(rec store.NightSessionRecord) bool {
	return rec.StopHold != nil && rec.State != nightStateInactive && rec.State != nightStateStopped
}

// nightStopHoldActive is the cue activation loop's per-tick check, read
// fresh from the store like weatherDelayActive. A stop that has not been saved
// on the session yet counts as a hold.
func (h *handlers) nightStopHoldActive(ctx context.Context) (bool, error) {
	if h.nightStops().active() {
		return true, nil
	}
	rec, ok, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil || !ok {
		return false, err
	}
	return nightStopHoldStands(rec), nil
}

// nightCommandAuditAction names the audit action a night command records.
func nightCommandAuditAction(cmd string) string {
	if cmd == nightCommandResumeShow {
		return identity.AuditActionShowNightResumeShow
	}
	return "night." + cmd
}

// nightEmergencyStopHold is level 1's night-session component. It never
// aborts the stop: a failure is logged and returned in the outcome's Error.
// pressed is the stop's number: the hold is skipped only when a start asked for
// after the stop has succeeded.
func (h *handlers) nightEmergencyStopHold(ctx context.Context, now time.Time, issuer identity.AuditEntry, pressed int64) (v1.EmergencyStopNightSessionOutcome, *nightCloseCycleOutcome) {
	var (
		out       v1.EmergencyStopNightSessionOutcome
		closeNext *nightCloseCycleOutcome
	)
	err := h.nightSessionInTx(ctx, func(ctx context.Context, tx *store.Tx, withEvents bool) error {
		closeNext = nil
		cur, ok, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return err
		}
		if !ok || cur.State == nightStateInactive || cur.State == nightStateStopped {
			out = v1.EmergencyStopNightSessionOutcome{Present: false}
			return nil
		}
		out = v1.EmergencyStopNightSessionOutcome{Present: true, SessionID: cur.ID, Outcome: nightOutcomeIdempotentNoOp}
		if cur.StopHold != nil || h.nightStops().lastStart.Load() > pressed {
			return nil
		}
		principal := issuer.PrincipalName
		if principal == "" {
			principal = issuer.PrincipalID
		}
		next := cur
		next.StopHold = &store.NightSessionStopHold{Reason: nightStopHoldReason, At: now, Principal: principal}
		if cur.State == nightStateLive {
			closeNext = &nightCloseCycleOutcome{sessionID: cur.ID, cycle: cur.Cycle, endedAt: now,
				outcome: store.NightCycleOutcomeStopped, reason: nightStopHoldCycleReason}
		}
		out.Outcome = nightOutcomeApplied
		return h.nightUpdateSessionTx(ctx, tx, next, now, withEvents)
	})
	if err != nil {
		h.logWarn("emergency stop: could not hold the night session; the stop still proceeded", "error", err)
		return v1.EmergencyStopNightSessionOutcome{Present: out.Present, SessionID: out.SessionID, Error: nightStopUnsavedError}, nil
	}
	return out, closeNext
}

// nightTickDuringStopHold starts no playlist, bed, cue or announcement. A
// shutdown still proceeds, because it only removes output.
func (h *handlers) nightTickDuringStopHold(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	if rec.ShutdownIntent != "" && rec.State != nightStateFadingOut {
		h.nightForceShutdownDuringWeatherDelay(ctx, now, rec)
		return
	}
	if rec.State == nightStateFadingOut {
		h.nightAdvanceFadingOut(ctx, now, rec)
	}
	h.nightStopBackgroundAudioIfRunning(ctx, now, rec)
}

// nightResumeShowTx clears the hold and moves the session to its show
// transition with the launch due now, so the next tick starts the show
// playlist from its first entry through the start-night launch path. asked is the
// resume's number: a stop pressed after it wins, even if it found the hold in place.
func (h *handlers) nightResumeShowTx(ctx context.Context, tx *store.Tx, now time.Time, asked int64, current *store.NightSessionRecord) (nightCommandOutcome, *v1.Problem, error) {
	if p := nightResumeShowRefusal(current); p != nil {
		return nightCommandOutcome{}, p, nil
	}
	if h.nightStops().stoppedSince(asked) {
		p := nightStateRejectedProblem(nightResumeShowStoppedDetail)
		return nightCommandOutcome{}, &p, nil
	}
	if _, err := h.getPinnedNightSessionPayloadTx(ctx, tx, *current); err != nil {
		return nightCommandOutcome{}, nil, err
	}
	next := *current
	next.StopHold = nil
	next.State = nightStateTransitionToShow
	next.StateEnteredAt = now
	next.ArmedShowID = uuid.NewString()
	next.ShowCommitted = false
	next.Cycle = current.Cycle + 1
	next.ContentAnchorJSON = ""
	lastTick := now
	next.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &lastTick, LastTickAt: &lastTick,
		Reason: "The show starts again from the top after Stop."})
	return nightCommandOutcome{result: next, outcome: nightOutcomeApplied, persist: "update"}, nil, nil
}
