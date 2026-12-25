package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const nodeAudioTestStrandedReason = "The coordinator restarted before the node answered. Check whether audio is still playing."

// ReconcileStrandedNodeAudioTestStops records each audio test stop or node
// Silence whose answer a prior process was still waiting for as unconfirmed,
// then resolves its command so that a later restart does not do so again. Call
// it once at startup, before serving, like [ReconcileStrandedFPPCommands].
func ReconcileStrandedNodeAudioTestStops(ctx context.Context, deps Dependencies, now func() time.Time, logger *slog.Logger) (resolved int, err error) {
	h := &handlers{deps: deps.withDefaults(), clock: now, logger: logger}
	unresolved, err := h.deps.Commands.ListUnresolvedCommands(ctx)
	if err != nil {
		return 0, fmt.Errorf("api: reconcile stranded audio test stops: list unresolved commands: %w", err)
	}
	for _, rec := range unresolved {
		if !isNodeAudioTestStop(rec) {
			continue
		}
		// mayPlay is left unset: the test is looked for when this is recorded.
		if err := h.failNodeAudioTestStop(ctx, rec.TargetID, nodeAudioTestSentStop{
			at: rec.CreatedAt, by: nodeAudioTestStopIssuedBy(rec.IssuerPrincipalID, false),
		}); err != nil {
			continue // Still unresolved, so the next start tries again.
		}
		if h.resolveStrandedNodeAudioTestStop(ctx, rec) {
			resolved++
		}
	}
	return resolved, nil
}

func isNodeAudioTestStop(rec store.CommandRecord) bool {
	switch rec.Action {
	case audioNodeSilenceAction:
		return true
	case string(pkgaudio.OperationSessionStop):
		var params struct {
			SessionID string `json:"sessionId"`
		}
		return json.Unmarshal([]byte(rec.ParamsJSON), &params) == nil && params.SessionID == nodeAudioTestSessionID
	}
	return false
}

func (h *handlers) resolveStrandedNodeAudioTestStop(ctx context.Context, rec store.CommandRecord) bool {
	now := h.now()
	outcome, reason := string(pkgaudio.OutcomeUnconfirmable), nodeAudioTestStrandedReason
	state, outcomeState := "resolved", string(observation.StateNotCollected)
	raw, _ := json.Marshal(audioSessionResultPayload{Outcome: outcome, Reason: reason})
	if err := h.updateCommandOutcomeBounded(ctx, rec.ID, store.CommandOutcomeUpdate{
		ResolvedAt: &now, State: &state, ResultJSON: strPtr(string(raw)), OutcomeState: &outcomeState, OutcomeReason: &reason,
	}); err != nil {
		h.logWarn("failed to resolve a stranded audio stop", "commandId", rec.ID, "error", err)
		return false
	}
	if err := h.deps.Identity.WriteAudit(ctx, identity.AuditEntry{
		Timestamp: now, PrincipalID: rec.IssuerPrincipalID, PrincipalName: rec.IssuerPrincipalName,
		Action: rec.Action, Target: rec.TargetID, IdempotencyKey: rec.IdempotencyKey,
		Kind: identity.AuditOutcome, CommandID: rec.ID,
		Outcome: outcome, OutcomeState: outcomeState, OutcomeReason: reason,
	}); err != nil {
		h.logWarn("audit write failed while resolving a stranded audio stop", "commandId", rec.ID, "error", err)
	}
	return true
}
