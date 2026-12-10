package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/internal/agent/audio/gstengine"
)

// closeErrEngine is an available engine whose Close returns closeErr.
type closeErrEngine struct {
	*audio.FakeEngine
	closeErr error
}

func (closeErrEngine) Available() (bool, string) { return true, "" }
func (e closeErrEngine) Close() error            { return e.closeErr }

// rebuildAfterClose binds an available engine whose Close returns
// closeErr, then rebuilds onto second and returns that rebuild's outcome.
func rebuildAfterClose(t *testing.T, closeErr error, second audio.Engine) audioRebuildOutcome {
	t.Helper()
	origNewEngine := newGstEngine
	t.Cleanup(func() { newGstEngine = origNewEngine })
	t.Setenv(envGstAudioSinkOverride, "fakesink")
	withAudioDiscoverer(t, audio.Discovery{})

	engines := []audio.Engine{closeErrEngine{audio.NewFakeEngine(time.Now), closeErr}, second}
	newGstEngine = func(gstengine.Config) (audio.Engine, error) {
		if len(engines) == 0 {
			t.Fatal("more engines built than the test expected")
		}
		next := engines[0]
		engines = engines[1:]
		return next, nil
	}

	dir := t.TempDir()
	switchable := audio.NewSwitchableEngine()
	mgr := audio.NewManager(switchable, audio.NewFileSessionStore(dir), dir, audio.RealDecoder{}, time.Now, nil)
	r := newAudioEngineRebuilder(context.Background(), dir, switchable, mgr, nil)

	node := audioNodeConfig{ProgramRoute: "showmesh-out", ProgramChannels: []int{1, 2}, SinkBackend: pipewireAudioSinkFactory, Revision: 1}
	if out := r.rebuildResult(node); !out.Available {
		t.Fatalf("first rebuild: available = false (%q), want true", out.Reason)
	}
	node.Revision = 2
	out := r.rebuildResult(node)
	if ok, reason := switchable.Available(); ok != out.Available || reason != out.Reason {
		t.Fatalf("bound engine reports (%v, %q), rebuild outcome says (%v, %q)", ok, reason, out.Available, out.Reason)
	}
	return out
}

func TestIncompleteCloseThenFailedBuildReportsTheHeldOutput(t *testing.T) {
	out := rebuildAfterClose(t, gstengine.ErrCloseIncomplete, audio.NewFakeEngine(time.Now))
	if out.Available || out.Reason != outputHeldReason {
		t.Fatalf("outcome (%v, %q), want (false, %q)", out.Available, out.Reason, outputHeldReason)
	}
}

func TestIncompleteCloseThenSuccessfulBuildIsAvailable(t *testing.T) {
	out := rebuildAfterClose(t, gstengine.ErrCloseIncomplete, availableFakeEngine{audio.NewFakeEngine(time.Now)})
	if !out.Available {
		t.Fatalf("outcome (%v, %q), want available", out.Available, out.Reason)
	}
}

func TestCleanCloseThenFailedBuildReportsTheOrdinaryReason(t *testing.T) {
	out := rebuildAfterClose(t, nil, audio.NewFakeEngine(time.Now))
	if out.Available || out.Reason != audio.FakeEngineUnavailableReason {
		t.Fatalf("outcome (%v, %q), want (false, %q)", out.Available, out.Reason, audio.FakeEngineUnavailableReason)
	}
}

func TestOtherCloseErrorThenFailedBuildReportsTheOrdinaryReason(t *testing.T) {
	out := rebuildAfterClose(t, errors.New("some other close failure"), audio.NewFakeEngine(time.Now))
	if out.Available || out.Reason != audio.FakeEngineUnavailableReason {
		t.Fatalf("outcome (%v, %q), want (false, %q)", out.Available, out.Reason, audio.FakeEngineUnavailableReason)
	}
}
