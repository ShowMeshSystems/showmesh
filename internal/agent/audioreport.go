package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// audioReportPublishTimeout bounds a single audio report publish attempt,
// matching renderreport.go's identical renderReportPublishTimeout.
const audioReportPublishTimeout = 5 * time.Second

// audioSessionSnapshotter is the read side of an [audio.Manager] this
// package needs: fresh, per-session telemetry, never a command path. A
// nil snapshotter (no asset directory configured — see agent.go) reports
// zero sessions on every tick.
type audioSessionSnapshotter interface {
	Snapshot(ctx context.Context) []audio.SessionSnapshot

	// NodeRestoreRetryStatus is [audio.Manager.NodeRestoreRetryStatus]'s
	// own signature: internal/agent's automatic restore-retry driver's
	// latest status for this node as a whole, live on every call -- see
	// applyEngineRestoreStatus, which this report loop calls fresh on
	// every tick, matching Snapshot's own live-not-cached rule.
	NodeRestoreRetryStatus(now time.Time) (state audio.EngineRestoreState, attempts int, nextAttempt time.Duration, lastReason string)

	// TimelineSnapshot is [audio.Manager.TimelineSnapshot]'s own
	// signature: this node's node.audio.timeline.* evidence for whatever
	// session is currently playing against a scheduled start instant,
	// read live on every tick like everything else here. A node running
	// nothing scheduled reports not scheduled with a reason.
	TimelineSnapshot(ctx context.Context) audio.TimelineSnapshot

	// SettingsSubstitution is [audio.Manager.SettingsSubstitution]'s own
	// signature: whether this node's most recently applied
	// audio.settings.configure revision landed as given or substituted at
	// least one field's package default, live on every call -- see
	// applySettingsStatus, which this report loop calls fresh on every
	// tick, matching Snapshot's own live-not-cached rule.
	SettingsSubstitution() (state audio.SettingsState, fields []string, reason string)

	// AlignmentSnapshot is [audio.Manager.AlignmentSnapshot]'s own
	// signature: this node's node.audio.clock.alignment evidence, sampled
	// fresh on every tick -- see applyAlignment, matching Snapshot's own
	// live-not-cached rule.
	AlignmentSnapshot(ctx context.Context) audio.AlignmentSnapshot
}

// ltcObserver is the read side of this node's LTC generation — fresh
// evidence on every tick, never a command path, matching
// audioSessionSnapshotter's identical shape. A nil observer reports
// node.audio.ltc.generator.state "unsupported" with a stated reason and
// never omits the four LTC signals: an absent field renders as blank and
// blank reads as fine (ADR-011).
type ltcObserver interface {
	ObserveLTC(ctx context.Context) audio.LTCObservation
}

// engineAvailability is the live playback engine evidence this report
// loop consults on every tick — the same [audio.SwitchableEngine.
// Available] method agent.go already wires into hello capabilities
// (audiocapabilities.go's audioEngineAvailable var), asked here too so
// the published audio report can never disagree with what the node
// would actually claim in its hello advertisement. A nil
// engineAvailability leaves EngineAvailable/EngineReason at the startup
// discovery cache's value, matching this loop's other nil-safe optional
// sources.
type engineAvailability interface {
	Available() (bool, string)
}

// engineGlitchCounts is the optional glitch-evidence side of
// [engineAvailability] this report loop checks for on every tick via a
// type assertion — matching [audio.GlitchObserver]'s own optional-
// interface shape, so a wired engine that does not implement it (the
// gstengine stub, a test fake) reports EngineGlitchCountsKnown false
// rather than a fabricated zero.
type engineGlitchCounts interface {
	GlitchCounts() (audio.GlitchCounts, bool)
}

// noLTCObserverReason is what a nil ltcObserver reports: no LTC source is
// wired into this report loop at all, which is a different fact from an
// engine that cannot generate LTC.
const noLTCObserverReason = "LTC generator status unavailable on this node."

// runAudioReport publishes this node's audio report to nodeID's
// observed/audio topic on every tick received from ticks. Hardware
// discovery runs exactly once, before the loop starts: the throwaway
// probe pipelines it involves must never repeat on a fixed cadence for
// the life of the process (finding 1), so every tick republishes the SAME
// cached discovery evidence, carrying its own original probe time in
// [mqttproto.AudioPayload.DiscoveredAt], never a fresh probe. A live
// device state change is picked up only at the next agent restart, or by
// the operator's own explicit "audio.device.probe" command
// (audioops.go), which probes one named device and is unrelated to this
// cache.
//
// Session and LTC telemetry are the opposite: mgr and ltc, when non-nil,
// are asked for fresh evidence on every tick, because a session's state,
// position, and fault, and whether LTC is actually being emitted, are
// live facts a cache would make stale evidence look current. That live
// evidence is stamped with its own tick time in
// [mqttproto.AudioPayload.ObservedAt] — distinct from DiscoveredAt so
// this evidence can never again be reported as though it aged out
// alongside a startup probe that has nothing to do with it.
//
// runAudioReport returns only when ctx is done; a publish failure never
// causes it to return early, matching runRenderReport's identical
// contract.
//
// triggered, when a signal arrives on it, causes the same publish as a
// tick would, out of cadence — matching runRenderReport's own ticks-plus-
// triggered shape. This is how a dispatched fade becomes visible without
// waiting for the resting tick that might land inside it (or, for a fade
// shorter than the resting interval, might never): command.go signals it
// after "audio.gain.fade" dispatches, and this loop's normal per-tick
// evidence collection (buildAudioSessionReports et al.) already reports
// the fade in progress on this first out-of-cadence publish, no different
// from any other tick. A nil triggered (matching every other optional
// channel in this file) simply never fires.
func runAudioReport(ctx context.Context, pub Publisher, nodeID string, mgr audioSessionSnapshotter, ltc ltcObserver, engine engineAvailability, now func() time.Time, ticks <-chan time.Time, triggered <-chan struct{}, logger *slog.Logger) {
	topic, err := mqttproto.ObservedTopic(nodeID, "audio")
	if err != nil {
		// nodeID is validated at config load, matching runRenderReport's
		// identical topic-build guard; should be unreachable in production.
		logger.Error("bug: could not build audio report topic for a validated node ID", "node_id", nodeID, "error", err)
		return
	}

	d := discoverAudio(ctx)
	discovery := buildAudioPayload(d, now())

	publishOne := func() {
		payload := discovery
		tickAt := now()
		payload.ObservedAt = &tickAt
		payload.Sessions, payload.SessionsTruncated = buildAudioSessionReports(ctx, mgr)
		applyLTCObservation(ctx, &payload, ltc)
		applyEngineAvailability(&payload, engine)
		applyEngineGlitchCounts(&payload, engine)
		applyEngineBackendInfo(&payload, engine)
		applyEngineRestoreStatus(&payload, mgr, tickAt)
		applyTimeline(ctx, &payload, mgr)
		applyAlignment(ctx, &payload, mgr)
		applySettingsStatus(&payload, mgr)
		publishAudioPayload(ctx, pub, topic, nodeID, payload, now, logger)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
			publishOne()
		case _, ok := <-triggered:
			if !ok {
				triggered = nil
				continue
			}
			publishOne()
		}
	}
}

// elevatedAudioReportInterval is the cadence [runAudioReportTicker]
// switches audio reports to while any session has a fade in flight. It
// reuses audioSessionWatchInterval (500ms), the cadence
// audio.Manager.RunWatcher already polls fades at, rather than a second
// invented number: the issue's own acceptance fade is two seconds, and
// 500ms lands at least three samples inside even that shortest fade,
// with one comfortably clear of each edge.
const elevatedAudioReportInterval = audioSessionWatchInterval

// audioReportFadeElevationCap bounds how long [runAudioReportTicker]
// stays on the elevated cadence after entering it, independent of
// whether any session's own FadeState ever reports back to none or
// complete. This is the backstop for a fade that ends abnormally (a
// stop that interrupts it, or a FadeState left stuck by a defect
// elsewhere), never for a fade that finishes cleanly, which drops the
// cadence back to normal the moment FadeState clears on its own well
// inside this bound. Ten seconds is five times the acceptance's own
// two-second fade and comfortably above every fade this repository
// dispatches by default (DefaultFadeDurationMs 1000ms,
// DuckFadeDurationMs 200ms, DuckRestoreFadeDurationMs 800ms, see
// settings.go), so it is never reached by a genuine fade and only ever
// recovers a stuck one.
const audioReportFadeElevationCap = 10 * time.Second

// audioReportCadenceState is [runAudioReportTicker]'s own decision state
// carried from one tick to the next, kept outside
// [decideAudioReportInterval] so that function stays a pure rule over
// one tick's inputs, provable without a real ticker or a real fade.
type audioReportCadenceState struct {
	elevated      bool
	elevatedSince time.Time

	// capped latches once audioReportFadeElevationCap ends an elevation
	// early, and holds the cadence at normal until fadeActive next
	// reports false: it never re-elevates on the very next tick merely
	// because the same (possibly stuck) fade is still reported active.
	// Without this latch a permanently stuck FadeState would elevate for
	// the cap, drop for one tick, and elevate again forever instead of
	// settling at normal.
	capped bool
}

// decideAudioReportInterval is runAudioReportTicker's cadence rule: stay
// at normal whenever fadeActive is false (clearing any latched state so
// the next genuine fade elevates normally), switch to elevated the tick
// fadeActive first reports true, and fall back to normal once elevated
// has run for cap even if fadeActive is still (or again) true: the
// bounded-worst-case path for a fade that never reports its own
// completion. now is the ticker fire this decision is being made for.
func decideAudioReportInterval(state *audioReportCadenceState, fadeActive bool, now time.Time, normal, elevated, cap time.Duration) time.Duration {
	if !fadeActive {
		state.elevated = false
		state.capped = false
		return normal
	}
	if state.capped {
		return normal
	}
	if !state.elevated {
		state.elevated = true
		state.elevatedSince = now
	}
	if now.Sub(state.elevatedSince) >= cap {
		state.elevated = false
		state.capped = true
		return normal
	}
	return elevated
}

// anyFadeInProgress reports whether any of snaps has a fade currently
// ramping, the same [audio.FadeState] a caller reads over the API,
// consulted here only to decide this node's own report cadence.
func anyFadeInProgress(snaps []audio.SessionSnapshot) bool {
	for _, s := range snaps {
		if s.FadeState == audio.FadeStateInProgress {
			return true
		}
	}
	return false
}

// runAudioReportTicker feeds out at normalInterval, elevating to
// elevatedInterval while mgr reports any session's fade in flight and
// back the moment none do or audioReportFadeElevationCap elapses,
// whichever comes first: see [decideAudioReportInterval]. mgr is asked
// fresh on every real tick, matching every other live-evidence source
// [runAudioReport] itself already reads on its own cadence, never cached
// across ticks.
//
// A degenerate elevatedInterval that could not actually speed anything
// up (zero, negative, or not faster than normalInterval) is never
// applied: this loop stays at normalInterval forever rather than handing
// [time.Ticker.Reset] a duration it would panic on, or slowing a node
// down when the request was to observe more, not less. A nil mgr (no
// asset directory configured on this node, matching
// audioSessionSnapshotter's identical nil convention elsewhere in this
// file) degrades the same way, for the same reason: nothing to elevate
// for.
func runAudioReportTicker(ctx context.Context, mgr audioSessionSnapshotter, normalInterval, elevatedInterval, elevationCap time.Duration, now func() time.Time, out chan<- time.Time) {
	ticker := time.NewTicker(normalInterval)
	defer ticker.Stop()
	usableElevated := mgr != nil && elevatedInterval > 0 && elevatedInterval < normalInterval
	var state audioReportCadenceState
	current := normalInterval
	for {
		select {
		case <-ctx.Done():
			return
		case t, ok := <-ticker.C:
			if !ok {
				return
			}
			select {
			case out <- t:
			case <-ctx.Done():
				return
			}
			if !usableElevated {
				continue
			}
			want := decideAudioReportInterval(&state, anyFadeInProgress(mgr.Snapshot(ctx)), now(), normalInterval, elevatedInterval, elevationCap)
			if want != current {
				current = want
				ticker.Reset(current)
			}
		}
	}
}

// applyEngineAvailability overwrites payload's EngineAvailable/
// EngineReason with engine's live evidence, fresh on every call — the
// startup discovery cache buildAudioPayload seeded them from otherwise
// never updates for the life of the process, so a pipeline that goes
// broken hours into a show (device unplug, a fatal sink error) would
// keep reporting the discovery-time verdict forever. A nil engine (no
// asset directory configured on this node, matching
// audioSessionSnapshotter/ltcObserver's identical nil convention) leaves
// the discovery cache's value in place.
func applyEngineAvailability(payload *mqttproto.AudioPayload, engine engineAvailability) {
	if engine == nil {
		return
	}
	ok, reason := engine.Available()
	payload.EngineAvailable = ok
	payload.EngineReason = reason
	if !ok && payload.EngineReason == "" {
		payload.EngineReason = "Audio engine probe did not reach PLAYING."
	}
}

// applyEngineGlitchCounts writes engine's cumulative bus-level glitch
// counts onto payload, fresh on every call — same "live, never cached"
// rule as [applyEngineAvailability]. A nil engine, or one that does not
// implement [engineGlitchCounts], leaves EngineGlitchCountsKnown false:
// never a fabricated healthy zero for evidence nothing actually
// collected.
func applyEngineGlitchCounts(payload *mqttproto.AudioPayload, engine engineAvailability) {
	payload.EngineGlitchCountsKnown = false
	payload.EngineGlitchCountsSince = nil
	payload.EngineStreamWarningCount = 0
	payload.EngineResourceWarningCount = 0
	payload.EngineOtherWarningCount = 0
	payload.EngineQosDropCount = 0
	if engine == nil {
		return
	}
	g, ok := engine.(engineGlitchCounts)
	if !ok {
		return
	}
	counts, known := g.GlitchCounts()
	if !known {
		return
	}
	payload.EngineGlitchCountsKnown = true
	since := counts.Since
	payload.EngineGlitchCountsSince = &since
	payload.EngineStreamWarningCount = counts.StreamWarnings
	payload.EngineResourceWarningCount = counts.ResourceWarnings
	payload.EngineOtherWarningCount = counts.OtherWarnings
	payload.EngineQosDropCount = counts.QosEvents
}

// engineBackendInfo is the optional interface [gstengine.Engine]
// implements to report what it actually built against, matching
// [engineGlitchCounts]'s identical optional-interface shape, so a wired
// engine that does not implement it (a test fake) reports every field
// blank rather than a fabricated value.
type engineBackendInfo interface {
	SinkBackend() string
	SinkTarget() string
	ClockSource() (source, reason string)
}

// applyEngineBackendInfo writes engine's own report of what it built its
// output pipeline against onto payload: node.audio.engine.sink_backend,
// node.audio.engine.sink_target, and
// node.audio.engine.clock_source/.clock_reason
// (docs/build/IDENTIFIER-REGISTER.md), fresh on every call, same
// "live, never cached" rule as [applyEngineAvailability]. A nil engine,
// or one that does not implement [engineBackendInfo], leaves every field
// blank: never a fabricated backend for a node with no engine built at
// all.
func applyEngineBackendInfo(payload *mqttproto.AudioPayload, engine engineAvailability) {
	payload.EngineSinkBackend = ""
	payload.EngineSinkTarget = ""
	payload.EngineClockSource = ""
	payload.EngineClockReason = ""
	if engine == nil {
		return
	}
	b, ok := engine.(engineBackendInfo)
	if !ok {
		return
	}
	payload.EngineSinkBackend = b.SinkBackend()
	payload.EngineSinkTarget = b.SinkTarget()
	payload.EngineClockSource, payload.EngineClockReason = b.ClockSource()
}

// applyEngineRestoreStatus writes mgr's current node-level automatic
// restore-retry status onto payload's four EngineRestore* fields, fresh
// on every call -- the same "live, never cached" rule
// [applyEngineAvailability] follows, for the identical reason: whether
// this node's own driver is still retrying or has given up is a live
// fact a cache would make stale. A nil mgr (no asset directory
// configured on this node, matching this loop's other nil-safe optional
// sources) leaves every field at its zero value, which reads as
// [audio.EngineRestoreIdle] on the wire -- never a fabricated "exhausted".
func applyEngineRestoreStatus(payload *mqttproto.AudioPayload, mgr audioSessionSnapshotter, now time.Time) {
	if mgr == nil {
		return
	}
	state, attempts, nextAttempt, lastReason := mgr.NodeRestoreRetryStatus(now)
	payload.EngineRestoreState = string(state)
	payload.EngineRestoreAttempts = int64(attempts)
	payload.EngineRestoreNextAttemptMs = nextAttempt.Milliseconds()
	payload.EngineRestoreLastReason = lastReason
}

// applySettingsStatus writes mgr's current settings-substitution status
// onto payload's three Settings* fields, fresh on every call -- the same
// "live, never cached" rule [applyEngineRestoreStatus] follows, for the
// identical reason: whether the most recently applied audio.settings.
// configure revision substituted a field is a live fact about this node's
// CURRENT settings, not the revision that arrived. A nil mgr (no asset
// directory configured on this node, matching this loop's other nil-safe
// optional sources) leaves every field at its zero value, which reads as
// [audio.SettingsAccepted] on the wire -- never a fabricated
// "substituted".
func applySettingsStatus(payload *mqttproto.AudioPayload, mgr audioSessionSnapshotter) {
	if mgr == nil {
		return
	}
	state, fields, reason := mgr.SettingsSubstitution()
	payload.SettingsState = string(state)
	payload.SettingsSubstitutedFields = fields
	payload.SettingsReason = reason
}

// applyLTCObservation writes ltc's current evidence onto payload's five
// LTC fields, fresh on every call — the same "live, never cached" rule
// [buildAudioSessionReports] follows and for the identical reason: LTC
// liveness must never be inferred from anything cached.
func applyLTCObservation(ctx context.Context, payload *mqttproto.AudioPayload, ltc ltcObserver) {
	testRunning := false
	payload.LTCTestRunning = &testRunning
	if ltc == nil {
		payload.LTCGeneratorState = string(audio.LTCUnsupported)
		payload.LTCGeneratorReason = noLTCObserverReason
		return
	}
	obs := ltc.ObserveLTC(ctx)
	testRunning = obs.TestRunning
	payload.LTCGeneratorState = string(obs.State)
	payload.LTCGeneratorReason = ""
	if obs.State != audio.LTCRunning {
		payload.LTCGeneratorReason = obs.Reason
	}
	if obs.FrameRateKnown {
		payload.LTCFrameRateKnown = true
		payload.LTCFrameRate = string(obs.FrameRate)
	}
	if obs.TimecodeKnown {
		payload.LTCTimecodeKnown = true
		payload.LTCTimecode = string(obs.Timecode)
	}
}

// buildAudioSessionReports turns mgr's current snapshot into wire form,
// bounded to maxAudioSessions via mqttproto's own Validate — this
// function truncates first so a node with more sessions than fit still
// publishes a valid payload rather than none at all. A nil mgr (no asset
// directory configured on this node) reports zero sessions, matching
// buildAudioPayload's own Routes convention: never nil, never omitted.
func buildAudioSessionReports(ctx context.Context, mgr audioSessionSnapshotter) ([]mqttproto.AudioSessionReport, bool) {
	if mgr == nil {
		return []mqttproto.AudioSessionReport{}, false
	}
	snaps := mgr.Snapshot(ctx)
	truncated := false
	if len(snaps) > audioSessionReportLimit {
		snaps = snaps[:audioSessionReportLimit]
		truncated = true
	}
	reports := make([]mqttproto.AudioSessionReport, 0, len(snaps))
	for _, s := range snaps {
		reports = append(reports, sessionReportFromSnapshot(s))
	}
	return reports, truncated
}

// audioSessionReportLimit mirrors mqttproto's unexported maxAudioSessions
// so this package can truncate before Validate ever sees an oversized
// payload, matching renderreport.go's identical surface-truncation
// convention for maxRenderSurfaces.
const audioSessionReportLimit = 16

func sessionReportFromSnapshot(s audio.SessionSnapshot) mqttproto.AudioSessionReport {
	r := mqttproto.AudioSessionReport{
		SessionID:             string(s.ID),
		HasSourceRole:         s.HasSourceRole,
		SourceRole:            string(s.SourceRole),
		HasPlaylist:           s.HasPlaylist,
		PlaylistRevision:      uint64(s.PlaylistRevision),
		HasItem:               s.HasItem,
		ItemID:                s.ItemID,
		ItemIndex:             int64(s.ItemIndex),
		PositionKnown:         s.PositionKnown,
		PositionNotApplicable: !s.PositionKnown && s.NothingLoaded,
		PositionMs:            s.Position.Milliseconds(),
		State:                 string(s.State),
		DesiredRevision:       uint64(s.DesiredRevision),
		HasGain:               s.HasGain,
		Gain:                  float64(s.Gain),
		HasCeiling:            s.HasCeiling,
		Ceiling:               float64(s.Ceiling),
		FadeState:             string(s.FadeState),
		Ducked:                s.Ducked,
		DuckedBy:              string(s.DuckedBy),
		HasAssetProbe:         s.HasAssetProbe,
		AssetProbeState:       string(s.AssetProbeState),
		AssetProbeReason:      s.AssetProbeReason,
		GapKnown:              s.GapKnown,
		ItemGapMs:             s.Gap.Milliseconds(),
		ItemGapReason:         s.GapReason,
		ItemGapNotApplicable:  s.GapNotApplicable,
		Fault:                 string(s.Fault),
		FaultReason:           s.FaultReason,
		LTCClaimState:         string(s.LTCClaimState),
		LTCClaimReason:        s.LTCClaimReason,
		RestorePending:        s.RestorePending,
		RestoreAttempts:       int64(s.RestoreAttempts),
		RestoreNextAttemptMs:  s.RestoreNextAttempt.Milliseconds(),
		RestoreLastReason:     s.RestoreLastReason,
		Stale:                 s.Stale,
		Unreferenced:          s.Unreferenced,
	}
	if r.Fault == "" {
		r.Fault = "none"
	}
	if r.LTCClaimState == "" {
		r.LTCClaimState = "none"
	}
	if r.FadeState == "" {
		r.FadeState = "none"
	}
	if s.PositionKnown {
		observedAt := s.ObservedAt
		r.ObservedAt = &observedAt
	}
	if s.GapKnown {
		gapObservedAt := s.GapObservedAt
		r.ItemGapObservedAt = &gapObservedAt
	}
	if !s.CollectedAt.IsZero() {
		collectedAt := s.CollectedAt
		r.CollectedAt = &collectedAt
	}
	// ADR-051 decision 6: how this session most recently started, from
	// cueActivationTriggerRegistry (package-level, audiostarttrigger.go,
	// written by activateAudio for a coordinator-driven start and by the
	// MultiSync cue-audio trigger for one it started itself). A session
	// that has never started, or one this registry has no record for at
	// all (an announcement, background, or staging session, none of
	// which this ADR's start path ever touches), reports "" and every
	// other field at its zero value.
	if cueActivationTriggerRegistry != nil {
		rec, ok := cueActivationTriggerRegistry.get(s.ID)
		r.StartTriggerNotApplicable = !ok
		if ok {
			r.StartTrigger = rec.Trigger
			r.TriggerSequenceFilename = rec.SequenceFilename
			r.TriggerArrivalNs = rec.ArrivalNs
			r.StartLeadMs = rec.LeadMs
			r.PreparedLate = rec.PreparedLate
			r.TriggerLatenessMs = rec.LatenessMs
		}
	}
	return r
}

func publishAudioPayload(ctx context.Context, pub Publisher, topic, nodeID string, payload mqttproto.AudioPayload, now func() time.Time, logger *slog.Logger) {
	env, err := mqttproto.NewAudioEnvelope(now, nodeID, payload)
	if err != nil {
		logger.Error("failed to build audio report envelope", "error", err)
		return
	}
	data, err := json.Marshal(env)
	if err != nil {
		logger.Error("failed to marshal audio report envelope", "error", err)
		return
	}

	pubCtx, cancel := context.WithTimeout(ctx, audioReportPublishTimeout)
	defer cancel()

	if err := pub.Publish(pubCtx, topic, mqttproto.ObservedDeliveryPolicy.QoS, mqttproto.ObservedDeliveryPolicy.Retain, data); err != nil {
		logger.Warn("audio report publish failed; will retry next tick", "error", err)
		return
	}

	logger.Debug("published audio report",
		"engine_available", payload.EngineAvailable, "outputs_count", payload.OutputsCount,
		"program_available", payload.ProgramAvailable, "ltc_available", payload.LTCAvailable)
}

// buildAudioPayload converts d into the wire payload, deriving
// DeviceAvailable/ProgramAvailable/LTCAvailable from the same
// [splitUsableRoutes] split detectAudioCapabilities uses, so the report and
// the advertised capability set can never disagree about what counts as
// usable. When d.HardwareEnumerated is false, DeviceAvailable/
// ProgramAvailable/LTCAvailable all report "we do not know", never "no
// hardware" — a shell-out failure must never be indistinguishable from a
// clean enumeration that genuinely found nothing.
//
// probedAt is stamped onto DiscoveredAt, the evidence time for every field
// this function derives. ObservedAt is also seeded from probedAt so a
// payload built here — including by a caller that never runs it through
// runAudioReport's per-tick loop, such as this file's own tests — is
// self-consistently Validate-passing on its own; runAudioReport overwrites
// ObservedAt with the tick's own time on every publish (see that
// function's doc comment).
func buildAudioPayload(d audio.Discovery, probedAt time.Time) mqttproto.AudioPayload {
	p := mqttproto.AudioPayload{
		EngineAvailable:          d.EngineUsable,
		EngineReason:             d.EngineReason,
		HardwareEnumerated:       d.HardwareEnumerated,
		HardwareEnumeratedReason: d.HardwareEnumeratedReason,
		Routes:                   make([]mqttproto.AudioRouteReport, 0, len(d.Routes)),
		Truncated:                d.Truncated,
		EnumeratedCount:          int64(d.EnumeratedCount),
		PipeWireEnumerated:       d.PipeWireEnumerated,
		PipeWireEnumeratedReason: d.PipeWireEnumeratedReason,
		DiscoveredAt:             &probedAt,
		ObservedAt:               &probedAt,
		Sessions:                 []mqttproto.AudioSessionReport{},
		// Discovery-time default, self-consistent on its own — a caller
		// that never wires an [ltcObserver] (or calls this function
		// directly, as this file's own tests do) still gets a payload
		// that passes [mqttproto.AudioPayload.Validate]. Every per-tick
		// publish overwrites this via [applyLTCObservation].
		LTCGeneratorState:  string(audio.LTCUnsupported),
		LTCGeneratorReason: noLTCObserverReason,
	}
	if !p.EngineAvailable && p.EngineReason == "" {
		p.EngineReason = "Audio engine probe did not reach PLAYING."
	}

	for _, r := range d.Routes {
		p.Routes = append(p.Routes, mqttproto.AudioRouteReport{
			Device: r.Device, ShortName: r.ShortName, Available: r.Available, Reason: r.Reason,
			Channels: int64(r.Channels), Rate: int64(r.Rate), Format: r.Format,
		})
	}

	usable, ltc := splitUsableRoutes(d.Routes)
	p.OutputsCount = int64(len(usable))

	if !d.HardwareEnumerated {
		reason := d.HardwareEnumeratedReason
		p.DeviceReason, p.ProgramReason, p.LTCReason = reason, reason, reason
	} else if len(usable) > 0 {
		p.DeviceAvailable = true
		p.ProgramAvailable = true
	} else {
		reason := "No hardware audio output reached PLAYING during the probe."
		if !d.HasHardwareCards {
			reason = "No ALSA hardware card found on this node."
		}
		if d.PipeWireEnumeratedReason != "" {
			reason = fmt.Sprintf("%s PipeWire graph read failed: %s", reason, d.PipeWireEnumeratedReason)
		}
		p.DeviceReason = reason
		p.ProgramReason = reason
	}

	if d.HardwareEnumerated {
		if len(ltc) > 0 {
			p.LTCAvailable = true
		} else {
			p.LTCReason = "No audio route passed a probe with at least 3 channels."
		}
	}

	return p
}

// applyTimeline writes mgr's current scheduled-playback timeline onto
// payload's Timeline* fields, fresh on every call for the same reason
// [applyEngineRestoreStatus] is: a session's error against its schedule
// is the definition of a live fact. A nil mgr (no asset directory
// configured on this node, matching this loop's other nil-safe optional
// sources) leaves every field zero, which reads on the wire as this node
// running nothing scheduled -- never as a session perfectly on time.
func applyTimeline(ctx context.Context, payload *mqttproto.AudioPayload, mgr audioSessionSnapshotter) {
	if mgr == nil {
		return
	}
	t := mgr.TimelineSnapshot(ctx)
	payload.TimelineReason = t.Reason
	payload.TimelineNotApplicable = t.NotApplicable
	if !t.Scheduled {
		return
	}
	payload.TimelineScheduled = true
	payload.TimelineSessionID = string(t.SessionID)
	payload.TimelineScheduledAtNs = t.ScheduledAtNs
	payload.TimelineResyncs = t.Resyncs
	payload.TimelineLastResyncReason = t.LastResyncReason
	if !t.Measured {
		return
	}
	payload.TimelineMeasured = true
	payload.TimelineExpectedMs = t.ExpectedMs
	payload.TimelineActualMs = t.ActualMs
	payload.TimelineErrorMs = t.ErrorMs
}

// applyAlignment writes mgr's current program-to-LTC alignment onto
// payload's Alignment* fields, fresh on every call -- matching
// [applyTimeline]'s own live-not-cached rule. A nil mgr leaves every
// field zero, which reads on the wire as this node measuring no
// alignment, never as a session perfectly aligned.
func applyAlignment(ctx context.Context, payload *mqttproto.AudioPayload, mgr audioSessionSnapshotter) {
	if mgr == nil {
		return
	}
	a := mgr.AlignmentSnapshot(ctx)
	payload.AlignmentSessionID = string(a.SessionID)
	payload.AlignmentReason = a.Reason
	payload.AlignmentNotApplicable = a.NotApplicable
	if !a.Measured {
		return
	}
	payload.AlignmentMeasured = true
	payload.AlignmentOffsetMs = a.OffsetMs
	sampledAt := a.SampledAt
	payload.AlignmentSampledAt = &sampledAt
}
