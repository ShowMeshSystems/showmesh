package fppreconcile

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fpp"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fppbrightness"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/version"
)

func putNodeVersion(t *testing.T, st *store.Store, nodeID, agentVersion string) {
	t.Helper()
	now := time.Now()
	err := st.UpsertHello(context.Background(), nodeID, store.HelloRecord{
		Platform: "linux/arm64", AgentVersion: agentVersion, BootID: "boot-" + nodeID, StartedAt: now,
		ObservedAt: &now, Provenance: store.ProvenanceAgentReport,
	})
	if err != nil {
		t.Fatalf("UpsertHello(%s): %v", nodeID, err)
	}
}

func versionReadyFixture(t *testing.T, st *store.Store) (report func() Report) {
	t.Helper()
	orig := version.Version
	t.Cleanup(func() { version.Version = orig })
	version.Version = "0.2.0"
	p := multisyncReadyPlaylistFixture(t, st)
	putFPPSignal(t, st, fixtureFPPEndpoint, fpp.SignalMultiSyncEnabled, true)
	putFPPSignal(t, st, fixtureFPPEndpoint, fpp.SignalMultiSyncSystemHostnames, "node-1")
	return func() Report {
		r, err := PlaylistReadiness(context.Background(), st, nil, nil, "playlist-1", 1, p)
		if err != nil {
			t.Fatalf("PlaylistReadiness: %v", err)
		}
		return r
	}
}

func TestPlaylistReadinessWarnsOnlyForAMismatchedNodeThePlaylistUses(t *testing.T) {
	st := openTestStore(t)
	report := versionReadyFixture(t, st)
	putNodeVersion(t, st, "node-1", "0.1.5")
	// node-unused is declared and mismatched, and no cue of this playlist has an output on it.
	declareNode(t, st, "node-unused")
	putNodeVersion(t, st, "node-unused", "0.1.0")

	r := report()
	if !r.Ready || r.FailingCondition != "" {
		t.Fatalf("Ready = %v, FailingCondition = %q: a version mismatch is a warning, never a failure", r.Ready, r.FailingCondition)
	}
	if want := "Node node-1 runs 0.1.5. Install 0.2.0 on it to match the coordinator."; warningText(r) != want {
		t.Fatalf("Warning = %q, want %q", warningText(r), want)
	}
}

func TestPlaylistReadinessDoesNotWarnForAShowThatIsNotActive(t *testing.T) {
	st := openTestStore(t)
	report := versionReadyFixture(t, st)
	putNodeVersion(t, st, "node-1", "0.1.5")
	putShow(t, st, "show-2", "Show Two")
	putActiveShow(t, st, "show-2")

	if r := report(); strings.Contains(warningText(r), "Node node-1 runs") {
		t.Fatalf("Warning = %q, want no version warning for a playlist whose show is not active", warningText(r))
	}
}

func TestPlaylistReadinessIsSilentWhenEveryNodeMatches(t *testing.T) {
	st := openTestStore(t)
	report := versionReadyFixture(t, st)
	putNodeVersion(t, st, "node-1", "v0.2.0")

	if r := report(); !r.Ready || strings.Contains(warningText(r), "Install") {
		t.Fatalf("Ready = %v, Warning = %q, want ready with no version warning", r.Ready, warningText(r))
	}
}

func TestPlaylistReadinessWarnsOnlyForAnOldPluginOnAPlayerTheShowUses(t *testing.T) {
	st := openTestStore(t)
	report := versionReadyFixture(t, st)
	putNodeVersion(t, st, "node-1", "0.2.0")
	putFPPSignal(t, st, "inst-1", fppbrightness.SignalPluginVersion, "0.5.0")
	putFPPSignal(t, st, "spare", fppbrightness.SignalPluginVersion, "0.4.0")

	// No selection recorded: every player counts.
	if got := warningText(report()); !strings.Contains(got, "Player inst-1 runs FPP plugin 0.5.0.") || !strings.Contains(got, "Player spare runs") {
		t.Fatalf("Warning = %q, want both players", got)
	}

	payload, err := config.EncodeShowPayload(config.ShowPayload{Name: "Show One", AudioNodes: []string{"node-1"}, FPPInstances: &[]string{"inst-1"}})
	if err != nil {
		t.Fatalf("encode show payload: %v", err)
	}
	ctx := context.Background()
	if _, err := st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
		Kind: config.ShowConfigKind, ObjectID: "show-1", Revision: 2, PayloadJSON: payload, Source: "api",
	}); err != nil {
		t.Fatalf("create show revision: %v", err)
	}
	if _, err := st.ActivateConfigRevision(ctx, config.ShowConfigKind, "show-1", 2); err != nil {
		t.Fatalf("activate show revision: %v", err)
	}
	r := report()
	if !r.Ready {
		t.Fatalf("FailingCondition = %q: an old plugin is a warning, never a failure", r.FailingCondition)
	}
	got := warningText(r)
	if !strings.Contains(got, "Player inst-1 runs FPP plugin 0.5.0. Install 0.6.0 or newer on it.") || strings.Contains(got, "spare") {
		t.Fatalf("Warning = %q, want only the player the show uses", got)
	}
}
