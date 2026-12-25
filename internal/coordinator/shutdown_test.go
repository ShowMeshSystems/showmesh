package coordinator

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// recordedShutdown runs the shutdown steps with fakes around background and
// returns the order they ran in, how long they took and the log.
func recordedShutdown(background *backgroundTasks, stopHTTP func(context.Context) error) (order []string, took time.Duration, logs string) {
	var buf bytes.Buffer
	begun := time.Now()
	shutdownSteps{
		stopHTTP: func(ctx context.Context) error {
			order = append(order, "http")
			return stopHTTP(ctx)
		},
		background: background,
		stopMacros: func(ctx context.Context) error {
			order = append(order, "macros")
			return ctx.Err()
		},
		closeBrokers: func(context.Context) { order = append(order, "integration brokers") },
		disconnectMQTT: func(ctx context.Context) error {
			order = append(order, "mqtt")
			return ctx.Err()
		},
		closeStore: func() error {
			order = append(order, "store")
			return nil
		},
	}.run(slog.New(slog.NewTextHandler(&buf, nil)))
	return order, time.Since(begun), buf.String()
}

var shutdownOrder = []string{"http", "macros", "integration brokers", "mqtt", "store"}

func httpStopsAtOnce(context.Context) error { return nil }

func TestShutdownContinuesPastATaskThatNeverReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		background := newBackgroundTasks()
		background.start("stuck loop", func() { <-release })
		background.start("good loop", func() {})

		order, took, logs := recordedShutdown(background, httpStopsAtOnce)
		if took != backgroundWaitLimit {
			t.Errorf("shutdown took %v, want the wait limit of %v", took, backgroundWaitLimit)
		}
		if !slices.Equal(order, shutdownOrder) {
			t.Errorf("steps ran as %v, want %v", order, shutdownOrder)
		}
		if strings.Count(logs, "level=WARN") != 1 || !strings.Contains(logs, "stuck loop") || strings.Contains(logs, "good loop") {
			t.Errorf("want one warning naming only the stuck loop, got:\n%s", logs)
		}
	})
}

func TestShutdownWithASlowHTTPServerStaysInsideTheBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		background := newBackgroundTasks()
		background.start("stuck loop", func() { <-release })

		order, took, logs := recordedShutdown(background, func(ctx context.Context) error {
			<-ctx.Done()
			return errors.New("still serving")
		})
		if took != shutdownBudget {
			t.Errorf("shutdown took %v, want %v", took, shutdownBudget)
		}
		if !slices.Equal(order, shutdownOrder) {
			t.Errorf("steps ran as %v, want %v", order, shutdownOrder)
		}
		if !strings.Contains(logs, "stuck loop") {
			t.Errorf("the log does not name the stuck loop:\n%s", logs)
		}
	})
}

func TestShutdownWaitsForAPushInFlightAndNoLonger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pushTakes = 2 * time.Second
		background := newBackgroundTasks()
		pushed := false
		background.start("push", func() {
			time.Sleep(pushTakes)
			pushed = true
		})

		order, took, logs := recordedShutdown(background, httpStopsAtOnce)
		if !pushed || took != pushTakes {
			t.Errorf("shutdown took %v with the push finished = %v, want %v and true", took, pushed, pushTakes)
		}
		if !slices.Equal(order, shutdownOrder) || logs != "" {
			t.Errorf("steps ran as %v with log %q, want %v and no log", order, logs, shutdownOrder)
		}
	})
}

func TestShutdownWithNothingRunningTakesNoTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, took, logs := recordedShutdown(newBackgroundTasks(), httpStopsAtOnce)
		if took != 0 || logs != "" {
			t.Errorf("shutdown took %v with log %q, want no time and no log", took, logs)
		}
	})
}

// The broker still delivers hellos while the HTTP server is stopping.
func TestNoTaskStartsOnceShutdownBegan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		background := newBackgroundTasks()
		started := false
		recordedShutdown(background, func(context.Context) error {
			background.start("late push", func() { started = true })
			synctest.Wait()
			return nil
		})
		if started {
			t.Error("a push started after shutdown began")
		}
	})
}

// Run with -race: starts from many goroutines overlap the stop and the wait.
func TestTasksStartedDuringShutdownNeverOutliveTheWait(t *testing.T) {
	for range 200 {
		background := newBackgroundTasks()
		closed := false // read by tasks, written after the wait: a race if one outlives it
		callers := make(chan struct{})
		for range 4 {
			go func() {
				defer func() { callers <- struct{}{} }()
				for range 20 {
					background.start("push", func() {
						if closed {
							t.Error("a push ran after the wait returned")
						}
					})
				}
			}()
		}
		background.stop()
		if left := background.wait(context.Background()); len(left) != 0 {
			t.Fatalf("still running after the wait: %v", left)
		}
		closed = true
		for range 4 {
			<-callers
		}
	}
}

func TestMacroStopContext(t *testing.T) {
	deadline := time.Now().Add(10 * time.Second)
	ctx, cancel := macroStopContext(context.Background(), deadline, 3*time.Second)
	defer cancel()

	stopBy, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected a deadline")
	}
	// Bounded from BOTH sides: above, so the reserve is actually held
	// back, and below, so Stop keeps its own share. A macroStopContext
	// that returned "now" on every path (zero budget for Stop, defeating
	// the one reason Stop exists) passed this test's first version.
	wantMax := deadline.Add(-3 * time.Second)
	if stopBy.After(wantMax.Add(50 * time.Millisecond)) {
		t.Fatalf("stop deadline %v is later than expected %v", stopBy, wantMax)
	}
	if stopBy.Before(wantMax.Add(-50 * time.Millisecond)) {
		t.Fatalf("stop deadline %v is earlier than expected %v; Stop's own share of the budget was given away", stopBy, wantMax)
	}
}

func TestMacroStopContext_ClampsWhenLittleTimeRemains(t *testing.T) {
	// Deadline already inside the reserve window: stop must still get a
	// deadline at or after now, never one already in the past.
	deadline := time.Now().Add(1 * time.Second)
	ctx, cancel := macroStopContext(context.Background(), deadline, 3*time.Second)
	defer cancel()

	stopBy, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected a deadline")
	}
	if stopBy.Before(time.Now().Add(-50 * time.Millisecond)) {
		t.Fatalf("stop deadline %v is in the past", stopBy)
	}
}

// TestRunShutdown_DisconnectAlwaysGetsRemainingTime proves the defect this
// fix closes: an executor Stop that blocks past its own sub-deadline (an
// in-flight run cannot be cancelled, so Stop legitimately times out per its
// own doc comment) must not also starve afterStop's context of the time it
// needs to disconnect cleanly. Reverting runShutdown to hand stop and
// afterStop the same shared, already-expiring context makes this fail,
// because afterStop's context would then carry no remaining time.
func TestRunShutdown_DisconnectAlwaysGetsRemainingTime(t *testing.T) {
	deadline := time.Now().Add(macroExecutorStopReserve + 200*time.Millisecond)

	blockingStop := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}

	var afterRemaining time.Duration
	afterStop := func(ctx context.Context) {
		dl, ok := ctx.Deadline()
		if !ok {
			t.Fatal("expected afterStop context to carry a deadline")
		}
		afterRemaining = time.Until(dl)
	}

	stopErr := runShutdown(context.Background(), deadline, blockingStop, afterStop)
	if stopErr == nil {
		t.Fatal("expected stop to report its own sub-deadline exceeded")
	}
	if afterRemaining < macroExecutorStopReserve/2 {
		t.Fatalf("afterStop context had only %v left, want at least %v", afterRemaining, macroExecutorStopReserve/2)
	}
}
