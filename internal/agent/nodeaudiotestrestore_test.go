package agent

import (
	"context"
	"testing"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// A node can boot with its clock behind, which makes the test's own expiry
// look like it is still ahead.
func TestBootNeverRestoresAnAudioTestWhenTheClockIsBehind(t *testing.T) {
	for _, step := range []string{"playing", "paused"} {
		t.Run(step, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			clock := &fakeClock{t: time.Now()}
			mgr, _ := newWeatherDelayTestManager(t, dir, clock)
			ref := writeTestWAV(t, dir, "song.wav", "song")
			mgr.Apply(ctx, pkgaudio.NodeTestSessionID, "apply", 1, pkgaudio.ApplyRequest{
				Media:  pkgaudio.SetField(ref),
				Expiry: pkgaudio.SetField(clock.now().Add(time.Millisecond)),
			})
			if r := mgr.Start(ctx, pkgaudio.NodeTestSessionID, "start", 2); r.Outcome != pkgaudio.OutcomeStarted {
				t.Fatalf("start = %+v, want started", r)
			}
			if step == "paused" {
				mgr.Pause(ctx, pkgaudio.NodeTestSessionID, "pause", 3)
			}

			behind := &fakeClock{t: clock.now().Add(-10 * time.Minute)}
			rebooted, engine := newWeatherDelayTestManager(t, dir, behind)
			restoreAudioSessionsAtBoot(ctx, rebooted, false, discardLogger())
			for _, s := range rebooted.Snapshot(ctx) {
				if s.ID == pkgaudio.NodeTestSessionID && s.State != pkgaudio.StateStopped {
					t.Errorf("the test came back in state %s", s.State)
				}
			}
			for _, call := range engine.snapshot() {
				if call.kind == "start" {
					t.Error("the engine was started after the reboot")
				}
			}
		})
	}
}
