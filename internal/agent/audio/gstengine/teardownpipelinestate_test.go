//go:build cgo

package gstengine

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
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

// TestReleasingABranchLeavesAPlayingSiblingsSamplesUnbroken proves the mix
// of a playing 440Hz sine stays that one sine while silent siblings are
// swapped and released: a gap, skip or burst breaks its recurrence.
func TestReleasingABranchLeavesAPlayingSiblingsSamplesUnbroken(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	wav := filepath.Join(t.TempDir(), "tone.wav")
	generateWAV(t, wav, 10)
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
	k := 2 * math.Cos(2*math.Pi*440/ltcLagSampleRate)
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
