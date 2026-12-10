package agent

import (
	"context"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/internal/agent/audio/gstengine"
	"github.com/showmeshsystems/showmesh/internal/agent/clock"
)

// clockChangeRig wires a rebuilder and a clockBinding exactly as agent.go
// does, recording every engine config the rebuilder builds.
type clockChangeRig struct {
	rebuilder *audioEngineRebuilder
	clock     *clockBinding
	builds    []gstengine.Config
}

func newClockChangeRig(t *testing.T) *clockChangeRig {
	t.Helper()
	origNewEngine, origLookup, origPHC, origRealtime := newGstEngine, phcIndexForInterface, newPHCReader, newRealtimeReader
	t.Cleanup(func() {
		newGstEngine, phcIndexForInterface, newPHCReader, newRealtimeReader = origNewEngine, origLookup, origPHC, origRealtime
	})
	t.Setenv(envGstAudioSinkOverride, "fakesink")
	withAudioDiscoverer(t, audio.Discovery{})
	phcIndexForInterface = func(iface string) (int, bool, error) { return 3, iface == "eth0", nil }
	newPHCReader = func(int) (gstengine.ClockReader, error) { return &closingClockReaderStub{}, nil }
	newRealtimeReader = func() gstengine.ClockReader { return &closingClockReaderStub{} }

	rig := &clockChangeRig{}
	newGstEngine = func(cfg gstengine.Config) (audio.Engine, error) {
		rig.builds = append(rig.builds, cfg)
		return audio.NewFakeEngine(time.Now), nil
	}
	dir := t.TempDir()
	switchable := audio.NewSwitchableEngine()
	mgr := audio.NewManager(switchable, audio.NewFileSessionStore(dir), dir, audio.RealDecoder{}, time.Now, nil)
	rig.rebuilder = newAudioEngineRebuilder(context.Background(), dir, switchable, mgr, nil)
	rig.clock = newClockBinding(clock.NewManager(nil, nil), "")
	rig.rebuilder.SetPHCInterfaceSource(rig.clock.currentInterface)
	rig.clock.SetInterfaceChangeCallback(rig.rebuilder.rebuildForClockChange)
	return rig
}

func (rig *clockChangeRig) applyClock(t *testing.T, iface string, revision int64) {
	t.Helper()
	if err := rig.clock.applyConfig(context.Background(), clockNodeConfig{
		Schema: clockConfigSchema, Provider: "external", Interface: iface, Revision: revision,
	}); err != nil {
		t.Fatalf("applyConfig(%s, %d): %v", iface, revision, err)
	}
}

func (rig *clockChangeRig) lastClockKind(t *testing.T) string {
	t.Helper()
	if len(rig.builds) == 0 {
		t.Fatal("no engine was built")
	}
	return rig.builds[len(rig.builds)-1].ClockKind
}

// TestNodeClockAfterAudioNodeRebuildsThePipeWireEngine proves a node.clock
// setting accepted after audio.node moves a PipeWire engine off the default
// clock, and that a setting naming the same interface does not rebuild.
func TestNodeClockAfterAudioNodeRebuildsThePipeWireEngine(t *testing.T) {
	rig := newClockChangeRig(t)
	rig.rebuilder.rebuild(audioNodeConfig{ProgramRoute: "showmesh-out", ProgramChannels: []int{1, 2}, SinkBackend: pipewireAudioSinkFactory, Revision: 1})
	if got := rig.lastClockKind(t); got != "" {
		t.Fatalf("engine built before any node.clock setting has ClockKind %q, want none", got)
	}

	rig.applyClock(t, "eth0", 1)
	if len(rig.builds) != 2 || rig.lastClockKind(t) != gstengine.ClockKindPHC {
		t.Fatalf("after node.clock on eth0: %d builds, last ClockKind %q; want 2 builds ending on %q", len(rig.builds), rig.lastClockKind(t), gstengine.ClockKindPHC)
	}

	rig.applyClock(t, "eth1", 2)
	if len(rig.builds) != 3 || rig.lastClockKind(t) != gstengine.ClockKindRealtime {
		t.Fatalf("after node.clock on eth1: %d builds, last ClockKind %q; want 3 builds ending on %q", len(rig.builds), rig.lastClockKind(t), gstengine.ClockKindRealtime)
	}

	rig.applyClock(t, "eth1", 3)
	rig.applyClock(t, "eth1", 3)
	if len(rig.builds) != 3 {
		t.Fatalf("a node.clock setting that kept interface eth1 rebuilt the engine: %d builds, want 3", len(rig.builds))
	}
}

// TestNodeClockChangeDoesNotRebuildAnAlsasinkEngine proves an alsasink
// engine, which never takes a network clock, is left playing.
func TestNodeClockChangeDoesNotRebuildAnAlsasinkEngine(t *testing.T) {
	rig := newClockChangeRig(t)
	rig.rebuilder.rebuild(audioNodeConfig{ProgramRoute: "hw:1,0", ProgramChannels: []int{1, 2}, SinkBackend: realAudioSinkFactory, Revision: 1})
	rig.applyClock(t, "eth0", 1)
	if len(rig.builds) != 1 {
		t.Fatalf("node.clock rebuilt an alsasink engine: %d builds, want 1", len(rig.builds))
	}
}

// TestNodeClockBeforeAnyAudioNodeBuildsNothing proves a node.clock setting
// on a node with no engine built yet does not build one.
func TestNodeClockBeforeAnyAudioNodeBuildsNothing(t *testing.T) {
	rig := newClockChangeRig(t)
	rig.applyClock(t, "eth0", 1)
	if len(rig.builds) != 0 {
		t.Fatalf("node.clock built an engine before any audio.node setting: %d builds, want 0", len(rig.builds))
	}
	rig.rebuilder.rebuild(audioNodeConfig{ProgramRoute: "showmesh-out", ProgramChannels: []int{1, 2}, SinkBackend: pipewireAudioSinkFactory, Revision: 1})
	if got := rig.lastClockKind(t); got != gstengine.ClockKindPHC {
		t.Fatalf("audio.node after node.clock built ClockKind %q, want %q", got, gstengine.ClockKindPHC)
	}
}
