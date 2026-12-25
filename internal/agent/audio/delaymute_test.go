package audio

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/receipt"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

const (
	delayBed   = pkgaudio.SessionID("bed")
	delayAlert = pkgaudio.SessionID("alert")
)

// hardMuteEngine records the handles an engine mute has silenced for good.
type hardMuteEngine struct {
	*FakeEngine
	mu    sync.Mutex
	muted map[EngineHandle]bool
}

func (e *hardMuteEngine) Mute(ctx context.Context, handle EngineHandle) error {
	e.mu.Lock()
	e.muted[handle] = true
	e.mu.Unlock()
	return e.FakeEngine.Mute(ctx, handle)
}

func (e *hardMuteEngine) isMuted(handle EngineHandle) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.muted[handle]
}

// delayMuteNode has a two item bed and an alert playing. Its receipts are
// before, at and after the weather delay.
type delayMuteNode struct {
	m                       *Manager
	engine                  *hardMuteEngine
	clock                   *clock
	dir                     string
	earlier, delayed, later context.Context
}

func newDelayMuteNode(t *testing.T) *delayMuteNode {
	t.Helper()
	c := newClock(time.Now())
	dir := t.TempDir()
	at := func(ms int) context.Context {
		return receipt.With(context.Background(), c.now().Add(time.Duration(ms)*time.Millisecond))
	}
	n := &delayMuteNode{
		engine: &hardMuteEngine{FakeEngine: NewFakeEngine(c.now)}, clock: c, dir: dir,
		earlier: at(1), delayed: at(2), later: at(3),
	}
	n.engine.muted = map[EngineHandle]bool{}
	n.m = n.newManager()
	n.m.Apply(n.earlier, delayBed, "apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(twoItemPlaylist(t, dir))})
	n.m.Start(n.earlier, delayBed, "start", 2)
	alert := writeTestAsset(t, dir, "alert.wav", "asset-alert", []byte("alert"))
	startPlaying(t, n.m, n.earlier, delayAlert, alert, pkgaudio.SourceRoleAnnouncement, pkgaudio.MixPolicyMix)
	n.wantAudible(t, delayBed, true)
	return n
}

func (n *delayMuteNode) newManager() *Manager {
	return NewManager(n.engine, NewFileSessionStore(n.dir), n.dir, staticDecoder{duration: 2 * time.Second}, n.clock.now, nil)
}

// mute is a weather delay up to the point where nothing has been stopped yet.
func (n *delayMuteNode) mute(t *testing.T) {
	t.Helper()
	n.m.RefuseEarlierStartsExcept(n.delayed, delayAlert)
	if unmuted := n.m.ZeroGainExcept(n.delayed, delayAlert, 10*time.Second); len(unmuted) != 0 {
		t.Fatalf("unmuted = %v, want none", unmuted)
	}
	n.wantAudible(t, delayBed, false)
}

func (n *delayMuteNode) nextItem(t *testing.T) {
	t.Helper()
	n.clock.advance(3 * time.Second)
	n.m.watchTick(context.Background())
	s, _ := n.m.get(delayBed)
	if s.currentItemID != "item-b" {
		t.Fatalf("the bed is on %q, want item-b", s.currentItemID)
	}
}

func (n *delayMuteNode) wantAudible(t *testing.T, id pkgaudio.SessionID, want bool) {
	t.Helper()
	s, ok := n.m.get(id)
	if !ok || !s.handleLoaded || s.state != pkgaudio.StatePlaying {
		t.Fatalf("session %s is not playing", id)
	}
	obs, err := n.m.engine.Observe(context.Background(), s.handle)
	if err != nil {
		t.Fatal(err)
	}
	if got := obs.Gain > 0 && !n.engine.isMuted(s.handle); got != want {
		t.Fatalf("session %s audible = %v (gain %v, engine mute %v), want %v", id, got, obs.Gain, n.engine.isMuted(s.handle), want)
	}
}

func TestDelayMuteCoversEveryHandleTheSessionLoads(t *testing.T) {
	t.Run("natural next item", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		n.nextItem(t)
		n.wantAudible(t, delayBed, false)
	})
	t.Run("commanded next item", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		if out := n.m.Advance(n.later, delayBed, "advance", 3); out.Outcome == pkgaudio.OutcomeRefused {
			t.Fatalf("advance: %+v", out)
		}
		n.wantAudible(t, delayBed, false)
	})
	t.Run("staged next item at its scheduled boundary", func(t *testing.T) {
		n := newDelayMuteNode(t)
		s, _ := n.m.get(delayBed)
		s.schedule = &itemSchedule{itemStartAt: n.clock.now(), boundaryKnown: true, boundaryAt: n.clock.now().Add(2 * time.Second)}
		n.m.maybeStageNextItemLocked(context.Background(), s)
		n.mute(t)
		n.m.scheduledAdvanceLocked(context.Background(), s, n.clock.advance(2*time.Second))
		if s.currentItemID != "item-b" {
			t.Fatalf("the bed is on %q, want item-b", s.currentItemID)
		}
		if obs, err := n.engine.Observe(context.Background(), s.handle); err != nil || obs.Gain != 0 {
			t.Fatalf("the staged item plays at gain %v (%v), want 0", obs.Gain, err)
		}
	})
	t.Run("item already loading when the delay starts", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.engine.LoadHook = func(EngineHandle) { n.m.ZeroGainExcept(n.delayed, delayAlert, time.Millisecond) }
		s, _ := n.m.get(delayBed)
		s.mu.Lock()
		s.advanceLocked(context.Background(), false, n.clock.now())
		obs, err := n.engine.Observe(context.Background(), s.handle)
		s.mu.Unlock()
		if err != nil || obs.State != pkgaudio.StatePlaying || obs.Gain != 0 {
			t.Fatalf("the next item is %q at gain %v (%v), want playing at 0", obs.State, obs.Gain, err)
		}
	})
	t.Run("the alert is never muted", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		n.wantAudible(t, delayAlert, true)
	})
}

func TestDelayMuteEnds(t *testing.T) {
	restart := func(t *testing.T, n *delayMuteNode, ctx context.Context) {
		t.Helper()
		if out := n.m.Start(ctx, delayBed, "restart", 3); out.Outcome == pkgaudio.OutcomeRefused {
			t.Fatalf("start: %+v", out)
		}
		n.wantAudible(t, delayBed, true)
	}
	t.Run("when the delay stops the session", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		n.m.SilenceAllExcept(n.delayed, delayAlert)
		if s, _ := n.m.get(delayBed); s.state != pkgaudio.StateStopped || s.delayMuted.Load() {
			t.Fatalf("the bed is %q, muted %v, want stopped and not muted", s.state, s.delayMuted.Load())
		}
		restart(t, n, n.later)
	})
	t.Run("when a node silence stops the session", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		n.m.SilenceAll(n.delayed)
		for _, id := range []pkgaudio.SessionID{delayBed, delayAlert} {
			if s, _ := n.m.get(id); s.state != pkgaudio.StateStopped {
				t.Fatalf("session %s is %q after the silence, want stopped", id, s.state)
			}
		}
		restart(t, n, n.later)
	})
	t.Run("when the delay ends", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		n.m.EndDelayMute()
		restart(t, n, n.later)
		n.nextItem(t)
		n.wantAudible(t, delayBed, true)
	})
	t.Run("when a newer start arrives first", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		restart(t, n, n.later)
		n.nextItem(t)
		n.wantAudible(t, delayBed, true)
	})
	t.Run("not for a start received before the delay", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		if out := n.m.Start(n.earlier, delayBed, "old", 3); out.Outcome != pkgaudio.OutcomeRefused {
			t.Fatalf("start: %+v, want refused", out)
		}
		n.nextItem(t)
		n.wantAudible(t, delayBed, false)
	})
	t.Run("on resume, only when it is newer than the delay", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.m.Pause(n.earlier, delayBed, "pause", 3)
		n.m.RefuseEarlierStartsExcept(n.delayed, delayAlert)
		n.m.ZeroGainExcept(n.delayed, delayAlert, 10*time.Second)
		n.m.Resume(n.earlier, delayBed, "old-resume", 4, nil)
		n.wantAudible(t, delayBed, false)
		n.m.Pause(n.later, delayBed, "pause-again", 5)
		n.m.Resume(n.later, delayBed, "new-resume", 6, nil)
		n.wantAudible(t, delayBed, true)
	})
	t.Run("when a cue staged before the delay is started after it", func(t *testing.T) {
		const staging, show = pkgaudio.SessionID("staging"), pkgaudio.SessionID("show")
		n := newDelayMuteNode(t)
		song := pkgaudio.ApplyRequest{Media: pkgaudio.SetField(writeTestAsset(t, n.dir, "song.wav", "asset-song", []byte("song")))}
		n.m.Apply(n.earlier, staging, "stage", 1, song)
		n.m.Prepare(n.earlier, staging, "stage-prepare", 2)
		n.mute(t)
		n.m.EndDelayMute()
		n.m.Apply(n.later, show, "show-apply", 1, song)
		if out := n.m.Promote(n.later, staging, show, "promote", 2); out.Outcome == pkgaudio.OutcomeRefused {
			t.Fatalf("promote: %+v", out)
		}
		n.wantAudible(t, show, true)
	})
	t.Run("when the agent restarts", func(t *testing.T) {
		n := newDelayMuteNode(t)
		n.mute(t)
		n.nextItem(t)
		n.wantAudible(t, delayBed, false)
		n.m = n.newManager()
		if err := n.m.RestoreAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		n.wantAudible(t, delayBed, true)
	})
}
