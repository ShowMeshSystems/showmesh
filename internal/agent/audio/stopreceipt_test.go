package audio

import (
	"context"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/receipt"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// stopRace is a Manager with received times before, at and after a silence.
type stopRace struct {
	m                        *Manager
	engine                   *FakeEngine
	dir                      string
	earlier, silenced, later context.Context
}

func newStopRace(t *testing.T) *stopRace {
	t.Helper()
	c := newClock(time.Now())
	dir := t.TempDir()
	engine := NewFakeEngine(c.now)
	at := func(ms int) context.Context {
		return receipt.With(context.Background(), c.now().Add(time.Duration(ms)*time.Millisecond))
	}
	return &stopRace{
		m:      NewManager(engine, NewFileSessionStore(dir), dir, staticDecoder{duration: time.Minute}, c.now, nil),
		engine: engine, dir: dir, earlier: at(1), silenced: at(2), later: at(3),
	}
}

func (r *stopRace) wantState(t *testing.T, id pkgaudio.SessionID, want pkgaudio.State) {
	t.Helper()
	for _, snap := range r.m.Snapshot(context.Background()) {
		if snap.ID == id {
			if snap.State != want {
				t.Fatalf("session %s is %q, want %q", id, snap.State, want)
			}
			return
		}
	}
	t.Fatalf("session %s does not exist", id)
}

func wantStopped(t *testing.T, got pkgaudio.OutcomeResult) {
	t.Helper()
	if got.Outcome != pkgaudio.OutcomeRefused || got.Reason != receipt.StoppedReason {
		t.Fatalf("outcome = %+v, want refused because the show was stopped", got)
	}
}

func TestStoppedStartLeavesANewerStartOnItsSessionPlaying(t *testing.T) {
	const id, staging = pkgaudio.SessionID("show"), pkgaudio.SessionID("staging")
	r := newStopRace(t)
	song := pkgaudio.ApplyRequest{Media: pkgaudio.SetField(writeTestAsset(t, r.dir, "b.wav", "asset-b", []byte("bbb")))}
	r.m.SilenceAll(r.silenced)
	r.m.Apply(r.later, id, "apply-b", 1, song)
	r.m.Start(r.later, id, "start-b", 2)
	r.wantState(t, id, pkgaudio.StatePlaying)

	wantStopped(t, r.m.Start(r.earlier, id, "start-a", 3))
	r.wantState(t, id, pkgaudio.StatePlaying)

	r.m.Apply(r.later, staging, "stage", 1, song)
	r.m.Prepare(r.later, staging, "stage-prepare", 2)
	wantStopped(t, r.m.Promote(r.earlier, staging, id, "promote-a", 4))
	r.wantState(t, id, pkgaudio.StatePlaying)
	live, err := r.engine.LiveHandles(context.Background())
	if err != nil || len(live) != 1 {
		t.Fatalf("live handles = %v, %v, want only the newer start's", live, err)
	}
}

func TestStoppedAdvanceDoesNotStartTheNextItem(t *testing.T) {
	const id = pkgaudio.SessionID("night")
	for _, duringLoad := range []bool{false, true} {
		r := newStopRace(t)
		r.m.Apply(r.earlier, id, "apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(twoItemPlaylist(t, r.dir))})
		r.m.Start(r.earlier, id, "start", 2)
		if duringLoad {
			r.engine.LoadHook = func(EngineHandle) { r.m.noteSilenceReceived(r.silenced) }
		} else {
			r.m.SilenceAll(r.silenced)
		}
		wantStopped(t, r.m.Advance(r.earlier, id, "advance", 3))
		r.wantState(t, id, pkgaudio.StateStopped)
		if live, _ := r.engine.LiveHandles(context.Background()); len(live) != 0 {
			t.Fatalf("duringLoad=%v: live handles = %v, want none", duringLoad, live)
		}
	}
}

func TestAdvanceReceivedAfterTheStopIsNotBlocked(t *testing.T) {
	const id = pkgaudio.SessionID("night")
	r := newStopRace(t)
	r.m.SilenceAll(r.silenced)
	r.m.Apply(r.later, id, "apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(twoItemPlaylist(t, r.dir))})
	r.m.Start(r.later, id, "start", 2)
	if got := r.m.Advance(r.later, id, "advance", 3); got.Reason == receipt.StoppedReason {
		t.Fatalf("advance = %+v, want it not blocked", got)
	}
	r.wantState(t, id, pkgaudio.StatePlaying)
}

func TestSilenceAllExceptRefusesEarlierStartsButNotTheExcludedSession(t *testing.T) {
	const alert, bed = pkgaudio.SessionID("alert"), pkgaudio.SessionID("bed")
	r := newStopRace(t)
	song := pkgaudio.ApplyRequest{Media: pkgaudio.SetField(writeTestAsset(t, r.dir, "b.wav", "asset-b", []byte("bbb")))}
	r.m.Apply(r.earlier, alert, "apply-alert", 1, song)
	r.m.Apply(r.earlier, bed, "apply-bed", 1, song)
	r.m.SilenceAllExcept(r.silenced, alert)

	got := r.m.Start(r.earlier, bed, "start-bed", 2)
	if got.Outcome != pkgaudio.OutcomeRefused || got.Reason != receipt.WeatherDelayReason {
		t.Fatalf("outcome = %+v, want refused because a weather delay started", got)
	}
	r.m.Start(r.earlier, alert, "start-alert", 2)
	r.wantState(t, alert, pkgaudio.StatePlaying)
	r.m.Start(r.later, bed, "start-bed-later", 3)
	r.wantState(t, bed, pkgaudio.StatePlaying)

	r.m.SilenceAll(r.later)
	wantStopped(t, r.m.Start(r.silenced, alert, "start-alert-again", 4))
}
