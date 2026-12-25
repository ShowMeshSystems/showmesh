package api

import (
	"context"
	"sync"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/sendsignal"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// stopHistoryWriteLimit bounds each audit or command write that follows a stop,
// including its wait for the store's only connection.
const stopHistoryWriteLimit = 2 * time.Second

// These tell the operator what record of a stop was lost.
const (
	stopAuditUnsavedReason         = "The audit log is missing an entry for this stop. Check the disk space on the coordinator."
	stopAuditAndCycleUnsavedReason = "The audit log is missing an entry for this stop, and the night's history does not show how this show ended. Check the disk space on the coordinator."
)

// nightStopHistory is what an emergency stop's night step leaves unsaved, so that
// nothing but the session change itself runs before the stop is sent.
type nightStopHistory struct {
	audit  *identity.AuditEntry
	events []store.EventRecord
	cycle  *nightCloseCycleOutcome
	// auditLost says a player's stop has already lost its own audit entry.
	auditLost bool
}

// writeStopAudit saves entry after its stop has gone out and reports whether it was saved.
func (h *handlers) writeStopAudit(ctx context.Context, now time.Time, entry identity.AuditEntry) bool {
	ctx, cancel := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancel()
	return !h.writeBestEffortAudit(ctx, now, degradedAttributionReasonPostDispatch, entry)
}

// saveNightStopAudit saves the night step's own audit entry and reports whether it was saved.
func (h *handlers) saveNightStopAudit(ctx context.Context, now time.Time, hist nightStopHistory) bool {
	if hist.audit == nil || h.writeStopAudit(ctx, now, *hist.audit) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, stopHistoryWriteLimit)
	defer cancel()
	h.nightMarkAuditLost(ctx, hist.audit.Target)
	return false
}

// saveEmergencyStopHistory saves everything an emergency stop owes the record and
// reports a loss in out, together with a reason that is already there. Every level calls it last, because any of these writes can
// hold the store's only connection until its limit.
func (h *handlers) saveEmergencyStopHistory(ctx context.Context, now time.Time, out *v1.EmergencyStopNightSessionOutcome, hist nightStopHistory, entry identity.AuditEntry) {
	auditSaved := h.saveNightStopAudit(ctx, now, hist)
	auditSaved = h.writeStopAudit(ctx, now, entry) && auditSaved && !hist.auditLost
	cycleSaved := h.nightCloseCommandCycle(ctx, hist.cycle)
	switch {
	case auditSaved && cycleSaved:
	case out.Reason == nightNothingToRunReason && auditSaved:
		out.Reason = nightNothingToRunUnsavedReason
	case out.Reason == nightSequencesUnreadReason:
		out.Reason = nightUnreadUnsavedReason
	case out.Reason != "":
		out.Reason = nightNothingRanUnsavedReason
	case !auditSaved && !cycleSaved:
		out.Reason = stopAuditAndCycleUnsavedReason
	case !auditSaved:
		out.Reason = stopAuditUnsavedReason
	case !cycleSaved:
		out.Reason = nightCycleUnsavedReason
	}
	h.recordNightEvents(ctx, hist.events)
}

// stopReadGateLimit bounds the gate, so a stuck read delays the other targets only this long.
const stopReadGateLimit = 250 * time.Millisecond

// stopReadGate keeps one emergency stop's own database writes off the store's only
// connection until every player's stop and every Resolume blackout has read what
// it needs to go out.
type stopReadGate struct {
	readers        sync.WaitGroup
	start          sync.Once
	open           chan struct{}
	fppListed      func()
	resolumeListed func()
	sends          sync.WaitGroup
	// Each holds waitSent open until that kind has started all its targets.
	nodesStarted, resolumeStarted, rendersStarted func()
}

func newStopReadGate() *stopReadGate {
	g := &stopReadGate{open: make(chan struct{})}
	listed, sending := g.reader(), g.sender()
	g.fppListed = func() { listed(); sending() }
	g.resolumeListed = g.reader()
	g.nodesStarted, g.resolumeStarted, g.rendersStarted = g.sender(), g.sender(), g.sender()
	return g
}

// sender counts one target's stop as unsent until the returned function is first
// called. Call it only while another sender is open.
func (g *stopReadGate) sender() func() {
	g.sends.Add(1)
	return sync.OnceFunc(g.sends.Done)
}

// target opens a sender for one target. The returned context closes it when the
// command is sent, and the caller defers the function for a command that is not.
func (g *stopReadGate) target(ctx context.Context) (context.Context, func()) {
	done := g.sender()
	return sendsignal.WithHook(ctx, done), done
}

// waitSent returns once every target's stop has been sent or has failed, or when
// the limit for a target that does not answer has passed. A gate used for it must
// serve all four target kinds.
func (g *stopReadGate) waitSent() {
	sent := make(chan struct{})
	go func() {
		g.sends.Wait()
		close(sent)
	}()
	waitForSends(sent)
}

// reader holds the gate shut until the returned function is first called. Call it
// only while another reader still holds the gate.
func (g *stopReadGate) reader() func() {
	g.readers.Add(1)
	return sync.OnceFunc(g.readers.Done)
}

func (g *stopReadGate) wait() {
	g.start.Do(func() {
		go func() {
			g.readers.Wait()
			close(g.open)
		}()
	})
	select {
	case <-g.open:
	case <-time.After(stopReadGateLimit):
	}
}

// sequenceSendWait bounds waitForSends, for a target that does not answer.
const sequenceSendWait = 2 * time.Second

// waitForSends returns once sent is closed or its limit passes. A nil channel means
// no sequence was started.
func waitForSends(sent <-chan struct{}) {
	if sent == nil {
		return
	}
	select {
	case <-sent:
	case <-time.After(sequenceSendWait):
	}
}
