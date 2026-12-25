package audio

import (
	"context"
	"sync"
	"testing"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// orderEngine records the order gains and stops reach the engine.
type orderEngine struct {
	*FakeEngine
	mu    sync.Mutex
	calls []orderedCall
}

type orderedCall struct {
	op     string
	handle EngineHandle
}

func (e *orderEngine) note(op string, handle EngineHandle) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, orderedCall{op, handle})
}

func (e *orderEngine) recorded() []orderedCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]orderedCall(nil), e.calls...)
}

func (e *orderEngine) SetGain(ctx context.Context, handle EngineHandle, gain pkgaudio.Gain) (EngineObservation, error) {
	if gain == mutedGain {
		e.note("mute", handle)
	}
	return e.FakeEngine.SetGain(ctx, handle, gain)
}

func (e *orderEngine) Mute(ctx context.Context, handle EngineHandle) error {
	e.note("mute pads", handle)
	return e.FakeEngine.Mute(ctx, handle)
}

func (e *orderEngine) Stop(ctx context.Context, handle EngineHandle) (EngineObservation, error) {
	e.note("stop", handle)
	return e.FakeEngine.Stop(ctx, handle)
}

func newOrderedManager(t *testing.T, ids ...pkgaudio.SessionID) (*Manager, *orderEngine) {
	t.Helper()
	c := newClock(time.Now())
	dir := t.TempDir()
	engine := &orderEngine{FakeEngine: NewFakeEngine(c.now)}
	m := NewManager(engine, NewFileSessionStore(dir), dir, staticDecoder{duration: 2 * time.Second}, c.now, nil)
	for _, id := range ids {
		ref := writeTestAsset(t, m.assetDir, string(id)+".wav", "asset-"+string(id), []byte(id))
		startPlaying(t, m, context.Background(), id, ref, pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	}
	return m, engine
}

func handleOf(t *testing.T, m *Manager, id pkgaudio.SessionID) EngineHandle {
	t.Helper()
	s := restoredSession(t, m, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handle
}

// TestSilenceAllMutesEverySessionBeforeStoppingAny proves no session is
// heard while an earlier one takes its time to stop.
func TestSilenceAllMutesEverySessionBeforeStoppingAny(t *testing.T) {
	m, engine := newOrderedManager(t, "one", "two", "three")
	m.SilenceAll(context.Background())
	before := map[orderedCall]bool{}
	for _, call := range engine.recorded() {
		if call.op == "stop" {
			break
		}
		before[call] = true
	}
	if len(before) != 6 {
		t.Fatalf("calls before the first stop = %v, want a mute and a pad mute for each of 3 sessions: %v", before, engine.recorded())
	}
}

// TestSilenceAllStopsABusySessionLast proves a session held by another
// operation never delays stopping the rest, and is itself still stopped.
func TestSilenceAllStopsABusySessionLast(t *testing.T) {
	m, engine := newOrderedManager(t, "busy", "one", "two")
	busyHandle := handleOf(t, m, "busy")
	busy := restoredSession(t, m, "busy")
	busy.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.SilenceAll(context.Background())
	}()

	stops := func() (out []EngineHandle) {
		for _, call := range engine.recorded() {
			if call.op == "stop" {
				out = append(out, call.handle)
			}
		}
		return out
	}
	for deadline := time.Now().Add(5 * time.Second); len(stops()) < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			busy.mu.Unlock()
			t.Fatalf("%d sessions were stopped while one was busy, want the other 2", len(stops()))
		}
	}
	busy.mu.Unlock()
	<-done
	got := stops()
	if len(got) != 3 || got[2] != busyHandle {
		t.Fatalf("stop order = %v, want three with the busy session %q last", got, busyHandle)
	}
}

// TestATrackRestartedDuringAStopIsNotHeldDown proves a track started again
// right after its own stop plays at its own level, while the stop is still
// held up by another session and has not finished.
func TestATrackRestartedDuringAStopIsNotHeldDown(t *testing.T) {
	m, _ := newOrderedManager(t, "track", "busy")
	ctx := context.Background()
	ref := writeTestAsset(t, m.assetDir, "talk.wav", "asset-talk", []byte("talk"))
	startPlaying(t, m, ctx, "talk", ref, pkgaudio.SourceRoleAnnouncement, pkgaudio.MixPolicyDuck)
	track, busy := restoredSession(t, m, "track"), restoredSession(t, m, "busy")
	track.mu.Lock()
	ducked := len(track.duckedByAll)
	track.mu.Unlock()
	if ducked != 1 {
		t.Fatalf("the track is ducked by %d sessions, want 1", ducked)
	}

	busy.mu.Lock()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		m.SilenceAll(ctx)
	}()
	waitFor := func(what string, met func() bool) {
		for deadline := time.Now().Add(5 * time.Second); !met(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				busy.mu.Unlock()
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	trackIs := func(state pkgaudio.State) func() bool {
		return func() bool {
			track.mu.Lock()
			defer track.mu.Unlock()
			return track.state == state
		}
	}
	waitFor("the track to stop", trackIs(pkgaudio.StateStopped))
	restarted := make(chan struct{})
	go func() {
		defer close(restarted)
		m.Start(ctx, "track", "track-restart", 3)
	}()
	waitFor("the track to restart", trackIs(pkgaudio.StatePlaying))

	track.mu.Lock()
	handle, held := track.handle, len(track.duckedByAll)
	track.mu.Unlock()
	obs, err := m.engine.Observe(ctx, handle)
	busy.mu.Unlock()
	<-stopped
	<-restarted
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if held != 0 || !gainsEqual(obs.Gain, 1) {
		t.Fatalf("the restarted track is at gain %v and ducked by %d sessions, want full level and none", obs.Gain, held)
	}
}
