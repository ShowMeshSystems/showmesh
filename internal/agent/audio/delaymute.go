package audio

import "context"

// muteForDelay holds sessions at zero gain on every handle they load, until a
// stop, the delay's end or a newer start. It takes no session lock, so an
// item change already loading is muted too.
func muteForDelay(sessions []*Session) {
	for _, s := range sessions {
		s.delayMuted.Store(true)
	}
}

// EndDelayMute ends the weather delay's mute on every session. A handle it
// muted stays silent, and the session's next start loads a fresh one.
func (m *Manager) EndDelayMute() {
	for _, s := range m.liveSessionsExcept() {
		s.delayMuted.Store(false)
	}
}

// endDelayMuteLocked ends s's delay mute for a start under ctx, unless the
// delay was received after that start. Caller holds s.mu.
func (s *Session) endDelayMuteLocked(ctx context.Context) {
	if !s.delayMuted.Swap(false) {
		return
	}
	if _, stopped := s.mgr.StoppedSinceReceived(ctx, s.id); stopped {
		s.delayMuted.Store(true)
	}
}

// noteDelayMutedHandleLocked records that a delay muted s's loaded handle.
// An engine mute is permanent for its handle. Caller holds s.mu.
func (s *Session) noteDelayMutedHandleLocked() {
	if s.handleLoaded && s.delayMuted.Load() {
		s.delayMutedHandle = s.handle
	}
}

// handleDelayMutedLocked reports whether a delay muted s's loaded handle, so
// a start must load a fresh one. Caller holds s.mu.
func (s *Session) handleDelayMutedLocked() bool {
	return s.handleLoaded && s.handle == s.delayMutedHandle
}
