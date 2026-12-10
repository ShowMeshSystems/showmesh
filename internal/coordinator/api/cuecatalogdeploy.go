package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// This file closes the gap a fresh reviewer found in TRACK-H-H3-SPEC.md
// section 4/8's own build item 2: cuecatalog.deploy was registered on the
// agent (internal/agent/cuecatalogops.go) and reserved in
// IDENTIFIER-REGISTER.md, but nothing on the coordinator side ever
// dispatched it — GET /nodes/{nodeId}/cue-catalog could always resolve
// what a node SHOULD hold, and POST .../acknowledge could always record
// what a node CLAIMED to hold, but nothing ever pushed a resolved catalog
// TO a node or recorded the revision a real deployment produced. Without
// this, [decideBootResume] (internal/agent/bootresume.go) discards every
// persisted render assignment at every boot, forever, because catalogStore.
// Load() never had anything to load — which breaks the rule a node
// restart must not turn into every surface failed.
//
// Shaped like renderdispatch.go's own dispatch core (resolve THIS
// coordinator's own params, never trust a caller's; authorize; record
// durably before acting; confirm by evidence; never claim success on a
// bare publish) for the identical reason that file gives — this is the
// second HTTP-triggered MQTT command this coordinator sends to a node.
// Confirmation, though, follows audiodispatch.go's shape rather than
// renderdispatch.go's: cuecatalog.deploy's own OperationResult (internal/
// agent/cuecatalogops.go's deploy) is a synchronous read-back with no
// asynchronous pipeline startup to poll a collector for, so this file
// waits on the dispatched command's own result topic
// ([mqttproto.ResultTopic]) via [Dependencies.AudioPublisher.AwaitResponse]
// — the SAME already-wired MQTT publish-and-await capability
// audiodispatch.go uses (both are satisfied by the one real
// *broker.BrokerManager instance; there is no second thing to wire up).

// scopeCueCatalogDeploy exists only so api.go's route registration can
// take its address, mirroring scopeAssetWrite's identical reason
// (assets.go): [handlers.writeGuard] takes *identity.Scope, and a Go
// constant's address cannot be taken directly. Deliberately its own scope
// rather than identity.ScopeAssetWrite: see ScopeCueCatalogDeploy's own
// doc comment for why granting execution authority is not an asset write.
var scopeCueCatalogDeploy = identity.ScopeCueCatalogDeploy

// auditActionCueCatalogDeploy is IDENTIFIER-REGISTER.md's own reservation
// for this route's audit action string.
const auditActionCueCatalogDeploy = "cuecatalog.deploy"

// cueCatalogDeployConfirmDeadline bounds how long a deploy dispatch waits
// for the node's own result-topic reply. A package var, not a const, only
// so a test can shrink it deterministically — matching
// renderCommandConfirmDeadline's identical test-only-override rule
// (renderdispatch.go); no runtime configuration ever reassigns it.
var cueCatalogDeployConfirmDeadline = 15 * time.Second

// cueCatalogDeployHTTPWriteDeadlineMargin matches audioHandlerWriteDeadlineMargin
// (audiodispatch.go), the closest sibling: this route's own AwaitResponse
// shape is that file's, reused unchanged (this file's own top comment).
const cueCatalogDeployHTTPWriteDeadlineMargin = 10 * time.Second

// cueCatalogDeployHTTPWriteDeadline bounds this endpoint's own HTTP write
// deadline, set before dispatch - mirroring audioHandlerWriteDeadline's
// identical reasoning for the identical hazard: internal/coordinator/httpapi.
// NewServer's shared http.Server.WriteTimeout would otherwise sever the
// connection out from under a still-working AwaitResponse wait. Derived
// from cueCatalogDeployConfirmDeadline itself, never a fixed constant, so a
// larger test-shrunk (or, in principle, future-configured) value carries
// through automatically.
func cueCatalogDeployHTTPWriteDeadline() time.Duration {
	return cueCatalogDeployConfirmDeadline + cueCatalogDeployHTTPWriteDeadlineMargin
}

// cueCatalogDeployWireDeadline bounds how stale a deploy may be before the
// agent refuses it: nothing else retriggers a deploy automatically, so a
// stale one landing after a newer one would silently persist until redeployed.
const cueCatalogDeployWireDeadline = 60 * time.Second

// maxCueCatalogDeployRequestBodyBytes bounds this endpoint's request body
// — it carries only an optional idempotencyKey, mirroring
// maxRenderCommandRequestBodyBytes's identical reasoning.
const maxCueCatalogDeployRequestBodyBytes = 4 << 10

// cueCatalogDeployWireParams is "cuecatalog.deploy"'s params, mirroring
// internal/agent/cuecatalogops.go's own catalogDeployWireParams field for
// field and tag for tag — the two are independently reproduced, not
// shared, per this codebase's standing each-side-of-a-wire-boundary-
// decodes-independently convention (renderApplyParamsPayload's own doc
// comment states the identical rule one file over).
type cueCatalogDeployWireParams struct {
	Show       string             `json:"show"`
	Generation int64              `json:"generation"`
	Revision   string             `json:"revision"`
	Entries    []cuecatalog.Entry `json:"entries"`
}

// cueCatalogDeployRequestBody is POST .../cue-catalog/deploy's optional
// body. Override accepts the one refusal this route allows bypassing (an
// H0.5 exclusive-claim conflict, see [dispatchCueCatalogDeploy]); false
// when omitted.
type cueCatalogDeployRequestBody struct {
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	Override       bool   `json:"override,omitempty"`
}

func (h *handlers) handlePostNodeCueCatalogDeploy(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(cueCatalogDeployHTTPWriteDeadline()))
	ctx := r.Context()
	nodeID := r.PathValue("nodeId")

	if err := mqttproto.ValidateNodeID(nodeID); err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem("nodeId is not a syntactically valid node ID: "+err.Error()))
		return
	}
	if !h.nodeDeclared(ctx)(nodeID) {
		writeProblem(w, h.logger, now, resourceNotFoundProblem("no declared node with id "+strconv.Quote(nodeID)))
		return
	}

	var body cueCatalogDeployRequestBody
	dec := json.NewDecoder(io.LimitReader(r.Body, maxCueCatalogDeployRequestBodyBytes+1))
	// Strict on unknown fields for the identical reason
	// decodeCueCatalogAcknowledgeBody is (cuecatalog.go): a misspelled
	// field must never decode silently as "absent".
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeProblem(w, h.logger, now, invalidParameterProblem("The request is not valid. Check it and try again."))
		return
	}

	if h.deps.AssetManifests == nil || h.deps.Commands == nil {
		h.writeInternalError(w, now, "deploy cue catalog", errors.New("no asset manifest store or command store is configured on this coordinator"))
		return
	}

	ac := authFromContext(ctx)
	issuerID := ac.result.Principal.ID
	issuerName := ac.result.Principal.Name
	if issuerID == "" {
		issuerID = renderIssuerPrincipalIDMissing
	}

	idempotencyKey := body.IdempotencyKey
	if idempotencyKey == "" {
		idempotencyKey = uuid.NewString()
	}

	// Idempotency-first, against the caller's unresolved request identity
	// — before resolution runs, matching dispatchRenderCommand's identical
	// reasoning (renderdispatch.go): resolution reads mutable state, and a
	// replay must never depend on it.
	if body.IdempotencyKey != "" {
		existing, lookupErr := h.deps.Commands.GetCommandByIdempotencyKey(ctx, idempotencyKey)
		switch {
		case lookupErr == nil:
			result, problem := resolveCueCatalogDeployReplay(existing, nodeID)
			if problem != nil {
				writeProblem(w, h.logger, now, *problem)
				return
			}
			jsonWrite(w, v1.CueCatalogDeployResponse{ServerTime: formatTime(h.now()), Command: result})
			return
		case errors.Is(lookupErr, store.ErrCommandNotFound):
			// Genuinely new key — fall through to resolution and dispatch.
		default:
			h.writeInternalError(w, now, "look up cue catalog deploy command by idempotency key", lookupErr)
			return
		}
	}

	res := h.dispatchCueCatalogDeploy(ctx, now, nodeID, idempotencyKey, body.Override, cueCatalogDeployIssuer{
		PrincipalID: issuerID, PrincipalName: issuerName, Form: ac.result.Form, CredentialID: ac.result.CredentialID,
	})
	switch {
	case res.Err != nil:
		h.writeInternalError(w, now, "deploy cue catalog", res.Err)
	case res.Problem != nil:
		writeProblem(w, h.logger, now, *res.Problem)
	default:
		jsonWrite(w, v1.CueCatalogDeployResponse{ServerTime: formatTime(h.now()), Command: res.Result})
	}
}

// cueCatalogDeployIssuer is who a cuecatalog.deploy dispatch is attributed
// to in its command row and audit entries, mirroring cueActivationIssuer's
// identical shape and reasoning (cueactivationdispatch.go). Passed in
// explicitly so [handlers.dispatchCueCatalogDeploy] needs no *http.Request
// or authContext of its own: the automatic-deploy trigger
// (cuecatalogautodeploy.go) has neither, and attributes its own dispatches
// to a genuine system principal rather than borrowing whichever operator
// most recently authenticated.
type cueCatalogDeployIssuer struct {
	PrincipalID   string
	PrincipalName string
	Form          identity.CredentialForm
	CredentialID  string
}

// dispatchCueCatalogDeployResult is [handlers.dispatchCueCatalogDeploy]'s
// own result: exactly one of Result (a completed dispatch, confirmed or
// not), Problem (a caller-facing refusal), or Err (an internal failure) is
// set.
type dispatchCueCatalogDeployResult struct {
	Result  v1.CueCatalogDeployResult
	Problem *v1.Problem
	Err     error
}

// dispatchCueCatalogDeploy resolves nodeID's currently-required cue
// catalog and dispatches cuecatalog.deploy, per this file's own top comment
// on the dispatch discipline every call here follows. Both
// handlePostNodeCueCatalogDeploy (which additionally parses the request
// and handles idempotency-key replay before calling this) and the
// automatic-deploy trigger (AutoDeployCueCatalog, cuecatalogautodeploy.go)
// share this one path; neither dispatches cuecatalog.deploy any other way.
//
// override accepts an H0.5 exclusive-claim conflict: when true and that
// conflict is the only refusal, this dispatches anyway and records the
// acceptance via [store.Store.PutNodeCueCatalogOverride]. It never
// bypasses any other refusal. AutoDeployCueCatalog always passes false.
func (h *handlers) dispatchCueCatalogDeploy(ctx context.Context, now time.Time, nodeID, idempotencyKey string, override bool, issuer cueCatalogDeployIssuer) dispatchCueCatalogDeployResult {
	if h.deps.AssetManifests == nil || h.deps.Commands == nil {
		return dispatchCueCatalogDeployResult{Err: errors.New("no asset manifest store or command store is configured on this coordinator")}
	}
	// An override must always be attributed to a real operator, never a
	// background principal; AutoDeployCueCatalog never sets override, so
	// this only trips for a genuinely missing caller identity.
	if override && (issuer.PrincipalID == "" || issuer.PrincipalID == renderIssuerPrincipalIDMissing) {
		p := invalidParameterProblem("override requires a real, authenticated operator identity; none was resolved for this request")
		return dispatchCueCatalogDeployResult{Problem: &p}
	}

	// The catalog is resolved by THIS coordinator, never accepted from the
	// caller — the identical "a caller's claim is not evidence" rule build
	// item 5 fixes on the acknowledge route one file over.
	active, err := assetsync.ResolveActiveShow(ctx, h.deps.AssetManifests)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("resolve active show: %w", err)}
	}
	if !active.Configured {
		p := invalidParameterProblem("No show is active, so there is no cue list to deploy.")
		return dispatchCueCatalogDeployResult{Problem: &p}
	}
	catalog, err := assetsync.ResolveCueCatalog(ctx, h.deps.AssetManifests, active, nodeID)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("resolve cue catalog: %w", err)}
	}
	// TRACK-H-cues-and-playlists.md section H5 build item 2's own ruling: a
	// claim conflict is DATA on the resolved catalog (assetsync.Catalog.
	// Conflicts), never an error out of ResolveCueCatalog, but deployment
	// still refuses outright unless override accepts the risk. Named and
	// operator-visible, not only a log line.
	var overriddenConditions []v1.CueCatalogOverriddenCondition
	if len(catalog.Conflicts) > 0 {
		if !override {
			p := cueCatalogClaimConflictProblem(nodeID, catalog.Conflicts)
			return dispatchCueCatalogDeployResult{Problem: &p}
		}
		overriddenConditions = cueCatalogOverriddenConditions(catalog.Conflicts)
	}

	raw, err := json.Marshal(cueCatalogDeployWireParams{
		Show: catalog.Show, Generation: catalog.Generation, Revision: catalog.Revision, Entries: catalog.AllEntries(),
	})
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("encode cuecatalog.deploy params: %w", err)}
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("decode cuecatalog.deploy params back into a map: %w", err)}
	}

	paramsJSON, err := canonicalParamsJSON(params)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("encode params: %w", err)}
	}
	identityJSON, _ := json.Marshal(cueCatalogDeployRequestIdentity{NodeID: nodeID, Show: catalog.Show, Generation: catalog.Generation, Revision: catalog.Revision})

	commandID := uuid.NewString()
	rec := store.CommandRecord{
		ID: commandID, IdempotencyKey: idempotencyKey, Action: auditActionCueCatalogDeploy,
		TargetKind: "node", TargetID: nodeID, ParamsJSON: paramsJSON,
		IssuerPrincipalID: issuer.PrincipalID, IssuerPrincipalName: issuer.PrincipalName,
		CallerIntent:       store.FormatCallerIntent(store.CallerIntentCueCatalogDeploy, string(identityJSON)),
		ConfirmationMethod: "evidence", State: "pending",
	}
	_, err = h.deps.Commands.InsertCommand(ctx, rec)
	if err != nil {
		var dup *store.DuplicateCommandError
		if errors.As(err, &dup) {
			result, problem := resolveCueCatalogDeployReplay(dup.Existing, nodeID)
			if problem != nil {
				return dispatchCueCatalogDeployResult{Problem: problem}
			}
			return dispatchCueCatalogDeployResult{Result: result}
		}
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("insert cue catalog deploy command: %w", err)}
	}

	cmdTopic, err := mqttproto.CmdTopic(nodeID)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("build cmd topic: %w", err)}
	}
	resultTopic, err := mqttproto.ResultTopic(nodeID, commandID)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("build result topic: %w", err)}
	}
	deadline := now.Add(cueCatalogDeployWireDeadline)
	payload := mqttproto.CmdPayload{
		CommandID: commandID, IdempotencyKey: idempotencyKey, Action: auditActionCueCatalogDeploy,
		Target: mqttproto.CmdTarget{Kind: "node", ID: nodeID}, Params: params,
		Issuer:             mqttproto.CmdIssuer{PrincipalID: issuer.PrincipalID, PrincipalName: issuer.PrincipalName},
		ConfirmationMethod: "evidence",
		Deadline:           &deadline,
	}
	env, err := mqttproto.NewCmdEnvelope(func() time.Time { return now }, nodeID, payload)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("build cmd envelope: %w", err)}
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("marshal cmd envelope: %w", err)}
	}

	dispatchNote := ""
	if len(overriddenConditions) > 0 {
		dispatchNote = fmt.Sprintf("dispatched with operator override of %d exclusive-claim conflict(s)", len(overriddenConditions))
	}
	h.writeCueCatalogDeployAudit(ctx, now, identity.AuditDispatch, issuer, nodeID, commandID, idempotencyKey, catalog, dispatchNote)

	// From here on, every write is on bgCtx: the command is already
	// durably recorded and about to be dispatched, and a caller walking
	// away (an abandoned HTTP client, or a caller that cancels ctx for its
	// own reasons) must not be able to abort the dispatch or its
	// post-dispatch bookkeeping, matching audiodispatch.go's identical
	// bgCtx cutover.
	bgCtx := context.WithoutCancel(ctx)

	dispatchedAt := now
	if h.deps.AudioPublisher == nil {
		return dispatchCueCatalogDeployResult{Err: errors.New("no command publish-and-await capability is configured on this coordinator")}
	}
	msg, err := h.deps.AudioPublisher.AwaitResponse(bgCtx, broker.ResponseRequest{
		PublishTopic: cmdTopic, PublishPayload: rawEnv,
		PublishQoS: mqttproto.CmdDeliveryPolicy.QoS, PublishRetain: mqttproto.CmdDeliveryPolicy.Retain,
		ResponseTopic: resultTopic, ResponseQoS: mqttproto.ResultDeliveryPolicy.QoS,
		Deadline: cueCatalogDeployConfirmDeadline,
		Match: func(m broker.Message) bool {
			return cueCatalogDeployResultCorrelates(m.Payload, nodeID, commandID, idempotencyKey)
		},
	})
	if err != nil {
		if errors.Is(err, broker.ErrResponseFailedBeforePublish) {
			// Nothing reached the wire — the commands row must not claim a
			// dispatch that never happened.
			resolvedAt := h.now()
			resultJSON, _ := json.Marshal(cueCatalogDeployResultPayload{Outcome: "failed", Reason: err.Error()})
			_ = h.updateCommandOutcomeBounded(bgCtx, commandID, store.CommandOutcomeUpdate{
				ResolvedAt: &resolvedAt, State: strPtr("failed"), ResultJSON: strPtr(string(resultJSON)),
				OutcomeState: strPtr("collection_failed"), OutcomeReason: strPtr(err.Error()),
			})
			h.writeCueCatalogDeployAudit(bgCtx, now, identity.AuditOutcome, issuer, nodeID, commandID, idempotencyKey, catalog, "failed: "+err.Error())
			return dispatchCueCatalogDeployResult{Err: fmt.Errorf("dispatch cuecatalog.deploy: %w", err)}
		}
		// Published, but no reply arrived (deadline, or the await itself
		// failed) — an honest "unconfirmed" outcome, not a caller error.
		_ = h.updateCommandOutcomeBounded(bgCtx, commandID, store.CommandOutcomeUpdate{DispatchedAt: &dispatchedAt})
		resolvedAt := h.now()
		h.logWarn("node command was not confirmed", "node", nodeID, "error", err)
		reason := "The node did not answer in time. Check that the node is online."
		resultJSON, _ := json.Marshal(cueCatalogDeployResultPayload{Outcome: mqttproto.OutcomeUnconfirmed, Reason: reason})
		_ = h.updateCommandOutcomeBounded(bgCtx, commandID, store.CommandOutcomeUpdate{
			ResolvedAt: &resolvedAt, State: strPtr("resolved"), ResultJSON: strPtr(string(resultJSON)),
			OutcomeState: strPtr("not_collected"), OutcomeReason: strPtr(reason),
		})
		h.writeCueCatalogDeployAudit(bgCtx, now, identity.AuditOutcome, issuer, nodeID, commandID, idempotencyKey, catalog, "unconfirmed: "+reason)
		return dispatchCueCatalogDeployResult{Result: v1.CueCatalogDeployResult{
			CommandID: commandID, IdempotencyKey: idempotencyKey, Node: nodeID,
			Show: catalog.Show, Generation: catalog.Generation, Revision: catalog.Revision,
			Outcome: mqttproto.OutcomeUnconfirmed, Reason: reason,
			OverriddenConditions: overriddenConditions,
			DispatchedAt:         strPtr(formatTime(dispatchedAt)),
		}}
	}

	env2, err := mqttproto.DecodeEnvelope(msg.Payload)
	var res mqttproto.ResultPayload
	if err == nil {
		res, err = mqttproto.DecodeResultPayload(env2)
	}
	if err != nil {
		return dispatchCueCatalogDeployResult{Err: fmt.Errorf("decode cuecatalog.deploy result: %w", err)}
	}

	acknowledgedRevision := ""
	if res.Evidence != nil {
		if v, ok := res.Evidence.Value.(string); ok {
			acknowledgedRevision = v
		}
	}

	resolvedAt := h.now()
	resultJSON, _ := json.Marshal(cueCatalogDeployResultPayload{
		Outcome: res.Outcome, Reason: res.Reason, AcknowledgedRevision: acknowledgedRevision,
		OverriddenConditions: overriddenConditions,
	})
	_ = h.updateCommandOutcomeBounded(bgCtx, commandID, store.CommandOutcomeUpdate{
		DispatchedAt: &dispatchedAt, ResolvedAt: &resolvedAt, State: strPtr("resolved"),
		ResultJSON: strPtr(string(resultJSON)), OutcomeState: strPtr(res.Outcome), OutcomeReason: strPtr(res.Reason),
	})
	h.writeCueCatalogDeployAudit(bgCtx, now, identity.AuditOutcome, issuer, nodeID, commandID, idempotencyKey, catalog, res.Outcome+": "+res.Reason)

	// The node reports which revision it now holds via THIS command's own
	// result — see internal/agent/cuecatalogops.go's deploy, whose
	// Evidence.Value is exactly the revision it read back after persisting.
	// Recorded through the SAME [store.PutNodeCueCatalogAck] path POST
	// .../cue-catalog/acknowledge uses, so GET /nodes/{nodeId}/cue-catalog
	// can report catalog-current from a REAL deployment, not only from a
	// showmeshctl-issued acknowledgement. Best-effort: the deploy itself
	// already succeeded on the node regardless of whether this coordinator
	// manages to also record it.
	if res.Outcome == mqttproto.OutcomeConfirmed && acknowledgedRevision != "" {
		if err := h.deps.AssetManifests.PutNodeCueCatalogAck(bgCtx, store.NodeCueCatalogAckRecord{
			NodeID: nodeID, Revision: acknowledgedRevision, ShowID: catalog.Show, Generation: catalog.Generation, AcknowledgedAt: resolvedAt,
		}); err != nil {
			h.logWarn("failed to record cue catalog acknowledgement after a confirmed deploy", "node", nodeID, "error", err)
		}
		// Recorded only once the node has confirmed acknowledgedRevision,
		// and scoped to exactly that revision, not the one this dispatch
		// merely sent. Best-effort, matching the ack write above.
		if len(overriddenConditions) > 0 {
			storedConflicts := make([]store.StoredCatalogConflict, 0, len(overriddenConditions))
			for _, c := range overriddenConditions {
				storedConflicts = append(storedConflicts, store.StoredCatalogConflict{CueA: c.CueA, CueB: c.CueB, Claim: c.Claim})
			}
			if err := h.deps.AssetManifests.PutNodeCueCatalogOverride(bgCtx, store.NodeCueCatalogOverrideRecord{
				NodeID: nodeID, Revision: acknowledgedRevision, ShowID: catalog.Show, Generation: catalog.Generation,
				Conflicts:                 storedConflicts,
				OverriddenByPrincipalID:   issuer.PrincipalID,
				OverriddenByPrincipalName: issuer.PrincipalName,
				OverriddenAt:              resolvedAt,
			}); err != nil {
				h.logWarn("failed to record cue catalog deploy override after a confirmed deploy", "node", nodeID, "error", err)
			}
		}
		// TRACK-H-cues-and-playlists.md section H5 build item 1: a node that just proved it holds the
		// active Show's authorized Cue catalog is exactly the node this
		// coordinator applies that Show's showmesh-audio background
		// Playlist to (if any, and if nodeID has an audio.node object at
		// all) — see showmeshaudiodispatch.go. Best-effort, matching the
		// cue-catalog-ack write immediately above: the deploy itself
		// already succeeded regardless of whether this follow-on apply
		// does.
		//
		// attempt identifies THIS deploy: idempotencyKey is this deploy's
		// own dispatch identity (a fresh one every time a new
		// cuecatalog.deploy is sent, including a later deploy of byte-
		// identical catalog/playlist content), and dispatchedAt is fixed
		// for this deploy's whole lifetime, never h.now() at whichever
		// moment this line happens to run — see showmeshAudioAttempt's own
		// doc comment for why a moving time here would break replay.
		// A deploy only catches a node up to a bed the night is playing; it
		// never starts one an operator or an ended night had stopped.
		if h.nightWantsShowmeshAudioBed(ctx, h.now()) {
			h.applyShowmeshAudioPlaylistIfAny(ctx, h.now(), nodeID, active, showmeshAudioAttempt{ID: idempotencyKey, At: dispatchedAt})
		}

		// A node that just proved it holds the active Show's authorized
		// Cue catalog is exactly the node whose show.surface objects
		// should hold SOME render assignment — see
		// establishRenderAssignments' own doc comment for the defect this
		// closes. Best-effort, matching the two calls above it: the
		// deploy itself already succeeded regardless of whether this
		// follow-on establishment does.
		h.establishRenderAssignments(ctx, h.now(), nodeID, catalog)
	}

	resolvedFmt := formatTime(resolvedAt)
	return dispatchCueCatalogDeployResult{Result: v1.CueCatalogDeployResult{
		CommandID: commandID, IdempotencyKey: idempotencyKey, Node: nodeID,
		Show: catalog.Show, Generation: catalog.Generation, Revision: catalog.Revision,
		Outcome: res.Outcome, Reason: res.Reason, AcknowledgedRevision: acknowledgedRevision,
		OverriddenConditions: overriddenConditions,
		DispatchedAt:         strPtr(formatTime(dispatchedAt)), ResolvedAt: &resolvedFmt,
	}}
}

// cueCatalogOverriddenConditions projects conflicts into the wire shape
// a successful override=true deploy response names.
func cueCatalogOverriddenConditions(conflicts []assetsync.CatalogConflict) []v1.CueCatalogOverriddenCondition {
	conds := make([]v1.CueCatalogOverriddenCondition, 0, len(conflicts))
	for _, c := range conflicts {
		conds = append(conds, v1.CueCatalogOverriddenCondition{
			Kind: v1.CueCatalogOverrideKindExclusiveClaimConflict, CueA: c.CueA, CueB: c.CueB, Claim: c.Claim.String(),
		})
	}
	return conds
}

// cueCatalogDeployRequestIdentity is the caller's own unresolved request
// shape, stored in commands.caller_intent tagged
// store.CallerIntentCueCatalogDeploy: mirrors renderRequestIdentity's
// identical role and reasoning one file over, narrowed to what a replay
// of THIS action needs to compare.
type cueCatalogDeployRequestIdentity struct {
	NodeID     string `json:"node"`
	Show       string `json:"show"`
	Generation int64  `json:"generation"`
	Revision   string `json:"revision"`
}

// cueCatalogDeployResultPayload is the JSON this file persists into
// store.CommandRecord.ResultJSON, mirroring commandResultPayload's
// identical role for render commands.
type cueCatalogDeployResultPayload struct {
	Outcome              string `json:"outcome"`
	Reason               string `json:"reason"`
	AcknowledgedRevision string `json:"acknowledgedRevision,omitempty"`

	OverriddenConditions []v1.CueCatalogOverriddenCondition `json:"overriddenConditions,omitempty"`
}

// cueCatalogDeployResultCorrelates mirrors audioResultCorrelates
// (audiodispatch.go) exactly, narrowed to this action's own identity
// fields (no session id to compare).
func cueCatalogDeployResultCorrelates(payload []byte, nodeID, commandID, idempotencyKey string) bool {
	env, err := mqttproto.DecodeEnvelope(payload)
	if err != nil || env.NodeID != nodeID {
		return false
	}
	res, err := mqttproto.DecodeResultPayload(env)
	if err != nil {
		return false
	}
	return res.CommandID == commandID && res.IdempotencyKey == idempotencyKey && res.Action == auditActionCueCatalogDeploy
}

// cueCatalogDeployReplayUndecodableProblem mirrors
// renderCommandReplayConflictProblem's shape and reasoning, for the case
// that function does not cover: existing.ID's row matches this route's own
// action and node, but its stored result or caller-intent content does not
// decode as this route's own shapes. commands.caller_intent holds two
// untagged JSON families sharing a "node" field (this route's own identity
// and renderRequestIdentity, renderdispatch.go), so a row of the wrong
// family can decode WITHOUT an error and silently produce a zero-valued
// identity; a row that fails to decode at all is the same class of "cannot
// be trusted" content. Either way the row must never be answered as a
// confident, wrong reply: this is reported as a conflict, the same as an
// action/node mismatch, because from the caller's side the remedy is
// identical: mint a fresh idempotencyKey.
func cueCatalogDeployReplayUndecodableProblem(existingID, nodeID string) v1.Problem {
	return v1.Problem{
		Type:   ProblemTypeConflict,
		Title:  "Idempotency key already used for a record this route cannot replay",
		Status: http.StatusConflict,
		Detail: replayedKeyDifferentCommandDetail,
	}
}

// cueCatalogDeployReplayAllZeroIdentityProblem is
// cueCatalogDeployReplayUndecodableProblem's positive-evidence sibling:
// existing.ID's row decoded WITHOUT a json.Unmarshal error, but its
// caller-intent payload was non-empty and decoded to no show, generation,
// or revision at all. A genuine cue-catalog-deploy identity always carries
// all three (this route's own dispatch path only ever writes one after
// assetsync.ResolveCueCatalog resolves a real active catalog), so a
// non-empty payload that decodes to none of them is positive evidence this
// row's caller_intent belongs to a different, untagged command family
// that happens to share this shape's "node" field, not a genuine identity
// that is legitimately blank. See commands.caller_intent's own documented
// overlap (store/caller_intent.go) and resolveCueCatalogDeployReplay's own
// comment on the payload it decodes here. Reported the same way as an
// undecodable row, because from the caller's side the remedy is identical:
// mint a fresh idempotencyKey.
func cueCatalogDeployReplayAllZeroIdentityProblem(existingID, nodeID string) v1.Problem {
	return v1.Problem{
		Type:   ProblemTypeConflict,
		Title:  "Idempotency key already used for a record this route cannot replay",
		Status: http.StatusConflict,
		Detail: replayedKeyDifferentCommandDetail,
	}
}

// resolveCueCatalogDeployReplay answers a replayed idempotency key against
// existing's own stored row — mirrors resolveRenderCommandReplay's
// identical shape, narrowed to this action's own single-action, single-
// target-kind identity (there is no per-request field beyond node to
// compare, since this route always resolves its own params rather than
// accepting them from the caller).
func resolveCueCatalogDeployReplay(existing store.CommandRecord, nodeID string) (v1.CueCatalogDeployResult, *v1.Problem) {
	if existing.Action != auditActionCueCatalogDeploy || existing.TargetID != nodeID {
		p := renderCommandReplayConflictProblem(existing.ID, existing.Action, existing.TargetID, auditActionCueCatalogDeploy, nodeID)
		return v1.CueCatalogDeployResult{}, &p
	}
	var res cueCatalogDeployResultPayload
	if err := json.Unmarshal([]byte(existing.ResultJSON), &res); err != nil {
		p := cueCatalogDeployReplayUndecodableProblem(existing.ID, nodeID)
		return v1.CueCatalogDeployResult{}, &p
	}
	// A blank Outcome and a nil DispatchedAt are the honest state of a
	// command still in flight, or one whose publish failed before the
	// wire: reported as-is, never substituted (ADR-020), matching
	// renderCommandResultFromRecord's identical accepted-empty case.
	var resolvedAt *string
	if existing.ResolvedAt != nil {
		resolvedAt = strPtr(formatTime(*existing.ResolvedAt))
	}
	var dispatchedAt *string
	if existing.DispatchedAt != nil {
		dispatchedAt = strPtr(formatTime(*existing.DispatchedAt))
	}
	// existing.Action is already checked above, so this row's caller_intent
	// can only be this route's own identity family: [store.CallerIntentPayload]
	// strips the store.CallerIntentCueCatalogDeploy tag when present and
	// falls back to the raw value for a row written before this tagging
	// scheme existed. A decode failure here is either a genuinely corrupt
	// row, or (commands.caller_intent's own known ambiguity for an untagged
	// value) a different family's JSON that happens not to parse as this
	// one's shape at all; see cueCatalogDeployReplayUndecodableProblem.
	var reqID cueCatalogDeployRequestIdentity
	payload, _ := store.CallerIntentPayload(store.CallerIntentCueCatalogDeploy, existing.CallerIntent)
	if err := json.Unmarshal([]byte(payload), &reqID); err != nil {
		p := cueCatalogDeployReplayUndecodableProblem(existing.ID, nodeID)
		return v1.CueCatalogDeployResult{}, &p
	}
	// A non-empty payload that decoded to no show, generation, or revision
	// at all is positive evidence of a wrong-family row (see
	// cueCatalogDeployReplayAllZeroIdentityProblem): a genuine identity
	// from this route's own writer never leaves all three blank. An empty
	// payload is left exactly as it already was before this check: it
	// fails the json.Unmarshal above (empty is not valid JSON) and never
	// reaches this line at all.
	if payload != "" && reqID.Show == "" && reqID.Generation == 0 && reqID.Revision == "" {
		p := cueCatalogDeployReplayAllZeroIdentityProblem(existing.ID, nodeID)
		return v1.CueCatalogDeployResult{}, &p
	}
	return v1.CueCatalogDeployResult{
		CommandID: existing.ID, IdempotencyKey: existing.IdempotencyKey, Node: nodeID, Replay: true,
		Show: reqID.Show, Generation: reqID.Generation, Revision: reqID.Revision,
		Outcome: res.Outcome, Reason: res.Reason, AcknowledgedRevision: res.AcknowledgedRevision,
		OverriddenConditions: res.OverriddenConditions,
		DispatchedAt:         dispatchedAt, ResolvedAt: resolvedAt,
	}, nil
}

// writeCueCatalogDeployAudit writes one best-effort audit entry for this
// route — never blocks or refuses the dispatch on a write failure, per the
// identical reasoning writeRenderAudit's own doc comment gives
// (renderdispatch.go): refusing to push a catalog because the audit log
// could not be written would make an unwritable audit log a way to keep a
// node's rendering permanently discarded at every boot.
func (h *handlers) writeCueCatalogDeployAudit(ctx context.Context, now time.Time, kind identity.AuditKind, issuer cueCatalogDeployIssuer, nodeID, commandID, idempotencyKey string, catalog assetsync.Catalog, note string) {
	if h.deps.Identity == nil {
		return
	}
	entry := identity.AuditEntry{
		Timestamp: now, PrincipalID: issuer.PrincipalID, PrincipalName: issuer.PrincipalName,
		Form: issuer.Form, CredentialID: issuer.CredentialID,
		Action: auditActionCueCatalogDeploy, Target: nodeID,
		IdempotencyKey: idempotencyKey, Kind: kind, CommandID: commandID,
		Params: map[string]any{"show": catalog.Show, "generation": catalog.Generation, "revision": catalog.Revision},
	}
	if note != "" {
		if entry.Params == nil {
			entry.Params = map[string]any{}
		}
		entry.Params["note"] = note
	}
	if err := h.deps.Identity.WriteAudit(ctx, entry); err != nil {
		h.logWarn("cue catalog deploy audit write failed", "commandId", commandID, "error", err)
	}
}

// renderEstablishIssuerPrincipalID attributes an establishment dispatch to
// the deploy that triggered it, not to whichever human or automation
// happened to POST the deploy — mirrors showmeshAudioIssuerPrincipalID's
// identical reasoning one file over (showmeshaudiodispatch.go): this is an
// autonomous coordinator action, one HTTP request can fan out into several
// of these across several surfaces, and none of them is itself something
// an operator directly asked for.
const renderEstablishIssuerPrincipalID = "system:cuecatalog-deploy"

// establishRenderAssignments closes a gap in the Track H render pipeline
// (see TRACK-H-cues-and-playlists.md): nothing ever created a node's
// persisted render assignment except an operator dispatching
// render.surface.apply by hand,
// and ADR-043's H0.7 clears assignments at boot — together, a render node
// that reboots mid-show never renders again on its own, forever, until
// somebody remembers to run a manual apply. A confirmed cuecatalog.deploy
// is exactly the moment this coordinator already knows the node holds
// (asset store, own manifest evidence) the active Show's authorized
// catalog and every asset it targets, so it is also the moment to
// establish every one of that Show's show.surface objects on this node
// with NO sequence selected — resolveRenderEstablishParams
// (renderdispatch.go) — so the FIRST cue activation has something for
// activateSurfaceRender (internal/agent/cueactivationrender.go) to swap an
// FSEQ onto, rather than refusing outright because the node holds no
// assignment at all.
//
// Mirrors applyShowmeshAudioPlaylistIfAny's identical shape and posture
// one call site above: best-effort per surface. A refused or unconfirmed
// establishment on ONE surface must never prevent the deploy's own
// already-succeeded outcome from being reported, and must never stop this
// loop from still establishing every OTHER surface on this node.
func (h *handlers) establishRenderAssignments(ctx context.Context, now time.Time, nodeID string, catalog assetsync.Catalog) {
	if h.deps.Config == nil || h.deps.Commands == nil || h.deps.RenderPublisher == nil {
		return
	}
	surfaces, err := h.listShowSurfaceSummaries(ctx, catalog.Show, nodeID)
	if err != nil {
		h.logWarn("render assignment establishment: list show.surface objects failed", "node", nodeID, "show", catalog.Show, "error", err)
		return
	}
	for _, surface := range surfaces {
		h.establishRenderAssignment(ctx, now, nodeID, surface.ID, catalog)
	}
}

// establishRenderAssignment establishes exactly one surface, skipping it
// outright when the node already holds a current render assignment for it
// AND that assignment is real content — see
// [handlers.renderSurfaceAssignmentEvidence]'s own doc comment for why that
// guard exists: this call must only ever fill the gap
// [ReadinessNodeRenderUnassigned] reports, or refresh its own earlier
// no-sequence placeholder's H3 authorization tuple, never disturb a
// surface that is already rendering real content.
//
// A surface reported assigned but holding NO real content (
// [handlers.renderSurfaceHasRealContent] false — this call's own prior
// no-sequence establishment, never touched by a cue activation since) is
// re-established on every redeploy whose catalog identity differs from the
// one last stamped onto it: skipping it forever, the way the earlier
// "assigned means skip" guard did, left every established-but-never-
// activated surface's H3 authorization tuple pinned to whatever generation
// established it first — stale at the very next generation bump, and
// therefore guaranteed to boot-clear at the node's next reboot regardless
// of how current its catalog actually was. renderEstablishIdempotencyKey's
// own catalog-identity component already makes this a no-op replay when
// the catalog is redeployed unchanged, so this never spams a redundant
// dispatch (and its accompanying brief pipeline restart) on an idle
// surface that does not need one.
func (h *handlers) establishRenderAssignment(ctx context.Context, now time.Time, nodeID, surfaceID string, catalog assetsync.Catalog) {
	assigned, witness, err := h.renderSurfaceAssignmentEvidence(ctx, nodeID, surfaceID)
	if err != nil {
		h.logWarn("render assignment establishment: check current assignment failed", "node", nodeID, "surface", surfaceID, "error", err)
		return
	}
	idempotencyWitness := ""
	if assigned {
		hasContent, err := h.renderSurfaceHasRealContent(ctx, nodeID, surfaceID)
		if err != nil {
			h.logWarn("render assignment establishment: check current content failed", "node", nodeID, "surface", surfaceID, "error", err)
			return
		}
		if hasContent {
			return
		}
		// Assigned, but only ever this call's own no-sequence placeholder:
		// fall through and re-establish so a stale H3 tuple gets refreshed.
	} else {
		// Not assigned at all right now — including a node that just
		// boot-cleared and reported StateFailed, or genuinely lost the
		// assignment (re-imaged hardware, a corrupt held-catalog file, an
		// operator clear). A plain catalog-identity key would collide with
		// whatever CONFIRMED establishment command this exact (node,
		// surface, show, generation, revision) tuple produced the FIRST
		// time it succeeded, even though the node no longer holds it —
		// see renderEstablishIdempotencyKey's own doc comment for the
		// defect that produces. Folding in a witness of the CURRENT loss
		// evidence keys this attempt distinctly from that earlier one.
		idempotencyWitness = witness
	}

	params, problem, err := h.resolveRenderEstablishParams(ctx, nodeID, surfaceID, catalog.Generation, catalog.Revision)
	if err != nil {
		h.logWarn("render assignment establishment: resolve failed", "node", nodeID, "surface", surfaceID, "error", err)
		return
	}
	if problem != nil {
		h.logWarn("render assignment establishment: refused", "node", nodeID, "surface", surfaceID, "detail", problem.Detail)
		return
	}

	key := renderEstablishIdempotencyKey(nodeID, surfaceID, catalog.Show, catalog.Generation, catalog.Revision, idempotencyWitness)
	if idempotencyWitness == renderEvidenceWitnessNone {
		key, err = h.renderEstablishKeyAfterLoss(ctx, nodeID, surfaceID, key)
		if err != nil {
			h.logWarn("render assignment establishment: look up earlier attempt failed", "node", nodeID, "surface", surfaceID, "error", err)
			return
		}
	}
	in := renderDispatchInput{
		Action: "render.surface.apply", NodeID: nodeID, SurfaceID: surfaceID,
		IdempotencyKey: key,
		DesiredState:   "running",
		IssuerID:       renderEstablishIssuerPrincipalID, IssuerName: "cuecatalog.deploy",
		Params: params,
	}
	_, problem, err = h.executeRenderDispatch(ctx, now, in)
	if err != nil {
		h.logWarn("render assignment establishment: dispatch failed", "node", nodeID, "surface", surfaceID, "error", err)
		return
	}
	if problem != nil {
		h.logWarn("render assignment establishment: refused by dispatch", "node", nodeID, "surface", surfaceID, "detail", problem.Detail)
	}
}

// renderEstablishIdempotencyKey derives one surface's establishment
// idempotency key from nodeID, surfaceID, the deployed catalog's own
// (show, generation, revision) identity, and — ONLY when
// establishRenderAssignment is establishing a surface it currently holds
// NO assignment for — witness, a value identifying the specific loss
// evidence behind that (see [handlers.renderSurfaceAssignmentEvidence]).
// Empty witness mirrors showmeshAudioIdempotencyKey's identical "keyed on
// content, not a bare counter" reasoning one file over
// (showmeshaudiodispatch.go): a repeated deploy of the SAME catalog
// against a surface that is still holding its own prior no-sequence
// placeholder must replay the same establishment (no second, redundant
// MQTT publish and its accompanying pipeline restart), while a genuinely
// new generation or revision is still free to establish again because it
// changes this key on its own.
//
// Content ALONE is not enough once a node can go from holding an
// assignment to holding none WITHOUT any catalog identity changing at all
// — a reboot's boot-clear, a re-imaged node, a corrupt held-catalog file,
// or an operator's own render.surface.clear. Without witness, redeploying
// that exact unchanged catalog reproduces the SAME key a PRIOR, already-
// CONFIRMED establishment used, so InsertCommand's own idempotency
// dedup (store.DuplicateCommandError) silently replays that stale
// confirmation and never re-dispatches — proven by unit probe
// (TestEstablishRenderAssignmentReestablishesAfterAssignmentIsLost). A
// non-empty witness — sourced from the CURRENT loss evidence, not a random
// value, so the SAME still-unresolved loss does not spam a fresh dispatch
// every redeploy either — keys this attempt distinctly from that earlier
// success and lets a genuine re-establishment actually happen.
func renderEstablishIdempotencyKey(nodeID, surfaceID, show string, generation int64, revision, witness string) string {
	key := fmt.Sprintf("render-establish-%s-%s-%s-%d-%s", nodeID, surfaceID, show, generation, revision)
	if witness != "" {
		key += "-" + witness
	}
	return key
}

// renderEstablishKeyAfterLoss walks past a resolved attempt only when the
// node's live render report, received after that attempt resolved, omits the
// surface. Without that evidence the earlier attempt is replayed as before.
func (h *handlers) renderEstablishKeyAfterLoss(ctx context.Context, nodeID, surfaceID, key string) (string, error) {
	base := key
	for i := 0; i < renderEstablishMaxKeyChain; i++ {
		rec, err := h.deps.Commands.GetCommandByIdempotencyKey(ctx, key)
		if errors.Is(err, store.ErrCommandNotFound) {
			return key, nil
		}
		if err != nil {
			return "", err
		}
		if rec.ResolvedAt == nil || !h.renderReportOmitsSurfaceSince(nodeID, surfaceID, *rec.ResolvedAt) {
			return key, nil
		}
		key = base + "-after-" + rec.ID
	}
	h.logWarn("render assignment establishment: too many earlier attempts, replaying the last one", "node", nodeID, "surface", surfaceID)
	return key, nil
}

// renderEstablishMaxKeyChain bounds renderEstablishKeyAfterLoss's walk.
const renderEstablishMaxKeyChain = 64

// renderReportOmitsSurfaceSince reports whether nodeID's latest render report
// arrived after since and names no observation for surfaceID.
func (h *handlers) renderReportOmitsSurfaceSince(nodeID, surfaceID string, since time.Time) bool {
	var latest time.Time
	for _, o := range h.deps.Render.NodeRenderObservations(nodeID) {
		if o.Resource.Kind == observation.ResourceSurface && o.Resource.ID == surfaceID {
			return false
		}
		if o.CollectedAt.After(latest) {
			latest = o.CollectedAt
		}
	}
	return latest.After(since)
}
