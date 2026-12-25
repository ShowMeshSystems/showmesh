package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// IntegrationBrokerSource lists the brokers an mqtt show.action may name:
// the built-in broker when this coordinator manages it, then the stored ones.
type IntegrationBrokerSource interface {
	IntegrationBrokers(ctx context.Context) ([]config.IntegrationBroker, error)
	BuiltIn() (config.IntegrationBroker, bool)
	// Notices are the operator's messages about brokers that need attention.
	Notices() []string
	// Notify asks the connections to follow a broker change now.
	Notify()
}

// StaticIntegrationBrokers is a fixed [IntegrationBrokerSource] with no built-in broker.
type StaticIntegrationBrokers []config.IntegrationBroker

func (s StaticIntegrationBrokers) IntegrationBrokers(context.Context) ([]config.IntegrationBroker, error) {
	return s, nil
}
func (StaticIntegrationBrokers) BuiltIn() (config.IntegrationBroker, bool) {
	return config.IntegrationBroker{}, false
}
func (StaticIntegrationBrokers) Notices() []string { return nil }
func (StaticIntegrationBrokers) Notify()           {}

const (
	maxIntegrationBrokerRequestBodyBytes = 16 * 1024
	integrationBrokerEditsBlocked        = "Brokers are set by SHOWMESH_INTEGRATION_BROKERS on the coordinator. Remove it and restart the coordinator to edit them here."
)

func integrationBrokerEditsBlockedProblem() v1.Problem {
	return v1.Problem{
		Type: ProblemTypeConflict, Title: "Broker change refused: SHOWMESH_INTEGRATION_BROKERS is still set",
		Status: http.StatusConflict, Detail: integrationBrokerEditsBlocked,
	}
}

func builtInIntegrationBrokerProblem() v1.Problem {
	return v1.Problem{
		Type: ProblemTypeConflict, Title: "Broker change refused: the built-in broker cannot be changed",
		Status: http.StatusConflict, Detail: "The built-in broker is always listed and cannot be changed or removed.",
	}
}

func mapBuiltInIntegrationBroker(b config.IntegrationBroker) v1.IntegrationBroker {
	return v1.IntegrationBroker{
		ID: b.ID, URL: b.URL, Username: b.Username, PasswordSet: b.Password != "",
		BuiltIn: true, TopicPrefix: b.TopicPrefix, Source: "built-in",
	}
}

func mapStoredIntegrationBroker(rev store.ConfigRevisionRecord, obj store.ConfigObjectRecord, p config.IntegrationBrokerPayload) v1.IntegrationBroker {
	updated := formatTime(obj.UpdatedAt)
	return v1.IntegrationBroker{
		ID: obj.ID, URL: p.URL, Username: p.Username, PasswordSet: p.PasswordSet,
		Revision: rev.Revision, UpdatedAt: &updated,
		CreatedByPrincipalName: nonEmptyStrPtr(rev.CreatedByPrincipalName), Source: rev.Source,
	}
}

func (h *handlers) handleListIntegrationBrokers(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	out := []v1.IntegrationBroker{}
	if b, ok := h.deps.IntegrationBrokers.BuiltIn(); ok {
		out = append(out, mapBuiltInIntegrationBroker(b))
	}
	objs, err := h.deps.Config.ListConfigObjects(r.Context(), config.IntegrationBrokerConfigKind)
	if err != nil {
		h.writeInternalError(w, now, "list integration.broker config objects", err)
		return
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].ID < objs[j].ID })
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := h.deps.Config.GetConfigRevision(r.Context(), config.IntegrationBrokerConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			h.writeInternalError(w, now, "get active integration.broker config revision", err)
			return
		}
		p, err := config.DecodeIntegrationBrokerPayload(rev.PayloadJSON)
		if err != nil {
			h.writeInternalError(w, now, "decode integration.broker config payload", err)
			return
		}
		out = append(out, mapStoredIntegrationBroker(rev, obj, p))
	}
	resp := v1.IntegrationBrokersListResponse{ServerTime: formatTime(now), Brokers: out, Notices: h.deps.IntegrationBrokers.Notices()}
	if resp.Notices == nil {
		resp.Notices = []string{}
	}
	if h.deps.IntegrationBrokersEnvVarSet {
		resp.EditsBlocked = integrationBrokerEditsBlocked
	}
	jsonWrite(w, resp)
}

func (h *handlers) handleGetIntegrationBroker(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	if b, ok := h.deps.IntegrationBrokers.BuiltIn(); ok && id == b.ID {
		jsonWrite(w, v1.IntegrationBrokerResponse{ServerTime: formatTime(now), Broker: mapBuiltInIntegrationBroker(b)})
		return
	}
	cur, err := h.readActivePreviewConfig(r.Context(), config.IntegrationBrokerConfigKind, id)
	if err != nil {
		h.writeInternalError(w, now, "get active integration.broker config revision", err)
		return
	}
	if !cur.ok {
		writeProblem(w, h.logger, now, resourceNotFoundProblem("No broker has this id. Add it first or check the id."))
		return
	}
	p, err := config.DecodeIntegrationBrokerPayload(cur.rev.PayloadJSON)
	if err != nil {
		h.writeInternalError(w, now, "decode integration.broker config payload", err)
		return
	}
	jsonWrite(w, v1.IntegrationBrokerResponse{ServerTime: formatTime(now), Broker: mapStoredIntegrationBroker(cur.rev, cur.obj, p)})
}

func (h *handlers) handleGetIntegrationBrokerRevisions(w http.ResponseWriter, r *http.Request) {
	h.handlePreviewConfigRevisions(w, r, config.IntegrationBrokerConfigKind, r.PathValue("id"))
}

// handlePutIntegrationBroker creates or partly updates a broker. An absent
// field keeps its stored value; a null or empty password clears it.
func (h *handlers) handlePutIntegrationBroker(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	bad := func(msg string) { writeProblem(w, h.logger, now, invalidParameterProblem(msg)) }
	if id == config.BuiltInIntegrationBrokerID {
		writeProblem(w, h.logger, now, builtInIntegrationBrokerProblem())
		return
	}
	if msg := config.IntegrationBrokerIDProblem(id); msg != "" {
		bad(msg)
		return
	}
	if h.deps.IntegrationBrokersEnvVarSet {
		writeProblem(w, h.logger, now, integrationBrokerEditsBlockedProblem())
		return
	}
	precondition, problem := parseRevisionPrecondition(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	top, err := decodePreviewPutBody(io.LimitReader(r.Body, maxIntegrationBrokerRequestBodyBytes+1), "url", "username", "password")
	if err != nil {
		bad(err.Error())
		return
	}
	if problem, err := h.refuseIfMatchWithoutObject(r.Context(), config.IntegrationBrokerConfigKind, id, precondition); err != nil {
		h.writeInternalError(w, now, "check integration.broker precondition", err)
		return
	} else if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	cur, err := h.readActivePreviewConfig(r.Context(), config.IntegrationBrokerConfigKind, id)
	if err != nil {
		h.writeInternalError(w, now, "read integration.broker config", err)
		return
	}
	var next config.IntegrationBrokerPayload
	if cur.ok {
		if next, err = config.DecodeIntegrationBrokerPayload(cur.rev.PayloadJSON); err != nil {
			h.writeInternalError(w, now, "decode integration.broker config payload", err)
			return
		}
	}
	if raw, ok := top["url"]; ok {
		s, err := decodePreviewString(raw, "address")
		if err != nil {
			bad(err.Error())
			return
		}
		next.URL = strings.TrimSpace(s)
	}
	if raw, ok := top["username"]; ok {
		s, err := decodePreviewString(raw, "username")
		if err != nil {
			bad(err.Error())
			return
		}
		next.Username = strings.TrimSpace(s)
	}
	cred := credentialChange{kind: config.IntegrationBrokerConfigKind, id: id, field: config.IntegrationBrokerPasswordCredentialField}
	if raw, ok := top["password"]; ok {
		password := ""
		if !isJSONNull(raw) {
			if password, err = decodePreviewString(raw, "password"); err != nil {
				bad(err.Error())
				return
			}
		}
		cred.apply, cred.set, cred.value = true, password != "", password
		next.PasswordSet = password != ""
	}
	if msg := config.IntegrationBrokerURLProblem(next.URL); msg != "" {
		bad(msg)
		return
	}
	payloadJSON, err := config.EncodeIntegrationBrokerPayload(next)
	if err != nil {
		h.writeInternalError(w, now, "encode integration.broker config payload", err)
		return
	}
	ac := authFromContext(r.Context())
	rec, revNo, err := h.writeShowConfigRevisionChecked(r, now, ac, config.IntegrationBrokerConfigKind, id, payloadJSON, precondition, map[string]any{},
		func(ctx context.Context, tx *store.Tx) error { return cred.run(ctx, tx) })
	if err != nil {
		var conflict *errConfigRevisionPreconditionFailed
		if errors.As(err, &conflict) {
			writeProblem(w, h.logger, now, previewConflictProblem(conflict))
			return
		}
		h.writeInternalError(w, now, "write integration.broker config revision", err)
		return
	}
	h.deps.IntegrationBrokers.Notify()
	obj := previewObjectRecord(config.IntegrationBrokerConfigKind, id, revNo, now)
	jsonWrite(w, v1.IntegrationBrokerResponse{ServerTime: formatTime(now), Broker: mapStoredIntegrationBroker(rec, obj, next)})
}

// errIntegrationBrokerInUse refuses a delete while a stored action or the
// events.mqtt setting still names the broker.
type errIntegrationBrokerInUse struct {
	actions []brokerAction
	events  bool
}

// brokerAction is an action naming a broker; showDeleted means it can no longer be saved.
type brokerAction struct {
	id, show    string
	showDeleted bool
}

func (e *errIntegrationBrokerInUse) Error() string {
	return fmt.Sprintf("integration broker is in use: actions %+v, events.mqtt %t", e.actions, e.events)
}

func (e *errIntegrationBrokerInUse) detail() string {
	var names []string
	deleted := false
	for _, a := range e.actions {
		show := "show " + a.show
		if a.showDeleted {
			show, deleted = "deleted "+show, true
		}
		names = append(names, fmt.Sprintf("%s (%s)", a.id, show))
	}
	users, verb, pronoun := "", "uses", "it"
	switch len(names) {
	case 0:
		return "Not deleted: the Home Assistant event settings still use this broker. Pick another broker there first."
	case 1:
		users = "action " + names[0]
	default:
		users, verb, pronoun = "actions "+strings.Join(names, ", "), "use", "them"
	}
	if e.events {
		users, verb, pronoun = users+" and the Home Assistant event settings", "use", "them"
	}
	next := fmt.Sprintf("Move %s to another broker first.", pronoun)
	switch {
	case deleted && pronoun == "it":
		next = "Run showmeshctl action list, then delete it."
	case deleted:
		next = "Run showmeshctl action list, then move or delete each one."
	}
	return fmt.Sprintf("Not deleted: %s still %s this broker. %s", users, verb, next)
}

// errIntegrationBrokerRemoved refuses a save that names a broker deleted after validation.
type errIntegrationBrokerRemoved struct{ problem v1.Problem }

func (e *errIntegrationBrokerRemoved) Error() string { return e.problem.Detail }

// integrationBrokerRemoved reports a stored broker that has since been deleted.
// The built-in and environment brokers have no stored object and are never removed.
func (h *handlers) integrationBrokerRemoved(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	if h.deps.IntegrationBrokersEnvVarSet || id == "" || id == config.BuiltInIntegrationBrokerID {
		return false, nil
	}
	obj, err := tx.GetConfigObjectIncludingDeleted(ctx, config.IntegrationBrokerConfigKind, id)
	if errors.Is(err, store.ErrConfigObjectNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return obj.DeletedAt != nil, nil
}

// handleDeleteIntegrationBroker removes a broker and its password, and refuses
// while a stored action or the events.mqtt setting still names it.
func (h *handlers) handleDeleteIntegrationBroker(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	if id == config.BuiltInIntegrationBrokerID {
		writeProblem(w, h.logger, now, builtInIntegrationBrokerProblem())
		return
	}
	if h.deps.IntegrationBrokersEnvVarSet {
		writeProblem(w, h.logger, now, integrationBrokerEditsBlockedProblem())
		return
	}
	precondition, problem := parseDeleteRevisionPrecondition(r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	if problem := decodeConfigDeleteConfirmBody(r); problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	refuseIfUsed := func(ctx context.Context, tx *store.Tx) error {
		users, err := actionsNamingBroker(ctx, tx, id)
		if err != nil {
			return err
		}
		events, err := eventsMQTTNamesBroker(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(users) > 0 || events {
			return &errIntegrationBrokerInUse{actions: users, events: events}
		}
		return tx.ClearCredential(ctx, config.IntegrationBrokerConfigKind, id, config.IntegrationBrokerPasswordCredentialField)
	}
	_, err := h.deleteConfigObjectRevision(r, now, authFromContext(r.Context()), config.IntegrationBrokerConfigKind, id, precondition, refuseIfUsed)
	var inUse *errIntegrationBrokerInUse
	if errors.As(err, &inUse) {
		writeProblem(w, h.logger, now, v1.Problem{
			Type: ProblemTypeConflict, Title: "Broker delete refused: this broker is still in use", Status: http.StatusConflict,
			Detail: inUse.detail(),
		})
		return
	}
	if err == nil {
		h.deps.IntegrationBrokers.Notify()
	}
	if h.writeConfigDeleteResponse(w, now, config.IntegrationBrokerConfigKind, id, err) {
		return
	}
	h.writeInternalError(w, now, "delete integration.broker config object", err)
}

// actionsNamingBroker returns the stored mqtt actions whose target names broker.
func actionsNamingBroker(ctx context.Context, tx *store.Tx, brokerID string) ([]brokerAction, error) {
	objs, err := tx.ListConfigObjects(ctx, config.ShowActionConfigKind)
	if err != nil {
		return nil, err
	}
	var users []brokerAction
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := tx.GetConfigRevision(ctx, config.ShowActionConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, err
		}
		payload, err := decodeShowActionPayloadForRead(rev.PayloadJSON)
		if err != nil {
			continue
		}
		if payload.Target.Integration == config.ShowActionIntegrationMQTT && payload.Target.Broker == brokerID {
			_, err := tx.GetConfigObject(ctx, config.ShowConfigKind, payload.Show)
			if err != nil && !errors.Is(err, store.ErrConfigObjectNotFound) {
				return nil, err
			}
			users = append(users, brokerAction{id: obj.ID, show: payload.Show, showDeleted: err != nil})
		}
	}
	return users, nil
}

// eventsMQTTNamesBroker reports whether the active events.mqtt revision names
// broker, whether or not publishing is on.
func eventsMQTTNamesBroker(ctx context.Context, tx *store.Tx, brokerID string) (bool, error) {
	obj, err := tx.GetConfigObject(ctx, config.EventsMQTTConfigKind, config.EventsMQTTConfigObjectID)
	if errors.Is(err, store.ErrConfigObjectNotFound) || (err == nil && obj.CurrentRevision == 0) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rev, err := tx.GetConfigRevision(ctx, config.EventsMQTTConfigKind, config.EventsMQTTConfigObjectID, obj.CurrentRevision)
	if err != nil {
		return false, err
	}
	settings, err := config.DecodeEventsMQTTPayload(rev.PayloadJSON)
	if err != nil {
		return false, err
	}
	return settings.Broker == brokerID, nil
}
