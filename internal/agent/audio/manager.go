package audio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// Manager owns every session on this node, against one [Engine]. Every
// public method here is one of the nine audio.session.* operations —
// create/revise, prepare, start, pause, resume, seek, advance, stop,
// clear — and each returns a [pkgaudio.OutcomeResult] gated by
// [Manager.gateAvailability] — see that method's doc comment for
// why every outcome this type can produce is forced to Unconfirmable
// while the wired Engine reports itself unavailable, which is true of
// every Engine this repository ships (see [FakeEngine]).
type Manager struct {
	engine   Engine
	store    SessionStore
	assetDir string
	decoder  Decoder
	now      func() time.Time
	logger   *slog.Logger

	mu       sync.Mutex
	sessions map[pkgaudio.SessionID]*Session

	// settingsMu and settings back [Manager.SetSettings]/
	// [Manager.SettingsSnapshot] — see settings.go. Its own mutex, not
	// m.mu: a settings read/write must never contend with session
	// dispatch.
	settingsMu                sync.RWMutex
	settings                  Settings
	settingsState             SettingsState
	settingsSubstitutedFields []string
	settingsReason            string

	// ltc tracks which session, if any, currently owns this node's one
	// LTC run — see ltclifecycle.go.
	ltc ltcOwner

	// corruptSessions is [Manager.RestoreAll]'s record of every persisted
	// file it could not decode into a real session — never
	// addressable by a command, but reported by [Manager.Snapshot] so it
	// is retained fault evidence rather than a silent disappearance.
	corruptSessions []CorruptSessionRecord

	// pendingEngineRestore holds every session id whose restore hit "no
	// engine bound yet" rather than a genuine failure — see
	// restore.go's deferRestoreLocked. RebindEngine drains this set via
	// retryDeferredRestores once an engine is actually set, so a
	// startup that races ahead of the first audio.node binding still
	// resumes once that binding arrives, instead of staying stuck with
	// no engine handle and no persisted Failed record to explain why.
	pendingEngineRestore map[pkgaudio.SessionID]struct{}

	// restoreRetryStatusBySession is internal/agent's own automatic
	// restore-retry driver's status, per session, never written by this
	// package itself — see restoreretry.go's
	// SetRestoreRetryStatus/ClearRestoreRetryStatus and
	// RestoreRetryStatus. A session in pendingEngineRestore reads its own
	// entry back on its own snapshot; nil or a missing entry reports all
	// zero.
	restoreRetryStatusBySession map[pkgaudio.SessionID]restoreRetryStatus

	// nodeRestoreRetry is internal/agent's own automatic restore-retry
	// driver's status for this node as a whole -- see restoreretry.go's
	// SetNodeRestoreRetryStatus/ClearNodeRestoreRetryStatus and
	// NodeRestoreRetryStatus. Unlike restoreRetryStatusBySession, this is
	// never empty-by-construction on a node with no pending restore: the
	// zero value already reads as EngineRestoreIdle.
	nodeRestoreRetry nodeRestoreRetryStatus

	// clockMu and clockSource back [Manager.SetClockSource]: this node's
	// media clock, wired once at agent startup and read by a scheduled
	// session's timeline. Its own mutex for settingsMu's reason: a clock
	// read must never contend with session dispatch. nil on a node with
	// no clock wired at all, which reports no timeline rather than a
	// fabricated one.
	clockMu     sync.RWMutex
	clockSource ClockSource

	// engineEpoch identifies the current engine binding. Incremented by
	// [Manager.RebindEngine], the single path an audio.node rebind, a
	// device change, and a sample-rate rebuild all take, so a scheduled
	// timeline can tell a device change from a coincidence without
	// inferring it from the numbers. Atomic rather than under m.mu
	// because a timeline reads it holding a SESSION's lock.
	engineEpoch atomic.Uint64

	// rebindMu makes invalidate-Set-retry one atomic unit across
	// concurrent RebindEngine calls. Two audio.node.configure commands
	// delivered back to back produce genuinely concurrent calls (MQTT
	// dispatches each inbound command on its own goroutine — see
	// internal/agent/mqtt.go's HandleMessage and
	// internal/agent/audionodeops.go's applyNode, which releases its own
	// lock before invoking the rebuild callback). Without this, one
	// call's invalidateActiveSessions can run against a pre-swap
	// snapshot while a second call's retryDeferredRestores starts a
	// session against the WRONG engine, and that session's own later
	// Start/Pause failure then persists Failed — the exact permanent
	// damage this package exists to prevent, reached through a new
	// door. Never acquired anywhere but RebindEngine.
	rebindMu sync.Mutex

	// clockWaitDeadline and clockWaitRunning back the one bounded wait a
	// deferred restore gets for this node's clock; see restoreclockwait.go.
	// Guarded by mu.
	clockWaitDeadline map[pkgaudio.SessionID]time.Time
	clockWaitRunning  bool

	// outputLatencyUs is this node's currently bound calibrated output
	// latency (RES-019 section 8), signed microseconds, subtracted from
	// a scheduled start's T0. See [Manager.SetOutputLatency] and
	// timeline.go's resolveScheduleLocked. Zero (the default) applies no
	// adjustment, exactly the "unmeasured" wire method's own behavior;
	// the caller resolves method to zero before calling SetOutputLatency,
	// so this field is never itself method-aware. Atomic for the same
	// reason engineEpoch is: a session's Start reads it without taking
	// m.mu.
	outputLatencyUs atomic.Int64

	// lastTickUnownedHandles is releaseOrphanEngineHandles's own memory of
	// which live engine handles it saw owned by no session on the
	// previous tick. Only RunWatcher's single goroutine ever touches it.
	lastTickUnownedHandles map[EngineHandle]struct{}

	// handleSeq is the monotonically increasing counter [Session.
	// engineHandleFor] appends to every handle name it mints. Atomic
	// because sessions mint handles under their own lock, never m.mu.
	handleSeq atomic.Uint64

	// duckFadeWait, when set, replaces [Manager.waitDuckFade]'s own real,
	// context-cancelable timer with a test's own function, so a test can
	// observe or deterministically control the duck-then-start wait
	// without a real sleep. Nil in production, always: NewManager never
	// sets it, and nothing outside this package's tests may.
	duckFadeWait func(ctx context.Context, d time.Duration) error

	// The timecode test's timings, fixed by NewManager and shortened only by
	// this package's own tests.
	ltcTestLimit, ltcTestConfirm, ltcTestStopRetry time.Duration

	// silenceReceivedAt is when the newest node silence was received. A
	// start received before it does not play. Guarded by mu.
	silenceReceivedAt time.Time

	// weatherSilence is the newest weather delay silence. Guarded by mu.
	weatherSilence exceptSilence
}

// NewManager builds a Manager. decoder is [RealDecoder]{} in production
// and a fake in tests, matching internal/agent/audiomediaprobe.go's own
// convention for the same interface.
func NewManager(engine Engine, store SessionStore, assetDir string, decoder Decoder, now func() time.Time, logger *slog.Logger) *Manager {
	return &Manager{
		engine: engine, store: store, assetDir: assetDir, decoder: decoder, now: now, logger: logger,
		sessions: make(map[pkgaudio.SessionID]*Session),
		settings: DefaultSettings,

		ltcTestLimit: pkgaudio.LTCTestLimit, ltcTestConfirm: ltcTestConfirmLimit, ltcTestStopRetry: ltcTestStopRetryDelay,
	}
}

// RebindReasonEngineRebind is the [pkgaudio.FaultRouteChanged] reason
// recorded on every session [Manager.RebindEngine] invalidates.
const RebindReasonEngineRebind = "This node's audio output settings changed. Start this audio again."

// RebindEngine invalidates every session with an active engine handle
// (never a silent drop: each is set to StateFailed with
// [pkgaudio.FaultRouteChanged] and persisted, see
// [Manager.invalidateActiveSessionsLocked]), swaps m.engine's backing
// implementation via engine.Set, then retries every session
// [Manager.deferRestoreLocked] deferred — in that order, and all under
// rebindMu, so a second RebindEngine call (a second audio.node binding
// delivered concurrently — see rebindMu's own doc comment) can never
// interleave with any part of this one. engine must be the same
// [*SwitchableEngine] this Manager was constructed with; a caller that
// passes any other Engine here defeats this method's whole reason to
// exist, since m.engine itself never changes identity. ctx bounds the
// retry's own prepare/Load/Start calls — pass a context tied to agent
// shutdown, not context.Background(), so a binding delivered while the
// agent is exiting does not run those uncancellably.
func (m *Manager) RebindEngine(ctx context.Context, engine *SwitchableEngine, next Engine, reason string) Engine {
	m.rebindMu.Lock()
	defer m.rebindMu.Unlock()
	m.invalidateActiveSessions(reason)
	// Bumped before the swap, so no evaluation can read the new engine's
	// sink clock while still believing it is anchored to the old one.
	m.engineEpoch.Add(1)
	prev := engine.Set(next)
	m.dropLTCTest(ctx)
	// A nil next detaches the node (rebuild closes the outgoing engine
	// before it probes the device); there is nothing to retry a deferred
	// restore against until the replacement is bound.
	if next != nil {
		m.retryDeferredRestores(ctx)
	}
	return prev
}

// retryDeferredRestores re-runs restoreOne for every session
// deferRestoreLocked deferred, now that engine.Set has just given
// m.engine a real backing implementation. Draining the set before
// looping, rather than while iterating it, makes a second RebindEngine
// firing concurrently with this one race onto a snapshot rather than a
// live map, and it guarantees a session already retried here is removed
// from pendingEngineRestore win or lose (restoreOne itself resolves it
// to either Playing/Paused or a genuine Failed), so a later RebindEngine
// call — the next audio.node binding, or any rebind after that — never
// re-triggers it and never double-starts it.
func (m *Manager) retryDeferredRestores(ctx context.Context) {
	m.mu.Lock()
	ids := make([]pkgaudio.SessionID, 0, len(m.pendingEngineRestore))
	for id := range m.pendingEngineRestore {
		ids = append(ids, id)
	}
	m.pendingEngineRestore = nil
	m.mu.Unlock()

	for _, id := range ids {
		if m.holdRestoreForClock(ctx, id) {
			continue
		}
		if err := m.restoreOne(ctx, id, true); err != nil {
			m.logf("audio session %s: deferred restore failed: %v", id, err)
		}
	}
}

// invalidateActiveSessions fails every session currently in a state that
// implies a live engine handle. Called before [SwitchableEngine.Set]
// swaps the backing engine out from under every existing handle. A
// session deferRestoreLocked left in Playing/Preparing/Paused with no
// engine handle actually loaded (handleLoaded false) is deliberately
// excluded: it never held a handle on the outgoing engine, so there is
// nothing here to invalidate, and failing it here would be exactly the
// defect this deferral exists to prevent.
func (m *Manager) invalidateActiveSessions(reason string) {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()

	for _, s := range sessions {
		s.mu.Lock()
		if sessionStateImpliesHandleLocked(s.state) && s.handleLoaded {
			s.state = pkgaudio.StateFailed
			s.setFaultLocked(pkgaudio.FaultRouteChanged, reason)
			s.handle = ""
			s.handleLoaded = false
			s.timingKnown = false
			// The outgoing engine is discarded whole, so only the new
			// engine's state matters: it starts with no owner. A staged
			// handle is discarded the same way, directly, never through
			// discardStageLocked's own Release call -- that call would
			// address the engine already being swapped out from under it.
			s.schedule = nil
			s.stage = nil
			m.ltc.release(s.id)
			s.persistBestEffortLocked("engine rebind")
		}
		s.mu.Unlock()
	}
}

// sessionStateImpliesHandleLocked reports whether state is one this
// package only ever reaches with a loaded (or loading) engine handle
// behind it — the set [Manager.invalidateActiveSessions] must fail
// rather than leave silently pointing at a handle the new engine has
// never heard of.
func sessionStateImpliesHandleLocked(state pkgaudio.State) bool {
	switch state {
	case pkgaudio.StatePreparing, pkgaudio.StateReady, pkgaudio.StatePlaying, pkgaudio.StatePaused:
		return true
	default:
		return false
	}
}

func (m *Manager) logf(format string, args ...any) {
	if m.logger != nil {
		m.logger.Warn(fmt.Sprintf(format, args...))
	}
}

// reasonNotYetConfirmed is reported when the engine has not yet shown the
// result of a request.
const reasonNotYetConfirmed = "Audio result not yet confirmed. Check again shortly."

const (
	reasonAudioNotSetUp        = "Audio session not configured on this node. Configure it and try again."
	reasonNextAudioNotPrepared = "Next audio not prepared. Prepare it before switching."
)

// engineFailureReason is the line an operator reads for an engine failure.
// The engine's own error goes to this node's log.
func (m *Manager) engineFailureReason(err error) string {
	m.logf("audio: engine call failed: %v", err)
	if errors.Is(err, ErrNoEngineBinding) {
		return "No audio engine is connected yet. Retry once one connects."
	}
	switch pkgaudio.ClassifyFault(err) {
	case pkgaudio.FaultDecodeFailure:
		return "This audio file could not be played. Export it again and upload it."
	case pkgaudio.FaultMediaDisappeared:
		return "The audio file is missing from this node. Upload it again."
	case pkgaudio.FaultRouteChanged:
		return "This node's audio output changed. Check the output, then start again."
	case pkgaudio.FaultPipelineCrash:
		return "This node's audio engine stopped. Start the audio again."
	case pkgaudio.FaultFreeze:
		return "This node's audio engine stopped responding. Start the audio again."
	case pkgaudio.FaultTimingAuthorityLost:
		return "This node lost its clock. Check the clock, then start again."
	}
	return "This node's audio engine reported a fault. Check this node's log."
}

// startTiming is where one start spent its time, phase by phase, so a
// slow press-to-sound can be attributed from the node's log alone.
type startTiming struct {
	scheduled, loaded                              bool
	queued, load, resolve, wait, duck, engineStart time.Duration
}

// laps returns a function that reports the time since its previous call.
func (*startTiming) laps(now func() time.Time) func() time.Duration {
	last := now()
	return func() time.Duration {
		t := now()
		d := t.Sub(last)
		last = t
		return d
	}
}

func (m *Manager) logStartTiming(id pkgaudio.SessionID, t startTiming, outcome pkgaudio.OutcomeResult) {
	if m.logger == nil {
		return
	}
	m.logger.Info("audio session start timing",
		"sessionId", string(id), "outcome", string(outcome.Outcome),
		"scheduled", t.scheduled, "loadedInStart", t.loaded,
		"queuedMs", t.queued.Milliseconds(), "loadMs", t.load.Milliseconds(),
		"resolveScheduleMs", t.resolve.Milliseconds(), "waitForInstantMs", t.wait.Milliseconds(),
		"duckMs", t.duck.Milliseconds(), "engineStartMs", t.engineStart.Milliseconds(),
		"totalMs", (t.queued + t.load + t.resolve + t.wait + t.duck + t.engineStart).Milliseconds())
}

func (m *Manager) getOrCreate(id pkgaudio.SessionID) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		return s
	}
	s := newSession(id, m)
	m.sessions[id] = s
	return s
}

func (m *Manager) get(id pkgaudio.SessionID) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

// LoadedMediaIdentity reports the identity of the media id's engine handle
// is CURRENTLY loaded against (the same [itemIdentity] comparison
// [Manager.Promote] judges a staged handle by), so a caller can check
// whether a session already holds a candidate media (see
// [TargetMediaIdentity]) before deciding whether to Apply and Prepare it
// again. ok is false when id does not exist or holds no loaded handle: a
// session that has never prepared, or was cleared, is exactly as useless
// to a caller here as one that was never created.
func (m *Manager) LoadedMediaIdentity(id pkgaudio.SessionID) (identity string, ok bool) {
	s, exists := m.get(id)
	if !exists {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.handleLoaded {
		return "", false
	}
	return s.loadedIdentity, true
}

// Snapshot returns fresh, read-only telemetry for every session this
// Manager currently holds — the retained observation surface. It never
// mutates any command-facing session state and never consults
// [Manager.gateAvailability]. Each session goes through [Session.
// snapshotWithBudget], not a direct Lock/Unlock, so one session wedged
// inside a bounded engine call cannot delay every other session's
// telemetry in the same call — see that method's own doc comment.
func (m *Manager) Snapshot(ctx context.Context) []SessionSnapshot {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	corrupt := m.corruptSessions
	m.mu.Unlock()

	out := make([]SessionSnapshot, 0, len(sessions)+len(corrupt))
	for _, s := range sessions {
		out = append(out, s.snapshotWithBudget(ctx, snapshotLockBudget))
	}
	for _, c := range corrupt {
		out = append(out, corruptSessionSnapshot(c))
	}
	return out
}

// corruptSessionSnapshot builds a synthetic, non-addressable
// [SessionSnapshot] for one [CorruptSessionRecord]: State Failed, Fault
// Other, and an id derived from the filename so an operator can find and
// remove the bad file — never a real session id, and never something a
// command can target, since nothing was actually recovered to act on.
func corruptSessionSnapshot(c CorruptSessionRecord) SessionSnapshot {
	return SessionSnapshot{
		ID:          pkgaudio.SessionID("corrupt-session-file:" + c.Filename),
		State:       pkgaudio.StateFailed,
		Fault:       pkgaudio.FaultOther,
		FaultReason: fmt.Sprintf("persisted session file %q could not be recovered: %s", c.Filename, c.Reason),
	}
}

// gateAvailability is the single choke point that keeps this seam honest
// about what it is: a Refused or Failed outcome (a structural decision —
// bad invocation, stale revision, invalid params, no media to act on)
// stands as-is, because it reflects the session layer's own logic, proven
// against [FakeEngine] on purpose. Every other outcome — anything that
// would otherwise claim audible playback actually happened — is replaced
// with Unconfirmable and m.engine's own unavailability reason. No caller
// of Manager can ever receive Started, Position, Stopped, or Completed
// while the wired Engine is unavailable.
func (m *Manager) gateAvailability(outcome pkgaudio.OutcomeResult) pkgaudio.OutcomeResult {
	if ok, reason := m.engine.Available(); !ok {
		switch outcome.Outcome {
		case pkgaudio.OutcomeRefused, pkgaudio.OutcomeFailed:
			return outcome
		default:
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeUnconfirmable, Reason: reason}
		}
	}
	return outcome
}

// Apply merges req onto id's desired state (creating id if it does not
// exist) — "create" and "revise" are the same operation applied to an
// empty or non-empty session. Reported as OutcomePosition: acceptance is
// evidenced
// by the resulting desired state, not by an engine transition — apply
// never touches the engine.
func (m *Manager) Apply(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, req pkgaudio.ApplyRequest) pkgaudio.OutcomeResult {
	s := m.getOrCreate(id)
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		merged, _, err := req.Merge(s.desired)
		if err != nil {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: err.Error()}
		}
		// "unsupported" only ever appears in an adapter's own capability
		// report (AUDIO-ENGINE section 9): a session may never desire it.
		if merged.MixPolicy != nil && *merged.MixPolicy == pkgaudio.MixPolicyUnsupported {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: `mix policy "unsupported" cannot be requested directly.`}
		}
		s.desired = merged
		if s.currentIndex < 0 {
			s.currentIndex = 0
		}
		if item, ok := s.currentItemLocked(); ok {
			s.currentItemID = item.ItemID
		}
		if s.state == pkgaudio.StateUnknown {
			s.state = pkgaudio.StateReady
		}
		// A session that just stopped being a show session (or never was
		// one) must not keep reporting a stale LTC claim it no longer
		// earns — the same clear-on-exit stopLTCLocked applies to a
		// commanded stop, whether or not this session ever actually held
		// the run.
		if !isShowSessionLocked(s) && s.ltcClaimState != LTCClaimNone && s.ltcClaimState != "" {
			m.stopLTCLocked(ctx, s)
		}
		return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomePosition})
	})
	return res.outcome
}

// Prepare gates readiness — a missing, changed, or undecodable asset
// fails here rather than at Start — and loads the current item without
// starting it.
//
// It is also where a scheduled start's own budget comes from: RES-019
// section 6's coordinator picks T0 from the node ready times it is
// given, so how long this call took to open, decode and preroll the item
// is reported alongside readiness rather than left for the coordinator
// to guess. See [Manager.PrerollLatency].
func (m *Manager) Prepare(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reasonAudioNotSetUp}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		if refused, stopped := m.refuseStopped(ctx, id); stopped {
			return refused
		}
		dispatchedAt := m.now()
		item, ok := s.currentItemLocked()
		if !ok {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "Audio session has no file or playlist. Select one before preparing."}
		}
		// Prepare never leaves a session Playing (it ends Ready or
		// Failed), so any LTC run it owned from before must stop
		// regardless of which of those two this call reaches.
		m.stopLTCLocked(ctx, s)
		s.releaseEngineLocked(ctx)
		obs, err := s.prepareLocked(ctx, item)
		if err != nil {
			s.state = pkgaudio.StateFailed
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		s.state = pkgaudio.StateReady
		s.timingKnown = true
		s.prerollLatency, s.prerollKnown = m.now().Sub(dispatchedAt), true
		return m.gateAvailability(confirmLocked(pkgaudio.StateReady, pkgaudio.OutcomePosition, obs, dispatchedAt))
	})
	return res.outcome
}

// Start prepares (if not already prepared) and starts the current item
// from its bookmark position, or 0 with no bookmark, on arrival.
func (m *Manager) Start(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	return m.start(ctx, id, invocation, revision, nil, nil, nil)
}

// StartAt is [Manager.Start] against a media-clock start instant
// (pkg/audio.ParamScheduledAtNs): atNs is a reading of THIS node's media
// clock, and the first sample is presented at it rather than on arrival.
//
// A T0 this node's media clock has already passed is REFUSED with
// [pkgaudio.ReasonScheduledStartInPast]. It is not clamped to now and it
// does not start late: a node that starts late is audible, and a node
// that refused is legible.
//
// A node whose clock provider is not locked ignores atNs entirely,
// starts on arrival exactly as [Manager.Start] does, and says so in the
// outcome's own reason rather than silently discarding the schedule.
func (m *Manager) StartAt(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, atNs int64) pkgaudio.OutcomeResult {
	return m.start(ctx, id, invocation, revision, &atNs, nil, nil)
}

// StartAtPosition is [Manager.StartAt] with the play head set to position
// on the SAME engine call, rather than [Manager.Start]'s own bookmark-or-
// zero position. A Start-then-Seek pair cannot present position at atNs:
// Start always begins from the bookmark (or 0), and Seek only re-anchors
// an ALREADY-STARTED handle, so between the two calls the engine has
// already presented from the wrong position for one buffer, audible on
// a single node, and on a multi-node scheduled start (ADR-049 decision
// 3) a different wrong position per node, since each reaches its own
// Seek at a different wall-clock moment. position overrides whatever
// bookmark this session holds; it is never itself persisted as one.
func (m *Manager) StartAtPosition(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, atNs int64, position time.Duration) pkgaudio.OutcomeResult {
	return m.start(ctx, id, invocation, revision, &atNs, &position, nil)
}

// StartFrom is [Manager.Start] begun at a caller-named playlist item and
// position (pkg/audio.ParamStartItemID and its siblings) rather than at
// this session's own bookmark or item zero. atNs is optional and means
// exactly what it means on [Manager.StartAt]. The point names the item
// against THIS session's current playlist, and a point naming an item
// that playlist does not have there is refused rather than approximated.
//
// The night bed's rejoin path is the caller: a node whose bed session
// vanished is applied afresh, which leaves it at item zero, and must
// then begin where the nodes still playing the bed are.
func (m *Manager) StartFrom(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, atNs *int64, point ResumePoint) pkgaudio.OutcomeResult {
	position := point.Position
	return m.start(ctx, id, invocation, revision, atNs, &position, &point)
}

func (m *Manager) start(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, scheduledAtNs *int64, explicitPosition *time.Duration, startPoint *ResumePoint) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reasonAudioNotSetUp}
	}
	s.mu.Lock()

	// duckedBeforeStart records whether the exec below actually dispatched
	// a pre-start duck for this invocation (never merely decided to): see
	// its own assignment inside exec for why this session's start must
	// restore that duck when it does not end Playing.
	duckedBeforeStart := false
	timing := startTiming{scheduled: scheduledAtNs != nil}
	lap := timing.laps(m.now)

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		timing.queued = lap()
		if refused, stopped := m.refuseStopped(ctx, id); stopped {
			return refused
		}
		if startPoint != nil {
			if err := s.applyResumePointLocked(*startPoint); err != nil {
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: err.Error()}
			}
		}
		item, ok := s.currentItemLocked()
		if !ok {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "Audio session has no file or playlist. Select one before starting."}
		}
		// A paused session whose bookmark still names the item currently
		// loaded is a Resume, not a Start: under the known pause-fidelity
		// limitation the engine's own position may have moved on since the
		// pause, so replaying the bookmark here would seek it backwards
		// rather than continue it. A bookmark for a different item (an
		// Apply landed while paused) is not this case and falls through to
		// the ordinary stale-handle handling below.
		if s.state == pkgaudio.StatePaused && s.bookmark != nil && s.bookmark.Identity == itemIdentity(item) {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "This audio is paused. Resume it instead of starting it."}
		}
		// A handle loaded for a now-superseded item identity (a media or
		// playlist revision landed via Apply between Prepare and Start) is
		// as stale as no handle at all: starting it would play the OLD
		// content while every other surface reports the new one.
		s.endDelayMuteLocked(ctx)
		if !s.handleLoaded || s.loadedIdentity != itemIdentity(item) || s.handleDelayMutedLocked() {
			timing.loaded = true
			s.releaseEngineLocked(ctx)
			_, err := s.prepareLocked(ctx, item)
			timing.load = lap()
			if err != nil {
				// No audio.node binding has arrived yet (the same boot
				// window restoreOne's deferral exists for): a session
				// with no other issue must not be permanently converted
				// to Failed on disk just because a command reached it
				// before the binding did. Refuse without touching
				// s.state, so dispatch's own persist re-writes the same
				// state that was already there, not a new one.
				if errors.Is(err, ErrNoEngineBinding) {
					return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "No audio engine is connected yet. Retry once one connects."}
				}
				s.state = pkgaudio.StateFailed
				m.stopLTCLocked(ctx, s)
				return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
			}
		}
		own := s.handle
		var position time.Duration
		if explicitPosition != nil {
			position = *explicitPosition
		} else {
			var err error
			position, err = s.resolveBookmarkPositionLocked(item)
			if err != nil {
				// Visible and self-healing: the operator sees
				// exactly why this Start was refused, and the stale bookmark
				// is cleared so a subsequent Start is not refused forever by
				// the same dead reference.
				s.bookmark = nil
				m.logf("audio session %s: saved pause position could not be resolved and was cleared: %v", id, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "The saved pause position no longer applies and was cleared. Start again."}
			}
		}
		sched, scheduleNote, refusal := m.resolveScheduleLocked(ctx, scheduledAtNs)
		timing.resolve = lap()
		if refusal != nil {
			return *refusal
		}
		if sched != nil {
			err := sched.waitUntilT0(ctx)
			timing.wait = lap()
			if err != nil {
				m.logf("audio session %s: wait for the scheduled start was cut short: %v", id, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: "Scheduled audio start interrupted. Start the audio again."}
			}
		}

		// Owner ruling 2026-09-18: duck the bed first, then start — an
		// announcement must never present its own first sample while the
		// bed underneath it is still at full level. Ducking another
		// session takes ITS lock (see [Manager.duckLowerPriority]'s own
		// doc comment on why that can never happen while this session's
		// own lock is also held: two ducks racing each other would
		// deadlock), so this is a deliberate, narrow exception to
		// [Session.dispatch]'s "exec must not lock the session" rule:
		// s.mu is released for exactly the duck dispatch itself (fast —
		// it only fires off engine.Fade calls, it never blocks on their
		// completion) and reacquired immediately after. The wait for the
		// fade to actually finish then runs with s.mu held again, the
		// same as the scheduled-start wait just above already does for
		// up to maxScheduledStartLead: it touches no other session, so
		// it carries none of the duck dispatch's own deadlock risk, and
		// holding it keeps this call atomic against a concurrent command
		// on this exact session for a bounded, small (configured,
		// default 200ms) addition to a start that already blocks at
		// least that long for prepare and, often, the schedule wait.
		// duckedBeforeStart, set the instant the duck is actually
		// dispatched (never merely decided), is read below once s.mu is
		// released again, so a start that ends anywhere but Playing
		// restores the duck it already applied instead of leaving the
		// bed held down under an announcement that never played.
		if s.desired.MixPolicy != nil && *s.desired.MixPolicy == pkgaudio.MixPolicyDuck {
			var duckerRole pkgaudio.SourceRole
			if s.desired.SourceRole != nil {
				duckerRole = *s.desired.SourceRole
			}
			fadeMs := m.SettingsSnapshot().DuckFadeDurationMs
			s.mu.Unlock()
			m.duckLowerPriority(ctx, id, duckerRole)
			s.mu.Lock()
			duckedBeforeStart = true
			// Every node applies the same configured fade length after
			// the same scheduled instant, so the effective start instant
			// this announcement anchors its own timeline to (below) is
			// shifted by exactly that length too — never a measured or
			// earlier value, so nodes given the same T0 stay in step.
			if sched != nil {
				sched.t0 = sched.t0.Add(time.Duration(fadeMs) * time.Millisecond)
			}
			if err := m.waitDuckFade(ctx, fadeMs); err != nil {
				m.logf("audio session %s: background fade before the start was cut short: %v", id, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: "Background fade interrupted before audio started. Start the audio again."}
			}
		}

		timing.duck = lap()
		if refused, stopped := m.refuseLoadedStartLocked(ctx, s, own); stopped {
			return refused
		}
		dispatchedAt := m.now()
		// This call can still fail for a real engine reason
		// (ClassifyFault below covers those), but never with
		// ErrNoEngineBinding specifically: the branch above already
		// refused and returned if prepareLocked's own Load hit that —
		// the earliest engine call this method makes — so by the time
		// this line runs, m.engine has resolved to SOME bound
		// implementation.
		obs, err := s.mgr.engine.Start(ctx, s.handle, position)
		timing.engineStart = lap()
		if err != nil {
			s.state = pkgaudio.StateFailed
			s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
			// Drop the handle so the ordinary operator retry re-prepares
			// instead of calling into this same stale handle and failing
			// identically.
			s.releaseEngineLocked(ctx)
			m.stopLTCLocked(ctx, s)
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		s.state = pkgaudio.StatePlaying
		s.timingKnown = true
		s.bookmark = nil
		s.lastObservedAt = obs.ObservedAt
		m.startLTCLocked(ctx, s, position)
		m.anchorTimelineLocked(ctx, s, sched, position)
		m.anchorItemScheduleLocked(ctx, s, sched, position)
		out := m.gateAvailability(confirmLocked(pkgaudio.StatePlaying, pkgaudio.OutcomeStarted, obs, dispatchedAt))
		if scheduleNote != "" && out.Reason == "" {
			out.Reason = scheduleNote
		}
		return out
	})

	// Interrupt resolution and restoring a duck applied before a start
	// that did not end Playing both need to lock OTHER sessions, so they
	// must run after s.mu is released — see [Manager.duckLowerPriority]'s
	// doc comment; this path, like that one, never holds two sessions'
	// locks at once.
	started := res.executed && s.state == pkgaudio.StatePlaying
	interrupt := res.executed && s.state == pkgaudio.StatePlaying && s.desired.MixPolicy != nil && *s.desired.MixPolicy == pkgaudio.MixPolicyInterrupt
	var role pkgaudio.SourceRole
	if s.desired.SourceRole != nil {
		role = *s.desired.SourceRole
	}
	s.mu.Unlock()

	if res.executed {
		m.logStartTiming(id, timing, res.outcome)
	}
	if duckedBeforeStart && !started {
		// The announcement never actually reached Playing (a failed
		// engine.Start, or the duck fade's own wait was cut short): the
		// bed must not stay held down under a duck no announcement is
		// using, exactly as if the announcement had ended.
		m.restoreDucked(ctx, id)
	}
	if interrupt {
		m.interruptLowerPriority(ctx, id, role)
	}
	// And the other direction: this session may itself have started
	// underneath a higher-priority session already playing with a duck or
	// interrupt policy. Runs regardless of whether this one ducks others
	// - a show session can duck background and be ducked by an
	// announcement at the same time.
	if started {
		m.submitToActivePolicies(ctx, id, role)
	}
	return res.outcome
}

// Promote moves the already-loaded engine handle from fromID onto toID
// and starts it there, skipping the load Start would otherwise do. It
// exists for exactly one case: a session prepared ahead of time under a
// temporary staging id, once the cue it was staged for is confirmed to
// be the one actually activating, needs to become the well-known show
// session (cueActivationAudioSessionID) without repeating the media
// load that staging already paid for.
//
// toID must already exist — the caller's own Apply against toID (which
// creates it if needed, see getOrCreate's own doc comment) must run
// before Promote, exactly as it already must before Prepare or Start.
// Promote itself calls m.get, never m.getOrCreate, for both fromID and
// toID: it moves a handle between two sessions that already exist, and
// creates neither. getOrCreate's single caller remains Apply.
//
// fromID must be Ready with a loaded handle whose identity matches
// toID's own current desired item (itemIdentity, the same comparison
// Start already makes against its own prior handle). A mismatch —
// wrong guess, or a fresher Apply landed on toID after fromID was
// staged — refuses without touching either session's engine state; the
// caller falls back to Prepare+Start on toID exactly as it would if
// nothing had been staged, and Clear on fromID to discard the stale
// stage (see internal/agent/cueactivationops.go's own bookkeeping).
//
// Never acquires fromID's and toID's session locks at the same time.
// Every other cross-session operation in this file (duckLowerPriority,
// interruptLowerPriority, submitToActivePolicies) holds that same
// invariant, releasing s.mu before locking another session — see
// Manager.duckLowerPriority's own doc comment. Promote's two sessions
// are both fixed, well-known ids, never chosen at runtime, so a
// consistent lock order between them is trivial to state and hold: to
// first (read-only), then from, then to again (the mutating dispatch).
// This is documented here because it is the one place in this file
// that locks two sessions in the same call, and it must never be
// extended to lock them concurrently without re-deriving this
// argument.
//
// Promote reads and writes neither session's owner field. That field
// is coordinator-stamped desired state, not agent mechanics, and an
// absent owner is what lets a session retire on its own — clearing
// fromID's own owner here would make the emptied staging session
// permanently unretirable instead.
func (m *Manager) Promote(ctx context.Context, fromID, toID pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	return m.promote(ctx, fromID, toID, invocation, revision, nil, nil)
}

// PromoteAtPosition is [Manager.Promote] plus [Manager.StartAtPosition]'s
// own scheduled-T0 and explicit-position behavior: it moves fromID's
// already-loaded handle onto toID exactly as Promote does, skipping the
// load a Prepare would otherwise pay for, but waits for atNs on THIS
// node's media clock and presents position on the SAME engine call,
// never a Start-then-Seek pair, for the identical single-buffer-glitch
// reason [Manager.StartAtPosition]'s own doc comment states. A node whose
// clock provider is not locked ignores atNs, promotes on arrival exactly
// as Promote does, and says so in the outcome's own reason, matching
// StartAtPosition's identical fallback.
func (m *Manager) PromoteAtPosition(ctx context.Context, fromID, toID pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, atNs int64, position time.Duration) pkgaudio.OutcomeResult {
	return m.promote(ctx, fromID, toID, invocation, revision, &atNs, &position)
}

// promote is [Manager.Promote] and [Manager.PromoteAtPosition]'s shared
// implementation, one Promote-then-schedule dial over [Manager.start]'s
// own scheduledAtNs/explicitPosition shape. scheduledAtNs and
// explicitPosition are both nil for the plain [Manager.Promote] path,
// which must reproduce that method's pre-existing behavior exactly: the
// timeline/item-schedule anchoring calls below only ever run when
// scheduledAtNs is non-nil, so an ordinary Promote (never previously
// anchored) is untouched.
func (m *Manager) promote(ctx context.Context, fromID, toID pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, scheduledAtNs *int64, explicitPosition *time.Duration) pkgaudio.OutcomeResult {
	to, ok := m.get(toID)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reasonAudioNotSetUp}
	}
	from, ok := m.get(fromID)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reasonNextAudioNotPrepared}
	}

	to.mu.Lock()
	item, ok := to.currentItemLocked()
	if !ok {
		to.mu.Unlock()
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "Audio session has no file or playlist. Select one before switching."}
	}
	wantIdentity := itemIdentity(item)
	to.mu.Unlock()

	from.mu.Lock()
	switch {
	case from.state != pkgaudio.StateReady:
		from.mu.Unlock()
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reasonNextAudioNotPrepared}
	case !from.handleLoaded:
		from.mu.Unlock()
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "The prepared audio is no longer loaded. Prepare it again."}
	case from.loadedIdentity != wantIdentity:
		from.mu.Unlock()
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "Prepared audio does not match the requested file or playlist. Prepare it again."}
	case from.handleDelayMutedLocked():
		// This handle can never be heard, so toID loads its own.
		from.mu.Unlock()
		return m.start(ctx, toID, invocation, revision, scheduledAtNs, explicitPosition, nil)
	}
	handle := from.handle
	capturedIdentity := from.loadedIdentity
	from.handle = ""
	from.handleLoaded = false
	from.loadedIdentity = ""
	from.state = pkgaudio.StateStopped
	from.timingKnown = false
	from.persistBestEffortLocked("promoted to show session")
	from.mu.Unlock()

	to.mu.Lock()

	// duckedBeforeStart mirrors [Manager.start]'s own field: whether the
	// exec below actually dispatched a pre-start duck for this
	// invocation, read once to.mu is released again to decide whether a
	// promote that does not end Playing must restore it.
	duckedBeforeStart := false

	res := to.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		item, ok := to.currentItemLocked()
		if !ok || itemIdentity(item) != wantIdentity {
			relCtx, relCancel := boundedObserveContext(ctx)
			if err := m.engine.Release(relCtx, handle); err != nil {
				m.logf("audio session %s: engine release of an orphaned promoted handle failed: %v", toID, err)
			}
			relCancel()
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "The audio changed during the switch. Prepare and start it again."}
		}
		if refused, stopped := m.refuseStopped(ctx, toID); stopped {
			relCtx, relCancel := boundedObserveContext(ctx)
			if err := m.engine.Release(relCtx, handle); err != nil {
				m.logf("audio session %s: engine release of a stopped promoted handle failed: %v", toID, err)
			}
			relCancel()
			return refused
		}
		// Release whatever handle to already holds before taking the
		// staged one, or it survives in the engine, unaddressable by
		// any session.
		if to.handleLoaded {
			to.releaseEngineLocked(ctx)
		}
		to.endDelayMuteLocked(ctx)
		to.handle = handle
		to.handleLoaded = true
		to.loadedIdentity = capturedIdentity
		var position time.Duration
		if explicitPosition != nil {
			position = *explicitPosition
		} else {
			var err error
			position, err = to.resolveBookmarkPositionLocked(item)
			if err != nil {
				to.bookmark = nil
				m.logf("audio session %s: saved pause position could not be resolved and was cleared: %v", toID, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "The saved pause position no longer applies and was cleared. Start again."}
			}
		}
		sched, scheduleNote, refusal := m.resolveScheduleLocked(ctx, scheduledAtNs)
		if refusal != nil {
			return *refusal
		}
		if sched != nil {
			if err := sched.waitUntilT0(ctx); err != nil {
				m.logf("audio session %s: wait for the scheduled start was cut short: %v", toID, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: "Scheduled audio start interrupted. Start the audio again."}
			}
		}

		// Duck the bed before starting here too — see [Manager.start]'s
		// identical block for the full reasoning (owner ruling
		// 2026-09-18, the deadlock this avoids, and why holding to.mu
		// across the fade wait itself, but not across duckLowerPriority,
		// is the chosen tradeoff).
		if to.desired.MixPolicy != nil && *to.desired.MixPolicy == pkgaudio.MixPolicyDuck {
			var duckerRole pkgaudio.SourceRole
			if to.desired.SourceRole != nil {
				duckerRole = *to.desired.SourceRole
			}
			fadeMs := m.SettingsSnapshot().DuckFadeDurationMs
			to.mu.Unlock()
			m.duckLowerPriority(ctx, toID, duckerRole)
			to.mu.Lock()
			duckedBeforeStart = true
			if sched != nil {
				sched.t0 = sched.t0.Add(time.Duration(fadeMs) * time.Millisecond)
			}
			if err := m.waitDuckFade(ctx, fadeMs); err != nil {
				m.logf("audio session %s: background fade before the start was cut short: %v", toID, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: "Background fade interrupted before audio started. Start the audio again."}
			}
		}

		if refused, stopped := m.refuseLoadedStartLocked(ctx, to, handle); stopped {
			return refused
		}
		dispatchedAt := m.now()
		obs, err := to.mgr.engine.Start(ctx, to.handle, position)
		if err != nil {
			to.state = pkgaudio.StateFailed
			to.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
			to.releaseEngineLocked(ctx)
			m.stopLTCLocked(ctx, to)
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		to.state = pkgaudio.StatePlaying
		to.timingKnown = true
		to.bookmark = nil
		to.lastObservedAt = obs.ObservedAt
		m.startLTCLocked(ctx, to, position)
		if scheduledAtNs != nil {
			m.anchorTimelineLocked(ctx, to, sched, position)
			m.anchorItemScheduleLocked(ctx, to, sched, position)
		}
		out := m.gateAvailability(confirmLocked(pkgaudio.StatePlaying, pkgaudio.OutcomeStarted, obs, dispatchedAt))
		if scheduleNote != "" && out.Reason == "" {
			out.Reason = scheduleNote
		}
		return out
	})

	// Interrupt resolution and restoring a duck applied before a promote
	// that did not end Playing both need to lock OTHER sessions, so they
	// must run after to.mu is released — see [Manager.duckLowerPriority]'s
	// doc comment; this path, like that one, never holds two sessions'
	// locks at once.
	// The same shape Start's own tail uses: read to's own state/desired
	// here, while to.mu is still held, never after Unlock.
	started := res.executed && to.state == pkgaudio.StatePlaying
	interrupt := res.executed && to.state == pkgaudio.StatePlaying && to.desired.MixPolicy != nil && *to.desired.MixPolicy == pkgaudio.MixPolicyInterrupt
	var role pkgaudio.SourceRole
	if to.desired.SourceRole != nil {
		role = *to.desired.SourceRole
	}
	to.mu.Unlock()

	if !res.executed {
		relCtx, relCancel := boundedObserveContext(ctx)
		if err := m.engine.Release(relCtx, handle); err != nil {
			m.logf("audio session %s: engine release of an unpromoted staged handle failed: %v", toID, err)
		}
		relCancel()
	}

	if duckedBeforeStart && !started {
		// The promoted session never actually reached Playing: the bed
		// must not stay held down under a duck no announcement is using,
		// exactly as if the announcement had ended.
		m.restoreDucked(ctx, toID)
	}
	if interrupt {
		m.interruptLowerPriority(ctx, toID, role)
	}
	if started {
		m.submitToActivePolicies(ctx, toID, role)
	}
	return res.outcome
}

// PauseResult is [Manager.PauseWithBookmark]'s pause outcome together
// with that SAME pause's own bookmark evidence: both read under one
// lock acquisition, never a second, separately locked read that a
// concurrent Clear/Stop/Resume for the same session could race between
// the two (ADR-049 decision 4's own pause-result contract).
type PauseResult struct {
	Outcome  pkgaudio.OutcomeResult
	Bookmark pkgaudio.Bookmark
	Known    bool
}

// Pause suspends the current item, marking timing unresolved until the
// next fresh observation.
func (m *Manager) Pause(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	return m.PauseWithBookmark(ctx, id, invocation, revision).Outcome
}

// PauseWithBookmark is [Manager.Pause] plus this exact pause's own
// bookmark evidence, read while s.mu is still held from the pause
// itself. A coordinator needs the pushed-resume-point evidence
// (ADR-049 decision 4) to come from the pause that produced it, never a
// second call that could land after some other command already tore the
// bookmark down.
func (m *Manager) PauseWithBookmark(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) PauseResult {
	s, ok := m.get(id)
	if !ok {
		return PauseResult{Outcome: pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session does not exist"}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		if !s.handleLoaded {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "no active playback to pause"}
		}
		s.timeline = nil
		// Pauses and fades into a show are not scheduled (ADR-049
		// decision 8): a resume is a fresh scheduled start-at-position,
		// re-anchored from wherever it lands, never a continuation of
		// this schedule's own arithmetic.
		s.schedule = nil
		s.discardStageLocked(ctx)
		s.timingKnown = false
		dispatchedAt := m.now()
		obs, err := s.mgr.engine.Pause(ctx, s.handle)
		if err != nil {
			s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		s.state = pkgaudio.StatePaused
		s.bookmark = &pkgaudio.Bookmark{ItemID: s.currentItemID, Identity: s.loadedIdentity, Index: s.currentIndex, Position: obs.Position}
		if s.desired.Playlist != nil {
			s.bookmark.PlaylistRevision = s.desired.Playlist.OwnerRevision
		}
		s.timingKnown = true
		s.lastObservedAt = obs.ObservedAt
		m.stopLTCLocked(ctx, s)
		return m.gateAvailability(confirmLocked(pkgaudio.StatePaused, pkgaudio.OutcomePosition, obs, dispatchedAt))
	})
	if s.bookmark == nil {
		return PauseResult{Outcome: res.outcome}
	}
	return PauseResult{Outcome: res.outcome, Bookmark: *s.bookmark, Known: true}
}

// Resume continues from Pause's bookmark position. point, when non-nil,
// overrides that bookmark with a coordinator-named item and position
// instead (ADR-049 decision 4, amended) -- see
// [Session.applyResumePointLocked].
func (m *Manager) Resume(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, point *ResumePoint) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session does not exist"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		if s.state != pkgaudio.StatePaused {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session is not paused"}
		}
		if len(s.interruptedByAll) > 0 {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "An announcement is playing. This audio resumes on its own when it ends."}
		}
		if point != nil {
			if err := s.applyResumePointLocked(*point); err != nil {
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: err.Error()}
			}
		}
		item, ok := s.currentItemLocked()
		if !ok {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session has no media or playlist to resume"}
		}
		// A failed Resume below drops the handle but keeps the session
		// Paused with its bookmark intact, so a plain retry (an operator's
		// or the night loop's own per-tick one) lands here with no handle
		// loaded. Mirrors Manager.Start's stale-handle re-prepare branch,
		// but finishes with Engine.Start at the bookmark's position rather
		// than Engine.Resume: a freshly loaded handle was never paused,
		// so there is nothing for Engine.Resume to continue.
		//
		// A resume point always takes this same branch, even when the
		// loaded handle's own identity already matches: it can still name
		// a position different from wherever that handle is actually
		// paused, and a bare Engine.Resume below has no way to honor that.
		s.endDelayMuteLocked(ctx)
		if point != nil || !s.handleLoaded || s.loadedIdentity != itemIdentity(item) || s.handleDelayMutedLocked() {
			s.releaseEngineLocked(ctx)
			if _, err := s.prepareLocked(ctx, item); err != nil {
				if errors.Is(err, ErrNoEngineBinding) {
					return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "No audio engine is connected yet. Retry once one connects."}
				}
				s.state = pkgaudio.StateFailed
				m.stopLTCLocked(ctx, s)
				return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
			}
			position, err := s.resolveBookmarkPositionLocked(item)
			if err != nil {
				s.bookmark = nil
				m.logf("audio session %s: saved pause position could not be resolved and was cleared: %v", id, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "The saved pause position no longer applies and was cleared. Start again."}
			}
			dispatchedAt := m.now()
			obs, err := s.mgr.engine.Start(ctx, s.handle, position)
			if err != nil {
				s.state = pkgaudio.StateFailed
				s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
				s.releaseEngineLocked(ctx)
				m.stopLTCLocked(ctx, s)
				return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
			}
			s.state = pkgaudio.StatePlaying
			s.timingKnown = true
			s.bookmark = nil
			s.lastObservedAt = obs.ObservedAt
			m.startLTCLocked(ctx, s, position)
			return m.gateAvailability(confirmLocked(pkgaudio.StatePlaying, pkgaudio.OutcomeStarted, obs, dispatchedAt))
		}
		s.timingKnown = false
		dispatchedAt := m.now()
		obs, err := s.mgr.engine.Resume(ctx, s.handle)
		if err != nil {
			s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
			// Drop the handle but keep the session Paused with its
			// bookmark intact: the next Resume re-prepares through the
			// branch above instead of refusing forever against a handle
			// that no longer exists.
			s.releaseEngineLocked(ctx)
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		s.state = pkgaudio.StatePlaying
		s.bookmark = nil
		s.timingKnown = true
		s.lastObservedAt = obs.ObservedAt
		m.startLTCLocked(ctx, s, obs.Position)
		return m.gateAvailability(confirmLocked(pkgaudio.StatePlaying, pkgaudio.OutcomeStarted, obs, dispatchedAt))
	})
	return res.outcome
}

// ResumeAt is [Manager.Resume] against a media-clock resume instant
// (pkg/audio.ParamScheduledAtNs), for a scheduled multi-node bed's own
// resume (ADR-049 decisions 4 and 8). Unlike Resume, it always
// re-prepares and issues a fresh Engine.Start at the resolved position
// rather than Engine.Resume: Engine.Resume has no way to align to an
// instant, and a scheduled resume waits for T0 regardless, so there is no
// latency an already-loaded handle would save by continuing it in place.
//
// point, when non-nil (ADR-049 decision 4, amended), overrides this
// node's own pause bookmark with a coordinator-named item and position
// carried on this same resume call -- see
// [Session.applyResumePointLocked]. Absent, this node resumes from its
// own bookmark exactly as an on-arrival Resume would (decision 4's
// per-node fallback).
func (m *Manager) ResumeAt(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, atNs int64, point *ResumePoint) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session does not exist"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		if s.state != pkgaudio.StatePaused {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session is not paused"}
		}
		if len(s.interruptedByAll) > 0 {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "An announcement is playing. This audio resumes on its own when it ends."}
		}
		if point != nil {
			if err := s.applyResumePointLocked(*point); err != nil {
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: err.Error()}
			}
		}
		item, ok := s.currentItemLocked()
		if !ok {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session has no media or playlist to resume"}
		}
		position, err := s.resolveBookmarkPositionLocked(item)
		if err != nil {
			s.bookmark = nil
			m.logf("audio session %s: saved pause position could not be resolved and was cleared: %v", id, err)
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "The saved pause position no longer applies and was cleared. Start again."}
		}
		// Release and prepare before waiting for the instant, as [Manager.start]
		// does, so preparation time never delays presentation.
		s.endDelayMuteLocked(ctx)
		s.releaseEngineLocked(ctx)
		if _, err := s.prepareLocked(ctx, item); err != nil {
			if errors.Is(err, ErrNoEngineBinding) {
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "No audio engine is connected yet. Retry once one connects."}
			}
			s.state = pkgaudio.StateFailed
			m.stopLTCLocked(ctx, s)
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		sched, scheduleNote, refusal := m.resolveScheduleLocked(ctx, &atNs)
		if refusal != nil {
			// The fresh handle was never started: drop it so the session stays
			// Paused and the next resume re-prepares from the bookmark.
			s.releaseEngineLocked(ctx)
			return *refusal
		}
		if sched != nil {
			if err := sched.waitUntilT0(ctx); err != nil {
				s.releaseEngineLocked(ctx)
				m.logf("audio session %s: wait for the scheduled resume was cut short: %v", id, err)
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: "Scheduled audio resume interrupted. Resume the audio again."}
			}
		}
		dispatchedAt := m.now()
		obs, err := s.mgr.engine.Start(ctx, s.handle, position)
		if err != nil {
			s.state = pkgaudio.StateFailed
			s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
			s.releaseEngineLocked(ctx)
			m.stopLTCLocked(ctx, s)
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		s.state = pkgaudio.StatePlaying
		s.timingKnown = true
		s.bookmark = nil
		s.lastObservedAt = obs.ObservedAt
		m.startLTCLocked(ctx, s, position)
		m.anchorTimelineLocked(ctx, s, sched, position)
		m.anchorItemScheduleLocked(ctx, s, sched, position)
		out := m.gateAvailability(confirmLocked(pkgaudio.StatePlaying, pkgaudio.OutcomeStarted, obs, dispatchedAt))
		if scheduleNote != "" && out.Reason == "" {
			out.Reason = scheduleNote
		}
		return out
	})
	return res.outcome
}

// Seek is a discontinuity: position is re-anchored, never a continuation
// of pre-seek timing.
func (m *Manager) Seek(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision, position time.Duration) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session does not exist"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		if !s.handleLoaded {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "no active playback to seek"}
		}
		// A commanded seek supersedes the schedule: the operator has
		// moved the position deliberately, and a timeline that kept
		// measuring against the old T0 would report that as error and
		// try to seek it back.
		s.timeline = nil
		s.schedule = nil
		s.discardStageLocked(ctx)
		s.timingKnown = false
		dispatchedAt := m.now()
		obs, err := s.mgr.engine.Seek(ctx, s.handle, position)
		if err != nil {
			s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
			return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: m.engineFailureReason(err)})
		}
		s.timingKnown = true
		s.lastObservedAt = obs.ObservedAt
		if s.state == pkgaudio.StatePaused {
			s.bookmark = &pkgaudio.Bookmark{ItemID: s.currentItemID, Identity: s.loadedIdentity, Index: s.currentIndex, Position: obs.Position}
			if s.desired.Playlist != nil {
				s.bookmark.PlaylistRevision = s.desired.Playlist.OwnerRevision
			}
		}
		// A seek is the realignment case: while playing, LTC must jump to
		// the new position's timecode too, never keep emitting the
		// pre-seek one. A seek while paused has no running LTC to
		// realign.
		if s.state == pkgaudio.StatePlaying {
			m.startLTCLocked(ctx, s, obs.Position)
		}
		return m.gateAvailability(confirmLocked(obs.State, pkgaudio.OutcomePosition, obs, dispatchedAt))
	})
	return res.outcome
}

// Advance is the operator-invoked, forced skip to the next playlist item
// — the same underlying transition natural completion drives (see
// [Manager.watchTick]), so an item is advanced exactly once regardless
// of what triggered it: there is exactly one code path, never two that
// could disagree.
func (m *Manager) Advance(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session does not exist"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		if refused, stopped := m.refuseStopped(ctx, id); stopped {
			return refused
		}
		return m.gateAvailability(s.advanceLocked(ctx, true, time.Time{}))
	})
	return res.outcome
}

// Stop is a commanded stop, permanently distinguishable in evidence from
// natural completion — a session that stopped on its own must never be
// reported as if it had been commanded to. Never REFUSED for want of
// engine evidence (ADR-024 decision 7): an idle or unloaded session
// still reports Stopped, and a loaded one always attempts the engine
// call. But a failed Engine.Stop or Release is not silently treated as
// success either: the outcome is Unconfirmable with the failure's
// reason, the same "declared, not refused, not fabricated" shape
// ADR-024 decision 7's other exempt safety actions use. A duck this
// session imposed on others is released once the stop is attempted,
// engine confirmation or not. A failed Engine.Stop leaves the handle
// loaded — never released — so a retried Stop can still address it,
// and a session left in StateStopping that way is re-resolved by
// [Session.checkStopCompletionLocked] once engine evidence confirms it.
// A failed Engine.Release is different: Release always discards the
// handle at the engine regardless of its own outcome, so that evidence
// can never arrive, and this resolves the session immediately instead
// of stranding it in StateStopping behind a poll that can never
// succeed.
func (m *Manager) Stop(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: "session does not exist"}
	}
	s.mu.Lock()

	res := s.dispatch(invocation, revision, func() pkgaudio.OutcomeResult {
		return m.stopExecLocked(ctx, s, noEngineCallBound)
	})
	// Released on the attempt, not on confirmation: a stuck duck is
	// audible all night, and the outcome carries the engine evidence.
	attempted := res.executed
	s.mu.Unlock()

	if attempted {
		m.restoreDucked(ctx, id)
		m.restoreInterrupted(ctx, id)
	}
	return res.outcome
}

// engineCallBound wraps one engine call's context, matching
// [boundedEngineCallContext]'s own per-call shape: a fresh derived
// context and its cancel, called immediately before that one call.
type engineCallBound func(context.Context) (context.Context, context.CancelFunc)

// noEngineCallBound is [Manager.Stop]'s own bound: ctx passed through
// unmodified, preserving its long-standing unbounded behavior exactly.
// [Manager.Stop] is out of scope for a wedge fix; only [Manager.
// SilenceAll] passes [boundedEngineCallContext] instead.
func noEngineCallBound(ctx context.Context) (context.Context, context.CancelFunc) {
	return ctx, func() {}
}

// stopExecLocked is the engine teardown and state transition a commanded
// stop performs: the exec closure [Manager.Stop] runs through its
// revision ledger, and the one [Manager.SilenceAll] runs directly and
// unconditionally, kept in exactly one place instead of two hand-synced
// copies. bound wraps the Engine.Stop and Engine.Release calls
// individually, called fresh before each: see [noEngineCallBound] and
// [Manager.SilenceAll] for the two callers' differing choices. Caller
// holds s.mu.
func (m *Manager) stopExecLocked(ctx context.Context, s *Session, bound engineCallBound) pkgaudio.OutcomeResult {
	s.schedule = nil
	s.discardStageLocked(ctx)
	if !s.handleLoaded {
		// A fade can be left pending here too: invalidateActiveSessions
		// (an engine rebind after a route change) clears handleLoaded
		// without resolving one. Same hazard as the loaded branch below,
		// reached a different way.
		s.resolveFadePendingStrandedLocked("session stopped before its pending fade resolved")
		s.state = pkgaudio.StateStopped
		s.bookmark = nil
		s.setGapUnknownLocked(gapReasonStopped)
		m.stopLTCLocked(ctx, s)
		return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped})
	}
	s.state = pkgaudio.StateStopping
	// Stopped on the attempt, not on confirmation: the same "declared,
	// not refused, not fabricated" rule this method's own doc comment
	// states for the ducks it releases.
	m.stopLTCLocked(ctx, s)
	stopCtx, stopCancel := bound(ctx)
	_, stopErr := s.mgr.engine.Stop(stopCtx, s.handle)
	stopCancel()
	if errors.Is(stopErr, ErrHandleNotLoaded) {
		// The engine holds nothing under this name already, so there is
		// nothing left to Release either: resolve exactly as a successful
		// stop rather than leaving the session in StateStopping behind a
		// handle no later Observe can ever confirm again.
		s.resolveFadePendingStrandedLocked("session stopped before its pending fade resolved")
		s.handleLoaded = false
		s.loadedIdentity = ""
		s.state = pkgaudio.StateStopped
		s.bookmark = nil
		s.setGapUnknownLocked(gapReasonStopped)
		return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped})
	}
	var releaseErr error
	if stopErr == nil {
		relCtx, relCancel := bound(ctx)
		releaseErr = s.mgr.engine.Release(relCtx, s.handle)
		relCancel()
	}
	err := stopErr
	if err == nil {
		err = releaseErr
	}
	if err != nil {
		s.setFaultLocked(pkgaudio.ClassifyFault(err), err.Error())
		if releaseErr != nil {
			// Release already discarded the handle at the engine before
			// attempting teardown, success or not (see [gstengine.Engine.
			// Release]), so no later Observe will ever find it again:
			// resolving here is the only way out, since leaving state at
			// StateStopping would strand the session behind [Session.
			// checkStopCompletionLocked], which requires handleLoaded and
			// can never re-confirm a handle the engine has already
			// forgotten.
			s.resolveFadePendingStrandedLocked("session stopped before its pending fade resolved")
			s.handleLoaded = false
			s.loadedIdentity = ""
			s.state = pkgaudio.StateStopped
			s.bookmark = nil
			s.setGapUnknownLocked(gapReasonStopped)
		}
		return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeUnconfirmable, Reason: err.Error()})
	}
	// A fade this Stop interrupted has no engine handle left to report
	// its own completion against (checkFadeCompletionLocked requires
	// handleLoaded), so it must resolve here or it never resolves at
	// all: fadePending would stay true and the invocation that
	// dispatched it would never receive an outcome.
	s.resolveFadePendingStrandedLocked("session stopped before its pending fade resolved")
	s.handleLoaded = false
	s.loadedIdentity = ""
	s.state = pkgaudio.StateStopped
	s.bookmark = nil
	s.setGapUnknownLocked(gapReasonStopped)
	return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped})
}

// Clear releases the session entirely: engine resources, desired state,
// and its persisted record. Like Stop, never refused for want of
// evidence, and never refused as stale either: see
// [Session.dispatchExemptFromStaleRevision]'s doc comment for why a
// teardown must always land regardless of the requested revision.
func (m *Manager) Clear(ctx context.Context, id pkgaudio.SessionID, invocation pkgaudio.InvocationID, revision pkgaudio.Revision) pkgaudio.OutcomeResult {
	s, ok := m.get(id)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped}
	}
	s.mu.Lock()
	res := s.dispatchExemptFromStaleRevision(invocation, revision, func() pkgaudio.OutcomeResult {
		s.schedule = nil
		s.discardStageLocked(ctx)
		m.stopLTCLocked(ctx, s)
		s.releaseEngineLocked(ctx)
		// Same hazard Stop resolves: a fade this Clear interrupted has no
		// engine handle left to report against, so it strands forever
		// unless resolved here.
		s.resolveFadePendingStrandedLocked("session cleared before its pending fade resolved")
		s.desired = pkgaudio.SessionDesiredState{}
		s.state = pkgaudio.StateStopped
		s.currentIndex = -1
		s.currentItemID = ""
		s.bookmark = nil
		s.setGapUnknownLocked(gapReasonCleared)
		return m.gateAvailability(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped})
	})
	s.mu.Unlock()

	if res.executed {
		m.restoreDucked(ctx, id)
		m.restoreInterrupted(ctx, id)
		if err := m.store.Delete(id); err != nil {
			m.logf("audio session %s: failed to delete persisted state on clear: %v", id, err)
		}
		m.mu.Lock()
		delete(m.sessions, id)
		m.mu.Unlock()
	}
	return res.outcome
}
