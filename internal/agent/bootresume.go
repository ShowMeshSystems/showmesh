package agent

import (
	"fmt"

	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
)

// This file is TRACK-H-H3-SPEC.md section 7's own boot-clearing rule,
// isolated into one pure decision function so it can be tested directly
// without standing up the whole of agent.go's Run(): "a resumed assignment
// whose authorization tuple does not match the node's current authorized
// Show, generation, and catalog revision is discarded rather than applied,
// and the node comes up cleared." Without this rule, rebooting a node in
// November puts Halloween back on the wall (H0.7's own framing of the
// identical rule, one seam earlier).

// resumeDecision is decideBootResume's result: whether a persisted
// [pipeline.Assignment] may be resumed at boot, and — when it may not — the
// human-readable reason [pipeline.Supervisor.MarkResumeFailed] should
// record, so the discard is stated evidence (build item 4) and never a
// silent no-op.
type resumeDecision struct {
	Authorized bool
	// Idle resumes the surface without its sequence, which a deployed
	// catalog no longer lists.
	Idle   bool
	Reason string
}

// decideBootResume applies TRACK-H-H3-SPEC.md section 7's boot-clearing
// rule to one persisted assignment a against the node's currently held Cue
// catalog:
//
//   - weatherDelayActive true (ADR-053: "on boot the persisted state is
//     loaded before anything can start audio", and before it can resume
//     rendering, too): every assignment is discarded regardless of
//     whether it would otherwise match, and the node comes up cleared.
//   - hasCatalog false (no catalog has ever been deployed to this node):
//     every assignment is discarded — "a node with no held catalog at all
//     resumes nothing."
//   - a.Auth == nil (an assignment persisted before this field existed, or
//     applied without a coordinator that sends it yet): discarded, never
//     grandfathered in.
//   - a.IdleAuth equal to held: the surface resumes without its sequence.
//   - otherwise a.Auth's Show, Generation, and CatalogRevision must ALL equal held's
//     — any one of the three differing means the assignment was authorized
//     under a Show, generation, or catalog this node no longer holds.
func decideBootResume(a pipeline.Assignment, held heldcatalog.HeldCatalog, hasCatalog bool, weatherDelayActive bool) resumeDecision {
	if weatherDelayActive {
		return resumeDecision{Authorized: false, Reason: fmt.Sprintf(
			"A weather delay is active, so %q stays cleared until the show resumes.", a.SurfaceID)}
	}
	if !hasCatalog {
		return resumeDecision{Authorized: false, Reason: fmt.Sprintf(
			"%q was cleared because this node has no Cue list. Deploy the Cue list to it.", a.SurfaceID)}
	}
	if a.Auth == nil {
		return resumeDecision{Authorized: false, Reason: fmt.Sprintf(
			"%q was cleared because its approval is missing. Deploy it again.", a.SurfaceID)}
	}
	current := pipeline.AssignmentAuth{Show: held.Show, Generation: held.Generation, CatalogRevision: held.Revision}
	switch {
	case *a.Auth == current:
		return resumeDecision{Authorized: true}
	case a.IdleAuth != nil && *a.IdleAuth == current:
		return resumeDecision{Authorized: true, Idle: true}
	case a.Auth.Show != held.Show:
		return resumeDecision{Reason: fmt.Sprintf(
			"%q was cleared because it was saved for another show. Deploy the cue catalog to this node.", a.SurfaceID)}
	case a.Auth.Generation != held.Generation:
		return resumeDecision{Reason: fmt.Sprintf(
			"%q was cleared because the show was selected again since. Deploy the cue catalog to this node.", a.SurfaceID)}
	default:
		return resumeDecision{Reason: fmt.Sprintf(
			"%q was cleared because the cue catalog changed since. Deploy the cue catalog to this node.", a.SurfaceID)}
	}
}
