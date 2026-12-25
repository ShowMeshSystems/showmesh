package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// HTTP surface for the show, show.surface, and show.active config kinds
// (internal/coordinator/config's show.go/showsurface.go/showactive.go).
// Reuses showconfig.go's shared helpers (getActiveShowConfigRevision,
// handleGetShowConfigRevisions, writeShowConfigRevision, mapValidationError,
// showConfigObjectNotFoundProblem).
//
// listConfigObjectSummaries (showconfig.go) is NOT reused for "show" or
// "show.surface": it decodes a "label"/"show" JSON key pair that fits
// show.action/show.macro but not these two kinds (ShowPayload has "name",
// no "show"; ShowSurfacePayload has "name", not "label"), which would
// otherwise render every list entry's Label permanently blank. This
// file's own listShowSummaries/listShowSurfaceSummaries decode the
// correct field per kind instead.

// showExists reports whether id names a "show" object with an active
// revision — the showExists callback DecodeShowSurfacePayload/
// DecodeShowActivePayload take.
func (h *handlers) showExists(ctx context.Context) func(id string) bool {
	return func(id string) bool {
		obj, err := h.deps.Config.GetConfigObject(ctx, config.ShowConfigKind, id)
		if err != nil {
			return false
		}
		return obj.CurrentRevision > 0
	}
}

// nodeDeclared reports whether nodeID names a declared node — the
// nodeDeclared callback DecodeShowSurfacePayload takes. Reads the full
// declaration list once per call; DeclarationStore has no single-node
// lookup.
func (h *handlers) nodeDeclared(ctx context.Context) func(nodeID string) bool {
	return func(nodeID string) bool {
		decls, err := h.deps.Discovery.ListNodeDeclarations(ctx)
		if err != nil {
			return false
		}
		for _, d := range decls {
			if d.NodeID == nodeID {
				return true
			}
		}
		return false
	}
}

// audioNodeExists reports whether id names an "audio.node" config object
// with an active revision — the audioNodeExists callback
// DecodeShowCuePayload takes (ADR-045). Mirrors showExists exactly, one
// kind over.
func (h *handlers) audioNodeExists(ctx context.Context) func(id string) bool {
	return func(id string) bool {
		obj, err := h.deps.Config.GetConfigObject(ctx, config.AudioNodeConfigKind, id)
		if err != nil {
			return false
		}
		return obj.CurrentRevision > 0
	}
}

// showAudioNodes reads a "show" object's own audioNodes list — the
// showAudioNodes callback DecodeShowCuePayload, DecodeNightSessionPayload,
// and DecodeShowActionPayload take to validate excludeNodes against
// (ADR-049 decision 10). A show with no active revision, or with no
// audioNodes recorded, reports an empty list, which makes any excludeNodes
// entry refused: there is nothing to exclude from.
func (h *handlers) showAudioNodes(ctx context.Context) func(show string) []string {
	return func(show string) []string {
		return showAudioNodesFor(ctx, h.deps, show)
	}
}

// showAudioNodesFor is [handlers.showAudioNodes]' own body, reachable
// from a read path that holds only [Dependencies].
func showAudioNodesFor(ctx context.Context, deps Dependencies, show string) []string {
	obj, err := deps.Config.GetConfigObject(ctx, config.ShowConfigKind, show)
	if err != nil || obj.CurrentRevision == 0 {
		return nil
	}
	rev, err := deps.Config.GetConfigRevision(ctx, config.ShowConfigKind, show, obj.CurrentRevision)
	if err != nil {
		return nil
	}
	payload, verr := config.DecodeShowPayload(rev.PayloadJSON, func(string) bool { return true })
	if verr != nil {
		return nil
	}
	return payload.AudioNodes
}

// resolveAudioActionTargetNodes is ADR-049 decision 10's own resolution,
// applied to a show.action audio target: target's own AudioNodeIDs when
// non-empty (explicit), else show's own audioNodes minus
// target.ExcludeNodes, else the installation's default node. Every
// dispatch consumer of a show.action audio target's node list calls this
// rather than reading target.AudioNodeIDs directly, so a target relying on
// the show's own list dispatches to the same nodes readiness and asset
// sync already expect.
func (h *handlers) resolveAudioActionTargetNodes(ctx context.Context, show string, target config.ShowActionTarget) []string {
	if h.deps.AssetManifests == nil {
		return []string(target.AudioNodeIDs)
	}
	showAudioNodes := h.showAudioNodes(ctx)(show)
	defaultNodes, err := assetsync.DefaultAudioNodes(ctx, h.deps.AssetManifests)
	if err != nil {
		return []string(target.AudioNodeIDs)
	}
	resolved, _ := config.ResolveAudioNodes([]string(target.AudioNodeIDs), showAudioNodes, target.ExcludeNodes, defaultNodes)
	return resolved
}

// --- kind "show" ---

// listShowSummaries lists every "show" config object with an active
// revision. Show is set to the object's own id (a show belongs to no
// other show; leaving the field blank would read as "unassigned" rather
// than "not applicable" — CLAUDE.md's own "absent evidence is stated,
// never omitted" rule, applied to a summary field rather than an
// observation).
func (h *handlers) listShowSummaries(ctx context.Context) ([]v1.ConfigObjectSummary, error) {
	objs, err := h.deps.Config.ListConfigObjects(ctx, config.ShowConfigKind)
	if err != nil {
		return nil, fmt.Errorf("list show config objects: %w", err)
	}
	out := make([]v1.ConfigObjectSummary, 0, len(objs))
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := h.deps.Config.GetConfigRevision(ctx, config.ShowConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, fmt.Errorf("get active show config revision for %q: %w", obj.ID, err)
		}
		var head struct {
			Name string `json:"name"`
		}
		if err := jsonUnmarshalStrict(rev.PayloadJSON, &head); err != nil {
			return nil, fmt.Errorf("decode show config payload head for %q: %w", obj.ID, err)
		}
		out = append(out, v1.ConfigObjectSummary{
			ID: obj.ID, Label: head.Name, Show: obj.ID,
			CurrentRevision: obj.CurrentRevision, UpdatedAt: formatTime(obj.UpdatedAt),
		})
	}
	return out, nil
}

func (h *handlers) handleListShows(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	if r.URL.Query().Has("node") {
		writeProblem(w, h.logger, now, unsupportedNodeFilterProblem(config.ShowConfigKind))
		return
	}
	objs, err := h.listShowSummaries(r.Context())
	if err != nil {
		h.writeInternalError(w, now, "list show config objects", err)
		return
	}
	jsonWrite(w, v1.ConfigObjectsListResponse{ServerTime: formatTime(now), Kind: config.ShowConfigKind, Objects: objs})
}

func (h *handlers) handleGetShow(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	rev, obj, problem, err := h.getActiveShowConfigRevision(r.Context(), config.ShowConfigKind, id)
	if err != nil {
		h.writeInternalError(w, now, "get active show config revision", err)
		return
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	var payload config.ShowPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		h.writeInternalError(w, now, "decode show config payload", err)
		return
	}
	jsonWrite(w, mapShowConfigResponse(now, rev, obj, payload))
}

func (h *handlers) handlePutShow(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ac := authFromContext(r.Context())
	id := r.PathValue("id")
	if verr := config.ValidateShowObjectID("show id", id); verr != nil {
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}
	precondition, problem := parseRevisionPrecondition(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxShowConfigRequestBodyBytes+1))
	if err != nil {
		h.writeInternalError(w, now, "read show request body", err)
		return
	}
	if len(raw) > maxShowConfigRequestBodyBytes {
		writeProblem(w, h.logger, now, invalidParameterProblem("request body exceeds the maximum accepted size"))
		return
	}

	payload, verr := config.DecodeShowPayload(string(raw), h.audioNodeExists(r.Context()))
	if verr != nil {
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}

	payloadJSON, err := config.EncodeShowPayload(payload)
	if err != nil {
		h.writeInternalError(w, now, "encode show config payload", err)
		return
	}

	activated, nextRevisionNo, writeErr := h.writeShowConfigRevision(r, now, ac, config.ShowConfigKind, id, payloadJSON, precondition,
		map[string]any{"name": payload.Name})
	if writeErr != nil {
		var conflict *errConfigRevisionPreconditionFailed
		if errors.As(writeErr, &conflict) {
			writeProblem(w, h.logger, now, configRevisionConflictProblem(conflict))
			return
		}
		h.writeInternalError(w, now, "write show config revision", writeErr)
		return
	}

	// ADR-044 decision 5: a show's display name feeds every node's pushed
	// showNames list and, for whichever node currently has this show
	// active, its activeShow field too: push every known node rather
	// than tracking which ones actually reference this show id.
	h.pushFPPConnectToAllNodes(r.Context(), now)

	// SAME RULE, TWO CALL SITES: a change to which instances take part in
	// a show, and a change to WHICH show is active, both change every
	// rendered instance's showParticipation. Neither is discoverable from
	// a config revision alone, so each write says so here. The other call
	// site is handlePutShowActive below; if one of them is deleted as
	// redundant the other stops covering its own case.
	h.notifyStreamNow()

	jsonWrite(w, mapShowConfigResponse(now, activated, store.ConfigObjectRecord{
		Kind: config.ShowConfigKind, ID: id, CurrentRevision: nextRevisionNo, UpdatedAt: now,
	}, payload))
}

func (h *handlers) handleGetShowRevisions(w http.ResponseWriter, r *http.Request) {
	h.handleGetShowConfigRevisions(w, r, config.ShowConfigKind)
}

// refuseShowIfActive is handleDeleteShow's own refuseIfActive
// (showconfig.go's deleteConfigObjectRevision): show.active is the one
// live "what is running now" pointer a show participates in, so deleting
// the show it currently names is refused rather than left dangling. Every
// OTHER reference to a show id (show.surface, show.action, show.macro,
// show.cue, show.playlist, night.session, all namespaced under a show)
// is an ordinary configuration reference, not a live selector, and is not
// checked here: deleting a show does not cascade to them, and each of
// those kinds already resolves its own "show" field through showExists
// (GetConfigObject, tombstone-filtered) wherever that matters.
func (h *handlers) refuseShowIfActive(showID string) func(ctx context.Context, tx *store.Tx) error {
	return func(ctx context.Context, tx *store.Tx) error {
		obj, err := tx.GetConfigObject(ctx, config.ShowActiveConfigKind, config.ShowActiveObjectID)
		if errors.Is(err, store.ErrConfigObjectNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if obj.CurrentRevision == 0 {
			return nil
		}
		rev, err := tx.GetConfigRevision(ctx, config.ShowActiveConfigKind, config.ShowActiveObjectID, obj.CurrentRevision)
		if err != nil {
			return err
		}
		var payload config.ShowActivePayload
		if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
			return err
		}
		if payload.Show != showID {
			return nil
		}
		return &errConfigObjectCurrentlyActive{kind: config.ShowConfigKind, id: showID, activeKind: config.ShowActiveConfigKind,
			detail: fmt.Sprintf("The show %s is the active show. Choose another show first, then delete this one.", showID)}
	}
}

// handleDeleteShow serves DELETE /api/v1/config/show/{id}: a tombstone,
// not a hard delete, and not a cascade. show.surface, show.action,
// show.macro, show.cue, show.playlist, and night.session objects
// namespaced under this show are left in place, now naming a tombstoned
// show id; each already resolves "show" through showExists wherever a
// write depends on it, so the gap is visible there, never a crash.
func (h *handlers) handleDeleteShow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.handleDeleteShowConfigObject(w, r, config.ShowConfigKind, h.refuseShowIfActive(id))
}

func mapShowConfigResponse(now time.Time, rev store.ConfigRevisionRecord, obj store.ConfigObjectRecord, p config.ShowPayload) v1.ShowConfigResponse {
	return v1.ShowConfigResponse{
		ServerTime: formatTime(now), Kind: config.ShowConfigKind, ID: obj.ID, Revision: rev.Revision,
		Payload: v1.ConfigShow{
			Name: p.Name, Notes: p.Notes,
			FPPInstances: p.FPPInstances, ResolumeInstances: p.ResolumeInstances,
		},
		UpdatedAt:              formatTime(obj.UpdatedAt),
		CreatedByPrincipalID:   nonEmptyStrPtr(rev.CreatedByPrincipalID),
		CreatedByPrincipalName: nonEmptyStrPtr(rev.CreatedByPrincipalName),
		Source:                 rev.Source,
	}
}

// --- kind "show.surface" ---

// listShowSurfaceSummaries lists every "show.surface" config object with
// an active revision, optionally narrowed to those whose "show" field
// equals showFilter and/or whose "node" field equals nodeFilter (empty
// means no filter on that axis; both may be set at once).
//
// The node filter exists so a client that only wants "which surfaces are
// assigned to this node" (RenderSurfacePanel.tsx) never has to fetch every
// candidate's full payload just to read payload.node — the review of PR
// #14 found exactly that fan-out costing one HTTP call per configured
// surface. Filtering here, against the same per-object decode the show
// filter already does, keeps that a single list call regardless of how
// many surfaces are configured.
func (h *handlers) listShowSurfaceSummaries(ctx context.Context, showFilter, nodeFilter string) ([]v1.ConfigObjectSummary, error) {
	objs, err := h.deps.Config.ListConfigObjects(ctx, config.ShowSurfaceConfigKind)
	if err != nil {
		return nil, fmt.Errorf("list show.surface config objects: %w", err)
	}
	out := make([]v1.ConfigObjectSummary, 0, len(objs))
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := h.deps.Config.GetConfigRevision(ctx, config.ShowSurfaceConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, fmt.Errorf("get active show.surface config revision for %q: %w", obj.ID, err)
		}
		var head struct {
			Show string `json:"show"`
			Name string `json:"name"`
			Node string `json:"node"`
		}
		if err := jsonUnmarshalStrict(rev.PayloadJSON, &head); err != nil {
			return nil, fmt.Errorf("decode show.surface config payload head for %q: %w", obj.ID, err)
		}
		if showFilter != "" && head.Show != showFilter {
			continue
		}
		if nodeFilter != "" && head.Node != nodeFilter {
			continue
		}
		out = append(out, v1.ConfigObjectSummary{
			ID: obj.ID, Label: head.Name, Show: head.Show,
			CurrentRevision: obj.CurrentRevision, UpdatedAt: formatTime(obj.UpdatedAt),
		})
	}
	return out, nil
}

func (h *handlers) handleListShowSurfaces(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	showFilter := r.URL.Query().Get("show")
	nodeFilter := r.URL.Query().Get("node")
	objs, err := h.listShowSurfaceSummaries(r.Context(), showFilter, nodeFilter)
	if err != nil {
		h.writeInternalError(w, now, "list show.surface config objects", err)
		return
	}
	jsonWrite(w, v1.ConfigObjectsListResponse{ServerTime: formatTime(now), Kind: config.ShowSurfaceConfigKind, Objects: objs})
}

func (h *handlers) handleGetShowSurface(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	rev, obj, problem, err := h.getActiveShowConfigRevision(r.Context(), config.ShowSurfaceConfigKind, id)
	if err != nil {
		h.writeInternalError(w, now, "get active show.surface config revision", err)
		return
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	var payload config.ShowSurfacePayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		h.writeInternalError(w, now, "decode show.surface config payload", err)
		return
	}
	jsonWrite(w, mapShowSurfaceConfigResponse(now, rev, obj, payload))
}

// previousShowSurface is what a show.surface PUT replaced. payload is nil
// when nothing was stored or the stored payload no longer decodes.
type previousShowSurface struct {
	node    string
	hasNode bool
	payload *config.ShowSurfacePayload
}

// readPreviousShowSurface reads surface id's active revision through reader.
// It never fails a save: a real read failure is logged and reads as nothing
// stored, which skips the vacated-node push and the re-apply.
func (h *handlers) readPreviousShowSurface(ctx context.Context, reader configRevisionReader, id string) previousShowSurface {
	obj, err := reader.GetConfigObject(ctx, config.ShowSurfaceConfigKind, id)
	switch {
	case errors.Is(err, store.ErrConfigObjectNotFound):
		return previousShowSurface{}
	case err != nil:
		h.logWarn("failed to read show.surface's previous node before a write; a node this surface may be moving away from will not be pushed", "surface_id", id, "error", err)
		return previousShowSurface{}
	case obj.CurrentRevision == 0:
		return previousShowSurface{}
	}
	rev, err := reader.GetConfigRevision(ctx, config.ShowSurfaceConfigKind, id, obj.CurrentRevision)
	if err != nil {
		h.logWarn("failed to read show.surface's previous revision before a write; a node this surface may be moving away from will not be pushed", "surface_id", id, "error", err)
		return previousShowSurface{}
	}
	var head struct {
		Node string `json:"node"`
	}
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &head); err != nil {
		h.logWarn("failed to decode show.surface's previous revision before a write; a node this surface may be moving away from will not be pushed", "surface_id", id, "error", err)
		return previousShowSurface{}
	}
	previous := previousShowSurface{node: head.Node, hasNode: true}
	if payload, verr := config.DecodeShowSurfacePayload(rev.PayloadJSON, alwaysTrue, alwaysTrue); verr == nil {
		previous.payload = &payload
	}
	return previous
}

// surfaceConflictError carries a surface conflict out of the write
// transaction so the handler can answer it as a validation refusal.
type surfaceConflictError struct{ verr *config.ValidationError }

func (e *surfaceConflictError) Error() string { return e.verr.Detail }

// refuseSurfaceConflict compares payload with every other stored surface
// inside the write transaction, so two concurrent saves cannot both pass.
func refuseSurfaceConflict(id string, payload config.ShowSurfacePayload) func(ctx context.Context, tx *store.Tx) error {
	return func(ctx context.Context, tx *store.Tx) error {
		objs, err := tx.ListConfigObjects(ctx, config.ShowSurfaceConfigKind)
		if err != nil {
			return fmt.Errorf("list show.surface config objects: %w", err)
		}
		others := make([]config.OtherShowSurface, 0, len(objs))
		for _, obj := range objs {
			if obj.ID == id || obj.CurrentRevision == 0 {
				continue
			}
			rev, err := tx.GetConfigRevision(ctx, config.ShowSurfaceConfigKind, obj.ID, obj.CurrentRevision)
			if err != nil {
				return fmt.Errorf("get active show.surface config revision for %q: %w", obj.ID, err)
			}
			var other config.ShowSurfacePayload
			if err := jsonUnmarshalStrict(rev.PayloadJSON, &other); err != nil {
				return fmt.Errorf("decode show.surface config payload for %q: %w", obj.ID, err)
			}
			others = append(others, config.OtherShowSurface{ID: obj.ID, Payload: other})
		}
		if verr := config.CheckShowSurfaceConflict(id, payload, others); verr != nil {
			return &surfaceConflictError{verr: verr}
		}
		return nil
	}
}

func (h *handlers) handlePutShowSurface(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ac := authFromContext(r.Context())
	id := r.PathValue("id")
	if verr := config.ValidateShowObjectID("surface id", id); verr != nil {
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}
	precondition, problem := parseRevisionPrecondition(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxShowConfigRequestBodyBytes+1))
	if err != nil {
		h.writeInternalError(w, now, "read show.surface request body", err)
		return
	}
	if len(raw) > maxShowConfigRequestBodyBytes {
		writeProblem(w, h.logger, now, invalidParameterProblem("request body exceeds the maximum accepted size"))
		return
	}

	payload, verr := config.DecodeShowSurfacePayload(string(raw), h.showExists(r.Context()), h.nodeDeclared(r.Context()))
	if verr != nil {
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}

	if problem, err := h.refuseShowChange(r.Context(), config.ShowSurfaceConfigKind, id, payload.Show); err != nil {
		h.writeInternalError(w, now, "check stored show.surface show before write", err)
		return
	} else if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}

	payloadJSON, err := config.EncodeShowSurfacePayload(payload)
	if err != nil {
		h.writeInternalError(w, now, "encode show.surface config payload", err)
		return
	}

	// Only tx may be used in here: the store has one connection, and this
	// write holds it.
	var previous previousShowSurface
	check := func(ctx context.Context, tx *store.Tx) error {
		if err := refuseShowChangeInTx(config.ShowSurfaceConfigKind, id, payload.Show)(ctx, tx); err != nil {
			return err
		}
		previous = h.readPreviousShowSurface(ctx, tx, id)
		return refuseSurfaceConflict(id, payload)(ctx, tx)
	}
	activated, nextRevisionNo, writeErr := h.writeShowConfigRevisionChecked(r, now, ac, config.ShowSurfaceConfigKind, id, payloadJSON, precondition,
		map[string]any{"show": payload.Show, "node": payload.Node}, check)
	if writeErr != nil {
		var conflictErr *surfaceConflictError
		if errors.As(writeErr, &conflictErr) {
			writeProblem(w, h.logger, now, mapValidationError(conflictErr.verr))
			return
		}
		if problem := showScopedSaveProblem(writeErr); problem != nil {
			writeProblem(w, h.logger, now, *problem)
			return
		}
		h.writeInternalError(w, now, "write show.surface config revision", writeErr)
		return
	}

	// ADR-044 decision 5: push the surface's own node, and, if this write
	// moved the surface from a different node, that previous node too:
	// its own channel ranges just lost this surface's contribution.
	h.pushFPPConnectToNode(r.Context(), payload.Node)
	if previous.hasNode && previous.node != payload.Node {
		h.pushFPPConnectToNode(r.Context(), previous.node)
	}
	if previous.payload != nil && previous.node == payload.Node && surfaceRenderGeometryChanged(*previous.payload, payload) {
		h.surfaceReapplyWG.Add(1)
		go func() {
			defer h.surfaceReapplyWG.Done()
			h.reapplyEditedSurface(context.WithoutCancel(r.Context()), now, payload.Node, id, nextRevisionNo)
		}()
	}

	jsonWrite(w, mapShowSurfaceConfigResponse(now, activated, store.ConfigObjectRecord{
		Kind: config.ShowSurfaceConfigKind, ID: id, CurrentRevision: nextRevisionNo, UpdatedAt: now,
	}, payload))
}

func (h *handlers) handleGetShowSurfaceRevisions(w http.ResponseWriter, r *http.Request) {
	h.handleGetShowConfigRevisions(w, r, config.ShowSurfaceConfigKind)
}

// handleDeleteShowSurface serves DELETE /api/v1/config/show.surface/{id}:
// a tombstone. Nothing in this codebase's reference graph names a
// show.surface id from another configuration object (its own references
// run outward, to a show and a declared node, never inward), so there is
// no dangling reference to consider and no live selector to protect.
//
// A committed delete pushes to the node the surface was on, which just lost
// this surface's channel range (ADR-044 decision 5).
func (h *handlers) handleDeleteShowSurface(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var node string
	readNode := func(ctx context.Context, tx *store.Tx) error {
		var err error
		if node, err = storedSurfaceNode(ctx, tx, id); err != nil {
			h.logWarn("failed to read a show.surface's node before deleting it; that node will not be pushed", "surface_id", id, "error", err)
		}
		return nil
	}
	if h.handleDeleteShowConfigObject(w, r, config.ShowSurfaceConfigKind, readNode) && node != "" {
		h.pushFPPConnectToNode(r.Context(), node)
	}
}

// storedSurfaceNode returns the node live surface id is on, or "" when its
// stored revision names none.
func storedSurfaceNode(ctx context.Context, tx *store.Tx, id string) (string, error) {
	obj, err := tx.GetConfigObject(ctx, config.ShowSurfaceConfigKind, id)
	if err != nil {
		return "", err
	}
	if obj.CurrentRevision == 0 {
		return "", nil
	}
	rev, err := tx.GetConfigRevision(ctx, config.ShowSurfaceConfigKind, id, obj.CurrentRevision)
	if err != nil {
		return "", err
	}
	var head struct {
		Node string `json:"node"`
	}
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &head); err != nil {
		return "", err
	}
	return head.Node, nil
}

func mapConfigShowSurfaceOutput(o config.ShowSurfaceOutput) v1.ConfigShowSurfaceOutput {
	out := v1.ConfigShowSurfaceOutput{Transport: o.Transport}
	if o.NDI != nil {
		out.NDI = &v1.ConfigShowSurfaceNDIOutput{SourceName: o.NDI.SourceName, LeadMS: o.NDI.LeadMS}
	}
	if o.HDMI != nil {
		out.HDMI = &v1.ConfigShowSurfaceHDMI{Display: o.HDMI.Display}
	}
	return out
}

func mapShowSurfaceConfigResponse(now time.Time, rev store.ConfigRevisionRecord, obj store.ConfigObjectRecord, p config.ShowSurfacePayload) v1.ShowSurfaceConfigResponse {
	return v1.ShowSurfaceConfigResponse{
		ServerTime: formatTime(now), Kind: config.ShowSurfaceConfigKind, ID: obj.ID, Revision: rev.Revision,
		Payload: v1.ConfigShowSurface{
			Show: p.Show, Name: p.Name, Node: p.Node,
			ChannelRange: v1.ConfigShowSurfaceChannelRange{StartChannel: p.ChannelRange.StartChannel, ChannelCount: p.ChannelRange.ChannelCount},
			Geometry:     v1.ConfigShowSurfaceGeometry{Width: p.Geometry.Width, Height: p.Geometry.Height, PixelFormat: p.Geometry.PixelFormat},
			FrameRate:    p.FrameRate,
			Output:       mapConfigShowSurfaceOutput(p.Output),
		},
		UpdatedAt:              formatTime(obj.UpdatedAt),
		CreatedByPrincipalID:   nonEmptyStrPtr(rev.CreatedByPrincipalID),
		CreatedByPrincipalName: nonEmptyStrPtr(rev.CreatedByPrincipalName),
		Source:                 rev.Source,
	}
}

// --- kind "show.active" (singleton) ---

// handleGetShowActive serves GET /config/show.active: 404
// resourceNotFoundProblem when nothing has ever been activated, matching
// what fpp.endpoints and resolume.composition already answer for "nothing
// configured yet" (TRACK-E-SESSION-SPEC.md section 2.4) — reuses
// getActiveShowConfigRevision (showconfig.go), which already produces that
// 404 for both "no object at all" and "object exists with CurrentRevision
// 0" (store/config.go's documented "declared, nothing active yet" state).
func (h *handlers) handleGetShowActive(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	rev, obj, problem, err := h.getActiveShowConfigRevision(r.Context(), config.ShowActiveConfigKind, config.ShowActiveObjectID)
	if err != nil {
		h.writeInternalError(w, now, "get active show.active config revision", err)
		return
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	var payload config.ShowActivePayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		h.writeInternalError(w, now, "decode show.active config payload", err)
		return
	}
	jsonWrite(w, mapShowActiveConfigResponse(now, rev, obj, payload))
}

// handlePutShowActive serves PUT /config/show.active. The object id is
// always [config.ShowActiveObjectID] — a fixed constant, never taken from
// the request (there is no {id} path segment on this route at all) or from
// the payload's own "show" value, mirroring
// resolumecomposition.go's resolumeCompositionObjectIDConst reasoning:
// deriving a singleton's id from any value an operator can change would
// orphan every stored revision the moment that value changed.
func (h *handlers) handlePutShowActive(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ac := authFromContext(r.Context())
	id := config.ShowActiveObjectID

	precondition, problem := parseRevisionPrecondition(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxShowConfigRequestBodyBytes+1))
	if err != nil {
		h.writeInternalError(w, now, "read show.active request body", err)
		return
	}
	if len(raw) > maxShowConfigRequestBodyBytes {
		writeProblem(w, h.logger, now, invalidParameterProblem("request body exceeds the maximum accepted size"))
		return
	}

	payload, verr := config.DecodeShowActivePayload(string(raw), h.showExists(r.Context()))
	if verr != nil {
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}

	payloadJSON, err := config.EncodeShowActivePayload(payload)
	if err != nil {
		h.writeInternalError(w, now, "encode show.active config payload", err)
		return
	}

	activated, nextRevisionNo, writeErr := h.writeShowConfigRevision(r, now, ac, config.ShowActiveConfigKind, id, payloadJSON, precondition,
		map[string]any{"show": payload.Show})
	if writeErr != nil {
		var conflict *errConfigRevisionPreconditionFailed
		if errors.As(writeErr, &conflict) {
			writeProblem(w, h.logger, now, configRevisionConflictProblem(conflict))
			return
		}
		h.writeInternalError(w, now, "write show.active config revision", writeErr)
		return
	}

	// Every node's expected asset set just changed. Without this the fleet
	// waits out a whole sync interval before anything starts fetching the
	// new show's assets.
	h.deps.AssetSyncNudger.Nudge()

	// ADR-044 decision 5: the active show is part of every node's pushed
	// fppconnect.configure state.
	h.pushFPPConnectToAllNodes(r.Context(), now)

	// Every show-dependent stream payload just changed. Connected clients
	// must be refreshed by the activation itself, not by whatever the
	// hub's next render pass happens to recompute.
	h.notifyStreamHub()

	jsonWrite(w, mapShowActiveConfigResponse(now, activated, store.ConfigObjectRecord{
		Kind: config.ShowActiveConfigKind, ID: id, CurrentRevision: nextRevisionNo, UpdatedAt: now,
	}, payload))
}

// handleGetShowActiveRevisions serves GET /config/show.active/revisions.
// show.active has no {id} path segment (it is a singleton route), so this
// cannot call handleGetShowConfigRevisions (showconfig.go), which reads
// its id from r.PathValue("id") — that would read "" here. This mirrors
// that function's own logic with [config.ShowActiveObjectID] standing in
// for the path value it does not have.
func (h *handlers) handleGetShowActiveRevisions(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	kind := config.ShowActiveConfigKind
	id := config.ShowActiveObjectID

	activeRevision := int64(0)
	obj, err := h.deps.Config.GetConfigObject(r.Context(), kind, id)
	switch {
	case errors.Is(err, store.ErrConfigObjectNotFound):
		// No object at all yet: activeRevision stays 0.
	case err != nil:
		h.writeInternalError(w, now, "get "+kind+" config object", err)
		return
	default:
		activeRevision = obj.CurrentRevision
	}

	revs, err := h.deps.Config.ListConfigRevisions(r.Context(), kind, id)
	if err != nil {
		h.writeInternalError(w, now, "list "+kind+" config revisions", err)
		return
	}

	out := make([]v1.ConfigRevisionMeta, 0, len(revs))
	for i := len(revs) - 1; i >= 0; i-- {
		out = append(out, mapConfigRevisionMeta(revs[i], activeRevision))
	}
	jsonWrite(w, v1.ConfigRevisionsResponse{ServerTime: formatTime(now), Kind: kind, Revisions: out})
}

func mapShowActiveConfigResponse(now time.Time, rev store.ConfigRevisionRecord, obj store.ConfigObjectRecord, p config.ShowActivePayload) v1.ShowActiveConfigResponse {
	return v1.ShowActiveConfigResponse{
		ServerTime: formatTime(now), Kind: config.ShowActiveConfigKind, ID: obj.ID, Revision: rev.Revision,
		Payload:                v1.ConfigShowActive{Show: p.Show},
		UpdatedAt:              formatTime(obj.UpdatedAt),
		CreatedByPrincipalID:   nonEmptyStrPtr(rev.CreatedByPrincipalID),
		CreatedByPrincipalName: nonEmptyStrPtr(rev.CreatedByPrincipalName),
		Source:                 rev.Source,
	}
}

// notifyStreamNow pokes the stream hub, if one is wired, so a write whose
// result is visible in a streamed resource reaches subscribers now instead
// of waiting out the hub's own recompute interval.
func (h *handlers) notifyStreamNow() {
	if h.notifyStream != nil {
		h.notifyStream()
	}
}
