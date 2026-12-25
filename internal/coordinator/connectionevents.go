package coordinator

import (
	"context"
	"encoding/json"
	"log/slog"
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
)

type connectionState struct {
	known    bool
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

	mu     sync.Mutex
	states map[observation.ResourceRef]*connectionState
}

func newConnectionEvents(st *store.Store, notify func(), logger *slog.Logger) *connectionEvents {
	return &connectionEvents{
		logger: logger,
		notify: notify,
		queue:  make(chan store.EventRecord, connectionEventQueueSize),
		states: make(map[observation.ResourceRef]*connectionState),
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
			writeCtx, cancel := context.WithTimeout(ctx, connectionEventTotalLimit)
			err := c.write(writeCtx, ev)
			cancel()
			if err != nil {
				c.logger.Warn("connection events: failed to append an event", "category", ev.Category, "resource_id", ev.Resource.ID, "error", err)
				continue
			}
			if c.notify != nil {
				c.notify()
			}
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
		c.advance(o.Resource, answered, o.CollectedAt)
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
func (c *connectionEvents) advance(res observation.ResourceRef, answered bool, at time.Time) {
	s := c.states[res]
	if s == nil {
		s = &connectionState{}
		c.states[res] = s
	}
	if answered {
		if s.lost {
			c.enqueue(connectionEvent(res, false, at))
		}
		*s = connectionState{known: true}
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
	if s.known {
		c.enqueue(connectionEvent(res, true, s.missedAt))
	}
	s.known, s.lost = true, true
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
		c.logger.Warn("connection events: dropped an event because earlier ones are still being written", "category", ev.Category, "resource_id", ev.Resource.ID)
	}
}

// connectionEvent's occurredAt is the first missed poll for a loss, and the
// first answered one for a return.
func connectionEvent(res observation.ResourceRef, lost bool, occurredAt time.Time) store.EventRecord {
	ev := store.EventRecord{Resource: res, Severity: "informational", OccurredAt: &occurredAt}
	var name, advice string
	if res.Kind == observation.ResourceFPP {
		ev.Source, ev.Category, name = "fpp-connection", eventCategoryFPPReturned, "FPP player "+res.ID
		advice = "Check its power and network."
		if lost {
			ev.Category = eventCategoryFPPLost
		}
	} else {
		ev.Source, ev.Category, name = "resolume-connection", eventCategoryResolumeReturned, "Resolume "+res.ID
		advice = "Check that Arena is running and its computer is on the network."
		if lost {
			ev.Category = eventCategoryResolumeLost
		}
	}
	ev.Summary = name + " is answering again."
	if lost {
		ev.Severity = "warning"
		ev.Summary = name + " stopped answering. " + advice
		if details, err := json.Marshal(map[string]string{"firstMissedAt": occurredAt.UTC().Format(time.RFC3339)}); err == nil {
			ev.Details = details
		}
	}
	return ev
}
