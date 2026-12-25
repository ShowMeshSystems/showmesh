package audio

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
)

// FadeState is a session's retained fade-progress state
// (SessionSnapshot.FadeState), reporting-only like timingKnown and
// fadePending: three values because a boolean cannot distinguish "just
// completed" from "never started".
type FadeState string

const (
	FadeStateNone       FadeState = "none"
	FadeStateInProgress FadeState = "in_progress"
	FadeStateComplete   FadeState = "complete"
)

// PersistedSession is one session's durable record: everything
// [Manager.RestoreAll] needs to rebuild a [Session], including its
// [pkgaudio.RevisionState] and every invocation's already-produced
// outcome, so a redelivered command arriving after a restart is answered
// from this record rather than re-executed.
type PersistedSession struct {
	ID              pkgaudio.SessionID
	Desired         pkgaudio.SessionDesiredState
	Revision        pkgaudio.Revision
	Decisions       map[pkgaudio.InvocationID]pkgaudio.RevisionDecision
	ExecutedResults map[pkgaudio.InvocationID]pkgaudio.OutcomeResult

	// SessionState is this session's last known state at the point of
	// the last persist. CurrentIndex/CurrentItemID/Bookmark locate the
	// current playlist item; Bookmark is nil unless a discontinuity
	// paused it at a specific position.
	SessionState  pkgaudio.State
	CurrentIndex  int
	CurrentItemID string
	Bookmark      *pkgaudio.Bookmark

	// Muted records an operator-issued audio.output.mute still in
	// effect. There is no separate restore-target field: the gain
	// audio.output.unmute applies is derived fresh from Desired.Gain
	// (the configured gain) and DuckedByAll at unmute time, never a
	// value captured once and carried forward.
	Muted bool

	// DuckedByAll is every session whose duck mix policy is currently
	// suppressing this session's gain — a set, not a single id, because
	// two overlapping announcements ducking the same background session
	// must both release it before gain is restored. Empty means this
	// session is not ducked. This is the restore-exactly-once guard
	// across a restart: a restore removes and persists, so a repeated or
	// racing restore attempt finds the id already absent and does
	// nothing (see [Manager.removeDuckerLocked]). As with Muted, the
	// restored gain is derived fresh, not carried in a second field.
	DuckedByAll []pkgaudio.SessionID

	// InterruptedByAll is every session whose interrupt mix policy is
	// currently suspending this session — the same set/restore shape as
	// DuckedByAll, but for a full suspend rather than a gain reduction.
	// The position to resume from is this record's own Bookmark, captured
	// exactly as a commanded Pause captures it; no separate field is
	// needed to remember it.
	InterruptedByAll []pkgaudio.SessionID

	// Fault, FaultReason, and FaultAt are the last engine fault reported
	// against this session (AUDIO-ENGINE section 11.4), FaultNone when
	// none is in effect. Persisted so a fault survives a restart instead
	// of silently clearing itself.
	Fault       pkgaudio.SessionFault
	FaultReason string
	FaultAt     time.Time

	// LastProbe is the most recent [ProbeAsset] result for this session's
	// current item — the asset probe evidence the retained observation
	// surface reports.
	LastProbe MediaItemResult

	// FadePending, FadeInvocation, and FadeState mirror the identically
	// named Session fields: a crash mid-fade must not lose track of the
	// pending invocation or leave [Manager.watchTick] unable to ever
	// resolve it. Without these, a restart drops back to
	// fadePending=false regardless of desired.Fade still describing an
	// in-flight ramp, so the dispatching invocation's cached "not yet
	// complete" outcome would never be corrected to a terminal one.
	FadePending    bool
	FadeInvocation pkgaudio.InvocationID
	FadeState      FadeState

	// GapKnown, Gap, GapReason, and GapObservedAt mirror the identically
	// named Session fields — the last measured (or explicitly unmeasured)
	// inter-item gap, so a restart does not silently forget genuine
	// evidence collected before it.
	GapKnown      bool
	Gap           time.Duration
	GapReason     string
	GapObservedAt time.Time

	// ScheduleActive, ScheduleItemStartAt, and ScheduleItemIndex are the
	// minimum evidence [Manager.restoreItemScheduleLocked] needs to
	// rebuild s.schedule (ADR-049 decision 8) after a restart: whether a
	// schedule was running at all, its current item's own scheduled start
	// instant T_i on the media clock, and that item's index, checked
	// against CurrentIndex before use. ScheduleItemStartAt/Index are
	// meaningful only when ScheduleActive is true.
	ScheduleActive      bool
	ScheduleItemStartAt time.Time
	ScheduleItemIndex   int

	// ScheduleClock names the media clock the schedule's instants were
	// read on, and TimelineT0/TimelineStartPosition are the running
	// timeline's own anchor. Nil and false in a record written before a
	// restart could rejoin on the schedule; see restorerejoin.go.
	ScheduleClock         *ScheduleClockIdentity
	TimelineActive        bool
	TimelineT0            time.Time
	TimelineStartPosition time.Duration

	// CollectedAt is when this snapshot's own fields were captured --
	// distinct from ObservedAt, which is specifically Position's engine
	// evidence time and is zero whenever PositionKnown is false. Always
	// set, so a reader can always tell this evidence's age.
	CollectedAt time.Time

	// Stale is true when this is [Session.staleFallbackSnapshot]'s
	// last-known fallback, not fresh evidence from this report tick.
	// Fault/FaultReason are never rewritten to carry this: they answer
	// "what is wrong with the session"; Stale/CollectedAt answer "how
	// old is this evidence" -- two different axes, never collapsed.
	Stale bool
}

// SessionStore is the session layer's durability boundary — enough of
// every session to rebuild it after a restart. An in-memory-only
// guarantee is no guarantee: the restart is exactly the case this
// exists for.
type SessionStore interface {
	Save(id pkgaudio.SessionID, rec PersistedSession) error
	Load(id pkgaudio.SessionID) (PersistedSession, bool, error)
	Delete(id pkgaudio.SessionID) error
	List() ([]pkgaudio.SessionID, error)

	// ListCorrupt reports every persisted record List could not decode
	// well enough to recover a session id from — a malformed or
	// truncated file — so [Manager.RestoreAll] can raise retained fault
	// evidence for it instead of List silently omitting it
	// from the ids it returns, which is indistinguishable from "this
	// session was never persisted at all."
	ListCorrupt() ([]CorruptSessionRecord, error)
}

// CorruptSessionRecord names one persisted record [SessionStore.List]
// could not decode. Filename, not a session id, is the identifying
// evidence here: a malformed file may not even contain a readable id.
type CorruptSessionRecord struct {
	Filename string
	Reason   string
}

// Session is one authoritative playback session: desired state, its
// [pkgaudio.RevisionState], and the engine handle currently backing it,
// if any. All mutation goes through [Manager]'s dispatch methods, which
// hold session.mu for the duration of one command.
type Session struct {
	id       pkgaudio.SessionID
	mgr      *Manager
	mu       sync.Mutex
	revState *pkgaudio.RevisionState

	desired         pkgaudio.SessionDesiredState
	executedResults map[pkgaudio.InvocationID]pkgaudio.OutcomeResult
	// executedOrder is executedResults' insertion order, oldest first —
	// what [Session.rememberExecutedResultLocked] evicts against. See
	// [maxRetainedInvocations].
	executedOrder []pkgaudio.InvocationID

	state         pkgaudio.State
	handle        EngineHandle
	handleLoaded  bool
	currentIndex  int
	currentItemID string
	bookmark      *pkgaudio.Bookmark

	// loadedIdentity is the item identity (see [itemIdentity]) the engine
	// handle currently in s.handle was actually [Session.prepareLocked]
	// against. It is compared against the CURRENT item's identity before
	// any path (chiefly [Manager.Start]) would otherwise skip repreparing
	// just because handleLoaded is true: desired state can change between
	// a Prepare and a Start (a new Apply landing a different media or
	// playlist item at the same index/id), and handleLoaded alone cannot
	// tell that the loaded content is now stale.
	loadedIdentity string

	// timingKnown is false immediately after any discontinuity (pause,
	// seek, restart, media change) until a fresh post-dispatch
	// observation resolves it. It is reporting-only state, never used to
	// gate a transition.
	timingKnown bool

	// fadePending is true from the moment audio.gain.fade dispatches a
	// fade until [Manager.watchTick] observes it complete. Reporting-only,
	// like timingKnown: it never gates a transition. fadeInvocation is the
	// invocation that dispatched it, so the eventual completion (or
	// unconfirmable non-completion) can be written back onto that exact
	// invocation's cached [pkgaudio.OutcomeResult] — see
	// [Session.checkFadeCompletionLocked].
	fadePending    bool
	fadeInvocation pkgaudio.InvocationID

	// fadeDispatchedTarget is the gain [Session.startFadeLocked] actually
	// told the engine to ramp toward, which is the CURRENT effective
	// gain at dispatch time, not necessarily the fade's own configured
	// target: a fade dispatched while suppressed ramps toward the
	// suppressed gain instead. [Session.checkFadeCompletionLocked] judges
	// completion against this, not against a value recomputed later,
	// because a mute or a duck landing mid-fade drives the engine to a
	// NEW gain via SetGain (see [Session.applyEffectiveGainLocked]),
	// which cancels the ramp partway. Judging the cancelled fade against
	// whatever effectiveGainLocked returns after that would compare the
	// engine's evidence to the wrong question and report a cancelled
	// fade as having completed. Not persisted: a restart takes the
	// fadeHandleNeverFaded path instead, which never reads this field.
	fadeDispatchedTarget pkgaudio.Gain

	// fadeHandleNeverFaded marks a fadePending inherited from disk onto a
	// handle that was never given that fade. Such a handle reports
	// FadeActive false from the moment it loads, which is otherwise
	// indistinguishable from a fade that just completed.
	fadeHandleNeverFaded bool

	// fadeState is fadePending's reporting-only companion: it additionally
	// distinguishes a fade that just completed from one that never
	// started, which fadePending's own true-to-false transition cannot —
	// by the time a caller reads fadePending as false, "just completed"
	// and "never started" already look identical. See [FadeState].
	fadeState FadeState

	muted bool

	// delayMuted holds this session at zero gain while a weather delay starts.
	// delayMutedHandle is the last handle it silenced, guarded by mu. Neither
	// is persisted: a restart ends the mute.
	delayMuted       atomic.Bool
	delayMutedHandle EngineHandle

	duckedByAll map[pkgaudio.SessionID]struct{}

	// interruptedByAll is every session whose interrupt mix policy is
	// currently suspending this session — see [PersistedSession.
	// InterruptedByAll].
	interruptedByAll map[pkgaudio.SessionID]struct{}

	fault       pkgaudio.SessionFault
	faultReason string
	faultAt     time.Time
	lastProbe   MediaItemResult

	// freezeCleanSince is when watchTick first saw a clean (Reason == "")
	// observation after a FaultFreeze; zero while stalled or while no
	// freeze is latched. See [Session.clearRecoveredFreezeLocked].
	freezeCleanSince time.Time

	// ltcClaimState and ltcClaimReason are this session's own standing
	// relationship to this node's one LTC run (audio_session.ltc.claim.
	// state/.reason) — set only by [Manager.startLTCLocked]'s and
	// [Manager.stopLTCLocked]'s own claim/release calls, never inferred
	// from Fault or State. See [LTCClaimState]'s own doc comment for why
	// this exists.
	ltcClaimState  LTCClaimState
	ltcClaimReason string

	// lastObservedAt is when [Engine.Observe] (or an equivalent
	// state-changing call) last returned a genuine reading, engine-clock
	// time — never the coordinator's or this process's own wall-clock
	// "now". Zero means no engine evidence has ever been collected for
	// this session. The retained observation surface reports position
	// against this, never against the time it happens to be read.
	lastObservedAt time.Time

	// gapKnown, gap, gapReason, and gapObservedAt are the measured
	// interval between the previous playlist item's natural completion
	// and this item's confirmed start — never derived from a requested
	// transition or an item duration. gapReason is set whenever gapKnown
	// is false, stating why (first item, no advance yet, a forced
	// advance, or a session that is stopped), and is otherwise the one
	// path this package never lets read as a fabricated zero. See
	// [Session.setGapKnownLocked] and [Session.setGapUnknownLocked].
	gapKnown      bool
	gap           time.Duration
	gapReason     string
	gapObservedAt time.Time

	// prerollLatency is how long this session's most recent successful
	// [Manager.Prepare] spent opening, decoding and prerolling the
	// current item, and prerollKnown is false until one has succeeded.
	// It is measured evidence about THIS node and this asset, so it is
	// never carried across a media change or reported as a default: a
	// coordinator choosing a start instant from a fabricated preroll
	// would schedule a T0 the node cannot meet.
	prerollLatency time.Duration
	prerollKnown   bool

	// timeline is this session's scheduled-playback state, non-nil only
	// while it is running against a T0 an audio.session.start actually
	// carried and this node's clock provider was locked enough to honour.
	// Its T0 is persisted with the clock it was read on, so a restart
	// rejoins against it only once that clock is shown to be the same
	// one. See timeline.go and restorerejoin.go.
	timeline *timeline

	// scheduleClock is the media clock schedule's instants were read on,
	// nil when the provider did not name its grandmaster at the start.
	scheduleClock *ScheduleClockIdentity

	// schedule is this session's ADR-049 decision 8 item-boundary state:
	// non-nil only while playing under a schedule a scheduled Start or
	// Resume actually established. Unlike timeline, it survives an
	// ordinary item-to-item advance (re-anchored to the new item each
	// time) rather than being cleared by [Session.releaseEngineLocked] --
	// it is cleared explicitly at genuine schedule-ending points: Pause,
	// Stop, Clear, Seek, a forced Advance, an engine rebind, and an
	// unscheduled (re)start. Its own T_i and item index are persisted
	// (PersistedSession.ScheduleItemStartAt/ScheduleItemIndex), unlike
	// timeline: a restart must rebuild this instead of silently dropping
	// ADR-049 decision 8 for a restored session. See itemschedule.go and
	// [Manager.restoreItemScheduleLocked].
	schedule *itemSchedule

	// stage is the playlist's successor item, prepared ahead of
	// schedule's own boundary so a scheduled item change need not pay
	// prepare latency at the boundary itself. Nil until staging begins,
	// cleared alongside schedule. See itemschedule.go.
	stage *itemStage

	// lastSnapshot is the most recent [SessionSnapshot] this session
	// itself successfully built, via [Session.snapshotLocked]. Read
	// lock-free by [Session.snapshotWithBudget] when it could not
	// acquire s.mu within [snapshotLockBudget]. An atomic pointer,
	// not a plain field, precisely because that read must never take
	// s.mu itself (that is the whole case it exists to survive). Nil
	// until this session's first successful snapshot.
	lastSnapshot atomic.Pointer[SessionSnapshot]
}

// sortedSessionIDsLocked returns set's members as a deterministically
// ordered slice, for [PersistedSession.DuckedByAll] and
// [PersistedSession.InterruptedByAll]. Caller holds s.mu.
func sortedSessionIDsLocked(set map[pkgaudio.SessionID]struct{}) []pkgaudio.SessionID {
	if len(set) == 0 {
		return nil
	}
	out := make([]pkgaudio.SessionID, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// primaryDuckedByLocked picks one member of set for
// [SessionSnapshot.DuckedBy]'s single-value report — the wire format
// (pkg/mqttproto) still reports one ducking session, so this is advisory
// ("ducked by at least this one"), never the full membership; Ducked is
// what tells a caller ducking is in effect at all. The choice is
// deterministic (lowest id) so it does not flap between report calls
// while the same set is unchanged. Caller holds s.mu.
func primaryDuckedByLocked(set map[pkgaudio.SessionID]struct{}) pkgaudio.SessionID {
	var best pkgaudio.SessionID
	first := true
	for id := range set {
		if first || id < best {
			best, first = id, false
		}
	}
	return best
}

// gapReasonNeverAdvanced is the default gap reason for a session that has
// never run [Session.advanceLocked] to a successor item — a first item and
// a session that never advanced report this identically, since neither
// has a predecessor completion to measure against.
const gapReasonNeverAdvanced = "No playlist advance has happened yet."

// The reasons a session states when no item gap exists to measure, as
// opposed to a gap that should have been measured and was not.
const (
	gapReasonStopped       = "This session is stopped."
	gapReasonCleared       = "This session was cleared."
	gapReasonNoPlaylist    = "This session has no playlist."
	gapReasonPlaylistEnded = "The playlist ended with no next item."
	gapReasonForcedAdvance = "The last advance was forced by an operator, so there is no gap to measure."
)

// legacyGapReasons maps the wording a session persisted before these
// reasons were sentences onto today's, so a restored session classifies.
var legacyGapReasons = map[string]string{
	"no playlist advance has occurred yet":                          gapReasonNeverAdvanced,
	"session is stopped":                                            gapReasonStopped,
	"session was cleared":                                           gapReasonCleared,
	"session has no playlist to measure a gap within":               gapReasonNoPlaylist,
	"playlist ended with no successor item":                         gapReasonPlaylistEnded,
	"advance was operator-forced, not driven by natural completion": gapReasonForcedAdvance,
}

// stateExpectsLoadedHandle reports whether a session in state should hold
// a loaded engine handle. Only the states that can rest with nothing
// loaded are exempt, so a new state counts as expecting one.
func stateExpectsLoadedHandle(state pkgaudio.State) bool {
	switch state {
	case pkgaudio.StateUnknown, pkgaudio.StateReady, pkgaudio.StatePreparing,
		pkgaudio.StateStopped, pkgaudio.StateCompleted, pkgaudio.StateFailed:
		return false
	}
	return true
}

// gapSubjectAbsent reports whether reason says no item gap exists.
func gapSubjectAbsent(reason string) bool {
	switch reason {
	case gapReasonNeverAdvanced, gapReasonStopped, gapReasonCleared,
		gapReasonNoPlaylist, gapReasonPlaylistEnded, gapReasonForcedAdvance:
		return true
	}
	return false
}

func newSession(id pkgaudio.SessionID, mgr *Manager) *Session {
	return &Session{
		id:              id,
		mgr:             mgr,
		revState:        pkgaudio.NewRevisionState(id),
		executedResults: make(map[pkgaudio.InvocationID]pkgaudio.OutcomeResult),
		state:           pkgaudio.StateUnknown,
		currentIndex:    -1,
		fault:           pkgaudio.FaultNone,
		fadeState:       FadeStateNone,
		gapReason:       gapReasonNeverAdvanced,
	}
}

// setGapKnownLocked records a genuine inter-item gap measurement: gap is
// the interval between the predecessor's completion evidence and the
// successor's confirmed start evidence, at is the successor's own
// engine-clock evidence time. Caller holds s.mu.
func (s *Session) setGapKnownLocked(gap time.Duration, at time.Time) {
	s.gapKnown = true
	s.gap = gap
	s.gapReason = ""
	s.gapObservedAt = at
}

// setGapUnknownLocked records that no gap measurement is available for
// this session's current playlist position, with reason stated rather
// than defaulting the value to zero. Caller holds s.mu.
func (s *Session) setGapUnknownLocked(reason string) {
	s.gapKnown = false
	s.gap = 0
	s.gapReason = reason
	s.gapObservedAt = time.Time{}
}

// maxRetainedInvocations bounds how many invocation decisions/results one
// session retains and persists: unbounded growth here means
// unbounded disk growth and an unbounded reload cost on every restart,
// for history nothing legitimate consults past a client's own retry
// window. [Session.rememberExecutedResultLocked] evicts the oldest entry
// once this is exceeded. This is safe even for a genuinely late replay
// of an evicted invocation: [pkgaudio.RevisionState.Apply] refuses ANY
// invocation, seen or not, whose requested revision is not the session's
// current one, so an evicted invocation's replay is refused as stale
// rather than silently re-executed — eviction can only drop the CACHED
// ANSWER, never the safety property that answer existed to shortcut.
const maxRetainedInvocations = 200

// rememberExecutedResultLocked records result for invocation, evicting
// the oldest tracked invocation once s.executedResults would exceed
// [maxRetainedInvocations]. Overwriting an ALREADY-tracked invocation
// (checkFadeCompletionLocked resolving a fade's terminal outcome onto
// the same invocation GainFade already recorded) is not growth and never
// evicts anything. Caller holds s.mu.
func (s *Session) rememberExecutedResultLocked(invocation pkgaudio.InvocationID, result pkgaudio.OutcomeResult) {
	if _, existed := s.executedResults[invocation]; existed {
		s.executedResults[invocation] = result
		return
	}
	s.executedResults[invocation] = result
	s.executedOrder = append(s.executedOrder, invocation)
	for len(s.executedOrder) > maxRetainedInvocations {
		oldest := s.executedOrder[0]
		s.executedOrder = s.executedOrder[1:]
		delete(s.executedResults, oldest)
	}
}

// retainedDecisionsLocked returns s.revState's own decisions filtered
// down to exactly the invocations [Session.rememberExecutedResultLocked]'s
// eviction still keeps in s.executedResults, so the persisted record's
// two invocation-keyed maps never disagree about which invocations
// survived. [pkgaudio.RevisionState] itself has no bound of its own
// (out of this package's scope to change); this is the boundary this
// package DOES own, applied at the one place a session's record is ever
// written to disk.
func (s *Session) retainedDecisionsLocked() map[pkgaudio.InvocationID]pkgaudio.RevisionDecision {
	all := s.revState.Decisions()
	out := make(map[pkgaudio.InvocationID]pkgaudio.RevisionDecision, len(s.executedResults))
	for id := range s.executedResults {
		if d, ok := all[id]; ok {
			out[id] = d
		}
	}
	return out
}

// persistedLocked snapshots s for [SessionStore.Save]. Caller holds s.mu.
func (s *Session) persistedLocked() PersistedSession {
	rec := PersistedSession{
		ID:               s.id,
		Desired:          s.desired,
		Revision:         s.revState.Current(),
		Decisions:        s.retainedDecisionsLocked(),
		ExecutedResults:  s.executedResults,
		SessionState:     s.state,
		CurrentIndex:     s.currentIndex,
		CurrentItemID:    s.currentItemID,
		Bookmark:         s.bookmark,
		Muted:            s.muted,
		DuckedByAll:      sortedSessionIDsLocked(s.duckedByAll),
		InterruptedByAll: sortedSessionIDsLocked(s.interruptedByAll),
		Fault:            s.fault,
		FaultReason:      s.faultReason,
		FaultAt:          s.faultAt,
		LastProbe:        s.lastProbe,
		FadePending:      s.fadePending,
		FadeInvocation:   s.fadeInvocation,
		FadeState:        s.fadeState,
		GapKnown:         s.gapKnown,
		Gap:              s.gap,
		GapReason:        s.gapReason,
		GapObservedAt:    s.gapObservedAt,
	}
	if s.schedule != nil {
		rec.ScheduleActive = true
		rec.ScheduleItemStartAt = s.schedule.itemStartAt
		rec.ScheduleItemIndex = s.schedule.itemIndex
		rec.ScheduleClock = s.scheduleClock
		if s.timeline != nil {
			rec.TimelineActive = true
			rec.TimelineT0 = s.timeline.t0
			rec.TimelineStartPosition = s.timeline.startPosition
		}
	}
	return rec
}

// persistLocked saves s's current state and reports whether the save
// succeeded. Most callers (advanceLocked, checkFadeCompletionLocked, the
// mix.go duck helpers, ...) intentionally discard the error: those
// persists are best-effort bookkeeping on an already-decided transition.
// [Session.dispatch] is the one caller that must not — see its own doc
// comment.
// persistBestEffortLocked persists and logs a failure rather than
// returning it, for transitions whose outcome is already decided. The
// caller-facing contract belongs to dispatch, which propagates instead.
func (s *Session) persistBestEffortLocked(what string) {
	if err := s.persistLocked(); err != nil && s.mgr != nil && s.mgr.logger != nil {
		s.mgr.logger.Warn("audio: persisting session state failed", "session", string(s.id), "after", what, "error", err)
	}
}

func (s *Session) persistLocked() error {
	if err := s.mgr.store.Save(s.id, s.persistedLocked()); err != nil {
		s.mgr.logf("audio session %s: failed to persist state: %v", s.id, err)
		return err
	}
	return nil
}

// currentItemLocked returns the item at s.currentIndex, from either a
// pinned playlist or a single-media session (index forced to 0).
func (s *Session) currentItemLocked() (pkgaudio.PlaylistItem, bool) {
	if s.desired.Playlist != nil {
		if s.currentIndex < 0 || s.currentIndex >= len(s.desired.Playlist.Items) {
			return pkgaudio.PlaylistItem{}, false
		}
		return s.desired.Playlist.Items[s.currentIndex], true
	}
	if s.desired.Media != nil {
		return pkgaudio.PlaylistItem{ItemID: nonPlaylistItemID, Index: 0, Media: *s.desired.Media}, true
	}
	return pkgaudio.PlaylistItem{}, false
}

// engineHandleFor names a handle for one load of itemID on s: the session
// id and item id alone are not enough, because a session applying MEDIA
// rather than a playlist always resolves itemID to the same
// [nonPlaylistItemID] constant, so the same session id reused for two
// unrelated loads (a coordinator-driven staging session restaged for a
// second cue) would otherwise mint the identical name twice. m.handleSeq
// is a per-manager, monotonically increasing counter that makes every
// call here unique regardless of itemID or session id repetition, so a
// later Load can never silently take over an earlier, still-live
// branch's slot in the engine's own handle map. Never persisted, like
// itemschedule.go's identical staged-handle convention: handles are
// minted fresh every process lifetime.
func (s *Session) engineHandleFor(itemID string) EngineHandle {
	return EngineHandle(fmt.Sprintf("%s/%s/%d", s.id, itemID, s.mgr.handleSeq.Add(1)))
}

// releaseEngineLocked discards s's current engine handle, if any. Best
// effort: a release failure is logged, never returned, matching
// [Engine.Release]'s own idempotent contract.
func (s *Session) releaseEngineLocked(ctx context.Context) {
	// Releasing the handle ends whatever run a scheduled timeline was
	// measuring, so the timeline goes with it rather than outliving the
	// playback it describes. This is the single choke point for stop,
	// clear, advance, re-prepare and engine invalidation alike; Pause and
	// Seek keep their handle and clear it themselves.
	s.timeline = nil
	if !s.handleLoaded {
		return
	}
	relCtx, relCancel := boundedObserveContext(ctx)
	err := s.mgr.engine.Release(relCtx, s.handle)
	relCancel()
	if err != nil {
		s.mgr.logf("audio session %s: engine release failed: %v", s.id, err)
	}
	s.handleLoaded = false
	s.loadedIdentity = ""
}

// discardStageLocked releases s's staged successor item, if one is
// loaded, and clears the stage entirely. Best effort, matching
// [Session.releaseEngineLocked]'s own idempotent convention: a staged
// handle that never reached Load (still probing, or probing failed) has
// nothing to release. Caller holds s.mu.
func (s *Session) discardStageLocked(ctx context.Context) {
	if s.stage != nil && s.stage.ready {
		relCtx, cancel := boundedObserveContext(ctx)
		if err := s.mgr.engine.Release(relCtx, s.stage.handle); err != nil {
			s.mgr.logf("audio session %s: engine release of a discarded staged handle failed: %v", s.id, err)
		}
		cancel()
	}
	s.stage = nil
}

// dispatchedResult is what every dispatch-through-revision method
// produces: outcome plus whether execution actually ran (false for a
// refusal or a cache hit — see [Session.dispatch]).
type dispatchedResult struct {
	outcome  pkgaudio.OutcomeResult
	executed bool
}

// dispatch is the one path through which every command-shaped session
// operation runs: invocation validity, replay/staleness via
// s.revState.Apply, and — only when newly accepted — exec, with the
// result cached under invocation and persisted before returning. exec
// runs with the session already locked and must not itself lock it,
// except for [Manager.start] and [Manager.promote]'s own narrow,
// documented duck-then-start exception, which briefly releases and
// reacquires it around [Manager.duckLowerPriority] alone.
func (s *Session) dispatch(invocation pkgaudio.InvocationID, revision pkgaudio.Revision, exec func() pkgaudio.OutcomeResult) dispatchedResult {
	return s.dispatchLocked(invocation, revision, false, exec)
}

// dispatchExemptFromStaleRevision is [Session.dispatch] for
// [Manager.Clear] only: identical except that a refusal whose reason is
// specifically [pkgaudio.ReasonStaleRevision] is treated as accepted
// instead of being returned to the caller. invalid_invocation and
// invocation_revision_mismatch still refuse exactly as dispatch's own
// callers see them: both are caller integrity bugs (an empty id, or one
// id reused for two different revisions), never an ordering symptom, and
// waiving them would hide a real defect while buying no recovery.
//
// THE TRADE: a clear delayed past the coordinator's own await deadline
// (audioCommandConfirmDeadline in internal/coordinator/api/audiodispatch.go)
// can now land after a newer start already re-established this session,
// tearing the newer session down. For a clear that arrives as a DISPATCHED
// command over the wire, that window is now bounded rather than
// open-ended: audio.session.clear is one of the actions listed in
// audioCommandDeadlineActions (internal/coordinator/api/audiodispatch.go),
// so the command carries its own wire deadline and internal/agent/
// command.go's deadline-already-elapsed check refuses it once that
// deadline passes. This is a separate protection from the stale-revision
// exemption below, not a replacement for it: an IN-PROCESS caller of
// Manager.Clear never goes through command.go at all, so this wire
// deadline does not apply to it, and the exemption remains necessary,
// on its own terms, for that path. This agent still handles one goroutine
// per inbound PUBLISH with no ordering promise across them, so a
// dispatched clear that lands within its deadline can still arrive after
// a newer start. What orders the common case is a coordinator-side
// property, not a wire one: the coordinator publishes and awaits one
// command's result before publishing the next for that session, so the
// only realistic window is a clear whose confirmation timed out while
// the command itself was still live between the broker and this agent.
//
// The trade is bounded and self-healing regardless: a clear that lands
// destroys this session's revState along with the session object (see
// Manager.Clear), so the very next command for this id starts a fresh
// RevisionState at zero and is accepted. The damage is one announcement
// or bed stopped, recoverable by the next apply, never a session no
// later command can reach again, which is what keeping the gate would
// leave behind.
//
// WHY NOT CONDITIONAL ON SESSION STATE: the divergence that produces a
// stale-but-still-wanted clear happens on the coordinator's side (a
// swallowed persist failure after dispatch can leave the coordinator's
// own notion of this session's floor behind the node's), never
// something this session can observe about itself. A guard keyed on
// local state has no signal that would ever tell a genuinely stale
// clear apart from a legitimately wanted one, so refusing to gate at
// all is the choice that never silently leaves a wedge standing.
//
// BREADTH: the exemption is on the command type audio.session.clear,
// not on a caller or a session role. The night controller only ever
// issues this clear for an announcement session, but the operator HTTP
// route can clear any session, background audio included, and that path
// is ungated too as a direct consequence. That is judged acceptable: an
// operator clear is a deliberate, synchronous action, not a queued
// controller step racing its own later commands.
func (s *Session) dispatchExemptFromStaleRevision(invocation pkgaudio.InvocationID, revision pkgaudio.Revision, exec func() pkgaudio.OutcomeResult) dispatchedResult {
	return s.dispatchLocked(invocation, revision, true, exec)
}

func (s *Session) dispatchLocked(invocation pkgaudio.InvocationID, revision pkgaudio.Revision, exemptFromStaleRevision bool, exec func() pkgaudio.OutcomeResult) dispatchedResult {
	if invocation == "" {
		return dispatchedResult{outcome: pkgaudio.OutcomeResult{
			Outcome: pkgaudio.OutcomeRefused, Reason: "invocation id is required",
		}}
	}

	// s.revState.Apply is consulted BEFORE the executedResults cache, not
	// after: it is what tells apart a legitimate replay (same invocation,
	// same revision — Accepted, unchanged) from a REUSED invocation id
	// carrying a different revision (ReasonInvocationRevisionMismatch).
	// Checking executedResults first would let the mismatch case slip
	// through as a plain cache hit.
	decision := s.revState.Apply(invocation, revision)
	staleButExempt := exemptFromStaleRevision && !decision.Accepted &&
		decision.Result != nil && decision.Result.Reason == pkgaudio.ReasonStaleRevision
	if !decision.Accepted && !staleButExempt {
		return dispatchedResult{outcome: *decision.Result}
	}
	if cached, ok := s.executedResults[invocation]; ok {
		return dispatchedResult{outcome: cached}
	}

	result := exec()
	s.rememberExecutedResultLocked(invocation, result)
	result = s.persistOrFailLocked(result)
	s.rememberExecutedResultLocked(invocation, result)
	return dispatchedResult{outcome: result, executed: true}
}

// persistOrFailLocked persists s's current state and, on failure,
// rewrites outcome to Failed: a command that ran but could not be
// durably recorded must not be reported as if it had, since a later
// crash recovers only whatever the last successful persist held.
// Shared by [Session.dispatchLocked] and [Manager.SilenceAll]. Caller
// holds s.mu.
func (s *Session) persistOrFailLocked(outcome pkgaudio.OutcomeResult) pkgaudio.OutcomeResult {
	if err := s.persistLocked(); err != nil {
		s.mgr.logf("audio session %s: failed to persist state after a command ran: %v", s.id, err)
		return pkgaudio.OutcomeResult{
			Outcome: pkgaudio.OutcomeFailed,
			Reason:  "This ran, but the node could not save it. Check this node's disk.",
		}
	}
	return outcome
}

// prepareLocked probes item's readiness — a missing, changed, or
// undecodable asset fails here rather than at Start — and, only when
// ready, loads it on a fresh engine handle. A prior handle must already
// have been released by the caller.
//
// This is the one revalidation choke point: every path that reaches a
// successful Load — Prepare, Start, and the advance/restore paths that
// call this directly — clears any standing fault right here, and a
// probe or Load failure classifies and records one. A stopped session's
// missing-file fault clears when the file lands; everything else stays
// faulted until a successful prepare, never resumes silently.
func (s *Session) prepareLocked(ctx context.Context, item pkgaudio.PlaylistItem) (EngineObservation, error) {
	// ProbeAsset runs under ctx unbounded by boundedEngineCallContext: it
	// includes hashFile, a full-file sha256 read with no context
	// parameter of its own and so no way to cancel it early. Bounding it
	// to an engine-call-sized budget would abort a probe that was always
	// going to succeed on a large show asset, turning a slow-but-healthy
	// advance into a failed one.
	probe := ProbeAsset(ctx, s.mgr.assetDir, item.Media, s.mgr.decoder)
	s.lastProbe = probe
	if probe.State != MediaReady {
		err := fmt.Errorf("media not ready: %s", probe.Reason)
		s.setFaultLocked(mediaFaultToSessionFault(probe.Fault), err.Error())
		return EngineObservation{}, err
	}
	handle := s.engineHandleFor(item.ItemID)
	loadCtx, loadCancel := boundedEngineCallContext(ctx)
	obs, err := s.mgr.engine.Load(loadCtx, handle, item.Media, probe.Duration)
	loadCancel()
	if err != nil {
		s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
		return EngineObservation{}, err
	}
	s.handle = handle
	s.handleLoaded = true
	s.currentItemID = item.ItemID
	s.loadedIdentity = itemIdentity(item)
	s.lastObservedAt = obs.ObservedAt
	s.clearFaultLocked()
	// A fresh handle from Load starts at the engine's own default gain,
	// not this session's configured gain or its active mute/duck state.
	// Every caller that reaches a successful Load through this function,
	// Prepare, Start, playlist advance, and restore, must drive it to
	// the correct effective gain here, once, rather than each repeating
	// that logic or leaving a newly (re)prepared session briefly, or
	// permanently on a failed restart, above its configured maximum.
	s.mgr.applyEffectiveGainBestEffortLocked(ctx, s)
	return obs, nil
}

// itemIdentity is what makes a loaded engine handle valid or stale: the
// item slot (ItemID) plus the exact asset content pinned to it (ADR-028
// identity), so a playlist revision or a media.Apply that replaces the
// asset behind an unchanged ItemID is detected as a change, not missed.
func itemIdentity(item pkgaudio.PlaylistItem) string {
	return item.ItemID + "|" + item.Media.AssetID + "|" + item.Media.ContentHash
}

// nonPlaylistItemID is the constant [Session.currentItemLocked] uses for a
// session desiring a single [pkgaudio.MediaRef] rather than a playlist:
// see that method's own "media" literal. Named here so [TargetMediaIdentity]
// reproduces the identical identity [itemIdentity] would compute once such
// a media is actually Applied, rather than a second, separately spelled
// copy of the same literal.
const nonPlaylistItemID = "media"

// TargetMediaIdentity is the identity a session would hold once media is
// Applied to it directly (never as part of a playlist) and prepared: the
// same string [itemIdentity] computes from the resulting session state,
// computed here from the media alone so a caller can check whether a
// session ALREADY holds a candidate media ([Manager.LoadedMediaIdentity])
// before ever calling Apply.
func TargetMediaIdentity(media pkgaudio.MediaRef) string {
	return itemIdentity(pkgaudio.PlaylistItem{ItemID: nonPlaylistItemID, Media: media})
}

// mediaFaultToSessionFault maps a pre-flight [MediaFault] (C2's ProbeAsset
// vocabulary) onto the closest runtime [pkgaudio.SessionFault] class, for
// the cases prepareLocked can itself detect: the asset is gone, the asset
// is present but its content no longer matches the pinned reference, or
// it will not decode. Missing and mismatched stay distinct outcomes —
// collapsing them previously sent an operator looking for an absent file
// when the file was present with the wrong content.
// [MediaFaultDurationUnknown] never reaches here — that probe state is
// [MediaReady] with an advisory Reason, not a prepareLocked failure.
func mediaFaultToSessionFault(f MediaFault) pkgaudio.SessionFault {
	switch f {
	case MediaFaultMissing:
		return pkgaudio.FaultMediaDisappeared
	case MediaFaultHashMismatch:
		return pkgaudio.FaultMediaMismatch
	case MediaFaultUndecodable, MediaFaultUnsupportedFormat:
		return pkgaudio.FaultDecodeFailure
	default:
		return pkgaudio.FaultOther
	}
}

// setFaultLocked records fault as this session's current fault, unless
// fault is [pkgaudio.FaultNone] (use [Session.clearFaultLocked] for that
// so every caller states its intent, rather than one function meaning
// two things depending on its argument).
func (s *Session) setFaultLocked(fault pkgaudio.SessionFault, reason string) {
	s.fault = fault
	s.faultReason = reason
	s.faultAt = s.mgr.now()
}

// clearFaultLocked resets this session to no fault. Only called from a
// genuine revalidation ([Session.prepareLocked]'s success path) — never
// from a state transition alone, so a session cannot silently resume
// out of a fault it was never actually revalidated against.
func (s *Session) clearFaultLocked() {
	s.fault = pkgaudio.FaultNone
	s.faultReason = ""
}

// freezeRecoveryWindow is how long checkStallLocked's own signal must read
// clean (Reason == "") before clearRecoveredFreezeLocked lets go of a
// latched FaultFreeze. var, not const: shrunk by tests exercising this
// bound directly.
var freezeRecoveryWindow = 3 * time.Second

// clearRecoveredFreezeLocked clears a latched FaultFreeze once watchTick
// has observed the branch clean for freezeRecoveryWindow. FaultFreeze is
// the one fault on this path whose own condition clears itself:
// checkStallLocked resets its tracking the moment the position moves
// again, unlike every other setFaultLocked caller (a failed Observe, a
// route change, a load error), none of which can know their condition is
// over without [Session.prepareLocked]'s full revalidation. That is why
// this is its own narrow path rather than a change to clearFaultLocked's
// contract, which stays revalidation-only for those callers.
func (s *Session) clearRecoveredFreezeLocked(observedAt time.Time) {
	if s.fault != pkgaudio.FaultFreeze {
		return
	}
	if s.freezeCleanSince.IsZero() {
		s.freezeCleanSince = observedAt
		return
	}
	if observedAt.Sub(s.freezeCleanSince) >= freezeRecoveryWindow {
		s.fault = pkgaudio.FaultNone
		s.faultReason = ""
		s.freezeCleanSince = time.Time{}
	}
}

// resolveBookmarkPositionLocked validates s.bookmark, if any, against
// item before it may ever reach [Engine.Start]: a negative position, or
// (for a playlist session) a bookmark whose playlist revision or item no
// longer matches via [pkgaudio.Bookmark.Resolve], is reported as an
// error rather than silently substituted with 0 or handed to the engine
// unexamined. A nil bookmark is not an error — it means
// "start from the top" — and returns (0, nil). For a media (non-
// playlist) session, ItemID alone is always the constant "media" and
// cannot distinguish one Apply'd asset from another, so the bookmark's
// own Identity (set from [Session.loadedIdentity] at the moment it was
// taken) must also match item's current [itemIdentity] — the same
// ItemID|AssetID|ContentHash comparison [Manager.Start] already uses to
// decide whether a loaded engine handle is stale. Caller holds s.mu.
func (s *Session) resolveBookmarkPositionLocked(item pkgaudio.PlaylistItem) (time.Duration, error) {
	if s.bookmark == nil {
		return 0, nil
	}
	if s.bookmark.Position < 0 {
		return 0, fmt.Errorf("%w: bookmark position %s is negative", pkgaudio.ErrBookmarkStale, s.bookmark.Position)
	}
	if s.desired.Playlist != nil {
		resolved, err := s.bookmark.Resolve(*s.desired.Playlist)
		if err != nil {
			return 0, err
		}
		if resolved.ItemID != item.ItemID {
			return 0, fmt.Errorf("%w: bookmark resolves to item %q, current item is %q", pkgaudio.ErrBookmarkStale, resolved.ItemID, item.ItemID)
		}
		return s.bookmark.Position, nil
	}
	if s.bookmark.ItemID != "" && s.bookmark.ItemID != item.ItemID {
		return 0, fmt.Errorf("%w: bookmark item %q does not match the current item %q", pkgaudio.ErrBookmarkStale, s.bookmark.ItemID, item.ItemID)
	}
	if s.bookmark.Identity != "" && s.bookmark.Identity != itemIdentity(item) {
		return 0, fmt.Errorf("%w: bookmark asset identity %q does not match the current item's %q", pkgaudio.ErrBookmarkStale, s.bookmark.Identity, itemIdentity(item))
	}
	return s.bookmark.Position, nil
}

// nextPlaylistIndexLocked reports which index a playlist moves to from
// current, applying [pkgaudio.PlaylistRef.Repeat] identically for every
// caller that walks a playlist forward: [Session.advanceLocked]'s
// natural and forced advance, and a scheduled item boundary's own
// look-ahead (see itemschedule.go). ok is false when current has no
// successor (RepeatNone, or RepeatItem is not itself "no successor" --
// it always reports current again), and also when playlist is nil -- a
// single-media session's item schedule reaches this same look-ahead
// (ADR-049 decision 8 anchors one for every scheduled start) and has no
// successor of its own. Caller holds s.mu.
func nextPlaylistIndexLocked(playlist *pkgaudio.PlaylistRef, current int) (next int, ok bool) {
	if playlist == nil {
		return 0, false
	}
	next = current
	if playlist.Repeat != pkgaudio.RepeatItem {
		next = current + 1
	}
	if next >= len(playlist.Items) || next < 0 {
		if playlist.Repeat == pkgaudio.RepeatPlaylist {
			return 0, true
		}
		return 0, false
	}
	return next, true
}

// ResumePoint is audio.session.resume's optional named resume target
// (ADR-049 decision 4, amended): the exact playlist item and position a
// coordinator wants THIS node to resume at, carried on resume itself
// rather than a separate apply. See [Session.applyResumePointLocked].
type ResumePoint struct {
	ItemID   string
	Index    int
	Position time.Duration
}

// applyResumePointLocked relocates s onto point's named item and
// position, refusing when this session's current playlist does not hold
// exactly that item at that index -- a coordinator and this node's own
// playlist have gone stale relative to each other. The resulting
// Bookmark's PlaylistRevision is this session's OWN current playlist
// revision, never one carried on the wire (the coordinator never sends
// one). Caller holds s.mu.
func (s *Session) applyResumePointLocked(point ResumePoint) error {
	if s.desired.Playlist == nil || point.Index < 0 || point.Index >= len(s.desired.Playlist.Items) {
		return &sentenceError{fmt.Sprintf("Item %q is not at position %d of this playlist. Start from the beginning.", point.ItemID, point.Index)}
	}
	item := s.desired.Playlist.Items[point.Index]
	if item.ItemID != point.ItemID {
		s.mgr.logf("audio session %s: resume point names item %q at index %d, but the playlist has %q there", s.id, point.ItemID, point.Index, item.ItemID)
		return &sentenceError{fmt.Sprintf("Item %q is not at position %d of this playlist. Start from the beginning.", point.ItemID, point.Index)}
	}
	s.currentIndex = point.Index
	s.currentItemID = item.ItemID
	s.bookmark = &pkgaudio.Bookmark{
		PlaylistRevision: s.desired.Playlist.OwnerRevision, ItemID: item.ItemID, Identity: itemIdentity(item),
		Index: point.Index, Position: point.Position,
	}
	return nil
}

// advanceLocked is the one path that moves s past its current item, used
// identically by a forced [Manager.Advance] and by the natural-completion
// watcher (forced distinguishes the two only for what happens past the
// last item with [pkgaudio.RepeatNone] — see below). It persists the new
// current item BEFORE touching the engine: a crash between those two
// steps recovers, on [Manager.RestoreAll], to the newly-persisted item
// rather than replaying the one that just completed or losing track of
// the boundary. A single-item (Media, not Playlist) session has no next
// item to forced-advance to, but it still has an end: the natural-
// completion watcher calling this unforced is exactly how it learns
// playback reached it, and that must still move the session to
// Completed — leaving it refused here left every single-Media session
// reporting Playing forever once the engine was actually done.
//
// completedAt is the predecessor's own completion evidence time — the
// [EngineObservation.ObservedAt] of the Observe call that reported it
// Completed — and is the zero [time.Time] for a forced advance, which has
// no natural completion to measure from. It is the sole input the
// inter-item gap measurement (docs/build/IDENTIFIER-REGISTER.md) is
// computed from; it is never derived from the requested transition or an
// item's known duration.
func (s *Session) advanceLocked(ctx context.Context, forced bool, completedAt time.Time) pkgaudio.OutcomeResult {
	if forced {
		// An operator-forced skip is a deliberate, ad hoc departure from
		// whatever schedule was running: continuing that schedule's
		// arithmetic afterward would report a boundary the operator never
		// intended to keep.
		s.schedule = nil
		s.discardStageLocked(ctx)
	}
	if s.desired.Playlist == nil {
		if s.desired.Media == nil {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session has no media or playlist to advance"}
		}
		if forced {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "no next item to advance to"}
		}
		s.releaseEngineLocked(ctx)
		s.state = pkgaudio.StateCompleted
		s.bookmark = nil
		s.setGapUnknownLocked(gapReasonNoPlaylist)
		s.mgr.stopLTCLocked(ctx, s)
		s.resolveFadePendingStrandedLocked("session completed before its pending fade resolved")
		s.persistBestEffortLocked("state change")
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeCompleted}
	}
	items := s.desired.Playlist.Items
	next, ok := nextPlaylistIndexLocked(s.desired.Playlist, s.currentIndex)
	if !ok {
		if forced {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "no next playlist item"}
		}
		s.releaseEngineLocked(ctx)
		s.state = pkgaudio.StateCompleted
		s.bookmark = nil
		s.setGapUnknownLocked(gapReasonPlaylistEnded)
		s.mgr.stopLTCLocked(ctx, s)
		s.resolveFadePendingStrandedLocked("session completed before its pending fade resolved")
		s.persistBestEffortLocked("state change")
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeCompleted}
	}

	// The gap this advance could produce is decided here, before the
	// successor is even attempted, so every failure path below (prepare,
	// Start) already leaves a stated reason rather than a stale or
	// fabricated value — the success path at the bottom is the only place
	// that ever overwrites this with a genuine measurement.
	switch {
	case forced:
		s.setGapUnknownLocked(gapReasonForcedAdvance)
	case completedAt.IsZero():
		s.setGapUnknownLocked("no completion evidence was available for the predecessor item")
	default:
		s.setGapUnknownLocked("successor item did not reach a confirmed start")
	}

	item := items[next]
	s.currentIndex = next
	s.currentItemID = item.ItemID
	s.state = pkgaudio.StatePreparing
	s.bookmark = nil
	// The persisted advance boundary: a failure here voids the
	// crash-recovery guarantee, so it is reported rather than dropped.
	s.persistBestEffortLocked("playlist advance boundary")

	s.releaseEngineLocked(ctx)
	dispatchedAt := s.mgr.now()
	// prepareLocked bounds its own Load call internally (probing is not
	// bounded the same way; see that function's doc comment). This
	// advance runs under RunWatcher's own caller, the agent's root
	// context, which has no deadline of its own (agent.go), so the
	// engine.Start call below needs its own bound too.
	_, err := s.prepareLocked(ctx, item)
	if err != nil {
		s.state = pkgaudio.StateFailed
		s.mgr.stopLTCLocked(ctx, s)
		s.persistBestEffortLocked("state change")
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: s.mgr.engineFailureReason(err)}
	}
	if refused, stopped := s.mgr.refuseLoadedStartLocked(ctx, s, s.handle); stopped {
		s.persistBestEffortLocked("state change")
		return refused
	}
	startCtx, startCancel := boundedEngineCallContext(ctx)
	obs, err := s.mgr.engine.Start(startCtx, s.handle, 0)
	startCancel()
	if err != nil {
		s.state = pkgaudio.StateFailed
		s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
		s.mgr.stopLTCLocked(ctx, s)
		s.persistBestEffortLocked("state change")
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: s.mgr.engineFailureReason(err)}
	}
	s.state = pkgaudio.StatePlaying
	s.timingKnown = true
	s.lastObservedAt = obs.ObservedAt
	// The only place a genuine measurement is ever recorded: both sides
	// are engine evidence (the predecessor's own completion, this item's
	// own confirmed start), never a requested transition or a duration.
	// A negative interval is discarded rather than reported, since it can
	// only mean the two observations are not actually comparable evidence.
	if !forced && !completedAt.IsZero() {
		if gap := obs.ObservedAt.Sub(completedAt); gap >= 0 {
			s.setGapKnownLocked(gap, obs.ObservedAt)
		} else {
			s.setGapUnknownLocked("measured gap was negative; discarded as invalid evidence")
		}
	}
	s.mgr.startLTCLocked(ctx, s, 0)
	s.persistBestEffortLocked("state change")
	return confirmLocked(pkgaudio.StatePlaying, pkgaudio.OutcomeStarted, obs, dispatchedAt)
}

// checkStopCompletionLocked re-resolves a session a failed Engine.Stop or
// Release left in StateStopping, once engine evidence shows it actually
// stopped. Caller holds s.mu.
func (s *Session) checkStopCompletionLocked(ctx context.Context) {
	if s.state != pkgaudio.StateStopping || !s.handleLoaded {
		return
	}
	obsCtx, cancel := boundedObserveContext(ctx)
	obs, err := s.mgr.engine.Observe(obsCtx, s.handle)
	cancel()
	if errors.Is(err, ErrHandleNotLoaded) {
		// The engine already discarded this handle (an emergency stop's
		// ReleaseAll sweep, most likely): resolve exactly as a confirmed
		// stop instead of leaving the session stuck behind a handle no
		// later Observe can ever find again. Matches [Manager.
		// stopExecLocked]'s identical branch.
		s.schedule = nil
		s.discardStageLocked(ctx)
		s.resolveFadePendingStrandedLocked("session stopped before its pending fade resolved")
		s.handleLoaded = false
		s.loadedIdentity = ""
		s.state = pkgaudio.StateStopped
		s.bookmark = nil
		s.setGapUnknownLocked(gapReasonStopped)
		s.mgr.stopLTCLocked(ctx, s)
		s.persistBestEffortLocked("state change")
		return
	}
	if err != nil {
		s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
		return
	}
	if obs.State != pkgaudio.StateStopped {
		return
	}
	relCtx, relCancel := boundedObserveContext(ctx)
	err = s.mgr.engine.Release(relCtx, s.handle)
	relCancel()
	if err != nil {
		s.mgr.logf("audio session %s: engine release failed while resolving stop: %v", s.id, err)
		return
	}
	// Same hazard [Manager.Stop] resolves on its own success path: this
	// is the other half of the same operation completing, and a fade
	// still pending here has no engine handle left to report against.
	s.resolveFadePendingStrandedLocked("session stopped before its pending fade resolved")
	s.handleLoaded = false
	s.loadedIdentity = ""
	s.state = pkgaudio.StateStopped
	s.bookmark = nil
	// This session may never have gone through [Manager.Stop]'s own LTC
	// release (an engine-spontaneous stop reaches here some other way),
	// so this is not a redundant call — a no-op when it already ran.
	s.mgr.stopLTCLocked(ctx, s)
	s.persistBestEffortLocked("state change")
}

// SessionSnapshot is one session's retained telemetry, fresh as of the
// moment [Manager.Snapshot] built it (AUDIO-ENGINE section 15): the
// source this node's audio report (audioreport.go) turns into wire
// evidence and the coordinator's nodeaudio collector turns into
// audio_session.* observations. Every Has*/*Known field distinguishes
// "not set" from the zero value of its paired field — a field left
// false is never rendered by reading its paired value.
type SessionSnapshot struct {
	ID pkgaudio.SessionID

	HasSourceRole bool
	SourceRole    pkgaudio.SourceRole

	HasPlaylist      bool
	PlaylistRevision pkgaudio.Revision

	HasItem   bool
	ItemID    string
	ItemIndex int

	// PositionKnown is false immediately after any discontinuity
	// (mirrors s.timingKnown) or when no handle is loaded. ObservedAt is
	// only meaningful when PositionKnown is true, and is the engine's
	// own evidence time from the fresh [Engine.Observe] this snapshot
	// issued — never this call's own wall-clock time.
	PositionKnown bool
	Position      time.Duration

	// NothingLoaded is true when no engine handle is loaded and State
	// says none should be, so there is no position to read. A session
	// that should hold a handle and does not is a missing reading.
	NothingLoaded bool
	ObservedAt    time.Time

	// Unreferenced is true for a stopped session with nothing loaded that
	// no cue-activation path owns.
	Unreferenced bool

	State           pkgaudio.State
	DesiredRevision pkgaudio.Revision

	HasGain    bool
	Gain       pkgaudio.Gain
	HasCeiling bool
	Ceiling    pkgaudio.Ceiling

	FadeState FadeState

	Ducked   bool
	DuckedBy pkgaudio.SessionID

	HasAssetProbe    bool
	AssetProbeState  MediaReadiness
	AssetProbeReason string

	Fault       pkgaudio.SessionFault
	FaultReason string

	// LTCClaimState and LTCClaimReason are this session's own standing
	// relationship to this node's one LTC run
	// (docs/build/IDENTIFIER-REGISTER.md audio_session.ltc.claim.state
	// / .reason) — see [LTCClaimState]'s own doc comment. LTCClaimReason
	// is only ever meaningful when LTCClaimState is [LTCClaimRefused].
	LTCClaimState  LTCClaimState
	LTCClaimReason string

	// GapKnown, Gap, GapReason, and GapObservedAt are the measured
	// interval between the previous playlist item's natural completion
	// and this item's confirmed start (docs/build/IDENTIFIER-REGISTER.md
	// audio_session.item_gap_ms). GapReason is set whenever GapKnown is
	// false; GapObservedAt is only meaningful when GapKnown is true, and
	// is the successor's own engine-clock evidence time, never this
	// call's own wall-clock time. GapNotApplicable is true when
	// GapReason says no gap exists, not that one went unmeasured.
	GapKnown         bool
	Gap              time.Duration
	GapReason        string
	GapObservedAt    time.Time
	GapNotApplicable bool

	// RestorePending is [Manager.sessionPendingRestore]'s own verbatim
	// answer: this session currently has a restore queued
	// (m.pendingEngineRestore), whether or not the automatic retry
	// driver has made an attempt on its behalf yet. This is the
	// authoritative gate for the three fields below — RestoreAttempts
	// starting at 0 is genuinely ambiguous between "nothing queued" and
	// "queued, no attempt yet", and only RestorePending resolves that.
	RestorePending bool

	// RestoreAttempts, RestoreNextAttempt, and RestoreLastReason are
	// internal/agent's own automatic restore-retry driver's status for
	// this specific session (docs/build/IDENTIFIER-REGISTER.md
	// audio_session.restore.attempts/.next_attempt_ms/.last_reason) —
	// only ever populated while RestorePending is true, zero otherwise.
	// RestoreNextAttempt is zero both before the driver's first attempt
	// and after its bounded schedule is exhausted; RestoreAttempts alone
	// does not distinguish those two — see the driver's own doc comment
	// (internal/agent/audiorestoreretry.go) for how it marks exhaustion.
	RestoreAttempts    int
	RestoreNextAttempt time.Duration
	RestoreLastReason  string

	// CollectedAt is when this snapshot's own fields were captured --
	// distinct from ObservedAt, which is specifically Position's engine
	// evidence time and is zero whenever PositionKnown is false. Always
	// set, so a reader can always tell this evidence's age.
	CollectedAt time.Time

	// Stale is true when this is [Session.staleFallbackSnapshot]'s
	// last-known fallback, not fresh evidence from this report tick.
	// Fault/FaultReason are never rewritten to carry this: they answer
	// "what is wrong with the session"; Stale/CollectedAt answer "how
	// old is this evidence" -- two different axes, never collapsed.
	Stale bool
}

func isCueActivationSession(id pkgaudio.SessionID) bool {
	switch string(id) {
	case cueactivation.AudioSessionID, cueactivation.BackgroundSessionID,
		cueactivation.AnnouncementSessionID, cueactivation.PrepareStagingSessionID,
		cueactivation.ScheduleProbeSessionID:
		return true
	}
	return false
}

// snapshotLocked builds s's [SessionSnapshot]. Caller holds s.mu. When a
// handle is loaded this issues one fresh [Engine.Observe] — never the
// cached position a past command call left behind — so Position and
// ObservedAt reflect genuine evidence collected at this call, not
// extrapolated from elapsed wall time by this method itself. An Observe
// failure is itself fault evidence (see [Manager.watchTick]'s identical
// treatment) and leaves PositionKnown false, never a stale reading
// presented as current.
//
// A session with a restore queued reports State as
// [pkgaudio.StateRestorePending] here, snapshot only — s.state itself is
// never set to that value (see queueForRetryLocked's own doc comment).
func (s *Session) snapshotLocked(ctx context.Context) SessionSnapshot {
	reportedState := s.state
	if s.mgr.sessionHasQueuedRestore(s.id) {
		reportedState = pkgaudio.StateRestorePending
	}
	snap := SessionSnapshot{
		ID: s.id, State: reportedState, DesiredRevision: s.revState.Current(),
		FadeState: s.fadeState, Fault: s.fault, FaultReason: s.faultReason,
		LTCClaimState: s.ltcClaimState, LTCClaimReason: s.ltcClaimReason,
		GapKnown: s.gapKnown, Gap: s.gap, GapReason: s.gapReason, GapObservedAt: s.gapObservedAt,
		GapNotApplicable: !s.gapKnown && gapSubjectAbsent(s.gapReason),
		NothingLoaded:    !s.handleLoaded && !stateExpectsLoadedHandle(reportedState),
		CollectedAt:      s.mgr.now(),
	}
	snap.Unreferenced = reportedState == pkgaudio.StateStopped && !s.handleLoaded && !isCueActivationSession(s.id)

	// Gated on m.pendingEngineRestore membership, not on s.state: this
	// branch is cut independently of the sibling PR that changes what
	// State itself reports for a pending restore, so it must not depend
	// on a State value that PR alone introduces. Once both land, a
	// pending session satisfies both this check and that PR's own
	// State == RestorePending.
	snap.RestorePending = s.mgr.sessionPendingRestore(s.id)
	if snap.RestorePending {
		snap.RestoreAttempts, snap.RestoreNextAttempt, snap.RestoreLastReason = s.mgr.RestoreRetryStatus(s.id, snap.CollectedAt)
	}

	if s.desired.SourceRole != nil {
		snap.HasSourceRole, snap.SourceRole = true, *s.desired.SourceRole
	}
	if s.desired.Playlist != nil {
		snap.HasPlaylist, snap.PlaylistRevision = true, s.desired.Playlist.OwnerRevision
	}
	if item, ok := s.currentItemLocked(); ok {
		snap.HasItem, snap.ItemID, snap.ItemIndex = true, item.ItemID, s.currentIndex
	}
	// Always reported; a fresh Observe overwrites it with the engine's
	// actual gain.
	snap.HasGain, snap.Gain = true, s.effectiveGainLocked()
	if ceiling := s.resolveCeilingLocked(); ceiling != nil {
		snap.HasCeiling, snap.Ceiling = true, *ceiling
	}
	snap.Ducked = len(s.duckedByAll) > 0
	snap.DuckedBy = primaryDuckedByLocked(s.duckedByAll)

	if s.lastProbe.State != "" {
		snap.HasAssetProbe = true
		snap.AssetProbeState = s.lastProbe.State
		snap.AssetProbeReason = s.lastProbe.Reason
	}

	if s.handleLoaded && s.timingKnown {
		obsCtx, cancel := boundedObserveContext(ctx)
		obs, err := s.mgr.engine.Observe(obsCtx, s.handle)
		cancel()
		if err != nil {
			// Mirrors watchTick's identical Observe-failure handling
			// (restore.go): a session this snapshot cannot even observe
			// must not still be reported as Playing. Skipped once ctx is
			// already done: this branch can run from an abandoned
			// snapshotWithBudget goroutine waking up during shutdown,
			// long after anyone reads the result, and marking every such
			// session Failed on the way out is not evidence anything
			// went wrong.
			if ctx.Err() == nil {
				s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
				s.state = pkgaudio.StateFailed
			}
			snap.State = s.state
			snap.Fault = s.fault
			snap.FaultReason = s.faultReason
		} else {
			s.lastObservedAt = obs.ObservedAt
			snap.PositionKnown = true
			snap.Position = obs.Position
			snap.ObservedAt = obs.ObservedAt
			if snap.HasGain {
				// The engine's own evidence of what it is actually
				// outputting right now, replacing the intended value
				// snap.Gain was seeded with above: this is what lets a
				// fade in flight report an intermediate value instead of
				// stepping straight to its target the moment it is
				// dispatched.
				snap.Gain = obs.Gain
			}
		}
	}

	// Safe unguarded: snap is built entirely under s.mu (this method's own
	// caller holds it), so two Store calls can only ever happen in
	// lock-acquisition order -- a Store here can never be overwritten by
	// one built from an earlier lock hold finishing late.
	s.lastSnapshot.Store(&snap)
	return snap
}

// snapshotLockBudget bounds how long [Manager.Snapshot] waits to acquire
// one session's own mutex before falling back to [Session.
// staleFallbackSnapshot] instead. Deliberately far shorter than
// [engineCallTimeout], so one session mid-engine-call cannot delay every
// other session sharing this report tick. SHOWMESH HYPOTHESIS, NOT
// MEASURED.
var snapshotLockBudget = 200 * time.Millisecond // var, not const: shrunk by tests exercising the bound itself

// snapshotWithBudget is [Manager.Snapshot]'s per-session call: it waits
// for a spawned lock-and-snapshot goroutine only up to budget, then falls
// back to [Session.staleFallbackSnapshot] rather than blocking on s.mu
// directly. The spawned goroutine is not abandoned forever -- gstengine's
// Load can still hold s.mu outside any bounded call (b.build,
// branchFor's lock), so "eventually" is not a guaranteed bound, but once
// it DOES acquire s.mu it still records a fresh snapshot into
// s.lastSnapshot for the next call to find, then discards its own
// now-unwanted result via the buffered channel.
func (s *Session) snapshotWithBudget(ctx context.Context, budget time.Duration) SessionSnapshot {
	done := make(chan SessionSnapshot, 1)
	go func() {
		s.mu.Lock()
		snap := s.snapshotLocked(ctx)
		s.mu.Unlock()
		done <- snap
	}()

	select {
	case snap := <-done:
		return snap
	case <-time.After(budget):
		return s.staleFallbackSnapshot(budget)
	}
}

// staleFallbackSnapshot is s's last successfully collected snapshot with
// Stale set and CollectedAt left at its original collection time --
// Fault/FaultReason are carried forward UNCHANGED, never overwritten,
// because a real prior fault (a pipeline crash, say) must stay visible
// through exactly the window in which it is the likely cause of the
// wedge. Reads s.lastSnapshot and s.id without s.mu by design (see
// lastSnapshot's own doc comment); a session with no prior snapshot yet
// reports StateUnknown/FaultOther instead of a zero-value SessionSnapshot
// that would otherwise look like a healthy, merely-idle session.
func (s *Session) staleFallbackSnapshot(budget time.Duration) SessionSnapshot {
	last := s.lastSnapshot.Load()
	if last == nil {
		return SessionSnapshot{
			ID:          s.id,
			State:       pkgaudio.StateUnknown,
			Fault:       pkgaudio.FaultOther,
			FaultReason: "This audio is busy and did not report in time. It reports again shortly.",
			Stale:       true,
		}
	}
	snap := *last
	snap.Stale = true
	return snap
}

// confirmLocked builds an [pkgaudio.OutcomeResult] from an engine
// observation collected no earlier than dispatchedAt — never a
// pre-dispatch reading, which is how a past defect reported a command
// "confirmed" microseconds after its own dispatch off a stale value.
// want is
// the state a successful transition should have reached; obs.State
// mismatching want (including a mismatch produced by a same-tick natural
// completion) is reported as Unconfirmable, never silently treated as
// success.
func confirmLocked(want pkgaudio.State, outcomeIfConfirmed pkgaudio.Outcome, obs EngineObservation, dispatchedAt time.Time) pkgaudio.OutcomeResult {
	if obs.ObservedAt.Before(dispatchedAt) {
		return pkgaudio.OutcomeResult{
			Outcome: pkgaudio.OutcomeUnconfirmable,
			Reason:  reasonNotYetConfirmed,
		}
	}
	if obs.State != want {
		return pkgaudio.OutcomeResult{
			Outcome: pkgaudio.OutcomeUnconfirmable,
			Reason:  "The node did not reach the expected state. Check again in a moment.",
		}
	}
	return pkgaudio.OutcomeResult{Outcome: outcomeIfConfirmed}
}
