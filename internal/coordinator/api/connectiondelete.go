package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// connectionKind is one of the two kinds that store every connection as one
// entry of a single list object.
type connectionKind struct {
	kind, objectID, listKey, source string
	// noun is what an operator calls one entry.
	noun  string
	users func(ctx context.Context, tx *store.Tx, id string) ([]connectionUser, error)
}

// connectionUser is one stored object that names a connection.
type connectionUser struct{ noun, name string }

func (u connectionUser) String() string { return u.noun + " " + u.name }

type errConnectionInUse struct{ users []connectionUser }

func (e *errConnectionInUse) Error() string {
	return fmt.Sprintf("connection is still used by %d stored objects", len(e.users))
}

func connectionInUseProblem(noun, id string, users []connectionUser) v1.Problem {
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, u.String())
	}
	list := names[0]
	if last := len(names) - 1; last > 0 {
		list = strings.Join(names[:last], ", ") + " and " + names[last]
	}
	return v1.Problem{
		Type:   ProblemTypeConflict,
		Title:  "Delete refused: this connection is still in use",
		Status: http.StatusConflict,
		Detail: fmt.Sprintf("Not deleted: %s %s is still used by %s. Change or remove each of those, then try again.", noun, id, list),
	}
}

// handleDeleteFPPEndpoint serves DELETE /api/v1/config/fpp.endpoints/{id}.
func (h *handlers) handleDeleteFPPEndpoint(w http.ResponseWriter, r *http.Request) {
	if h.deps.FPPEndpointsEnvVarSet {
		problem := fppEndpointsEnvVarSetProblem()
		if h.deps.FPPEndpointsMigrationDeferred {
			problem = fppEndpointsMigrationDeferredProblem()
		}
		writeProblem(w, h.logger, h.now(), problem)
		return
	}
	rev, obj, ok := h.deleteConnection(w, r, connectionKind{
		kind: config.FPPEndpointsConfigKind, objectID: config.FPPEndpointsConfigObjectID,
		listKey: "endpoints", source: config.FPPEndpointsSourceAPI, noun: "FPP", users: h.fppEndpointUsers,
	})
	if !ok {
		return
	}
	endpoints, err := config.DecodeFPPEndpointsPayload(rev.PayloadJSON)
	if err != nil {
		h.writeInternalError(w, h.now(), "decode fpp.endpoints config payload", err)
		return
	}
	jsonWrite(w, mapFPPEndpointsConfigResponse(h.now(), rev, obj, endpoints))
}

// handleDeleteResolumeInstance serves DELETE
// /api/v1/config/resolume.instances/{id}.
func (h *handlers) handleDeleteResolumeInstance(w http.ResponseWriter, r *http.Request) {
	if h.deps.ResolumeInstancesEnvVarSet {
		problem := resolumeInstancesEnvVarSetProblem()
		if h.deps.ResolumeInstancesMigrationDeferred {
			problem = resolumeInstancesMigrationDeferredProblem()
		}
		writeProblem(w, h.logger, h.now(), problem)
		return
	}
	rev, obj, ok := h.deleteConnection(w, r, connectionKind{
		kind: config.ResolumeInstancesConfigKind, objectID: config.ResolumeInstancesConfigObjectID,
		listKey: "instances", source: config.ResolumeInstancesSourceAPI, noun: "Resolume", users: resolumeInstanceUsers,
	})
	if !ok {
		return
	}
	instances, err := config.DecodeResolumeInstancesPayload(rev.PayloadJSON)
	if err != nil {
		h.writeInternalError(w, h.now(), "decode resolume.instances config payload", err)
		return
	}
	jsonWrite(w, mapResolumeInstancesConfigResponse(h.now(), rev, obj, instances))
}

// deleteConnection writes a new revision of ck's list without the entry the
// path names. The read, the in-use check and the write share one
// transaction. ok is false when it has already written a refusal.
func (h *handlers) deleteConnection(w http.ResponseWriter, r *http.Request, ck connectionKind) (rev store.ConfigRevisionRecord, obj store.ConfigObjectRecord, ok bool) {
	now := h.now()
	ac := authFromContext(r.Context())
	id := r.PathValue("id")

	precondition, problem := parseDeleteRevisionPrecondition(r)
	if problem == nil {
		problem = decodeConfigDeleteConfirmBody(r)
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return rev, obj, false
	}

	err := h.deps.Identity.AuditedWrite(r.Context(), func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		current, err := tx.GetConfigObject(ctx, ck.kind, ck.objectID)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		if current.CurrentRevision == 0 {
			return identity.AuditEntry{}, store.ErrConfigObjectNotFound
		}
		stored, err := tx.GetConfigRevision(ctx, ck.kind, ck.objectID, current.CurrentRevision)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		payloadJSON, found, err := withoutListEntry(stored.PayloadJSON, ck.listKey, id)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		if !found {
			return identity.AuditEntry{}, store.ErrConfigObjectNotFound
		}
		if err := checkRevisionPrecondition(ck.kind, ck.objectID, precondition, current.CurrentRevision, false); err != nil {
			return identity.AuditEntry{}, err
		}
		users, err := ck.users(ctx, tx, id)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		if len(users) > 0 {
			return identity.AuditEntry{}, &errConnectionInUse{users: users}
		}

		next := current.CurrentRevision + 1
		if rev, err = tx.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
			Kind: ck.kind, ObjectID: ck.objectID, Revision: next, PayloadJSON: payloadJSON,
			CreatedByPrincipalID: ac.result.Principal.ID, CreatedByPrincipalName: ac.result.Principal.Name,
			Source: ck.source,
		}); err != nil {
			return identity.AuditEntry{}, err
		}
		if obj, err = tx.ActivateConfigRevision(ctx, ck.kind, ck.objectID, next); err != nil {
			return identity.AuditEntry{}, err
		}
		return identity.AuditEntry{
			Timestamp: now, PrincipalID: ac.result.Principal.ID, PrincipalName: ac.result.Principal.Name,
			Form: ac.result.Form, CredentialID: ac.result.CredentialID, ClientAddr: h.clientAddr(r),
			Action: "config.delete", Target: ck.kind + "/" + id,
			Params: map[string]any{"revision": next}, Kind: identity.AuditAdmin,
		}, nil
	})

	var conflict *errConfigRevisionPreconditionFailed
	var inUse *errConnectionInUse
	switch {
	case err == nil:
		return rev, obj, true
	case errors.Is(err, store.ErrConfigObjectNotFound):
		writeProblem(w, h.logger, now, resourceNotFoundProblem(
			fmt.Sprintf("No %s connection is saved with the id %s. Reload the list and check the id.", ck.noun, id)))
	case errors.As(err, &conflict):
		writeProblem(w, h.logger, now, configRevisionConflictProblem(conflict))
	case errors.As(err, &inUse):
		writeProblem(w, h.logger, now, connectionInUseProblem(ck.noun, id, inUse.users))
	default:
		h.writeInternalError(w, now, "delete "+ck.kind+" entry", err)
	}
	return rev, obj, false
}

// withoutListEntry drops the entry whose "id" is id from payloadJSON's
// listKey array. Every other entry keeps its stored bytes.
func withoutListEntry(payloadJSON, listKey, id string) (string, bool, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payloadJSON), &top); err != nil {
		return "", false, fmt.Errorf("decode stored connection list: %w", err)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(top[listKey], &entries); err != nil {
		return "", false, fmt.Errorf("decode stored connection list: %w", err)
	}
	kept := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		var head struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(entry, &head); err != nil {
			return "", false, fmt.Errorf("decode stored connection: %w", err)
		}
		if head.ID != id {
			kept = append(kept, entry)
		}
	}
	list, err := json.Marshal(kept)
	if err != nil {
		return "", false, err
	}
	top[listKey] = list
	out, err := json.Marshal(top)
	return string(out), len(kept) < len(entries), err
}

// eachCurrentPayload calls visit with the id and current payload of every
// live object of kind. A payload that cannot be decoded is an error, so a
// delete never goes ahead on an incomplete check.
func eachCurrentPayload[P any](ctx context.Context, tx *store.Tx, kind string, visit func(id string, payload P)) error {
	objs, err := tx.ListConfigObjects(ctx, kind)
	if err != nil {
		return err
	}
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := tx.GetConfigRevision(ctx, kind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return err
		}
		var payload P
		if err := json.Unmarshal([]byte(rev.PayloadJSON), &payload); err != nil {
			return fmt.Errorf("decode %s %s: %w", kind, obj.ID, err)
		}
		visit(obj.ID, payload)
	}
	return nil
}

func nameOr(name, id string) string {
	if name == "" {
		return id
	}
	return name
}

// connectionUsersInCommonKinds finds the shows, actions and weather delay
// power groups that use a connection. Both connection kinds share them.
func connectionUsersInCommonKinds(ctx context.Context, tx *store.Tx, id string,
	inShow func(config.ShowPayload) *[]string, inAction func(config.ShowActionTarget) bool, inGroup func(config.WeatherDelayPowerGroupPayload) []string,
) ([]connectionUser, error) {
	var users []connectionUser
	if err := eachCurrentPayload(ctx, tx, config.ShowConfigKind, func(objID string, p config.ShowPayload) {
		if ids := inShow(p); ids != nil && slices.Contains(*ids, id) {
			users = append(users, connectionUser{configKindNoun(config.ShowConfigKind), nameOr(p.Name, objID)})
		}
	}); err != nil {
		return nil, err
	}
	if err := eachCurrentPayload(ctx, tx, config.ShowActionConfigKind, func(objID string, p config.ShowActionPayload) {
		if inAction(p.Target) {
			users = append(users, connectionUser{configKindNoun(config.ShowActionConfigKind), nameOr(p.Label, objID)})
		}
	}); err != nil {
		return nil, err
	}
	err := eachCurrentPayload(ctx, tx, config.ShowWeatherDelayConfigKind, func(_ string, p config.WeatherDelayPayload) {
		for _, group := range p.PowerGroups {
			if slices.Contains(inGroup(group), id) {
				users = append(users, connectionUser{"weather delay power group", nameOr(group.Label, group.ID)})
			}
		}
	})
	return users, err
}

// fppEndpointUsers lists what still names FPP id. An event feed host counts:
// the coordinator refuses to start with a host whose FPP is not configured.
func (h *handlers) fppEndpointUsers(ctx context.Context, tx *store.Tx, id string) ([]connectionUser, error) {
	users, err := connectionUsersInCommonKinds(ctx, tx, id,
		func(p config.ShowPayload) *[]string { return p.FPPInstances },
		func(t config.ShowActionTarget) bool {
			return t.Integration == config.ShowActionIntegrationFPP && t.InstanceID == id
		},
		func(g config.WeatherDelayPowerGroupPayload) []string { return g.FPPInstanceIDs })
	if err != nil {
		return nil, err
	}
	if err := eachCurrentPayload(ctx, tx, config.NightSessionConfigKind, func(objID string, p config.NightSessionPayload) {
		if p.ShowPlaylist.FPPInstanceID == id || p.Resting.FPPInstanceID == id {
			users = append(users, connectionUser{configKindNoun(config.NightSessionConfigKind), nameOr(p.Label, objID)})
		}
	}); err != nil {
		return nil, err
	}
	hostName, mapped := h.deps.FPPMQTTHostIDs[id]
	if err := eachCurrentPayload(ctx, tx, config.FPPMQTTConfigKind, func(_ string, p config.FPPMQTTPayload) {
		if name, ok := p.Hosts[id]; ok {
			hostName, mapped = name, true
		}
	}); err != nil {
		return nil, err
	}
	if mapped {
		users = append(users, connectionUser{"event feed host", nameOr(hostName, id)})
	}
	return users, nil
}

// resolumeInstanceUsers lists what still uses Resolume instance id. A
// Resolume action names no instance and always means the only one there is.
func resolumeInstanceUsers(ctx context.Context, tx *store.Tx, id string) ([]connectionUser, error) {
	return connectionUsersInCommonKinds(ctx, tx, id,
		func(p config.ShowPayload) *[]string { return p.ResolumeInstances },
		func(t config.ShowActionTarget) bool { return t.Integration == config.ShowActionIntegrationResolume },
		func(g config.WeatherDelayPowerGroupPayload) []string { return g.ResolumeInstanceIDs })
}
