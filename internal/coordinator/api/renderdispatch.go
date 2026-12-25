package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// This file is Track B seam B2b-front: the coordinator-side dispatch for
// the three agent operations B2a shipped (internal/agent/renderops.go) —
// render.surface.apply, render.surface.clear, render.pipeline.restart.
// Shaped like fppcommand_handler.go/fppcommand_dispatch.go's own dispatch
// core (authenticate, authorize by scope, record durably before acting,
// confirm by evidence, never claim success on a bare publish) and
// assetsync/sync.go's dispatchFetch for the MQTT envelope itself, since
// this is the first HTTP-triggered command this coordinator sends to a
// node over MQTT rather than over FPP's own REST API.
//
// Build contract ruling 4 ("the node is told its surface, it does not
// discover it") is this file's entire reason to exist beyond a thin
// dispatch: [handlers.resolveRenderApplyParams] assembles the COMPLETE
// self-contained assignment — the surface's own show.surface config plus
// the coordinator-resolved runtime filename and content hash of its
// current FSEQ asset — and refuses the dispatch outright, naming exactly
// what could not be resolved, rather than ever sending a partial one.

// scopeRenderCommand exists only so api.go's route registration can take
// its address, matching scopeFPPCommand/scopeResolumeAction's identical
// need.
var scopeRenderCommand = identity.ScopeRenderCommand

// renderSurfaceIDPattern mirrors internal/agent/renderops.go's own
// surfaceIDPattern exactly. Independently reproduced, not shared: this
// package does not import internal/agent, matching this project's
// standing "each side validates independently" convention for a wire
// boundary (fppcommand_copy_guard_test.go's own reasoning applies
// identically here — a bug that makes both sides silently accept an unsafe
// id needs two independent decoders to disagree, not one shared regex).
var renderSurfaceIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

// Three timeouts nest around one dispatch, each with real margin so no
// layer times out while the layer below it might still legitimately
// answer:
//
//	agent renderConfirmDeadline (internal/agent/renderops.go)   5s
//	< renderCommandConfirmDeadline (this file)                 15s
//	< renderHandlerWriteDeadline = confirm + margin             25s
//	< CLI HTTP client timeout (cmd/showmeshctl/cmd_render.go)   35s
//
// See renderdispatch_timeouts_test.go for the enforced strict ordering.
// renderCommandConfirmDeadline bounds how long a dispatch waits for
// surface.pipeline.state evidence dated at or after dispatch before
// reporting "unconfirmed". Longer than the agent's own 5s
// renderConfirmDeadline: the agent's own wait already covers pipeline
// startup; this deadline additionally has to cover one MQTT round trip for
// the render report and one collector poll of noderender.
// DefaultPollInterval (5s) rendering it into an observation. SHOWMESH
// HYPOTHESIS, NOT MEASURED — no bench data exists yet for the full
// apply-to-observed-evidence path. A package var, not a const, only so a
// test can shrink it deterministically (renderdispatch_test.go); no
// runtime configuration ever reassigns it.
var renderCommandConfirmDeadline = 15 * time.Second

// renderCommandPollInterval is how often the confirmation wait re-checks
// observations while renderCommandConfirmDeadline runs out. Same
// test-only-override rule as renderCommandConfirmDeadline.
var renderCommandPollInterval = 250 * time.Millisecond

// renderCommandWireDeadline bounds how stale a wire render command may be
// before the agent refuses it (CmdPayload.Deadline): a late apply would
// visibly diverge from operator intent, so this stays generous but set.
const renderCommandWireDeadline = 60 * time.Second

const (
	// renderHandlerWriteDeadlineMargin is added to
	// renderCommandConfirmDeadline for the HTTP response write deadline,
	// matching fppcommand_handler.go's identical reasoning: this handler
	// can legitimately hold the connection open for the whole
	// confirmation wait, so the server's own write deadline must exceed
	// it with margin rather than severing the connection out from under a
	// still-working wait.
	renderHandlerWriteDeadlineMargin = 10 * time.Second

	// maxRenderCommandRequestBodyBytes bounds this endpoint's request
	// body, mirroring maxFPPCommandRequestBodyBytes's identical
	// reasoning.
	maxRenderCommandRequestBodyBytes = 4 << 10
)

// renderHandlerWriteDeadline is the absolute per-request deadline set on
// the response writer — strictly greater than renderCommandConfirmDeadline
// by renderHandlerWriteDeadlineMargin.
func renderHandlerWriteDeadline() time.Duration {
	return renderCommandConfirmDeadline + renderHandlerWriteDeadlineMargin
}

// RenderPublisher is the coordinator's MQTT publish capability this file
// depends on, declared here at the consumer exactly as
// assetsync.Publisher is declared at its own consumer — *broker.
// BrokerManager already satisfies this with no adapter.
//
// AwaitResponse publishes a command and waits for the node's own result
// for that command id, the same publish-and-wait capability
// [AudioSessionPublisher] and [WeatherDelayPublisher] declare. Every
// render.* action dispatches through it; Publish stays for other callers.
type RenderPublisher interface {
	Publish(ctx context.Context, topic string, qos byte, retain bool, payload []byte) error
	AwaitResponse(ctx context.Context, req broker.ResponseRequest) (broker.Message, error)
}

// renderIssuerPrincipalIDMissing is never a real value — every dispatch
// through this file is authenticated (writeGuard(&scopeRenderCommand, ...)
// runs first), so authFromContext always yields a real principal. This
// constant exists only as a defensive label if that invariant is ever
// violated by a future refactor.
const renderIssuerPrincipalIDMissing = "unknown"

// alwaysTrue is this file's own copy of assetsync's unexported helper of
// the same name (config.DecodeShowSurfacePayload's showExists/nodeDeclared
// callbacks are irrelevant here — the surface object already exists by
// construction, since it was read from the store by id — and are not the
// concern of THIS decode, which only re-parses a stored, already-valid
// payload).
func alwaysTrue(string) bool { return true }

// dispatchRenderCommand is the one core this file's three thin HTTP
// handlers below share: resolve params (apply's own refusal-capable
// resolution, or the trivial surfaceId-only params for clear/restart),
// authorize, record, publish, and confirm by evidence.
func (h *handlers) dispatchRenderCommand(w http.ResponseWriter, r *http.Request, action, desiredState string) {
	now := h.now()
	ctx := r.Context()

	_ = http.NewResponseController(w).SetWriteDeadline(now.Add(renderHandlerWriteDeadline()))

	nodeID := r.PathValue("nodeId")
	surfaceID := r.PathValue("surfaceId")
	if err := mqttproto.ValidateNodeID(nodeID); err != nil {
		writeProblem(w, h.logger, now, invalidParameterProblem("nodeId is not a syntactically valid node ID: "+err.Error()))
		return
	}
	if !renderSurfaceIDPattern.MatchString(surfaceID) {
		writeProblem(w, h.logger, now, invalidParameterProblem(fmt.Sprintf("surfaceId %q is not a safe identifier (must match %s)", surfaceID, renderSurfaceIDPattern.String())))
		return
	}

	var body struct {
		SequenceID     string `json:"sequenceId"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxRenderCommandRequestBodyBytes+1))
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeProblem(w, h.logger, now, invalidParameterProblem("The body must be JSON with optional fields sequenceId and idempotencyKey."))
		return
	}

	if action == "render.surface.apply" && body.SequenceID == "" {
		writeProblem(w, h.logger, now, invalidParameterProblem("sequenceId is required"))
		return
	}

	if desiredState == "running" {
		if p, err := h.weatherDelayHeldProblem(ctx, "A weather delay is active. Resume the show to start projection."); err != nil {
			h.writeInternalError(w, now, "check weather delay state", err)
			return
		} else if p != nil {
			writeProblem(w, h.logger, now, *p)
			return
		}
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

	in := renderDispatchInput{
		Action: action, NodeID: nodeID, SurfaceID: surfaceID, SequenceID: body.SequenceID,
		IdempotencyKey: idempotencyKey, DesiredState: desiredState,
		IssuerID: issuerID, IssuerName: issuerName,
		ClientAddr: h.clientAddr(r), Form: ac.result.Form, CredentialID: ac.result.CredentialID,
	}

	// Idempotency-first, against the caller's own unresolved request
	// identity — before apply's resolution runs, since resolution reads
	// mutable state and a replay must never depend on it. A freshly minted
	// key can never already be bound to a row, so it skips straight through.
	if body.IdempotencyKey != "" {
		existing, lookupErr := h.deps.Commands.GetCommandByIdempotencyKey(ctx, idempotencyKey)
		switch {
		case lookupErr == nil:
			result, problem, err := h.resolveRenderCommandReplay(ctx, now, in, existing)
			if err != nil {
				h.writeInternalError(w, now, "resolve render command replay", err)
				return
			}
			if problem != nil {
				writeProblem(w, h.logger, now, *problem)
				return
			}
			jsonWrite(w, v1.RenderCommandResponse{ServerTime: formatTime(h.now()), Command: result})
			return
		case errors.Is(lookupErr, store.ErrCommandNotFound):
			// Genuinely new key — fall through to resolution and dispatch.
		default:
			h.writeInternalError(w, now, "look up render command by idempotency key", lookupErr)
			return
		}
	}

	var params map[string]any
	if action == "render.surface.apply" {
		var problem *v1.Problem
		var resolveErr error
		params, problem, resolveErr = h.resolveRenderApplyParams(ctx, nodeID, surfaceID, body.SequenceID)
		if resolveErr != nil {
			h.writeInternalError(w, now, "resolve render.surface.apply params", resolveErr)
			return
		}
		if problem != nil {
			writeProblem(w, h.logger, now, *problem)
			return
		}
		if params == nil {
			// Defensive: resolveRenderApplyParams's contract is "never a
			// nil params map without a problem or an error" — see that
			// function's doc comment (Finding 5). A future call site that
			// slips past both checks above must still never dispatch a
			// command with "params": null on the wire.
			h.writeInternalError(w, now, "resolve render.surface.apply params",
				errors.New("resolveRenderApplyParams returned nil params with no problem and no error"))
			return
		}
	} else {
		params = map[string]any{"surfaceId": surfaceID}
	}
	in.Params = params

	outcome, problem, err := h.executeRenderDispatch(ctx, now, in)
	if err != nil {
		h.writeInternalError(w, now, "dispatch render command", err)
		return
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}

	jsonWrite(w, v1.RenderCommandResponse{
		ServerTime: formatTime(h.now()),
		Command:    outcome,
	})
}

func (h *handlers) handleRenderSurfaceApply(w http.ResponseWriter, r *http.Request) {
	h.dispatchRenderCommand(w, r, "render.surface.apply", "running")
}

func (h *handlers) handleRenderSurfaceClear(w http.ResponseWriter, r *http.Request) {
	h.dispatchRenderCommand(w, r, "render.surface.clear", "stopped")
}

func (h *handlers) handleRenderPipelineRestart(w http.ResponseWriter, r *http.Request) {
	h.dispatchRenderCommand(w, r, "render.pipeline.restart", "running")
}

// handleRenderTransportProbe dispatches render.transport.probe — a COMMAND
// (it starts a real gst-launch-1.0 subprocess on the node to attempt a
// state transition; ADR-026 decision 6's "element presence is not runtime
// presence" rule is what this whole operation exists to answer for real),
// never reachable by GET. desiredState is passed as "" because this
// operation has no desired STATE to match — see confirmRenderTransportProbe.
func (h *handlers) handleRenderTransportProbe(w http.ResponseWriter, r *http.Request) {
	h.dispatchRenderCommand(w, r, "render.transport.probe", "")
}

// resolveRenderApplyParams builds render.surface.apply's complete,
// self-contained params object (build contract ruling 4) or refuses
// outright, naming exactly what could not be resolved. It never returns a
// partial params map alongside a non-nil problem.
//
// Its result is one of exactly three shapes (Finding 5): (params, nil, nil)
// on success; (nil, problem, nil) when the CALLER's request is what cannot
// be resolved (bad sequence id, no active show, and the like) — a v1.Problem
// the caller reports to the operator; or (nil, nil, err) when THIS
// coordinator failed to read its own store (a transient SQLite error and
// the like) — an error the caller must report as its own 500, never as a
// node-side rejection. A coordinator-side failure disguised as "no params,
// no problem" used to reach dispatch as a real MQTT publish carrying
// "params": null, which a node then correctly refused — reported to the
// operator as the NODE having rejected the command, when the coordinator
// never actually resolved one.
func (h *handlers) resolveRenderApplyParams(ctx context.Context, nodeID, surfaceID, sequenceID string) (map[string]any, *v1.Problem, error) {
	base, problem, err := h.resolveRenderSurfaceBase(ctx, nodeID, surfaceID)
	if err != nil || problem != nil {
		return nil, problem, err
	}

	expected, err := assetsync.ExpectedAssetsForNode(ctx, h.deps.AssetManifests, base.Active.ShowID, nodeID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve expected assets for node %q in show %q: %w", nodeID, base.Active.ShowID, err)
	}
	var sequenceMatches, fseqMatches []assetsync.ExpectedAsset
	for _, a := range expected.Assets {
		if a.SequenceID != sequenceID {
			continue
		}
		sequenceMatches = append(sequenceMatches, a)
		if a.MediaType == "fseq" {
			fseqMatches = append(fseqMatches, a)
		}
	}
	switch {
	case len(sequenceMatches) == 0:
		p := invalidParameterProblem(fmt.Sprintf("no asset found for surface %q (sequence %q) in show %q", surfaceID, sequenceID, base.Active.ShowID))
		return nil, &p, nil
	case len(fseqMatches) == 0:
		p := invalidParameterProblem(fmt.Sprintf("Surface %q has no FSEQ file for sequence %q in show %q. %d other file(s) exist for it. Upload the FSEQ.", surfaceID, sequenceID, base.Active.ShowID, len(sequenceMatches)))
		return nil, &p, nil
	case len(fseqMatches) > 1:
		p := invalidParameterProblem(fmt.Sprintf("%d FSEQ files match sequence %q for node %q in show %q. Remove the extras so one remains.", len(fseqMatches), sequenceID, nodeID, base.Active.ShowID))
		return nil, &p, nil
	}
	asset := fseqMatches[0]

	raw, err := json.Marshal(renderApplyParamsPayload{
		SurfaceID: surfaceID, Show: base.Payload.Show, Name: base.Payload.Name, Node: base.Payload.Node,
		ChannelRange: base.Payload.ChannelRange, Geometry: base.Payload.Geometry, FrameRate: base.Payload.FrameRate, Output: base.Payload.Output,
		FSEQFilename: asset.Filename, FSEQContentHash: asset.ContentHash, IdleOutput: base.IdleOutput,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("encode render.surface.apply params: %w", err)
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, nil, fmt.Errorf("decode render.surface.apply params back into a map: %w", err)
	}
	return params, nil, nil
}

// renderSurfaceBase is [handlers.resolveRenderSurfaceBase]'s result: the
// resolution render.surface.apply's own asset-and-sequence step and the
// catalog-deploy establishment (resolveRenderEstablishParams, below) share
// in full — everything render.surface.apply's params need
// EXCEPT a resolved FSEQ, which only the former ever adds on top.
type renderSurfaceBase struct {
	Payload    config.ShowSurfacePayload
	Active     assetsync.ActiveShow
	IdleOutput string
}

// resolveRenderSurfaceBase is resolveRenderApplyParams and
// resolveRenderEstablishParams's shared resolution: surfaceID's own
// show.surface config (validated against nodeID), the active show it must
// belong to, and render.settings.idleOutput resolved to a concrete value
// (rendersettings.go) — the node is told a resolved value and never has to
// know the coordinator's own default (build contract ruling 4). Split out
// of what was previously resolveRenderApplyParams' own body so
// establishment reuses this EXACT resolution rather than a second one —
// the only thing that ever differs between an apply and an establishment
// is whether a sequence is resolved to an FSEQ on top of it.
//
// Same three-shape result resolveRenderApplyParams documents: (base, nil,
// nil) on success; (zero, problem, nil) when the CALLER's own request
// cannot be resolved; (zero, nil, err) when this coordinator failed to
// read its own store.
func (h *handlers) resolveRenderSurfaceBase(ctx context.Context, nodeID, surfaceID string) (renderSurfaceBase, *v1.Problem, error) {
	if h.deps.AssetManifests == nil || h.deps.Config == nil {
		p := invalidParameterProblem("The coordinator's asset or config storage is not available, so the sequence cannot be assigned.")
		return renderSurfaceBase{}, &p, nil
	}

	obj, err := h.deps.Config.GetConfigObject(ctx, config.ShowSurfaceConfigKind, surfaceID)
	if err != nil {
		if errors.Is(err, store.ErrConfigObjectNotFound) {
			p := resourceNotFoundProblem(fmt.Sprintf("surface %q is not a configured show.surface object", surfaceID))
			return renderSurfaceBase{}, &p, nil
		}
		return renderSurfaceBase{}, nil, fmt.Errorf("read show.surface config object %q: %w", surfaceID, err)
	}
	rev, err := h.deps.Config.GetConfigRevision(ctx, config.ShowSurfaceConfigKind, surfaceID, obj.CurrentRevision)
	if err != nil {
		return renderSurfaceBase{}, nil, fmt.Errorf("read show.surface config revision for %q: %w", surfaceID, err)
	}
	payload, verr := config.DecodeShowSurfacePayload(rev.PayloadJSON, alwaysTrue, alwaysTrue)
	if verr != nil {
		p := invalidParameterProblem(fmt.Sprintf("surface %q has a stored payload that no longer decodes: %s", surfaceID, verr.Detail))
		return renderSurfaceBase{}, &p, nil
	}
	if payload.Node != nodeID {
		p := invalidParameterProblem(fmt.Sprintf("surface %q is assigned to node %q, not %q", surfaceID, payload.Node, nodeID))
		return renderSurfaceBase{}, &p, nil
	}

	active, err := assetsync.ResolveActiveShow(ctx, h.deps.AssetManifests)
	if err != nil {
		return renderSurfaceBase{}, nil, fmt.Errorf("resolve active show: %w", err)
	}
	if !active.Configured {
		p := invalidParameterProblem("No show is active, so there is no sequence to assign. Activate a show first.")
		return renderSurfaceBase{}, &p, nil
	}
	if payload.Show != active.ShowID {
		p := invalidParameterProblem(fmt.Sprintf("surface %q belongs to show %q, which is not the active show %q", surfaceID, payload.Show, active.ShowID))
		return renderSurfaceBase{}, &p, nil
	}

	settings, _, err := resolveRenderSettings(ctx, h.deps.Config)
	if err != nil {
		return renderSurfaceBase{}, nil, fmt.Errorf("resolve render.settings: %w", err)
	}

	return renderSurfaceBase{Payload: payload, Active: active, IdleOutput: settings.IdleOutput}, nil, nil
}

// renderEstablishParamsPayload is render.surface.apply's params for a
// catalog-deploy-triggered ESTABLISHMENT: the same resolution
// renderApplyParamsPayload marshals, minus the two FSEQ fields
// — there is no sequence to resolve one against — plus the H3
// authorization tuple (generation, catalogRevision; "show" is already
// present) so a later boot resumes this exact assignment
// ([decideBootResume], internal/agent/bootresume.go) instead of discarding
// it the way any other unauthenticated apply already would.
//
// Omitting fseqFilename/fseqContentHash entirely (never sending them
// empty) is what makes this a valid render.surface.apply request at all:
// [renderApplyKnownKeys]' own doc comment (internal/agent/renderops.go)
// already states an assignment with no FSEQ content is a valid request,
// and buildFSEQAssignment's ok==false branch is exactly the "declared, no
// content yet" state this half needed and did not have to invent: the
// agent starts a [pipeline.NewIdleFrameWriter] with no sequence, which
// actually draws (and reports, through surface.output.mode/idleMode) this
// surface's configured render.settings.idleOutput until the first
// activateSurfaceRender (internal/agent/cueactivationrender.go) swaps a
// real FSEQ onto it.
type renderEstablishParamsPayload struct {
	SurfaceID       string                         `json:"surfaceId"`
	Show            string                         `json:"show"`
	Name            string                         `json:"name"`
	Node            string                         `json:"node"`
	ChannelRange    config.ShowSurfaceChannelRange `json:"channelRange"`
	Geometry        config.ShowSurfaceGeometry     `json:"geometry"`
	FrameRate       int                            `json:"frameRate"`
	Output          config.ShowSurfaceOutput       `json:"output"`
	IdleOutput      string                         `json:"idleOutput"`
	Generation      int64                          `json:"generation"`
	CatalogRevision string                         `json:"catalogRevision"`
}

// resolveRenderEstablishParams builds render.surface.apply's params for
// establishing surfaceID's assignment with NO sequence selected —
// cuecatalogdeploy.go's own establishRenderAssignments calls this once per
// show.surface a confirmed cuecatalog.deploy covers. generation and
// catalogRevision are the JUST-DEPLOYED catalog's own identity (never
// re-derived here), so the persisted assignment's authorization tuple
// matches exactly what the node holds.
//
// Reuses [handlers.resolveRenderSurfaceBase] — the identical show.surface/
// active-show/idleOutput resolution render.surface.apply performs — rather
// than a second resolution; see that function's own doc comment.
func (h *handlers) resolveRenderEstablishParams(ctx context.Context, nodeID, surfaceID string, generation int64, catalogRevision string) (map[string]any, *v1.Problem, error) {
	base, problem, err := h.resolveRenderSurfaceBase(ctx, nodeID, surfaceID)
	if err != nil || problem != nil {
		return nil, problem, err
	}

	raw, err := json.Marshal(renderEstablishParamsPayload{
		SurfaceID: surfaceID, Show: base.Payload.Show, Name: base.Payload.Name, Node: base.Payload.Node,
		ChannelRange: base.Payload.ChannelRange, Geometry: base.Payload.Geometry, FrameRate: base.Payload.FrameRate, Output: base.Payload.Output,
		IdleOutput: base.IdleOutput, Generation: generation, CatalogRevision: catalogRevision,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("encode render.surface.apply establishment params: %w", err)
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, nil, fmt.Errorf("decode render.surface.apply establishment params back into a map: %w", err)
	}
	return params, nil, nil
}

// renderSurfaceAssignmentEvidence reports whether nodeID's own
// surface.pipeline.state evidence for surfaceID is CURRENT evidence of an
// actual assignment — i.e. whether [nodeHoldsRenderAssignment] (internal/
// coordinator/fppreconcile/readiness.go) would already report this node as
// holding a render assignment for it — plus, when it is not, a witness
// string identifying the SPECIFIC evidence (or absence of it) behind that
// verdict: see [renderEstablishIdempotencyKey]'s own doc comment for why a
// caller that must re-establish needs more than a bare bool.
// establishRenderAssignment (cuecatalogdeploy.go) skips dispatching a
// no-sequence apply to any surface this reports assigned for real content:
// a catalog CAN be redeployed to a node with a surface already rendering
// real, cue-activated content — an operator adding a Cue mid-show, not
// only a post-reboot recovery — and unconditionally re-dispatching
// render.surface.apply with no sequence would blow that surface's real
// assignment away and replace it with an idle test pattern. Establishment
// exists only to fill the gap [ReadinessNodeRenderUnassigned] reports,
// never to touch a surface that is not in that gap.
//
// Freshness of evidence is NOT the same question as presence of an
// assignment: [mqttproto.RenderPipelineStateFailed] evidence is exactly as
// CURRENT as a real "running" reading (agent.go's boot-resume loop calls
// [pipeline.Supervisor.MarkResumeFailed] the moment a persisted assignment
// is discarded as unauthorized, or fails to resume — both stamp a FRESH
// StateFailed observation), but it is evidence of the OPPOSITE: this node
// holds no working assignment for this surface right now. Treating it as
// "already assigned" is precisely what let a reboot-then-immediate-
// redeploy establish nothing, recovering only once that evidence aged past
// [noderender.DefaultValidFor] and stopped satisfying StateAt's own
// currency check — a 45-second window that happened to save the original
// implementation from being caught by anything short of the exact
// reboot-then-immediate-redeploy sequence a real recovery test has to run.
//
// Reimplements nodeHoldsRenderAssignment's own value-bearing-evidence
// check rather than importing fppreconcile (this package already mirrors
// that package's renderSignalPipelineState/renderNodeSourceFor
// independently — evaluateRenderSurfaceState's own doc comment states the
// same each-side-of-a-layering-boundary convention).
func (h *handlers) renderSurfaceAssignmentEvidence(ctx context.Context, nodeID, surfaceID string) (assigned bool, witness string, err error) {
	if h.deps.Observations == nil {
		return false, "no-observations-store", nil
	}
	kind := observation.ResourceSurface
	sig := observation.SignalID(renderSignalPipelineState)
	wantSource := renderNodeSourceFor(nodeID)
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{ResourceKind: &kind, ResourceID: &surfaceID, Signal: &sig})
	if err != nil {
		return false, "", fmt.Errorf("read surface.pipeline.state for surface %q: %w", surfaceID, err)
	}
	changedAt, haveChangedAt := h.renderPipelineChangedAt(ctx, kind, surfaceID, wantSource)
	for _, o := range obs {
		if o.Resource.Kind != kind || o.Resource.ID != surfaceID || o.Signal != sig || o.Source != wantSource {
			continue
		}
		if o.Absence != "" {
			return false, "absent:" + string(o.Absence) + "@" + renderEvidenceWitnessTimestamp(o, changedAt, haveChangedAt), nil
		}
		if o.StateAt(h.now()) != observation.StateCurrent {
			return false, "stale@" + renderEvidenceWitnessTimestamp(o, changedAt, haveChangedAt), nil
		}
		// Stopped, like failed, means no working assignment: a cleared surface
		// is not reported, so only one with nothing applied reads stopped.
		if value, _ := o.Value.(string); value == mqttproto.RenderPipelineStateFailed || value == mqttproto.RenderPipelineStateStopped {
			return false, value + "@" + renderEvidenceWitnessTimestamp(o, changedAt, haveChangedAt), nil
		}
		return true, "", nil
	}
	return false, renderEvidenceWitnessNone, nil
}

// renderEvidenceWitnessNone is the witness for a surface the node reports nothing about.
const renderEvidenceWitnessNone = "no-evidence"

// renderEvidenceWitnessTimestamp identifies WHEN o's evidence was produced.
// changedAt (the node's real transition time) is preferred over
// o.ObservedAt, which now tracks receipt time on a live report.
func renderEvidenceWitnessTimestamp(o observation.Observation, changedAt time.Time, haveChangedAt bool) string {
	if haveChangedAt {
		return changedAt.UTC().Format(time.RFC3339Nano)
	}
	if o.ObservedAt != nil {
		return o.ObservedAt.UTC().Format(time.RFC3339Nano)
	}
	return o.CollectedAt.UTC().Format(time.RFC3339Nano)
}

// renderSignalContentFSEQFilename mirrors internal/coordinator/collector/
// noderender.SignalSurfaceContentFSEQFilename's exact wire spelling,
// reimplemented here rather than imported for the identical each-side-of-a-
// layering-boundary reason renderSignalPipelineState's own doc comment
// gives one section above.
const renderSignalContentFSEQFilename = "surface.content.fseq_filename"

// renderSurfaceHasRealContent reports whether nodeID's own
// surface.content.fseq_filename evidence for surfaceID names an actual
// FSEQ right now — i.e. whether the CURRENT assignment
// [handlers.renderSurfaceAssignmentEvidence] reports as assigned is real,
// cue-activated (or manually applied) content, or merely
// establishRenderAssignment's own earlier no-sequence placeholder.
//
// establishRenderAssignment uses this to decide whether an
// already-assigned surface is safe to re-establish: internal/agent/
// renderreport.go's applyContentIdentity leaves this signal without a
// value (not applicable or not collected, never simply omitted) whenever
// the persisted assignment carries no fseqFilename, so "no current,
// value-bearing row" and "no real content" are the same question here. A
// no-sequence placeholder is not "real, cue-activated content" by
// [handlers.renderSurfaceAssignmentEvidence]'s own doc comment, so
// refreshing it (see renderEstablishIdempotencyKey) never risks the
// operator-adding-a-Cue-mid-show case that guard exists to protect.
func (h *handlers) renderSurfaceHasRealContent(ctx context.Context, nodeID, surfaceID string) (bool, error) {
	if h.deps.Observations == nil {
		return false, nil
	}
	kind := observation.ResourceSurface
	sig := observation.SignalID(renderSignalContentFSEQFilename)
	wantSource := renderNodeSourceFor(nodeID)
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{ResourceKind: &kind, ResourceID: &surfaceID, Signal: &sig})
	if err != nil {
		return false, fmt.Errorf("read surface.content.fseq_filename for surface %q: %w", surfaceID, err)
	}
	for _, o := range obs {
		if o.Resource.Kind != kind || o.Resource.ID != surfaceID || o.Signal != sig || o.Source != wantSource {
			continue
		}
		if o.Absence != "" {
			return false, nil
		}
		return o.StateAt(h.now()) == observation.StateCurrent, nil
	}
	return false, nil
}

// renderApplyParamsPayload's JSON key set matches
// internal/agent/renderops.go's renderApplyKnownKeys exactly (eleven keys,
// surfaceId plus the ten show.surface/asset/render.settings fields) — the
// same independently-reproduced-on-purpose relationship
// renderSurfaceIDPattern's own doc comment describes.
type renderApplyParamsPayload struct {
	SurfaceID       string                         `json:"surfaceId"`
	Show            string                         `json:"show"`
	Name            string                         `json:"name"`
	Node            string                         `json:"node"`
	ChannelRange    config.ShowSurfaceChannelRange `json:"channelRange"`
	Geometry        config.ShowSurfaceGeometry     `json:"geometry"`
	FrameRate       int                            `json:"frameRate"`
	Output          config.ShowSurfaceOutput       `json:"output"`
	FSEQFilename    string                         `json:"fseqFilename"`
	FSEQContentHash string                         `json:"fseqContentHash"`
	// IdleOutput is render.settings.idleOutput RESOLVED at dispatch time
	// (see resolveRenderApplyParams) — always one of black/hold/diagnostic,
	// never absent, because this function always resolves a concrete value
	// before building this payload.
	IdleOutput string `json:"idleOutput"`
}

// renderDispatchInput is [handlers.executeRenderDispatch]'s input, kept as
// its own struct so the HTTP wire adapter above and this core stay
// cleanly separated, matching FPPCommandInput's identical role one file
// over.
type renderDispatchInput struct {
	Action    string
	NodeID    string
	SurfaceID string
	// SequenceID is the caller's own apply request field, part of the
	// replay identity below. Empty for clear/restart/probe.
	SequenceID     string
	Params         map[string]any
	IdempotencyKey string
	DesiredState   string
	IssuerID       string
	IssuerName     string
	ClientAddr     string
	Form           identity.CredentialForm
	CredentialID   string
}

// renderRequestIdentity is the caller's own unresolved request shape,
// stored in commands.caller_intent tagged store.CallerIntentRenderRequest,
// never in the mutable params_json a resolution produces.
type renderRequestIdentity struct {
	Action     string `json:"action"`
	NodeID     string `json:"node"`
	SurfaceID  string `json:"surface"`
	SequenceID string `json:"sequenceId"`
}

func renderRequestIdentityFor(in renderDispatchInput) renderRequestIdentity {
	return renderRequestIdentity{Action: in.Action, NodeID: in.NodeID, SurfaceID: in.SurfaceID, SequenceID: in.SequenceID}
}

// executeRenderDispatch records the command (idempotency-first: a replayed
// key returns the existing row's own outcome rather than dispatching
// again), publishes it to the node's cmd topic, and resolves it from the
// node's own result for the command id. Only when no result decides it does
// it poll for signal evidence dated at or after dispatch. A nil error with a non-nil problem
// means "the request was refused"; a non-nil error means "something this
// coordinator cannot attribute to the caller went wrong" (rendered as a
// 500 by the caller).
// A blackout is the exception to that order: it is published first and recorded
// while it waits for the node's result.
func (h *handlers) executeRenderDispatch(ctx context.Context, now time.Time, in renderDispatchInput) (v1.RenderCommandResult, *v1.Problem, error) {
	if h.deps.Commands == nil {
		return v1.RenderCommandResult{}, nil, errors.New("no command store is configured")
	}
	if h.deps.RenderPublisher == nil {
		return v1.RenderCommandResult{}, nil, errors.New("no render command publisher is configured")
	}

	// canonicalParamsJSON (fppcommand_primitives.go): sorted keys, so a
	// stored row and a fresh call are byte-comparable.
	paramsJSON, err := canonicalParamsJSON(in.Params)
	if err != nil {
		return v1.RenderCommandResult{}, nil, fmt.Errorf("encode params: %w", err)
	}
	identityJSON, err := json.Marshal(renderRequestIdentityFor(in))
	if err != nil {
		return v1.RenderCommandResult{}, nil, fmt.Errorf("encode render request identity: %w", err)
	}

	// A blackout is a stop: it is sent first and recorded after (ADR-024 decision 11).
	isBlackout := in.Action == "render.surface.blackout"
	if isBlackout {
		if existing := h.earlierStop(ctx, in.IdempotencyKey); existing != nil {
			return h.replayBlackout(ctx, now, in, *existing)
		}
	}

	commandID := uuid.NewString()
	rec := store.CommandRecord{
		ID: commandID, IdempotencyKey: in.IdempotencyKey, Action: in.Action,
		TargetKind: "node", TargetID: in.NodeID, ParamsJSON: paramsJSON,
		IssuerPrincipalID: in.IssuerID, IssuerPrincipalName: in.IssuerName,
		CallerIntent:       store.FormatCallerIntent(store.CallerIntentRenderRequest, string(identityJSON)),
		ConfirmationMethod: "evidence", State: "pending",
	}
	if !isBlackout {
		if _, err := h.deps.Commands.InsertCommand(ctx, rec); err != nil {
			var dup *store.DuplicateCommandError
			if errors.As(err, &dup) {
				result, problem, rerr := h.resolveRenderCommandReplay(ctx, now, in, dup.Existing)
				return result, problem, rerr
			}
			return v1.RenderCommandResult{}, nil, fmt.Errorf("insert command: %w", err)
		}
	}

	topic, err := mqttproto.CmdTopic(in.NodeID)
	if err != nil {
		return v1.RenderCommandResult{}, nil, fmt.Errorf("build cmd topic: %w", err)
	}
	deadline := now.Add(renderCommandWireDeadline)
	payload := mqttproto.CmdPayload{
		CommandID: commandID, IdempotencyKey: in.IdempotencyKey, Action: in.Action,
		Target: mqttproto.CmdTarget{Kind: "node", ID: in.NodeID}, Params: in.Params,
		Issuer:             mqttproto.CmdIssuer{PrincipalID: in.IssuerID, PrincipalName: in.IssuerName},
		ConfirmationMethod: "evidence",
		Deadline:           &deadline,
	}
	env, err := mqttproto.NewCmdEnvelope(func() time.Time { return now }, in.NodeID, payload)
	if err != nil {
		return v1.RenderCommandResult{}, nil, fmt.Errorf("build cmd envelope: %w", err)
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		return v1.RenderCommandResult{}, nil, fmt.Errorf("marshal cmd envelope: %w", err)
	}

	// From here on, every write is on bgCtx: a caller walking away (an
	// abandoned HTTP client) must not be able to abort the dispatch, the
	// confirmation poll, or the post-dispatch bookkeeping.
	bgCtx := context.WithoutCancel(ctx)

	dispatchedAt := now

	// Every render command waits for the node's own result for this command
	// id: it is the primary evidence and wins over any signal reading.
	// nodeResult stays nil when none arrived or it did not decode.
	awaitDeadline := renderCommandConfirmDeadline
	if isBlackout {
		awaitDeadline = renderBlackoutResultAwaitDeadline
	}
	confirmUntil := time.Now().Add(renderCommandConfirmDeadline)
	resultTopic, err := mqttproto.ResultTopic(in.NodeID, commandID)
	if err != nil {
		return v1.RenderCommandResult{}, nil, fmt.Errorf("build result topic: %w", err)
	}
	var nodeResult *mqttproto.ResultPayload
	// awaitUnanswered is true only when the node sent no reply at all; an
	// undecodable reply means the node is reachable and still gets the poll.
	var awaitUnanswered bool
	request := broker.ResponseRequest{
		PublishTopic: topic, PublishPayload: rawEnv,
		PublishQoS: mqttproto.CmdDeliveryPolicy.QoS, PublishRetain: mqttproto.CmdDeliveryPolicy.Retain,
		ResponseTopic: resultTopic, ResponseQoS: mqttproto.ResultDeliveryPolicy.QoS,
		Deadline: awaitDeadline,
		Match: func(m broker.Message) bool {
			return renderResultCorrelates(m.Payload, in.NodeID, commandID, in.IdempotencyKey, in.Action)
		},
	}
	send := func(ctx context.Context) (broker.Message, error) {
		return h.deps.RenderPublisher.AwaitResponse(ctx, request)
	}
	var (
		msg      broker.Message
		awaitErr error
		replay   *store.CommandRecord
		// recorded and recordLost only ever change for a blackout.
		recorded, recordLost = true, false
	)
	if isBlackout {
		msg, awaitErr = sendStopThenRecord(bgCtx, send, func(unsent error) {
			failureNote := ""
			if unsent != nil {
				failureNote = "publish failed: " + unsent.Error()
			} else {
				rec.DispatchedAt, rec.State = &dispatchedAt, "dispatched"
			}
			replay, recorded, recordLost = h.recordSentStop(bgCtx, now, rec, renderAuditEntry(now, identity.AuditDispatch, in, commandID, failureNote), nil)
		})
		if replay != nil {
			return h.replayBlackout(bgCtx, now, in, h.latestStop(bgCtx, *replay))
		}
	} else {
		msg, awaitErr = send(bgCtx)
	}
	switch {
	case awaitErr == nil:
		nodeResult = renderNodeResult(msg.Payload)
	case errors.Is(awaitErr, broker.ErrResponseFailedBeforePublish), errors.Is(awaitErr, errRenderPublisherNotConfigured):
		// Nothing reached the wire. The command row stays "pending": an
		// honest record of a dispatch that could not reach the broker.
		if !isBlackout {
			h.writeRenderAudit(bgCtx, now, identity.AuditDispatch, in, commandID, "publish failed: "+awaitErr.Error())
		}
		return v1.RenderCommandResult{}, nil, fmt.Errorf("publish command: %w", awaitErr)
	default:
		awaitUnanswered = errors.Is(awaitErr, broker.ErrResponseDeadlineExceeded)
	}
	if isBlackout {
		// A blackout's short result wait does not eat into its signal poll.
		confirmUntil = time.Now().Add(renderCommandConfirmDeadline)
	} else {
		_ = h.updateCommandOutcomeBounded(bgCtx, commandID, store.CommandOutcomeUpdate{
			DispatchedAt: &dispatchedAt, State: strPtr("dispatched"),
		})
		h.writeRenderAudit(bgCtx, now, identity.AuditDispatch, in, commandID, "")
	}

	var confirmed bool
	var outcomeState, outcomeReason string
	// pipelineFailed is Finding 15: only confirmRenderCommand's own
	// evaluateRenderSurfaceState path can ever set it — a transport probe
	// has no desired pipeline STATE to match and never reports one failed.
	var pipelineFailed bool
	nodeOutcome := ""
	if nodeResult != nil {
		nodeOutcome = nodeResult.Outcome
	}
	switch {
	case nodeOutcome == mqttproto.OutcomeFailed || nodeOutcome == mqttproto.OutcomeRefused:
		// The node refused or failed this command. No signal reading may
		// confirm it, however fresh: a pipeline can be up with nothing drawn.
		confirmed, outcomeState, outcomeReason = false, string(observation.StateCurrent), renderNodeFailureReason(*nodeResult)
	case nodeOutcome == mqttproto.OutcomeConfirmed && !isBlackout && in.Action != "render.transport.probe":
		confirmed, outcomeState, outcomeReason = true, string(observation.StateCurrent), renderNodeConfirmedReason(*nodeResult)
	case isBlackout:
		blackoutRunning := renderBlackoutRunningFromResult(nodeResult)
		if blackoutRunning != nil && !*blackoutRunning {
			// No render pipeline is running on this surface, so it is
			// already dark: nothing will ever tick out a fresh
			// surface.output.mode reading to poll for, and no stop may
			// wait on one.
			confirmed, outcomeState, outcomeReason = true, string(observation.StateCurrent), "no render pipeline is running on this surface, so it is already dark"
		} else if awaitUnanswered {
			// Build item 5: the node did not answer the direct-result await
			// at all, so waiting out a further renderCommandConfirmDeadline
			// poll for a surface.output.mode reading only delays reporting
			// what is already the likely truth. One fresh check still wins
			// over reporting unconfirmed outright: a reading that arrived
			// independently (e.g. a retained delivery) still confirms.
			confirmed, outcomeState, outcomeReason = h.confirmRenderBlackoutAfterUnansweredAwait(bgCtx, in.NodeID, in.SurfaceID, dispatchedAt)
		} else {
			// A blackout never changes surface.pipeline.state (build item
			// 2: no pipeline restart on either path), so
			// confirmRenderCommand's own signal is the wrong evidence to
			// poll here — this is confirmed by surface.output.mode
			// instead, the same evidence the node's own frame writer
			// reports its forced black through.
			confirmed, outcomeState, outcomeReason = h.confirmRenderBlackout(bgCtx, in.NodeID, in.SurfaceID, dispatchedAt, confirmUntil)
		}
	case in.Action == "render.transport.probe":
		// No desired STATE to match (unlike apply/clear/restart): a probe
		// that correctly reports the runtime absent is just as confirmed
		// as one that reports it present. See confirmRenderTransportProbe.
		// The answer is the reading itself, so any node result short of a
		// failure still resolves from this signal read.
		confirmed, outcomeState, outcomeReason = h.confirmRenderTransportProbe(bgCtx, in.NodeID, in.SurfaceID, dispatchedAt, confirmUntil)
	default:
		// The fallback when no node result decided the command: a
		// surface.pipeline.state transition dated at or after dispatch.
		// evaluateRenderSurfaceState fences on the node's real transition
		// time, so a reading from before this command never confirms it.
		// Confirmed against a real agent (test/integration/render_dispatch_test.go).
		confirmed, outcomeState, outcomeReason, pipelineFailed = h.confirmRenderCommand(bgCtx, in.NodeID, in.SurfaceID, in.DesiredState, dispatchedAt, confirmUntil)
	}
	resolvedAt := h.now()
	outcome := "unconfirmed"
	if confirmed {
		outcome = "confirmed"
	}
	resultJSON, _ := json.Marshal(commandResultPayload{Outcome: outcome, PipelineFailed: pipelineFailed})
	resolution := store.CommandOutcomeUpdate{
		ResolvedAt: &resolvedAt, State: strPtr("resolved"),
		ResultJSON: strPtr(string(resultJSON)), OutcomeState: &outcomeState, OutcomeReason: &outcomeReason,
	}
	switch {
	case !isBlackout:
		_ = h.updateCommandOutcomeBounded(bgCtx, commandID, resolution)
	case recorded:
		if err := h.updateStopOutcome(bgCtx, commandID, resolution); err != nil {
			h.logWarn("failed to record a blackout's outcome", "commandId", commandID, "error", err)
		}
	}

	entry := identity.AuditEntry{
		Timestamp: h.now(), PrincipalID: in.IssuerID, PrincipalName: in.IssuerName,
		Form: in.Form, CredentialID: in.CredentialID, ClientAddr: in.ClientAddr,
		Action: in.Action, Target: "node:" + in.NodeID + "/surface:" + in.SurfaceID,
		IdempotencyKey: in.IdempotencyKey, Kind: identity.AuditOutcome, CommandID: commandID,
		Outcome: outcome, OutcomeState: outcomeState, OutcomeReason: outcomeReason,
	}
	if isBlackout {
		if saved := h.writeStopAudit(bgCtx, now, entry); !saved || recordLost {
			h.logWarn("a blackout was sent but its record is missing or incomplete", "commandId", commandID, "outcome", outcome, "reason", outcomeReason)
			switch {
			case nodeOutcome == mqttproto.OutcomeFailed || nodeOutcome == mqttproto.OutcomeRefused:
				// The node's own reason matters more to the operator than the lost record.
			case confirmed:
				outcomeReason = blackoutUnsavedReason
			default:
				outcomeReason = blackoutUnconfirmedUnsavedReason
			}
		}
	} else if h.deps.Identity != nil {
		if err := h.deps.Identity.WriteAudit(bgCtx, entry); err != nil {
			// The event this entry records already happened and cannot be
			// un-recorded; refusing the response here would only deny the
			// operator the record of it, never protect them from
			// anything — the same reasoning
			// degradedAttributionReasonPostDispatch names for FPP
			// commands (fppcommand_handler.go).
			h.logWarn("render command outcome audit write failed", "commandId", commandID, "error", err)
		}
	}

	dispatchedFmt := formatTime(dispatchedAt)
	resolvedFmt := formatTime(resolvedAt)
	return v1.RenderCommandResult{
		CommandID: commandID, IdempotencyKey: in.IdempotencyKey, Action: in.Action,
		NodeID: in.NodeID, SurfaceID: in.SurfaceID, Replay: false,
		Outcome: outcome, OutcomeState: outcomeState, OutcomeReason: outcomeReason,
		PipelineFailed: pipelineFailed,
		DispatchedAt:   dispatchedFmt, ResolvedAt: &resolvedFmt,
		IdleOutput: idleOutputFromParams(in.Params),
	}, nil, nil
}

// idleOutputFromParams reads params["idleOutput"] back out of the very map
// resolveRenderApplyParams built — empty (never a default) for
// clear/restart/probe, whose params never carry it.
func idleOutputFromParams(params map[string]any) string {
	v, _ := params["idleOutput"].(string)
	return v
}

// writeRenderAudit is the dispatch-side (pre-outcome) best-effort audit
// entry. Never blocks the caller — see executeRenderDispatch's own outcome
// audit comment for why an audit-write failure never withholds a render
// command: refusing to dispatch would make an unwritable audit log a way
// to stop a surface from rendering, which this project's reliability goal
// forbids for anything short of the ADR-024 decision-11 fail-closed
// class (config:write, principal:write) render commands are not part of.
func (h *handlers) writeRenderAudit(ctx context.Context, now time.Time, kind identity.AuditKind, in renderDispatchInput, commandID, failureNote string) {
	if h.deps.Identity == nil {
		return
	}
	if err := h.deps.Identity.WriteAudit(ctx, renderAuditEntry(now, kind, in, commandID, failureNote)); err != nil {
		h.logWarn("render command dispatch audit write failed", "commandId", commandID, "error", err)
	}
}

func renderAuditEntry(now time.Time, kind identity.AuditKind, in renderDispatchInput, commandID, failureNote string) identity.AuditEntry {
	entry := identity.AuditEntry{
		Timestamp: now, PrincipalID: in.IssuerID, PrincipalName: in.IssuerName,
		Form: in.Form, CredentialID: in.CredentialID, ClientAddr: in.ClientAddr,
		Action: in.Action, Target: "node:" + in.NodeID + "/surface:" + in.SurfaceID,
		IdempotencyKey: in.IdempotencyKey, Kind: kind, CommandID: commandID,
	}
	if failureNote != "" {
		entry.Params = map[string]any{"dispatchFailure": failureNote}
	}
	return entry
}

// These replace a blackout's own reason when its record was lost, unless the node
// refused or failed it.
const (
	blackoutUnsavedReason            = "The blackout was confirmed, but its record is missing or incomplete. Check the disk space on the coordinator."
	blackoutUnconfirmedUnsavedReason = "The blackout was sent but not confirmed, and its record is missing or incomplete. Check the surface, then the disk space on the coordinator."
)

// replayBlackout answers a blackout whose key is already recorded, within the limit
// of a write that follows a stop.
func (h *handlers) replayBlackout(ctx context.Context, now time.Time, in renderDispatchInput, existing store.CommandRecord) (v1.RenderCommandResult, *v1.Problem, error) {
	ctx, cancel := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancel()
	return h.resolveRenderCommandReplay(ctx, now, in, existing)
}

// confirmRenderCommand polls surface.pipeline.state for evidence dated at
// or after dispatchedAt reporting wantState, bounded by
// renderCommandConfirmDeadline — the same never-a-pre-existing-reading
// fence resolveConfirmationEvidence applies for FPP commands
// (fppcommand_evidence.go), reimplemented here for observation.
// ResourceSurface rather than observation.ResourceFPP. nodeID is the node
// THIS dispatch was sent to — see evaluateRenderSurfaceState for why that
// matters.
func (h *handlers) confirmRenderCommand(ctx context.Context, nodeID, surfaceID, wantState string, dispatchedAt time.Time, absDeadline time.Time) (confirmed bool, outcomeState, outcomeReason string, pipelineFailed bool) {
	if h.deps.Observations == nil {
		return false, string(observation.StateNotCollected), "no observation source is configured", false
	}
	ticker := time.NewTicker(renderCommandPollInterval)
	defer ticker.Stop()

	for {
		confirmed, outcomeState, outcomeReason, pipelineFailed = h.evaluateRenderSurfaceState(ctx, nodeID, surfaceID, wantState, dispatchedAt)
		if confirmed {
			return true, outcomeState, outcomeReason, false
		}
		if !time.Now().Before(absDeadline) {
			return false, outcomeState, outcomeReason, pipelineFailed
		}
		select {
		case <-ctx.Done():
			return false, string(observation.StateUnknownAge), "confirmation aborted before the deadline: " + ctx.Err().Error(), false
		case <-ticker.C:
		}
	}
}

const renderSignalPipelineState = "surface.pipeline.state"

// renderSignalPipelineChangedAt mirrors internal/coordinator/collector/
// noderender.SignalSurfacePipelineChangedAt: its value is the node's own
// last real pipeline-state transition time (RFC3339Nano UTC).
const renderSignalPipelineChangedAt = "surface.pipeline.changed_at"

// renderNodeSourceFor mirrors internal/coordinator/collector/noderender.
// SourceFor's exact wire format (that package's SourceName constant plus a
// ':' plus the node id) without importing that collector package — this
// package's own TestPackageNeverImportsACollector (resolumeinstances_test.go)
// forbids importing any internal/coordinator/collector/... package at all,
// so GET /resolume/instances and this API stay servable from stored
// evidence with no client capable of reaching a live device. Both sides of
// this format are pinned by TestRenderNodeSourceForMatchesNodeRenderPackage.
func renderNodeSourceFor(nodeID string) string {
	return "node-render:" + nodeID
}

// evaluateRenderSurfaceState reads the surface.pipeline.state evidence
// belonging specifically to the node this command was dispatched to
// (renderNodeSourceFor(nodeID)), never a value ResolveObservations picked
// among every node that has ever reported surfaceID. Two nodes CAN both
// hold a row for the same surfaceID — a surface reassigned mid-transition,
// or a cleared runner (see internal/agent/pipeline.Supervisor.Clear) whose
// old node kept reporting it — and reading the resolved (i.e. most-recent-
// across-every-node) winner would let a stale reading from a DIFFERENT node
// confirm or unconfirm a command this dispatch never touched. This is the
// same schemaV4 (resource, signal, source) row noderender.Collector wrote,
// so the source's own identity already disambiguates it, with no
// resolution needed for a caller that knows exactly which node it dispatched to.
func (h *handlers) evaluateRenderSurfaceState(ctx context.Context, nodeID, surfaceID, wantState string, notBefore time.Time) (confirmed bool, outcomeState, outcomeReason string, pipelineFailed bool) {
	kind := observation.ResourceSurface
	wantSource := renderNodeSourceFor(nodeID)
	stateSig := observation.SignalID(renderSignalPipelineState)
	changedSig := observation.SignalID(renderSignalPipelineChangedAt)

	// Both signals come from ONE query result, never two separate reads: a
	// poll committing between them could pair a pre-dispatch state with a
	// post-dispatch changed_at (rows only ever move forward).
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{ResourceKind: &kind, ResourceID: &surfaceID})
	if err != nil {
		return false, string(observation.StateCollectionFailed), "Render command unconfirmed: output state could not be read.", false
	}
	var o, changedAtRow observation.Observation
	var foundState, foundChangedAt bool
	for _, cand := range obs {
		if cand.Resource.Kind != kind || cand.Resource.ID != surfaceID || cand.Source != wantSource {
			continue
		}
		switch cand.Signal {
		case stateSig:
			o, foundState = cand, true
		case changedSig:
			changedAtRow, foundChangedAt = cand, true
		}
	}
	if !foundState {
		return false, string(observation.StateNotCollected), fmt.Sprintf("Node %s has not reported this output yet.", nodeID), false
	}
	// A surface this node explicitly stops reporting, with a reason
	// (noderender.Collector.Poll's dropped-surface absence — see that
	// package), IS evidence the pipeline is gone: ADR-003's "evidence that
	// observed state moved", exactly as much as an explicit "stopped"
	// value would be. This absence carries no node-clock ObservedAt (there
	// is no sample to date), so it is fenced on CollectedAt — the moment
	// THIS coordinator's own poll actually noticed the drop, which is real
	// evidence of a transition for an absence row, unlike CollectedAt on a
	// value-bearing row (see below). Only wantState=="stopped"
	// (render.surface.clear) accepts this: render.surface.apply/
	// render.pipeline.restart want "running", which an absence can never
	// satisfy.
	if o.Absence == observation.StateNotCollected {
		if o.CollectedAt.Before(notBefore) {
			return false, string(observation.StateNotCollected), "The node has not reported this output since the command was sent. Check again in a moment.", false
		}
		if wantState == mqttproto.RenderPipelineStateStopped {
			return true, string(observation.StateCurrent), fmt.Sprintf("The output is now %s.", wantState), false
		}
		return false, string(o.Absence), fmt.Sprintf("The node no longer reports this output, and it should be %s.", wantState), false
	}

	// Value-bearing evidence is fenced on the node's real transition time,
	// never CollectedAt. surface.pipeline.changed_at's VALUE is preferred;
	// o.ObservedAt is the fallback ONLY when changed_at is entirely absent.
	transitionAt, changedOutcome, _ := classifyChangedAt(changedAtRow, foundChangedAt)
	switch changedOutcome {
	case changedAtNotCollected:
		return false, string(observation.StateUnknownAge), fmt.Sprintf("Node %s: render command unconfirmed because the output change time is missing.", nodeID), false
	case changedAtUnparsable:
		return false, string(observation.StateCollectionFailed), fmt.Sprintf("Node %s: render command unconfirmed because the output change time is invalid.", nodeID), false
	case changedAtAbsent:
		if o.ObservedAt == nil {
			return false, string(observation.StateUnknownAge), fmt.Sprintf(
				"Node %s: output report has no timestamp. A new report could not be confirmed.", nodeID), false
		}
		transitionAt = *o.ObservedAt
	}
	if transitionAt.Before(notBefore) {
		return false, string(observation.StateNotCollected), "The node has not reported a change since the command was sent. Check again in a moment.", false
	}

	state := o.StateAt(h.now())
	if state != observation.StateCurrent {
		return false, string(state), "Render command unconfirmed: no current output report.", false
	}
	v, _ := o.Value.(string)
	if v == wantState {
		return true, string(state), fmt.Sprintf("The output is now %s.", v), false
	}
	// Finding 15: the pipeline's own reported value is distinct,
	// structured evidence — not merely "some other state" — exactly when
	// it equals mqttproto.RenderPipelineStateFailed. This is the ONLY
	// place PipelineFailed is ever set true; everywhere else in this
	// function it is false because the branch that fired is either
	// confirmation itself or a state that genuinely isn't "failed".
	pipelineFailed = v == mqttproto.RenderPipelineStateFailed
	return false, string(state), fmt.Sprintf("The output is %v and should be %s.", o.Value, wantState), pipelineFailed
}

// changedAtOutcome distinguishes why a surface.pipeline.changed_at read did
// not yield a usable transition time, since each cause demands a different
// confirmation verdict (see [classifyChangedAt]).
type changedAtOutcome int

const (
	changedAtFound        changedAtOutcome = iota // a real, parseable transition time
	changedAtAbsent                               // no row at all: fall back to state's own ObservedAt
	changedAtNotCollected                         // an explicit not-collected row: deny confirmation, unknown age
	changedAtUnparsable                           // a row with a value that is not a valid timestamp
)

// classifyChangedAt turns one surface.pipeline.changed_at reading (or its
// absence, when found is false) into a transition time and which outcome
// produced it. Only [changedAtAbsent] is safe to fall back from.
func classifyChangedAt(o observation.Observation, found bool) (time.Time, changedAtOutcome, string) {
	if !found {
		return time.Time{}, changedAtAbsent, ""
	}
	if o.Absence != "" {
		return time.Time{}, changedAtNotCollected, string(o.Absence)
	}
	v, ok := o.Value.(string)
	if !ok {
		return time.Time{}, changedAtUnparsable, fmt.Sprintf("value %v is not a string", o.Value)
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, changedAtUnparsable, err.Error()
	}
	return t, changedAtFound, ""
}

// renderPipelineChangedAt reads surface.pipeline.changed_at for
// (surfaceID, source), reporting its transition time or false for any
// outcome other than [changedAtFound], a store error included.
func (h *handlers) renderPipelineChangedAt(ctx context.Context, kind observation.ResourceKind, surfaceID, source string) (time.Time, bool) {
	sig := observation.SignalID(renderSignalPipelineChangedAt)
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{ResourceKind: &kind, ResourceID: &surfaceID, Signal: &sig})
	if err != nil {
		return time.Time{}, false
	}
	var cand observation.Observation
	var found bool
	for _, o := range obs {
		if o.Resource.Kind == kind && o.Resource.ID == surfaceID && o.Signal == sig && o.Source == source {
			cand, found = o, true
			break
		}
	}
	t, outcome, _ := classifyChangedAt(cand, found)
	return t, outcome == changedAtFound
}

// renderSignalTransportAvailable is the signal
// internal/coordinator/collector/noderender renders from
// [mqttproto.RenderSurfaceReport.TransportAvailable].
const renderSignalTransportAvailable = "surface.transport.available"

// confirmRenderTransportProbe polls surface.transport.available for
// evidence dated at or after dispatchedAt, the same poll shape
// confirmRenderCommand uses for surface.pipeline.state. nodeID is the node
// THIS probe was dispatched to — see evaluateRenderTransportProbe for why
// that matters, the same reason evaluateRenderSurfaceState takes it.
func (h *handlers) confirmRenderTransportProbe(ctx context.Context, nodeID, surfaceID string, dispatchedAt time.Time, absDeadline time.Time) (confirmed bool, outcomeState, outcomeReason string) {
	if h.deps.Observations == nil {
		return false, string(observation.StateNotCollected), "no observation source is configured"
	}
	ticker := time.NewTicker(renderCommandPollInterval)
	defer ticker.Stop()

	for {
		confirmed, outcomeState, outcomeReason = h.evaluateRenderTransportProbe(ctx, nodeID, surfaceID, dispatchedAt)
		if confirmed {
			return true, outcomeState, outcomeReason
		}
		if !time.Now().Before(absDeadline) {
			return false, outcomeState, outcomeReason
		}
		select {
		case <-ctx.Done():
			return false, string(observation.StateUnknownAge), "confirmation aborted before the deadline: " + ctx.Err().Error()
		case <-ticker.C:
		}
	}
}

// evaluateRenderTransportProbe reports confirmed=true once a fresh
// surface.transport.available reading (dated at or after notBefore) exists
// for surfaceID, from the node this probe was dispatched to — deliberately
// regardless of its VALUE. Unlike evaluateRenderSurfaceState, which confirms
// only a specific desired pipeline state, a probe has no desired transport
// value: an operator asking "can this node send NDI now?" is equally well
// answered by true and by false. Refusing to confirm a correctly-reported
// false would make "the runtime genuinely is not installed" indistinguishable
// from "the probe never ran," which is exactly the false-claim direction
// ADR-026 decision 6 forbids. Filtered to renderNodeSourceFor(nodeID) rather
// than resolved across every node that has ever reported surfaceID, for the
// identical reason evaluateRenderSurfaceState is: a stale reading from a
// DIFFERENT node must never confirm or unconfirm a probe this dispatch never
// touched.
func (h *handlers) evaluateRenderTransportProbe(ctx context.Context, nodeID, surfaceID string, notBefore time.Time) (confirmed bool, outcomeState, outcomeReason string) {
	kind := observation.ResourceSurface
	sig := observation.SignalID(renderSignalTransportAvailable)
	wantSource := renderNodeSourceFor(nodeID)
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{ResourceKind: &kind, ResourceID: &surfaceID, Signal: &sig})
	if err != nil {
		return false, string(observation.StateCollectionFailed), "Output check unconfirmed: the result could not be read."
	}
	var o observation.Observation
	var found bool
	for _, cand := range obs {
		if cand.Resource.Kind == kind && cand.Resource.ID == surfaceID && cand.Signal == sig && cand.Source == wantSource {
			o = cand
			found = true
			break
		}
	}
	if !found {
		return false, string(observation.StateNotCollected), fmt.Sprintf("Node %s has not reported the output check yet.", nodeID)
	}
	src := o.Source
	if src == "" {
		src = "unknown source"
	}
	// Fenced on ObservedAt, not CollectedAt — the identical fix
	// evaluateRenderSurfaceState applies for Finding 4: the node's own
	// clock reading of when the probe result was true, never the
	// coordinator's receipt time.
	if o.ObservedAt == nil {
		return false, string(observation.StateUnknownAge), fmt.Sprintf(
			"Node %s's output check has no time, so it could not be confirmed as new.", nodeID)
	}
	if o.ObservedAt.Before(notBefore) {
		return false, string(observation.StateNotCollected), fmt.Sprintf(
			"No output reading has arrived since this check was sent at %s. The latest is from %s via %s.",
			notBefore.Format(time.RFC3339), o.ObservedAt.Format(time.RFC3339), src)
	}
	state := o.StateAt(h.now())
	if state != observation.StateCurrent {
		reason := o.Reason
		if reason == "" {
			reason = fmt.Sprintf("transport reading is %s", state)
		}
		return false, string(state), fmt.Sprintf("%s (via %s)", reason, src)
	}
	v, _ := o.Value.(bool)
	return true, string(state), fmt.Sprintf("The output is available: %v.", v)
}

// renderBlackoutResultAwaitDeadline bounds how long dispatchRenderCommand's
// blackout branch waits for the node's own direct command result before
// falling back to the ordinary surface.output.mode poll — generous margin
// over one MQTT round trip, far short of renderCommandConfirmDeadline: the
// node's blackoutSurface operation is synchronous (renderops.go's own doc
// comment), so a healthy node's result arrives almost immediately.
const renderBlackoutResultAwaitDeadline = 2 * time.Second

// renderResultCorrelates mirrors audiodispatch.go's identical
// audioResultCorrelates one file over: the result topic already names this
// command's id, but decoding and checking node/commandId/idempotencyKey/
// action keeps a message on the right topic with the wrong content from
// ever being mistaken for this command's own result.
func renderResultCorrelates(payload []byte, nodeID, commandID, idempotencyKey, action string) bool {
	env, err := mqttproto.DecodeEnvelope(payload)
	if err != nil || env.NodeID != nodeID {
		return false
	}
	res, err := mqttproto.DecodeResultPayload(env)
	if err != nil {
		return false
	}
	return res.CommandID == commandID && res.IdempotencyKey == idempotencyKey && res.Action == action
}

// renderNodeResult decodes the node's own result for a render command, or
// returns nil when the payload does not decode.
func renderNodeResult(payload []byte) *mqttproto.ResultPayload {
	env, err := mqttproto.DecodeEnvelope(payload)
	if err != nil {
		return nil
	}
	res, err := mqttproto.DecodeResultPayload(env)
	if err != nil {
		return nil
	}
	return &res
}

// renderNodeFailureReason is the operator-visible reason for a command the
// node failed or refused: the node's own reason text, unchanged.
func renderNodeFailureReason(res mqttproto.ResultPayload) string {
	if res.Reason != "" {
		return res.Reason
	}
	return "The node did not carry out the command and gave no reason."
}

// renderNodeConfirmedReason names the pipeline state the node's own result
// reported for a command it confirmed.
func renderNodeConfirmedReason(res mqttproto.ResultPayload) string {
	if res.Evidence != nil {
		if v, ok := res.Evidence.Value.(map[string]any); ok {
			if state, ok := v["state"].(string); ok && state != "" {
				return fmt.Sprintf("The node reports the output is %s.", state)
			}
		}
	}
	return "The node confirmed the command."
}

// renderBlackoutRunningFromResult reports the "running" field of
// render.surface.blackout's own result evidence (renderops.go's
// blackoutSurface), or nil when res is nil or carries no such field.
func renderBlackoutRunningFromResult(res *mqttproto.ResultPayload) *bool {
	if res == nil || res.Evidence == nil {
		return nil
	}
	v, ok := res.Evidence.Value.(map[string]any)
	if !ok {
		return nil
	}
	running, ok := v["running"].(bool)
	if !ok {
		return nil
	}
	return &running
}

// renderSignalOutputMode mirrors internal/coordinator/collector/noderender's
// own SignalSurfaceOutputMode ("surface.output.mode") wire spelling,
// independently reproduced for the identical each-side-of-a-layering-
// boundary reason renderSignalPipelineState's own doc comment gives one
// const above.
const renderSignalOutputMode = "surface.output.mode"

// confirmRenderBlackout polls surface.output.mode for evidence dated at or
// after dispatchedAt reporting [mqttproto.RenderDrawingBlackout] — build
// item 2: render.surface.blackout has no pipeline lifecycle transition to
// confirm against, so it is confirmed by the same draw-state signal
// render.surface.apply/clear/restart never touch, never by
// surface.pipeline.state.
func (h *handlers) confirmRenderBlackout(ctx context.Context, nodeID, surfaceID string, dispatchedAt time.Time, absDeadline time.Time) (confirmed bool, outcomeState, outcomeReason string) {
	if h.deps.Observations == nil {
		return false, string(observation.StateNotCollected), "no observation source is configured"
	}
	ticker := time.NewTicker(renderCommandPollInterval)
	defer ticker.Stop()

	for {
		confirmed, outcomeState, outcomeReason = h.evaluateRenderOutputMode(ctx, nodeID, surfaceID, mqttproto.RenderDrawingBlackout, dispatchedAt)
		if confirmed {
			return true, outcomeState, outcomeReason
		}
		if !time.Now().Before(absDeadline) {
			return false, outcomeState, outcomeReason
		}
		select {
		case <-ctx.Done():
			return false, string(observation.StateUnknownAge), "confirmation aborted before the deadline: " + ctx.Err().Error()
		case <-ticker.C:
		}
	}
}

// confirmRenderBlackoutAfterUnansweredAwait is build item 5's fast exit: it
// runs once, immediately, rather than confirmRenderBlackout's own
// up-to-renderCommandConfirmDeadline poll loop. It is only reached when the
// node never answered the direct-result await at all within
// renderBlackoutResultAwaitDeadline — a node that could not answer one MQTT
// round trip that quickly is not about to start answering surface.output.mode
// polls, so waiting out the full poll only delays telling the operator the
// node is not responding. A surface.output.mode reading that already
// arrived independently (a retained delivery, or one this process already
// held from an earlier poll) still confirms: this only skips WAITING for
// one that has not arrived yet, never a real one already on hand. The
// blackout command itself was already published before this is ever
// called, regardless of the outcome here.
func (h *handlers) confirmRenderBlackoutAfterUnansweredAwait(ctx context.Context, nodeID, surfaceID string, dispatchedAt time.Time) (confirmed bool, outcomeState, outcomeReason string) {
	confirmed, outcomeState, outcomeReason = h.evaluateRenderOutputMode(ctx, nodeID, surfaceID, mqttproto.RenderDrawingBlackout, dispatchedAt)
	if confirmed {
		return true, outcomeState, outcomeReason
	}
	return false, string(observation.StateNotCollected), fmt.Sprintf(
		"Node %s: blackout unconfirmed because no response arrived.", nodeID)
}

// evaluateRenderOutputMode reports confirmed=true once a fresh
// surface.output.mode reading (dated at or after notBefore) from the node
// this command was dispatched to equals want, mirroring
// evaluateRenderSurfaceState's identical fencing (source, ObservedAt,
// StateCurrent) for a different signal.
func (h *handlers) evaluateRenderOutputMode(ctx context.Context, nodeID, surfaceID, want string, notBefore time.Time) (confirmed bool, outcomeState, outcomeReason string) {
	kind := observation.ResourceSurface
	sig := observation.SignalID(renderSignalOutputMode)
	wantSource := renderNodeSourceFor(nodeID)
	obs, err := h.deps.Observations.ListObservations(ctx, ObservationFilter{ResourceKind: &kind, ResourceID: &surfaceID, Signal: &sig})
	if err != nil {
		return false, string(observation.StateCollectionFailed), "reading surface.output.mode for confirmation: " + err.Error()
	}
	var o observation.Observation
	var found bool
	for _, cand := range obs {
		if cand.Resource.Kind == kind && cand.Resource.ID == surfaceID && cand.Signal == sig && cand.Source == wantSource {
			o = cand
			found = true
			break
		}
	}
	if !found {
		return false, string(observation.StateNotCollected), fmt.Sprintf(
			"no surface.output.mode observation is recorded for this surface from node %s yet", nodeID)
	}
	src := o.Source
	if src == "" {
		src = "unknown source"
	}
	if o.ObservedAt == nil {
		return false, string(observation.StateUnknownAge), fmt.Sprintf(
			"Node %s's output mode reading has no time, so it cannot be confirmed as new.", nodeID)
	}
	if o.ObservedAt.Before(notBefore) {
		return false, string(observation.StateNotCollected), fmt.Sprintf(
			"No output mode reading has arrived since this command was sent at %s. The latest is from %s via %s.",
			notBefore.Format(time.RFC3339), o.ObservedAt.Format(time.RFC3339), src)
	}
	state := o.StateAt(h.now())
	if state != observation.StateCurrent {
		reason := o.Reason
		if reason == "" {
			reason = fmt.Sprintf("surface.output.mode reading state is %s", state)
		}
		return false, string(state), fmt.Sprintf("%s (via %s)", reason, src)
	}
	v, _ := o.Value.(string)
	if v == want {
		return true, string(state), fmt.Sprintf("surface.output.mode = %q (via %s)", v, src)
	}
	return false, string(state), fmt.Sprintf("surface.output.mode = %v, wanted %q (via %s)", o.Value, want, src)
}

// renderCommandReplayConflictProblem mirrors fppCommandReplayConflictProblem
// (problem.go): a key reused against a different action or node.
func renderCommandReplayConflictProblem(existingID, existingAction, existingNodeID, requestedAction, requestedNodeID string) v1.Problem {
	return v1.Problem{
		Type:   ProblemTypeConflict,
		Title:  "Idempotency key already used for a different command",
		Status: http.StatusConflict,
		Detail: replayedKeyDifferentCommandDetail,
	}
}

// renderCommandReplayIdentityConflictProblem mirrors
// renderCommandReplayConflictProblem one level down: same action and node,
// but a different surfaceId or (for apply) sequenceId.
func renderCommandReplayIdentityConflictProblem(existingID, action, nodeID string, existingSurfaceID, existingSequenceID, requestedSurfaceID, requestedSequenceID string) v1.Problem {
	return v1.Problem{
		Type:   ProblemTypeConflict,
		Title:  "Idempotency key already used with different parameters",
		Status: http.StatusConflict,
		Detail: replayedKeyDifferentSettingsDetail,
	}
}

// resolveRenderCommandReplay answers a replayed idempotency key against
// existing's own stored row, judged against the caller's request identity
// rather than any resolution: an identical replay returns existing's own
// result verbatim; anything else is a conflict, dispatching nothing. Called
// both pre-resolution and from executeRenderDispatch's post-insert race —
// the idempotency_key UNIQUE constraint remains the sole authority on
// whether a duplicate exists; this only decides how to answer one. Every
// exit writes an AuditReplay entry, matching resolveFPPCommandReplay's
// entry shape (fppcommand_dispatch.go).
func (h *handlers) resolveRenderCommandReplay(ctx context.Context, now time.Time, in renderDispatchInput, existing store.CommandRecord) (v1.RenderCommandResult, *v1.Problem, error) {
	if existing.Action != in.Action || existing.TargetID != in.NodeID {
		p := renderCommandReplayConflictProblem(existing.ID, existing.Action, existing.TargetID, in.Action, in.NodeID)
		h.writeRenderAudit(ctx, now, identity.AuditReplay, in, existing.ID, "")
		return v1.RenderCommandResult{}, &p, nil
	}

	want := renderRequestIdentityFor(in)
	var got renderRequestIdentity
	matched := false
	// existing.Action/TargetID are already checked above, so this row's
	// caller_intent can only be this route's own render-request family:
	// [store.CallerIntentPayload] strips the store.CallerIntentRenderRequest
	// tag when present and falls back to the raw value for a row written
	// before this tagging scheme existed.
	if payload, _ := store.CallerIntentPayload(store.CallerIntentRenderRequest, existing.CallerIntent); payload != "" {
		if err := json.Unmarshal([]byte(payload), &got); err == nil {
			matched = got == want
		}
	}
	if !matched {
		p := renderCommandReplayIdentityConflictProblem(existing.ID, in.Action, in.NodeID, got.SurfaceID, got.SequenceID, want.SurfaceID, want.SequenceID)
		h.writeRenderAudit(ctx, now, identity.AuditReplay, in, existing.ID, "")
		return v1.RenderCommandResult{}, &p, nil
	}

	h.writeRenderAudit(ctx, now, identity.AuditReplay, in, existing.ID, "")
	return renderCommandResultFromRecord(existing, true), nil, nil
}

// renderCommandResultFromRecord renders a replayed command's already-
// resolved outcome from its stored row, decoding ResultJSON's outcome
// field (mirroring commandResultPayload's shape).
func renderCommandResultFromRecord(rec store.CommandRecord, replay bool) v1.RenderCommandResult {
	var res commandResultPayload
	_ = json.Unmarshal([]byte(rec.ResultJSON), &res)
	var resolvedAt *string
	if rec.ResolvedAt != nil {
		resolvedAt = strPtr(formatTime(*rec.ResolvedAt))
	}
	dispatchedAt := ""
	if rec.DispatchedAt != nil {
		dispatchedAt = formatTime(*rec.DispatchedAt)
	}
	nodeID := rec.TargetID
	surfaceID := ""
	if params := decodeSurfaceIDFromParamsJSON(rec.ParamsJSON); params != "" {
		surfaceID = params
	}
	return v1.RenderCommandResult{
		CommandID: rec.ID, IdempotencyKey: rec.IdempotencyKey, Action: rec.Action,
		NodeID: nodeID, SurfaceID: surfaceID, Replay: replay,
		Outcome: res.Outcome, OutcomeState: rec.OutcomeState, OutcomeReason: rec.OutcomeReason,
		PipelineFailed: res.PipelineFailed,
		DispatchedAt:   dispatchedAt, ResolvedAt: resolvedAt,
		IdleOutput: decodeIdleOutputFromParamsJSON(rec.ParamsJSON),
	}
}

// decodeIdleOutputFromParamsJSON mirrors decodeSurfaceIDFromParamsJSON one
// field over, for a replayed idempotency key's already-resolved idleOutput.
func decodeIdleOutputFromParamsJSON(raw string) string {
	var p struct {
		IdleOutput string `json:"idleOutput"`
	}
	_ = json.Unmarshal([]byte(raw), &p)
	return p.IdleOutput
}

func decodeSurfaceIDFromParamsJSON(raw string) string {
	var p struct {
		SurfaceID string `json:"surfaceId"`
	}
	_ = json.Unmarshal([]byte(raw), &p)
	return p.SurfaceID
}
