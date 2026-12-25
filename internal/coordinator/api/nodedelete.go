package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/currentrun"
	"github.com/showmeshsystems/showmesh/internal/coordinator/enrollment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	nodeDeleteNightOpenReason = "A night is open and still uses the settings it started with. End the night, then delete."
	nodeDeleteDelayReason     = "A weather delay is active. Resume before deleting."
	nodeDeleteFPPReason       = "FPP is playing. Stop it, then delete."
	nodeDeleteAudioReason     = "Audio is playing or paused on this node. Stop it, then delete."
	nodeDeleteAudioTestReason = "An audio test is playing or paused on this node. Stop it, then delete."
	nodeDeleteCueReason       = "A cue is playing on this node. Stop it, then delete."
)

// errNodeDeleteRefused refuses a delete for what is running now, or because
// it would no longer do what the caller's preview showed.
type errNodeDeleteRefused struct{ title, detail string }

func (e *errNodeDeleteRefused) Error() string { return e.detail }

func nodeDeleteTxSource(tx *store.Tx, codes []enrollment.Code) nodeDeleteSource {
	return nodeDeleteSource{config: tx, assets: tx, declarations: tx.ListNodeDeclarations, enrollments: codes}
}

// nodeDeleteBlocked says why a delete cannot run now, or "". An open night
// runs on the definition revision it was opened with, which a delete cannot
// change, and reads its shows and playlists live. playing is the answer of
// [handlers.nodeDeletePlaying].
func nodeDeleteBlocked(plan nodeDeletePlan, night store.NightSessionRecord, nightFound bool, delayActive bool, playing string) string {
	switch {
	case !plan.changesConfig():
		return ""
	case delayActive:
		return nodeDeleteDelayReason
	case nightFound && night.State != nightStateStopped:
		return nodeDeleteNightOpenReason
	}
	return playing
}

// nodeDeletePlaying says what is playing that a delete would put out of reach
// of an emergency stop, or "". Only current evidence counts: stale, missing
// or unreadable evidence never stops a dead node from being deleted.
func (h *handlers) nodeDeletePlaying(ctx context.Context, now time.Time, node string) string {
	views, err := h.deps.FPP.ListInstances(ctx)
	if err != nil {
		h.logWarn("node delete: failed to read fpp instances", "node_id", node, "error", err)
	}
	for _, view := range views {
		for _, o := range view.Observations {
			if o.Signal == fppStatusSignal && o.StateAt(now) == observation.StateCurrent && fppStatusIsPlaying(o.Value) {
				return nodeDeleteFPPReason
			}
		}
	}
	// The projection behind current runs, without the stored playlists: one
	// that cannot be read must not hide what is playing.
	runs, snap := currentRunsReader{deps: h.deps}, currentrun.Snapshot{}
	if err := errors.Join(runs.appendFPPRuns(ctx, now, &snap, nil), runs.appendAudioRuns(ctx, now, &snap, nil)); err != nil {
		h.logWarn("node delete: failed to read what is playing", "node_id", node, "error", err)
	}
	for _, run := range snap.Runs {
		playing, paused := run.Playback.State == string(pkgaudio.StatePlaying), run.Playback.State == string(pkgaudio.StatePaused)
		switch {
		case run.Freshness.State != string(observation.StateCurrent):
		case run.Runner == currentrun.RunnerFPP && playing:
			return nodeDeleteFPPReason
		case run.Runner != currentrun.RunnerShowmeshAudio || !playing && !paused:
		case run.ID == "showmesh-audio:"+node+":"+nodeAudioTestSessionID:
			return nodeDeleteAudioTestReason
		case slices.ContainsFunc(run.Targets, func(t currentrun.Target) bool { return t.ID == node }):
			return nodeDeleteAudioReason
		}
	}
	if surfaceCueActive(h.deps.Render.NodeRenderObservations(node), now) {
		return nodeDeleteCueReason
	}
	return ""
}

// surfaceCueActive reports whether a surface is drawing a cue now. The cue id
// alone does not say so: a surface keeps the last cue's id while it is idle.
func surfaceCueActive(obs []observation.Observation, now time.Time) bool {
	cue, drawing := map[string]bool{}, map[string]bool{}
	for _, o := range obs {
		if o.Resource.Kind != observation.ResourceSurface || o.StateAt(now) != observation.StateCurrent {
			continue
		}
		switch o.Signal {
		case signalSurfaceContentCueIDForSupersede:
			cue[o.Resource.ID] = o.Value != ""
		case renderSignalOutputMode:
			drawing[o.Resource.ID] = o.Value == mqttproto.RenderDrawingContent || o.Value == mqttproto.RenderDrawingFailure
		}
	}
	for id := range drawing {
		if drawing[id] && cue[id] {
			return true
		}
	}
	return false
}

func fppStatusIsPlaying(value any) bool {
	switch value {
	case fppStatusValuePlaying, fppStatusValuePaused, fppStatusValueStoppingGracefully, fppStatusValueStoppingGracefullyAfterLoop:
		return true
	}
	return false
}

// pendingEnrollments lists node's enrollment codes that still work.
func (h *handlers) pendingEnrollments(ctx context.Context, now time.Time, node string) ([]enrollment.Code, error) {
	if h.deps.NodeEnrollment == nil {
		return nil, nil
	}
	codes, err := h.deps.NodeEnrollment.List(ctx, now)
	return slices.DeleteFunc(codes, func(c enrollment.Code) bool {
		return c.NodeID != node || c.State != enrollment.StatePending
	}), err
}

func (h *handlers) handlePreviewNodeDelete(w http.ResponseWriter, r *http.Request) {
	h.previewNodeDelete(w, r, r.PathValue("nodeId"), true)
}

func (h *handlers) handlePreviewAudioNodeDelete(w http.ResponseWriter, r *http.Request) {
	h.previewNodeDelete(w, r, r.PathValue("id"), false)
}

func (h *handlers) previewNodeDelete(w http.ResponseWriter, r *http.Request, node string, full bool) {
	now, ctx := h.now(), r.Context()
	if err := mqttproto.ValidateNodeID(node); err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem("The node id is not valid. Check it and try again."))
		return
	}
	codes, err := h.pendingEnrollments(ctx, now, node)
	if err != nil {
		h.writeInternalError(w, now, "list enrollment codes for a node delete preview", err)
		return
	}
	plan, err := planNodeDelete(ctx, nodeDeleteSource{
		config: h.deps.Config, assets: h.deps.Assets, declarations: h.deps.Discovery.ListNodeDeclarations, enrollments: codes,
	}, node, full)
	if err != nil {
		h.writeNodeDeleteError(w, now, node, err)
		return
	}
	night, found, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		h.writeInternalError(w, now, "read the open night for a node delete preview", err)
		return
	}
	delay, err := h.deps.WeatherDelay.GetWeatherDelayState(ctx)
	if err != nil {
		h.writeInternalError(w, now, "read the weather delay for a node delete preview", err)
		return
	}
	resp := v1.NodeDeletePreviewResponse{
		ServerTime: formatTime(now), NodeID: node, Fingerprint: plan.fingerprint(),
		Summary:       nodeDeleteSummary(plan, full),
		BlockedReason: nodeDeleteBlocked(plan, night, found, delay.Active, h.nodeDeletePlaying(ctx, now, node)),
		Objects:       make([]v1.NodeDeleteObject, 0, len(plan.entries)), ShowsWithoutAudioNode: append([]v1.NodeDeleteShow{}, plan.shows...),
	}
	for _, e := range plan.entries {
		resp.Objects = append(resp.Objects, e.object)
	}
	jsonWrite(w, resp)
}

func nodeDeleteSummary(plan nodeDeletePlan, full bool) string {
	deleted, changed := 0, 0
	for _, e := range plan.entries {
		switch e.object.Outcome {
		case v1.NodeDeleteOutcomeDeleted:
			deleted++
		case v1.NodeDeleteOutcomeChanged:
			changed++
		}
	}
	what := "Deleting the audio settings of " + plan.node
	if full {
		what = "Deleting " + plan.node
	}
	return fmt.Sprintf("%s removes %s and changes %s.", what, countOf(deleted, "item"), countOf(changed, "other"))
}

func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// decodeAudioNodeDeleteBody reads the confirm body with its optional
// preview fingerprint.
func decodeAudioNodeDeleteBody(r *http.Request) (v1.AudioNodeDeleteRequest, *v1.Problem) {
	var req v1.AudioNodeDeleteRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxConfigDeleteRequestBodyBytes+1)).Decode(&req); err != nil {
		p := invalidParameterProblem(`request body must be JSON matching {"confirm":true}`)
		return req, &p
	}
	if !req.Confirm {
		p := invalidParameterProblem(
			"Deleting needs a body of {\"confirm\":true}. Send it to confirm the delete.")
		return req, &p
	}
	return req, nil
}

// deleteNode carries out the plan for node in one transaction with one audit
// entry. check runs first, inside the same transaction.
func (h *handlers) deleteNode(r *http.Request, now time.Time, node string, full bool, fingerprint, auditAction, auditTarget string, check func(ctx context.Context, tx *store.Tx) error) error {
	ac := authFromContext(r.Context())
	// Read before the transaction, this covers a delay that could not be stored.
	delay, _ := h.deps.WeatherDelay.GetWeatherDelayState(r.Context())
	playing := h.nodeDeletePlaying(r.Context(), now, node)
	codes, err := h.pendingEnrollments(r.Context(), now, node)
	if err != nil {
		return err
	}
	var plan nodeDeletePlan
	err = h.deps.Identity.AuditedWrite(r.Context(), func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		if check != nil {
			if err := check(ctx, tx); err != nil {
				return identity.AuditEntry{}, err
			}
		}
		var err error
		if plan, err = planNodeDelete(ctx, nodeDeleteTxSource(tx, codes), node, full); err != nil {
			return identity.AuditEntry{}, err
		}
		night, found, err := tx.GetCurrentNightSession(ctx)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		stored, err := tx.GetWeatherDelayState(ctx)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		if reason := nodeDeleteBlocked(plan, night, found, delay.Active || stored.Active, playing); reason != "" {
			return identity.AuditEntry{}, &errNodeDeleteRefused{title: "Delete refused", detail: reason}
		}
		if fingerprint != "" && fingerprint != plan.fingerprint() {
			return identity.AuditEntry{}, &errNodeDeleteRefused{
				title:  "The list has changed",
				detail: "Something changed since the list was shown, so nothing was deleted. Read the new list, then delete again.",
			}
		}
		changed, err := applyNodeDelete(ctx, tx, plan, ac)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		return identity.AuditEntry{
			Timestamp: now, PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
			Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: h.clientAddr(r),
			Action: auditAction, Target: auditTarget,
			Params: map[string]any{"objects": changed}, Kind: identity.AuditAdmin,
		}, nil
	})
	if err != nil {
		return err
	}
	if plan.changesShow() {
		h.pushFPPConnectToNodesExcept(r.Context(), now, node)
		h.notifyStreamNow()
	}
	return nil
}

// applyNodeDelete writes plan and returns what the audit entry lists.
func applyNodeDelete(ctx context.Context, tx *store.Tx, plan nodeDeletePlan, ac authContext) ([]map[string]any, error) {
	var changed []map[string]any
	for _, e := range plan.entries {
		kind, id, revision := e.object.Kind, e.object.ID, e.revision
		var err error
		switch {
		case e.object.Outcome == v1.NodeDeleteOutcomeKept:
			continue
		case kind == nodeDeclarationObjectKind:
			err = tx.DeleteNodeDeclaration(ctx, id)
		case e.object.Outcome == v1.NodeDeleteOutcomeDeleted:
			_, err = tx.TombstoneConfigObject(ctx, kind, id)
		default:
			revision++
			if _, err = tx.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
				Kind: kind, ObjectID: id, Revision: revision, PayloadJSON: e.payload,
				CreatedByPrincipalID: ac.result.Principal.ID, CreatedByPrincipalName: ac.result.Principal.Name,
				Source: "api",
			}); err == nil {
				_, err = tx.ActivateConfigRevision(ctx, kind, id, revision)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("delete node %s: write %s/%s: %w", plan.node, kind, id, err)
		}
		changed = append(changed, map[string]any{"kind": kind, "id": id, "outcome": e.object.Outcome, "revision": revision})
	}
	return changed, nil
}

// writeNodeDeleteError answers a failed preview or delete of node.
func (h *handlers) writeNodeDeleteError(w http.ResponseWriter, now time.Time, node string, err error) {
	conflict := func(title, detail string) {
		writeProblem(w, h.logger, now, v1.Problem{Type: ProblemTypeConflict, Title: title, Status: http.StatusConflict, Detail: detail})
	}
	var refused *errNodeDeleteRefused
	var unreadable *errStoredObjectUnreadable
	var unsaveable *errNodeDeleteUnsaveable
	switch {
	case errors.Is(err, store.ErrNodeDeclarationNotFound):
		writeProblem(w, h.logger, now, resourceNotFoundProblem("Node "+node+" is not declared. Reload the list and check the id."))
	case errors.As(err, &refused):
		conflict(refused.title, refused.detail)
	case errors.As(err, &unreadable):
		h.logWarn("a stored object naming a node cannot be read", "node_id", node, "error", err)
		conflict("Delete refused", "Not deleted: "+unreadable.name+" names "+node+" but cannot be read. Save it again or delete it, then try again.")
	case errors.As(err, &unsaveable):
		h.logWarn("a node delete would leave an object invalid", "node_id", node, "error", err)
		conflict("Delete refused", "Not deleted: "+unsaveable.name+" could not be saved without "+node+". Change it to use another node, then try again.")
	case h.writeConfigDeleteResponse(w, now, config.AudioNodeConfigKind, node, err):
	default:
		h.writeInternalError(w, now, "delete node "+node, err)
	}
}
