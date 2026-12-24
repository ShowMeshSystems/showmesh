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
	noun string
	// heldDark is true when a weather delay can hold an entry dark.
	heldDark bool
	// users lists what still uses id once the list has left other entries.
	users func(ctx context.Context, tx *store.Tx, id string, left int) ([]connectionUser, error)
}

func (h *handlers) fppConnectionKind() connectionKind {
	return connectionKind{
		kind: config.FPPEndpointsConfigKind, objectID: config.FPPEndpointsConfigObjectID, listKey: "endpoints",
		source: config.FPPEndpointsSourceAPI, noun: "FPP", heldDark: true, users: h.fppEndpointUsers,
	}
}

func resolumeConnectionKind() connectionKind {
	return connectionKind{
		kind: config.ResolumeInstancesConfigKind, objectID: config.ResolumeInstancesConfigObjectID, listKey: "instances",
		source: config.ResolumeInstancesSourceAPI, noun: "Resolume", users: resolumeInstanceUsers,
	}
}

// userGroup is a set of users that a refusal lists together, because the
// operator changes them the same way.
type userGroup struct{ one, many string }

var (
	showUsers         = userGroup{"show", "shows"}
	actionUsers       = userGroup{"action", "actions"}
	orphanActionUsers = userGroup{"action left from a deleted show,", "actions left from deleted shows"}
	powerGroupUsers   = userGroup{"weather delay power group", "weather delay power groups"}
	nightUsers        = userGroup{"night session", "night sessions"}
	openNightUsers    = userGroup{"the open night", "open nights"}
	feedHostUsers     = userGroup{"event feed host", "event feed hosts"}
)

// connectionUser is one stored object that uses a connection.
type connectionUser struct {
	group    userGroup
	name, id string
}

// maxUsersShown is how many users of one group a refusal names.
const maxUsersShown = 3

// errConnectionInUse refuses to take a connection out of its list.
type errConnectionInUse struct {
	noun, id string
	users    []connectionUser
	// unreadable names a stored object that could not be checked.
	unreadable string
	// delayActive is true when the reason is an active weather delay.
	delayActive bool
}

func (e *errConnectionInUse) Error() string {
	return fmt.Sprintf("%s %s cannot be removed: %d users, unreadable %q, weather delay active %t", e.noun, e.id, len(e.users), e.unreadable, e.delayActive)
}

// errStoredObjectUnreadable is a stored payload that cannot be decoded.
type errStoredObjectUnreadable struct {
	name string
	err  error
}

func (e *errStoredObjectUnreadable) Error() string { return "decode " + e.name + ": " + e.err.Error() }
func (e *errStoredObjectUnreadable) Unwrap() error { return e.err }

// problem is the refusal of a delete, or of a list save that drops the entry.
func (e *errConnectionInUse) problem(deleting bool) v1.Problem {
	title, verdict := "Save refused: a removed connection is still in use", "Not saved: the list leaves out "
	if deleting {
		title, verdict = "Delete refused: this connection is still in use", "Not deleted: "
	}
	name := e.noun + " " + e.id
	subject := name + ", which"
	if deleting {
		subject = name
	}
	var detail string
	switch {
	case e.delayActive:
		detail = verdict + subject + " could stay dark after the active weather delay. Press Resume first, then try again."
	case e.unreadable != "":
		remedy := "Save that again or delete it"
		if e.unreadable == openNightUsers.one {
			remedy = "End the open night"
		}
		detail = verdict + subject + " may still be used by " + e.unreadable + ", which cannot be read. " + remedy + ", then try again."
	default:
		detail = verdict + subject + " is still used by " + describeUsers(e.users) + ". " + userRemedy(e.users)
	}
	return v1.Problem{Type: ProblemTypeConflict, Title: title, Status: http.StatusConflict, Detail: detail}
}

func joinWithAnd(parts []string) string {
	last := len(parts) - 1
	if last < 1 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:last], ", ") + " and " + parts[last]
}

// describeUsers names up to maxUsersShown users of each group and counts the rest.
func describeUsers(users []connectionUser) string {
	var order []userGroup
	names := map[userGroup][]string{}
	for _, u := range users {
		if names[u.group] == nil {
			order = append(order, u.group)
		}
		names[u.group] = append(names[u.group], u.name)
	}
	parts := make([]string, 0, len(order))
	for _, group := range order {
		all := names[group]
		if len(all) == 1 {
			parts = append(parts, group.one+" "+all[0])
			continue
		}
		shown := all
		if len(all) > maxUsersShown {
			shown = append(slices.Clone(all[:maxUsersShown]), fmt.Sprintf("%d more", len(all)-maxUsersShown))
		}
		parts = append(parts, fmt.Sprintf("%d %s (%s)", len(all), group.many, joinWithAnd(shown)))
	}
	return joinWithAnd(parts)
}

// userRemedy is the sentence that says what to do about users.
func userRemedy(users []connectionUser) string {
	var orphans []string
	openNight, others := false, false
	for _, u := range users {
		switch u.group {
		case orphanActionUsers:
			orphans = append(orphans, u.id)
		case openNightUsers:
			openNight = true
		default:
			others = true
		}
	}
	var steps []string
	if openNight {
		steps = append(steps, "end the open night")
	}
	if others && (openNight || len(orphans) > 0) {
		steps = append(steps, "change or remove the others")
	} else if others {
		steps = append(steps, "change or remove each of those")
	}
	if len(orphans) == 1 {
		steps = append(steps, "run showmeshctl action delete --confirm "+orphans[0])
	} else if len(orphans) > 1 {
		steps = append(steps, "run showmeshctl action delete --confirm with the id of each action left from a deleted show")
	}
	text := joinWithAnd(steps)
	return strings.ToUpper(text[:1]) + text[1:] + ", then try again."
}

// checkConnectionUnused returns an [errConnectionInUse] while anything still
// needs id. left is how many entries the list keeps without it. delayActive is
// read before the transaction and covers a delay that could not be stored.
func checkConnectionUnused(ctx context.Context, tx *store.Tx, ck connectionKind, id string, left int, delayActive bool) error {
	refusal := &errConnectionInUse{noun: ck.noun, id: id}
	if ck.heldDark {
		rec, err := tx.GetWeatherDelayState(ctx)
		if err != nil {
			return err
		}
		if rec.Active || delayActive {
			refusal.delayActive = true
			return refusal
		}
	}
	users, err := ck.users(ctx, tx, id, left)
	var unreadable *errStoredObjectUnreadable
	if errors.As(err, &unreadable) {
		refusal.unreadable = unreadable.name
		return refusal
	}
	if err != nil {
		return err
	}
	if len(users) > 0 {
		refusal.users = users
		return refusal
	}
	return nil
}

// checkDroppedConnections runs [checkConnectionUnused] for every id in the
// stored list that kept leaves out. A renamed entry counts as dropped. A
// stored list that cannot be read is not checked, so a save can repair it.
func checkDroppedConnections(ctx context.Context, tx *store.Tx, ck connectionKind, currentRevision int64, kept []string, delayActive bool) error {
	if currentRevision == 0 {
		return nil
	}
	stored, err := tx.GetConfigRevision(ctx, ck.kind, ck.objectID, currentRevision)
	if err != nil {
		return err
	}
	var list map[string][]struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(stored.PayloadJSON), &list) != nil {
		return nil
	}
	for _, entry := range list[ck.listKey] {
		if slices.Contains(kept, entry.ID) {
			continue
		}
		if err := checkConnectionUnused(ctx, tx, ck, entry.ID, len(kept), delayActive); err != nil {
			return err
		}
	}
	return nil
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
	rev, obj, ok := h.deleteConnection(w, r, h.fppConnectionKind())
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
	rev, obj, ok := h.deleteConnection(w, r, resolumeConnectionKind())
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

	delayActive, _ := h.weatherDelayActive(r.Context())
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
		payloadJSON, left, found, err := withoutListEntry(stored.PayloadJSON, ck.listKey, id)
		if err != nil {
			return identity.AuditEntry{}, err
		}
		if !found {
			return identity.AuditEntry{}, store.ErrConfigObjectNotFound
		}
		if err := checkRevisionPrecondition(ck.kind, ck.objectID, precondition, current.CurrentRevision, false); err != nil {
			return identity.AuditEntry{}, err
		}
		if err := checkConnectionUnused(ctx, tx, ck, id, left, delayActive); err != nil {
			return identity.AuditEntry{}, err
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
		writeProblem(w, h.logger, now, inUse.problem(true))
	default:
		h.writeInternalError(w, now, "delete "+ck.kind+" entry", err)
	}
	return rev, obj, false
}

// withoutListEntry drops the entry whose "id" is id from payloadJSON's
// listKey array. Every other entry keeps its stored bytes, and left counts them.
func withoutListEntry(payloadJSON, listKey, id string) (out string, left int, found bool, err error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payloadJSON), &top); err != nil {
		return "", 0, false, fmt.Errorf("decode stored connection list: %w", err)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(top[listKey], &entries); err != nil {
		return "", 0, false, fmt.Errorf("decode stored connection list: %w", err)
	}
	kept := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		var head struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(entry, &head); err != nil {
			return "", 0, false, fmt.Errorf("decode stored connection: %w", err)
		}
		if head.ID != id {
			kept = append(kept, entry)
		}
	}
	list, err := json.Marshal(kept)
	if err != nil {
		return "", 0, false, err
	}
	top[listKey] = list
	encoded, err := json.Marshal(top)
	return string(encoded), len(kept), len(kept) < len(entries), err
}

// eachCurrentPayload calls visit with the id and current payload of every
// live object of kind. A payload that cannot be decoded is an
// [errStoredObjectUnreadable], so nothing goes ahead on an incomplete check.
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
			return &errStoredObjectUnreadable{name: storedObjectName(kind, obj.ID), err: err}
		}
		visit(obj.ID, payload)
	}
	return nil
}

func storedObjectName(kind, id string) string {
	switch kind {
	case config.ShowWeatherDelayConfigKind:
		return "the weather delay setting"
	case config.FPPMQTTConfigKind:
		return "the event feed setting"
	}
	return configKindNoun(kind) + " " + id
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
	showNames := map[string]string{}
	if err := eachCurrentPayload(ctx, tx, config.ShowConfigKind, func(objID string, p config.ShowPayload) {
		showNames[objID] = nameOr(p.Name, objID)
		if ids := inShow(p); ids != nil && slices.Contains(*ids, id) {
			users = append(users, connectionUser{showUsers, showNames[objID], objID})
		}
	}); err != nil {
		return nil, err
	}
	if err := eachCurrentPayload(ctx, tx, config.ShowActionConfigKind, func(objID string, p config.ShowActionPayload) {
		if !inAction(p.Target) {
			return
		}
		name := nameOr(p.Label, objID)
		if show, ok := showNames[p.Show]; ok {
			users = append(users, connectionUser{actionUsers, name + " in " + show + " with id " + objID, objID})
		} else {
			users = append(users, connectionUser{orphanActionUsers, name + " with id " + objID, objID})
		}
	}); err != nil {
		return nil, err
	}
	err := eachCurrentPayload(ctx, tx, config.ShowWeatherDelayConfigKind, func(_ string, p config.WeatherDelayPayload) {
		for _, group := range p.PowerGroups {
			if slices.Contains(inGroup(group), id) {
				users = append(users, connectionUser{powerGroupUsers, nameOr(group.Label, group.ID), group.ID})
			}
		}
	})
	return users, err
}

// fppEndpointUsers lists what still names FPP id. An event feed host counts:
// the coordinator refuses to start with a host whose FPP is not configured.
func (h *handlers) fppEndpointUsers(ctx context.Context, tx *store.Tx, id string, _ int) ([]connectionUser, error) {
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
		if nightUsesFPP(p, id) {
			users = append(users, connectionUser{nightUsers, nameOr(p.Label, objID), objID})
		}
	}); err != nil {
		return nil, err
	}
	openNight, err := h.openNightUsingFPP(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	users = append(users, openNight...)
	hostName, mapped := h.deps.FPPMQTTHostIDs[id]
	if err := eachCurrentPayload(ctx, tx, config.FPPMQTTConfigKind, func(_ string, p config.FPPMQTTPayload) {
		if name, ok := p.Hosts[id]; ok {
			hostName, mapped = name, true
		}
	}); err != nil {
		return nil, err
	}
	if mapped {
		users = append(users, connectionUser{feedHostUsers, nameOr(hostName, id), id})
	}
	return users, nil
}

func nightUsesFPP(p config.NightSessionPayload, id string) bool {
	return p.ShowPlaylist.FPPInstanceID == id || p.Resting.FPPInstanceID == id
}

// openNightUsingFPP returns the open night when it uses FPP id. A night runs
// on the definition revision it was opened with, not on the current one.
func (h *handlers) openNightUsingFPP(ctx context.Context, tx *store.Tx, id string) ([]connectionUser, error) {
	rec, ok, err := tx.GetCurrentNightSession(ctx)
	if err != nil || !ok || rec.State == nightStateStopped {
		return nil, err
	}
	payload, err := h.getPinnedNightSessionPayloadTx(ctx, tx, rec)
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &mismatch) {
		return nil, &errStoredObjectUnreadable{name: openNightUsers.one, err: err}
	}
	if err != nil {
		return nil, err
	}
	if !nightUsesFPP(payload, id) {
		return nil, nil
	}
	return []connectionUser{{openNightUsers, nameOr(payload.Label, rec.ConfigObjectID), rec.ConfigObjectID}}, nil
}

// resolumeInstanceUsers lists what still uses Resolume instance id. A
// Resolume action names no instance, so it only needs one to be left.
func resolumeInstanceUsers(ctx context.Context, tx *store.Tx, id string, left int) ([]connectionUser, error) {
	return connectionUsersInCommonKinds(ctx, tx, id,
		func(p config.ShowPayload) *[]string { return p.ResolumeInstances },
		func(t config.ShowActionTarget) bool {
			return left == 0 && t.Integration == config.ShowActionIntegrationResolume
		},
		func(g config.WeatherDelayPowerGroupPayload) []string { return g.ResolumeInstanceIDs })
}
