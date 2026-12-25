package audio

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// SessionSilenceOutcome is one session's result from [Manager.SilenceAll].
type SessionSilenceOutcome struct {
	ID      pkgaudio.SessionID
	Outcome pkgaudio.OutcomeResult
}

// SilenceAll stops every session this Manager currently holds, bypassing
// [Session.dispatch]'s revState ledger entirely and reporting one
// outcome per session. Stops rather than clears, and is idempotent, an
// already-stopped session's outcome is Stopped again, never an error.
//
// Nothing is ever resumed or faded up here: every session in this call
// is being silenced in the same pass, so restoring a duck or an
// interrupt hold with a real Engine.Resume/Start would make the
// emergency stop start or brighten audio it exists to kill. Duck and
// interrupt membership is dropped directly, with no engine call.
//
// Each session's engine calls run under [boundedEngineCallContext], not
// the raw ctx given here: this loop is serial, so one wedged call must
// not stall the sessions waiting behind it or the result this operation
// reports.
//
// The second return is how many additional engine branches the final,
// unconditional [Engine.ReleaseAll] sweep released that no session's own
// stop above accounted for: a branch a failed per-session stop left
// behind, or one no session ever owned. This runs even when a per-session
// stop above failed or blocked, so an emergency stop never leaves a
// branch playing merely because one session lost track of it.
//
// The third return is empty when that final sweep ran to completion, and
// otherwise carries the operator sentence saying what it could not
// finish: the count above is then a floor, not a clean sweep, and the
// caller must not report this operation as confirmed on the strength of
// the per-session outcomes alone.
//
// A timecode test is not a session, so it is stopped here as well. One that
// would not stop is reported through the third return.
func (m *Manager) SilenceAll(ctx context.Context) ([]SessionSilenceOutcome, int, string) {
	m.noteSilenceReceived(ctx)
	outcomes := m.silenceSessions(ctx, m.liveSessionsExcept())
	testErr := m.endLTCTest(ctx, 0)
	released, sweepReason := m.releaseEveryEngineBranchExcept(ctx)
	if sweepReason == "" && testErr != nil {
		sweepReason = LTCTestNotStoppedReason
	}
	return outcomes, released, sweepReason
}

// SilenceAllExcept is [Manager.SilenceAll] for every session other than
// excludeIDs, so a weather delay alert keeps playing. More than one id is
// excluded when a caller must leave every alert session alone, not just
// the one it started. Its own final engine-wide sweep excepts the handles
// (loaded and staged) those excluded sessions currently own, so their
// audio survives it exactly as their own per-session stop above was
// never run against them. A start on any other session received before this
// silence is refused.
func (m *Manager) SilenceAllExcept(ctx context.Context, excludeIDs ...pkgaudio.SessionID) ([]SessionSilenceOutcome, int, string) {
	m.RefuseEarlierStartsExcept(ctx, excludeIDs...)
	outcomes := m.silenceSessions(ctx, m.liveSessionsExcept(excludeIDs...))
	testErr := m.endLTCTest(ctx, 0)
	released, sweepReason := m.releaseEveryEngineBranchExceptSessions(ctx, excludeIDs...)
	if sweepReason == "" && testErr != nil {
		sweepReason = LTCTestNotStoppedReason
	}
	return outcomes, released, sweepReason
}

// releaseEveryEngineBranchExceptSessions is [Manager.
// releaseEveryEngineBranchExcept] except by session id: it locks every
// named, still-live session in ids and keeps every one of those locks
// held across both reading its loaded/staged handles AND running the
// engine sweep itself, so none of them can load or stage a new handle in
// the window between the two -- the race a plain snapshot-then-sweep
// (read the handles, unlock, sweep) leaves open, since a session loading
// right in that window would own a handle this sweep never learns to
// except. ids are locked in a fixed order (sorted), not the order the
// caller gave them, so two overlapping calls naming the same sessions in
// different orders cannot deadlock each other.
func (m *Manager) releaseEveryEngineBranchExceptSessions(ctx context.Context, ids ...pkgaudio.SessionID) (int, string) {
	seen := make(map[pkgaudio.SessionID]bool, len(ids))
	sorted := make([]pkgaudio.SessionID, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		sorted = append(sorted, id)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	sessions := make([]*Session, 0, len(sorted))
	for _, id := range sorted {
		if s, ok := m.get(id); ok {
			sessions = append(sessions, s)
		}
	}
	for _, s := range sessions {
		s.mu.Lock()
	}
	defer func() {
		for _, s := range sessions {
			s.mu.Unlock()
		}
	}()

	var except []EngineHandle
	for _, s := range sessions {
		if s.handleLoaded {
			except = append(except, s.handle)
		}
		if s.stage != nil && s.stage.ready {
			except = append(except, s.stage.handle)
		}
	}
	return m.releaseEveryEngineBranchExcept(ctx, except...)
}

// releaseEveryEngineBranchExcept runs after every per-session stop
// [SilenceAll]/[SilenceAllExcept] dispatches has already been attempted:
// it releases whatever the engine still holds live except the named
// handles, and logs rather than fails on an engine error, since this is
// already the last-resort sweep behind the per-session outcomes those
// callers report. Bounded like every other engine call SilenceAll makes.
// The second return is empty when the sweep ran to completion, and
// otherwise carries the sentence an operator is shown: the released
// count is then a floor, not proof nothing else was left playing. An
// engine that was not bound at all and one whose shutdown overran are
// different facts and read differently, so neither is reported as the
// other.
//
// The returned count is len of the exact handles [Engine.ReleaseAll]
// itself reports releasing, never a second, independently computed
// number: when it is nonzero, this also logs one WARN naming every one
// of those handles, so an orphan no session accounted for is findable in
// the node's own log, even though [pkg/audio]'s wire evidence today
// carries only the count.
func (m *Manager) releaseEveryEngineBranchExcept(ctx context.Context, except ...EngineHandle) (int, string) {
	relCtx, relCancel := boundedEngineCallContext(ctx)
	released, err := m.engine.ReleaseAll(relCtx, except...)
	relCancel()
	if err != nil {
		m.logf("audio: an emergency stop's final engine sweep did not complete; some branches may still be playing: %v", err)
	}
	if len(released) > 0 {
		m.logf("audio: an emergency stop released %d engine branch(es) no session had already accounted for: %v", len(released), released)
	}
	switch {
	case err == nil:
		return len(released), ""
	case errors.Is(err, ErrNoEngineBinding), errors.Is(err, pkgaudio.ErrEngineRouteChanged):
		return len(released), SilenceSweepNoEngineReason
	default:
		return len(released), SilenceSweepUnfinishedReason
	}
}

// SilenceSweepNoEngineReason and SilenceSweepUnfinishedReason are the two
// sentences an operator is shown when an emergency stop's final engine
// sweep does not come back clean. Rendered verbatim by the API, the CLI
// and the UI, so the wording is fixed here.
const (
	SilenceSweepNoEngineReason = "Audio may still be playing: the audio engine was offline. Stop again once it is back."

	SilenceSweepUnfinishedReason = "Some audio is silenced but still shutting down. The node keeps working on it."
)

// SilenceSession stops one session the way [Manager.SilenceAll] does,
// whatever its state and revision, and reports false when it does not exist.
func (m *Manager) SilenceSession(ctx context.Context, id pkgaudio.SessionID) (SessionSilenceOutcome, bool) {
	s, ok := m.get(id)
	if !ok {
		return SessionSilenceOutcome{}, false
	}
	return m.silenceSessions(ctx, []*Session{s})[0], true
}

// liveSessionsExcept snapshots this Manager's live sessions, omitting
// every id in excludeIDs (an empty id matches nothing, so [SilenceAll]
// excludes none).
func (m *Manager) liveSessionsExcept(excludeIDs ...pkgaudio.SessionID) []*Session {
	excluded := make(map[pkgaudio.SessionID]struct{}, len(excludeIDs))
	for _, id := range excludeIDs {
		if id != "" {
			excluded[id] = struct{}{}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sessions := make([]*Session, 0, len(m.sessions))
	for id, s := range m.sessions {
		if _, skip := excluded[id]; skip {
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions
}

// silenceMuteBound is the longest a stop waits to mute every session before
// it starts stopping them one by one. A mute normally takes microseconds.
const silenceMuteBound = 50 * time.Millisecond

// silenceSessions is [SilenceAll]/[SilenceAllExcept]'s shared body. It mutes
// every session it can reach at once, so those are silent while the rest
// are stopped. A session busy with another operation is stopped last and
// can be heard until that operation ends.
func (m *Manager) silenceSessions(ctx context.Context, sessions []*Session) []SessionSilenceOutcome {
	// Canceled on return, so a mute still waiting for its session's lock
	// never lands on audio started after this stop.
	muteCtx, cancelMute := context.WithCancel(ctx)
	defer cancelMute()
	busy := m.zeroGainSessions(muteCtx, sessions, silenceMuteBound)
	isBusy := func(s *Session) bool { return slices.Contains(busy, s.id) }
	ordered := slices.DeleteFunc(slices.Clone(sessions), isBusy)
	for _, s := range sessions {
		if isBusy(s) {
			ordered = append(ordered, s)
		}
	}

	results := make([]SessionSilenceOutcome, 0, len(ordered))
	for _, s := range ordered {
		s.mu.Lock()
		// With its own stop, under one lock: a restart right after it must
		// not come back held down by a session this call is also stopping.
		for _, holder := range ordered {
			m.dropDuckerMembershipLocked(s, holder.id)
			m.dropInterrupterMembershipLocked(s, holder.id)
		}
		outcome := m.stopExecLocked(ctx, s, boundedEngineCallContext)
		s.delayMuted.Store(false)
		outcome = s.persistOrFailLocked(outcome)
		s.mu.Unlock()
		results = append(results, SessionSilenceOutcome{ID: s.id, Outcome: outcome})
	}
	// Then from the sessions not stopped here, and only after every stop:
	// this takes the other sessions' locks, busy or not.
	for _, s := range ordered {
		m.dropHoldMembershipEverywhere(s.id)
	}
	return results
}

// ZeroGainExcept mutes every session other than excludeID on its loaded and
// staged engine handles, for good, all sessions at once, and returns within
// bound with the ids of the sessions it could not mute by then. A handle one
// of them loads later is muted too; see [muteForDelay].
func (m *Manager) ZeroGainExcept(ctx context.Context, excludeID pkgaudio.SessionID, bound time.Duration) []pkgaudio.SessionID {
	sessions := m.liveSessionsExcept(excludeID)
	muteForDelay(sessions)
	return m.zeroGainSessions(ctx, sessions, bound)
}

// zeroGainSessions is [Manager.ZeroGainExcept] over sessions.
func (m *Manager) zeroGainSessions(ctx context.Context, sessions []*Session, bound time.Duration) []pkgaudio.SessionID {
	var mu sync.Mutex
	muted := make(map[pkgaudio.SessionID]bool, len(sessions))
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(s *Session) {
			defer wg.Done()
			if m.zeroGainSession(ctx, s) {
				mu.Lock()
				muted[s.id] = true
				mu.Unlock()
			}
		}(s)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}

	mu.Lock()
	defer mu.Unlock()
	var unmuted []pkgaudio.SessionID
	for _, s := range sessions {
		if !muted[s.id] {
			unmuted = append(unmuted, s.id)
		}
	}
	return unmuted
}

// zeroGainSession mutes s's loaded and staged handles, reporting whether
// every engine call it made succeeded. It mutes nothing once ctx is done.
func (m *Manager) zeroGainSession(ctx context.Context, s *Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	s.noteDelayMutedHandleLocked()
	handles := make([]EngineHandle, 0, 2)
	if s.handleLoaded {
		handles = append(handles, s.handle)
	}
	if s.stage != nil && s.stage.ready {
		handles = append(handles, s.stage.handle)
	}
	ok := true
	for _, h := range handles {
		// First, since it is what is heard at once; the gain below also
		// ends any fade a release would otherwise wait for.
		muteCtx, cancelMute := boundedEngineCallContext(ctx)
		if err := m.engine.Mute(muteCtx, h); err != nil {
			ok = false
		}
		cancelMute()
		gainCtx, cancel := boundedEngineCallContext(ctx)
		if _, err := m.engine.SetGain(gainCtx, h, mutedGain); err != nil {
			ok = false
		}
		cancel()
	}
	return ok
}

// dropHoldMembershipEverywhere removes sessionID from every other live
// session's duck and interrupt sets without an engine call: the
// SilenceAll-only counterpart to [Manager.restoreDucked]/[Manager.
// restoreInterrupted], which must not run here (see [Manager.
// SilenceAll]'s own doc comment).
func (m *Manager) dropHoldMembershipEverywhere(sessionID pkgaudio.SessionID) {
	for _, t := range m.otherSessions(sessionID) {
		t.mu.Lock()
		m.dropDuckerMembershipLocked(t, sessionID)
		m.dropInterrupterMembershipLocked(t, sessionID)
		t.mu.Unlock()
	}
}
