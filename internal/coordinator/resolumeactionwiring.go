package coordinator

// This file adapts resolume.ActionDispatcher to the api package's ResolumeActionDispatcher. All
// action semantics, including the ADR-024 decision 11 safety class, live in resolume and are only
// read here. The exception is fadeLayer, which this file validates and sends over OSC.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/api"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/resolume"
	"github.com/showmeshsystems/showmesh/internal/coordinator/oscfade"
)

// resolumeActionCoordinatorRequiredLabel mirrors
// resolume.localFallbackClassCoordinatorRequired ("coordinator-required")
// BY VALUE, not by import — that constant is unexported, and even if it
// were exported this file follows the identical judgment call
// resolumeCollectorSourceID and resolumeCompositionConfigKind already make
// in this same package: duplicating one literal is a smaller coupling than
// reaching into a producer package's private vocabulary for it. Every entry
// [resolume.ActionDispatcher.Actions] returns carries this exact value
// today (action.go's own doc comment: "the ONE value every ActionDescriptor
// in actionRegistry carries"), so this is the one string this file compares
// against to decide [api.ResolumeActionDescriptor.CoordinatorRequired].
const resolumeActionCoordinatorRequiredLabel = "coordinator-required"

// resolumeActionParamVocabulary is this file's own transcription of the
// ADR-037 reference vocabulary (superseding a raw "id"), already fixed on
// the wire by api/openapi.yaml and exercised end to end by
// cmd/showmeshctl's own seven subcommands (cmd_resolume_action.go). See
// this file's own top comment for setLayerMaster's "master" specifically.
//
// "deck" is launchClip's own CONDITIONAL parameter (required unless
// "persistent" is true) — a shape [api.ResolumeActionParam.Required] alone
// cannot express, so it is declared optional here and
// buildResolumeActionParams (via resolume.ResolveClip) enforces the
// conditional rule itself.
var resolumeActionParamVocabulary = map[resolume.ActionName][]api.ResolumeActionParam{
	resolume.ActionLaunchClip: {
		{Name: "clip", Kind: api.ResolumeActionParamString, Required: true},
		{Name: "deck", Kind: api.ResolumeActionParamString, Required: false},
		{Name: "layer", Kind: api.ResolumeActionParamString, Required: false},
		{Name: "persistent", Kind: api.ResolumeActionParamBool, Required: false},
	},
	resolume.ActionClearLayer: {
		{Name: "layer", Kind: api.ResolumeActionParamString, Required: true},
	},
	resolume.ActionBlackout: {},
	resolume.ActionLaunchColumn: {
		{Name: "column", Kind: api.ResolumeActionParamString, Required: true},
		{Name: "deck", Kind: api.ResolumeActionParamString, Required: true},
	},
	resolume.ActionSelectDeck: {
		{Name: "deck", Kind: api.ResolumeActionParamString, Required: true},
	},
	resolume.ActionSetLayerBypass: {
		{Name: "layer", Kind: api.ResolumeActionParamString, Required: true},
		{Name: "bypassed", Kind: api.ResolumeActionParamBool, Required: true},
	},
	resolume.ActionSetLayerMaster: {
		{Name: "layer", Kind: api.ResolumeActionParamString, Required: true},
		{Name: "master", Kind: api.ResolumeActionParamNumber, Required: true},
	},
	resolume.ActionFadeLayer: {
		{Name: "layer", Kind: api.ResolumeActionParamString, Required: true},
		{Name: "targetPercent", Kind: api.ResolumeActionParamNumber, Required: true},
		{Name: "fromPercent", Kind: api.ResolumeActionParamNumber, Required: false},
		{Name: "durationMs", Kind: api.ResolumeActionParamNumber, Required: false},
	},
	resolume.ActionLaunchGroupColumn: {
		{Name: "group", Kind: api.ResolumeActionParamNumber, Required: true},
		{Name: "column", Kind: api.ResolumeActionParamString, Required: true},
		{Name: "deck", Kind: api.ResolumeActionParamString, Required: true},
	},
	resolume.ActionClearGroup: {
		{Name: "group", Kind: api.ResolumeActionParamNumber, Required: true},
	},
}

// resolumeActionDispatcherAdapter joins a real *resolume.ActionDispatcher
// (D-3/A) to the api.ResolumeActionDispatcher interface (D-3/B declared it,
// at the consumer, never importing A's package — see
// resolumeaction_interfaces.go's own doc comment for why). Constructed only
// when a live Resolume instance is configured — see
// newResolumeActionDispatcherAdapter and this file's own construction site
// in coordinator.go.
type resolumeActionDispatcherAdapter struct {
	dispatcher *resolume.ActionDispatcher
	osc        *oscfade.Fader
	now        func() time.Time
}

// newResolumeActionDispatcherAdapter builds the real dispatcher over
// collector and wraps it. collector must be non-nil — see
// resolume.NewActionDispatcher's own doc comment ("collector must be
// non-nil"); this file's only caller (coordinator.go's Run) already gates
// on resolumeWire.collector != nil before calling this, the identical gate
// resolumeWire.RunWatcherSupervisor's own goroutine is started under.
func newResolumeActionDispatcherAdapter(collector *resolume.Collector, osc *oscfade.Fader) *resolumeActionDispatcherAdapter {
	return &resolumeActionDispatcherAdapter{
		dispatcher: resolume.NewActionDispatcher(collector, resolume.ActionDispatcherOptions{}),
		osc:        osc,
		now:        time.Now,
	}
}

var _ api.ResolumeActionDispatcher = (*resolumeActionDispatcherAdapter)(nil)

// Actions translates resolume.ActionDescriptor to api.ResolumeActionDescriptor with no policy of
// its own. An undeclared safety class panics: it must never silently default.
func (a *resolumeActionDispatcherAdapter) Actions() []api.ResolumeActionDescriptor {
	return translateResolumeActionDescriptors(a.dispatcher.Actions())
}

// translateResolumeActionDescriptors is [resolumeActionDispatcherAdapter.Actions]' translation.
func translateResolumeActionDescriptors(descriptors []resolume.ActionDescriptor) []api.ResolumeActionDescriptor {
	out := make([]api.ResolumeActionDescriptor, 0, len(descriptors))
	for _, d := range descriptors {
		auditExempt, err := mapActionSafetyClass(d.SafetyClass)
		if err != nil {
			panic(fmt.Sprintf("coordinator: resolume action adapter: action %q: %v — unreachable unless "+
				"resolume.actionRegistry's own build-time safety-class test has stopped catching an undeclared entry",
				d.Name, err))
		}
		params, ok := resolumeActionParamVocabulary[d.Name]
		if !ok {
			panic(fmt.Sprintf("coordinator: resolume action adapter: action %q has no entry in "+
				"resolumeActionParamVocabulary (resolumeactionwiring.go) — every member of resolume.actionRegistry "+
				"must have one", d.Name))
		}
		out = append(out, api.ResolumeActionDescriptor{
			Name:                string(d.Name),
			Params:              params,
			AuditExempt:         auditExempt,
			CoordinatorRequired: d.LocalFallbackClass == resolumeActionCoordinatorRequiredLabel,
		})
	}
	return out
}

// mapActionSafetyClass translates resolume.ActionSafetyClass (A's own
// three-valued, build-guarded enum) to the boolean
// api.ResolumeActionDescriptor.AuditExempt B's contract already fixes.
// ActionSafetyClassUndeclared — the zero value, and per A's own doc
// comment never a valid registry entry — is deliberately NOT mapped to
// false here: an exhaustive switch with no default-to-a-value branch is
// what keeps "nobody decided" from silently reading as "decided not
// exempt" one layer up from where A's own type already prevents it.
func mapActionSafetyClass(c resolume.ActionSafetyClass) (auditExempt bool, err error) {
	switch c {
	case resolume.ActionSafetyClassExempt:
		return true, nil
	case resolume.ActionSafetyClassNotExempt:
		return false, nil
	default:
		return false, fmt.Errorf("safety class %d is not a recognized, declared value", c)
	}
}

// Dispatch translates one wire dispatch request into a call against A's
// real *resolume.ActionDispatcher and translates its result back. Every
// outcome, deadline, refusal reason, and safety-class consequence already
// decided by A survives this call unchanged — see mapActionOutcomeState and
// buildResolumeActionParams for the only two things this method decides for
// itself, both pure boundary translation (this file's own top comment).
func (a *resolumeActionDispatcherAdapter) Dispatch(ctx context.Context, action string, params map[string]any, _ time.Time) (api.ResolumeActionResult, error) {
	name, ok := resolumeActionNameFromWire(action)
	if !ok {
		// Unreachable through the real handler: handleDispatchResolumeAction
		// (resolumeaction.go) resolves action against Actions()'s own
		// output via findResolumeActionDescriptor before Dispatch is ever
		// called, so an unrecognized name here means that guard was bypassed
		// — a caller mistake this package's own Dispatch doc comment
		// reserves the error return for, mirrored here for the identical
		// reason.
		return api.ResolumeActionResult{}, fmt.Errorf("coordinator: resolume action adapter: dispatch called with unrecognized action %q", action)
	}

	var tc *resolume.TrackedComposition
	var revision int64
	if name != resolume.ActionBlackout {
		// blackout takes no reference and needs no composition to resolve
		// one — resolume.ActionDispatcher's own dispatchBlackout reads the
		// composition itself when it actually dispatches. Every other
		// action resolves at least one name against it before Dispatch is
		// ever called.
		var tcErr error
		tc, revision, tcErr = a.dispatcher.CurrentCompositionWithRevision()
		if tcErr != nil {
			return api.ResolumeActionResult{
				Outcome: api.ResolumeOutcomeRefused,
				Reason:  "no composition has been uploaded to this coordinator yet",
			}, nil
		}
	}

	if name == resolume.ActionFadeLayer {
		return a.dispatchFadeLayer(ctx, params, tc), nil
	}

	actionParams, refusalReason, err := buildResolumeActionParams(name, params, tc)
	if err != nil {
		return api.ResolumeActionResult{}, fmt.Errorf("coordinator: resolume action adapter: building params for %q: %w", action, err)
	}
	if refusalReason != "" {
		// A reference that does not resolve (not found, or ambiguous) can
		// never dispatch either way, so this is the identical outcome A's
		// own Dispatch would reach after issuing zero HTTP requests —
		// reported directly, without paying for a round trip through A only
		// to have it refuse for the same reason a second way, and issues no
		// HTTP request of its own.
		return api.ResolumeActionResult{Outcome: api.ResolumeOutcomeRefused, Reason: refusalReason, Dispatched: false}, nil
	}
	actionParams.ResolvedAtRevision = revision

	outcome, err := a.dispatcher.Dispatch(ctx, name, actionParams)
	if err != nil {
		return api.ResolumeActionResult{}, fmt.Errorf("coordinator: resolume action adapter: dispatch %q: %w", action, err)
	}
	result, err := a.translateActionOutcome(outcome)
	if err != nil {
		return api.ResolumeActionResult{}, err
	}
	if id, ok := resolvedObjectID(name, actionParams); ok {
		result.ResolvedID = id.String()
	}
	return result, nil
}

// resolvedObjectID returns the object id actionParams carries for name's
// own primary reference field, or ok=false for blackout, which resolves
// nothing. Kept on the wire (ResolumeActionResult.ResolvedID) for
// debugging, since ADR-037 removes an object id from what an operator
// types, not from the record.
func resolvedObjectID(name resolume.ActionName, actionParams resolume.ActionParams) (resolume.ObjectID, bool) {
	switch name {
	case resolume.ActionLaunchClip:
		return actionParams.ClipID, true
	case resolume.ActionClearLayer, resolume.ActionSetLayerBypass, resolume.ActionSetLayerMaster, resolume.ActionFadeLayer:
		return actionParams.LayerID, true
	case resolume.ActionLaunchColumn, resolume.ActionLaunchGroupColumn:
		return actionParams.ColumnID, true
	case resolume.ActionClearGroup:
		return actionParams.GroupID, true
	case resolume.ActionSelectDeck:
		return actionParams.DeckID, true
	default:
		return 0, false
	}
}

// translateActionOutcome maps one resolume.ActionOutcome to
// api.ResolumeActionResult. Reason and every timestamp A computed pass
// through unchanged; State goes through [mapActionOutcomeState], the one
// place a translation failure here is reported as a Go error (a 500 to the
// operator) rather than guessed at — see that function's own doc comment.
func (a *resolumeActionDispatcherAdapter) translateActionOutcome(outcome resolume.ActionOutcome) (api.ResolumeActionResult, error) {
	state, err := mapActionOutcomeState(outcome.State)
	if err != nil {
		return api.ResolumeActionResult{}, fmt.Errorf("coordinator: resolume action adapter: action %q: %w", outcome.Action, err)
	}

	// A's own invariant (ActionOutcome.DispatchedAt's doc comment): the zero
	// time.Time exactly when State == ActionRefused, never otherwise. Dispatched
	// is derived from the TRANSLATED state rather than re-testing the zero
	// time here a second, possibly disagreeing way.
	dispatched := state != api.ResolumeOutcomeRefused
	var dispatchedAt *time.Time
	if dispatched && !outcome.DispatchedAt.IsZero() {
		t := outcome.DispatchedAt
		dispatchedAt = &t
	}

	// ResolvedAt: this adapter's own wall-clock reading taken the instant
	// A's Dispatch call has returned — api.ResolumeActionResult's own doc
	// comment says this is "not expected in practice" to be nil, so it
	// never is, for every outcome including a refusal.
	resolvedAt := a.now()

	return api.ResolumeActionResult{
		Outcome:             state,
		Reason:              sanitizeResolumeActionReason(outcome.Action, outcome.Reason),
		Dispatched:          dispatched,
		DispatchedAt:        dispatchedAt,
		ResolvedAt:          &resolvedAt,
		SelectedDeckChanged: outcome.SelectedDeckChanged,
	}, nil
}

// resolumeActionReasonURLMarker flags a reason that leaked a URL, which carries Resolume's host
// and a raw object id (ADR-029). Unclassified transport errors fall through to *url.Error text.
const resolumeActionReasonURLMarker = "://"

// sanitizeResolumeActionReason is this file's own last line of defense —
// see this file's own top comment for why THIS package does the
// translation rather than fixing resolume.ClassifyError itself (a
// different, concurrently-built package this task does not own; that
// package still needs a connection-reset vocabulary entry — see this
// task's own report). A reason containing a URL is replaced WHOLESALE,
// never patched in place: a URL can appear anywhere in an arbitrary error
// string, and a partial redaction is an easy way to still leak a fragment
// of the path, which is exactly where the raw object id lives.
func sanitizeResolumeActionReason(action resolume.ActionName, reason string) string {
	if !strings.Contains(reason, resolumeActionReasonURLMarker) {
		return reason
	}
	return fmt.Sprintf(
		"%s: the request to Resolume failed with an error this coordinator does not recognize. "+
			"Its details are withheld because they could contain a file path.",
		action)
}

// mapActionOutcomeState is an exhaustive translation. An unrecognized state is an error, never a
// default: a mistranslation into "confirmed" would look like success (ADR-029).
func mapActionOutcomeState(s resolume.ActionOutcomeState) (api.ResolumeActionOutcome, error) {
	switch s {
	case resolume.ActionConfirmed:
		return api.ResolumeOutcomeConfirmed, nil
	case resolume.ActionUnconfirmed:
		return api.ResolumeOutcomeUnconfirmed, nil
	case resolume.ActionUnconfirmable:
		return api.ResolumeOutcomeUnconfirmable, nil
	case resolume.ActionRefused:
		return api.ResolumeOutcomeRefused, nil
	case resolume.ActionFailed:
		return api.ResolumeOutcomeFailed, nil
	default:
		return "", fmt.Errorf("dispatch returned an unrecognized outcome state %q — refusing to guess which of the five outcomes this means", s)
	}
}

// resolumeActionNameFromWire maps a wire action name to A's own
// resolume.ActionName constant — the exhaustive inverse of
// resolumeActionAuditNames (resolumeaction.go), which this file
// deliberately does not import or reuse: that map is B's own audit-log
// naming concern, unrelated to which of A's seven ActionName constants a
// wire string identifies.
func resolumeActionNameFromWire(action string) (resolume.ActionName, bool) {
	switch action {
	case string(resolume.ActionLaunchClip):
		return resolume.ActionLaunchClip, true
	case string(resolume.ActionClearLayer):
		return resolume.ActionClearLayer, true
	case string(resolume.ActionBlackout):
		return resolume.ActionBlackout, true
	case string(resolume.ActionLaunchColumn):
		return resolume.ActionLaunchColumn, true
	case string(resolume.ActionSelectDeck):
		return resolume.ActionSelectDeck, true
	case string(resolume.ActionSetLayerBypass):
		return resolume.ActionSetLayerBypass, true
	case string(resolume.ActionSetLayerMaster):
		return resolume.ActionSetLayerMaster, true
	case string(resolume.ActionFadeLayer):
		return resolume.ActionFadeLayer, true
	case string(resolume.ActionLaunchGroupColumn):
		return resolume.ActionLaunchGroupColumn, true
	case string(resolume.ActionClearGroup):
		return resolume.ActionClearGroup, true
	default:
		return "", false
	}
}

// buildResolumeActionParams translates B's already-decoded, natively-typed
// params map into A's resolume.ActionParams, resolving every name
// reference against tc via the resolume package's resolve functions. tc is
// nil only for blackout, which has nothing to resolve; every other case's
// caller has already returned a refusal if tc could not be obtained.
//
// refusalReason is non-empty for a resolution failure (not found,
// ambiguous, or an invalid deck/persistent combination), in which case
// params/err are both zero and the caller must not call Dispatch. err is
// non-nil only for a shape decodeResolumeActionParams should have already
// made impossible, surfaced loudly rather than dispatching a zero value.
func buildResolumeActionParams(name resolume.ActionName, params map[string]any, tc *resolume.TrackedComposition) (out resolume.ActionParams, refusalReason string, err error) {
	switch name {
	case resolume.ActionLaunchClip:
		clip, err := requiredStringParam(params, "clip")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		deck := optionalStringParam(params, "deck")
		layer := optionalStringParam(params, "layer")
		persistent, _ := params["persistent"].(bool) // optional; absent means false
		id, rerr := resolume.ResolveClip(tc, resolume.ClipReference{Clip: clip, Deck: deck, Persistent: persistent, Layer: layer})
		if rerr != nil {
			return resolume.ActionParams{}, rerr.Error(), nil
		}
		return resolume.ActionParams{ClipID: id}, "", nil

	case resolume.ActionClearLayer:
		layer, err := requiredStringParam(params, "layer")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		id, rerr := resolume.ResolveLayer(tc, layer)
		if rerr != nil {
			return resolume.ActionParams{}, rerr.Error(), nil
		}
		return resolume.ActionParams{LayerID: id}, "", nil

	case resolume.ActionBlackout:
		return resolume.ActionParams{}, "", nil

	case resolume.ActionClearGroup:
		number, ok := params["group"].(float64)
		if !ok {
			return resolume.ActionParams{}, "", fmt.Errorf(`clearGroup dispatched without a numeric "group" param (got %#v)`, params["group"])
		}
		_, id, refusal := resolume.ResolveLayerGroup(tc, number)
		if refusal != "" {
			return resolume.ActionParams{}, refusal, nil
		}
		return resolume.ActionParams{GroupID: id}, "", nil

	case resolume.ActionLaunchColumn, resolume.ActionLaunchGroupColumn:
		var groupID resolume.ObjectID
		if name == resolume.ActionLaunchGroupColumn {
			number, ok := params["group"].(float64)
			if !ok {
				return resolume.ActionParams{}, "", fmt.Errorf(`launchGroupColumn dispatched without a numeric "group" param (got %#v)`, params["group"])
			}
			_, id, refusal := resolume.ResolveLayerGroup(tc, number)
			if refusal != "" {
				return resolume.ActionParams{}, refusal, nil
			}
			groupID = id
		}
		column, err := requiredStringParam(params, "column")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		deck, err := requiredStringParam(params, "deck")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		id, rerr := resolume.ResolveColumn(tc, deck, column)
		if rerr != nil {
			return resolume.ActionParams{}, rerr.Error(), nil
		}
		return resolume.ActionParams{ColumnID: id, GroupID: groupID}, "", nil

	case resolume.ActionSelectDeck:
		deck, err := requiredStringParam(params, "deck")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		id, rerr := resolume.ResolveDeck(tc, deck)
		if rerr != nil {
			return resolume.ActionParams{}, rerr.Error(), nil
		}
		return resolume.ActionParams{DeckID: id}, "", nil

	case resolume.ActionSetLayerBypass:
		layer, err := requiredStringParam(params, "layer")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		id, rerr := resolume.ResolveLayer(tc, layer)
		if rerr != nil {
			return resolume.ActionParams{}, rerr.Error(), nil
		}
		bypassed, ok := params["bypassed"].(bool)
		if !ok {
			return resolume.ActionParams{}, "", fmt.Errorf(`setLayerBypass dispatched without a boolean "bypassed" param (got %#v)`, params["bypassed"])
		}
		return resolume.ActionParams{LayerID: id, Bypassed: bypassed}, "", nil

	case resolume.ActionSetLayerMaster:
		layer, err := requiredStringParam(params, "layer")
		if err != nil {
			return resolume.ActionParams{}, "", err
		}
		id, rerr := resolume.ResolveLayer(tc, layer)
		if rerr != nil {
			return resolume.ActionParams{}, rerr.Error(), nil
		}
		master, ok := params["master"].(float64)
		if !ok {
			return resolume.ActionParams{}, "", fmt.Errorf(`setLayerMaster dispatched without a numeric "master" param (got %#v)`, params["master"])
		}
		// Direct pass-through of a continuous value. resolume.ActionDispatcher.dispatchSetLayerMaster
		// checks it against Arena's declared range for this parameter.
		return resolume.ActionParams{LayerID: id, Master: master}, "", nil

	default:
		return resolume.ActionParams{}, "", fmt.Errorf("no param-building rule for action %q", name)
	}
}

// requiredStringParam reads params[key] as a non-empty string. A missing or
// wrong-typed value here means B's own decode step and this file's own
// vocabulary have disagreed — an internal inconsistency, not an ordinary
// refusal (decodeResolumeActionParams already enforces presence, non-null,
// and non-empty for every REQUIRED string parameter before this is ever
// called).
func requiredStringParam(params map[string]any, key string) (string, error) {
	v, ok := params[key].(string)
	if !ok || v == "" {
		return "", fmt.Errorf("dispatched without a non-empty string %q param (got %#v)", key, params[key])
	}
	return v, nil
}

// optionalStringParam reads params[key] as a string, "" when absent.
func optionalStringParam(params map[string]any, key string) string {
	v, _ := params[key].(string)
	return v
}

// dispatchFadeLayer sends a layer fade over OSC (ADR-064). It never touches
// Arena's REST API, and OSC sends no reply, so a sent fade is unconfirmable.
func (a *resolumeActionDispatcherAdapter) dispatchFadeLayer(ctx context.Context, params map[string]any, tc *resolume.TrackedComposition) api.ResolumeActionResult {
	refused := func(reason string) api.ResolumeActionResult {
		return api.ResolumeActionResult{Outcome: api.ResolumeOutcomeRefused, Reason: reason}
	}
	if a.osc == nil {
		return refused("No OSC address is set up for this Resolume instance, so the fade was not sent. Check the instance URL and OSC port.")
	}
	layerName, _ := params["layer"].(string)
	id, rerr := resolume.ResolveLayer(tc, layerName)
	if rerr != nil {
		return refused(rerr.Error())
	}
	layer, ok := tc.LayerByID(id)
	if !ok {
		return refused(fmt.Sprintf("Layer %q is not in the uploaded composition, so the fade was not sent. Upload the composition again.", layerName))
	}
	target, _ := params["targetPercent"].(float64)
	if target < 0 || target > 100 {
		return refused(fmt.Sprintf("The fade target %g is outside 0 to 100, so the fade was not sent. Enter a target from 0 to 100.", target))
	}
	durationMs, _ := params["durationMs"].(float64)
	if durationMs < 0 {
		return refused("The fade time is negative, so the fade was not sent. Enter a fade time of zero or more.")
	}
	duration := time.Duration(durationMs) * time.Millisecond

	start, reason := a.dispatcher.FadeLayerStart(ctx, id)
	if reason != "" {
		return refused(reason)
	}
	dispatchedAt := a.now()
	resolvedAt := dispatchedAt
	if err := a.osc.Fade(layer.Index, start, target/100, duration, nil); err != nil {
		return api.ResolumeActionResult{Outcome: api.ResolumeOutcomeFailed, ResolvedAt: &resolvedAt, ResolvedID: id.String(),
			Reason: "The fade could not be sent to Resolume. Check the OSC port and that Arena's OSC input is on."}
	}
	return api.ResolumeActionResult{
		Outcome: api.ResolumeOutcomeUnconfirmable, Dispatched: true, DispatchedAt: &dispatchedAt, ResolvedAt: &resolvedAt, ResolvedID: id.String(),
		Reason: fmt.Sprintf("The fade to %g%% over %s was sent. Resolume does not answer OSC, so it cannot be confirmed.", target, duration),
	}
}
