//go:build cgo

package gstengine

import (
	"context"
	"errors"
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

// awaitUnobservedFade fades handle out over 500ms and returns once the fade
// has arrived at volume, without asking the engine about it.
func awaitUnobservedFade(t *testing.T, ctx context.Context, e *Engine, handle agentaudio.EngineHandle) {
	t.Helper()
	b, err := e.branchFor(handle)
	if err != nil {
		t.Fatalf("branchFor: %v", err)
	}
	fade := pkgaudio.Fade{Duration: 500 * time.Millisecond, Curve: pkgaudio.FadeCurveLinear}
	if _, err := e.Fade(ctx, handle, fade); err != nil {
		t.Fatalf("Fade: %v", err)
	}
	arrived := func() bool {
		gain := b.currentGain()
		b.mu.Lock()
		defer b.mu.Unlock()
		return fadeArrived(b.fadeSyncedPos, b.fadeStartPos, b.fadeDuration, gain, b.fadeTargetGain)
	}
	for deadline := time.Now().Add(5 * time.Second); !arrived(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the fade never arrived")
		}
	}
}

// TestReleaseRightAfterAFadeEndsAtSilence proves a sound faded to silence
// and released the instant its fade is done is heard to fade out: the end
// of the ramp is still queued then, and dropping it is an audible click.
func TestReleaseRightAfterAFadeEndsAtSilence(t *testing.T) {
	for name, fadeOut := range map[string]func(*testing.T, context.Context, *Engine, agentaudio.EngineHandle){
		"fade observed done": fadeToSilence,
		"fade not observed":  awaitUnobservedFade,
	} {
		t.Run(name, func(t *testing.T) {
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

			fadeOut(t, ctx, e, handle)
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
		})
	}
}

// TestAReleaseOutOfTimeDuringAFadeIsFinishedInTheBackground proves a caller
// deadline that ends the wait for a fade does not leave the sound loaded.
func TestAReleaseOutOfTimeDuringAFadeIsFinishedInTheBackground(t *testing.T) {
	e := newTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	const handle = agentaudio.EngineHandle("outoftime1")
	b := loadPlaying(t, e, ctx, handle)[0]
	fadeToSilence(t, ctx, e, handle)

	relCtx, relCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer relCancel()
	if err := e.Release(relCtx, handle); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Release = %v, want the caller's own deadline", err)
	}
	finished := func() bool {
		b.mu.Lock()
		released := b.released
		b.mu.Unlock()
		e.mu.Lock()
		defer e.mu.Unlock()
		_, parked := e.retiringBranches[b]
		return released && !parked
	}
	for deadline := time.Now().Add(3 * time.Second); !finished(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the released sound was never torn down")
		}
	}
}

// managerOver returns a Manager driving engine with one 10s tone in its
// asset directory, and a function that starts a session playing it.
func managerOver(t *testing.T, ctx context.Context, e *Engine, engine agentaudio.Engine) (*agentaudio.Manager, func(pkgaudio.SessionID, pkgaudio.SourceRole, pkgaudio.MixPolicy)) {
	t.Helper()
	dir := t.TempDir()
	e.cfg.Resolve = resolveFromAssetDir(dir)
	wav := filepath.Join(dir, "tone.wav")
	generateWAV(t, wav, 10)
	media := pkgaudio.MediaRef{AssetID: "tone", ContentHash: contentHashOf(t, wav), RuntimeFilename: "tone.wav"}
	m := agentaudio.NewManager(engine, agentaudio.NewFileSessionStore(dir), dir, agentaudio.RealDecoder{}, time.Now, nil)
	return m, func(id pkgaudio.SessionID, role pkgaudio.SourceRole, policy pkgaudio.MixPolicy) {
		t.Helper()
		if r := m.Apply(ctx, id, pkgaudio.InvocationID(id+"-apply"), 1, pkgaudio.ApplyRequest{
			SourceRole: pkgaudio.SetField(role),
			Media:      pkgaudio.SetField(media),
			MixPolicy:  pkgaudio.SetField(policy),
		}); r.Outcome == pkgaudio.OutcomeRefused {
			t.Fatalf("apply %s: %+v", id, r)
		}
		if r := m.Start(ctx, id, pkgaudio.InvocationID(id+"-start"), 2); r.Outcome != pkgaudio.OutcomeStarted {
			t.Fatalf("start %s: %+v", id, r)
		}
	}
}

// TestAnEmergencyStopDoesNotWaitForAFadedSound proves a stop silences a
// loud sound at once even when others have only just finished fading out.
func TestAnEmergencyStopDoesNotWaitForAFadedSound(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	m, start := managerOver(t, ctx, e, e)
	start("faded", pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	handles, err := e.LiveHandles(ctx)
	if err != nil || len(handles) != 1 {
		t.Fatalf("live handles = %v, %v, want the one to fade", handles, err)
	}
	start("loud", pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	time.Sleep(500 * time.Millisecond)
	fadeToSilence(t, ctx, e, handles[0])

	at, began := capture.framesCaptured(), time.Now()
	outcomes, _, sweepReason := m.SilenceAll(ctx)
	took := time.Since(began)
	if len(outcomes) != 2 || sweepReason != "" {
		t.Fatalf("SilenceAll = %+v, %q, want two sessions and a clean sweep", outcomes, sweepReason)
	}
	time.Sleep(400 * time.Millisecond)
	mix, _ := capture.snapshot()
	heard := time.Duration(lastAudible(mix)-at) * time.Second / ltcLagSampleRate
	t.Logf("SilenceAll took %s; sound was heard for %s after it was called", took, heard)
	// Either session may be stopped first, so the stop's own length is
	// what shows a wait even when the loud one happened to go first.
	if heard > 100*time.Millisecond || took > 100*time.Millisecond {
		t.Fatalf("the stop took %s and sound was heard for %s, want both within 100ms", took, heard)
	}
}

// slowReleaseEngine holds every Release for a second before running it.
type slowReleaseEngine struct{ *Engine }

func (e slowReleaseEngine) Release(ctx context.Context, handle agentaudio.EngineHandle) error {
	time.Sleep(time.Second)
	return e.Engine.Release(ctx, handle)
}

// TestAnEmergencyStopIsSilentWhileItsReleasesAreSlow proves the mute also
// covers sound already queued, which no gain change can reach.
func TestAnEmergencyStopIsSilentWhileItsReleasesAreSlow(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	m, start := managerOver(t, ctx, e, slowReleaseEngine{e})
	start("first", pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	start("second", pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	time.Sleep(500 * time.Millisecond)

	at := capture.framesCaptured()
	m.SilenceAll(ctx)
	mix, _ := capture.snapshot()
	heard := time.Duration(lastAudible(mix)-at) * time.Second / ltcLagSampleRate
	t.Logf("sound was heard for %s after the stop was called", heard)
	if heard > 100*time.Millisecond {
		t.Fatalf("sound was heard for %s after the stop was called, want it silent within 100ms", heard)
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
