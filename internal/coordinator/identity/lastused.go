package identity

import (
	"context"
	"fmt"
	"time"
)

// lastUsedInterval is how old a stored last used time must be before a request writes a new one.
const lastUsedInterval = time.Minute

// lastUsedWriteLimit bounds both the last used write and how long a request waits for it.
const lastUsedWriteLimit = 250 * time.Millisecond

// lastUsedHoldOff is how long a credential's writes are skipped after one fails or times out.
const lastUsedHoldOff = 10 * time.Second

// lastUsedStore is the part of [store.Store] that records credential use.
type lastUsedStore interface {
	TouchToken(ctx context.Context, tokenID string, now time.Time) error
	TouchSession(ctx context.Context, sessionID string, now time.Time) error
}

// lastUsedDue also reports true for a stored time in the future, so a
// corrected clock cannot leave a credential looking used until it catches up.
func lastUsedDue(last, now time.Time) bool {
	return now.Before(last) || now.Sub(last) >= lastUsedInterval
}

// recordLastUsed is best effort: a failure is logged and never reaches the
// caller. The write survives the request ending, and a credential whose
// earlier write has not returned is skipped, so writes cannot pile up.
func (s *svc) recordLastUsed(ctx context.Context, form CredentialForm, id string, now time.Time,
	write func(ctx context.Context, id string, now time.Time) error,
) {
	if _, busy := s.lastUsedInFlight.LoadOrStore(id, struct{}{}); busy {
		return
	}
	if s.lastUsedHeldOff(id, now) {
		s.lastUsedInFlight.Delete(id)
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.lastUsedLimit)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- s.writeLastUsed(writeCtx, id, now, write) }()

	// The write can ignore its context while the disk is stalled, so the
	// request stops waiting on the same deadline itself.
	var err error
	select {
	case err = <-done:
	case <-writeCtx.Done():
		err = writeCtx.Err()
	}
	if err != nil {
		s.logger.Warn("identity: could not record when a credential was last used; the request is still authenticated",
			"form", string(form), "credentialId", id, "error", err)
	}
}

// writeLastUsed runs outside the request's goroutine, where a panic would
// end the coordinator, so it returns one as an error. The hold-off is set
// before the in-flight entry clears, so no request can slip between them.
func (s *svc) writeLastUsed(ctx context.Context, id string, now time.Time,
	write func(ctx context.Context, id string, now time.Time) error,
) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
		if err != nil {
			s.lastUsedFailedAt.Store(id, now)
		}
		s.lastUsedInFlight.Delete(id)
	}()
	return write(ctx, id, now)
}

// lastUsedHeldOff forgets a failure once its hold-off has passed, or if the
// clock now reads earlier than the failure.
func (s *svc) lastUsedHeldOff(id string, now time.Time) bool {
	v, ok := s.lastUsedFailedAt.Load(id)
	if !ok {
		return false
	}
	if since := now.Sub(v.(time.Time)); since >= 0 && since < lastUsedHoldOff {
		return true
	}
	s.lastUsedFailedAt.Delete(id)
	return false
}
