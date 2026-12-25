package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/cueactivate"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
	"github.com/showmeshsystems/showmesh/pkg/cueauth"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// This file is Track H seam H4's coordinator-side dispatch of the
// runner-neutral cue.activate operation (TRACK-H-cues-and-playlists.md
// section H4, docs/build/IDENTIFIER-REGISTER.md's own "cue.activate"
// reservation). It is shaped like cuecatalogdeploy.go's own dispatch core,
// NOT renderdispatch.go's: record the command durably (idempotency-first),
// publish it, and await the NODE'S OWN result on its result topic before
// recording anything as accepted — a bare successful publish is never
// conflated with acceptance (ADR-003). A node that refuses an activation
// (cross-show, stale-catalog, or any other TRACK-H-H3-SPEC.md section 6
// outcome) reports that refusal in its own result, and this file records
// it, with its outcome and evidence, exactly as it would a confirmed
// activation — never silently as "dispatched" the way a bare publish-and-
// forget would.
//
// [cueactivate.Decide] resolves WHAT to dispatch; [cueactivate.Authorize]
// is called here, immediately before every single publish, as this
// coordinator's own independent refusal check (TRACK-H-H3-SPEC.md section
// 6) — never trusted from whatever [cueactivate.Decide] itself computed,
// which may be stale by the time a queued or retried dispatch actually
// reaches the wire. Authorize's refusal and the node's OWN refusal are
// deliberately two distinct things this file records distinctly
// (AuthorizeOutcome vs. NodeOutcome below): one never reached the wire,
// the other did and was refused there — collapsing them would lose
// exactly the "did this node actually see and refuse it" evidence H3
// spec section 6 exists to preserve.

// BrokerConnectionState is [Dependencies.BrokerConnection]'s own
// dependency shape: this coordinator's own MQTT broker connection, reduced
// to the one fact [cueactivate.Authorize]'s reconnect-staleness allowance
// needs. *broker.BrokerManager satisfies this directly via its own
// ConnectedSince method, no adapter needed, matching RenderPublisher and
// AudioSessionPublisher's identical "the real dependency already has this
// method" wiring immediately below in this file.
type BrokerConnectionState interface {
	// ConnectedSince returns the last time this coordinator's own broker
	// connection came up, or the zero time if it has never connected.
	ConnectedSince() time.Time
}

// cueActivationConfirmDeadline bounds how long a cue.activate dispatch
// waits for the node's own result-topic reply — mirrors
// cueCatalogDeployConfirmDeadline's identical role and reasoning one file
// over (cuecatalogdeploy.go). A package var, not a const, only so a test
// can shrink it deterministically; no runtime configuration ever
// reassigns it.
var cueActivationConfirmDeadline = 15 * time.Second

// cueActivationWireDeadline bounds how stale a cue.activate may be before
// the agent refuses it: a late activation directly desyncs show-visible
// playback from operator/timeline intent.
const cueActivationWireDeadline = 60 * time.Second

// cueActivationNodeOutcomeAuthorized is the exact string
// internal/agent/cueactivationops.go's activate reports (in its
// node.cue_activation.outcome evidence Value's own "outcome" field) when
// its own [cueauth.CheckLazy] passed and every declared output applied
// without error. It is independently reproduced here, not imported —
// this package must never import internal/agent (pkg/cuecatalog's own
// doc comment states the identical boundary) — matching this codebase's
// standing each-side-of-a-wire-boundary convention.
const cueActivationNodeOutcomeAuthorized = "authorized"

// cueActivationIssuer identifies who a cue.activate (or a blackAndSilence
// mismatch effect's render.surface.blackout) dispatch is attributed to, in
// its audit entry and command envelope — mirrors FPPCommandIssuer's own
// doc comment (fppcommand_dispatch.go) one seam over: never a degraded
// "system" identity, always the real principal whose OWN authenticated
// request (the FPP plugin's observation POST, or an operator's manual
// re-trigger) is what set this dispatch in motion.
type cueActivationIssuer struct {
	PrincipalID   string
	PrincipalName string
	Form          identity.CredentialForm
	CredentialID  string
}

// cueActivationDispatchOutcome is one node's own dispatch result.
type cueActivationDispatchOutcome struct {
	NodeID string

	// Dispatched reports whether this activation reached the node's own
	// cmd topic (a successful publish) — never, by itself, evidence the
	// node accepted it. See Confirmed.
	Dispatched bool

	// Confirmed reports whether the NODE'S OWN result reported this
	// activation authorized and applied — TRACK-H-cues-and-playlists.md
	// section H4/ADR-003's "confirmation is the node's own result", never
	// inferred from Dispatched alone.
	Confirmed bool

	// AuthorizeOutcome is set only when THIS coordinator's own
	// [cueactivate.Authorize] refused — nothing was ever published for
	// this node.
	AuthorizeOutcome cueauth.Outcome

	// AuthorizeReason is [cueactivate.Authorize]'s own detail text,
	// populated only when AuthorizeOutcome is [cueauth.OutcomeAssetMissing]:
	// names the sequence and the asset the refusal is actually about,
	// never just the bare outcome string.
	AuthorizeReason string

	// HeldReason is set only when an emergency stop or a weather delay came
	// before this activation was sent. Nothing was published for this node.
	HeldReason string

	// RefusedCueOutputs is [cueactivate.Authorize]'s own resolved
	// [cuecatalog.Outputs] for the Activation's CueID on this node —
	// populated whenever Authorize found the Cue in nodeID's catalog at
	// all, regardless of whether it authorized or refused. A scoped
	// fail-to-black (see assetMissingFailToBlackTargets) reads this to
	// clear only the outputs this specific Cue actually declares, never
	// every surface or audio session on the node: an audio-only Cue's
	// refusal must never touch a render surface, and vice versa. Set for
	// BOTH kinds of asset-missing refusal this seam can see — this
	// coordinator's own pre-dispatch AuthorizeOutcome refusal, and the
	// node's own post-dispatch NodeOutcome refusal, since Authorize runs
	// (and resolves this) on every dispatch attempt regardless of which
	// side ultimately refuses.
	RefusedCueOutputs cuecatalog.Outputs

	// NodeOutcome is set once a result was actually received from the
	// node (or replayed from one previously received): either
	// [cueActivationNodeOutcomeAuthorized] or one of [cueauth.Outcome]'s
	// refusal strings, or "apply-failed" (internal/agent/
	// cueactivationops.go's own vocabulary for a Cue that authorized but
	// whose declared output failed to apply). Empty when no node result
	// was ever received (a coordinator-side dispatch error, or an
	// unconfirmed/timed-out await).
	NodeOutcome string

	// UnalignedReason is set only alongside Confirmed==true: this node's
	// own activation missed its scheduled start instant and started on
	// arrival instead (internal/agent/cueactivationaudio.go's
	// startUnalignedOnArrival fallback). Empty on every other outcome.
	UnalignedReason string

	// StartTrigger, TriggerSequenceFilename, TriggerArrivalNs, StartLeadMs
	// and PreparedLate are ADR-051 decision 6's own "every start records
	// how it started" — this coordinator's OWN evidence, gathered by
	// [handlers.waitForMultiSyncStart] against nodeID's audio session
	// observations before dispatch, for an audio-bearing activation only.
	// StartTrigger is "multisync" or "coordinator"; the other four are
	// meaningful only alongside "multisync" (TriggerSequenceFilename,
	// TriggerArrivalNs, StartLeadMs are always their zero value alongside
	// "coordinator" — PreparedLate is real either way). StartTrigger is
	// empty for a render-only activation, which this bookkeeping never
	// runs for at all.
	StartTrigger            string
	TriggerSequenceFilename string
	TriggerArrivalNs        int64
	StartLeadMs             int
	PreparedLate            bool

	Err error
}

// dispatchCueActivations is ADR-051 decisions 1-3's shared dispatch step
// for the Playlist path (cuefire.go's own direct-fire route
// calls [handlers.scheduleCueActivations] and
// [dispatchCueActivationsConcurrently] directly, for the identical reason
// its own doc comment already gives for never calling this function: it
// must not also fire dispatchPrepareAheadAudio, and its own hand-fired
// activation keeps ADR-049 decision 3's coordinator-chosen shared instant
// unchanged rather than ADR-051's node-side MultiSync start, per that
// file's own "not armed" reasoning).
//
// This function no longer runs [handlers.scheduleCueActivations]: ADR-051
// decision 4 narrows that probe-and-select round to the fallback only, and
// the automatic FPP-observation-driven path this function serves never
// reaches it; the node's own MultiSync start (or the fallback window in
// [handlers.dispatchOneCueActivation]) is what replaces it here. It authorizes and dispatches one
// cue.activate per (nodeID, Activation) in activations, one node at a time
// no longer: every node dispatches CONCURRENTLY (ADR-049 decision 3's "one
// node refusing... never stops... the others"), so one node's own up-to-
// cueActivationConfirmDeadline AwaitResponse wait can never delay or block
// another's. See this file's own doc comment for why [cueactivate.
// Authorize] runs again per node here, rather than trusting activations as
// already-authorized. A node cueauth refuses is simply skipped (recorded
// in its own outcome); it never blocks dispatch to the other nodes: H4's
// envelope is per-node, so a refusal for one node is not evidence about
// any other.
func (h *handlers) dispatchCueActivations(ctx context.Context, now time.Time, activations map[string]cueactivation.Activation, issuer cueActivationIssuer, pin *cueactivate.ShowPin) []cueActivationDispatchOutcome {
	var sittingOut sync.WaitGroup
	sittingOut.Add(1)
	go func() {
		defer sittingOut.Done()
		h.dispatchPrepareAheadToNodesSittingOut(ctx, now, activations, issuer)
	}()
	defer sittingOut.Wait()
	return dispatchCueActivationsConcurrently(activations, func(nodeID string, act cueactivation.Activation) cueActivationDispatchOutcome {
		// Never arm [cueactivation.AudioSessionID] (the live show session)
		// here: it used the same act.EvidenceAt-derived revision cue.activate
		// below also uses, so the node's anti-rewind ledger refused it as stale.
		outcome := h.dispatchOneCueActivation(ctx, now, nodeID, act, issuer, pin)
		// Best-effort, independent of cue N's own outcome above: see
		// dispatchPrepareAheadAudio's own doc comment (cueactivationloop.go)
		// for why a wrong or stale guess here costs nothing. Cue N's own
		// activation, above, has already been dispatched (or refused) by
		// the time this runs, so nothing past this point may affect it.
		// h.safeDispatchPrepareAheadAudio carries its own recover; this
		// whole closure is additionally wrapped by
		// dispatchCueActivationsConcurrently's own recover, so a panic
		// anywhere in either call becomes this one node's own Err, never a
		// crash of the whole coordinator process.
		h.safeDispatchPrepareAheadAudio(ctx, now, nodeID, act, issuer)
		return outcome
	})
}

// dispatchPrepareAheadToNodesSittingOut stages the next Cue's audio on every
// audio node with no part in the current Cue, so a node that sits out one
// song still has the next one loaded when it starts.
func (h *handlers) dispatchPrepareAheadToNodesSittingOut(ctx context.Context, now time.Time, activations map[string]cueactivation.Activation, issuer cueActivationIssuer) {
	if len(activations) == 0 || h.deps.Config == nil {
		return
	}
	nodeIDs, err := nightAudioNodeIDs(ctx, h.deps.Config)
	if err != nil {
		h.logWarn("cue activation loop: list audio nodes for prepare-ahead failed", "error", err)
		return
	}
	act := firstActivationByNodeID(activations)
	var wg sync.WaitGroup
	for _, nodeID := range nodeIDs {
		if _, active := activations[nodeID]; active {
			continue
		}
		// The command keys derive from ActivationID, so each node gets its own.
		nodeAct := act
		nodeAct.ActivationID = act.ActivationID + ":sitting-out:" + nodeID
		wg.Add(1)
		go func(nodeID string) {
			defer wg.Done()
			h.safeDispatchPrepareAheadAudio(ctx, now, nodeID, nodeAct, issuer)
		}(nodeID)
	}
	wg.Wait()
}

// firstActivationByNodeID picks one activation deterministically; every
// node's activation of one playlist entry names the same entry and evidence.
func firstActivationByNodeID(activations map[string]cueactivation.Activation) cueactivation.Activation {
	first := ""
	for nodeID := range activations {
		if first == "" || nodeID < first {
			first = nodeID
		}
	}
	return activations[first]
}

// dispatchCueActivationsConcurrently runs fn for every (nodeID, act) pair
// in activations on its own goroutine and waits for all of them, so one
// node's own dispatch never delays or blocks another's, ADR-049 decision
// 3's own rule, which applies to every multi-node Cue dispatch (scheduled
// or not: a render-only second node, or an unaligned audio one, must be
// just as free of a slow sibling's delay). Order in the returned slice is
// not meaningful: callers key results by NodeID, never by position.
//
// fn is a large call doing JSON encoding, store writes, and an MQTT round
// trip, on a goroutine this function itself launches: an unrecovered
// panic there would take down the whole coordinator process, not just
// this one node's own outcome, exactly the failure
// safeDispatchPrepareAheadAudio (cueactivationloop.go) already exists to
// prevent for its own narrower call. Recovering here gives every fn call
// that same guarantee: a panic becomes this one node's own Err, and every
// other node's own outcome is unaffected.
func dispatchCueActivationsConcurrently(activations map[string]cueactivation.Activation, fn func(nodeID string, act cueactivation.Activation) cueActivationDispatchOutcome) []cueActivationDispatchOutcome {
	nodeIDs := make([]string, 0, len(activations))
	for nodeID := range activations {
		nodeIDs = append(nodeIDs, nodeID)
	}
	out := make([]cueActivationDispatchOutcome, len(nodeIDs))
	var wg sync.WaitGroup
	for i, nodeID := range nodeIDs {
		wg.Add(1)
		go func(i int, nodeID string) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					out[i] = cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("panic dispatching cue activation for node %q: %v", nodeID, r)}
				}
			}()
			out[i] = fn(nodeID, activations[nodeID])
		}(i, nodeID)
	}
	wg.Wait()
	return out
}

func (h *handlers) dispatchOneCueActivation(ctx context.Context, now time.Time, nodeID string, act cueactivation.Activation, issuer cueActivationIssuer, pin *cueactivate.ShowPin) cueActivationDispatchOutcome {
	inventoryInterval := h.deps.AssetSettings.InventoryInterval()
	reconnectedAt := h.deps.BrokerConnection.ConnectedSince()
	refusalOutcome, refusalReason, cueOutputs, ok, err := cueactivate.Authorize(ctx, h.deps.AssetManifests, now, inventoryInterval, reconnectedAt, nodeID, act, pin)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("authorize cue activation for node %q: %w", nodeID, err)}
	}
	if !ok {
		h.writeCueActivationRefusalAudit(ctx, now, nodeID, act, issuer, refusalOutcome, refusalReason)
		return cueActivationDispatchOutcome{NodeID: nodeID, AuthorizeOutcome: refusalOutcome, AuthorizeReason: refusalReason, RefusedCueOutputs: cueOutputs}
	}

	// ADR-051 decision 4's own fallback timer, only for an audio-bearing
	// activation with no ADR-049 shared start instant already chosen
	// (act.ScheduledAtNs != nil means cuefire.go's own direct-fire route
	// already ran [handlers.scheduleCueActivations] before this call, and
	// that mechanism's own verdict governs — this fallback is decision 4's
	// own narrowing of decisions 3/6 to the case where no shared instant
	// was ever attempted, never a second, competing answer for one that
	// was), and only for the FIRST tick that ever reaches this point for
	// act.ActivationID: peeking the commands table here, before the wait,
	// means a repeat tick over an already-dispatched activation never pays
	// this wait a second time — it falls straight through to the identical
	// "already dispatched" replay path InsertCommand's own conflict
	// handles below, exactly as it always has.
	var startEvidence multiSyncStartEvidence
	if cueOutputs.Audio != nil && act.ScheduledAtNs == nil && !h.cueStopped(ctx) {
		if existing, peekErr := h.deps.Commands.GetCommandByIdempotencyKey(ctx, act.ActivationID); peekErr == nil {
			replayed := cueActivationOutcomeFromRecord(nodeID, existing)
			replayed.RefusedCueOutputs = cueOutputs
			return replayed
		} else if !errors.Is(peekErr, store.ErrCommandNotFound) {
			return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("look up cue.activate for node %q by idempotency key: %w", nodeID, peekErr)}
		}

		window := h.multiSyncFallbackWindow(ctx)
		startEvidence = h.waitForMultiSyncStart(ctx, nodeID, now, window)
		if startEvidence.Triggered {
			act.UnalignedReason = ""
		} else {
			act.UnalignedReason = "no MultiSync START packet arrived within the fallback window"
		}
	}

	raw, err := json.Marshal(act)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("encode activation for node %q: %w", nodeID, err)}
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("decode activation params for node %q: %w", nodeID, err)}
	}
	paramsJSON, err := canonicalParamsJSON(params)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("canonicalize activation params for node %q: %w", nodeID, err)}
	}

	// act.ActivationID IS this command's own idempotency key: [cueactivate.
	// Decide]'s own doc comment guarantees it is stable for the identical
	// logical activation, so a repeated tick over an unchanged entry
	// (this seam's "an entry change dispatches exactly one activation"
	// requirement) replays the SAME command row rather than inserting a
	// second one and publishing again.
	commandID := uuid.NewString()
	rec := store.CommandRecord{
		ID: commandID, IdempotencyKey: act.ActivationID, Action: "cue.activate",
		TargetKind: "node", TargetID: nodeID, ParamsJSON: paramsJSON,
		IssuerPrincipalID: issuer.PrincipalID, IssuerPrincipalName: issuer.PrincipalName,
		ConfirmationMethod: "evidence", State: "pending",
	}
	inserted, err := h.deps.Commands.InsertCommand(ctx, rec)
	if err != nil {
		var dup *store.DuplicateCommandError
		if errors.As(err, &dup) {
			// Already dispatched for this exact activation: a replay, not
			// a second activation. Nothing new is published — answer from
			// the ALREADY-RECORDED outcome, which may itself be a node
			// refusal, never a bare "Dispatched: true". cueOutputs is
			// still this FRESH Authorize call's own resolution (run above,
			// unconditionally, before this duplicate-command branch was
			// ever reached) — attached here so a continuing node-side
			// refusal keeps re-scoping fail-to-black correctly on every
			// replay tick, not just the first.
			replayed := cueActivationOutcomeFromRecord(nodeID, dup.Existing)
			replayed.RefusedCueOutputs = cueOutputs
			return replayed
		}
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("insert cue.activate command for node %q: %w", nodeID, err)}
	}

	if cueOutputs.Audio != nil && !h.cueStopped(ctx) {
		// The real audio session must never start while this node's own
		// schedule-probe apply/prepare/clear is still outstanding, or the
		// two loads race the same resource. Bounded: a hung probe never
		// withholds the real show past scheduleProbeStepTimeout.
		waited, timedOut := awaitScheduleProbeIdle(nodeID)
		if timedOut || waited > scheduleProbeIdleWaitLogThreshold {
			h.logWarn("cue activation dispatch: waited for an outstanding probe before real dispatch",
				"nodeId", nodeID, "activationId", act.ActivationID, "waited", waited, "timedOut", timedOut)
		}
	}

	cmdTopic, err := mqttproto.CmdTopic(nodeID)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("build cmd topic for node %q: %w", nodeID, err)}
	}
	resultTopic, err := mqttproto.ResultTopic(nodeID, commandID)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("build result topic for node %q: %w", nodeID, err)}
	}
	deadline := now.Add(cueActivationWireDeadline)
	payload := mqttproto.CmdPayload{
		CommandID: commandID, IdempotencyKey: act.ActivationID, Action: "cue.activate",
		Target: mqttproto.CmdTarget{Kind: "node", ID: nodeID}, Params: params,
		Issuer:             mqttproto.CmdIssuer{PrincipalID: issuer.PrincipalID, PrincipalName: issuer.PrincipalName},
		ConfirmationMethod: "evidence",
		Deadline:           &deadline,
	}
	env, err := mqttproto.NewCmdEnvelope(func() time.Time { return now }, nodeID, payload)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("build cmd envelope for node %q: %w", nodeID, err)}
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("marshal cmd envelope for node %q: %w", nodeID, err)}
	}

	if reason := h.cueNodeStartHeld(ctx); reason != "" {
		return h.holdCueNodeStart(ctx, now, nodeID, commandID, act, issuer, reason)
	}
	h.writeCueActivationDispatchAudit(ctx, now, nodeID, act, issuer, inserted.ID)
	// Checked again because the audit write can be slow.
	if reason := h.cueNodeStartHeld(ctx); reason != "" {
		return h.holdCueNodeStart(ctx, now, nodeID, commandID, act, issuer, reason)
	}

	dispatchedAt := now
	if h.deps.AudioPublisher == nil {
		return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("no command publish-and-await capability is configured on this coordinator")}
	}
	msg, err := h.deps.AudioPublisher.AwaitResponse(ctx, broker.ResponseRequest{
		PublishTopic: cmdTopic, PublishPayload: rawEnv,
		PublishQoS: mqttproto.CmdDeliveryPolicy.QoS, PublishRetain: mqttproto.CmdDeliveryPolicy.Retain,
		ResponseTopic: resultTopic, ResponseQoS: mqttproto.ResultDeliveryPolicy.QoS,
		Deadline: cueActivationConfirmDeadline,
		Match: func(m broker.Message) bool {
			return cueActivationResultCorrelates(m.Payload, nodeID, commandID, act.ActivationID)
		},
	})
	if err != nil {
		if errors.Is(err, broker.ErrResponseFailedBeforePublish) {
			// Nothing reached the wire — the commands row must not claim a
			// dispatch that never happened.
			resolvedAt := h.now()
			resultJSON, _ := json.Marshal(cueActivationResultPayload{Outcome: "failed", Reason: err.Error()})
			_ = h.updateCommandOutcomeBounded(ctx, commandID, store.CommandOutcomeUpdate{
				ResolvedAt: &resolvedAt, State: strPtr("failed"), ResultJSON: strPtr(string(resultJSON)),
				OutcomeState: strPtr("collection_failed"), OutcomeReason: strPtr(err.Error()),
			})
			h.writeCueActivationOutcomeAudit(ctx, now, nodeID, act, issuer, "failed", err.Error())
			return cueActivationDispatchOutcome{NodeID: nodeID, Err: fmt.Errorf("publish cue.activate to node %q: %w", nodeID, err)}
		}
		// Published, but no reply arrived before the deadline (or the
		// await itself failed) — an honest "unconfirmed" outcome, never
		// conflated with acceptance (ADR-003): Confirmed stays false and
		// NodeOutcome stays empty, because no node result was ever
		// actually received.
		_ = h.deps.Commands.UpdateCommandOutcome(ctx, commandID, store.CommandOutcomeUpdate{
			DispatchedAt: &dispatchedAt, State: strPtr("dispatched"),
		})
		resolvedAt := h.now()
		reason := err.Error()
		resultJSON, _ := json.Marshal(cueActivationResultPayload{Outcome: mqttproto.OutcomeUnconfirmed, Reason: reason})
		_ = h.updateCommandOutcomeBounded(ctx, commandID, store.CommandOutcomeUpdate{
			ResolvedAt: &resolvedAt, State: strPtr("resolved"), ResultJSON: strPtr(string(resultJSON)),
			OutcomeState: strPtr("not_collected"), OutcomeReason: strPtr(reason),
		})
		h.writeCueActivationOutcomeAudit(ctx, now, nodeID, act, issuer, mqttproto.OutcomeUnconfirmed, reason)
		return cueActivationDispatchOutcome{NodeID: nodeID, Dispatched: true}
	}

	env2, err := mqttproto.DecodeEnvelope(msg.Payload)
	var res mqttproto.ResultPayload
	if err == nil {
		res, err = mqttproto.DecodeResultPayload(env2)
	}
	if err != nil {
		_ = h.deps.Commands.UpdateCommandOutcome(ctx, commandID, store.CommandOutcomeUpdate{
			DispatchedAt: &dispatchedAt, State: strPtr("dispatched"),
		})
		return cueActivationDispatchOutcome{NodeID: nodeID, Dispatched: true, Err: fmt.Errorf("decode cue.activate result from node %q: %w", nodeID, err)}
	}

	nodeOutcome := cueActivationNodeOutcomeFromResult(res)
	nodeUnalignedReason := cueActivationNodeUnalignedReasonFromResult(res)
	// The pre-dispatch push-cache poll (waitForMultiSyncStart, above) can
	// still miss a real MultiSync start that landed well inside its own
	// window: the node's audio report only elevates to a fast cadence
	// during a fade, so a start alone does not get republished in time.
	// The node's own cue.activate result carries the same evidence when
	// that happened (activateAudio's own item 7 restart guard finding the
	// session already playing under "multisync"); prefer it over the
	// pre-dispatch poll's own miss so this activation is never mislabeled
	// "coordinator" merely because the node reported it late.
	if resultEvidence, ok := multiSyncStartEvidenceFromResult(res); ok {
		startEvidence = resultEvidence
	}
	startTrigger := multiSyncStartTriggerLabel(act, cueOutputs, startEvidence)
	resolvedAt := h.now()
	resultJSON, _ := json.Marshal(cueActivationResultPayload{
		Outcome: res.Outcome, Reason: res.Reason, NodeOutcome: nodeOutcome, UnalignedReason: nodeUnalignedReason,
		StartTrigger: startTrigger, TriggerSequenceFilename: startEvidence.TriggerSequenceFilename,
		TriggerArrivalNs: startEvidence.TriggerArrivalNs, StartLeadMs: startEvidence.StartLeadMs, PreparedLate: startEvidence.PreparedLate,
	})
	_ = h.updateCommandOutcomeBounded(ctx, commandID, store.CommandOutcomeUpdate{
		DispatchedAt: &dispatchedAt, ResolvedAt: &resolvedAt, State: strPtr("resolved"),
		ResultJSON: strPtr(string(resultJSON)), OutcomeState: strPtr(res.Outcome), OutcomeReason: strPtr(res.Reason),
	})

	confirmed := res.Outcome == mqttproto.OutcomeConfirmed && nodeOutcome == cueActivationNodeOutcomeAuthorized
	if confirmed {
		h.writeCueActivationOutcomeAudit(ctx, now, nodeID, act, issuer, "confirmed", "")
	} else {
		reason := nodeOutcome
		if reason == "" {
			reason = res.Reason
		}
		h.writeCueActivationOutcomeAudit(ctx, now, nodeID, act, issuer, "refused", reason)
	}

	return cueActivationDispatchOutcome{
		NodeID: nodeID, Dispatched: true, Confirmed: confirmed, NodeOutcome: nodeOutcome,
		UnalignedReason: nodeUnalignedReason, RefusedCueOutputs: cueOutputs,
		StartTrigger: startTrigger, TriggerSequenceFilename: startEvidence.TriggerSequenceFilename,
		TriggerArrivalNs: startEvidence.TriggerArrivalNs, StartLeadMs: startEvidence.StartLeadMs, PreparedLate: startEvidence.PreparedLate,
	}
}

// multiSyncStartTriggerLabel is ADR-051 decision 6's own "multisync" or
// "coordinator" label for one activation's outcome: empty for an
// activation with no audio output, or one that already carries an
// ADR-049 shared start instant (cuefire.go's own direct-fire route ran
// [handlers.scheduleCueActivations] before this call, a different, older
// reporting concept this label never speaks for), "multisync" when
// [handlers.waitForMultiSyncStart] found matching evidence before
// dispatch, "coordinator" otherwise.
func multiSyncStartTriggerLabel(act cueactivation.Activation, cueOutputs cuecatalog.Outputs, ev multiSyncStartEvidence) string {
	if cueOutputs.Audio == nil || act.ScheduledAtNs != nil {
		return ""
	}
	if ev.Triggered {
		return multiSyncStartTriggerValue
	}
	return "coordinator"
}

// cueActivationResultPayload is the JSON this file persists into
// store.CommandRecord.ResultJSON — mirrors cueCatalogDeployResultPayload's
// identical role one file over (cuecatalogdeploy.go), narrowed to this
// action's own fields.
type cueActivationResultPayload struct {
	Outcome         string `json:"outcome"`
	Reason          string `json:"reason,omitempty"`
	NodeOutcome     string `json:"nodeOutcome,omitempty"`
	UnalignedReason string `json:"unalignedReason,omitempty"`

	// StartTrigger, TriggerSequenceFilename, TriggerArrivalNs, StartLeadMs
	// and PreparedLate are ADR-051 decision 6's own reporting fields — see
	// [cueActivationDispatchOutcome]'s identical fields for what each one
	// means. Persisted here so a replayed tick answers with the SAME
	// evidence the first tick recorded, never a fresh (and possibly
	// different) read of the node's current session state.
	StartTrigger            string `json:"startTrigger,omitempty"`
	TriggerSequenceFilename string `json:"triggerSequenceFilename,omitempty"`
	TriggerArrivalNs        int64  `json:"triggerArrivalNs,omitempty"`
	StartLeadMs             int    `json:"startLeadMs,omitempty"`
	PreparedLate            bool   `json:"preparedLate,omitempty"`

	// Actions is the cue's show action outcomes, written once they resolve.
	Actions []v1.CueActionOutcome `json:"actions,omitempty"`
}

// cueActivationResultCorrelates mirrors cueCatalogDeployResultCorrelates
// exactly (cuecatalogdeploy.go), narrowed to the "cue.activate" action.
func cueActivationResultCorrelates(payload []byte, nodeID, commandID, idempotencyKey string) bool {
	env, err := mqttproto.DecodeEnvelope(payload)
	if err != nil || env.NodeID != nodeID {
		return false
	}
	res, err := mqttproto.DecodeResultPayload(env)
	if err != nil {
		return false
	}
	return res.CommandID == commandID && res.IdempotencyKey == idempotencyKey && res.Action == "cue.activate"
}

// cueActivationNodeOutcomeFromResult extracts the node's own reported
// "outcome" field from res.Evidence.Value — internal/agent/
// cueactivationops.go's activate always populates Evidence.Value as a
// map carrying "outcome" (one of [cueActivationNodeOutcomeAuthorized], a
// [cueauth.Outcome] refusal string, or "apply-failed"), regardless of
// whether Confirmed was true or false: this is what lets a caller
// distinguish "the node refused this for reason X" from "no result was
// ever received", rather than collapsing every non-confirmed result into
// one opaque "unconfirmed". Returns "" when no such evidence is present
// (a malformed or missing result, or an outcome this coordinator's own
// vocabulary does not recognize — never guessed at).
func cueActivationNodeOutcomeFromResult(res mqttproto.ResultPayload) string {
	if res.Evidence == nil {
		return ""
	}
	m, ok := res.Evidence.Value.(map[string]any)
	if !ok {
		return ""
	}
	outcome, _ := m["outcome"].(string)
	return outcome
}

// cueActivationNodeUnalignedReasonFromResult extracts the node's own
// reported "unalignedReason" field from res.Evidence.Value, set only when
// internal/agent/cueactivationops.go's activate confirmed the activation
// through its missed-instant fallback (internal/agent/
// cueactivationaudio.go's startUnalignedOnArrival). Returns "" when absent,
// exactly as [cueActivationNodeOutcomeFromResult] does for "outcome".
func cueActivationNodeUnalignedReasonFromResult(res mqttproto.ResultPayload) string {
	if res.Evidence == nil {
		return ""
	}
	m, ok := res.Evidence.Value.(map[string]any)
	if !ok {
		return ""
	}
	reason, _ := m["unalignedReason"].(string)
	return reason
}

// cueActivationOutcomeFromRecord answers a replayed idempotency key from
// existing's own stored row — mirrors resolveCueCatalogDeployReplay's
// identical shape one file over (cuecatalogdeploy.go): a replay must
// report whatever was ACTUALLY recorded for this activation, including a
// node refusal, never a bare "Dispatched: true" that would silently
// upgrade a previously-refused activation to a successful-looking one on
// a later tick's redelivery.
func cueActivationOutcomeFromRecord(nodeID string, existing store.CommandRecord) cueActivationDispatchOutcome {
	var res cueActivationResultPayload
	_ = json.Unmarshal([]byte(existing.ResultJSON), &res)
	confirmed := res.Outcome == mqttproto.OutcomeConfirmed && res.NodeOutcome == cueActivationNodeOutcomeAuthorized
	heldReason := ""
	if existing.DispatchedAt == nil && res.Outcome == outcomeWordRefused {
		heldReason = res.Reason
	}
	return cueActivationDispatchOutcome{
		NodeID: nodeID, Dispatched: existing.DispatchedAt != nil, Confirmed: confirmed, NodeOutcome: res.NodeOutcome,
		HeldReason:      heldReason,
		UnalignedReason: res.UnalignedReason,
		StartTrigger:    res.StartTrigger, TriggerSequenceFilename: res.TriggerSequenceFilename,
		TriggerArrivalNs: res.TriggerArrivalNs, StartLeadMs: res.StartLeadMs, PreparedLate: res.PreparedLate,
	}
}

// cueActivationAuditParams is the pinned identities every cue.activate
// audit entry (dispatch or refusal) carries — never a secret — so an
// operator reading the audit log sees exactly which Cue, Playlist, and
// generation this node was told, or refused, without cross-referencing
// the command row.
func cueActivationAuditParams(act cueactivation.Activation) map[string]any {
	params := map[string]any{
		"show": act.Show, "generation": act.Generation, "catalogRevision": act.CatalogRevision,
		"playlist": act.Playlist, "entryId": act.EntryID, "cueId": act.CueID, "cueRevision": act.CueRevision,
	}
	// ADR-049 decision 3's own per-node-attributable verdict, carried on
	// the audit trail exactly as it is on the Activation itself: an
	// operator reading the audit log sees whether THIS node's own
	// activation was part of a scheduled multi-node start, and at what
	// instant, without cross-referencing the coordinator's own response.
	if act.ScheduledAtNs != nil {
		params["scheduledAtNs"] = *act.ScheduledAtNs
	}
	if act.UnalignedReason != "" {
		params["unalignedReason"] = act.UnalignedReason
	}
	return params
}

// writeCueActivationDispatchAudit records one cue.activate publish
// attempt (before the node's own result is known — see
// writeCueActivationOutcomeAudit for that).
func (h *handlers) writeCueActivationDispatchAudit(ctx context.Context, now time.Time, nodeID string, act cueactivation.Activation, issuer cueActivationIssuer, commandID string) {
	if h.deps.Identity == nil {
		return
	}
	entry := identity.AuditEntry{
		Timestamp: now, PrincipalID: issuer.PrincipalID, PrincipalName: issuer.PrincipalName,
		Form: issuer.Form, CredentialID: issuer.CredentialID,
		Action: "cue.activate", Target: "node:" + nodeID,
		Params: cueActivationAuditParams(act), IdempotencyKey: act.ActivationID,
		Kind: identity.AuditDispatch, CommandID: commandID,
	}
	if err := h.deps.Identity.WriteAudit(ctx, entry); err != nil {
		h.logWarn("cue activation dispatch audit write failed", "nodeId", nodeID, "error", err)
	}
}

// writeCueActivationOutcomeAudit records the NODE'S OWN result for a
// dispatched cue.activate — confirmed, refused, or failed/unconfirmed —
// distinct from writeCueActivationRefusalAudit, which records THIS
// coordinator's own pre-dispatch [cueactivate.Authorize] refusal (nothing
// ever reached the wire in that case). A refusal here is a state with
// evidence, never a silent no-op, per TRACK-H-H3-SPEC.md section 6.
func (h *handlers) writeCueActivationOutcomeAudit(ctx context.Context, now time.Time, nodeID string, act cueactivation.Activation, issuer cueActivationIssuer, outcome, reason string) {
	if h.deps.Identity == nil {
		return
	}
	entry := identity.AuditEntry{
		Timestamp: now, PrincipalID: issuer.PrincipalID, PrincipalName: issuer.PrincipalName,
		Form: issuer.Form, CredentialID: issuer.CredentialID,
		Action: "cue.activate", Target: "node:" + nodeID,
		Params: cueActivationAuditParams(act), IdempotencyKey: act.ActivationID,
		Kind: identity.AuditOutcome, Outcome: outcome, OutcomeReason: reason,
	}
	if run := cueActionsRunFrom(ctx); run != nil {
		entry.Params["actions"] = run.snapshot()
	}
	if err := h.deps.Identity.WriteAudit(ctx, entry); err != nil {
		h.logWarn("cue activation outcome audit write failed", "nodeId", nodeID, "error", err)
	}
}

// writeCueActivationRefusalAudit records this coordinator's own
// [cueactivate.Authorize] refusal — a stated result with evidence, never a
// silent skip, per H3 spec section 6. Nothing was ever published for this
// node when this is called; see writeCueActivationOutcomeAudit for the
// node's own post-dispatch refusal.
//
// reason is [cueactivate.Authorize]'s own detail text, non-empty only for
// an asset-missing refusal: the audit's OutcomeReason carries it in place
// of the bare outcome string, so an operator reading the audit log sees
// which sequence and asset are actually missing, never just
// "asset-missing" naming nothing. Every other refusal outcome carries no
// extra detail yet, so OutcomeReason falls back to the outcome string
// itself, exactly as before this fix.
func (h *handlers) writeCueActivationRefusalAudit(ctx context.Context, now time.Time, nodeID string, act cueactivation.Activation, issuer cueActivationIssuer, outcome cueauth.Outcome, reason string) {
	if h.deps.Identity == nil {
		return
	}
	outcomeReason := reason
	if outcomeReason == "" {
		outcomeReason = string(outcome)
	}
	entry := identity.AuditEntry{
		Timestamp: now, PrincipalID: issuer.PrincipalID, PrincipalName: issuer.PrincipalName,
		Form: issuer.Form, CredentialID: issuer.CredentialID,
		Action: "cue.activate", Target: "node:" + nodeID,
		Params: cueActivationAuditParams(act), IdempotencyKey: act.ActivationID,
		Kind: identity.AuditOutcome, Outcome: "refused", OutcomeReason: outcomeReason,
	}
	if run := cueActionsRunFrom(ctx); run != nil {
		entry.Params["actions"] = run.snapshot()
	}
	if err := h.deps.Identity.WriteAudit(ctx, entry); err != nil {
		h.logWarn("cue activation refusal audit write failed", "nodeId", nodeID, "error", err)
	}
}
