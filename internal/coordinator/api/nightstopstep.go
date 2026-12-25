package api

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// nightStopStepLimit is how long an emergency stop waits for its night step before
// the stops go out without it.
const nightStopStepLimit = 250 * time.Millisecond

// nightStopNightReadLimit bounds reading the night for a hard stop's own sequences.
const nightStopNightReadLimit = 250 * time.Millisecond

const nightStopUnsavedError = "Night session hold failed and another show may start. Run End session."

// nightStopSignal tells the loops, which have handlers of their own, that an
// emergency stop is under way and not yet saved on the night session.
type nightStopSignal struct {
	underway atomic.Int64
	count    atomic.Int64
}

// nightStopSignals holds one signal per night session store, like [nightLoopWakeRegistry].
var nightStopSignals sync.Map

func (h *handlers) nightStops() *nightStopSignal {
	if h.deps.NightSessions == nil || !reflect.TypeOf(h.deps.NightSessions).Comparable() {
		return &nightStopSignal{}
	}
	v, _ := nightStopSignals.LoadOrStore(h.deps.NightSessions, &nightStopSignal{})
	return v.(*nightStopSignal)
}

// begin marks a stop as under way until the returned function is first called.
func (s *nightStopSignal) begin() func() {
	s.count.Add(1)
	s.underway.Add(1)
	return sync.OnceFunc(func() { s.underway.Add(-1) })
}

func (s *nightStopSignal) active() bool { return s.underway.Load() > 0 }

type nightStopResult struct {
	out     v1.EmergencyStopNightSessionOutcome
	history nightStopHistory
}

// nightStopStep is an emergency stop's change to the night session. Until it is
// saved or given up, the loops start nothing.
type nightStopStep struct {
	h       *handlers
	apply   func(context.Context) nightStopResult
	pending chan nightStopResult
	result  nightStopResult
	release func()
}

// startNightStopStep applies the step and returns when it has finished or its limit
// has passed. The caller sends its stops, calls finish, and always defers release.
func (h *handlers) startNightStopStep(ctx context.Context, apply func(context.Context) nightStopResult) *nightStopStep {
	s := &nightStopStep{h: h, apply: apply, release: h.nightStops().begin()}
	s.result.out.Error = nightStopUnsavedError
	s.attempt(ctx, nightStopStepLimit)
	return s
}

// attempt runs apply on its own goroutine, because a stalled disk can outlast the
// context's limit.
func (s *nightStopStep) attempt(ctx context.Context, limit time.Duration) {
	done := make(chan nightStopResult, 1)
	s.pending = done
	go func() {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		r := nightStopResult{out: v1.EmergencyStopNightSessionOutcome{Error: nightStopUnsavedError}}
		defer func() {
			if p := recover(); p != nil {
				s.h.logWarn("emergency stop: the night session step panicked; the stop still proceeded", "panic", p)
			}
			done <- r
		}()
		r = s.apply(ctx)
	}()
	s.await(limit)
}

func (s *nightStopStep) await(limit time.Duration) {
	select {
	case s.result = <-s.pending:
		s.pending = nil
		if s.saved() {
			s.release()
		}
	case <-time.After(limit):
	}
}

func (s *nightStopStep) saved() bool { return s.result.out.Error == "" }

// finish waits for the step, or applies it once more, and returns its final result.
func (s *nightStopStep) finish(ctx context.Context) (v1.EmergencyStopNightSessionOutcome, nightStopHistory) {
	defer s.release()
	if s.pending != nil {
		s.await(stopHistoryWriteLimit)
	}
	if s.pending == nil && !s.saved() {
		s.attempt(ctx, stopHistoryWriteLimit)
	}
	return s.result.out, s.result.history
}

// night returns the session the step found, reading it again when the step did not get that far.
func (s *nightStopStep) night(ctx context.Context) *store.NightSessionRecord {
	if s.saved() || s.result.history.night != nil {
		return s.result.history.night
	}
	ctx, cancel := context.WithTimeout(ctx, nightStopNightReadLimit)
	defer cancel()
	rec, ok, err := s.h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil || !ok {
		return nil
	}
	return &rec
}
