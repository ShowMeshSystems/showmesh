//go:build cgo

package gstengine

import (
	"context"
	"fmt"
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
