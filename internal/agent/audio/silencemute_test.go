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
	muted := map[EngineHandle]bool{}
	for _, call := range engine.recorded() {
		if call.op == "stop" {
			break
		}
		muted[call.handle] = true
	}
	if len(muted) != 3 {
		t.Fatalf("%d sessions were muted before the first stop, want 3: %v", len(muted), engine.recorded())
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
