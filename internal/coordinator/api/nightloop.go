package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// Track F seam F3: the event-driven driver that advances a night session
// out of the states F2's own command handlers never leave on their own
// (transition-to-show, live, transition-to-resting, resting-intershow).
// F4's cue outbox (night_cue_outbox) is untouched here - this seam has no
// lighting/projection/audio cues to dispatch through it. The one
// outward-facing action here is launching the show playlist itself, via
// the existing startPlaylist primitive.

// NightLoop is this seam's own background driver: a periodic, idempotent
// tick, never a continuous reissue loop (RESTING-MODE.md §11).
type NightLoop struct {
	h        *handlers
	interval time.Duration
	logger   *slog.Logger
	inFlight chan struct{} // 1-buffered: acts as a non-blocking mutex.
}

// nightLoopWakeRegistry holds one wake channel per night-session store, so
// the HTTP handlers can ask the loop's own separate handlers for a tick now.
var nightLoopWakeRegistry sync.Map

func (h *handlers) nightLoopWake() chan struct{} {
	if h == nil || h.deps.NightSessions == nil || !reflect.TypeOf(h.deps.NightSessions).Comparable() {
		return nil
	}
	k := h.deps.NightSessions
	v, _ := nightLoopWakeRegistry.LoadOrStore(k, make(chan struct{}, 1))
	return v.(chan struct{})
}

// nightWakeLoop asks the night loop to tick now instead of at its next
// interval. It never blocks: a wake already pending covers this one.
func (h *handlers) nightWakeLoop() {
	select {
	case h.nightLoopWake() <- struct{}{}:
	default:
	}
}

// NewNightLoop builds a [NightLoop] against deps/opts, mirroring
// [NewFPPCommandDispatcher]'s own "build a private *handlers, never route
// through HTTP" construction: this loop needs [handlers.dispatchFPPCommand]
// and this package's other unexported helpers, with no HTTP request of
// its own.
func NewNightLoop(deps Dependencies, opts Options) *NightLoop {
	deps = deps.withDefaults()
	opts = opts.withDefaults()
	h := newBackgroundHandlers(deps, opts)
	h.nightLoopStartedAt = h.now()
	return &NightLoop{
		h:        h,
		interval: opts.NightLoopInterval,
		logger:   opts.Logger,
		inFlight: make(chan struct{}, 1),
	}
}

// Run ticks until ctx is done, then waits for any in-flight tick AND every
// still-running nightKickOffFirstCueStage goroutine to finish before
// returning - the caller (coordinator.go) treats Run's return as "this loop
// no longer touches the store," and a detached goroutine still writing
// after that would violate it.
func (l *NightLoop) Run(ctx context.Context) {
	ticker := time.NewTicker(l.interval)
	defer ticker.Stop()
	tick := func() {
		defer func() { <-l.inFlight }()
		l.h.nightTick(ctx, l.h.now())
	}
	for {
		select {
		case <-ctx.Done():
			l.inFlight <- struct{}{} // wait for any in-flight tick to release.
			if l.h != nil {
				l.h.nightFirstCueStageWG.Wait()
				l.h.nightRestingRenderWG.Wait()
				// A lights write is bounded by its own timeout, so this never
				// waits on a dead player longer than that.
				l.h.lights().waitFor(nightLightsGainTimeout + time.Second)
			}
			return
		case <-ticker.C:
			select {
			case l.inFlight <- struct{}{}:
				go tick()
			default:
				// Previous tick still running; skip this one.
			}
		case <-l.h.nightLoopWake():
			// A tick already running read the session before the command
			// that woke this, so wait for it rather than skip.
			go func() {
				select {
				case l.inFlight <- struct{}{}:
					tick()
				case <-ctx.Done():
				}
			}()
		}
	}
}

// resolveFPPEndpoint looks up instanceID's currently configured endpoint
// URL - nightasset.go's playlist-definition reads are the only other
// caller.
func (h *handlers) resolveFPPEndpoint(ctx context.Context, instanceID string) (endpoint string, ok bool, err error) {
	if instanceID == "" {
		return "", false, nil
	}
	views, err := h.deps.FPP.ListInstances(ctx)
	if err != nil {
		return "", false, err
	}
	for _, v := range views {
		if v.InstanceID == instanceID {
			return v.Endpoint, true, nil
		}
	}
	return "", false, nil
}

func (h *handlers) nightTick(ctx context.Context, now time.Time) {
	// Marked before the hold checks, so no stop falls between the two.
	ctx = h.withCueStopCount(ctx)
	// The session does not show this stop yet, so nothing may act on it.
	if h.nightStops().active() {
		return
	}
	waitingFor := ""
	defer func() { nightNoteRestartWaiting(h.deps, waitingFor, waitingFor != "") }()
	delayed, err := h.weatherDelayActive(ctx)
	if err != nil {
		h.logWarn("night loop: failed to read weather delay state; holding output-starting transitions this tick as a precaution", "error", err)
		delayed = true
	}

	rec, ok, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		h.logWarn("night loop: failed to read current night session", "error", err)
		return
	}
	if h.nightLeftBefore.SessionUnread {
		h.nightLeftBefore = NightRestart{}
		if ok {
			h.nightLeftBefore = h.nightLeftBefore.leaving(rec)
		}
		nightNotePowerDownAskedBefore(h.deps, h.nightLeftBefore)
	}
	if !ok {
		return
	}
	h.nightLightsAdvance(ctx, now, rec)
	// A degraded session advances nothing, with one exception: fading out
	// is how the operator stops the show through this session, and the
	// three shutdown commands are accepted while degraded precisely so
	// they work. Parking here without ever issuing the stop would take
	// away the one thing a degraded session must still be able to do.
	if rec.Degraded && rec.State != nightStateFadingOut {
		// A degraded power down still runs its sequences, the stop
		// resend, and end session actions; nothing that starts output.
		if rec.State == nightStateStopped && rec.ShutdownIntent == "power-down" {
			if h.nightDegradedPowerOffArmed(ctx, rec) {
				h.nightAdvancePowerOff(ctx, now, rec)
			} else {
				h.nightResendUnconfirmedStop(ctx, now, rec)
			}
		}
		return
	}
	if delayed {
		h.nightTickDuringWeatherDelay(ctx, now, rec)
		return
	}
	if nightStopHoldStands(rec) {
		h.nightTickDuringStopHold(ctx, now, rec)
		return
	}
	// ADR-048 decision 4. A shutdown that was asked for is never held,
	// and a held player is never sent a start.
	if h.nightDropShowForHeldPlayer(ctx, now, rec) || h.nightHeldForFallback(ctx, now, rec) {
		return
	}
	switch h.nightCheckRestart(ctx, now, rec) {
	case nightRestartWait:
		waitingFor = rec.ID
		return
	case nightRestartDecided:
		return
	}
	switch rec.State {
	case nightStatePreshow:
		h.nightAdvancePreshow(ctx, now, rec)
	case nightStateRestingIntershow:
		h.nightAdvanceRestingIntershow(ctx, now, rec)
	case nightStateTransitionToShow:
		h.nightAdvanceTransitionToShow(ctx, now, rec)
	case nightStateLive:
		h.nightAdvanceLive(ctx, now, rec)
	case nightStateTransitionToResting:
		h.nightAdvanceTransitionToResting(ctx, now, rec)
	case nightStateFadingOut:
		h.nightAdvanceFadingOut(ctx, now, rec)
	case nightStateStopped:
		h.nightAdvancePowerOff(ctx, now, rec)
	}
	h.nightAdvanceRestingRender(ctx, now, rec)

	// Track F seam F5: resting.backgroundAudio runs for the WHOLE resting
	// presentation, not on one state's own tick alone - preshow and
	// end-of-night-resting have no autonomous FPP action of their own
	// (this switch's own comment below for end-of-night-resting), but
	// background audio still advances in both, per RESTING-MODE.md §4.3/
	// §5: the bed plays through pre-show, inter-show resting, and
	// post-show alike, never just the two inter-show states.
	//
	// resting-intershow and transition-to-show do NOT unconditionally keep
	// it running: RESTING-MODE.md section 7.1 stages the audio fade
	// beginning at E minus the audio lead, so a fade meant to finish AT E
	// must START before it, not at Live. resting.backgroundAudio.fadeOutMs
	// (config.NightSessionBackgroundAudio) is exactly that field -
	// [handlers.nightBackgroundAudioFadeDownDue] reports true once now has
	// reached E minus fadeOutMs, and only then does either state fall
	// through to the same suspend path every OTHER state uses. Before that
	// lead point (or with no fadeOutMs configured at all, which keeps
	// today's unchanged instant-cut-at-Live behavior), resting-intershow
	// keeps advancing the bed forward and transition-to-show does nothing,
	// letting it keep playing through the transition (found by review: an
	// earlier version hard-stopped at transition-to-show entry, about 20
	// seconds early, which also made the enterShow duck/restore path dead
	// code since the announcement always found an already-resolved stop).
	// Every OTHER state stops a still-playing background session
	// idempotently; a session already stopped or never started costs
	// nothing to check.
	switch rec.State {
	case nightStatePreshow, nightStateEndOfNightResting:
		h.nightAdvanceBackgroundAudioChain(ctx, now, rec)
	case nightStateRestingIntershow, nightStateTransitionToShow:
		if h.nightBackgroundAudioFadeDownDue(ctx, now, rec) {
			h.nightStopBackgroundAudioIfRunning(ctx, now, rec)
		} else if rec.State == nightStateRestingIntershow {
			h.nightAdvanceBackgroundAudioChain(ctx, now, rec)
		}
		// transition-to-show, lead not yet reached: intentionally no
		// action, per this switch's own comment above.
	case nightStateStopped:
		// end-session's own clear (nightClearBackgroundAudioAtEndSession,
		// called from handleNightCommand the moment the session record
		// commits to stopped) is warn-and-proceed, not guaranteed: when
		// the node is unreachable, refused, or unacknowledged, that one
		// synchronous attempt never lands. Falling into the default
		// branch below (nightStopBackgroundAudioIfRunning) would be wrong
		// two ways at once - a stop/pause leaves the node's own persisted
		// session record in place for its RestoreAll to resurrect the
		// bed, which is exactly what a clear (and ADR-038's promise of no
		// resume) exists to prevent; and doing nothing at all, as this
		// case once did, leaves the bed audibly playing over a session
		// the operator was told is stopped, for as long as this record
		// stays current - the same defect background audio's own clear
		// was built to fix, one layer down. So this retries the CLEAR
		// itself, through nightRetryEndSessionClear: every tick mints a
		// fresh idempotency key (nightEndSessionClearIdempotencyKey) so a
		// retry can never be answered by the first attempt's own cached,
		// failed outcome, and the retry stops the moment a clear
		// genuinely confirms - a session that already cleared costs only
		// a JSON decode to recheck, never another dispatch.
		h.nightRetryEndSessionClear(ctx, now, rec)
	default:
		h.nightStopBackgroundAudioIfRunning(ctx, now, rec)
	}
	// preparing, end-of-night-resting, stopped, inactive: no autonomous
	// action here. end-of-night-resting's repeating resting playlist was
	// already started on the tick that entered it; its only exit is
	// fade-out-night.
}

// nightDegradedPowerOffArmed reports whether a degraded stopped power down
// may run. One the previous process left asked for but never begun is left
// alone. One asked for since then runs, even if the night had already stopped.
func (h *handlers) nightDegradedPowerOffArmed(ctx context.Context, rec store.NightSessionRecord) bool {
	if !nightPowerDownIsParked(h.deps, rec) && (!h.nightPredatesStart(rec) || !h.nightLeftBefore.PowerDownWaiting) {
		return true
	}
	rows, err := h.deps.NightSessions.ListNightCueOutboxRows(ctx, rec.ID, rec.Cycle)
	if err != nil {
		h.logWarn("night loop: failed to read whether a degraded power down began", "sessionId", rec.ID, "error", err)
		return false
	}
	if nightPowerDownNotBegun(rec, rows) {
		nightNoteParkedPowerDown(h.deps, rec)
		return false
	}
	return true
}

// nightTickDuringWeatherDelay advances only what reduces or removes
// output. Anything that starts or restores output waits for resume, and a
// shutdown that was waiting for the show to finish takes effect now.
func (h *handlers) nightTickDuringWeatherDelay(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	if rec.ShutdownIntent != "" && rec.State != nightStateFadingOut && rec.State != nightStateStopped {
		h.nightForceShutdownDuringWeatherDelay(ctx, now, rec)
		return
	}
	switch rec.State {
	case nightStateFadingOut:
		h.nightAdvanceFadingOut(ctx, now, rec)
		h.nightStopBackgroundAudioIfRunning(ctx, now, rec)
	case nightStateStopped:
		h.nightAdvancePowerOff(ctx, now, rec)
		h.nightRetryEndSessionClear(ctx, now, rec)
	case nightStateRestingIntershow, nightStateTransitionToShow:
		if h.nightBackgroundAudioFadeDownDue(ctx, now, rec) {
			h.nightStopBackgroundAudioIfRunning(ctx, now, rec)
		}
	case nightStatePreshow, nightStateEndOfNightResting:
		// The bed only ever starts here, so it waits for resume.
	default:
		h.nightStopBackgroundAudioIfRunning(ctx, now, rec)
	}
}

// nightForceShutdownDuringWeatherDelay moves a session whose shutdown was
// deferred behind the show straight to fading out: the delay already
// stopped that show, so there is nothing left to wait for.
func (h *handlers) nightForceShutdownDuringWeatherDelay(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	if rec.State == nightStateLive {
		if err := h.deps.NightSessions.CloseNightCycleOutcome(ctx, rec.ID, rec.Cycle, now, store.NightCycleOutcomeStopped,
			"The operator stopped the show before it finished."); err != nil && err != store.ErrNightCycleOutcomeNotFound {
			h.logWarn("night loop: failed to close night cycle outcome record", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
		}
	}
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		next, _ := applyNightShutdownEffect(now, cur, cur.ShutdownIntent, nightShutdownForced)
		return next
	})
}

// nightBackgroundAudioFadeDownDispatchMargin absorbs one night-loop tick's
// worth of scheduling slack: this check only ever runs when a real tick
// lands, which can be up to one whole interval after the instant it was
// first true, so the due threshold is pulled that much earlier to keep
// the fade-down's own completion (dispatch + fadeOutMs) at or before E
// even under that worst-case tick alignment.
const nightBackgroundAudioFadeDownDispatchMargin = 1 * time.Second

// nightBackgroundAudioFadeDownDue is nightTick's own second switch's gate
// for resting-intershow and transition-to-show: true once now has reached
// E minus resting.backgroundAudio.fadeOutMs minus
// [nightBackgroundAudioFadeDownDispatchMargin], the bed's own pre-boundary
// lead (RESTING-MODE.md §7.1's "E - audio lead   begin audio fade",
// applied to the bed the same way [nightEnterShowLeadMs] applies it to
// enterShow cues) padded for this tick-driven check's own scheduling
// slack, so the fade-down still completes BY E rather than merely
// starting in time to. False whenever the boundary is not yet armed with
// a known E (nothing to lead against yet) or resting.backgroundAudio is
// absent or carries no fadeOutMs - the unconfigured case is unchanged from
// before this existed: the bed keeps playing at full gain until Live, then
// cuts instantly (nightStopBackgroundAudioIfRunningForNode's own
// FadeOutMs==nil branch).
func (h *handlers) nightBackgroundAudioFadeDownDue(ctx context.Context, now time.Time, rec store.NightSessionRecord) bool {
	boundary, ok := decodeNightBoundary(rec.BoundaryJSON)
	if !ok || boundary.State != nightBoundaryStateArmed || boundary.ExpectedAt == nil {
		return false
	}
	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		h.logWarn("night loop: background audio: failed to read pinned night.session payload for the fade-down lead", "sessionId", rec.ID, "error", err)
		return false
	}
	ba := payload.Resting.BackgroundAudio
	if ba == nil {
		return false
	}
	resolved, _, ok := h.nightResolveBackgroundAudio(ctx, rec, ba)
	if !ok || resolved.FadeOutMs == nil {
		return false
	}
	lead := time.Duration(*resolved.FadeOutMs)*time.Millisecond + nightBackgroundAudioFadeDownDispatchMargin
	return !now.Before(boundary.ExpectedAt.Add(-lead))
}

// getPinnedNightSessionPayload reads outside any HTTP request's own
// transaction, unlike nightsessioncontrol.go's tx-bound equivalent.
func (h *handlers) getPinnedNightSessionPayload(ctx context.Context, rec store.NightSessionRecord) (config.NightSessionPayload, error) {
	return nightPinnedNightSessionPayload(ctx, h.deps, rec)
}

// nightPinnedNightSessionPayload is [handlers.getPinnedNightSessionPayload]
// as a package function taking deps directly, for the (non-method) wire
// mapping functions in nightsessioncontrol.go that only have deps, not a
// *handlers.
func nightPinnedNightSessionPayload(ctx context.Context, deps Dependencies, rec store.NightSessionRecord) (config.NightSessionPayload, error) {
	rev, err := deps.Config.GetConfigRevision(ctx, config.NightSessionConfigKind, rec.ConfigObjectID, rec.ConfigRevision)
	if err != nil {
		return config.NightSessionPayload{}, fmt.Errorf("api: get pinned night.session revision %s/%d: %w", rec.ConfigObjectID, rec.ConfigRevision, err)
	}
	var payload config.NightSessionPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		return config.NightSessionPayload{}, fmt.Errorf("api: decode pinned night.session payload: %w", err)
	}
	return payload, nil
}

// nightCommit re-reads the current session inside one transaction and
// applies mutate only if it still matches (sessionID, expectState): a
// session an HTTP command has since moved out from under this tick is
// left alone.
func (h *handlers) nightCommit(ctx context.Context, now time.Time, sessionID, expectState string, mutate func(store.NightSessionRecord) store.NightSessionRecord) {
	err := h.nightSessionInTx(ctx, func(ctx context.Context, tx *store.Tx, withEvents bool) error {
		cur, ok, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return err
		}
		if !ok || cur.ID != sessionID || cur.State != expectState {
			return nil
		}
		return h.nightUpdateSessionTx(ctx, tx, mutate(cur), now, withEvents)
	})
	if err != nil {
		h.logWarn("night loop: failed to persist night session state", "sessionId", sessionID, "error", err)
	}
}

// nightSessionUnchanged re-reads the session immediately before the loop
// starts output: a tick that read rec seconds ago may be racing an
// operator stop that has since ended, moved or held the session.
func (h *handlers) nightSessionUnchanged(ctx context.Context, rec store.NightSessionRecord) bool {
	if h.nightStops().active() {
		h.logWarn("night loop: an emergency stop is under way; not starting output", "sessionId", rec.ID, "state", rec.State)
		return false
	}
	cur, ok, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		h.logWarn("night loop: failed to re-read the night session before starting output; not starting it", "sessionId", rec.ID, "error", err)
		return false
	}
	if !ok || cur.ID != rec.ID || cur.State != rec.State {
		h.logWarn("night loop: the night session changed under this tick; not starting output", "sessionId", rec.ID, "state", rec.State)
		return false
	}
	if nightStopHoldStands(cur) {
		h.logWarn("night loop: the show was stopped under this tick; not starting output", "sessionId", rec.ID, "state", rec.State)
		return false
	}
	return true
}

func (h *handlers) nightCommitAnchor(ctx context.Context, now time.Time, rec store.NightSessionRecord, anchor nightContentAnchor, boundary nightBoundary) {
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.ContentAnchorJSON = encodeNightContentAnchor(anchor)
		cur.BoundaryJSON = encodeNightBoundary(boundary)
		return cur
	})
}

func (h *handlers) nightCommitBoundary(ctx context.Context, now time.Time, rec store.NightSessionRecord, boundary nightBoundary) {
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.BoundaryJSON = encodeNightBoundary(boundary)
		return cur
	})
}

// nightCommitWithEvent is [handlers.nightCommit] plus one [store.EventRecord]
// appended in the same transaction, so a durable event and the state it
// describes always land together or not at all.
func (h *handlers) nightCommitWithEvent(ctx context.Context, now time.Time, sessionID, expectState string, mutate func(store.NightSessionRecord) store.NightSessionRecord, ev store.EventRecord) {
	err := h.nightSessionInTx(ctx, func(ctx context.Context, tx *store.Tx, withEvents bool) error {
		cur, ok, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return err
		}
		if !ok || cur.ID != sessionID || cur.State != expectState {
			return nil
		}
		if err := h.nightUpdateSessionTx(ctx, tx, mutate(cur), now, withEvents); err != nil {
			return err
		}
		_, err = tx.AppendEvent(ctx, ev)
		return err
	})
	if err != nil {
		h.logWarn("night loop: failed to persist night session state and event", "sessionId", sessionID, "error", err)
	}
}

func (h *handlers) nightCommitBoundaryAndEvent(ctx context.Context, now time.Time, rec store.NightSessionRecord, boundary nightBoundary, ev store.EventRecord) {
	h.nightCommitWithEvent(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.BoundaryJSON = encodeNightBoundary(boundary)
		return cur
	}, ev)
}

func (h *handlers) nightCommitAnchorAndEvent(ctx context.Context, now time.Time, rec store.NightSessionRecord, anchor nightContentAnchor, boundary nightBoundary, ev store.EventRecord) {
	h.nightCommitWithEvent(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.ContentAnchorJSON = encodeNightContentAnchor(anchor)
		cur.BoundaryJSON = encodeNightBoundary(boundary)
		return cur
	}, ev)
}

// nightAdvancePreshow runs the resting playlist in repeat mode: preshow's
// own end is the start-night command, never content-driven, so unlike
// resting-intershow (whose FSEQ end IS the show-transition boundary) it
// has nothing for a one-shot item to hand off to.
func (h *handlers) nightAdvancePreshow(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		h.logWarn("night loop: failed to read pinned night.session payload", "sessionId", rec.ID, "error", err)
		return
	}
	h.nightLightsRestore(ctx, now, rec, payload, "preshow")
	anchor, ready, changed := h.nightEnsureAnchor(ctx, now, rec, nightAnchorPurposeRestingRepeat, payload.Resting.FPPInstanceID, payload.Resting.Playlist, true, 0, fppIfBusyRefuse)
	if !changed {
		return
	}
	if ready {
		h.nightCommitAnchor(ctx, now, rec, anchor, nightBoundary{State: nightBoundaryStateNone, Reason: "Preshow runs until Start night."})
		return
	}
	h.nightCommitAnchor(ctx, now, rec, anchor, nightBoundary{State: nightBoundaryStateUnknown, Reason: anchor.Source})
}

// nightDispatchRetryBackoff paces retries of a dispatch refused before it
// reached the wire; nightDispatchRetryWindow bounds how long that may
// continue before the session degrades rather than retrying silently
// forever.
const (
	nightDispatchRetryBackoff = 10 * time.Second
	nightDispatchRetryWindow  = 5 * time.Minute
)

// nightStartConfirmWindow bounds how long a playlist start FPP accepted may
// go unconfirmed before the session degrades instead of waiting forever.
const nightStartConfirmWindow = time.Minute

func nightStartUnconfirmed(a nightContentAnchor, now time.Time) bool {
	return !a.DispatchedAt.IsZero() && a.ObservedAt.IsZero() && now.Sub(a.DispatchedAt) >= nightStartConfirmWindow
}

// nightRefusalIsTerminal separates a refusal a later tick may clear (the
// host is busy, or its evidence is not current yet) from one it cannot: a
// missing instance, invalid parameters, or an authorization failure.
func nightRefusalIsTerminal(problem *v1.Problem) bool {
	switch problem.Type {
	case ProblemTypeFPPStartPlaylistBusy, ProblemTypeFPPStartPlaylistEvidenceNotCurrent:
		return false
	}
	return true
}

// nightClockBackstepTolerance: a wall clock that reads earlier than an
// anchor's own ObservedAt by more than this is a clock correction, not
// measurement noise (poll/dispatch latency is sub-second per F0) - the
// persisted absolute ExpectedAt survives a restart, but a backward step
// after it was armed must invalidate rather than silently sit unfired or
// misfire once the clock catches back up.
const nightClockBackstepTolerance = 5 * time.Second

// nightDerivationInvalidRetryLimit bounds how many consecutive ticks a
// derivation-kind invalid boundary (nightBoundaryKindDerivation) may be
// retried from fresh observation before this coordinator gives up and
// degrades for real. A count, not a time window: nightContentAnchor
// already tracks an unrelated retry count this same way (Attempts, for
// shutdown-stop dispatch), and each retry here is already paced one full
// night-loop tick apart, so a count already implies a rough wall-clock
// bound without a second timing concept on the struct. Three attempts
// gives ordinary collector noise a few real chances to clear on its own;
// a duration that is genuinely wrong must not spin past that before
// telling the operator. A var so a test can drive it down.
var nightDerivationInvalidRetryLimit = 3

// nightAdvanceRestingIntershow is rule 3's own load-bearing invalidation:
// an anchor already flagged invalid (BoundaryJSON's own persisted state)
// is never recomputed from - it was invalidated by
// nightInvalidateAnchor, which cleared the observed half, so
// nightEnsureAnchor's own pending-observation path re-derives a fresh
// anchor from new evidence before this function will arm anything again.
func (h *handlers) nightAdvanceRestingIntershow(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		h.logWarn("night loop: failed to read pinned night.session payload", "sessionId", rec.ID, "error", err)
		return
	}

	anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON)
	if !has || anchor.Purpose != nightAnchorPurposeRestingOneShot || anchor.ObservedAt.IsZero() {
		var durationMS int64
		if has && anchor.Purpose == nightAnchorPurposeRestingOneShot && anchor.DurationMS > 0 {
			durationMS = anchor.DurationMS
		} else {
			res := nightResolveFSEQDuration(ctx, h.deps, h.deps.Assets, payload.Show, payload.Resting.TimelineAsset)
			if res.Reason != "" {
				// Neither a contradiction nor a derivation - the asset this
				// derivation would need is itself unresolvable, so nothing has
				// been committed yet for this cycle to retry from. Stamped for
				// the record's own self-description; nightBoundaryRetryEligible
				// already reads this as not-eligible like every other
				// non-derivation kind, and in practice this branch is retried
				// unconditionally every tick anyway (no anchor is committed
				// here for the ObservedAt.IsZero() check above to ever find
				// non-zero), so the classification never actually reaches the
				// retry gate below.
				h.nightLogSequenceFileCause(rec, res)
				h.nightCommitBoundary(ctx, now, rec, nightBoundary{State: nightBoundaryStateInvalid, Reason: res.Reason, Kind: nightBoundaryKindUnresolvedAsset})
				return
			}
			durationMS = res.DurationMS
		}
		newAnchor, ready, changed := h.nightEnsureAnchor(ctx, now, rec, nightAnchorPurposeRestingOneShot, payload.Resting.FPPInstanceID, payload.Resting.Playlist, false, durationMS, fppIfBusyRefuse)
		if !changed {
			return
		}
		boundary := nightBoundary{State: nightBoundaryStateUnknown, Reason: newAnchor.Source}
		if ready {
			boundary = deriveNightBoundary(newAnchor)
			if boundary.State == nightBoundaryStateInvalid {
				// The only site that can produce this exact pairing (an
				// anchor whose ObservedAt is set, alongside an invalid
				// boundary): nightInvalidateAnchor always clears ObservedAt in
				// the same commit as an invalid boundary, so a contradiction
				// can never leave this pairing behind. newAnchor.DerivationInvalidAttempts
				// already carries forward whatever a prior retry left it at
				// (nightFillAnchorFromObservation only ever touches the
				// observed-evidence fields), so it is deliberately left
				// untouched here - the persisted-invalid check below is what
				// increments it, once, per retry.
				boundary.Kind = nightBoundaryKindDerivation
			} else {
				// A fresh armed derivation ends any retry streak this anchor
				// was on; a LATER, unrelated invalid derivation must not
				// inherit a resolved problem's own attempt count.
				newAnchor.DerivationInvalidAttempts = 0
			}
		}
		h.nightCommitAnchor(ctx, now, rec, newAnchor, boundary)
		return
	}

	// The anchor carries observed evidence, but a PRIOR tick may already
	// have invalidated the boundary derived from it. nightBoundaryRetryEligible
	// draws the line the ruling requires: a CONTRADICTION (rule 3's own
	// load-bearing invalidation - fresh evidence disagreed with playback
	// that was already armed) is never recomputed past, on purpose, and an
	// unclassified boundary (Kind empty - every boundary persisted before
	// this field existed, or one this coordinator declined to classify)
	// reads exactly the same way, conservatively. Only a DERIVATION
	// invalidation (an arithmetic check on this coordinator's own gathered
	// evidence came back invalid; nothing contradicted anything) is
	// eligible for a bounded number of retries from fresh observation
	// before this gives up and degrades for real.
	//
	// This is safe by construction, not just by convention: every
	// contradiction site below (and nightAdvanceTransitionToShow's own
	// early-idle case) calls nightInvalidateAnchor in the SAME commit as
	// the invalid boundary, which clears ObservedAt - so a contradiction-kind
	// boundary can never reach this branch at all; the ObservedAt.IsZero()
	// check above routes it back to the re-derive branch instead. Only a
	// derivation-kind pairing (ObservedAt set, boundary invalid) can ever
	// be read here.
	if persisted, hasBoundary := decodeNightBoundary(rec.BoundaryJSON); hasBoundary && persisted.State == nightBoundaryStateInvalid {
		if nightBoundaryRetryEligible(persisted) && anchor.DerivationInvalidAttempts < nightDerivationInvalidRetryLimit {
			anchor.DerivationInvalidAttempts++
			reason := fmt.Sprintf("Next show start time unavailable. Retrying, attempt %d of %d.", anchor.DerivationInvalidAttempts, nightDerivationInvalidRetryLimit)
			h.nightCommitAnchor(ctx, now, rec, nightInvalidateAnchor(anchor, reason), nightBoundary{State: nightBoundaryStateUnknown, Reason: reason})
			return
		}
		reason := nightDegradedReason(nightDegradedTimingLostFact)
		if nightBoundaryRetryEligible(persisted) {
			reason = nightDegradedReason(nightDegradedTimingRetriesFact, nightDerivationInvalidRetryLimit)
		}
		h.nightDegradeSession(ctx, now, rec, reason)
		return
	}

	obsNow := nightObservePlayback(ctx, h.deps.Observations, anchor.FPPInstanceID, time.Time{}, now)
	if bad, reason := nightBoundaryContradicted(anchor, obsNow, now); bad {
		h.nightCommitAnchor(ctx, now, rec, nightInvalidateAnchor(anchor, reason), nightBoundary{State: nightBoundaryStateInvalid, Reason: reason, Kind: nightBoundaryKindContradiction})
		// Every other contradiction can resolve itself, because something
		// is still playing to re-observe. A stop cannot: re-observation
		// waits for playback that is gone, so this would otherwise hold
		// silently for the rest of the night.
		if obsNow.Status == fppStatusValueIdle {
			h.nightDegradeSession(ctx, now, rec, nightDegradedReason(nightDegradedRestingStoppedFact))
		}
		return
	}

	boundary := deriveNightBoundary(anchor)
	if boundary.State != nightBoundaryStateArmed || boundary.ExpectedAt == nil {
		return
	}
	if now.Before(anchor.ObservedAt.Add(-nightClockBackstepTolerance)) {
		reason := "The coordinator's clock moved backward. Recalculating the next show start time."
		h.nightCommitAnchor(ctx, now, rec, nightInvalidateAnchor(anchor, reason), nightBoundary{State: nightBoundaryStateInvalid, Reason: reason, Kind: nightBoundaryKindContradiction})
		return
	}
	// §7.1: the transition begins at E minus the largest enterShow lead,
	// not at E itself, or a fade meant to finish before the resting FSEQ
	// ends only begins after it. See [nightEnterShowLeadMs].
	lead := time.Duration(nightTransitionLeadMs(payload)) * time.Millisecond
	if now.Before(boundary.ExpectedAt.Add(-lead)) {
		return
	}
	boundaryE := *boundary.ExpectedAt
	lastTick := now
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.State = nightStateTransitionToShow
		cur.StateEnteredAt = now
		cur.ArmedShowID = uuid.NewString()
		cur.ShowCommitted = false
		cur.Cycle = cur.Cycle + 1
		// The resting anchor is KEPT, not cleared: it is still playing
		// through the lead window and must stay supervised (finding 7)
		// until the first outward-facing cue commits.
		cur.ContentAnchorJSON = encodeNightContentAnchor(anchor)
		cur.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, Reason: "The show starts at this time."})
		return cur
	})
}

// nightEnterShowLeadMs is RESTING-MODE.md §7.1's own pre-boundary lead: the
// largest amount of time any enterShow cue asks to run BEFORE E. Only a
// negative offsetMs counts as a lead; a cue at or after E contributes
// nothing here and simply becomes due once its own offset elapses inside
// transition-to-show ([nightAdvanceCueList]'s own due-ness check, now run
// against E rather than this state's entry time).
func nightEnterShowLeadMs(cues []config.NightSessionCue) int64 {
	var lead int64
	for _, cue := range cues {
		if cue.OffsetMs < 0 && int64(-cue.OffsetMs) > lead {
			lead = int64(-cue.OffsetMs)
		}
	}
	return lead
}

// nightClockForwardJumpTolerance mirrors [nightClockBackstepTolerance] the
// other direction: a jump past ordinary tick cadence is a discontinuity,
// not progress, and must not satisfy the hold and barrier deadline at once.
const nightClockForwardJumpTolerance = 30 * time.Second

// nightMarkAttributionDegraded records that an autonomous dispatch ran
// with no authorizing principal on the session. It never blocks the
// dispatch; it makes the gap visible to the operator.
func (h *handlers) nightMarkAttributionDegraded(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	if rec.AttributionDegraded {
		return
	}
	h.logWarn("night loop: dispatching with no authorizing principal recorded on the session", "sessionId", rec.ID)
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.AttributionDegraded = true
		return cur
	})
}

// nightDegradeSession marks rec degraded with reason and stops advancing
// it (nightTick's own top-level guard skips a degraded session) - used
// where an assumption this state depends on (its own boundary, or the
// clock) is no longer trustworthy, rather than silently substituting one.
// One-shot like [handlers.nightMarkAttributionDegraded]: a caller invoked
// more than once for an already-degraded session (directly, rather than
// through nightTick's own guard) must not re-warn or re-log every time.
func (h *handlers) nightDegradeSession(ctx context.Context, now time.Time, rec store.NightSessionRecord, reason string) {
	if rec.Degraded {
		return
	}
	h.logWarn("night loop: session degraded", "sessionId", rec.ID, "reason", reason)
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.Degraded = true
		cur.DegradedReason = reason
		return cur
	})
	h.nightLightsRestoreFor(ctx, now, rec, "degrade")
}

func (h *handlers) nightAdvanceTransitionToShow(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		h.logWarn("night loop: failed to read pinned night.session payload", "sessionId", rec.ID, "error", err)
		return
	}

	// The resting playback stays supervised through the lead window, up to
	// the moment the show commits. Only a real resting-oneshot anchor is
	// checked; start-night's own boundary has none - the first show has
	// no playback to supervise.
	if !rec.ShowCommitted {
		if anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON); has && anchor.Purpose == nightAnchorPurposeRestingOneShot {
			obsNow := nightObservePlayback(ctx, h.deps.Observations, anchor.FPPInstanceID, time.Time{}, now)
			if bad, reason := nightBoundaryContradicted(anchor, obsNow, now); bad {
				if h.nightPredatesStart(rec) || h.lights().fadeOutRan(rec) || payload.LightsFadeOutMs != nil || nightRenderFadeOutMs(payload) != nil {
					h.nightLightsRestore(ctx, now, rec, payload, "abandon")
				}
				h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
					cur.State = nightStateRestingIntershow
					cur.StateEnteredAt = now
					cur.ArmedShowID = ""
					cur.ContentAnchorJSON = encodeNightContentAnchor(nightInvalidateAnchor(anchor, reason))
					cur.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateInvalid, Reason: reason, Kind: nightBoundaryKindContradiction})
					if obsNow.Status == fppStatusValueIdle {
						cur.Degraded = true
						cur.DegradedReason = nightDegradedReason(nightDegradedRestingAtStartFact)
					}
					return cur
				})
				return
			}
		}
	}

	// E is persisted, never substituted: an absent or malformed boundary is
	// a stated degraded condition, not a fallback to this state's own
	// entry time (that reproduced the collapse-to-zero defect).
	b, ok := decodeNightBoundary(rec.BoundaryJSON)
	if !ok || b.ExpectedAt == nil {
		h.nightDegradeSession(ctx, now, rec, nightDegradedReason(nightDegradedStartTimeLostFact))
		return
	}
	boundaryE := *b.ExpectedAt

	// A gap outside ordinary tick cadence, either direction, is a clock
	// discontinuity: resync the checkpoint and wait for a sane gap before
	// evaluating hold or the deadline again (also covers a restart
	// benignly - one skipped tick, not a false "jumped" degrade).
	if b.LastTickAt != nil && (now.Before(b.LastTickAt.Add(-nightClockBackstepTolerance)) || now.After(b.LastTickAt.Add(nightClockForwardJumpTolerance))) {
		lastTick := now
		h.nightCommitBoundary(ctx, now, rec, nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, Reason: "The show start was timed again after the coordinator's clock jumped."})
		return
	}
	lastTick := now

	if cue, ok := h.nightInterruptedBarrierCue(ctx, rec, nightPhaseEnterShow, payload.EnterShow.Cues); ok {
		h.nightDegradeSession(ctx, now, rec, nightDegradedReason(nightDegradedCueInterruptedFact, cue))
		return
	}

	// Cues run every tick regardless of hold: an offset cue may legitimately
	// fire before the hold elapses. The launch itself (below) waits on both
	// hold AND every barrier cue's own resolved outcome.
	barrierOK, blockedReason := h.nightAdvanceCueList(ctx, now, rec, boundaryE, nightPhaseEnterShow, payload.EnterShow.Cues, payload)
	h.nightAdvanceLightsFadeOut(ctx, now, rec, payload, boundaryE)

	// The bound show playlist's own first audio-bearing cue is kicked off
	// staging, on every audio node it resolves to, the same tick the
	// enterShow cues above first become due - the pre-show announcement
	// cue's own release moment (owner ruling 2026-09-18), not the launch
	// moment below: a Raspberry Pi 3B+ needs about 8s to cold-prepare a
	// large WAV, so this must start as early as possible, and it runs off
	// this tick's own critical path so a slow node can never delay launch.
	h.nightKickOffFirstCueStage(ctx, now, rec, payload)

	hold := time.Duration(payload.EnterShow.BlackoutHoldMs) * time.Millisecond
	if now.Before(boundaryE.Add(hold)) {
		return
	}
	if !barrierOK {
		h.nightCommitBoundary(ctx, now, rec, nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, Reason: blockedReason})
		return
	}
	// The launch itself never waits on staging: it reads back whatever
	// nightKickOffFirstCueStage's own goroutine has confirmed so far and
	// starts the player on time regardless.
	if unstaged, done := h.nightFirstCueStageStatus(rec); !done {
		h.logWarn("night loop: starting the show before first-cue staging confirmed on any node", "sessionId", rec.ID)
	} else if len(unstaged) > 0 {
		h.logWarn("night loop: starting the show without confirmed first-cue staging on every node", "sessionId", rec.ID, "nodeIds", unstaged)
	}

	// ifBusy is decided ONCE here, from a snapshot read; the dispatch is a
	// separate moment and is not re-checked a second time before it - see
	// [handlers.nightShowLaunchIfBusy]'s own doc comment for why that is
	// safe only because replace is granted solely on positive identity.
	ifBusy, staleEvidenceReason := h.nightShowLaunchIfBusy(ctx, now, payload)
	instanceID := payload.ShowPlaylist.FPPInstanceID

	// An anchor already in flight for this purpose/playlist owns its own
	// progression (confirmation or backoff); the stale-evidence nudge below
	// applies only to a fresh decision with nothing yet dispatched.
	existingAnchor, hasExistingAnchor := decodeNightContentAnchor(rec.ContentAnchorJSON)
	anchorInFlight := hasExistingAnchor && existingAnchor.Purpose == nightAnchorPurposeShow && existingAnchor.Playlist == payload.ShowPlaylist.Playlist

	fellBackFromStaleNudge := false
	if staleEvidenceReason != "" && !anchorInFlight {
		switch {
		case b.StaleNudgedAt == nil:
			// First tick of a stale-evidence episode: nudge once and wait.
			h.deps.Nudger.NudgePoll(instanceID)
			nudgedAt := now
			h.nightRecordStaleEvidenceNudge(ctx, now, rec, boundaryE, lastTick, nudgedAt, staleEvidenceReason, instanceID, payload.ShowPlaylist.Playlist)
			return
		case now.Sub(*b.StaleNudgedAt) < nightShowLaunchStaleNudgeWindow:
			// Already nudged this episode; keep waiting, no second nudge.
			h.nightCommitBoundary(ctx, now, rec, nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, StaleNudgedAt: b.StaleNudgedAt, Reason: staleEvidenceReason})
			return
		default:
			// The window elapsed with evidence still stale: fall through
			// to the ordinary refuse-and-backoff path below.
			fellBackFromStaleNudge = true
		}
	}
	h.nightRestoreShowGain(ctx, now, rec, payload, false)
	anchor, ready, changed := h.nightEnsureAnchor(ctx, now, rec, nightAnchorPurposeShow, instanceID, payload.ShowPlaylist.Playlist, false, 0, ifBusy)
	if !anchor.DispatchedAt.IsZero() {
		h.nightRestoreShowGain(ctx, now, rec, payload, true)
	}
	if !changed {
		return
	}
	if !ready {
		// anchor.Source carries the primitive's own refusal detail; when
		// this coordinator's own stale evidence is why ifBusy was refuse
		// at all, that is prepended so mapNightTransition (which reads
		// anchor.Source ahead of the boundary's own Reason for an
		// unconfirmed anchor) never reads as FPP having refused a busy
		// host it was never actually asked about.
		if staleEvidenceReason != "" {
			anchor.Source = staleEvidenceReason
		}
		if fellBackFromStaleNudge {
			h.nightRecordStaleEvidenceNudgeUnproductive(ctx, now, rec, anchor, boundaryE, lastTick, instanceID)
			return
		}
		h.nightCommitAnchor(ctx, now, rec, anchor, nightBoundary{State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, Reason: anchor.Source})
		return
	}
	h.nightCommitLive(ctx, now, rec, anchor)
}

// nightCommitLive records that FPP is playing the show and opens the cycle's
// own outcome record.
func (h *handlers) nightCommitLive(ctx context.Context, now time.Time, rec store.NightSessionRecord, anchor nightContentAnchor) {
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.State = nightStateLive
		cur.StateEnteredAt = now
		cur.ShowCommitted = true
		cur.ContentAnchorJSON = encodeNightContentAnchor(anchor)
		cur.BoundaryJSON = ""
		return cur
	})
	if err := h.deps.NightSessions.OpenNightCycleOutcome(ctx, rec.ID, rec.Cycle, now); err != nil {
		h.logWarn("night loop: failed to open night cycle outcome record", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
	}
}

// nightShowLaunchStaleNudgeWindow bounds one stale-evidence episode's wait
// after its one nudge: collector.DefaultNudgeMinInterval (2s, the nudge's
// own floor) plus fpp.DefaultRequestTimeout (5s, one REST poll's own
// per-request bound) - neither package is imported here (see
// [FPPPollNudger]'s own doc comment for why), so both are cited by value.
const nightShowLaunchStaleNudgeWindow = 2*time.Second + 5*time.Second

const (
	nightEventCategoryStaleEvidenceRefusal      = "night.launch.stale_evidence_refusal"
	nightEventCategoryStaleEvidenceUnproductive = "night.launch.stale_evidence_nudge_unproductive"
)

// nightRecordStaleEvidenceNudge persists the one nudge a stale-evidence
// episode issues, an event row naming the reason and evidence age, and the
// armed boundary, all in one transaction. Called exactly once per episode,
// on the tick [nightBoundary.StaleNudgedAt] is first set.
func (h *handlers) nightRecordStaleEvidenceNudge(ctx context.Context, now time.Time, rec store.NightSessionRecord, boundaryE, lastTick, nudgedAt time.Time, reason, instanceID, playlist string) {
	age := time.Duration(0)
	if collectedAt, ok := nightResolveCollectedAt(ctx, h.deps.Observations, instanceID, fppPlaylistNameSignal, time.Time{}, now); ok {
		age = now.Sub(collectedAt)
	}
	details, _ := json.Marshal(map[string]any{
		"sessionId": rec.ID, "instanceId": instanceID, "playlist": playlist,
		"ageSeconds": age.Seconds(), "nudgeRequested": true,
	})
	ev := store.EventRecord{
		Source:   "night-loop",
		Resource: observation.ResourceRef{Kind: observation.ResourceFPP, ID: instanceID},
		Category: nightEventCategoryStaleEvidenceRefusal, Severity: "warning",
		Summary: reason, Details: details, OccurredAt: &now,
	}
	h.nightCommitBoundaryAndEvent(ctx, now, rec, nightBoundary{
		State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick,
		StaleNudgedAt: &nudgedAt, Reason: reason,
	}, ev)
}

// nightRecordStaleEvidenceNudgeUnproductive persists the fallback anchor
// and boundary plus an event row, once per episode: the nudge window
// elapsed with evidence still stale, and the ensuing ordinary dispatch
// attempt (ifBusy=refuse, at [instanceID]) was itself refused.
func (h *handlers) nightRecordStaleEvidenceNudgeUnproductive(ctx context.Context, now time.Time, rec store.NightSessionRecord, anchor nightContentAnchor, boundaryE, lastTick time.Time, instanceID string) {
	details, _ := json.Marshal(map[string]any{
		"sessionId": rec.ID, "instanceId": instanceID, "windowSeconds": nightShowLaunchStaleNudgeWindow.Seconds(),
	})
	ev := store.EventRecord{
		Source:   "night-loop",
		Resource: observation.ResourceRef{Kind: observation.ResourceFPP, ID: instanceID},
		Category: nightEventCategoryStaleEvidenceUnproductive, Severity: "warning",
		Summary: fmt.Sprintf("FPP %s sent no fresh report when asked, so the show start is being retried.", instanceID),
		Details: details, OccurredAt: &now,
	}
	h.nightCommitAnchorAndEvent(ctx, now, rec, anchor, nightBoundary{
		State: nightBoundaryStateArmed, ExpectedAt: &boundaryE, LastTickAt: &lastTick, Reason: anchor.Source,
	}, ev)
}

// nightShowLaunchEvidenceMaxAge is deliberately far tighter than
// fpp.DefaultValidFor's 45s: stale identity evidence here can license
// silently replacing whatever FPP's own scheduler started in the gap.
const nightShowLaunchEvidenceMaxAge = 5 * time.Second

// nightShowLaunchIfBusy returns replace only when ALL hold, checked at
// this call site rather than trusted from a distant invariant: resting
// and show share one FPP instance; payload.Resting.Playlist is non-empty;
// fpp.status is current, not idle, not "unknown"; fpp.playlist.name is
// current, equals payload.Resting.Playlist, and is no older than
// nightShowLaunchEvidenceMaxAge. Every other case returns refuse.
//
// SAFETY: once this returns replace, nothing else checks again - replace
// bypasses startPlaylist's own PreDispatchCheck by FPP's own design, so
// this function is the ONLY guard against replacing an unrelated running
// playlist. Refuse, not replace, gets a backstop (PreDispatchCheck
// re-evaluates fresh evidence at dispatch time).
//
// staleEvidenceReason is set only for the one refuse case this
// coordinator's own bookkeeping caused rather than FPP's real state: the
// resting playlist evidence matched, but was older than
// nightShowLaunchEvidenceMaxAge. It is empty for every other refuse case
// (no resting configured, no current status, idle, unknown, no current
// name, or a genuinely different playlist), where a later busy refusal
// already names what FPP itself reports.
func (h *handlers) nightShowLaunchIfBusy(ctx context.Context, now time.Time, payload config.NightSessionPayload) (ifBusy, staleEvidenceReason string) {
	if payload.Resting.Playlist == "" || payload.Resting.FPPInstanceID == "" ||
		payload.Resting.FPPInstanceID != payload.ShowPlaylist.FPPInstanceID {
		return fppIfBusyRefuse, ""
	}
	instanceID := payload.ShowPlaylist.FPPInstanceID

	statusVal, _, statusCurrent, _, _ := resolveConfirmationEvidence(ctx, h.deps.Observations, instanceID, fppStatusSignal, time.Time{}, now)
	statusStr, _ := statusVal.(string)
	if !statusCurrent || statusStr == fppStatusValueIdle || statusStr == fppStatusValueUnknown {
		return fppIfBusyRefuse, ""
	}

	nameVal, _, nameCurrent, _, _ := resolveConfirmationEvidence(ctx, h.deps.Observations, instanceID, fppPlaylistNameSignal, time.Time{}, now)
	if !nameCurrent {
		return fppIfBusyRefuse, ""
	}
	nameStr, ok := nameVal.(string)
	if !ok || nameStr != payload.Resting.Playlist {
		return fppIfBusyRefuse, ""
	}
	collectedAt, ok := nightResolveCollectedAt(ctx, h.deps.Observations, instanceID, fppPlaylistNameSignal, time.Time{}, now)
	if !ok {
		return fppIfBusyRefuse, ""
	}
	if age := now.Sub(collectedAt); age > nightShowLaunchEvidenceMaxAge {
		return fppIfBusyRefuse, fmt.Sprintf(
			"Show start waiting: the FPP %s report is stale. Check that FPP is reporting.", instanceID)
	}
	return fppIfBusyReplace, ""
}

// nightAdvanceLiveDeadline bounds how long nightAdvanceLive may wait, from
// the moment the session entered nightStateLive, for the three completion
// conditions below to all be met. A SHOWMESH HYPOTHESIS, not a measured
// value: long enough that no real show's own end-of-show evidence is
// mistaken for a stall, short enough that a genuinely missing FPP observer
// does not leave the night silently live until morning. Exceeding it never
// forces the transition (that would fabricate end evidence rule 4
// specifically forbids); it only ends the SILENCE, via
// [handlers.nightDegradeSession]. A var so a test can drive it down.
var nightAdvanceLiveDeadline = 90 * time.Minute

// nightAdvanceLive is rule 4: completion evidence, never graceful-stop
// acceptance. F0's own captured shape is the exact condition checked -
// status_name is "idle" AND current_playlist has genuinely cleared -
// which requires the playlist-name evidence to be CURRENT: an absent,
// stale, or unsupported reading also decodes to "", indistinguishable
// from genuine idle unless currency is checked separately.
//
// Absent or stale end-of-show evidence must not leave the night live
// forever with no operator-visible sign of why: past
// [nightAdvanceLiveDeadline], this WARNs with whichever of the three
// conditions is unmet - they are three different faults - and degrades the
// session, without ever moving it out of live on a timeout alone.
func (h *handlers) nightAdvanceLive(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON)
	if !has || anchor.Purpose != nightAnchorPurposeShow {
		return
	}
	obs := nightObservePlayback(ctx, h.deps.Observations, anchor.FPPInstanceID, anchor.ObservedAt, now)
	var unmet string
	switch {
	case !obs.Current:
		unmet = nightDegradedShowNoReportFact
	case obs.Status != fppStatusValueIdle:
		unmet = nightDegradedShowNotIdleFact
	case !obs.PlaylistCurrent, obs.Playlist != "":
		unmet = nightDegradedShowPlaylistFact
	}
	if unmet != "" {
		h.nightNudgeAtItemEnd(ctx, now, anchor.FPPInstanceID)
		if now.Sub(rec.StateEnteredAt) >= nightAdvanceLiveDeadline {
			h.nightRetryReopenShowOutcome(ctx, rec)
			if err := h.deps.NightSessions.CloseNightCycleOutcome(ctx, rec.ID, rec.Cycle, now, store.NightCycleOutcomeInterrupted,
				"FPP stopped reporting the show before it was confirmed finished."); err != nil && err != store.ErrNightCycleOutcomeNotFound {
				h.logWarn("night loop: failed to close night cycle outcome record", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
			}
			h.logWarn("night loop: the show's end was not confirmed", "sessionId", rec.ID, "cycle", rec.Cycle, "instanceId", anchor.FPPInstanceID,
				"current", obs.Current, "status", obs.Status, "playlistCurrent", obs.PlaylistCurrent, "playlist", obs.Playlist)
			h.nightDegradeSession(ctx, now, rec, nightDegradedReason(unmet, anchor.FPPInstanceID))
		}
		return
	}
	outcome, reason := h.nightResolveCycleOutcome(ctx, rec, anchor)
	h.nightRetryReopenShowOutcome(ctx, rec)
	if err := h.deps.NightSessions.CloseNightCycleOutcome(ctx, rec.ID, rec.Cycle, now, outcome, reason); err != nil && err != store.ErrNightCycleOutcomeNotFound {
		h.logWarn("night loop: failed to close night cycle outcome record", "sessionId", rec.ID, "cycle", rec.Cycle, "error", err)
	}
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.State = nightStateTransitionToResting
		cur.StateEnteredAt = now
		cur.ContentAnchorJSON = ""
		cur.BoundaryJSON = ""
		return cur
	})
	if rec.ShutdownIntent == "" {
		if payload, err := h.getPinnedNightSessionPayload(ctx, rec); err == nil {
			h.nightLightsFadeInDark(ctx, now, rec, payload)
		}
	}
	h.nightWakeLoop()
}

// nightNudgeAtItemEnd asks for a fresh FPP poll once the playing sequence's
// reported time left has run out, so the show's end is seen within seconds
// instead of at the next scheduled poll.
func (h *handlers) nightNudgeAtItemEnd(ctx context.Context, now time.Time, instanceID string) {
	val, _, current, _, _ := resolveConfirmationEvidence(ctx, h.deps.Observations, instanceID, nightSignalPositionRemainingSeconds, time.Time{}, now)
	if !current {
		return
	}
	at, ok := nightResolveCollectedAt(ctx, h.deps.Observations, instanceID, nightSignalPositionRemainingSeconds, time.Time{}, now)
	if !ok || now.Before(at.Add(time.Duration(nightAsInt64(val))*time.Second)) {
		return
	}
	h.deps.Nudger.NudgePoll(instanceID)
}

// nightCycleUnknownOutcomeReason explains why a cycle closes unknown: the
// player's own playlist position was never confirmed for it.
const nightCycleUnknownOutcomeReason = "FPP did not report its playlist position, so it is not known if the show reached its last sequence."

// nightCycleInterruptedOutcomeReason is the operator-readable reason
// recorded when the player left the bound show playlist before its last
// entry played.
const nightCycleInterruptedOutcomeReason = "FPP left the show before its last sequence played. The night returned to resting."

// nightResolveCycleOutcome decides completed vs interrupted vs unknown from
// evidence, never from idle-with-no-playlist alone: a player restarted
// mid-show also reports idle with nothing playing, so that condition alone
// cannot distinguish a finished show from an abandoned one. Completed
// requires proof the LAST entry of the cycle's own bound show playlist (the
// same lookup nightStageFirstShowCueAudio uses) was observed playing on or
// after rec.StateEnteredAt, the moment this cycle's show went live. Missing
// or stale evidence never resolves to completed; it resolves to unknown.
func (h *handlers) nightResolveCycleOutcome(ctx context.Context, rec store.NightSessionRecord, anchor nightContentAnchor) (outcome, reason string) {
	entries, found, err := nightShowPlaylistEntries(ctx, h.deps.Config, anchor.Playlist, "")
	if err != nil || !found || len(entries) == 0 {
		return store.NightCycleOutcomeUnknown, nightCycleUnknownOutcomeReason
	}
	last := entries[len(entries)-1].FPP
	if last == nil {
		return store.NightCycleOutcomeUnknown, nightCycleUnknownOutcomeReason
	}
	instanceUUID, ok, err := h.nightResolveInstanceUUID(ctx, anchor.FPPInstanceID)
	if err != nil || !ok {
		return store.NightCycleOutcomeUnknown, nightCycleUnknownOutcomeReason
	}
	entryObs, err := h.deps.FPPObservations.GetFPPPlaylistEntryObservation(ctx, instanceUUID)
	if err != nil || entryObs.Unavailable != "" || entryObs.ObservedAt.Before(rec.StateEnteredAt) {
		return store.NightCycleOutcomeUnknown, nightCycleUnknownOutcomeReason
	}
	if entryObs.Section == last.Section && entryObs.Position == int64(last.Position) {
		return store.NightCycleOutcomeCompleted, ""
	}
	// A report from before a restart cannot show that the show stopped early.
	if h.nightPredatesStart(rec) && entryObs.ObservedAt.Before(h.nightLoopStartedAt) {
		return store.NightCycleOutcomeUnknown, nightCycleUnknownOutcomeReason
	}
	return store.NightCycleOutcomeInterrupted, nightCycleInterruptedOutcomeReason
}

// nightResolveInstanceUUID looks up instanceID's currently reported FPP
// system UUID, the identity fpp_playlist_entry_observations is keyed on -
// mirroring [handlers.resolveFPPEndpoint]'s identical lookup one field
// over. ok is false when instanceID names no currently configured endpoint
// or that endpoint has never reported a uuid.
func (h *handlers) nightResolveInstanceUUID(ctx context.Context, instanceID string) (instanceUUID string, ok bool, err error) {
	if instanceID == "" {
		return "", false, nil
	}
	views, err := h.deps.FPP.ListInstances(ctx)
	if err != nil {
		return "", false, err
	}
	for _, v := range views {
		if v.InstanceID == instanceID && v.InstanceUUID != nil {
			return v.InstanceUUID.UUID, true, nil
		}
	}
	return "", false, nil
}

// nightEndOfNightNeedsLightsRestore reports whether the end of night playlist
// would otherwise stay at a gain an enter-show cue dimmed: the chosen cues
// replace the resting ones and none of them, nor the session, fades the lights up.
func nightEndOfNightNeedsLightsRestore(payload config.NightSessionPayload) bool {
	if payload.LightsFadeInMs != nil || payload.EndOfNightMode() == config.NightSessionEndOfNightModeResting {
		return false
	}
	for _, cue := range payload.EndOfNightCues() {
		if cue.Role == config.NightSessionCueRoleLighting && cue.FadeDurationMs != nil {
			return false
		}
	}
	return true
}

// nightEnterRestingCues picks the cues and blackout hold for entering
// resting: enterEndOfNight's after the final show, enterResting otherwise.
func nightEnterRestingCues(rec store.NightSessionRecord, payload config.NightSessionPayload) (phase string, cues []config.NightSessionCue, blackoutMs int) {
	if !rec.FinalShowRequested {
		return nightPhaseEnterResting, payload.EnterResting.Cues, payload.EnterResting.BlackoutAfterShowMs
	}
	phase = nightPhaseEnterResting
	if payload.EndOfNightMode() == config.NightSessionEndOfNightModeCustom {
		phase = nightPhaseEnterEndOfNight
	}
	return phase, payload.EndOfNightCues(), payload.EndOfNightBlackoutAfterShowMs()
}

// nightRestingStarted reports that the playlist this transition starts was
// already sent, or that a restart found FPP playing it.
func (h *handlers) nightRestingStarted(ctx context.Context, now time.Time, rec store.NightSessionRecord, payload config.NightSessionPayload) bool {
	if anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON); has && !anchor.DispatchedAt.IsZero() {
		return true
	}
	if rec.FinalShowRequested {
		return h.nightFoundPlaying(ctx, now, rec, nightAnchorPurposeRestingRepeat, payload.Resting.FPPInstanceID, payload.Resting.EndOfNightPlaylist)
	}
	return h.nightFoundPlaying(ctx, now, rec, nightAnchorPurposeRestingOneShot, payload.Resting.FPPInstanceID, payload.Resting.Playlist)
}

func (h *handlers) nightAdvanceTransitionToResting(ctx context.Context, now time.Time, rec store.NightSessionRecord) {
	payload, err := h.getPinnedNightSessionPayload(ctx, rec)
	if err != nil {
		h.logWarn("night loop: failed to read pinned night.session payload", "sessionId", rec.ID, "error", err)
		return
	}
	// A deferred shutdown outranks entry into resting: the show it was
	// waiting on has finished, so nothing else starts and the resting
	// fade-up cues never run.
	if rec.ShutdownIntent != "" {
		h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
			cur.State = nightStateFadingOut
			cur.StateEnteredAt = now
			cur.ArmedShowID = ""
			cur.ShowCommitted = false
			cur.ContentAnchorJSON = ""
			cur.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateInvalid, Reason: "A shutdown was requested during the final show, so end of night resting was not started."})
			return cur
		})
		return
	}

	// §7.2's fade-up cues run independently of the resting-playlist restart
	// below: unlike enter-show, no atomic commit boundary or barrier gates
	// entry into resting on their outcome (RESTING-MODE.md §7.2's ordering
	// note: "show completion remains the authoritative anchor").
	// Once resting has started, dimming to dark would black out what is on.
	if !h.nightRestingStarted(ctx, now, rec, payload) {
		h.nightLightsFadeInDark(ctx, now, rec, payload)
	}
	phase, cues, holdMs := nightEnterRestingCues(rec, payload)
	h.nightAdvanceCueList(ctx, now, rec, rec.StateEnteredAt, phase, cues, payload)

	hold := time.Duration(holdMs) * time.Millisecond
	if now.Sub(rec.StateEnteredAt) < hold {
		return
	}
	// Resting starts once the lights and projections are dark, or the cap passed; a later tick re-checks.
	if anchor, has := decodeNightContentAnchor(rec.ContentAnchorJSON); (!has || anchor.DispatchedAt.IsZero()) && !h.nightRestingDarkSettled(now, rec, payload) {
		return
	}

	if rec.FinalShowRequested {
		anchor, ready, changed := h.nightEnsureAnchor(ctx, now, rec, nightAnchorPurposeRestingRepeat, payload.Resting.FPPInstanceID, payload.Resting.EndOfNightPlaylist, payload.Resting.EndOfNightRepeat, 0, fppIfBusyRefuse)
		if !anchor.DispatchedAt.IsZero() {
			h.nightLightsFadeIn(ctx, now, rec, payload)
			if nightEndOfNightNeedsLightsRestore(payload) {
				h.nightLightsRestore(ctx, now, rec, payload, "end-of-night")
			}
		}
		if !changed {
			return
		}
		if !ready {
			h.nightCommitAnchor(ctx, now, rec, anchor, nightBoundary{State: nightBoundaryStateUnknown, Reason: anchor.Source})
			return
		}
		h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
			cur.State = nightStateEndOfNightResting
			cur.StateEnteredAt = now
			cur.ContentAnchorJSON = encodeNightContentAnchor(anchor)
			cur.BoundaryJSON = encodeNightBoundary(nightBoundary{State: nightBoundaryStateNone, Reason: "End of night resting runs until the night is faded out."})
			return cur
		})
		return
	}

	res := nightResolveFSEQDuration(ctx, h.deps, h.deps.Assets, payload.Show, payload.Resting.TimelineAsset)
	if res.Reason != "" {
		h.nightLogSequenceFileCause(rec, res)
		h.nightCommitBoundary(ctx, now, rec, nightBoundary{State: nightBoundaryStateInvalid, Reason: res.Reason})
		return
	}
	anchor, ready, changed := h.nightEnsureAnchor(ctx, now, rec, nightAnchorPurposeRestingOneShot, payload.Resting.FPPInstanceID, payload.Resting.Playlist, false, res.DurationMS, fppIfBusyRefuse)
	if !anchor.DispatchedAt.IsZero() {
		h.nightLightsFadeIn(ctx, now, rec, payload)
	}
	if !changed {
		return
	}
	if !ready {
		h.nightCommitAnchor(ctx, now, rec, anchor, nightBoundary{State: nightBoundaryStateUnknown, Reason: anchor.Source})
		return
	}
	boundary := deriveNightBoundary(anchor)
	h.nightCommit(ctx, now, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
		cur.State = nightStateRestingIntershow
		cur.StateEnteredAt = now
		cur.ContentAnchorJSON = encodeNightContentAnchor(anchor)
		cur.BoundaryJSON = encodeNightBoundary(boundary)
		return cur
	})
}

// nightEnsureAnchor is this file's one dispatch/observe primitive. Given
// rec's current ContentAnchorJSON, it either (a) finds a matching,
// already-complete anchor and returns it unchanged; (b) finds a matching,
// dispatched-but-not-yet-observed anchor (DispatchedAt set, ObservedAt
// zero - including one nightInvalidateAnchor just reset) and polls
// EXISTING evidence for it to complete, without dispatching again; or (c)
// dispatches ONE startPlaylist call and folds in whatever evidence is
// available once dispatchFPPCommand's own bounded confirmation returns.
// After a restart, a playlist FPP is already playing is adopted instead of (c).
//
// changed reports whether the caller must persist a new anchor value;
// ready reports whether that anchor now carries post-dispatch observed
// evidence and is safe to derive a boundary from.
func (h *handlers) nightEnsureAnchor(ctx context.Context, now time.Time, rec store.NightSessionRecord, purpose, instanceID, playlist string, repeat bool, durationMS int64, ifBusy string) (anchor nightContentAnchor, ready, changed bool) {
	cur, has := decodeNightContentAnchor(rec.ContentAnchorJSON)
	matches := has && cur.Purpose == purpose && cur.Playlist == playlist

	if matches && !cur.DispatchedAt.IsZero() {
		if !cur.ObservedAt.IsZero() {
			return cur, true, false
		}
		obs := nightObservePlayback(ctx, h.deps.Observations, instanceID, cur.DispatchedAt, now)
		if obs.Current && obs.Status == fppStatusValuePlaying && obs.Playlist == playlist {
			if nightFillAnchorFromObservation(ctx, h.deps.Observations, instanceID, obs, cur.DispatchedAt, now, &cur) {
				return cur, true, true
			}
		}
		sent := cur
		sent.DispatchedAt = h.nightNotBeforeStart(cur.DispatchedAt)
		if nightStartUnconfirmed(sent, now) {
			h.nightDegradeSession(ctx, now, rec, nightDegradedReason(nightDegradedStartUnconfirmFact, instanceID, playlist))
		}
		return cur, false, false
	}

	// The previous process may have stopped after its start reached FPP and
	// before it saved the anchor. The playlist is adopted, not started again.
	if h.nightFoundPlaying(ctx, now, rec, purpose, instanceID, playlist) {
		found := nightContentAnchor{Purpose: purpose, FPPInstanceID: instanceID, Playlist: playlist, DurationMS: durationMS, RepeatMode: repeat, DispatchedAt: h.nightLoopStartedAt}
		obs := nightObservePlayback(ctx, h.deps.Observations, instanceID, found.DispatchedAt, now)
		ready := nightFillAnchorFromObservation(ctx, h.deps.Observations, instanceID, obs, found.DispatchedAt, now, &found)
		return found, ready, true
	}

	// A prior attempt was refused before reaching the wire. A terminal
	// refusal is not retried; a transient one waits out its backoff and
	// degrades the session once it has been failing for the whole window.
	if matches && !cur.AttemptedAt.IsZero() {
		switch {
		case cur.RefusalTerminal:
			return cur, false, false
		case now.Sub(h.nightNotBeforeStart(cur.FirstAttemptAt)) >= nightDispatchRetryWindow:
			h.nightDegradeSession(ctx, now, rec, nightDegradedReason(nightDegradedStartFailedFact, playlist, instanceID))
			return cur, false, false
		case now.Sub(cur.AttemptedAt) < nightDispatchRetryBackoff:
			return cur, false, false
		}
	}

	issuer := nightControllerIssuer(rec)
	if nightAttributionMissing(rec) {
		// The dispatch still happens: refusing it would leave the show in
		// whatever state a restart found. The gap is recorded instead.
		h.nightMarkAttributionDegraded(ctx, now, rec)
	}

	// idemKey mints a fresh key per tick that reaches this branch (which
	// only happens once per purpose/cycle in the ordinary path, since a
	// successful or refused dispatch persists DispatchedAt and the branch
	// above then owns it): it protects against this ONE call being
	// retried internally, not against a second tick redispatching - a
	// failed dispatch (err != nil, nothing persisted) legitimately mints
	// a new key and retries on a later tick.
	idemKey := nightStartKey(rec, purpose, now)
	stops := h.nightStops()
	stopsBefore := stops.count.Load()
	stopped := func() bool { return stops.count.Load() != stopsBefore }
	if !h.nightSessionUnchanged(ctx, rec) {
		return nightContentAnchor{}, false, false
	}
	outcome, problem, err := h.dispatchFPPCommand(ctx, now, FPPCommandInput{
		InstanceID:                  instanceID,
		Action:                      "startPlaylist",
		Params:                      map[string]any{"playlist": playlist, "repeat": repeat, "ifBusy": ifBusy},
		IdempotencyKey:              idemKey,
		Issuer:                      issuer,
		NeverWithholdOnAuditFailure: true,
		withdrawn:                   stopped,
	})
	if err == nil && problem == nil && outcome.DispatchedAt == nil && stopped() {
		return nightContentAnchor{}, false, false
	}
	if err != nil {
		h.logWarn("night loop: dispatch startPlaylist failed", "sessionId", rec.ID, "instanceId", instanceID, "error", err)
		return nightContentAnchor{}, false, false
	}

	// Nothing reached FPP, either because a guard refused it or because
	// the host did not accept the request. DispatchedAt stays zero so the
	// branch above keeps retrying under this same purpose rather than
	// treating it as a dispatch whose evidence merely has not arrived.
	if problem != nil || outcome.DispatchFailed {
		reason := fmt.Sprintf("The request to start playlist %s did not reach FPP %s. Trying again.", playlist, instanceID)
		cause := outcome.OutcomeReason
		terminal := false
		if problem != nil {
			cause = problem.Detail
			terminal = nightRefusalIsTerminal(problem)
			switch {
			case terminal:
				reason = fmt.Sprintf("Playlist %s cannot be started on FPP %s. Check the night definition.", playlist, instanceID)
			case problem.Type == ProblemTypeFPPStartPlaylistBusy:
				playing := nightObservePlayback(ctx, h.deps.Observations, instanceID, time.Time{}, now).Playlist
				reason = fmt.Sprintf("FPP %s is playing %s, so playlist %s was not started. Trying again.", instanceID, playing, playlist)
				if playing == "" {
					reason = fmt.Sprintf("FPP %s is busy, so playlist %s was not started. Trying again.", instanceID, playlist)
				}
			default:
				reason = fmt.Sprintf("FPP %s is not reporting, so playlist %s was not started. Trying again.", instanceID, playlist)
			}
		}
		// The only line this window gets: every tick this dispatch spends
		// backing off (nightDispatchRetryBackoff, checked above on a later
		// tick) writes nothing further, so an operator watching the log
		// has only this one line to learn the launch did not happen on
		// time and why.
		if terminal {
			h.logWarn("night loop: startPlaylist was refused and will not be retried", "sessionId", rec.ID, "purpose", purpose, "instanceId", instanceID, "playlist", playlist, "reason", cause)
		} else {
			h.logWarn("night loop: startPlaylist did not launch on this attempt; retrying after a backoff", "sessionId", rec.ID, "purpose", purpose, "instanceId", instanceID, "playlist", playlist, "reason", cause, "backoffMs", nightDispatchRetryBackoff.Milliseconds())
		}
		next := nightContentAnchor{
			Purpose: purpose, FPPInstanceID: instanceID, Playlist: playlist,
			DurationMS: durationMS, RepeatMode: repeat,
			FirstAttemptAt: now, AttemptedAt: now,
			RefusalTerminal: terminal,
			Source:          reason,
		}
		if matches && !cur.FirstAttemptAt.IsZero() {
			next.FirstAttemptAt = cur.FirstAttemptAt
		}
		return next, false, true
	}

	dispatchedAt := now
	if outcome.DispatchedAt != nil {
		dispatchedAt = *outcome.DispatchedAt
	}
	next := nightContentAnchor{Purpose: purpose, FPPInstanceID: instanceID, Playlist: playlist, DurationMS: durationMS, RepeatMode: repeat, DispatchedAt: dispatchedAt}
	if outcome.Outcome == "confirmed" {
		obs := nightObservePlayback(ctx, h.deps.Observations, instanceID, dispatchedAt, now)
		if obs.Current {
			if nightFillAnchorFromObservation(ctx, h.deps.Observations, instanceID, obs, dispatchedAt, now, &next) {
				return next, true, true
			}
		}
	}
	next.Source = outcome.OutcomeReason
	return next, false, true
}

// nightFillAnchorFromObservation completes anchor's observed half from
// obs, using the POSITION signal's own CollectedAt as ObservedAt rather
// than the status signal's - the two are read independently and can
// disagree (finding: a 40s-old position paired with a fresh status
// reading armed a boundary 40s late while reporting "armed"). Refuses
// (returns false) when no position evidence is current at all, or when
// the status and position observations' own CollectedAt differ by more
// than nightAnchorEvidenceTolerance - either way the caller keeps polling
// rather than anchor from mismatched evidence.
func nightFillAnchorFromObservation(ctx context.Context, lister ObservationLister, instanceID string, obs nightPlaybackObservation, notBefore, now time.Time, anchor *nightContentAnchor) bool {
	if !obs.PositionMSCurrent && !obs.PositionCurrent {
		return false
	}
	statusCollectedAt, sOK := nightResolveCollectedAt(ctx, lister, instanceID, fppStatusSignal, notBefore, now)
	positionCollectedAt, pOK := nightResolvePositionCollectedAt(ctx, lister, instanceID, notBefore, now)
	if !sOK || !pOK {
		return false
	}
	diff := statusCollectedAt.Sub(positionCollectedAt)
	if diff < 0 {
		diff = -diff
	}
	if diff > nightAnchorEvidenceTolerance {
		return false
	}
	anchor.ObservedAt = positionCollectedAt
	anchor.Item = obs.Item
	anchor.PositionSeconds = obs.PositionSeconds
	anchor.PositionMS, anchor.PositionMSKnown = obs.PositionMS, obs.PositionMSCurrent
	anchor.RepeatMode = obs.RepeatMode
	return true
}

// nightLogSequenceFileCause logs the error behind a resting sequence file
// message. The message itself never carries it.
func (h *handlers) nightLogSequenceFileCause(rec store.NightSessionRecord, res nightAssetFSEQDurationResult) {
	if res.Cause != nil {
		h.logWarn("night loop: the resting sequence file could not be used", "sessionId", rec.ID, "cycle", rec.Cycle, "file", res.Filename, "error", res.Cause)
	}
}
