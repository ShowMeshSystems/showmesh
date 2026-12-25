package agent

import (
	"context"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/agent/receipt"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
)

// newFallbackAudioNode is a fallback node whose one cue plays song.wav.
func newFallbackAudioNode(t *testing.T) (*cutoffTestPlugin, *audio.Manager, time.Time) {
	t.Helper()
	at := time.Date(2026, 10, 5, 8, 0, 0, 0, time.UTC)
	p := newCutoffTestPlugin(t, at)
	resetTriggerRegistry(t)
	dir := p.node.dir
	hash := writeAssetFixture(t, dir, "song.wav", []byte("pretend this is a song"))
	store := heldcatalog.NewFileStore(dir)
	held, ok, err := store.Load()
	if err != nil || !ok {
		t.Fatalf("load held catalog: %v, %v", ok, err)
	}
	held.Entries = []cuecatalog.Entry{{
		CueID: p.program.Entries[0].CueID, CueRevision: p.program.Entries[0].CueRevision,
		Outputs: cuecatalog.Outputs{Audio: &cuecatalog.AudioOutput{Asset: "song", Filename: "song.wav", AssetHashes: []string{hash}}},
	}}
	if err := store.Save(held); err != nil {
		t.Fatal(err)
	}
	mgr, _ := newTestAudioManager(t, dir, &fakeClock{t: at})
	op := &cueActivationOperation{assetDir: dir, catalogStore: store, nodeID: p.node.nodeID, audioMgr: mgr}
	p.node.ingress.setActivate(op.activate)
	return p, mgr, at
}

func fallbackSongState(t *testing.T, mgr *audio.Manager) pkgaudio.State {
	t.Helper()
	for _, snap := range mgr.Snapshot(context.Background()) {
		if snap.ID == cueActivationAudioSessionID {
			return snap.State
		}
	}
	return ""
}

func TestNodeSilenceBeatsAFallbackCueStartStillLoading(t *testing.T) {
	p, mgr, at := newFallbackAudioNode(t)
	file := holdFile(t, p.node.dir, "song.wav")
	body := p.request()
	answered := make(chan fallbackResponseForTest, 1)
	go func() {
		_, resp := p.node.postActivation(body)
		answered <- resp
	}()
	file.waitChecking(t)
	mgr.SilenceAll(receipt.With(context.Background(), at.Add(time.Second)))
	file.release(t)
	if resp := <-answered; resp.Accepted {
		t.Fatalf("the stopped fallback start answered %+v, want it not accepted", resp)
	}
	if got := fallbackSongState(t, mgr); got == pkgaudio.StatePlaying {
		t.Fatalf("the song is %q after the stop, want it silent", got)
	}
}

func TestFallbackCueStartReceivedAfterNodeSilencePlays(t *testing.T) {
	p, mgr, at := newFallbackAudioNode(t)
	mgr.SilenceAll(receipt.With(context.Background(), at.Add(time.Second)))
	p.node.setNow(at.Add(2 * time.Second))
	if _, resp := p.node.postActivation(p.request()); !resp.Accepted {
		t.Fatalf("the fallback start answered %+v, want accepted", resp)
	}
	if got := fallbackSongState(t, mgr); got != pkgaudio.StatePlaying {
		t.Fatalf("the song is %q, want playing", got)
	}
}
