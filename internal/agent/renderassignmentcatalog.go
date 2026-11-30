package agent

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
)

// authorizeAssignments carries every assignment of held's show and generation
// over to held, on disk only, so a restart keeps the surface. Running output
// is untouched.
func (o *renderOperations) authorizeAssignments(held heldcatalog.HeldCatalog) error {
	if o == nil {
		return nil
	}
	return o.store.Update(func(a pipeline.Assignment) (pipeline.Assignment, bool) {
		updated, changed, err := authorizeAssignment(a, held)
		if err != nil {
			o.logger.Warn("could not carry a saved assignment over to the deployed catalog", "surface_id", a.SurfaceID, "error", err)
			return a, false
		}
		return updated, changed
	})
}

func authorizeAssignment(a pipeline.Assignment, held heldcatalog.HeldCatalog) (pipeline.Assignment, bool, error) {
	if a.Auth == nil || a.Auth.Show != held.Show || a.Auth.Generation != held.Generation || a.Auth.CatalogRevision == held.Revision {
		return a, false, nil
	}
	params, err := assignmentParams(a)
	if err != nil {
		return a, false, err
	}
	auth := &pipeline.AssignmentAuth{Show: held.Show, Generation: held.Generation, CatalogRevision: held.Revision}
	filename, _ := params["fseqFilename"].(string)
	hash, _ := params["fseqContentHash"].(string)
	if filename != "" && !catalogLists(held, a.CueID, filename, hash) {
		a.IdleAuth = auth
		return a, true, nil
	}
	params["catalogRevision"] = held.Revision
	if a.RawParams, err = json.Marshal(params); err != nil {
		return a, false, fmt.Errorf("encoding saved assignment: %w", err)
	}
	a.Auth, a.IdleAuth = auth, nil
	return a, true, nil
}

// catalogLists reports whether held gives cueID exactly this sequence file. A
// missing hash is no evidence of a match.
func catalogLists(held heldcatalog.HeldCatalog, cueID, filename, hash string) bool {
	for _, e := range held.Entries {
		if e.CueID == cueID && e.Outputs.Render != nil {
			return hash != "" && e.Outputs.Render.Filename == filename && firstAssetHash(e.Outputs.Render.AssetHashes) == hash
		}
	}
	return false
}

// idleAssignment is a without its sequence, authorized by a.IdleAuth.
func idleAssignment(a pipeline.Assignment) (pipeline.Assignment, error) {
	params, err := assignmentParams(a)
	if err != nil {
		return a, err
	}
	delete(params, "fseqFilename")
	delete(params, "fseqContentHash")
	params["catalogRevision"] = a.IdleAuth.CatalogRevision
	if a.RawParams, err = json.Marshal(params); err != nil {
		return a, fmt.Errorf("encoding saved assignment: %w", err)
	}
	a.Auth, a.IdleAuth, a.CueID = a.IdleAuth, nil, ""
	return a, nil
}

func assignmentParams(a pipeline.Assignment) (map[string]any, error) {
	var params map[string]any
	if err := json.Unmarshal(a.RawParams, &params); err != nil {
		return nil, fmt.Errorf("reading saved assignment: %w", err)
	}
	if params == nil {
		return nil, fmt.Errorf("saved assignment has no params")
	}
	return params, nil
}

// resumeAssignments re-applies every persisted assignment decideBootResume
// authorizes, and reports the rest as failed with its reason.
func resumeAssignments(assignmentStore *pipeline.AssignmentStore, renderOps *renderOperations, sup *pipeline.Supervisor, heldCatalog heldcatalog.HeldCatalog, hasCatalog, weatherDelayActive bool, logger *slog.Logger) {
	if persisted, err := assignmentStore.Load(); err != nil {
		logger.Warn("failed to load persisted render assignments at startup; starting with none", "error", err)
	} else {
		for _, a := range persisted {
			if decision := decideBootResume(a, heldCatalog, hasCatalog, weatherDelayActive); !decision.Authorized {
				logger.Warn("discarding a persisted render assignment at startup: authorization tuple did not match this node's held Cue catalog", "surface_id", a.SurfaceID, "reason", decision.Reason)
				reason := decision.Reason
				if err := assignmentStore.Remove(a.SurfaceID); err != nil {
					// The surface still ends up StateFailed either way (never
					// half-cleared), but a failed disk write here means the
					// discarded assignment is still ON DISK and would resume
					// again next boot if the underlying disk problem clears
					// without an operator ever having been told — a bare log
					// Warn is easy to miss, so the state reason itself names
					// it, matching the "state with evidence, never a silent
					// no-op" posture every other refusal in this seam follows.
					logger.Warn("failed to remove a discarded render assignment from disk", "surface_id", a.SurfaceID, "error", err)
					reason = fmt.Sprintf("%s (also failed to remove the discarded assignment from disk: %v)", reason, err)
				}
				sup.MarkResumeFailed(a.SurfaceID, reason)
				continue
			} else if decision.Idle {
				idle, err := idleAssignment(a)
				if err == nil {
					err = assignmentStore.Upsert(idle)
				}
				if err != nil {
					logger.Warn("failed to resume a surface without its sequence", "surface_id", a.SurfaceID, "error", err)
					sup.MarkResumeFailed(a.SurfaceID, fmt.Sprintf("%q could not be restored. Deploy the cue catalog to this node.", a.SurfaceID))
					continue
				}
				logger.Info("the cue catalog no longer lists this surface's sequence; resuming it without one", "surface_id", a.SurfaceID)
				a = idle
			}

			var params map[string]any
			if err := json.Unmarshal(a.RawParams, &params); err != nil {
				logger.Warn("skipping a persisted render assignment with unparseable params", "surface_id", a.SurfaceID, "error", err)
				continue
			}
			if err := renderOps.ResumeAssignment(a.SurfaceID, params); err != nil {
				logger.Warn("failed to re-apply a persisted render assignment at startup", "surface_id", a.SurfaceID, "error", err)
				// Finding 9: the node KNOWS it holds an assignment it could
				// not honour (FSEQ missing after a disk restore, a
				// content-hash mismatch, unparseable persisted params); a
				// log line alone leaves no runner for this surface, so the
				// render report omits it entirely and the coordinator
				// cannot distinguish "never assigned" from "assigned and
				// broken." Report it as StateFailed instead of staying
				// silent.
				sup.MarkResumeFailed(a.SurfaceID, fmt.Sprintf("held a persisted assignment at boot but could not resume it: %v", err))
				continue
			}
			logger.Info("resumed a persisted render assignment at startup", "surface_id", a.SurfaceID, "applied_at", a.AppliedAt)
		}
	}
}
