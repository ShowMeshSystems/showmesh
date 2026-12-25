package audio

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// emittingEngine confirms each LTC run as soon as it starts, which is what a
// working backend does a moment later.
type emittingEngine struct{ *FakeEngine }

func (e emittingEngine) StartLTC(ctx context.Context, spec LTCSpec) (LTCObservation, error) {
	obs, err := e.FakeEngine.StartLTC(ctx, spec)
	if err == nil {
		e.EmitLTCFrame()
	}
	return obs, err
}

// noOutputEngine is a running engine with no LTC channel.
type noOutputEngine struct{ *FakeEngine }

func (noOutputEngine) StartLTC(context.Context, LTCSpec) (LTCObservation, error) {
	return LTCObservation{State: LTCUnsupported}, ErrNoLTCOutput
}

var testLTC = LTCSpec{FrameRate: pkgaudio.LTCFrameRate25, StartTimecode: "05:00:00:00"}

func newLTCTestManager(t *testing.T) (*Manager, *FakeEngine) {
	t.Helper()
	m := newTestManager(t, newClock(time.Now()))
	fake := fakeOf(t, m)
	m.engine = emittingEngine{fake}
	m.ltcTestConfirm = 100 * time.Millisecond
	configureLTC(m, pkgaudio.LTCFrameRate30, "01:00:00:00")
	return m, fake
}

func mustStartLTCTest(t *testing.T, m *Manager) {
	t.Helper()
	if r := m.StartLTCTest(context.Background(), testLTC); r.Outcome != pkgaudio.OutcomeStarted {
		t.Fatalf("start test = %+v, want started", r)
	}
}

func startShow(t *testing.T, m *Manager) {
	t.Helper()
	ref := writeTestAsset(t, m.assetDir, "show.wav", "asset-show", []byte("show"))
	startPlaying(t, m, context.Background(), "show", ref, pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
}

func assertLTCRun(t *testing.T, fake *FakeEngine, want pkgaudio.LTCTimecode) {
	t.Helper()
	spec, running := fake.LastLTCRequest()
	if !running && want == "" {
		return
	}
	if !running || spec.StartTimecode != want {
		t.Fatalf("engine run = %+v running=%v, want %q", spec, running, want)
	}
}

func ltcTestRunning(m *Manager) bool {
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	return m.ltc.test != 0
}

func waitForLTCTestEnd(t *testing.T, m *Manager) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ltcTestRunning(m); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the test never ended by itself")
		}
	}
}

func TestLTCTestStartsAndStops(t *testing.T) {
	m, fake := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	assertLTCRun(t, fake, testLTC.StartTimecode)
	if r := m.StopLTCTest(context.Background()); r.Outcome != pkgaudio.OutcomeStopped {
		t.Fatalf("stop = %+v, want stopped", r)
	}
	assertLTCRun(t, fake, "")
	if r := m.StopLTCTest(context.Background()); r.Outcome != pkgaudio.OutcomeStopped {
		t.Fatalf("stop with no test = %+v, want stopped", r)
	}
}

func TestLTCTestRefusesBadSpecAndMissingOutput(t *testing.T) {
	m, fake := newLTCTestManager(t)
	for spec, want := range map[LTCSpec]string{
		{FrameRate: "23.976", StartTimecode: "00:00:00:00"}: "is not supported",
		{FrameRate: "25", StartTimecode: "1:00"}:            "is not a valid timecode",
		{FrameRate: "25", StartTimecode: "00:00:00:25"}:     "too high for frame rate 25",
	} {
		if r := m.StartLTCTest(context.Background(), spec); r.Outcome != pkgaudio.OutcomeRefused || !strings.Contains(r.Reason, want) {
			t.Errorf("start %+v = %+v, want refused with %q", spec, r, want)
		}
	}
	assertLTCRun(t, fake, "")
	m.engine = noOutputEngine{fake}
	if r := m.StartLTCTest(context.Background(), testLTC); r.Outcome != pkgaudio.OutcomeRefused || r.Reason != LTCTestNoOutputReason {
		t.Errorf("start with no output = %+v, want the no output refusal", r)
	}
	if ltcTestRunning(m) {
		t.Error("a refused test holds the run")
	}
}

func TestLTCTestIsNotStartedWithoutAFrame(t *testing.T) {
	m, fake := newLTCTestManager(t)
	m.engine = fake
	if r := m.StartLTCTest(context.Background(), testLTC); r.Outcome != pkgaudio.OutcomeFailed || r.Reason != LTCTestNoFrameReason {
		t.Fatalf("start = %+v, want failed for no frame", r)
	}
	assertLTCRun(t, fake, "")
	if ltcTestRunning(m) {
		t.Error("the unconfirmed test still holds the run")
	}
}

func TestShowTakesTheRunFromATest(t *testing.T) {
	m, fake := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	startShow(t, m)
	assertLTCRun(t, fake, "01:00:00:00")
	if ltcTestRunning(m) {
		t.Error("the test outlived the show's start")
	}
	if r := m.StopLTCTest(context.Background()); r.Outcome != pkgaudio.OutcomeStopped {
		t.Errorf("stop = %+v, want stopped", r)
	}
	assertLTCRun(t, fake, "01:00:00:00")
}

func TestLTCTestNeverTakesTheRunFromAShow(t *testing.T) {
	m, fake := newLTCTestManager(t)
	startShow(t, m)
	if r := m.StartLTCTest(context.Background(), testLTC); r.Outcome != pkgaudio.OutcomeRefused || !strings.Contains(r.Reason, "session show is sending timecode") {
		t.Fatalf("start = %+v, want refused naming the show session", r)
	}
	assertLTCRun(t, fake, "01:00:00:00")
}

func TestShowStartingDuringTestStartsKeepsTheRun(t *testing.T) {
	for range 20 {
		m, fake := newLTCTestManager(t)
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				m.StartLTCTest(context.Background(), testLTC)
				m.StopLTCTest(context.Background())
			}()
		}
		startShow(t, m)
		wg.Wait()
		assertLTCRun(t, fake, "01:00:00:00")
	}
}

func TestShowThatCannotSendTimecodeStillEndsTheTest(t *testing.T) {
	t.Run("no settings", func(t *testing.T) {
		m, fake := newLTCTestManager(t)
		m.settings = DefaultSettings
		mustStartLTCTest(t, m)
		startShow(t, m)
		assertLTCRun(t, fake, "")
	})
	t.Run("engine refuses the show's run", func(t *testing.T) {
		m, fake := newLTCTestManager(t)
		mustStartLTCTest(t, m)
		fake.InjectLTCFailure(errors.New("busy"))
		startShow(t, m)
		assertLTCRun(t, fake, "")
		if ltcTestRunning(m) {
			t.Error("the test outlived the show's start")
		}
	})
}

// deadLTCEngine is an engine that no longer accepts any LTC call.
type deadLTCEngine struct{ *FakeEngine }

func (deadLTCEngine) StartLTC(context.Context, LTCSpec) (LTCObservation, error) {
	return LTCObservation{State: LTCFailed}, errors.New("busy")
}

func (deadLTCEngine) StopLTC(context.Context) (LTCObservation, error) {
	return LTCObservation{State: LTCFailed}, errors.New("busy")
}

func TestLTCTestTheShowCouldNotStopKeepsItsTimeLimit(t *testing.T) {
	m, fake := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	m.engine = deadLTCEngine{fake}
	startShow(t, m)
	if !ltcTestRunning(m) {
		t.Fatal("a test that may still run lost its time limit")
	}
	m.engine = emittingEngine{fake}
	m.expireLTCTest(m.ltc.lastTest)
	assertLTCRun(t, fake, "")
}

func TestSilenceAllEndsTheLTCTest(t *testing.T) {
	m, fake := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	fake.InjectLTCFailure(errors.New("busy"))
	if _, _, reason := m.SilenceAll(context.Background()); reason != LTCTestNotStoppedReason {
		t.Errorf("reason = %q, want it to say the test may still run", reason)
	}
	if _, _, reason := m.SilenceAll(context.Background()); reason != "" {
		t.Errorf("reason = %q, want a clean stop", reason)
	}
	assertLTCRun(t, fake, "")
	mustStartLTCTest(t, m)
	m.SilenceAllExcept(context.Background(), "alert")
	assertLTCRun(t, fake, "")
}

func TestLTCTestEndsAtItsTimeLimit(t *testing.T) {
	m, fake := newLTCTestManager(t)
	m.ltcTestLimit, m.ltcTestStopRetry = 30*time.Millisecond, time.Millisecond
	mustStartLTCTest(t, m)
	fake.InjectLTCFailure(errors.New("busy"))
	waitForLTCTestEnd(t, m)
	assertLTCRun(t, fake, "")
}

func TestLTCTestTimeLimitRestartsWithEachTest(t *testing.T) {
	m, fake := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	first := m.ltc.lastTest
	mustStartLTCTest(t, m)
	m.expireLTCTest(first)
	assertLTCRun(t, fake, testLTC.StartTimecode)
	if !ltcTestRunning(m) {
		t.Error("the first test's limit ended the second test")
	}
}

// guardedEngine keeps reporting a run that a start replaced directly, as a real
// backend does while the old run's audio is still leaving, and never confirms
// the new one.
type guardedEngine struct {
	*FakeEngine
	old bool
}

func (e *guardedEngine) StartLTC(ctx context.Context, spec LTCSpec) (LTCObservation, error) {
	e.old = e.FakeEngine.ObserveLTC(ctx).State == LTCRunning
	return e.FakeEngine.StartLTC(ctx, spec)
}

func (e *guardedEngine) ObserveLTC(ctx context.Context) LTCObservation {
	if e.old {
		return LTCObservation{State: LTCRunning}
	}
	return e.FakeEngine.ObserveLTC(ctx)
}

func TestLTCTestIsNotConfirmedByTheRunItReplaces(t *testing.T) {
	m, fake := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	m.engine = &guardedEngine{FakeEngine: fake}
	if r := m.StartLTCTest(context.Background(), testLTC); r.Outcome != pkgaudio.OutcomeFailed || r.Reason != LTCTestNoFrameReason {
		t.Errorf("second start = %+v, want it to need a frame of its own", r)
	}
}

func TestObserveLTCSaysWhetherATestHoldsTheRun(t *testing.T) {
	m, _ := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	if !m.ObserveLTC(context.Background()).TestRunning {
		t.Error("a running test is not reported")
	}
	startShow(t, m)
	if obs := m.ObserveLTC(context.Background()); obs.State != LTCRunning || obs.TestRunning {
		t.Errorf("during a show = %+v, want running and no test", obs)
	}
}

func TestLTCTestIsNotStartedAgainAfterARestart(t *testing.T) {
	m, _ := newLTCTestManager(t)
	mustStartLTCTest(t, m)
	restarted := newTestManagerInDir(m.assetDir, newClock(time.Now()))
	if err := restarted.RestoreAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertLTCRun(t, fakeOf(t, restarted), "")
	if ltcTestRunning(restarted) {
		t.Error("the restarted agent holds a test")
	}
}

func TestEngineRebindEndsTheLTCTest(t *testing.T) {
	m, first := newLTCTestManager(t)
	switchable := NewSwitchableEngine()
	switchable.Set(emittingEngine{first})
	m.engine = switchable
	mustStartLTCTest(t, m)
	second := NewFakeEngine(time.Now)
	m.RebindEngine(context.Background(), switchable, emittingEngine{second}, RebindReasonEngineRebind)
	assertLTCRun(t, second, "")
	if ltcTestRunning(m) {
		t.Error("the test outlived its engine")
	}
	mustStartLTCTest(t, m)
	assertLTCRun(t, second, testLTC.StartTimecode)
}

func TestLTCTestStoppedWhileStartingSaysSo(t *testing.T) {
	m, fake := newLTCTestManager(t)
	m.engine, m.ltcTestConfirm = fake, 5*time.Second
	done := make(chan pkgaudio.OutcomeResult, 1)
	go func() { done <- m.StartLTCTest(context.Background(), testLTC) }()
	for !ltcTestRunning(m) {
		time.Sleep(time.Millisecond)
	}
	m.StopLTCTest(context.Background())
	if r := <-done; r.Outcome != pkgaudio.OutcomeFailed || r.Reason != LTCTestStoppedReason {
		t.Errorf("start = %+v, want failed because it was stopped", r)
	}
}
