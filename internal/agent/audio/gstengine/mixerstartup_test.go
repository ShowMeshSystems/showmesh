//go:build cgo

package gstengine

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-gst/go-gst/pkg/gst"
)

// delayKeepAlive holds back the first buffer of every keep-alive source
// built during this test by d, as a node busy at start-up does.
func delayKeepAlive(t *testing.T, d time.Duration) {
	t.Helper()
	orig := newKeepAliveSource
	newKeepAliveSource = func(ch int) gst.Element {
		src := orig(ch)
		var once sync.Once
		src.GetStaticPad("src").AddProbe(gst.PadProbeTypeBuffer, func(gst.Pad, *gst.PadProbeInfo) gst.PadProbeReturn {
			once.Do(func() { time.Sleep(d) })
			return gst.PadProbeRemove
		})
		return src
	}
	t.Cleanup(func() { newKeepAliveSource = orig })
}

// TestAudioPlaysWhenTheKeepAliveStartsLate proves a mixer whose first
// deadline passes before any pad has a buffer waits in silence instead of
// ending its stream, which nothing would ever restart.
func TestAudioPlaysWhenTheKeepAliveStartsLate(t *testing.T) {
	delayKeepAlive(t, 500*time.Millisecond)
	e, capture := newLTCLagEngine(t)
	wav := filepath.Join(t.TempDir(), "tone.wav")
	generateWAV(t, wav, 6)

	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	const handle = "late1"
	if _, err := e.Load(ctx, handle, mediaRef(wav), 6*time.Second); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := e.Start(ctx, handle, 0); err != nil {
		t.Fatalf("Start: %v", err)
	}

	const audibleWithin = 3 * time.Second
	audible := func() bool {
		program, _ := capture.snapshot()
		for _, v := range program {
			if v > silenceThreshold || v < -silenceThreshold {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(audibleWithin); !audible(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no program audio reached the output within %s of Start", audibleWithin)
		}
	}

	if ok, reason := e.Available(); !ok {
		t.Fatalf("Available = false (%s) on an engine that is playing", reason)
	}
	relCtx, relCancel := context.WithTimeout(ctx, 3*time.Second)
	defer relCancel()
	if err := e.Release(relCtx, handle); err != nil {
		t.Fatalf("Release: %v", err)
	}
}

// TestAnEndedMixerMakesTheEngineUnavailable proves an engine that can no
// longer play says so, which is what lets the node rebuild it.
func TestAnEndedMixerMakesTheEngineUnavailable(t *testing.T) {
	e := newTestEngine(t)
	e.channelMixers[0].GetStaticPad("src").PushEvent(gst.NewEventEOS())
	if ok, reason := waitForAvailability(e, false, 2*time.Second); ok || reason != mixerEndedReason {
		t.Fatalf("Available = %v (%q) after a mixer ended its stream, want false with %q", ok, reason, mixerEndedReason)
	}
}

// TestAFailedOutputReportsItsOwnError proves the reason names the output's
// error. The mixers end their streams on the same failure, so without a
// rule for which one stands the engine usually reports only that.
func TestAFailedOutputReportsItsOwnError(t *testing.T) {
	gst.Init()
	const engines = 5
	const failingElement = "GstIdentity"
	for i := range engines {
		// 10ms buffers, so this fails well after New has returned.
		sink, err := gst.ParseBinFromDescription("identity error-after=60 ! fakesink sync=true", true)
		if err != nil {
			t.Fatalf("build a failing sink: %v", err)
		}
		useSinkElement(t, sink)
		// Every channel is a mixer, so a mixer is what the failure reaches.
		cfg := testConfig(resolveByRuntimeFilename)
		cfg.ChannelCount = len(cfg.ProgramChannels)
		e, err := New(cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(func() { _ = e.Close() })
		want := func() bool {
			_, reason := e.Available()
			return strings.Contains(reason, failingElement)
		}
		for deadline := time.Now().Add(5 * time.Second); !want(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				ok, reason := e.Available()
				t.Fatalf("engine %d: Available = %v (%q) after its output failed, want false naming %q", i, ok, reason, failingElement)
			}
		}
	}
}

// TestABusErrorReplacesOnlyTheEndedMixerReason covers each order the
// reasons can be recorded in.
func TestABusErrorReplacesOnlyTheEndedMixerReason(t *testing.T) {
	const busReason = "output pipeline error: device gone"
	ended := func(e *Engine) { e.markBroken(mixerEndedReason) }
	closed := func(e *Engine) { e.markBroken(closedReason) }
	bus := func(e *Engine) { e.breakOnBusError("sink", "device gone", nil) }
	later := func(e *Engine) { e.breakOnBusError("sink", "a later error", nil) }
	for name, tc := range map[string]struct {
		steps []func(*Engine)
		want  string
	}{
		"mixer ended, then bus error": {[]func(*Engine){ended, bus}, busReason},
		"bus error, then mixer ended": {[]func(*Engine){bus, ended}, busReason},
		"closed, then bus error":      {[]func(*Engine){closed, bus}, closedReason},
		"two bus errors":              {[]func(*Engine){bus, later}, busReason},
	} {
		t.Run(name, func(t *testing.T) {
			e := &Engine{availOK: true}
			for _, step := range tc.steps {
				step(e)
			}
			if _, reason := e.Available(); reason != tc.want {
				t.Fatalf("reason = %q, want %q", reason, tc.want)
			}
		})
	}
}
