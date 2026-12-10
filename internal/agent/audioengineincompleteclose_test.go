package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/internal/agent/audio/gstengine"
)

// incompleteCloseEngine stands in for a gstengine whose Close timed out
// with its pipeline still holding the output.
type incompleteCloseEngine struct {
	*audio.FakeEngine
}

func (incompleteCloseEngine) Available() (bool, string) { return true, "" }

func (incompleteCloseEngine) Close() error {
	return errors.New("teardown did not complete")
}

// TestRebuildAfterAnIncompleteCloseDoesNotBuildOntoTheHeldOutput proves a
// rebuild whose outgoing engine did not finish closing neither probes nor
// builds, reports a reason telling the operator to restart, and keeps
// refusing on later rebuilds, because the held output is never released.
func TestRebuildAfterAnIncompleteCloseDoesNotBuildOntoTheHeldOutput(t *testing.T) {
	origNewEngine, origDiscoverer := newGstEngine, audioDiscoverer
	t.Cleanup(func() { newGstEngine, audioDiscoverer = origNewEngine, origDiscoverer })
	t.Setenv(envGstAudioSinkOverride, "fakesink")

	probes := 0
	audioDiscoverer = func(context.Context, audio.Enumerator) audio.Discovery {
		probes++
		return audio.Discovery{}
	}
	builds := 0
	newGstEngine = func(gstengine.Config) (audio.Engine, error) {
		builds++
		return incompleteCloseEngine{audio.NewFakeEngine(time.Now)}, nil
	}

	dir := t.TempDir()
	switchable := audio.NewSwitchableEngine()
	mgr := audio.NewManager(switchable, audio.NewFileSessionStore(dir), dir, audio.RealDecoder{}, time.Now, nil)
	r := newAudioEngineRebuilder(context.Background(), dir, switchable, mgr, nil)

	node := audioNodeConfig{ProgramRoute: "showmesh-out", ProgramChannels: []int{1, 2}, SinkBackend: pipewireAudioSinkFactory, Revision: 1}
	if out := r.rebuildResult(node); !out.Available {
		t.Fatalf("first rebuild: available = false (%q), want true", out.Reason)
	}

	for rev := int64(2); rev <= 3; rev++ {
		node.Revision = rev
		out := r.rebuildResult(node)
		if out.Available || out.Reason != outputHeldReason {
			t.Fatalf("rebuild %d after an incomplete Close: available %v, reason %q; want unavailable with %q", rev, out.Available, out.Reason, outputHeldReason)
		}
		if ok, reason := switchable.Available(); ok || reason != outputHeldReason {
			t.Fatalf("rebuild %d: engine reports (%v, %q), want (false, %q)", rev, ok, reason, outputHeldReason)
		}
	}
	if builds != 1 || probes != 1 {
		t.Fatalf("after an incomplete Close: %d builds and %d probes, want only the first rebuild's 1 and 1", builds, probes)
	}
}
