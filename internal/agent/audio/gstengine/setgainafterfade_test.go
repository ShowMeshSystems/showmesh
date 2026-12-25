//go:build cgo

package gstengine

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentaudio "github.com/showmeshsystems/showmesh/internal/agent/audio"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// constantLevel is a sample value held for a whole file, so each captured
// sample states the gain it was mixed at.
const constantLevel = 16000

// gainTolerance allows for sample rounding and dither, not for a click.
const gainTolerance = 0.01

const constantWAVLength = 20 * time.Second

func writeConstantWAV(t *testing.T, path string, level int16) {
	t.Helper()
	samples := make([]int16, int(constantWAVLength.Seconds())*ltcLagSampleRate)
	for i := range samples {
		samples[i] = level
	}
	size := uint32(2 * len(samples))
	var out bytes.Buffer
	for _, field := range []any{
		[]byte("RIFF"), 36 + size, []byte("WAVEfmt "), uint32(16), uint16(1), uint16(1),
		uint32(ltcLagSampleRate), uint32(2 * ltcLagSampleRate), uint16(2), uint16(16),
		[]byte("data"), size, samples,
	} {
		if err := binary.Write(&out, binary.LittleEndian, field); err != nil {
			t.Fatalf("encode WAV: %v", err)
		}
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatalf("write WAV: %v", err)
	}
}

func startConstant(t *testing.T, ctx context.Context, e *Engine, handle agentaudio.EngineHandle, level int16) {
	t.Helper()
	wav := filepath.Join(t.TempDir(), "level.wav")
	writeConstantWAV(t, wav, level)
	if _, err := e.Load(ctx, handle, mediaRef(wav), constantWAVLength); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := e.Start(ctx, handle, 0); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
}

// gainRange returns the lowest and highest gain captured since frame from.
func gainRange(capture *ltcLagCapture, from int) (low, high float64) {
	mix, _ := capture.snapshot()
	low, high = math.Inf(1), math.Inf(-1)
	for _, v := range mix[from:] {
		g := float64(v) / constantLevel
		low, high = min(low, g), max(high, g)
	}
	return low, high
}

// requireHeard fails unless handle is steadily heard at want and the engine
// reports the same gain, once sound mixed before the change has played.
func requireHeard(t *testing.T, ctx context.Context, e *Engine, capture *ltcLagCapture, handle agentaudio.EngineHandle, want float64) {
	t.Helper()
	time.Sleep(500 * time.Millisecond)
	from := capture.framesCaptured()
	time.Sleep(200 * time.Millisecond)
	low, high := gainRange(capture, from)
	obs, err := e.Observe(ctx, handle)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if math.Abs(low-want) > gainTolerance || math.Abs(high-want) > gainTolerance || math.Abs(float64(obs.Gain)-want) > gainTolerance {
		t.Fatalf("heard gain %.3f to %.3f and reported %.3f, want %.3f", low, high, float64(obs.Gain), want)
	}
}

func linearFade(target pkgaudio.Gain, over time.Duration) pkgaudio.Fade {
	return pkgaudio.Fade{Duration: over, TargetGain: target, Curve: pkgaudio.FadeCurveLinear}
}

// TestAGainSetAfterAFadeIsHeard proves every gain set after or during a fade
// is heard at that gain, and that the output never leaves the range between
// the gains it moves through.
func TestAGainSetAfterAFadeIsHeard(t *testing.T) {
	type step struct {
		fade   bool
		target pkgaudio.Gain
		cut    bool // the next step comes while this fade is still running
	}
	fade := func(target pkgaudio.Gain) step { return step{fade: true, target: target} }
	set := func(target pkgaudio.Gain) step { return step{target: target} }
	cut := func(target pkgaudio.Gain) step { return step{fade: true, target: target, cut: true} }
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"fade to 0.25 then set 0", []step{fade(0.25), set(0)}},
		{"fade to 0.25 then set 0.5", []step{fade(0.25), set(0.5)}},
		{"fade to 0.25 then set 1", []step{fade(0.25), set(1)}},
		{"fade to 0 then set 0.5", []step{fade(0), set(0.5)}},
		{"set during a fade", []step{cut(0), set(0.5)}},
		{"fade after a set", []step{fade(0.25), set(0.5), fade(0.1)}},
		{"set after a second fade", []step{fade(0.25), set(0.5), fade(0.1), set(0.75)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, capture := newLTCLagEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
			defer cancel()
			startConstant(t, ctx, e, "track", constantLevel)
			current := 1.0
			for i, s := range tc.steps {
				from := capture.framesCaptured()
				target := float64(s.target)
				if s.fade {
					over := 200 * time.Millisecond
					if s.cut {
						over = 2 * time.Second
					}
					if _, err := e.Fade(ctx, "track", linearFade(s.target, over)); err != nil {
						t.Fatalf("step %d: Fade: %v", i, err)
					}
				} else if _, err := e.SetGain(ctx, "track", s.target); err != nil {
					t.Fatalf("step %d: SetGain: %v", i, err)
				}
				if s.cut {
					time.Sleep(600 * time.Millisecond)
					continue
				}
				if s.fade {
					time.Sleep(200 * time.Millisecond)
				}
				requireHeard(t, ctx, e, capture, "track", target)
				low, high := gainRange(capture, from)
				if low < min(current, target)-gainTolerance || high > max(current, target)+gainTolerance {
					t.Fatalf("step %d: output moved between %.3f and %.3f going from gain %.2f to %.2f", i, low, high, current, target)
				}
				current = target
			}
		})
	}
}

// TestAnUntouchedTrackIsUnchangedByAnotherGain proves fading and setting one
// sound leaves another at exactly its own level: the changed one is silent,
// so any difference at the output is a tick, gap or level change.
func TestAnUntouchedTrackIsUnchangedByAnotherGain(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	startConstant(t, ctx, e, "show", constantLevel)
	startConstant(t, ctx, e, "other", 0)

	from := capture.framesCaptured()
	for _, gain := range []pkgaudio.Gain{0, 0.5, 1} {
		if _, err := e.Fade(ctx, "other", linearFade(0.25, 100*time.Millisecond)); err != nil {
			t.Fatalf("Fade: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
		if _, err := e.SetGain(ctx, "other", gain); err != nil {
			t.Fatalf("SetGain: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	low, high := gainRange(capture, from)
	const rounding = 3.0 / constantLevel
	if low < 1-rounding || high > 1+rounding {
		t.Fatalf("the untouched track moved between gain %.5f and %.5f, want it steady at 1", low, high)
	}
}

// TestALevelChangeAroundADuckIsHeard drives a duck through a real Manager
// and proves mute and level changes made during and after it are heard.
func TestALevelChangeAroundADuckIsHeard(t *testing.T) {
	e, capture := newLTCLagEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), engineOpTimeout)
	defer cancel()
	dir := t.TempDir()
	e.cfg.Resolve = resolveFromAssetDir(dir)
	m := agentaudio.NewManager(e, agentaudio.NewFileSessionStore(dir), dir, agentaudio.RealDecoder{}, time.Now, nil)
	start := func(id pkgaudio.SessionID, level int16, role pkgaudio.SourceRole, policy pkgaudio.MixPolicy) {
		t.Helper()
		name := string(id) + ".wav"
		writeConstantWAV(t, filepath.Join(dir, name), level)
		media := pkgaudio.MediaRef{AssetID: string(id), ContentHash: contentHashOf(t, filepath.Join(dir, name)), RuntimeFilename: name}
		if r := m.Apply(ctx, id, pkgaudio.InvocationID(id+"-apply"), 1, pkgaudio.ApplyRequest{
			SourceRole: pkgaudio.SetField(role), Media: pkgaudio.SetField(media), MixPolicy: pkgaudio.SetField(policy),
		}); r.Outcome == pkgaudio.OutcomeRefused {
			t.Fatalf("apply %s: %+v", id, r)
		}
		if r := m.Start(ctx, id, pkgaudio.InvocationID(id+"-start"), 2); r.Outcome != pkgaudio.OutcomeStarted {
			t.Fatalf("start %s: %+v", id, r)
		}
	}
	start("track", constantLevel, pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	handles, err := e.LiveHandles(ctx)
	if err != nil || len(handles) != 1 {
		t.Fatalf("live handles = %v, %v, want the track's", handles, err)
	}
	track := handles[0]
	settings := m.SettingsSnapshot()
	duck := float64(settings.DuckTargetGain)
	heard := func(want float64) {
		t.Helper()
		time.Sleep(time.Duration(max(settings.DuckFadeDurationMs, settings.DuckRestoreFadeDurationMs)) * time.Millisecond)
		requireHeard(t, ctx, e, capture, track, want)
	}
	gain := func(r pkgaudio.OutcomeResult) {
		t.Helper()
		if r.Outcome != pkgaudio.OutcomeGain {
			t.Fatalf("gain change: %+v", r)
		}
	}

	start("talk", 0, pkgaudio.SourceRoleAnnouncement, pkgaudio.MixPolicyDuck)
	heard(duck)
	gain(m.Mute(ctx, "track", "mute", 3))
	heard(0)
	gain(m.Unmute(ctx, "track", "unmute", 4))
	heard(duck)
	gain(m.GainSet(ctx, "track", "set-ducked", 5, 0.8))
	heard(duck)
	gain(m.GainFade(ctx, "track", "fade-ducked", 6, pkgaudio.FadeCurveLinear, 100*time.Millisecond, 0.1))
	heard(0.1)
	gain(m.GainSet(ctx, "track", "set-again", 7, 0.8))
	heard(duck)
	if r := m.Stop(ctx, "talk", "talk-stop", 3); r.Outcome != pkgaudio.OutcomeStopped {
		t.Fatalf("stop talk: %+v", r)
	}
	heard(0.8)
	gain(m.GainSet(ctx, "track", "set-after", 8, 0.5))
	heard(0.5)
	gain(m.GainFade(ctx, "track", "fade-after", 9, pkgaudio.FadeCurveLinear, 100*time.Millisecond, 0.3))
	heard(0.3)
}
