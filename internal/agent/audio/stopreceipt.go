package audio

import (
	"context"
	"slices"
	"time"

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

// exceptSilence is when a silence that leaves some sessions alone was
// received, and which sessions those are.
type exceptSilence struct {
	receivedAt time.Time
	except     []pkgaudio.SessionID
}

// RefuseEarlierStartsExcept refuses every start received before the weather
// delay under ctx, except one on excludeIDs. Like noteSilenceReceived, it
// must run before that delay's silence lists the sessions it stops.
func (m *Manager) RefuseEarlierStartsExcept(ctx context.Context, excludeIDs ...pkgaudio.SessionID) {
	at, ok := receipt.At(ctx)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if at.After(m.weatherSilence.receivedAt) {
		m.weatherSilence = exceptSilence{receivedAt: at, except: slices.Clone(excludeIDs)}
	}
}

// StoppedSinceReceived reports whether a silence that covers session id was
// received after the work under ctx, and the reason an operator reads.
func (m *Manager) StoppedSinceReceived(ctx context.Context, id pkgaudio.SessionID) (reason string, stopped bool) {
	at, ok := receipt.At(ctx)
	if !ok {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.silenceReceivedAt.After(at) {
		return receipt.StoppedReason, true
	}
	if m.weatherSilence.receivedAt.After(at) && !slices.Contains(m.weatherSilence.except, id) {
		return receipt.WeatherDelayReason, true
	}
	return "", false
}

// refuseStopped refuses the start of id under ctx when a silence that covers
// id was received after it. It changes no session, since one may hold a newer
// start's audio.
func (m *Manager) refuseStopped(ctx context.Context, id pkgaudio.SessionID) (pkgaudio.OutcomeResult, bool) {
	reason, stopped := m.StoppedSinceReceived(ctx, id)
	if !stopped {
		return pkgaudio.OutcomeResult{}, false
	}
	return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reason}, true
}

// refuseLoadedStartLocked is refuseStopped for a start that already loaded own
// on s, and also stops s unless s has moved on from own. Caller holds s.mu.
func (m *Manager) refuseLoadedStartLocked(ctx context.Context, s *Session, own EngineHandle) (pkgaudio.OutcomeResult, bool) {
	refused, stopped := m.refuseStopped(ctx, s.id)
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
