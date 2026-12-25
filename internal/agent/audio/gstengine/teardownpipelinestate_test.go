//go:build cgo

package gstengine

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-gst/go-gst/pkg/gst"

	agentaudio "github.com/showmeshsystems/showmesh/internal/agent/audio"
)

// TestReleaseFinishesWhileThePipelineReassertsPlaying proves the shared
// pipeline cannot raise a branch that is being torn down. Setting a
// playing pipeline to PLAYING walks its children the way it does on its
// own whenever another branch prerolls.
func TestReleaseFinishesWhileThePipelineReassertsPlaying(t *testing.T) {
	e := newTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()

	const released = 4
	handles := []agentaudio.EngineHandle{"kept"}
	for i := range released {
		handles = append(handles, agentaudio.EngineHandle(fmt.Sprintf("released%d", i)))
	}
	kept := loadPlaying(t, e, ctx, handles...)[0]

	pipeline := e.pipeline
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				pipeline.SetState(gst.StatePlaying)
			}
		}
	}()
	defer func() {
		close(stop)
		select {
		case <-stopped:
		case <-time.After(testCleanupTimeout):
			t.Error("the pipeline's own state change never returned")
		}
	}()

	for _, h := range handles[1:] {
		relCtx, relCancel := context.WithTimeout(ctx, branchStopBudget)
		err := e.Release(relCtx, h)
		relCancel()
		if err != nil {
			t.Fatalf("Release %s: %v", h, err)
		}
	}
	at := kept.queryPosition()
	waitForPosition(t, e, string(handles[0]), at+100*time.Millisecond, 5*time.Second)
}

// TestCloseStopsABranchLeftDetachedByADeferredTeardown proves a branch
// whose teardown never finished still reaches NULL with the pipeline,
// even when a timed-out Release left it out of every handle set.
func TestCloseStopsABranchLeftDetachedByADeferredTeardown(t *testing.T) {
	e := newTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()

	const handle = agentaudio.EngineHandle("detached1")
	b := loadPlaying(t, e, ctx, handle)[0]
	withShrunkTeardownTimeout(t, 2*time.Second)
	holdStateChangePending(t, b)
	b.detachFromPipelineState()
	relCtx, relCancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer relCancel()
	if err := e.Release(relCtx, handle); err == nil {
		t.Fatal("Release returned no error, want it deferred behind the pending state change")
	}

	_ = e.Close()
	for _, el := range b.elements() {
		if state, _, _ := el.GetState(0); state != gst.StateNull {
			t.Errorf("%s is in state %v after Close, want NULL", el.GetName(), state)
		}
	}
}

// unevenToneHz has no whole number of cycles in any audio buffer a mixer or
// decoder here uses, so losing whole buffers still breaks the sine.
const unevenToneHz = 997.3

func writeToneWAV(t *testing.T, path string, length time.Duration) {
	t.Helper()
	samples := make([]int16, int(length.Seconds()*ltcLagSampleRate))
	for i := range samples {
		samples[i] = int16(math.Round(16000 * math.Sin(2*math.Pi*unevenToneHz*float64(i)/ltcLagSampleRate)))
	}
	writeMonoWAV(t, path, samples, ltcLagSampleRate)
}

// TestReleasingABranchLeavesAPlayingSiblingsSamplesUnbroken proves the mix
// of a playing sine stays that one sine while silent siblings are
// swapped and released: a gap, skip or burst breaks its recurrence. See unevenToneHz.
func TestReleasingABranchLeavesAPlayingSiblingsSamplesUnbroken(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	wav := filepath.Join(t.TempDir(), "tone.wav")
	writeToneWAV(t, wav, 10*time.Second)
	start := func(h agentaudio.EngineHandle, silent bool) {
		if _, err := e.Load(ctx, h, mediaRef(wav), 10*time.Second); err != nil {
			t.Fatalf("Load %s: %v", h, err)
		}
		if silent {
			if _, err := e.SetGain(ctx, h, 0); err != nil {
				t.Fatalf("SetGain %s: %v", h, err)
			}
		}
		if _, err := e.Start(ctx, h, 0); err != nil {
			t.Fatalf("Start %s: %v", h, err)
		}
	}

	start("kept", false)
	waitForPosition(t, e, "kept", 500*time.Millisecond, 5*time.Second)
	from := capture.framesCaptured()
	for i := range 4 {
		h := agentaudio.EngineHandle(fmt.Sprintf("silent%d", i))
		start(h, true)
		if _, err := e.Seek(ctx, h, time.Second); err != nil {
			t.Fatalf("Seek %s: %v", h, err)
		}
		waitForPosition(t, e, string(h), 1200*time.Millisecond, 5*time.Second)
		if err := e.Release(ctx, h); err != nil {
			t.Fatalf("Release %s: %v", h, err)
		}
	}
	time.Sleep(500 * time.Millisecond)

	mix, _ := capture.snapshot()
	if len(mix) < from+ltcLagSampleRate/2 {
		t.Fatalf("captured only %d samples across the releases", len(mix)-from)
	}
	// Three samples rounded to 16 bits, so a few counts of error are normal.
	const tolerance = 8.0
	k := 2 * math.Cos(2*math.Pi*unevenToneHz/ltcLagSampleRate)
	peak := 0.0
	for i := from + 1; i < len(mix)-1; i++ {
		peak = math.Max(peak, math.Abs(float64(mix[i])))
		if off := math.Abs(float64(mix[i-1]) + float64(mix[i+1]) - k*float64(mix[i])); off > tolerance {
			t.Fatalf("the playing tone breaks at sample %d of %d by %.0f counts", i-from, len(mix)-from, off)
		}
	}
	if peak < float64(silenceThreshold) {
		t.Fatalf("the captured tone peaks at %.0f, want it audible", peak)
	}
	t.Logf("checked %d consecutive samples", len(mix)-from-2)
}

// TestReleaseReturnsPromptlyWhileTheMixersAreStalled proves a release does
// not wait for the mix to move: with every mixer output parked, a branch's
// streaming threads are parked behind it and only teardown can free them.
func TestReleaseReturnsPromptlyWhileTheMixersAreStalled(t *testing.T) {
	e := newTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	loadPlaying(t, e, ctx, "stalled1", "stalled2")
	// A faded sound's release waits for the mix, so it needs its own bound.
	fadeToSilence(t, ctx, e, "stalled2")

	parked := make(chan struct{}, len(e.channelMixers))
	for _, mixer := range e.channelMixers {
		src := mixer.GetStaticPad("src")
		var once sync.Once
		id := src.AddProbe(gst.PadProbeTypeBlockDownstream, func(gst.Pad, *gst.PadProbeInfo) gst.PadProbeReturn {
			once.Do(func() { parked <- struct{}{} })
			return gst.PadProbeOK
		})
		defer src.RemoveProbe(id)
	}
	for range e.channelMixers {
		select {
		case <-parked:
		case <-time.After(5 * time.Second):
			t.Fatal("a mixer never parked; the stall this test needs did not happen")
		}
	}
	// Longer than a branch's queue and its mixer pads can absorb.
	time.Sleep(5 * queueMaxSizeTime)

	for _, h := range []agentaudio.EngineHandle{"stalled1", "stalled2"} {
		relCtx, relCancel := context.WithTimeout(ctx, 3*time.Second)
		began := time.Now()
		err := e.Release(relCtx, h)
		relCancel()
		if took := time.Since(began); err != nil || took > time.Second {
			t.Fatalf("Release %s took %s with error %v, want it done within 1s of a stalled mix", h, took, err)
		}
	}
}
