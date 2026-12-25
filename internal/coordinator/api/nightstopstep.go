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

// nightStopRetryWait outlasts a retry's own write limit, so a save that finishes
// right at that limit is not reported as failed.
const nightStopRetryWait = stopHistoryWriteLimit + 250*time.Millisecond

const nightStopUnsavedError = "Night session hold failed and another show may start. Run End session."

// nightStopSignal tells the loops, which have handlers of their own, that an
// emergency stop is under way and not yet saved on the night session.
type nightStopSignal struct {
	underway atomic.Int64
	count    atomic.Int64
	// seq numbers stops and starts in the order they were asked for, without a clock. A
	// start is a Resume show, a Start night or a weather delay resume.
	seq       atomic.Int64
	lastStop  atomic.Int64 // the latest stop's number
	lastStart atomic.Int64 // the highest number of a start that succeeded
}

// pressStop returns the number of a stop pressed now.
func (s *nightStopSignal) pressStop() int64 {
	n := s.seq.Add(1)
	raiseTo(&s.lastStop, n)
	return n
}

// askStart returns the number of a start whose request begins now.
func (s *nightStopSignal) askStart() int64 { return s.seq.Add(1) }

// stoppedSince reports whether a stop was pressed after the start numbered n was asked for.
func (s *nightStopSignal) stoppedSince(n int64) bool { return s.lastStop.Load() > n }

// started records that the start numbered n succeeded, so an older stop's late hold is skipped.
func (s *nightStopSignal) started(n int64) { raiseTo(&s.lastStart, n) }

func raiseTo(v *atomic.Int64, n int64) {
	for cur := v.Load(); cur < n && !v.CompareAndSwap(cur, n); cur = v.Load() {
	}
}

// nightStopSignals holds one signal per night session store, like [nightLoopWakeRegistry].
var nightStopSignals sync.Map

// unkeyedNightStops serves handlers whose night session store cannot be a key.
var unkeyedNightStops nightStopSignal

func (h *handlers) nightStops() *nightStopSignal {
	if h.deps.NightSessions == nil || !reflect.TypeOf(h.deps.NightSessions).Comparable() {
		return &unkeyedNightStops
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
	apply   func(ctx context.Context, step *nightStopStep) nightStopResult
	settled chan struct{} // closed when stopsSent is done with pending and result
	pending chan nightStopResult
	result  nightStopResult
	release func()
	pressed int64 // the stop's number, from pressStop
	// found is the session as an attempt first read it, set even if that attempt then hangs.
	found atomic.Pointer[store.NightSessionRecord]
}

func (s *nightStopStep) foundNight(rec store.NightSessionRecord) { s.found.CompareAndSwap(nil, &rec) }

// startNightStopStep applies the step and returns when it has finished or its limit
// has passed. The caller sends its stops, calls finish, and always defers release.
func (h *handlers) startNightStopStep(ctx context.Context, apply func(ctx context.Context, step *nightStopStep) nightStopResult) *nightStopStep {
	stops := h.nightStops()
	s := &nightStopStep{h: h, apply: apply, release: stops.begin(), settled: make(chan struct{}), pressed: stops.pressStop()}
	s.result.out.Error = nightStopUnsavedError
	s.attempt(ctx, nightStopStepLimit)
	s.await(nightStopStepLimit)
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
		r = s.apply(ctx, s)
	}()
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

// settle waits for a pending attempt and, if the step is still unsaved, applies it again.
func (s *nightStopStep) settle(ctx context.Context) {
	if s.pending != nil {
		s.await(nightStopRetryWait)
	}
	if s.pending == nil && !s.saved() {
		s.attempt(ctx, stopHistoryWriteLimit)
		s.await(nightStopRetryWait)
	}
}

// stopsSent settles the step as soon as the stops are out, without waiting for their
// confirmations. It is called once, and finish and night wait for it.
func (s *nightStopStep) stopsSent(ctx context.Context) {
	defer close(s.settled)
	s.settle(ctx)
}

// finish returns the step's final result. A step that is still unsaved is tried one
// last time, and the loops stay held until then.
func (s *nightStopStep) finish(ctx context.Context) (v1.EmergencyStopNightSessionOutcome, nightStopHistory) {
	defer s.release()
	<-s.settled
	s.settle(ctx)
	return s.result.out, s.result.history
}

// night returns the session as it was first read, reading it when no attempt got that
// far. A later read can show the session after the step ended it.
func (s *nightStopStep) night(ctx context.Context) *store.NightSessionRecord {
	if rec := s.found.Load(); rec != nil {
		return rec
	}
	select {
	case <-s.settled:
		if s.saved() {
			return s.found.Load()
		}
	case <-time.After(nightStopNightReadLimit):
	}
	if rec := s.found.Load(); rec != nil {
		return rec
	}
	ctx, cancel := context.WithTimeout(ctx, nightStopNightReadLimit)
	defer cancel()
	rec, ok, err := s.h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err == nil && ok {
		s.foundNight(rec)
	}
	return s.found.Load()
}
