package audio

import (
	"context"
	"errors"
	"fmt"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

const (
	// ltcTestConfirmLimit is how long a test start or stop waits for the
	// engine's own evidence. Output normally follows well within a second.
	ltcTestConfirmLimit = 3 * time.Second

	ltcTestPollInterval = 20 * time.Millisecond

	// ltcTestStopRetryDelay is the wait before a test past its time limit is
	// stopped again after the engine refused to stop it.
	ltcTestStopRetryDelay = 5 * time.Second
)

// The sentences an operator is shown for a timecode test.
const (
	LTCTestNoOutputReason    = "This node has no timecode output. Choose a timecode channel in its audio settings, then try again."
	LTCTestStartFailedReason = "This node could not start timecode. Check its audio output, then try again."
	LTCTestNoFrameReason     = "This node produced no timecode, so the test was stopped. Check its audio output, then try again."
	LTCTestNotStoppedReason  = "Test timecode may still be running on this node. Stop the test again."
	LTCTestTakenOverReason   = "A show started and took over the timecode, so the test ended."
	LTCTestReplacedReason    = "A newer timecode test replaced this one."
	LTCTestStoppedReason     = "The timecode test was stopped before it was confirmed running."
)

// clearTestLocked forgets the running test, if any, and reports whether there
// was one. The caller holds o.mu and stops or replaces the engine's run.
func (o *ltcOwner) clearTestLocked() bool {
	if o.test == 0 {
		return false
	}
	o.test = 0
	o.testTimer.Stop()
	return true
}

// StartLTCTest sends test timecode from spec until it is stopped, a show
// session takes the run, or this node's own time limit passes. It reports
// Started only once the engine confirms a frame of this very run.
func (m *Manager) StartLTCTest(ctx context.Context, spec LTCSpec) pkgaudio.OutcomeResult {
	if problem := pkgaudio.LTCStartProblem(spec.StartTimecode, spec.FrameRate); problem != "" {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: problem}
	}
	gen, ok := m.engine.(LTCGenerator)
	if !ok {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: LTCTestNoOutputReason}
	}
	test, refusal := m.beginLTCTest(ctx, gen, spec)
	if test == 0 {
		return refusal
	}

	deadline := time.NewTimer(m.ltcTestConfirm)
	defer deadline.Stop()
	for {
		running, ended := m.checkLTCTest(ctx, gen, test)
		if ended != "" {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: ended}
		}
		if running {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStarted}
		}
		select {
		case <-time.After(ltcTestPollInterval):
			continue
		case <-ctx.Done():
		case <-deadline.C:
		}
		if err := m.endLTCTest(context.WithoutCancel(ctx), test); err != nil {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeUnconfirmable, Reason: LTCTestNotStoppedReason}
		}
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: LTCTestNoFrameReason}
	}
}

// beginLTCTest claims the run for a new test and starts it as one step, so it
// can never replace a show's run. It returns 0 and the answer when refused.
func (m *Manager) beginLTCTest(ctx context.Context, gen LTCGenerator, spec LTCSpec) (uint64, pkgaudio.OutcomeResult) {
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	if m.ltc.owned {
		return 0, pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: fmt.Sprintf(
			"Audio session %s is sending timecode on this node. Stop it or let it finish, then try again.", m.ltc.id)}
	}
	engineCtx, cancel := boundedEngineCallContext(ctx)
	defer cancel()
	if m.ltc.test != 0 {
		// An engine may report a replaced run as running for a moment. Stopped
		// first, only the new run can confirm the new test.
		if _, err := gen.StopLTC(engineCtx); err != nil {
			m.logLTC("", "audio: stopping the earlier timecode test failed", err.Error())
			return 0, pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: LTCTestNotStoppedReason}
		}
		m.ltc.clearTestLocked()
	}
	if _, err := gen.StartLTC(engineCtx, spec); err != nil {
		if errors.Is(err, ErrNoLTCOutput) {
			return 0, pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: LTCTestNoOutputReason}
		}
		m.logLTC("", "audio: starting a timecode test failed", err.Error())
		return 0, pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeFailed, Reason: LTCTestStartFailedReason}
	}
	m.ltc.lastTest++
	test := m.ltc.lastTest
	m.ltc.test = test
	m.ltc.testTimer = time.AfterFunc(m.ltcTestLimit, func() { m.expireLTCTest(test) })
	return test, pkgaudio.OutcomeResult{}
}

// checkLTCTest reports whether test is confirmed running, or why it is over.
func (m *Manager) checkLTCTest(ctx context.Context, gen LTCGenerator, test uint64) (running bool, ended string) {
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	switch {
	case m.ltc.owned:
		return false, LTCTestTakenOverReason
	case m.ltc.test == 0:
		return false, LTCTestStoppedReason
	case m.ltc.test != test:
		return false, LTCTestReplacedReason
	}
	return gen.ObserveLTC(ctx).State == LTCRunning, ""
}

// StopLTCTest ends the test, if one runs, and never touches a show's run. It
// reports Stopped only once the engine no longer reports timecode.
func (m *Manager) StopLTCTest(ctx context.Context) pkgaudio.OutcomeResult {
	if err := m.endLTCTest(ctx, 0); err != nil {
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeUnconfirmable, Reason: LTCTestNotStoppedReason}
	}
	deadline := time.NewTimer(m.ltcTestConfirm)
	defer deadline.Stop()
	for {
		state, taken := m.ltcStateUnlessTaken(ctx)
		if taken || state == LTCStopped || state == LTCUnsupported {
			return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped}
		}
		select {
		case <-time.After(ltcTestPollInterval):
			continue
		case <-ctx.Done():
		case <-deadline.C:
			// A run that is still failed by now is not emitting anything.
			if state == LTCFailed {
				return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeStopped}
			}
		}
		return pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeUnconfirmable, Reason: LTCTestNotStoppedReason}
	}
}

// ltcStateUnlessTaken observes the run, or reports that a show session or a
// newer test has it, which means the stopped test is over.
func (m *Manager) ltcStateUnlessTaken(ctx context.Context) (LTCState, bool) {
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	if m.ltc.owned || m.ltc.test != 0 {
		return "", true
	}
	return ObserveEngineLTC(ctx, m.engine, m.now()).State, false
}

// endLTCTest stops test, or whichever test runs when test is 0. A test the
// engine would not stop stays claimed, so a later stop still reaches it.
func (m *Manager) endLTCTest(ctx context.Context, test uint64) error {
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	if m.ltc.test == 0 || (test != 0 && m.ltc.test != test) {
		return nil
	}
	if err := m.stopEngineLTC(ctx); err != nil {
		m.logLTC("", "audio: stopping the timecode test failed", err.Error())
		return err
	}
	m.ltc.clearTestLocked()
	return nil
}

// dropLTCTest ends the test after the engine it ran on was replaced, so there
// is no run left that could refuse to stop.
func (m *Manager) dropLTCTest(ctx context.Context) {
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	if m.ltc.clearTestLocked() {
		_ = m.stopEngineLTC(ctx)
	}
}

func (m *Manager) stopEngineLTC(ctx context.Context) error {
	gen, ok := m.engine.(LTCGenerator)
	if !ok {
		return nil
	}
	stopCtx, cancel := boundedEngineCallContext(ctx)
	defer cancel()
	_, err := gen.StopLTC(stopCtx)
	return err
}

// expireLTCTest ends test at its time limit, and keeps trying if the engine
// refuses.
func (m *Manager) expireLTCTest(test uint64) {
	if err := m.endLTCTest(context.Background(), test); err == nil {
		return
	}
	m.ltc.mu.Lock()
	defer m.ltc.mu.Unlock()
	if m.ltc.test == test {
		m.ltc.testTimer.Reset(m.ltcTestStopRetry)
	}
}
