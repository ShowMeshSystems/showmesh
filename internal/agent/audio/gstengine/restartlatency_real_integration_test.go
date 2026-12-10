//go:build cgo

package gstengine

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestRestartOfPlayingHandleLatency measures a Start at a named position on
// a handle already playing (a swap, built after T0) against a Start on a
// loaded, never started handle. Each Start is issued at its T0.
func TestRestartOfPlayingHandleLatency(t *testing.T) {
	const fileLength = 60 * time.Second
	const target = 2 * time.Second
	const settle = time.Second
	const lateBound = 250 * time.Millisecond

	e := newTestEngine(t)
	wav := filepath.Join(t.TempDir(), "song.wav")
	generateWAV(t, wav, fileLength.Seconds())
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()

	// returned and mixed are how long after T0 Start returned and the first
	// buffer reached the mixer; behind is the expected position minus the
	// reported one, one second later.
	measure := func(what string) (returned, mixed, behind time.Duration) {
		t.Helper()
		t0 := time.Now()
		if _, err := e.Start(ctx, "h", target); err != nil {
			t.Fatalf("%s Start: %v", what, err)
		}
		returned = time.Since(t0)
		time.Sleep(settle)
		obs, err := e.Observe(ctx, "h")
		if err != nil {
			t.Fatalf("%s Observe: %v", what, err)
		}
		behind = target + time.Since(t0) - obs.Position
		b, err := e.branchFor("h")
		if err != nil {
			t.Fatalf("%s branch: %v", what, err)
		}
		b.mu.Lock()
		mixed = b.firstMixedAt.Sub(t0)
		b.mu.Unlock()
		if mixed > lateBound {
			t.Errorf("%s: first buffer reached the mixer %v after T0, want under %v", what, mixed, lateBound)
		}
		t.Logf("%s: Start returned %v after T0, first buffer mixed %v after T0, reported position %v behind expected", what, returned, mixed, behind)
		return returned, mixed, behind
	}

	if _, err := e.Load(ctx, "h", mediaRef(wav), fileLength); err != nil {
		t.Fatalf("Load: %v", err)
	}
	measure("armed start")

	waitForPosition(t, e, "h", target+5*time.Second, 15*time.Second)
	for i := 1; i <= 3; i++ {
		measure("restart of a playing handle " + itoa(i))
		waitForPosition(t, e, "h", target+3*time.Second, 15*time.Second)
	}
	_ = e.Release(context.Background(), "h")
}
