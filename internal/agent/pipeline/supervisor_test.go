package pipeline

import (
	"context"
	"testing"
	"time"
)

func testSpec(surfaceID string) Spec {
	return Spec{
		SurfaceID: surfaceID,
		Stages: []Stage{
			{Label: "source", Elements: []Element{{Factory: "fakesrc"}}},
			{Label: "sink", Elements: []Element{{Factory: "fakesink"}}},
		},
	}
}

// shutdownSupervisor registers sup.Shutdown as test cleanup, so every
// runner's control-loop goroutine actually exits at the end of each test —
// without this, a goroutine left running past its test's return can read
// [restartPolicy] fields or fake-starter state concurrently with a LATER
// test mutating them, which is exactly the data race this file's tests hit
// before restartPolicy was moved off shared package-level vars.
func shutdownSupervisor(t *testing.T, sup *Supervisor) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sup.Shutdown(ctx)
	})
}

// TestSupervisorApplyReachesRunning proves the ordinary path: Apply starts
// the fake process, which reports its running marker, and Snapshot reflects
// StateRunning.
func TestSupervisorApplyReachesRunning(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	snap, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond)
	if !ok {
		t.Fatalf("did not observe StateRunning; last snapshot: %+v", snap)
	}
	if fs.callCount() != 1 {
		t.Fatalf("callCount = %d, want 1 (proves Apply actually invoked the injected starter)", fs.callCount())
	}
}

// TestSupervisorClearStopsAndDoesNotRestart proves a commanded Clear does not trigger the
// crash-restart path. It fails if stopCurrent's synchronous drain is removed, which lets
// the crash-handling branch see Clear's kill.
func TestSupervisorClearStopsAndDoesNotRestart(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("never reached running before clearing")
	}

	if err := sup.Clear("s1"); err != nil {
		t.Fatalf("Clear: %v", err)
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	snap, ok := sup.AwaitState(ctx2, "s1", []State{StateStopped}, time.Time{}, -1, 5*time.Millisecond)
	if !ok {
		t.Fatalf("did not observe StateStopped after Clear; last snapshot: %+v", snap)
	}

	// Give the (absent) restart path a chance to have fired, if it were
	// going to.
	time.Sleep(50 * time.Millisecond)
	callsAfter := fs.callCount()
	if callsAfter != 1 {
		t.Fatalf("callCount after Clear = %d, want 1 (a commanded stop must never trigger a restart)", callsAfter)
	}
	snap, _ = sup.Snapshot("s1")
	if snap.State != StateStopped {
		t.Fatalf("state after settling = %q, want %q", snap.State, StateStopped)
	}
}

// snapshotAllHas reports whether sup.SnapshotAll() currently names
// surfaceID.
func snapshotAllHas(sup *Supervisor, surfaceID string) bool {
	for _, s := range sup.SnapshotAll() {
		if s.SurfaceID == surfaceID {
			return true
		}
	}
	return false
}

// TestSupervisorClearedSurfaceExcludedFromSnapshotAll proves SnapshotAll, the render report's
// source, stops naming a cleared surface, while Snapshot, which AwaitState uses to confirm
// the clear, still sees StateStopped.
func TestSupervisorClearedSurfaceExcludedFromSnapshotAll(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("never reached running before clearing")
	}
	if !snapshotAllHas(sup, "s1") {
		t.Fatalf("s1 missing from SnapshotAll while running, want present")
	}

	if err := sup.Clear("s1"); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	// Confirm the clear itself via Snapshot/AwaitState — unaffected by the
	// SnapshotAll exclusion below. isCleared is set by the SAME
	// control-loop goroutine that just transitioned to Stopped (both
	// inside loop's cmdClear branch), so observing Stopped here already
	// happens-after setCleared(true).
	if _, ok := sup.AwaitState(ctx2, "s1", []State{StateStopped}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("did not observe StateStopped after Clear")
	}

	if snapshotAllHas(sup, "s1") {
		t.Fatalf("s1 still present in SnapshotAll after Clear, want excluded so the render report stops naming it")
	}

	// Re-applying must bring it back.
	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("re-Apply: %v", err)
	}
	ctx3, cancel3 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel3()
	if _, ok := sup.AwaitState(ctx3, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("never reached running after re-Apply")
	}
	if !snapshotAllHas(sup, "s1") {
		t.Fatalf("s1 missing from SnapshotAll after re-Apply, want present again")
	}
}

// TestSupervisorCrashTriggersRestart proves the opposite of the Clear test:
// an unrequested exit IS treated as a crash and does trigger a restart.
func TestSupervisorCrashTriggersRestart(t *testing.T) {
	clock := newFakeClock(time.Now())
	// procCh hands the started fakeProcess to this goroutine through a
	// channel receive, not a plain slice: AwaitState observing StateRunning
	// only proves the supervisor reached that state, it does not publish an
	// unsynchronized write on some other goroutine to this one. The state
	// transition is driven by onRunningMarker firing on its own goroutine,
	// which can race ahead of (or behind) the starter callback below, so a
	// receive that blocks until the handle actually arrives is required —
	// reading a slice index right after AwaitState returns is not enough.
	procCh := make(chan *fakeProcess, 1)
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, func(ctx context.Context, path string, args []string, onRunningMarker func()) (ProcessHandle, error) {
		h, err := fs.Start(ctx, path, args, onRunningMarker)
		procCh <- h.(*fakeProcess)
		return h, err
	}, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	var proc *fakeProcess
	select {
	case proc = <-procCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("starter callback never sent the started process")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("never reached running")
	}

	// Simulate a crash by exiting the fake process directly (never through Supervisor.Clear).
	// SawRunningMarker: true records that this attempt reached PLAYING, which is what
	// resets consecFails.
	code := 1
	proc.exitNow(ExitResult{ExitCode: &code, StderrTail: "boom", SawRunningMarker: true})

	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if _, ok := sup.AwaitState(ctx2, "s1", []State{StateRestarting}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("crash did not transition to StateRestarting")
	}

	snap, _ := sup.Snapshot("s1")
	if snap.RestartCount != 1 {
		t.Fatalf("RestartCount = %d, want 1", snap.RestartCount)
	}
	if snap.LastExitCode == nil || *snap.LastExitCode != 1 {
		t.Fatalf("LastExitCode = %v, want 1", snap.LastExitCode)
	}
	if snap.ConsecutiveFailures != 0 {
		t.Fatalf("ConsecutiveFailures = %d, want 0: a crash after reaching PLAYING must reset the lockout counter", snap.ConsecutiveFailures)
	}
}

// fastTestPolicy shrinks every restartPolicy duration so backoff- and
// lockout-driven tests run in milliseconds instead of seconds, without
// touching any package-level state (see newSupervisorWithPolicy's doc
// comment on why this replaced mutating shared vars).
var fastTestPolicy = restartPolicy{
	maxConsecutiveFastFailures: 5,
	initialBackoff:             5 * time.Millisecond,
	maxBackoff:                 20 * time.Millisecond,
}

// TestSupervisorFastFailureLockout proves repeated immediate crashes stop being retried after
// maxConsecutiveFastFailures and report StateFailed. It fails on the callCount bound below
// if the lockout is removed.
func TestSupervisorFastFailureLockout(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	fs.onStart = func(p *fakeProcess, _ func()) {
		// Simulate an instant crash: exit before ever calling
		// onRunningMarker, on its own goroutine so Start can return first
		// (matching how a real process's exit is observed asynchronously).
		code := 1
		go p.exitNow(ExitResult{ExitCode: &code, StderrTail: "immediate crash"})
	}
	sup := newSupervisorWithPolicy(clock.Now, fs.Start, testLogger{}, fastTestPolicy)
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, ok := sup.AwaitState(ctx, "s1", []State{StateFailed}, time.Time{}, -1, 10*time.Millisecond)
	if !ok {
		t.Fatalf("never reached StateFailed; last snapshot: %+v", snap)
	}
	if snap.ConsecutiveFailures < fastTestPolicy.maxConsecutiveFastFailures {
		t.Fatalf("ConsecutiveFailures = %d, want >= %d", snap.ConsecutiveFailures, fastTestPolicy.maxConsecutiveFastFailures)
	}

	// Give any further (wrongly persisting) restart loop a chance to run;
	// the call count must stay bounded rather than climbing forever.
	time.Sleep(200 * time.Millisecond)
	callsAtFailure := fs.callCount()
	time.Sleep(200 * time.Millisecond)
	if fs.callCount() != callsAtFailure {
		t.Fatalf("callCount grew from %d to %d after entering StateFailed: restart loop did not stop", callsAtFailure, fs.callCount())
	}
}

// TestSupervisorSlowRepeatedFailureStillLocksOut proves a pipeline that never reaches PLAYING
// locks out however long each attempt takes to crash: elapsed time never resets the
// consecutive-failure counter.
func TestSupervisorSlowRepeatedFailureStillLocksOut(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	fs.onStart = func(p *fakeProcess, _ func()) {
		// Never call onRunningMarker (this attempt does not reach PLAYING) and advance the clock
		// well before exiting, on its own goroutine so Start can return first.
		go func() {
			clock.Advance(10 * time.Second)
			code := 1
			p.exitNow(ExitResult{ExitCode: &code, StderrTail: "slow crash, never healthy"})
		}()
	}
	sup := newSupervisorWithPolicy(clock.Now, fs.Start, testLogger{}, fastTestPolicy)
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, ok := sup.AwaitState(ctx, "s1", []State{StateFailed}, time.Time{}, -1, 10*time.Millisecond)
	if !ok {
		t.Fatalf("never reached StateFailed despite repeated crashes that never saw PLAYING; last snapshot: %+v", snap)
	}
	if snap.ConsecutiveFailures < fastTestPolicy.maxConsecutiveFastFailures {
		t.Fatalf("ConsecutiveFailures = %d, want >= %d", snap.ConsecutiveFailures, fastTestPolicy.maxConsecutiveFastFailures)
	}

	// An explicit restart clears the lockout and tries again.
	fs.onStart = nil // let the next attempt reach StateRunning
	if err := sup.Restart("s1"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if _, ok := sup.AwaitState(ctx2, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("explicit Restart after lockout did not reach StateRunning")
	}
}

// TestSupervisorStaleRunningMarkerCannotOverwriteFailed proves a marker arriving after its
// process exited is ignored. After a lockout no further transition would correct a wrongly
// applied StateRunning, hiding the failed pipeline.
func TestSupervisorStaleRunningMarkerCannotOverwriteFailed(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	var staleMarker func()
	fs.onStart = func(p *fakeProcess, onRunningMarker func()) {
		staleMarker = onRunningMarker // held, not called: this attempt never reports PLAYING
		code := 1
		go p.exitNow(ExitResult{ExitCode: &code, StderrTail: "immediate crash"})
	}
	oneShotLockout := fastTestPolicy
	oneShotLockout.maxConsecutiveFastFailures = 1
	sup := newSupervisorWithPolicy(clock.Now, fs.Start, testLogger{}, oneShotLockout)
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, ok := sup.AwaitState(ctx, "s1", []State{StateFailed}, time.Time{}, -1, 10*time.Millisecond); !ok {
		t.Fatalf("never reached StateFailed")
	}

	// The stale marker arrives long after the lockout: onRunningMarker has no ordering
	// guarantee against the loop, so the fake must be able to call it late.
	if staleMarker == nil {
		t.Fatalf("test setup bug: onRunningMarker was never captured")
	}
	staleMarker()

	time.Sleep(200 * time.Millisecond)
	snap, _ := sup.Snapshot("s1")
	if snap.State != StateFailed {
		t.Fatalf("State = %q after a stale onRunningMarker fired post-lockout, want %q (F10: a marker from a dead attempt must not overwrite a later state)", snap.State, StateFailed)
	}
}

// TestSupervisorUnsupportedWhenGstLaunchMissing proves an absent binary
// degrades to StateUnsupported rather than erroring or looping, and that it
// does so without ever invoking the process starter.
func TestSupervisorUnsupportedWhenGstLaunchMissing(t *testing.T) {
	oldLook := lookPathFunc
	oldEnv := lookupEnvFunc
	defer func() { lookPathFunc = oldLook; lookupEnvFunc = oldEnv }()
	lookPathFunc = func(string) (string, error) { return "", errNotFoundForTest }
	lookupEnvFunc = func(string) (string, bool) { return "", false }

	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, ok := sup.AwaitState(ctx, "s1", []State{StateUnsupported}, time.Time{}, -1, 5*time.Millisecond); !ok {
		t.Fatalf("did not observe StateUnsupported when gst-launch is absent")
	}
	if fs.callCount() != 0 {
		t.Fatalf("callCount = %d, want 0: an absent binary must never invoke the process starter", fs.callCount())
	}
}

type notFoundErr struct{}

func (notFoundErr) Error() string { return "executable file not found in $PATH" }

var errNotFoundForTest = notFoundErr{}

// TestSupervisorConfirmationEvidencePostDatesDispatch proves AwaitState confirms only a snapshot
// observed at or after the dispatch time. It fails if [runner.Snapshot] restamps ObservedAt
// from the clock instead of returning the stored evidence time.
func TestSupervisorConfirmationEvidencePostDatesDispatch(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	// First apply: reaches StateRunning immediately (stale, "old" evidence).
	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	staleSnap, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond)
	if !ok {
		t.Fatalf("setup: never reached initial running state")
	}

	// dispatchTime is set to strictly AFTER the stale evidence, with NOTHING
	// yet done to produce fresh evidence: the runner is still sitting in
	// exactly the same StateRunning it was in before, with the SAME
	// ObservedAt from before dispatchTime.
	clock.Advance(time.Hour)
	dispatchTime := clock.Now()

	// The state matches (StateRunning) but its evidence predates dispatchTime, so a bounded
	// poll must time out with found=false rather than accept the stale match.
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer shortCancel()
	if snap, found := sup.AwaitState(shortCtx, "s1", []State{StateRunning}, dispatchTime, -1, 5*time.Millisecond); found {
		t.Fatalf("AwaitState reported found=true using stale evidence dated %s (before dispatch %s); snapshot: %+v",
			staleSnap.ObservedAt, dispatchTime, snap)
	}

	// Now produce fresh evidence — the equivalent of the pipeline actually
	// reaching PLAYING after a real restart — and confirm the same kind of
	// call succeeds once genuinely fresh evidence exists.
	clock.Advance(time.Second)
	fs.onStart = nil // subsequent starts report running immediately
	if err := sup.Restart("s1"); err != nil {
		t.Fatalf("second Restart: %v", err)
	}
	freshCtx, freshCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer freshCancel()
	freshDispatch := clock.Now()
	snap, found := sup.AwaitState(freshCtx, "s1", []State{StateRunning}, freshDispatch, -1, 5*time.Millisecond)
	if !found {
		t.Fatalf("did not observe fresh running evidence after the second restart")
	}
	if snap.ObservedAt.Before(freshDispatch) {
		t.Fatalf("ObservedAt %s is before dispatch %s: evidence does not post-date dispatch", snap.ObservedAt, freshDispatch)
	}
}

// TestSetTransportProbeNeverMovesStateObservedAt proves a probe lands on TransportObservedAt
// only. A fresh ObservedAt must mean pipeline state moved, or a stale "running" snapshot
// could be reconfirmed by an unrelated probe.
func TestSetTransportProbeNeverMovesStateObservedAt(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	before, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond)
	if !ok {
		t.Fatalf("did not observe StateRunning; last snapshot: %+v", before)
	}

	clock.Advance(time.Hour)
	probeAt := clock.Now()
	sup.SetTransportProbe("s1", "ndi", true, "", probeAt)

	after, ok := sup.Snapshot("s1")
	if !ok {
		t.Fatalf("no snapshot for s1 after SetTransportProbe")
	}
	if !after.ObservedAt.Equal(before.ObservedAt) {
		t.Fatalf("State ObservedAt moved from %s to %s after SetTransportProbe with no state transition — this defeats every caller (including the coordinator) that fences confirmation on ObservedAt freshness",
			before.ObservedAt, after.ObservedAt)
	}
	if after.State != StateRunning {
		t.Fatalf("State = %q after SetTransportProbe, want unchanged %q", after.State, StateRunning)
	}
	if !after.TransportObservedAt.Equal(probeAt) {
		t.Fatalf("TransportObservedAt = %s, want %s (the probe's own evidence must still be recorded, just not on the shared ObservedAt)", after.TransportObservedAt, probeAt)
	}
}

// TestSetFrameCountsNeverMovesStateObservedAt proves frame counters land their timestamp on
// FramesObservedAt only, never on the State/ObservedAt pair that the coordinator's
// render-command confirmation relies on.
func TestSetFrameCountsNeverMovesStateObservedAt(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Apply(testSpec("s1")); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	before, ok := sup.AwaitState(ctx, "s1", []State{StateRunning}, time.Time{}, -1, 5*time.Millisecond)
	if !ok {
		t.Fatalf("did not observe StateRunning; last snapshot: %+v", before)
	}

	clock.Advance(time.Hour)
	rate := 39.997
	framesAt := clock.Now()
	sup.SetFrameCounts("s1", 1200, 3, 1, &rate, framesAt)

	after, ok := sup.Snapshot("s1")
	if !ok {
		t.Fatalf("no snapshot for s1 after SetFrameCounts")
	}
	if !after.ObservedAt.Equal(before.ObservedAt) {
		t.Fatalf("State ObservedAt moved from %s to %s after SetFrameCounts with no state transition, which is exactly the render-signal staleness bug: the shared ObservedAt must never be perturbed by a continuously sampled counter",
			before.ObservedAt, after.ObservedAt)
	}
	if after.State != StateRunning {
		t.Fatalf("State = %q after SetFrameCounts, want unchanged %q", after.State, StateRunning)
	}
	if !after.FramesObservedAt.Equal(framesAt) {
		t.Fatalf("FramesObservedAt = %s, want %s (the counters' own evidence must still be recorded, just not on the shared ObservedAt)", after.FramesObservedAt, framesAt)
	}
	if after.FramesWritten != 1200 || after.FramesLate != 3 || after.FramesDropped != 1 {
		t.Fatalf("frame counters = %d/%d/%d, want 1200/3/1", after.FramesWritten, after.FramesLate, after.FramesDropped)
	}
}

// TestRestartOnNeverAppliedSurfaceErrorsAndCreatesNoPhantom proves Restart refuses a mistyped or
// stale surface id and creates no runner that SnapshotAll would then report with no
// discoverable way to remove it.
func TestRestartOnNeverAppliedSurfaceErrorsAndCreatesNoPhantom(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if err := sup.Restart("never-applied"); err == nil {
		t.Fatalf("Restart on a never-applied surface: err = nil, want a refusal naming there is nothing to restart")
	}
	if snaps := sup.SnapshotAll(); len(snaps) != 0 {
		t.Fatalf("SnapshotAll() after a refused Restart = %+v, want empty — Restart must never manufacture a runner", snaps)
	}
	if _, ok := sup.Snapshot("never-applied"); ok {
		t.Fatalf("Snapshot(%q) reports ok=true after a refused Restart, want no runner to exist at all", "never-applied")
	}
}

// TestSetTransportProbeOnNeverAppliedSurfaceReturnsFalseAndCreatesNoPhantom proves the probe
// records nothing and creates no runner for an unknown surface; renderops.go's probeTransport
// turns that false into a refusal.
func TestSetTransportProbeOnNeverAppliedSurfaceReturnsFalseAndCreatesNoPhantom(t *testing.T) {
	clock := newFakeClock(time.Now())
	fs := &fakeStarter{}
	sup := NewSupervisor(clock.Now, fs.Start, testLogger{})
	shutdownSupervisor(t, sup)

	if recorded := sup.SetTransportProbe("never-applied", "ndi", true, "", clock.Now()); recorded {
		t.Fatalf("SetTransportProbe on a never-applied surface: recorded = true, want false")
	}
	if snaps := sup.SnapshotAll(); len(snaps) != 0 {
		t.Fatalf("SnapshotAll() after a refused SetTransportProbe = %+v, want empty — it must never manufacture a runner", snaps)
	}
}
