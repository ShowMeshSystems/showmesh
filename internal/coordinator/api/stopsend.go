package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/sendsignal"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// defaultStopLookupLimit bounds the read of a stop's idempotency key, which is all
// that a stop sent to a node waits for.
const defaultStopLookupLimit = 250 * time.Millisecond

// earlierStop returns the command already recorded under key, or nil. A read that
// fails or is too slow counts as none: sending a stop twice does no harm.
func (h *handlers) earlierStop(ctx context.Context, key string) *store.CommandRecord {
	limit := h.stopLookupLimit
	if limit == 0 {
		limit = defaultStopLookupLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	rec, err := h.deps.Commands.GetCommandByIdempotencyKey(ctx, key)
	if err == nil {
		return &rec
	}
	if !errors.Is(err, store.ErrCommandNotFound) {
		h.logWarn("could not check for an earlier stop with the same idempotency key; sending this one", "error", err)
	}
	return nil
}

// latestStop reads found again, because the request that owns it may have finished
// since. It returns found when that read fails or is too slow.
func (h *handlers) latestStop(ctx context.Context, found store.CommandRecord) store.CommandRecord {
	ctx, cancel := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancel()
	rec, err := h.deps.Commands.GetCommandByIdempotencyKey(ctx, found.IdempotencyKey)
	if err != nil {
		h.logWarn("could not read an earlier stop again; answering from the first read", "commandId", found.ID, "error", err)
		return found
	}
	return rec
}

// sendStopThenRecord runs send and starts record as soon as the stop has gone out,
// so neither waits for the other. unsent is nil, or why nothing was sent. It returns
// when both have finished.
func sendStopThenRecord(ctx context.Context, send func(context.Context) (broker.Message, error), record func(unsent error)) (broker.Message, error) {
	recorded := make(chan struct{})
	var once sync.Once
	start := func(unsent error) {
		once.Do(func() {
			go func() {
				defer close(recorded)
				record(unsent)
			}()
		})
	}
	msg, err := send(sendsignal.WithHook(ctx, func() {
		sendsignal.Sent(ctx)
		start(nil)
	}))
	if errors.Is(err, broker.ErrResponseFailedBeforePublish) || errors.Is(err, errRenderPublisherNotConfigured) {
		start(err)
	} else {
		start(nil)
	}
	<-recorded
	return msg, err
}

// recordSentStop writes a stop's command row and dispatch audit entry after the stop
// went out. replay is another request's row for the same key. alongside, when set,
// writes what belongs with the row, and gets a nil tx when there is no transaction.
func (h *handlers) recordSentStop(ctx context.Context, now time.Time, rec store.CommandRecord, entry identity.AuditEntry, alongside func(context.Context, *store.Tx)) (replay *store.CommandRecord, recorded, degraded bool) {
	if alongside == nil {
		alongside = func(context.Context, *store.Tx) {}
	}
	var dup *store.DuplicateCommandError
	auditCtx, cancel := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancel()
	err := h.deps.Identity.AuditedWrite(auditCtx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		if _, err := tx.InsertSentCommand(ctx, rec); err != nil {
			return identity.AuditEntry{}, err
		}
		alongside(ctx, tx)
		return entry, nil
	})
	switch {
	case err == nil:
		return nil, true, false
	case errors.As(err, &dup):
		return &dup.Existing, false, false
	}
	h.reportDegradedAttribution(now, entry, err, degradedAttributionReasonPostDispatch)

	rowCtx, cancelRow := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancelRow()
	if _, err := h.deps.Commands.InsertSentCommand(rowCtx, rec); errors.As(err, &dup) {
		return &dup.Existing, false, true
	} else if err != nil {
		h.logWarn("failed to record a stop that was sent", "commandId", rec.ID, "error", err)
		return nil, false, true
	}
	alongside(rowCtx, nil)
	return nil, true, true
}

// updateStopOutcome is [handlers.updateCommandOutcomeBounded] with the limit of a
// write that follows a stop.
func (h *handlers) updateStopOutcome(ctx context.Context, id string, upd store.CommandOutcomeUpdate) error {
	ctx, cancel := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancel()
	return h.deps.Commands.UpdateCommandOutcome(ctx, id, upd)
}
