package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	eventCategoryNightCommandRefused    = "night.command.refused"
	eventCategoryNightCommandApplied    = "night.command.applied"
	eventCategoryNightReadinessComplete = "night.readiness.completed"
)

func nightEventRecord(now time.Time, category, severity, summary string, details map[string]any) store.EventRecord {
	raw, err := json.Marshal(details)
	if err != nil {
		raw = nil
	}
	return store.EventRecord{
		Source:   "night",
		Resource: observation.ResourceRef{Kind: observation.ResourceCoordinator, ID: "night"},
		Category: category, Severity: severity, Summary: summary,
		Details: raw, OccurredAt: &now,
	}
}

// appendNightEvent records a night event after the fact; a failure is logged and never changes the response.
func (h *handlers) appendNightEvent(ctx context.Context, ev store.EventRecord) {
	if h.deps.WeatherDelayEvents == nil {
		return
	}
	if _, err := h.deps.WeatherDelayEvents.AppendEvent(ctx, ev); err != nil {
		h.logWarn("night events: failed to append event", "category", ev.Category, "error", err)
	}
}

// currentNightSessionID is the session a command acted on, or "" when none exists or the read fails.
func (h *handlers) currentNightSessionID(ctx context.Context) string {
	cur, ok, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil || !ok {
		return ""
	}
	return cur.ID
}

// nightRefusalEventBudget bounds recording a refusal after its response. It stays
// under the coordinator's shutdown wait, which covers handlers still running.
const nightRefusalEventBudget = 5 * time.Second

// refuseNightCommand answers the caller in full, then records the refusal as an
// event. The record does not depend on the caller staying connected.
func (h *handlers) refuseNightCommand(w http.ResponseWriter, ctx context.Context, now time.Time, cmd string, p v1.Problem) {
	held := &heldResponse{ResponseWriter: w}
	writeProblem(held, h.logger, now, p)
	if err := held.send(); err != nil {
		h.logWarn("night command: failed to send a refusal before recording it", "command", cmd, "error", err)
	}

	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nightRefusalEventBudget)
	defer cancel()
	h.appendNightEvent(recordCtx, nightEventRecord(now, eventCategoryNightCommandRefused, "warning", p.Detail, map[string]any{
		"command": cmd, "sessionId": h.currentNightSessionID(recordCtx), "reason": p.Detail,
	}))
}

// heldResponse collects a response so send can deliver it whole while its handler
// keeps running. Content-Length is what tells the client the body has ended.
type heldResponse struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *heldResponse) WriteHeader(status int)      { r.status = status }
func (r *heldResponse) Write(b []byte) (int, error) { return r.body.Write(b) }

func (r *heldResponse) send() error {
	r.Header().Set("Content-Length", strconv.Itoa(r.body.Len()))
	r.ResponseWriter.WriteHeader(r.status)
	if _, err := r.ResponseWriter.Write(r.body.Bytes()); err != nil {
		return err
	}
	return http.NewResponseController(r.ResponseWriter).Flush()
}

// nightAppliedEvent says whether a night command records its applied event. Every
// caller of nightRunExempt and nightRunGated states it.
type nightAppliedEvent int

const (
	nightRecordApplied nightAppliedEvent = iota
	nightOmitApplied
	nightOmitEvents // no event of any kind: a run repeated without them, or a stop that records its own after dispatch
)

// These tell the operator what history an applied command could not save.
const (
	nightEventUnsavedReason         = "The event history has no entry for this command. Check the disk space on the coordinator."
	nightCycleUnsavedReason         = "The night's history does not show how this show ended. Check the disk space on the coordinator."
	nightEventAndCycleUnsavedReason = "The event history has no entry for this command, and the night's history does not show how this show ended. Check the disk space on the coordinator."
)

// nightCycleRestartedReason is recorded at startup for the show the session was still playing.
const nightCycleRestartedReason = "The coordinator restarted while the show was in progress."

// nightCycleEndingLostReason is recorded at startup for a show whose ending was never saved.
const nightCycleEndingLostReason = "The show ended, but how it ended was not saved. The end time is approximate."

// nightUnsavedReason names the history out's command could not save, or "" when all of it was.
func nightUnsavedReason(out nightCommandOutcome) string {
	switch {
	case out.eventUnsaved && out.cycleUnsaved:
		return nightEventAndCycleUnsavedReason
	case out.eventUnsaved:
		return nightEventUnsavedReason
	case out.cycleUnsaved:
		return nightCycleUnsavedReason
	}
	return ""
}

func nightAppliedEventRecord(now time.Time, cmd, sessionID, outcome string) store.EventRecord {
	summary := inWords(cmd) + " was applied."
	if outcome != nightOutcomeApplied {
		summary = inWords(cmd) + " needed no change."
	}
	return nightEventRecord(now, eventCategoryNightCommandApplied, "informational", summary, map[string]any{
		"command": cmd, "sessionId": sessionID, "outcome": outcome,
	})
}

// appendNightAppliedTx records the applied event in the command's own transaction and
// reports whether it was written. A failure can roll the whole transaction back, so
// the caller must still apply the command when the commit then fails.
func (h *handlers) appendNightAppliedTx(ctx context.Context, tx *store.Tx, now time.Time, cmd string, out nightCommandOutcome) bool {
	if _, err := tx.AppendEvent(ctx, nightAppliedEventRecord(now, cmd, out.result.ID, out.outcome)); err != nil {
		h.logWarn("night events: failed to append applied event", "command", cmd, "error", err)
		return false
	}
	return true
}

// nightReadinessEventRecord is the event for a readiness run; failed names the checks that did not pass.
func nightReadinessEventRecord(now time.Time, sessionID, outcome string, failed []string) store.EventRecord {
	severity, summary := "informational", "Readiness finished and the site is ready."
	if outcome != "ready" {
		severity, summary = "warning", "Readiness finished and the site is not fully ready."
	}
	if failed == nil {
		failed = []string{}
	}
	return nightEventRecord(now, eventCategoryNightReadinessComplete, severity, summary, map[string]any{
		"sessionId": sessionID, "outcome": outcome, "failedChecks": failed,
	})
}

// nightFailingCheckNames lists the checks that count toward the outcome and are not healthy.
func nightFailingCheckNames(checks []nightReadinessCheck) []string {
	names := []string{}
	for _, c := range checks {
		if c.health == nightCheckStateNotVerifiable || c.health == nightCheckStateNotConfigured || c.health == nightHealthHealthy() {
			continue
		}
		names = append(names, c.name)
	}
	return names
}
