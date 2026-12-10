package agent

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
)

// deployWith deploys a new catalog revision through the real operation.
func (r *nextSequenceRig) deployWith(show string, generation int64, wake cuecatalog.RenderOutput) {
	r.t.Helper()
	kpop := r.kpop
	entries := []cuecatalog.Entry{
		{CueID: "cue-1", CueRevision: 2, Outputs: cuecatalog.Outputs{Render: &wake}},
		{CueID: "cue-2", CueRevision: 1, Outputs: cuecatalog.Outputs{Render: &kpop}},
	}
	revision := computeExpectedRevision(r.t, show, testNodeID, generation, entries)
	op := &catalogDeployOperation{nodeID: testNodeID, store: r.catalog, render: r.renderOps}
	result, err := op.deploy(context.Background(), paramsFromWire(r.t, catalogDeployWireParams{Show: show, Generation: generation, Revision: revision, Entries: entries}), r.clock.now)
	if err != nil || !result.Confirmed {
		r.t.Fatalf("deploy = %+v, %v", result, err)
	}
}

func (r *nextSequenceRig) bootState() (pipeline.Assignment, heldcatalog.HeldCatalog, resumeDecision) {
	r.t.Helper()
	assignments, err := pipeline.NewAssignmentStore(r.dir).Load()
	if err != nil || len(assignments) != 1 {
		r.t.Fatalf("persisted assignments = %+v, %v", assignments, err)
	}
	held, ok, err := r.catalog.Load()
	if err != nil || !ok {
		r.t.Fatalf("held catalog: ok=%v err=%v", ok, err)
	}
	return assignments[0], held, decideBootResume(assignments[0], held, ok, false)
}

func (r *nextSequenceRig) activatedWake() frameWriterHandle {
	r.t.Helper()
	r.play("wake.fseq")
	r.activate("act-1", "cue-1", "rev-a", "")
	return r.handle()
}

func TestCatalogDeployKeepsAnUnchangedSequenceAcrossARestart(t *testing.T) {
	r := newNextSequenceRig(t)
	before := r.activatedWake()
	r.deployWith("show-1", 1, r.wake)

	a, _, decision := r.bootState()
	if !decision.Authorized || decision.Idle {
		t.Fatalf("decision = %+v, want a full resume", decision)
	}
	if a.CueID != "cue-1" || r.persistedFilename() != "wake.fseq" {
		t.Fatalf("assignment lost its sequence: %+v", a)
	}
	if after := r.handle(); after.fw != before.fw {
		t.Fatal("the deploy restarted the running frame writer")
	}
}

func TestCatalogDeployWithAReplacedSequenceKeepsTheSurfaceAcrossARestart(t *testing.T) {
	r := newNextSequenceRig(t)
	before := r.activatedWake()
	path := writeSynthFSEQ(t, r.dir, "wake.fseq", cueActivationRenderChannelCount, 20, 50)
	newHash, err := hashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wake := r.wake
	if wake.AssetHashes[0] == newHash {
		t.Fatal("the replacement file is identical, so this proves nothing")
	}
	wake.AssetHashes = []string{newHash}
	r.deployWith("show-1", 1, wake)

	a, _, decision := r.bootState()
	if !decision.Authorized || !decision.Idle {
		t.Fatalf("decision = %+v, want a resume without the sequence", decision)
	}
	if a.Auth.CatalogRevision != "rev-a" || r.persistedFilename() != "wake.fseq" {
		t.Fatalf("the deploy changed what the running surface reports: %+v", a)
	}
	if after := r.handle(); after.fw != before.fw {
		t.Fatal("the deploy restarted the running frame writer")
	}

	// A second deploy before any cue runs moves the authorization along.
	wake.Sequence = "seq-wake-again"
	r.deployWith("show-1", 1, wake)
	_, held, decision := r.bootState()
	if !decision.Idle {
		t.Fatalf("decision after a second deploy = %+v", decision)
	}

	// Restart: new supervisor and operations over the same disk.
	r.renderOps.Shutdown()
	sup := newRenderTestSupervisor(t, r.clock)
	store := pipeline.NewAssignmentStore(r.dir)
	ops := newTestRenderOperations(sup, store, r.dir, r.clock)
	t.Cleanup(ops.Shutdown)
	resumeAssignments(store, ops, sup, held, true, false, slog.New(slog.DiscardHandler))
	if snap, ok := sup.Snapshot("surface-1"); !ok || snap.State == pipeline.StateFailed {
		t.Fatalf("surface after the restart = %+v, ok=%v, want a working assignment", snap, ok)
	}
	if got := r.persistedFilename(); got != "" {
		t.Fatalf("the restart kept the replaced sequence %q", got)
	}
	if _, _, d := r.bootState(); !d.Authorized || d.Idle {
		t.Fatalf("the idle assignment does not resume on the next boot: %+v", d)
	}
	op := &cueActivationOperation{assetDir: r.dir, catalogStore: r.catalog, render: ops}
	act := testActivation("act-2", "cue-1", 2, "show-1", 1, held.Revision, 0)
	result, err := op.activate(context.Background(), activationParams(t, act), r.clock.now)
	if err != nil || !result.Confirmed {
		t.Fatalf("the next cue after the restart = %+v, %v", result, err)
	}
	if got := r.persistedFilename(); got != "wake.fseq" {
		t.Fatalf("persisted filename = %q, want wake.fseq", got)
	}
}

func TestCatalogDeployNeverCarriesAnotherShowOrGenerationOver(t *testing.T) {
	for name, c := range map[string]struct {
		show       string
		generation int64
		reason     string
	}{
		"show":       {"show-2", 1, "another show"},
		"generation": {"show-1", 2, "selected again"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newNextSequenceRig(t)
			r.activatedWake()
			r.deployWith(c.show, c.generation, r.wake)
			a, _, decision := r.bootState()
			if decision.Authorized || a.IdleAuth != nil || a.Auth.CatalogRevision != "rev-a" {
				t.Fatalf("assignment %+v decision %+v, want cleared", a, decision)
			}
			if !strings.Contains(decision.Reason, c.reason) {
				t.Fatalf("Reason = %q, want it to name %q", decision.Reason, c.reason)
			}
		})
	}
}

func TestBootResumeNamesAChangedCatalogRatherThanAnotherShow(t *testing.T) {
	held := heldcatalog.HeldCatalog{Show: "s", Generation: 1, Revision: "b"}
	d := decideBootResume(pipeline.Assignment{SurfaceID: "x", Auth: &pipeline.AssignmentAuth{Show: "s", Generation: 1, CatalogRevision: "a"}}, held, true, false)
	if d.Authorized || !strings.Contains(d.Reason, "cue catalog changed") {
		t.Fatalf("decision = %+v", d)
	}
}
