package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fppconnectpush"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

const (
	nodeDeleteNightOpenReason = "A night is open and still uses the settings it started with. End the night, then delete."
	nodeDeleteDelayReason     = "A weather delay is active. Resume before deleting."
)

// errNodeDeleteRefused refuses a delete for what is running now, or because
// it would no longer do what the caller's preview showed.
type errNodeDeleteRefused struct{ title, detail string }

func (e *errNodeDeleteRefused) Error() string { return e.detail }

func nodeDeleteTxSource(tx *store.Tx) nodeDeleteSource {
	return nodeDeleteSource{config: tx, assets: tx, declarations: tx.ListNodeDeclarations}
}

// nodeDeleteBlocked says why a delete cannot run now, or "". An open night
// runs on the definition revision it was opened with, which a delete cannot
// change, and reads its shows and playlists live.
func nodeDeleteBlocked(plan nodeDeletePlan, night store.NightSessionRecord, nightFound bool, delayActive bool) string {
	switch {
	case !plan.changesConfig():
		return ""
	case delayActive:
		return nodeDeleteDelayReason
	case nightFound && night.State != nightStateStopped:
		return nodeDeleteNightOpenReason
	}
	return ""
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
	plan, err := planNodeDelete(ctx, nodeDeleteSource{
		config: h.deps.Config, assets: h.deps.Assets, declarations: h.deps.Discovery.ListNodeDeclarations,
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
		BlockedReason: nodeDeleteBlocked(plan, night, found, delay.Active),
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
	var plan nodeDeletePlan
	err := h.deps.Identity.AuditedWrite(r.Context(), func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		if check != nil {
			if err := check(ctx, tx); err != nil {
				return identity.AuditEntry{}, err
			}
		}
		var err error
		if plan, err = planNodeDelete(ctx, nodeDeleteTxSource(tx), node, full); err != nil {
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
		if reason := nodeDeleteBlocked(plan, night, found, delay.Active || stored.Active); reason != "" {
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
		h.pushFPPConnectToOtherNodes(r.Context(), now, node)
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

// pushFPPConnectToOtherNodes is [handlers.pushFPPConnectToAllNodes] without
// the deleted node, which is sent nothing new.
func (h *handlers) pushFPPConnectToOtherNodes(ctx context.Context, now time.Time, deleted string) {
	if h.deps.Nodes == nil {
		return
	}
	views, err := h.deps.Nodes.Snapshot(ctx, now)
	if err != nil {
		h.logWarn("failed to list nodes for fppconnect config push", "error", err)
		return
	}
	detached := context.WithoutCancel(ctx)
	for _, nv := range views {
		if nv.NodeID != deleted {
			go fppconnectpush.BestEffort(detached, h.deps.Config, h.deps.RenderPublisher, h.now, nv.NodeID, h.logger, h.deps.FPPConnectStatus)
		}
	}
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
