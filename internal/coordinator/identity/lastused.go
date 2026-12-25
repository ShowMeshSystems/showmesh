package identity

import (
	"context"
	"time"
)

// lastUsedInterval is how old a stored last used time must be before a request writes a new one.
const lastUsedInterval = time.Minute

// lastUsedWriteLimit bounds both the last used write and how long a request waits for it.
const lastUsedWriteLimit = 250 * time.Millisecond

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
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastUsedWriteLimit)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		err := write(writeCtx, id, now)
		s.lastUsedInFlight.Delete(id)
		done <- err
	}()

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
