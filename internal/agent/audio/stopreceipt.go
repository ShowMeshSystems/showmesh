package audio

import (
	"context"

	"github.com/showmeshsystems/showmesh/internal/agent/receipt"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// noteSilenceReceived records the node silence under ctx. It must run before
// that silence lists the sessions it stops: a start then either sees the
// record, or already holds the lock of a session the silence will stop.
func (m *Manager) noteSilenceReceived(ctx context.Context) {
	at, ok := receipt.At(ctx)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if at.After(m.silenceReceivedAt) {
		m.silenceReceivedAt = at
	}
}

// StoppedSinceReceived reports whether this node was silenced by a command
// received after the work under ctx.
func (m *Manager) StoppedSinceReceived(ctx context.Context) bool {
	at, ok := receipt.At(ctx)
	if !ok {
		return false
	}
	m.mu.Lock()
	silencedAt := m.silenceReceivedAt
	m.mu.Unlock()
	return silencedAt.After(at)
}

// refuseStopped refuses the start under ctx when a node silence was received
// after it. It changes no session, since one may hold a newer start's audio.
func (m *Manager) refuseStopped(ctx context.Context) (pkgaudio.OutcomeResult, bool) {
	if !m.StoppedSinceReceived(ctx) {
		return pkgaudio.OutcomeResult{}, false
	}
	return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: receipt.StoppedReason}, true
}

// refuseLoadedStartLocked is refuseStopped for a start that already loaded own
// on s, and also stops s unless s has moved on from own. Caller holds s.mu.
func (m *Manager) refuseLoadedStartLocked(ctx context.Context, s *Session, own EngineHandle) (pkgaudio.OutcomeResult, bool) {
	refused, stopped := m.refuseStopped(ctx)
	if !stopped || !s.handleLoaded || s.handle != own {
		return refused, stopped
	}
	m.stopLTCLocked(ctx, s)
	s.releaseEngineLocked(ctx)
	s.state = pkgaudio.StateStopped
	s.bookmark = nil
	s.setGapUnknownLocked(gapReasonStopped)
	return refused, true
}
