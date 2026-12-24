//go:build cgo

package gstengine

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	agentaudio "github.com/showmeshsystems/showmesh/internal/agent/audio"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// startTone starts a 10s 440Hz tone under handle and waits for it to play.
func startTone(t *testing.T, ctx context.Context, e *Engine, handle agentaudio.EngineHandle) {
	t.Helper()
	wav := filepath.Join(t.TempDir(), "tone.wav")
	generateWAV(t, wav, 10)
	if _, err := e.Load(ctx, handle, mediaRef(wav), 10*time.Second); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := e.Start(ctx, handle, 0); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitForPosition(t, e, string(handle), 500*time.Millisecond, 5*time.Second)
}

// fadeToSilence fades handle out over 500ms and returns the instant the
// engine first reports that fade done.
func fadeToSilence(t *testing.T, ctx context.Context, e *Engine, handle agentaudio.EngineHandle) {
	t.Helper()
	fade := pkgaudio.Fade{Duration: 500 * time.Millisecond, Curve: pkgaudio.FadeCurveLinear}
	if _, err := e.Fade(ctx, handle, fade); err != nil {
		t.Fatalf("Fade: %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		obs, err := e.Observe(ctx, handle)
		if err != nil {
			t.Fatalf("Observe: %v", err)
		}
		if !obs.FadeActive {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the fade never reported done")
		}
	}
}

// lastAudible returns the index of the last sample of mix that is not silence.
func lastAudible(mix []int16) int {
	for i := len(mix) - 1; i >= 0; i-- {
		if mix[i] > 1 || mix[i] < -1 {
			return i
		}
	}
	return -1
}

func peakOf(mix []int16) float64 {
	peak := 0.0
	for _, v := range mix {
		peak = math.Max(peak, math.Abs(float64(v)))
	}
	return peak
}

// TestReleaseRightAfterAFadeEndsAtSilence proves a sound faded to silence
// and released the instant its fade reports done is heard to fade out: the
// end of the ramp is still queued then, and dropping it is an audible click.
func TestReleaseRightAfterAFadeEndsAtSilence(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	const handle = agentaudio.EngineHandle("faded1")
	startTone(t, ctx, e, handle)
	before, _ := capture.snapshot()
	full := peakOf(before)
	if full < float64(silenceThreshold) {
		t.Fatalf("the tone peaks at %.0f before its fade, want it audible", full)
	}

	fadeToSilence(t, ctx, e, handle)
	began := time.Now()
	if err := e.Release(ctx, handle); err != nil {
		t.Fatalf("Release: %v", err)
	}
	took := time.Since(began)
	time.Sleep(300 * time.Millisecond)

	mix, _ := capture.snapshot()
	last := lastAudible(mix)
	// Two whole periods of the tone, so the peak is the envelope at the cut.
	cut := peakOf(mix[max(0, last-2*ltcLagSampleRate/440):last+1]) / full
	t.Logf("Release took %s; the sound ends at %.1f%% of full amplitude", took, 100*cut)
	if cut > 0.02 {
		t.Fatalf("the faded sound is cut off at %.1f%% of full amplitude, want it to reach silence", 100*cut)
	}
}

// TestAStopSilencesASoundStillFadingOut proves an emergency stop reaches
// a released sound whose fade is still being heard.
func TestAStopSilencesASoundStillFadingOut(t *testing.T) {
	e := newTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	const handle = agentaudio.EngineHandle("fadingout1")
	b := loadPlaying(t, e, ctx, handle)[0]
	fadeToSilence(t, ctx, e, handle)

	released := make(chan error, 1)
	go func() { released <- e.Release(ctx, handle) }()
	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		if live, _ := e.LiveHandles(ctx); len(live) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Release never took the handle")
		}
	}
	if _, err := e.ReleaseAll(ctx); err != nil {
		t.Fatalf("ReleaseAll: %v", err)
	}
	if !branchMuted(b) {
		t.Fatal("a sound still fading out was not muted by the time the stop returned")
	}
	if err := <-released; err != nil {
		t.Fatalf("Release: %v", err)
	}
}
