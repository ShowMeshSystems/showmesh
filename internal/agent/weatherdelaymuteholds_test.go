package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

const (
	muteHoldsBed    = pkgaudio.SessionID("bed")
	muteHoldsLoader = pkgaudio.SessionID("loading-cue")
)

// muteHoldsNode has a two item bed playing and a cue holding its session's
// lock inside an engine load until release is closed.
type muteHoldsNode struct {
	mgr     *audio.Manager
	engine  *weatherDelayRecordingEngine
	ops     *weatherDelayOperations
	clock   *fakeClock
	loads   chan audio.EngineHandle
	release chan struct{}
	idle    func()
}

func newMuteHoldsNode(t *testing.T) *muteHoldsNode {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	clock := &fakeClock{t: time.Date(2026, 9, 19, 20, 0, 0, 0, time.UTC)}
	mgr, engine := newWeatherDelayTestManagerWithDecoder(t, dir, clock, weatherDelayDurationDecoder{})
	n := &muteHoldsNode{
		mgr: mgr, engine: engine, clock: clock,
		ops:   &weatherDelayOperations{holder: newAlertHolder(t, dir), audioMgr: mgr, assetDir: dir},
		loads: make(chan audio.EngineHandle, 16), release: make(chan struct{}),
	}
	loading := make(chan struct{})
	engine.LoadHook = func(handle audio.EngineHandle) {
		if strings.HasPrefix(string(handle), string(muteHoldsLoader)+"/") {
			close(loading)
			<-n.release
			return
		}
		n.loads <- handle
	}

	song := writeTestAudioAsset(t, dir, "song.wav", "song", []byte("song"))
	next := writeTestAudioAsset(t, dir, "next.wav", "next", []byte("next"))
	playlist := pkgaudio.PlaylistRef{
		OwnerKind: "background", OwnerID: "bed", OwnerRevision: 1,
		Repeat: pkgaudio.RepeatNone, Resume: pkgaudio.ResumePolicyRestart, RequestedTransition: pkgaudio.ItemTransitionSequential,
		Items: []pkgaudio.PlaylistItem{{ItemID: "first", Index: 0, Media: song}, {ItemID: "second", Index: 1, Media: next}},
	}
	mgr.Apply(ctx, muteHoldsBed, "bed-apply", 1, pkgaudio.ApplyRequest{
		SourceRole: pkgaudio.SetField(pkgaudio.SourceRoleBackground), Playlist: pkgaudio.SetField(playlist),
	})
	if out := mgr.Start(ctx, muteHoldsBed, "bed-start", 2); out.Outcome != pkgaudio.OutcomeStarted {
		t.Fatalf("start the bed: %+v", out)
	}
	<-n.loads
	mgr.Apply(ctx, muteHoldsLoader, "cue-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(song)})
	prepared := make(chan struct{})
	go func() {
		defer close(prepared)
		mgr.Prepare(ctx, muteHoldsLoader, "cue-prepare", 2)
	}()
	waitDone(t, loading, "the cue's load")
	n.idle = func() { <-prepared }
	return n
}

// finish lets the cue load end and waits for the delay to stop everything.
func (n *muteHoldsNode) finish(t *testing.T, sequence, tick <-chan struct{}) {
	t.Helper()
	close(n.release)
	n.idle()
	waitDone(t, sequence, "the delay's start sequence")
	waitDone(t, tick, "the watcher tick")
	weatherDelayBackground.Wait()
}

// The watcher visits sessions in no fixed order, and one that reaches the
// loading cue first waits there, so the node is rebuilt until the bed is first.
func TestWeatherDelayMuteHoldsWhenAMutedPlaylistMovesToItsNextItem(t *testing.T) {
	for attempt := 0; attempt < 30; attempt++ {
		n := newMuteHoldsNode(t)
		sequence := make(chan struct{})
		go func() {
			defer close(sequence)
			n.ops.doStart(context.Background(), weatherdelay.KindDelay, n.clock.now())
		}()
		alert := <-n.loads
		if !strings.HasPrefix(string(alert), string(weatherDelayAlertSessionID)) {
			t.Fatalf("loaded %q, want the alert", alert)
		}
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			if obs, err := n.engine.Observe(context.Background(), alert); err == nil && obs.State == pkgaudio.StatePlaying {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the alert did not start while the cue was loading")
			}
		}

		if obs, err := n.engine.Observe(context.Background(), alert); err != nil || obs.Gain != 1 {
			t.Errorf("the alert plays at gain %v (%v), want 1", obs.Gain, err)
		}

		n.clock.advance(weatherDelayTestItemDuration + time.Second)
		tick := make(chan struct{})
		ticks := make(chan time.Time, 1)
		ticks <- n.clock.now()
		close(ticks)
		go func() {
			defer close(tick)
			n.mgr.RunWatcher(context.Background(), ticks)
		}()

		second, ok := n.waitForBedLoad()
		if !ok {
			n.finish(t, sequence, tick)
			continue
		}
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			obs, err := n.engine.Observe(context.Background(), second)
			if err == nil && obs.State == pkgaudio.StatePlaying {
				if obs.Gain != 0 {
					t.Errorf("the bed's second item plays over the weather alert at gain %v, want 0", obs.Gain)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the bed's second item never started")
			}
		}
		n.finish(t, sequence, tick)
		return
	}
	t.Fatal("the watcher never reached the bed before the loading cue")
}

// waitForBedLoad reports the bed's next load, or false when the watcher is
// waiting on the loading cue instead.
func (n *muteHoldsNode) waitForBedLoad() (audio.EngineHandle, bool) {
	timeout := time.After(500 * time.Millisecond)
	for {
		select {
		case handle := <-n.loads:
			if strings.HasPrefix(string(handle), string(muteHoldsBed)+"/") {
				return handle, true
			}
		case <-timeout:
			return "", false
		}
	}
}

// Resuming the show ends the mute even before the delay has stopped the bed.
func TestResumingTheShowEndsTheWeatherDelayMute(t *testing.T) {
	n := newMuteHoldsNode(t)
	close(n.release)
	n.idle()
	ctx := context.Background()
	n.mgr.ZeroGainExcept(ctx, weatherDelayAlertSessionID, 10*time.Second)
	n.ops.doResume(ctx)

	n.clock.advance(weatherDelayTestItemDuration + time.Second)
	ticks := make(chan time.Time, 1)
	ticks <- n.clock.now()
	close(ticks)
	n.mgr.RunWatcher(ctx, ticks)
	second, ok := n.waitForBedLoad()
	if !ok {
		t.Fatal("the bed did not move to its second item")
	}
	if obs, err := n.engine.Observe(ctx, second); err != nil || obs.Gain == 0 {
		t.Fatalf("the bed's item after the delay plays at gain %v (%v), want it audible", obs.Gain, err)
	}
}
