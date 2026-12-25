package api

import (
	"context"
	"errors"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

const (
	eventCategoryNightStateChanged = "night.state.changed"
	eventCategoryNightDegraded     = "night.degraded"
	eventCategoryNightRecovered    = "night.recovered"
	eventCategoryNightResumed      = "night.resumed"
)

// nightEventWriteLimit bounds the event writes inside a night session transaction.
// The store has one connection, so a stuck write would hold up an emergency stop.
const nightEventWriteLimit = 250 * time.Millisecond

// nightStopEventLimit bounds all of recordNightEvents, including its wait for the
// connection, because an emergency stop answers only after it.
const nightStopEventLimit = 2 * time.Second

// nightUpdateSessionTx is the only way this package updates a night session. It
// records what the update changed for the operator in the same transaction.
func (h *handlers) nightUpdateSessionTx(ctx context.Context, tx *store.Tx, next store.NightSessionRecord, now time.Time, withEvents bool) error {
	prev, _, err := tx.GetCurrentNightSession(ctx)
	if err != nil {
		return err
	}
	if err := tx.UpdateNightSession(ctx, next, now); err != nil {
		return err
	}
	return h.appendNightChangeEventsTx(ctx, tx, prev, next, now, withEvents)
}

// nightCreateSessionTx is [handlers.nightUpdateSessionTx] for a new session, which
// is compared with the session it replaces.
func (h *handlers) nightCreateSessionTx(ctx context.Context, tx *store.Tx, next store.NightSessionRecord, now time.Time, withEvents bool) error {
	prev, _, err := tx.GetCurrentNightSession(ctx)
	if err != nil {
		return err
	}
	if err := tx.CreateNightSession(ctx, next, now); err != nil {
		return err
	}
	return h.appendNightChangeEventsTx(ctx, tx, prev, next, now, withEvents)
}

func (h *handlers) appendNightChangeEventsTx(ctx context.Context, tx *store.Tx, prev, next store.NightSessionRecord, now time.Time, withEvents bool) error {
	if !withEvents {
		return nil
	}
	return h.appendNightEventsTx(ctx, tx, nightChangeEvents(prev, next, now))
}

func (h *handlers) appendNightEventsTx(ctx context.Context, tx *store.Tx, events []store.EventRecord) error {
	ctx, cancel := context.WithTimeout(ctx, nightEventWriteLimit)
	defer cancel()
	for _, ev := range events {
		if _, err := tx.AppendEventWithoutPruning(ctx, ev); err != nil {
			h.logWarn("night events: failed to append a night change event", "category", ev.Category, "error", err)
			return errNightEventUnsaved
		}
	}
	return nil
}

// recordNightEvents saves events whose change is already committed. An emergency
// stop calls it after everything it sends, because a stop outranks its history.
func (h *handlers) recordNightEvents(ctx context.Context, events []store.EventRecord) {
	if len(events) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nightStopEventLimit)
	defer cancel()
	err := h.deps.NightSessions.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
		return h.appendNightEventsTx(ctx, tx, events)
	})
	if err != nil {
		h.logWarn("night events: a night change was not recorded", "error", err)
	}
}

// nightSessionInTx runs fn in one transaction. When an event stops it from
// committing, fn runs again without events, so the event history never holds
// the night back. fn must read the session afresh on each run.
func (h *handlers) nightSessionInTx(ctx context.Context, fn func(ctx context.Context, tx *store.Tx, withEvents bool) error) error {
	run := func(withEvents bool) error {
		return h.deps.NightSessions.InTx(ctx, func(ctx context.Context, tx *store.Tx) error { return fn(ctx, tx, withEvents) })
	}
	err := run(true)
	if errors.Is(err, errNightEventUnsaved) || errors.Is(err, store.ErrCommitFailed) {
		h.logWarn("night events: saving the night session again without its events", "error", err)
		err = run(false)
	}
	return err
}

// nightChangeEvents lists the events that moving from prev to next calls for. A
// zero prev means there was no session yet.
func nightChangeEvents(prev, next store.NightSessionRecord, now time.Time) []store.EventRecord {
	from := prev.State
	if from == "" {
		from = nightStateInactive
	}
	var out []store.EventRecord
	if from != next.State {
		out = append(out, nightEventRecord(now, eventCategoryNightStateChanged, "informational", nightStateChangeSummary(from, next.State), map[string]any{
			"sessionId": next.ID, "from": from, "to": next.State,
		}))
	}
	switch {
	case next.Degraded && !prev.Degraded:
		reason := nightDegradedDetail(next.DegradedReason)
		out = append(out, nightEventRecord(now, eventCategoryNightDegraded, "warning", "The night is degraded: "+reason, map[string]any{
			"sessionId": next.ID, "reason": reason,
		}))
	case prev.Degraded && !next.Degraded:
		out = append(out, nightEventRecord(now, eventCategoryNightRecovered, "informational", "A new night replaced the degraded one.", map[string]any{
			"sessionId": next.ID,
		}))
	}
	return out
}

// nightStateChangeSummary says what the night is doing now. It never names the
// command that caused the change, because the command has its own event.
func nightStateChangeSummary(from, to string) string {
	switch to {
	case nightStatePreparing:
		return "The night is set up and waiting for preshow."
	case nightStatePreshow:
		return "The display is in preshow until the first show."
	case nightStateTransitionToShow:
		if from == nightStateLive {
			return "The show is starting again from the top."
		}
		return "The next show is about to start."
	case nightStateLive:
		return "The show started."
	case nightStateTransitionToResting:
		return "The show ended."
	case nightStateRestingIntershow:
		if from == nightStateTransitionToShow {
			return "The next show did not start, so the night went back to resting."
		}
		return "The display is resting until the next show."
	case nightStateEndOfNightResting:
		return "The last show is over and the display is resting for the end of the night."
	case nightStateFadingOut:
		return "The night is fading out."
	case nightStateStopped:
		return "The night ended."
	}
	return "The night is now in this state: " + nightStateLabel(to) + "."
}
