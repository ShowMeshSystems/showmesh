package api

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// RESTING-MODE.md §7.1.1's commit/dispatch/recover mechanics, built on
// nightcue.go's classification and dispatch.

// The night_cue_outbox.phase vocabulary — part of a row's own identity
// alongside session/cycle/cue name, since the two lists are validated
// separately and may share a cue name.
const (
	nightPhaseEnterShow    = "enterShow"
	nightPhaseEnterResting = "enterResting"

	// nightPhaseEnterEndOfNight runs enterEndOfNight's custom cues after
	// the final show, in place of enterResting.
	nightPhaseEnterEndOfNight = "enterEndOfNight"

	// nightPhaseFadeOut replays the enterShow cue definitions when the
	// session is fading out. It is its own phase so those rows never
	// collide with a real enter-show commit in the same cycle.
	nightPhaseFadeOut = "fadeOut"
)

// nightCueDispatchHooks lets a test deterministically interrupt the two
// crash windows §7.1.1 names. Both fields are nil in production; a hook
// that returns true aborts processing at exactly that point, leaving the
// row exactly as the prior write left it, for a later call to resume.
type nightCueDispatchHooks struct {
	// afterCommit runs once the commit transaction has returned, before
	// any dispatch call is made.
	afterCommit func(cueName string) (abort bool)

	// afterDispatch runs once a dispatch call has returned, before its
	// outcome is persisted into night_cue_outbox.
	afterDispatch func(cueName string) (abort bool)
}

func (h *handlers) hookAfterCommit(cueName string) bool {
	if h.nightCueHooks.afterCommit == nil {
		return false
	}
	return h.nightCueHooks.afterCommit(cueName)
}

func (h *handlers) hookAfterDispatch(cueName string) bool {
	if h.nightCueHooks.afterDispatch == nil {
		return false
	}
	return h.nightCueHooks.afterDispatch(cueName)
}

// errNightCueNotConfirmableForFirst is returned when a cue configured as
// the first outward-facing cue resolves to an action
// [nightCueAllowedAsFirstOutwardCue] rejects: neither confirmable by its
// own adapter nor declared idempotent true. Readiness
// (nightcue_readiness.go) is the primary gate; this is defense in depth.
var errNightCueNotConfirmableForFirst = errors.New("api: this cue's action is not confirmable and cannot be the first outward-facing cue")

// errNightCueSessionMoved is returned when the atomic first-cue commit
// found the session no longer matches the tick's own snapshot — §7.1.1's
// "if fade-out-night wins before commit, cancel the armed boundary" case.
// Nothing was written by this call.
var errNightCueSessionMoved = errors.New("api: the night session moved out from under this cue commit")

// nightCommitFirstCue is §7.1.1's own atomic commit: it writes rec's
// show_committed flag and the first outward-facing cue's outbox row in
// ONE transaction, before either is acted on. committed is false with a
// nil error when a concurrent write already moved the session.
func (h *handlers) nightCommitFirstCue(ctx context.Context, now time.Time, rec store.NightSessionRecord, phase, cueName string, actionRevision int64) (bool, error) {
	committed := false
	err := h.nightSessionInTx(ctx, func(ctx context.Context, tx *store.Tx, withEvents bool) error {
		committed = false
		cur, ok, gerr := tx.GetCurrentNightSession(ctx)
		if gerr != nil {
			return gerr
		}
		if !ok || cur.ID != rec.ID || cur.State != rec.State || cur.Cycle != rec.Cycle || cur.ShowCommitted || nightStopHoldStands(cur) {
			return nil
		}
		cur.ShowCommitted = true
		if uerr := h.nightUpdateSessionTx(ctx, tx, cur, now, withEvents); uerr != nil {
			return uerr
		}
		if ierr := tx.InsertNightCueOutboxRow(ctx, store.NightCueOutboxRecord{
			ID: uuid.NewString(), SessionID: rec.ID, Cycle: rec.Cycle, Phase: phase, CueName: cueName,
			ActionRevision: actionRevision, State: nightCueStatePending,
		}, now); ierr != nil {
			return ierr
		}
		committed = true
		return nil
	})
	return committed, err
}

// nightCommitCueRow durably records a non-first cue's own outbox row —
// still atomic (one INSERT), with no show_committed linkage.
func (h *handlers) nightCommitCueRow(ctx context.Context, now time.Time, rec store.NightSessionRecord, phase, cueName string, actionRevision int64) error {
	return h.deps.NightSessions.InsertNightCueOutboxRow(ctx, store.NightCueOutboxRecord{
		ID: uuid.NewString(), SessionID: rec.ID, Cycle: rec.Cycle, Phase: phase, CueName: cueName,
		ActionRevision: actionRevision, State: nightCueStatePending,
	}, now)
}

// nightDispatchAndPersistCue dispatches target (idemKey as its stable
// identity) and persists the outcome into the row, which must already
// exist. It is the ONE code path both the ordinary advance and crash
// recovery use — see [nightCueDispatchHooks] for its two crash windows.
//
// fade, when non-nil, is the lighting cue's own brightness gain write,
// performed AS WELL AS the cue's action and never instead of it, on the
// side of the dispatch [nightLightingFade.BeforeAction] names. Nil means
// this cue asks for no gain write. See nightlightinggain.go for why the
// write is a direct client call rather than a dispatchable action.
func (h *handlers) nightDispatchAndPersistCue(ctx context.Context, now time.Time, rec store.NightSessionRecord, phase, cueName string, target config.ShowActionTarget, idemKey string, issuer FPPCommandIssuer, dispatchRevision int64, fade *nightLightingFade) (store.NightCueOutboxRecord, error) {
	if h.hookAfterCommit(cueName) {
		return h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cueName)
	}

	// Mark dispatched BEFORE calling the adapter, not after: a row found
	// in this state, however it got there, means "an attempt may have
	// been made and its outcome is unknown" — which is why a
	// non-retryable action found here resolves to ambiguous.
	row, err := h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cueName)
	if err != nil {
		return store.NightCueOutboxRecord{}, err
	}
	if row.State == nightCueStatePending {
		t := now
		row.State = nightCueStateDispatched
		row.DispatchedAt = &t
		if err := h.deps.NightSessions.UpdateNightCueOutboxRow(ctx, row); err != nil {
			return store.NightCueOutboxRecord{}, err
		}
	}

	if fade != nil && fade.TargetPercent == 0 {
		h.lights().markFadeOut(rec)
	}
	var gain nightGainResult
	if fade != nil && fade.BeforeAction {
		gain = h.nightApplyLightingFade(ctx, cueName, target, *fade, idemKey)
		h.nightLightsYieldToAcceptedCue(rec, gain)
	}

	result := h.nightDispatchCueTarget(ctx, now, issuer, target, idemKey, dispatchRevision)
	if result.cause != nil {
		h.logWarn("night loop: a cue was not sent", "sessionId", rec.ID, "cycle", rec.Cycle, "phase", phase, "cue", cueName,
			"integration", target.Integration, "instanceId", target.InstanceID, "nodeIds", target.AudioNodeIDs, "error", result.cause)
	}

	if fade != nil && !fade.BeforeAction {
		gain = h.nightApplyLightingFade(ctx, cueName, target, *fade, idemKey)
		h.nightLightsYieldToAcceptedCue(rec, gain)
	}

	if h.hookAfterDispatch(cueName) {
		return h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cueName)
	}

	row, err = h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cueName)
	if err != nil {
		return store.NightCueOutboxRecord{}, err
	}
	if result.dispatched && result.dispatchedAt != nil {
		row.DispatchedAt = result.dispatchedAt
	}
	if !result.resolved {
		// The action's own outcome is still open, so this row must stay
		// unresolved; the gain note is still recorded, because that write
		// did happen and an unresolved row is the only place to say so.
		row.State = nightCueStateDispatched
		row.OutcomeReason = nightCueReasonWith(row.OutcomeReason, gain.note)
		if err := h.deps.NightSessions.UpdateNightCueOutboxRow(ctx, row); err != nil {
			return store.NightCueOutboxRecord{}, err
		}
		return row, nil
	}
	row.State = nightCueStateResolved
	row.Outcome, row.OutcomeReason = nightCueOutcomeWithGain(result.outcome, result.reason, gain)
	resolvedAt := now
	if result.resolvedAt != nil {
		resolvedAt = *result.resolvedAt
	}
	row.ResolvedAt = &resolvedAt
	row.NodeRespondedAt = result.nodeRespondedAt
	if err := h.deps.NightSessions.UpdateNightCueOutboxRow(ctx, row); err != nil {
		return store.NightCueOutboxRecord{}, err
	}
	return row, nil
}

// nightResumeCueRow continues an outbox row that already exists: observe
// first (resolved/ambiguous returns unchanged), retry only with the same
// stable identity when the action supports it, otherwise mark ambiguous.
func (h *handlers) nightResumeCueRow(ctx context.Context, now time.Time, rec store.NightSessionRecord, phase string, cue config.NightSessionCue, row store.NightCueOutboxRecord, issuer FPPCommandIssuer) (store.NightCueOutboxRecord, error) {
	switch row.State {
	case nightCueStateResolved, nightCueStateAmbiguous:
		return row, nil

	case nightCueStatePending:
		action, err := nightResolveShowActionRevision(ctx, h.deps.Config, cue.Action, row.ActionRevision)
		if err != nil {
			return store.NightCueOutboxRecord{}, err
		}
		idemKey := nightCueIdempotencyKey(rec.ID, rec.Cycle, phase, cue.Name)
		dispatchRevision := row.ActionRevision
		if r, ok := h.nightAnnouncementApplyDispatchRevision(ctx, cue, action.Target); ok {
			dispatchRevision = r
		}
		if !h.nightCueMayDispatch(ctx, rec, phase) {
			return row, errNightCueSessionMoved
		}
		return h.nightDispatchAndPersistCue(ctx, now, rec, phase, cue.Name, h.nightCueTarget(ctx, rec, phase, cue, action.Target), idemKey, issuer, dispatchRevision, h.nightLightingFadeForCue(cue, phase))

	case nightCueStateDispatched:
		action, err := nightResolveShowActionRevision(ctx, h.deps.Config, cue.Action, row.ActionRevision)
		if err != nil {
			return store.NightCueOutboxRecord{}, err
		}
		if !nightCueRetryableByIdentity(action.Target) {
			// A dispatch attempt was made but its outcome was never
			// recorded, and this integration has no retry identity —
			// terminal, ambiguous, until an operator resolves it.
			row.State = nightCueStateAmbiguous
			row.Outcome = nightCueOutcomeAmbiguous
			row.OutcomeReason = nightCueStrandedReason
			resolvedAt := now
			row.ResolvedAt = &resolvedAt
			if err := h.deps.NightSessions.UpdateNightCueOutboxRow(ctx, row); err != nil {
				return store.NightCueOutboxRecord{}, err
			}
			return row, nil
		}
		idemKey := nightCueIdempotencyKey(rec.ID, rec.Cycle, phase, cue.Name)
		dispatchRevision := row.ActionRevision
		if r, ok := h.nightAnnouncementApplyDispatchRevision(ctx, cue, action.Target); ok {
			dispatchRevision = r
		}
		if !h.nightCueMayDispatch(ctx, rec, phase) {
			return row, errNightCueSessionMoved
		}
		return h.nightDispatchAndPersistCue(ctx, now, rec, phase, cue.Name, h.nightCueTarget(ctx, rec, phase, cue, action.Target), idemKey, issuer, dispatchRevision, h.nightLightingFadeForCue(cue, phase))

	default:
		return store.NightCueOutboxRecord{}, fmt.Errorf("api: night cue outbox row %s/%d/%s/%s has unrecognized state %q", rec.ID, rec.Cycle, phase, cue.Name, row.State)
	}
}

// nightRunCue drives cueName through the outbox for rec's current cycle
// and phase. If no row exists yet, it resolves the action, commits it (as
// the atomic §7.1.1 boundary when isFirstOutwardCue, or an ordinary row
// otherwise), and dispatches. If a row already exists — including after a
// restart — it resumes via [nightResumeCueRow]: the ordinary advance and
// crash recovery are the same code, reached with a different row state.
func (h *handlers) nightRunCue(ctx context.Context, now time.Time, rec store.NightSessionRecord, phase string, cue config.NightSessionCue, issuer FPPCommandIssuer, isFirstOutwardCue bool) (store.NightCueOutboxRecord, error) {
	existing, err := h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cue.Name)
	switch {
	case err == nil:
		return h.nightResumeCueRow(ctx, now, rec, phase, cue, existing, issuer)
	case errors.Is(err, store.ErrNightCueOutboxNotFound):
		// fall through: nothing committed yet.
	default:
		return store.NightCueOutboxRecord{}, err
	}

	action, revision, err := nightResolveShowAction(ctx, h.deps.Config, cue.Action)
	if err != nil {
		return store.NightCueOutboxRecord{}, err
	}
	if isFirstOutwardCue && !nightCueAllowedAsFirstOutwardCue(action) {
		return store.NightCueOutboxRecord{}, errNightCueNotConfirmableForFirst
	}

	if isFirstOutwardCue {
		committed, cerr := h.nightCommitFirstCue(ctx, now, rec, phase, cue.Name, revision)
		if cerr != nil && !errors.Is(cerr, store.ErrNightCueOutboxDuplicate) {
			return store.NightCueOutboxRecord{}, cerr
		}
		if !committed {
			row, rerr := h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cue.Name)
			if rerr == nil {
				return h.nightResumeCueRow(ctx, now, rec, phase, cue, row, issuer)
			}
			return store.NightCueOutboxRecord{}, errNightCueSessionMoved
		}
	} else if cerr := h.nightCommitCueRow(ctx, now, rec, phase, cue.Name, revision); cerr != nil {
		if errors.Is(cerr, store.ErrNightCueOutboxDuplicate) {
			row, rerr := h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cue.Name)
			if rerr != nil {
				return store.NightCueOutboxRecord{}, rerr
			}
			return h.nightResumeCueRow(ctx, now, rec, phase, cue, row, issuer)
		}
		return store.NightCueOutboxRecord{}, cerr
	}

	idemKey := nightCueIdempotencyKey(rec.ID, rec.Cycle, phase, cue.Name)
	dispatchRevision := revision
	if r, ok := h.nightAnnouncementApplyDispatchRevision(ctx, cue, action.Target); ok {
		dispatchRevision = r
	}
	if !h.nightCueMayDispatch(ctx, rec, phase) {
		return store.NightCueOutboxRecord{}, errNightCueSessionMoved
	}
	return h.nightDispatchAndPersistCue(ctx, now, rec, phase, cue.Name, h.nightCueTarget(ctx, rec, phase, cue, action.Target), idemKey, issuer, dispatchRevision, h.nightLightingFadeForCue(cue, phase))
}

// nightCueMayDispatch re-reads the session before an enter-show or
// enter-resting cue goes out, so a Stop that landed after the tick's read
// starts nothing. Shutdown phases only remove output and always proceed.
func (h *handlers) nightCueMayDispatch(ctx context.Context, rec store.NightSessionRecord, phase string) bool {
	if phase != nightPhaseEnterShow && phase != nightPhaseEnterResting && phase != nightPhaseEnterEndOfNight {
		return true
	}
	return h.nightSessionUnchanged(ctx, rec)
}

// nightBarrierResolutionDeadline bounds how long a barrier cue may hold
// the launch, measured from referenceE (never a wall-clock time of day).
// Applies to nightCueStatePending (times out failed) and
// nightCueStateDispatched (times out unconfirmed); never to
// nightCueStateAmbiguous, which stays terminal until an operator acts.
const nightBarrierResolutionDeadline = 60 * time.Second

// nightTimeoutBarrierCue resolves a barrier cue once
// nightBarrierResolutionDeadline has passed, past row's own pre-timeout
// state (see [nightBarrierResolutionDeadline] for which states and why).
func (h *handlers) nightTimeoutBarrierCue(ctx context.Context, now time.Time, row store.NightCueOutboxRecord) (store.NightCueOutboxRecord, error) {
	outcome, reason := nightCueOutcomeUnconfirmed, fmt.Sprintf("Cue %s was not confirmed within a minute of the show start.", row.CueName)
	if row.State == nightCueStatePending {
		outcome, reason = nightCueOutcomeFailed, fmt.Sprintf("Cue %s was not sent within a minute of the show start.", row.CueName)
	}
	row.State = nightCueStateResolved
	row.Outcome = outcome
	row.OutcomeReason = reason
	resolvedAt := now
	row.ResolvedAt = &resolvedAt
	if err := h.deps.NightSessions.UpdateNightCueOutboxRow(ctx, row); err != nil {
		return store.NightCueOutboxRecord{}, err
	}
	return row, nil
}

// nightRecordMissingBarrierCue durably records a barrier cue that never
// got an outbox row, as a resolved failure. Its own onFailure policy then
// decides whether the launch proceeds, exactly as for any other resolved
// row. A row that appeared in the meantime is returned instead.
func (h *handlers) nightRecordMissingBarrierCue(ctx context.Context, now time.Time, rec store.NightSessionRecord, phase, cueName string) (store.NightCueOutboxRecord, error) {
	resolvedAt := now
	row := store.NightCueOutboxRecord{
		ID: uuid.NewString(), SessionID: rec.ID, Cycle: rec.Cycle, Phase: phase, CueName: cueName,
		State: nightCueStateResolved, Outcome: nightCueOutcomeFailed, ResolvedAt: &resolvedAt,
		OutcomeReason: fmt.Sprintf("Cue %s could not be recorded within a minute of the show start, so it was not sent.", cueName),
	}
	err := h.deps.NightSessions.InsertNightCueOutboxRow(ctx, row, now)
	if errors.Is(err, store.ErrNightCueOutboxDuplicate) {
		return h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cueName)
	}
	if err != nil {
		return store.NightCueOutboxRecord{}, err
	}
	return row, nil
}

// nightBarrierSatisfied reports whether every barrier cue in cues has
// reached [nightCueStateResolved] with an outcome its own onFailure
// policy accepts. referenceE anchors the deadline. A cue with no row yet,
// pending or dispatched past the deadline, or ambiguous, all fail this
// check until the deadline (where applicable) resolves them; a resolved
// cue satisfies it unless its own onFailure is "abort" and its outcome is
// not confirmed.
func (h *handlers) nightBarrierSatisfied(ctx context.Context, now, referenceE time.Time, rec store.NightSessionRecord, phase string, cues []config.NightSessionCue) (bool, string, error) {
	for _, cue := range cues {
		if !cue.Barrier {
			continue
		}
		// A cue's deadline runs from when it becomes due, not from E: an
		// offset cue is legitimately undispatched until its own offset
		// elapses, and recording that as a failure would both fabricate
		// one and stop the cue ever running.
		dueAt := referenceE.Add(time.Duration(cue.OffsetMs) * time.Millisecond)
		row, err := h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cue.Name)
		if errors.Is(err, store.ErrNightCueOutboxNotFound) {
			if now.Sub(dueAt) < nightBarrierResolutionDeadline {
				return false, fmt.Sprintf("Show waiting: cue %s has not been sent.", cue.Name), nil
			}
			// The row could not be created at all, so the deadline has to
			// apply to its absence too, and durably: a barrier that stays
			// unrepresented holds the launch forever with nothing on the
			// operator surface to explain it.
			row, err = h.nightRecordMissingBarrierCue(ctx, now, rec, phase, cue.Name)
			if err != nil {
				return false, "", err
			}
		} else if err != nil {
			return false, "", err
		}
		timedOutState := row.State == nightCueStateDispatched || row.State == nightCueStatePending
		if timedOutState && now.Sub(dueAt) >= nightBarrierResolutionDeadline {
			row, err = h.nightTimeoutBarrierCue(ctx, now, row)
			if err != nil {
				return false, "", err
			}
		}
		if row.State != nightCueStateResolved {
			return false, fmt.Sprintf("Show waiting: cue %s has not finished.", cue.Name), nil
		}
		if row.Outcome != nightCueOutcomeConfirmed && cue.OnFailure == config.NightSessionCueOnFailureAbort {
			return false, fmt.Sprintf("Cue %s did not succeed and is set to stop the show start.", cue.Name), nil
		}
	}
	return true, "", nil
}

// nightInterruptedBarrierCue names a cue the show waits for that a restart
// left without a known result. It never counts as done and is never resent,
// so the show can no longer start.
func (h *handlers) nightInterruptedBarrierCue(ctx context.Context, rec store.NightSessionRecord, phase string, cues []config.NightSessionCue) (string, bool) {
	for _, cue := range cues {
		if !cue.Barrier {
			continue
		}
		row, err := h.deps.NightSessions.GetNightCueOutboxRow(ctx, rec.ID, rec.Cycle, phase, cue.Name)
		if err == nil && row.State == nightCueStateAmbiguous {
			return cue.Name, true
		}
	}
	return "", false
}

// sortedNightCues returns cues sorted by OffsetMs (stable): the first
// outward-facing cue is the earliest offset, not array position.
func sortedNightCues(cues []config.NightSessionCue) []config.NightSessionCue {
	out := make([]config.NightSessionCue, len(cues))
	copy(out, cues)
	sort.SliceStable(out, func(i, j int) bool { return out[i].OffsetMs < out[j].OffsetMs })
	return out
}

// nightAdvanceCueList runs every due cue (offset relative to referenceE).
// Only nightPhaseEnterShow carries the atomic show-commit boundary and a
// launch barrier; enterResting and fadeOut are fire-and-forget.
func (h *handlers) nightAdvanceCueList(ctx context.Context, now time.Time, rec store.NightSessionRecord, referenceE time.Time, phase string, cues []config.NightSessionCue, payload config.NightSessionPayload) (barrierSatisfied bool, blockedReason string) {
	isEnterShow := phase == nightPhaseEnterShow
	issuer := nightControllerIssuer(rec)
	if nightAttributionMissing(rec) && len(cues) > 0 {
		h.nightMarkAttributionDegraded(ctx, now, rec)
	}
	firstCommitted := !isEnterShow || rec.ShowCommitted

	for _, cue := range sortedNightCues(cues) {
		if now.Sub(referenceE) < time.Duration(cue.OffsetMs)*time.Millisecond {
			continue
		}
		isFirst := isEnterShow && !firstCommitted
		// An announcement cue carries its effective duck/mix/interrupt
		// policy into its own dispatch, where the node enforces it
		// (nightannouncement.go). Nothing here touches background audio.
		cue = nightAnnouncementCueWithResolvedPolicy(cue, payload)
		// Never before the atomic show-commit boundary: the clear is an
		// outward-facing command, and the first outward-facing cue is
		// itself that boundary (nightRunCue's isFirstOutwardCue). An
		// announcement that IS the first outward cue simply goes without
		// its clear, which costs it only the stale-apply protection.
		//
		// And never once this cycle's own apply has already run: the cue
		// list is re-walked every tick, so without this check a clear
		// skipped on the tick that applied and started the announcement
		// would run on the very next tick instead - one tick after
		// start, cutting the announcement off.
		if cue.Role == config.NightSessionCueRoleAnnouncement && !isFirst && !h.nightAnnouncementAppliedThisCycle(ctx, rec, phase, cue) {
			h.nightAdvanceAnnouncementClear(ctx, now, rec, phase, cue)
		}
		_, err := h.nightRunCue(ctx, now, rec, phase, cue, issuer, isFirst)
		if err != nil {
			if errors.Is(err, errNightCueSessionMoved) {
				return false, "The night moved on before these cues finished."
			}
			if errors.Is(err, errNightCueNotConfirmableForFirst) {
				h.logWarn("night loop: refusing to commit an unconfirmable action as the first outward-facing cue", "sessionId", rec.ID, "cue", cue.Name)
			} else {
				h.logWarn("night loop: failed to run cue", "sessionId", rec.ID, "cue", cue.Name, "error", err)
			}
		} else if isFirst {
			firstCommitted = true
		}
		if cue.Role == config.NightSessionCueRoleAnnouncement {
			// Every node beyond the bound action's own first
			// (which nightRunCue, just above, already applied) applies
			// here - unconditional, since nightAdvanceAnnouncementStart
			// gates each node's own start on that SAME node's own apply,
			// never on node 0's.
			h.nightAdvanceAnnouncementApplyExtra(ctx, now, rec, phase, cue)
			// Unconditional, exactly like the dispatch above: an
			// announcement whose apply did not confirm still gets its
			// start, so a silent announcement is never the quiet
			// outcome of a step this controller simply skipped.
			h.nightAdvanceAnnouncementStart(ctx, now, rec, phase, cue)
		}
	}

	if !isEnterShow {
		return true, ""
	}
	ok, reason, err := h.nightBarrierSatisfied(ctx, now, referenceE, rec, phase, cues)
	if err != nil {
		h.logWarn("night loop: failed to evaluate the cues the show waits for", "sessionId", rec.ID, "error", err)
		return false, "The coordinator could not check the cues the show waits for. Check the coordinator log."
	}
	return ok, reason
}
