package coordinator

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fpp"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/resolume"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	eventCategoryFPPLost          = "fpp.lost"
	eventCategoryFPPReturned      = "fpp.returned"
	eventCategoryResolumeLost     = "resolume.lost"
	eventCategoryResolumeReturned = "resolume.returned"

	// Only the REST collectors ask the device itself, so only they decide a loss.
	fppReachableSource = "fpp-rest"

	// A loss counts once a later attempt still fails this long after the first,
	// so one missed poll, or a quick retry after it, adds nothing.
	connectionLossAfter = 10 * time.Second

	// The store has one connection, so each event write is bounded.
	connectionEventWriteLimit = 250 * time.Millisecond
	connectionEventTotalLimit = 2 * time.Second
	connectionEventQueueSize  = 64

	// Attempts and the first wait, doubled each time: one event holds the
	// queue for at most 4 x 2 s of writing plus 1+2+4 s of waiting, 15 s.
	connectionEventAttempts  = 4
	connectionEventRetryWait = time.Second
)

// Matches the reasons both REST collectors give when the device did reply.
var connectionErrorReply = regexp.MustCompile(`: HTTP \d{3}\b|response could not be read`)

type connectionState struct {
	answered bool // at least once in this process
	lost     bool
	missedAt time.Time
}

// connectionEvents records when a polled FPP player or Resolume instance stops
// answering and when it answers again. Events are written off the poll path.
type connectionEvents struct {
	logger *slog.Logger
	write  func(context.Context, store.EventRecord) error
	notify func()
	queue  chan store.EventRecord
	// retryWait is the first wait between write attempts.
	retryWait time.Duration

	mu     sync.Mutex
	states map[observation.ResourceRef]*connectionState
}

func newConnectionEvents(st *store.Store, notify func(), logger *slog.Logger) *connectionEvents {
	return &connectionEvents{
		logger: logger,
		notify: notify,
		queue:  make(chan store.EventRecord, connectionEventQueueSize),

		retryWait: connectionEventRetryWait,
		states:    make(map[observation.ResourceRef]*connectionState),
		write: func(ctx context.Context, ev store.EventRecord) error {
			return st.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
				ctx, cancel := context.WithTimeout(ctx, connectionEventWriteLimit)
				defer cancel()
				_, err := tx.AppendEventWithoutPruning(ctx, ev)
				return err
			})
		},
	}
}

// Run writes queued events until ctx is cancelled.
func (c *connectionEvents) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-c.queue:
			c.save(ctx, ev)
		}
	}
}

// save retries a failed write, so a loss is not left without its return. It
// holds later events back to keep their order, and gives up on cancel.
func (c *connectionEvents) save(ctx context.Context, ev store.EventRecord) {
	wait := c.retryWait
	for attempt := 1; ; attempt++ {
		writeCtx, cancel := context.WithTimeout(ctx, connectionEventTotalLimit)
		err := c.write(writeCtx, ev)
		cancel()
		if err == nil {
			if c.notify != nil {
				c.notify()
			}
			return
		}
		if ctx.Err() != nil || attempt == connectionEventAttempts {
			c.logger.Warn("connection events: failed to append an event", "category", ev.Category,
				"resource_kind", ev.Resource.Kind, "resource_id", ev.Resource.ID, "error", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			wait *= 2
		}
	}
}

// Observe compares one poll's observations with what was last seen. It never
// blocks, and ignores a poll whose collector was stopped.
func (c *connectionEvents) Observe(ctx context.Context, observations []observation.Observation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	for _, o := range observations {
		if !decidesConnection(o) {
			continue
		}
		answered := o.Value == true
		if !answered && o.Absence != observation.StateCollectionFailed {
			continue
		}
		c.advance(o.Resource, answered, connectionErrorReply.MatchString(o.Reason), o.CollectedAt)
	}
}

func decidesConnection(o observation.Observation) bool {
	switch o.Resource.Kind {
	case observation.ResourceFPP:
		return o.Signal == fpp.SignalReachable && o.Source == fppReachableSource
	case observation.ResourceResolume:
		return o.Signal == resolume.SignalReachable && o.Source == resolumeCollectorSourceID
	}
	return false
}

// advance is called with c.mu held. The first state found is stored silently.
func (c *connectionEvents) advance(res observation.ResourceRef, answered, errorReply bool, at time.Time) {
	s := c.states[res]
	if s == nil {
		s = &connectionState{}
		c.states[res] = s
	}
	if answered {
		if s.lost {
			c.enqueue(returnedEvent(res, s.answered, at))
		}
		*s = connectionState{answered: true}
		return
	}
	if s.lost {
		return
	}
	if s.missedAt.IsZero() {
		s.missedAt = at
		return
	}
	if at.Sub(s.missedAt) < connectionLossAfter {
		return
	}
	// A device that never answered is marked lost silently.
	if s.answered {
		c.enqueue(lostEvent(res, errorReply, s.missedAt))
	}
	s.lost = true
}

// Forget drops what is known about a removed or reconfigured device, so its
// next first result is stored silently.
func (c *connectionEvents) Forget(kind observation.ResourceKind, id string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.states, observation.ResourceRef{Kind: kind, ID: id})
}

func (c *connectionEvents) enqueue(ev store.EventRecord) {
	select {
	case c.queue <- ev:
	default:
		c.logger.Warn("connection events: dropped an event because earlier ones are still being written", "category", ev.Category,
			"resource_kind", ev.Resource.Kind, "resource_id", ev.Resource.ID)
	}
}

// lostEvent is dated at the first missed poll. errorReply means the device
// replied with a failure, so power and network are not the thing to check.
func lostEvent(res observation.ResourceRef, errorReply bool, missedAt time.Time) store.EventRecord {
	ev := store.EventRecord{Resource: res, Severity: "warning", OccurredAt: &missedAt}
	var name, silent, failing string
	if res.Kind == observation.ResourceFPP {
		ev.Source, ev.Category, name = "fpp-connection", eventCategoryFPPLost, "FPP player "+res.ID
		silent, failing = "Check its power and network.", "Check FPP itself."
	} else {
		ev.Source, ev.Category, name = "resolume-connection", eventCategoryResolumeLost, "Resolume "+res.ID
		silent, failing = "Check that Arena is running and its computer is on the network.", "Check Arena itself."
	}
	ev.Summary = name + " stopped answering. " + silent
	if errorReply {
		ev.Summary = name + " answered with an error. " + failing
	}
	if details, err := json.Marshal(map[string]string{"firstMissedAt": missedAt.UTC().Format(time.RFC3339)}); err == nil {
		ev.Details = details
	}
	return ev
}

// returnedEvent says "again" only for a device that had answered before.
func returnedEvent(res observation.ResourceRef, answeredBefore bool, at time.Time) store.EventRecord {
	ev := store.EventRecord{Resource: res, Severity: "informational", OccurredAt: &at}
	var name string
	if res.Kind == observation.ResourceFPP {
		ev.Source, ev.Category, name = "fpp-connection", eventCategoryFPPReturned, "FPP player "+res.ID
	} else {
		ev.Source, ev.Category, name = "resolume-connection", eventCategoryResolumeReturned, "Resolume "+res.ID
	}
	ev.Summary = name + " is answering."
	if answeredBefore {
		ev.Summary = name + " is answering again."
	}
	return ev
}
