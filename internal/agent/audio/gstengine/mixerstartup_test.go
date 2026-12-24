//go:build cgo

package gstengine

import (
	"context"
	"path/filepath"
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
