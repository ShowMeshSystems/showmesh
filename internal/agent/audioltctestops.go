package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

var ltcTestStartKnownKeys = map[string]bool{pkgaudio.LTCTestStartTimecode: true, pkgaudio.LTCTestFrameRate: true}

func isLTCTestAction(action string) bool {
	return action == string(pkgaudio.OperationLTCTestStart) || action == string(pkgaudio.OperationLTCTestStop)
}

// audioLTCTestOperations are registered without an audio manager too, so that a
// command sent to a node that cannot run a test is answered with the reason.
func audioLTCTestOperations(mgr *audio.Manager) map[string]OperationFunc {
	return map[string]OperationFunc{
		string(pkgaudio.OperationLTCTestStart): startLTCTest(mgr),
		string(pkgaudio.OperationLTCTestStop):  stopLTCTest(mgr),
	}
}

func startLTCTest(mgr *audio.Manager) OperationFunc {
	const action = string(pkgaudio.OperationLTCTestStart)
	return func(ctx context.Context, params map[string]any, now func() time.Time) (OperationResult, error) {
		if mgr == nil {
			return OperationResult{}, operatorErrorf(reasonAudioNotSetUp)
		}
		if err := rejectUnknownKeys(action, params, ltcTestStartKnownKeys); err != nil {
			return OperationResult{}, err
		}
		start, ok := params[pkgaudio.LTCTestStartTimecode].(string)
		if !ok {
			return OperationResult{}, fmt.Errorf("%s: params.%s must be a string", action, pkgaudio.LTCTestStartTimecode)
		}
		rate, ok := params[pkgaudio.LTCTestFrameRate].(string)
		if !ok {
			return OperationResult{}, fmt.Errorf("%s: params.%s must be a string", action, pkgaudio.LTCTestFrameRate)
		}
		executedAt := now()
		outcome := mgr.StartLTCTest(ctx, audio.LTCSpec{
			FrameRate: pkgaudio.LTCFrameRate(rate), StartTimecode: pkgaudio.LTCTimecode(start),
		})
		return ltcTestResult(outcome, executedAt, now(), map[string]any{
			pkgaudio.LTCTestTimeLimitSeconds: int(pkgaudio.LTCTestLimit.Seconds()),
		}), nil
	}
}

func stopLTCTest(mgr *audio.Manager) OperationFunc {
	return func(ctx context.Context, params map[string]any, now func() time.Time) (OperationResult, error) {
		if mgr == nil {
			return OperationResult{}, operatorErrorf(reasonAudioNotSetUp)
		}
		if err := rejectUnknownKeys(string(pkgaudio.OperationLTCTestStop), params, nil); err != nil {
			return OperationResult{}, err
		}
		executedAt := now()
		outcome := mgr.StopLTCTest(ctx)
		return ltcTestResult(outcome, executedAt, now(), map[string]any{}), nil
	}
}

const reasonLTCTestWeatherDelay = "A weather delay is active. Resume the show to test timecode."

// refuseLTCTestWhileWeatherDelayActive answers a start during a delay as the
// refusal it is, since nothing was started.
func refuseLTCTestWhileWeatherDelayActive(holder *WeatherDelayHolder, op OperationFunc) OperationFunc {
	return func(ctx context.Context, params map[string]any, now func() time.Time) (OperationResult, error) {
		if !holder.Current().Active {
			return op(ctx, params, now)
		}
		at := now()
		return ltcTestResult(pkgaudio.OutcomeResult{Outcome: pkgaudio.OutcomeRefused, Reason: reasonLTCTestWeatherDelay}, at, at, map[string]any{}), nil
	}
}

func ltcTestResult(outcome pkgaudio.OutcomeResult, executedAt, observedAt time.Time, value map[string]any) OperationResult {
	value["outcome"], value["reason"] = string(outcome.Outcome), outcome.Reason
	return OperationResult{
		Confirmed: outcomeConfirmed(outcome), Reason: outcome.Reason,
		Signal: "node.audio.ltc.generator.state", Value: value,
		ExecutedAt: executedAt, ObservedAt: observedAt,
	}
}
