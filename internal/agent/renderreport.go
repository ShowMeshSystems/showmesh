package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// renderReportPublishTimeout bounds a single render report publish attempt,
// matching heartbeat.go's heartbeatPublishTimeout and assetinventory.go's
// assetInventoryPublishTimeout: a hung publish must not delay the next
// tick or trigger.
const renderReportPublishTimeout = 5 * time.Second

// heldBlackLister exposes just enough of *renderOperations for
// publishOneRenderReport to add a synthetic report row for a surface this
// node is holding black with no active FrameWriter to report it through —
// see [renderOperations.knownHeldBlackSurfaceIDs]'s own doc comment for
// why that gap exists. A narrow interface, not *renderOperations itself,
// so this file's tests can supply a fake rather than a whole render stack.
//
// drawnAhead reports the sequence a surface's writer switched to ahead of
// its activation, which is what the surface draws until that activation
// is persisted.
type heldBlackLister interface {
	knownHeldBlackSurfaceIDs() []string
	drawnAhead(surfaceID string) (queuedRender, bool)
}

// runRenderReport publishes this node's render pipeline health to nodeID's
// observed/render topic on every tick received from ticks, and immediately
// (out of cadence) on every signal received from triggered — mirroring
// runAssetInventory's exact shape (ticker plus a trigger channel), so a
// pipeline state transition is visible without waiting out the interval.
// sup is read via [pipeline.Supervisor.SnapshotAll], which is safe to call
// concurrently with every runner's own supervision goroutine. fcHeld is
// FC2's upload/binding store (fppconnectheld.go); its Held() and Events()
// are this render report's only path for ADR-044 decision 8's unbound-
// held-file evidence and ADR-044 decision 4's refused-upload evidence to
// reach an operator, since xLights never inspects any of those calls'
// response status.
//
// runRenderReport returns only when ctx is done; a publish failure never
// causes it to return early, matching runHeartbeat's and
// runAssetInventory's identical contract.
func runRenderReport(ctx context.Context, pub Publisher, nodeID string, sup *pipeline.Supervisor, store *pipeline.AssignmentStore, heldBlack heldBlackLister, msStatus *multiSyncStatus, fcStatus *fppConnectHTTPStatus, fcHeld *fppConnectHeldStore, now func() time.Time, ticks <-chan time.Time, triggered <-chan struct{}, logger *slog.Logger) {
	topic, err := mqttproto.ObservedTopic(nodeID, "render")
	if err != nil {
		// nodeID is validated at config load, matching runHeartbeat's and
		// runAssetInventory's identical topic-build guard; should be
		// unreachable in production.
		logger.Error("bug: could not build render report topic for a validated node ID", "node_id", nodeID, "error", err)
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
			publishOneRenderReport(ctx, pub, topic, nodeID, sup, store, heldBlack, msStatus, fcStatus, fcHeld, now, logger)
		case _, ok := <-triggered:
			if !ok {
				triggered = nil
				continue
			}
			publishOneRenderReport(ctx, pub, topic, nodeID, sup, store, heldBlack, msStatus, fcStatus, fcHeld, now, logger)
		}
	}
}

// publishOneRenderReport publishes one render report: every supervised surface with its persisted
// content identity, plus MultiSync bind evidence, FPP Connect listener evidence (ADR-044) and
// the held files and bounded evidence log.
func publishOneRenderReport(ctx context.Context, pub Publisher, topic, nodeID string, sup *pipeline.Supervisor, store *pipeline.AssignmentStore, heldBlack heldBlackLister, msStatus *multiSyncStatus, fcStatus *fppConnectHTTPStatus, fcHeld *fppConnectHeldStore, now func() time.Time, logger *slog.Logger) {
	pubCtx, cancel := context.WithTimeout(ctx, renderReportPublishTimeout)
	defer cancel()

	gstPath, gstOK, _ := pipeline.ResolveGstLaunch()
	msListening, msReason, msObservedAt := msStatus.get()
	fcListening, fcReason, fcObservedAt := fcStatus.get()

	// assignments is re-read fresh from disk on every report tick, keyed by
	// surface id, so the report carries what this node actually PERSISTED
	// for that surface rather than anything the coordinator most
	// recently asked for. A read failure is logged and treated as "no
	// assignment known" for this tick: a report with a stale or fabricated
	// filename would be worse than one that states absence and recovers on
	// the next tick.
	assignments := map[string]pipeline.Assignment{}
	if loaded, err := store.Load(); err != nil {
		logger.Warn("failed to load persisted render assignments for report", "error", err)
	} else {
		for _, a := range loaded {
			assignments[a.SurfaceID] = a
		}
	}

	snapshots := sup.SnapshotAll()
	// Surfaces is built as a non-nil, possibly-empty slice regardless of
	// snapshots' own length: a node holding no surface assignment reports
	// "surfaces": [], never omits the key — matching AssetInventoryPayload.
	// Assets's identical no-omitempty rule.
	surfaces := make([]mqttproto.RenderSurfaceReport, 0, len(snapshots))
	reported := make(map[string]struct{}, len(snapshots))
	for _, s := range snapshots {
		rep := toRenderSurfaceReport(s)
		if a, ok := assignments[s.SurfaceID]; ok {
			applyContentIdentity(&rep, a, now(), logger)
		}
		if heldBlack != nil {
			if q, ok := heldBlack.drawnAhead(s.SurfaceID); ok {
				applyAheadIdentity(&rep, q, now())
			}
		}
		surfaces = append(surfaces, rep)
		reported[s.SurfaceID] = struct{}{}
	}

	// A surface render.surface.blackout held black with no current
	// assignment (build item 1) never starts a FrameWriter, so it has no
	// snapshot above to report it through at all — "nothing is drawing on
	// this surface" is true of it precisely BECAUSE nothing runs there, not
	// despite it, so it gets a synthetic row here using the same
	// RenderDrawingBlackout value a running writer already reports for a
	// held-black surface, never a new one. Without this, this surface is
	// silently absent from the report instead of stating the blackout that
	// is actually in effect, and a weather delay power group containing it
	// can never confirm dark (surface.output.mode never carries any
	// evidence for it to read at all).
	if heldBlack != nil {
		for _, id := range heldBlack.knownHeldBlackSurfaceIDs() {
			if _, ok := reported[id]; ok {
				continue
			}
			nowAt := now()
			surfaces = append(surfaces, mqttproto.RenderSurfaceReport{
				SurfaceID:     id,
				PipelineState: mqttproto.RenderPipelineStateStopped,
				Reason:        "Surface held black with no active renderer.",
				Drawing:       mqttproto.RenderDrawingBlackout,
				ObservedAt:    nowAt,
				// The draw-state group (collector.go's surfaceDrawStateObservations)
				// judges Drawing's own freshness against FramesObservedAt, never
				// ObservedAt — see that function's doc comment. Without this, the
				// coordinator reads this row as StateUnknownAge forever, which a
				// weather delay power group's dark check treats the same as no
				// evidence at all.
				FramesObservedAt: nowAt,
			})
		}
	}

	// heldTotal is the true count; the wire list is truncated to keep the report under the envelope
	// limit. Truncate BEFORE NewRenderEnvelope, which refuses an over-cap payload and would cancel
	// the whole publish.
	heldRecords := fcHeld.Held()
	heldTotal := len(heldRecords)
	heldRecords = truncateHeldFilesForWire(heldRecords, renderWireHeldFilesCap)
	held := make([]mqttproto.RenderFPPConnectHeldFile, 0, len(heldRecords))
	for _, rec := range heldRecords {
		held = append(held, toRenderFPPConnectHeldFile(rec))
	}

	heldEvents := fcHeld.Events()
	heldEventsTotal := len(heldEvents)
	if len(heldEvents) > renderWireHeldEventsCap {
		// Keep the most recent entries: the oldest-first log's newest
		// tail is the evidence most likely to still be actionable.
		heldEvents = heldEvents[len(heldEvents)-renderWireHeldEventsCap:]
	}
	events := make([]mqttproto.RenderFPPConnectHeldEvent, 0, len(heldEvents))
	for _, ev := range heldEvents {
		events = append(events, toRenderFPPConnectHeldEvent(ev))
	}

	renderPayload := mqttproto.RenderPayload{
		GstLaunchPath:             gstPath,
		GstLaunchAvailable:        gstOK,
		Surfaces:                  surfaces,
		MultiSyncListening:        msListening,
		MultiSyncReason:           msReason,
		MultiSyncObservedAt:       msObservedAt,
		FPPConnectListening:       fcListening,
		FPPConnectReason:          fcReason,
		FPPConnectObservedAt:      fcObservedAt,
		FPPConnectHeldCount:       heldTotal,
		FPPConnectHeld:            held,
		FPPConnectHeldEvents:      events,
		FPPConnectHeldEventsTotal: heldEventsTotal,
	}
	// FPPConnectHeldEventsTotal is captured before either trim (count cap or size budget), so a
	// consumer can compare it with len(FPPConnectHeldEvents) to tell that events were cut.
	renderPayload = shrinkRenderPayloadToFitEnvelope(renderPayload, logger)

	env, err := mqttproto.NewRenderEnvelope(now, nodeID, renderPayload)
	if err != nil {
		logger.Error("failed to build render report envelope", "error", err)
		return
	}
	payload, err := json.Marshal(env)
	if err != nil {
		logger.Error("failed to marshal render report envelope", "error", err)
		return
	}

	if err := pub.Publish(pubCtx, topic, mqttproto.ObservedDeliveryPolicy.QoS, mqttproto.ObservedDeliveryPolicy.Retain, payload); err != nil {
		logger.Warn("render report publish failed; will retry next tick", "error", err)
		return
	}

	logger.Debug("published render report", "surface_count", len(surfaces), "gst_launch_available", gstOK)
}

// toRenderSurfaceReport converts a pipeline.Snapshot (this package's
// internal supervision state) to the wire type. Reason is passed through
// as-is: pipeline.setState is required to stamp a real, non-empty reason
// for every state other than Running (mqttproto.RenderPayload.Validate
// enforces exactly that on the way out), so no synthesis happens here.
func toRenderSurfaceReport(s pipeline.Snapshot) mqttproto.RenderSurfaceReport {
	lastStderr := truncateForWire(s.LastStderr, mqttproto.RenderStderrTruncatedSuffix)

	return mqttproto.RenderSurfaceReport{
		SurfaceID:           s.SurfaceID,
		PipelineState:       string(s.State),
		Reason:              s.Reason,
		Since:               s.Since,
		RestartCount:        s.RestartCount,
		ConsecutiveFailures: s.ConsecutiveFailures,
		LastExitCode:        s.LastExitCode,
		LastStderr:          lastStderr,
		FramesWritten:       s.FramesWritten,
		FramesLate:          s.FramesLate,
		FramesDropped:       s.FramesDropped,
		FramesRate:          s.FramesRate,
		FramesObservedAt:    s.FramesObservedAt,
		Transport:           s.Transport,
		TransportAvailable:  s.TransportAvailable,
		TransportReason:     s.TransportReason,
		ObservedAt:          s.ObservedAt,
		TimelineState:       s.TimelineState,
		TimelinePositionMS:  s.TimelinePositionMS,
		Drawing:             s.Drawing,
		IdleMode:            s.IdleMode,
		FailureOutput:       s.FailureOutput,
	}
}

// applyContentIdentity stamps rep's content identity from the PERSISTED assignment, never the
// requested one. A filename with no hash is withheld with a reason, since Validate would reject
// the whole report. observedAt is this read time, so steady content does not read stale.
func applyContentIdentity(rep *mqttproto.RenderSurfaceReport, a pipeline.Assignment, observedAt time.Time, logger *slog.Logger) {
	var params map[string]any
	if err := json.Unmarshal(a.RawParams, &params); err != nil {
		return
	}
	filename, _ := params["fseqFilename"].(string)
	if filename == "" {
		return
	}
	hash, _ := params["fseqContentHash"].(string)
	if hash == "" {
		logger.Warn("persisted render assignment has a fseqFilename with no fseqContentHash; withholding this surface's content identity",
			"surface_id", a.SurfaceID)
		rep.ContentIdentityReason = "This surface's saved sequence has no content record. Assign the sequence again."
		return
	}

	rep.FSEQFilename = filename
	rep.FSEQContentHash = hash
	rep.CueID = a.CueID
	if a.Auth != nil {
		rep.CatalogRevision = a.Auth.CatalogRevision
		rep.Show = a.Auth.Show
		rep.Generation = a.Auth.Generation
	}
	rep.ContentObservedAt = observedAt
}

// applyAheadIdentity stamps rep with the sequence the writer switched to
// ahead of its activation, replacing the persisted identity it no longer
// draws.
func applyAheadIdentity(rep *mqttproto.RenderSurfaceReport, q queuedRender, observedAt time.Time) {
	rep.FSEQFilename = q.filename
	rep.FSEQContentHash = q.contentHash
	rep.CueID = q.cueID
	rep.CatalogRevision = q.catalogRevision
	rep.Show = q.show
	rep.Generation = q.generation
	rep.ContentIdentityReason = ""
	rep.ContentObservedAt = observedAt
}

// toRenderFPPConnectHeldFile converts a held record to its wire type. Every string but the
// fixed-format ContentHash is bounded: names and reasons can reach 16 KiB, and unbounded ones
// make shrinkRenderPayloadToFitEnvelope's drop loop quadratic.
func toRenderFPPConnectHeldFile(rec fppConnectHeldRecord) mqttproto.RenderFPPConnectHeldFile {
	return mqttproto.RenderFPPConnectHeldFile{
		Dir:                     fppConnectBoundEventString(rec.Dir),
		Name:                    fppConnectBoundEventString(rec.Name),
		SizeBytes:               rec.SizeBytes,
		ContentHash:             rec.ContentHash,
		ReceivedAt:              rec.ReceivedAt,
		Bound:                   rec.Bound,
		Show:                    fppConnectBoundEventString(rec.Show),
		ShowID:                  fppConnectBoundEventString(rec.ShowID),
		LogicalSequence:         fppConnectBoundEventString(rec.LogicalSequence),
		UnboundReason:           fppConnectBoundEventString(rec.UnboundReason),
		RegistrationState:       fppConnectBoundEventString(rec.RegistrationState),
		RegistrationAssetID:     fppConnectBoundEventString(rec.RegistrationAssetID),
		RegistrationRolledBack:  rec.RegistrationRolledBack,
		RegistrationReason:      fppConnectBoundEventString(rec.RegistrationReason),
		RegistrationProblemType: fppConnectBoundEventString(rec.RegistrationProblemType),
		RegistrationNextRetryAt: rec.RegistrationNextRetryAt,
	}
}

// toRenderFPPConnectHeldEvent converts one fppConnectEvent
// (fppconnectheld.go) to its wire type, field for field. Entries is
// already capped at fppConnectMaxEventEntries by the store itself
// (RecordUnknownPlaylist/RecordAmbiguousPlaylist), so no further
// truncation happens here.
func toRenderFPPConnectHeldEvent(ev fppConnectEvent) mqttproto.RenderFPPConnectHeldEvent {
	return mqttproto.RenderFPPConnectHeldEvent{
		Kind:             ev.Kind,
		Name:             ev.Name,
		Dir:              ev.Dir,
		Reason:           ev.Reason,
		Entries:          ev.Entries,
		EntriesTruncated: ev.EntriesTruncated,
		MatchCount:       ev.MatchCount,
		At:               ev.At,
	}
}

// renderWireHeldFilesCap and renderWireHeldEventsCap mirror mqttproto's private caps, so a
// change to either cap can never by itself make a publish fail RenderPayload.Validate.
const (
	renderWireHeldFilesCap  = 256
	renderWireHeldEventsCap = 64
)

// truncateHeldFilesForWire always sorts unbound records first, keeping order within each group,
// then caps. The byte-budget shrink drops from the tail even under the count cap, and unbound
// files awaiting a claim must outlast resolved ones (ADR-044 decision 8).
func truncateHeldFilesForWire(records []fppConnectHeldRecord, maxEntries int) []fppConnectHeldRecord {
	var unbound, bound []fppConnectHeldRecord
	for _, r := range records {
		if r.Bound {
			bound = append(bound, r)
		} else {
			unbound = append(unbound, r)
		}
	}
	combined := append(unbound, bound...)
	if len(combined) <= maxEntries {
		return combined
	}
	return combined[:maxEntries]
}

// renderReportEnvelopeSizeBudget sits below mqttproto's 256 KiB maxEnvelopeSize, leaving room for
// the envelope wrapper. The per-field caps never bound the combined report, so
// shrinkRenderPayloadToFitEnvelope enforces this before NewRenderEnvelope.
const renderReportEnvelopeSizeBudget = 240 * 1024

// shrinkRenderPayloadToFitEnvelope drops the oldest event (FPPConnectHeldEvents
// is oldest-first), then the lowest-priority held record
// (truncateHeldFilesForWire's own tail, so the unbound-first priority it
// already established stays intact here too), until p's own serialized
// size fits under renderReportEnvelopeSizeBudget, or until there is
// nothing left to drop. mqttproto.NewRenderEnvelope's own Validate call
// never checks the payload's total serialized size, only the per-field
// counts and lengths already satisfied by the caps applied before this
// runs; the actual size limit, mqttproto.DecodeEnvelope's maxEnvelopeSize,
// is enforced only on the receiving end, once the coordinator reads the
// published bytes off the wire. Without this shrink, an over-budget
// payload would build and publish successfully here, then be rejected
// there instead, silently and per message, for as long as the offending
// content keeps riding every report that carries it, so degrading this
// field before publish is strictly better than that.
func shrinkRenderPayloadToFitEnvelope(p mqttproto.RenderPayload, logger *slog.Logger) mqttproto.RenderPayload {
	dropped := 0
	for {
		raw, err := json.Marshal(p)
		if err == nil && len(raw) <= renderReportEnvelopeSizeBudget {
			break
		}
		switch {
		case len(p.FPPConnectHeldEvents) > 0:
			p.FPPConnectHeldEvents = p.FPPConnectHeldEvents[1:]
		case len(p.FPPConnectHeld) > 0:
			p.FPPConnectHeld = p.FPPConnectHeld[:len(p.FPPConnectHeld)-1]
		default:
			if err != nil {
				logger.Error("failed to measure render report payload size while shrinking it to fit the envelope", "error", err)
			} else {
				logger.Warn("render report payload still exceeds its size budget with no more events or held records left to drop", "size_bytes", len(raw), "budget_bytes", renderReportEnvelopeSizeBudget)
			}
			return p
		}
		dropped++
	}
	if dropped > 0 {
		logger.Warn("shrank render report payload to fit its size budget", "entries_dropped", dropped)
	}
	return p
}

// renderWireStderrCap mirrors mqttproto's own maxRenderStderrBytes (an
// unexported constant in that package): this defensive second truncation
// exists so a change to pipeline's own ring-buffer cap can never, by
// itself, make a publish fail RenderPayload.Validate.
const renderWireStderrCap = 4 * 1024

// truncateForWire bounds s to renderWireStderrCap, appending suffix
// visibly when truncation actually happens — see mqttproto.
// RenderStderrTruncatedSuffix's doc comment on why silent truncation is
// forbidden on this wire boundary.
func truncateForWire(s, suffix string) string {
	if len(s) <= renderWireStderrCap {
		return s
	}
	cut := renderWireStderrCap - len(suffix)
	if cut < 0 {
		cut = 0
	}
	return s[len(s)-cut:] + suffix
}
