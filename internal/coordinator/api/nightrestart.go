package api

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	// nightRestartMaxOutage is the longest stop a night carries on from. It
	// covers a restart, an update or a host reboot, and it is also the most
	// a show can start late because of one.
	nightRestartMaxOutage = 10 * time.Minute

	// nightRestartEvidenceWindow bounds the wait for a first FPP report. It
	// spans several polls and a player that is booting alongside the coordinator.
	nightRestartEvidenceWindow = 2 * time.Minute

	nightRestartCheckingReason = "Checking what FPP is playing after the coordinator restarted. The night carries on when FPP reports."

	nightPickedUpSummary            = "The coordinator restarted during the night. The night carries on and needs no action."
	nightPickedUpShowSummary        = "The coordinator restarted and found the show playing. The night carries on and needs no action."
	nightPickedUpUnseenStartSummary = "The coordinator restarted as the show was starting and FPP is not playing it. The night goes on to resting."

	nightRestartShowUnknownReason = "The coordinator restarted as the show was starting, so it is not known if the show played."
)

// NightRestart is what the startup sweep learned about the previous process.
type NightRestart struct {
	// LastAliveAt is the newest FPP report stored before this process
	// started collecting. Zero means there is none.
	LastAliveAt time.Time
	// SessionID and StateEnteredAt name the session state the previous
	// process left, exactly as stored. An empty id means there was none.
	SessionID      string
	StateEnteredAt time.Time
	// SessionUnread reports that the session could not be read, so the first
	// one the check sees counts as left by the previous process.
	SessionUnread bool
	// PowerDownWaiting reports a stopped session whose power down had been
	// asked for but not finished.
	PowerDownWaiting bool
	// PowerDownAsked reports a session whose power down had been asked for,
	// whatever state it was in.
	PowerDownAsked bool
}

// leaving returns r naming rec as the session the previous process left.
func (r NightRestart) leaving(rec store.NightSessionRecord) NightRestart {
	r.SessionID, r.StateEnteredAt, r.SessionUnread = rec.ID, rec.StateEnteredAt, false
	r.PowerDownWaiting = nightPowerDownWaiting(rec)
	r.PowerDownAsked = rec.ShutdownIntent == "power-down"
	return r
}

// nightRestartCheck is the one pending decision about a session the previous
// process left mid-night. The night loop's own ticks are its only user.
type nightRestartCheck struct {
	lastAliveAt  time.Time
	waitingSince time.Time
	recorded     bool
}

// nightRecordPickedUp adds the one Activity entry for a night that carries on.
// A decision made again because it could not be saved adds no second one.
func (h *handlers) nightRecordPickedUp(ctx context.Context, now time.Time, rec store.NightSessionRecord, summary string) {
	if h.nightRestart.recorded {
		return
	}
	h.nightRestart.recorded = true
	h.logInfo("night loop: the night carries on after a restart", "sessionId", rec.ID, "state", rec.State)
	h.recordNightEvents(ctx, []store.EventRecord{nightEventRecord(now, eventCategoryNightResumed, "informational", summary, map[string]any{
		"sessionId": rec.ID, "state": rec.State,
	})})
}

// CheckRestart makes the loop decide from new FPP reports whether the saved
// night may carry on, before it advances it. Call it before Run.
func (l *NightLoop) CheckRestart(r NightRestart) {
	l.h.nightRestart = &nightRestartCheck{lastAliveAt: r.LastAliveAt}
	l.h.nightLeftBefore = r
	nightNotePowerDownAskedBefore(l.h.deps, r)
}

// nightLastAliveAt is the newest stored FPP report. Zero means none.
func nightLastAliveAt(ctx context.Context, lister ObservationLister) (time.Time, error) {
	kind := observation.ResourceFPP
	obs, err := lister.ListObservations(ctx, ObservationFilter{ResourceKind: &kind})
	if err != nil {
		return time.Time{}, err
	}
	var last time.Time
	for _, o := range obs {
		if o.Resource.Kind == kind && o.CollectedAt.After(last) {
			last = o.CollectedAt
		}
	}
	return last, nil
}

// nightRestartWaiting names, per night store, the session whose restart check
// is waiting, so the API's own handlers can say so without a stored change.
var nightRestartWaiting sync.Map

func nightNoteRestartWaiting(deps Dependencies, sessionID string, waiting bool) {
	k := deps.NightSessions
	if k == nil || !reflect.TypeOf(k).Comparable() {
		return
	}
	if waiting {
		nightRestartWaiting.Store(k, sessionID)
		return
	}
	nightRestartWaiting.Delete(k)
}

func nightRestartIsWaiting(deps Dependencies, sessionID string) bool {
	k := deps.NightSessions
	if k == nil || !reflect.TypeOf(k).Comparable() {
		return false
	}
	v, ok := nightRestartWaiting.Load(k)
	return ok && v == sessionID
}

// nightPredatesStart reports a session still in the state the previous process
// left it in, whose in-memory record is therefore lost. It never compares
// clocks, because the clock can be behind after a restart.
func (h *handlers) nightPredatesStart(rec store.NightSessionRecord) bool {
	left := h.nightLeftBefore
	return left.SessionID != "" && rec.ID == left.SessionID && rec.StateEnteredAt.Equal(left.StateEnteredAt)
}

// nightNotBeforeStart moves t up to this process's start, so time the
// coordinator was down never counts against a deadline.
func (h *handlers) nightNotBeforeStart(t time.Time) time.Time {
	if t.Before(h.nightLoopStartedAt) {
		return h.nightLoopStartedAt
	}
	return t
}

// nightFoundPlaying reports that a session from before the restart has FPP
// already on the playlist it is about to start.
func (h *handlers) nightFoundPlaying(ctx context.Context, now time.Time, rec store.NightSessionRecord, purpose, instanceID, playlist string) bool {
	if !h.nightPredatesStart(rec) {
		return false
	}
	obs := nightObservePlayback(ctx, h.deps.Observations, instanceID, h.nightLoopStartedAt, now)
	if !obs.Current || obs.Status != fppStatusValuePlaying || !obs.PlaylistCurrent || obs.Playlist != playlist {
		return false
	}
	return purpose != nightAnchorPurposeRestingOneShot || !obs.RepeatCurrent || !obs.RepeatMode
}

// nightRestartVerdict is what one pass of the check tells the tick to do.
type nightRestartVerdict int

const (
	nightRestartProceed nightRestartVerdict = iota // nothing to decide; advance the session
	nightRestartWait                               // no answer yet; do nothing this tick
	nightRestartDecided                            // the session was changed; do nothing more this tick
)

// nightCheckRestart decides once, from reports collected after this process
// started, whether a session the previous process left mid-night carries on.
// The check stays pending until the session carries on or leaves the state.
func (h *handlers) nightCheckRestart(ctx context.Context, now time.Time, rec store.NightSessionRecord) nightRestartVerdict {
	if h.nightRestart == nil {
		return nightRestartProceed
	}
	shutdownNow := rec.State == nightStateTransitionToResting && rec.ShutdownIntent != ""
	if !h.nightPredatesStart(rec) || shutdownNow || !nightRestartChecked(rec.State) {
		h.nightRestart = nil
		return nightRestartProceed
	}
	verdict := h.nightDecideRestart(ctx, now, rec)
	if verdict == nightRestartProceed {
		h.nightRecordPickedUp(ctx, now, rec, nightPickedUpSummary)
		h.nightRestart = nil
	}
	return verdict
}

func nightRestartChecked(state string) bool {
	switch state {
	case nightStateLive, nightStateRestingIntershow, nightStateEndOfNightResting, nightStateTransitionToShow, nightStateTransitionToResting:
		return true
	}
	return false
}

func (h *handlers) nightDecideRestart(ctx context.Context, now time.Time, rec store.NightSessionRecord) nightRestartVerdict {
	outage := h.nightLoopStartedAt.Sub(h.nightRestart.lastAliveAt)
	switch {
	case h.nightRestart.lastAliveAt.IsZero(), outage < -nightClockBackstepTolerance,
		rec.StateEnteredAt.Sub(h.nightLoopStartedAt) > nightClockBackstepTolerance:
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartUnknownFact)
	case outage > nightRestartMaxOutage:
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartOutageFact, int(nightRestartMaxOutage/time.Minute))
	}

	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		h.logWarn("night loop: failed to read pinned night.session payload", "sessionId", rec.ID, "error", err)
		return nightRestartWait
	}
	anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON)
	instanceID, expected := payload.Resting.FPPInstanceID, payload.Resting.Playlist
	switch rec.State {
	case nightStateLive:
		if !has || anchor.Purpose != nightAnchorPurposeShow {
			return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartShowFact)
		}
		instanceID, expected = anchor.FPPInstanceID, anchor.Playlist
	case nightStateTransitionToShow:
		instanceID, expected = payload.ShowPlaylist.FPPInstanceID, payload.ShowPlaylist.Playlist
	case nightStateEndOfNightResting:
		if !has || anchor.Purpose != nightAnchorPurposeRestingRepeat {
			return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartEndNightFact)
		}
		expected = payload.Resting.EndOfNightPlaylist
	case nightStateTransitionToResting:
		if rec.FinalShowRequested {
			expected = payload.Resting.EndOfNightPlaylist
		}
	}

	obs := nightObservePlayback(ctx, h.deps.Observations, instanceID, h.nightLoopStartedAt, now)
	idle := obs.Status == fppStatusValueIdle
	// FPP names a playlist exactly when it is not idle. Anything else is a
	// report caught between the two.
	if !obs.Current || !obs.PlaylistCurrent || obs.Status == fppStatusValueUnknown || idle != (obs.Playlist == "") {
		if h.nightRestart.waitingSince.IsZero() {
			h.nightRestart.waitingSince = now
		}
		if now.Sub(h.nightRestart.waitingSince) >= nightRestartEvidenceWindow {
			return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartNoReportFact, instanceID)
		}
		h.deps.Nudger.NudgePoll(instanceID)
		return nightRestartWait
	}
	if obs.Status == fppStatusValuePaused {
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartPausedFact, instanceID)
	}

	if rec.State == nightStateTransitionToShow {
		return h.nightRestartToShow(ctx, now, rec, payload, anchor, has, obs)
	}
	if !idle && obs.Playlist != expected {
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartOtherFact, instanceID, obs.Playlist, expected)
	}
	switch rec.State {
	case nightStateLive:
		if !idle {
			h.nightReopenShowOutcome(ctx, rec)
		}
	case nightStateRestingIntershow:
		if !idle && has && anchor.Purpose == nightAnchorPurposeRestingOneShot && !anchor.ObservedAt.IsZero() {
			if bad, reason := nightBoundaryContradicted(anchor, obs, now); bad {
				h.logWarn("night loop: playback does not match the saved session after a restart", "sessionId", rec.ID, "reason", reason)
				return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartMismatchFact)
			}
		}
	case nightStateEndOfNightResting:
		if idle && payload.Resting.EndOfNightRepeat {
			return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartMismatchFact)
		}
	case nightStateTransitionToResting:
		if idle && has && !anchor.DispatchedAt.IsZero() {
			// Resting is safe to start again: FPP is idle and the start
			// refuses a busy player.
			h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
				cur.ContentAnchorJSON = ""
				cur.BoundaryJSON = ""
				return cur
			})
			h.nightRecordPickedUp(ctx, now, rec, nightPickedUpSummary)
			h.nightRestart = nil
			h.nightWakeLoop()
			return nightRestartDecided
		}
	}
	return nightRestartProceed
}

// nightRestartToShow decides a session that was on its way into a show. A
// show FPP is playing is adopted, a start that may have reached FPP is never
// sent again, and a show that was never started carries on to its start.
func (h *handlers) nightRestartToShow(ctx context.Context, now time.Time, rec store.NightSessionRecord, payload config.NightSessionPayload, anchor nightContentAnchor, has bool, obs nightPlaybackObservation) nightRestartVerdict {
	show, resting := payload.ShowPlaylist, payload.Resting
	idle := obs.Status == fppStatusValueIdle
	sharedPlayer := show.FPPInstanceID == resting.FPPInstanceID
	if !idle && sharedPlayer && show.Playlist == resting.Playlist {
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartMidFact)
	}
	sentAt, sent, err := h.nightShowStartSent(ctx, rec, anchor, has)
	if err != nil {
		h.logWarn("night loop: failed to read whether the show was already started; not starting it", "sessionId", rec.ID, "error", err)
		return nightRestartWait
	}

	switch {
	case !idle && obs.Playlist == show.Playlist:
		if !h.nightSessionUnchanged(ctx, rec) {
			return nightRestartDecided
		}
		if !sent {
			sentAt = h.nightLoopStartedAt
		}
		next := nightContentAnchor{Purpose: nightAnchorPurposeShow, FPPInstanceID: show.FPPInstanceID, Playlist: show.Playlist, DispatchedAt: sentAt}
		if !nightFillAnchorFromObservation(ctx, h.deps.Observations, show.FPPInstanceID, obs, h.nightLoopStartedAt, now, &next) {
			next.ObservedAt = obs.CollectedAt
		}
		h.nightRestoreShowGain(ctx, now, rec, payload, true)
		h.nightCommitLive(ctx, now, rec, next)
		h.nightRecordPickedUp(ctx, now, rec, nightPickedUpShowSummary)
		return nightRestartDecided

	case !idle && (!sharedPlayer || obs.Playlist != resting.Playlist):
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedRestartOtherFact, show.FPPInstanceID, obs.Playlist, show.Playlist)

	case !sent:
		if cue, ok := h.nightInterruptedBarrierCue(ctx, rec, nightPhaseEnterShow, payload.EnterShow.Cues); ok {
			return h.nightRestartDegrade(ctx, now, rec, nightDegradedCueInterruptedFact, cue)
		}
		return nightRestartProceed

	case now.Sub(h.nightNotBeforeStart(sentAt)) < nightStartConfirmWindow:
		h.deps.Nudger.NudgePoll(show.FPPInstanceID)
		return nightRestartWait

	case !idle:
		return h.nightRestartDegrade(ctx, now, rec, nightDegradedStartUnconfirmFact, show.FPPInstanceID, show.Playlist)
	}

	if !h.nightSessionUnchanged(ctx, rec) {
		return nightRestartDecided
	}
	h.logWarn("night loop: a show start from before the restart was never seen playing; going to resting", "sessionId", rec.ID, "cycle", rec.Cycle)
	if err := h.deps.NightSessions.OpenNightCycleOutcome(ctx, rec.ID, rec.Cycle, sentAt); err != nil {
		h.logWarn("night loop: failed to open night cycle outcome record", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
	}
	if err := h.deps.NightSessions.CloseNightCycleOutcome(ctx, rec.ID, rec.Cycle, now, store.NightCycleOutcomeUnknown, nightRestartShowUnknownReason); err != nil && !errors.Is(err, store.ErrNightCycleOutcomeNotFound) {
		h.logWarn("night loop: failed to close night cycle outcome record", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
	}
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.State = nightStateTransitionToResting
		cur.StateEnteredAt = now
		cur.ContentAnchorJSON = ""
		cur.BoundaryJSON = ""
		return cur
	})
	h.nightRecordPickedUp(ctx, now, rec, nightPickedUpUnseenStartSummary)
	h.nightWakeLoop()
	return nightRestartDecided
}

// nightReopenShowOutcome takes back the interrupted outcome the startup sweep
// gave a show that is still playing, so its real ending is recorded. A session
// that a command ended, moved or held meanwhile keeps the sweep's outcome.
func (h *handlers) nightReopenShowOutcome(ctx context.Context, rec store.NightSessionRecord) {
	ctx, cancel := context.WithTimeout(ctx, nightCycleCloseTimeout)
	defer cancel()
	err := h.deps.NightSessions.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
		cur, ok, err := tx.GetCurrentNightSession(ctx)
		if err != nil || !ok || cur.ID != rec.ID || cur.State != rec.State || cur.Cycle != rec.Cycle || nightStopHoldStands(cur) {
			return err
		}
		return tx.ReopenNightCycleOutcome(ctx, rec.ID, rec.Cycle, store.NightCycleOutcomeInterrupted, nightCycleRestartedReason)
	})
	h.nightReopenFailed = err != nil
	if err != nil {
		h.logWarn("night loop: failed to reopen the outcome of a show that is still playing", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
	}
}

// nightRetryReopenShowOutcome tries a failed reopen once more as the show
// ends, so its real ending can still replace the startup outcome.
func (h *handlers) nightRetryReopenShowOutcome(ctx context.Context, rec store.NightSessionRecord) {
	if h.nightReopenFailed {
		h.nightReopenShowOutcome(ctx, rec)
	}
}

// nightShowStartSent reports whether this cycle's show start may have reached
// FPP. The command history covers a crash before the anchor was saved; an
// attempt the anchor already records as failed does not count.
func (h *handlers) nightShowStartSent(ctx context.Context, rec store.NightSessionRecord, anchor nightContentAnchor, has bool) (time.Time, bool, error) {
	attempted := has && anchor.Purpose == nightAnchorPurposeShow
	if attempted && !anchor.DispatchedAt.IsZero() {
		return anchor.DispatchedAt, true, nil
	}
	cmd, err := h.deps.Commands.GetLatestCommandByIdempotencyKeyPrefix(ctx, nightStartKeyPrefix(rec, nightAnchorPurposeShow))
	if errors.Is(err, store.ErrCommandNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if attempted && cmd.IdempotencyKey == nightStartKey(rec, nightAnchorPurposeShow, anchor.AttemptedAt) {
		return time.Time{}, false, nil
	}
	if cmd.DispatchedAt != nil {
		return *cmd.DispatchedAt, true, nil
	}
	return cmd.CreatedAt, true, nil
}

func nightStartKeyPrefix(rec store.NightSessionRecord, purpose string) string {
	return fmt.Sprintf("night:%s:%d:%s:", rec.ID, rec.Cycle, purpose)
}

func nightStartKey(rec store.NightSessionRecord, purpose string, at time.Time) string {
	return fmt.Sprintf("%s%d", nightStartKeyPrefix(rec, purpose), at.UnixNano())
}

func (h *handlers) nightRestartDegrade(ctx context.Context, now time.Time, rec store.NightSessionRecord, fact string, args ...any) nightRestartVerdict {
	h.nightDegradeSession(ctx, now, rec, nightDegradedReason(fact, args...))
	return nightRestartDecided
}
