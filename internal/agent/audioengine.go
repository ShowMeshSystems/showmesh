package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/internal/agent/audio/gstengine"
	"github.com/showmeshsystems/showmesh/internal/agent/clock"
	"github.com/showmeshsystems/showmesh/internal/agent/config"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// buildGstEngineConfig turns a delivered audio.node binding into a
// complete [gstengine.Config]: the probe-free part from
// [staticGstEngineConfig], then SampleRate from [resolveNodeSampleRate]
// and ChannelCount from [resolveNodeChannelCount] (the binding's own
// floor raised to match this route's probed channel count when that is
// wider). Both resolvers read the SAME fresh [audio.Discovery] run, taken
// exactly once here: audioDiscoverer shells out to real device probes
// (up to nine subprocess runs across the always-present device and
// every candidate route), so a caller that ran it once per resolver
// would double every rebuild's real device-probing cost and let the rate
// and channel count disagree if the device's state changed between two
// separate runs. Because it probes the device, it must run only AFTER
// the outgoing engine has released that device; see
// [audioEngineRebuilder.rebuild] for the ordering.
func buildGstEngineConfig(ctx context.Context, assetDir string, node audioNodeConfig) (cfg gstengine.Config, sampleRateSource, channelCountSource string) {
	d := discoverAudio(ctx)
	pipewireBacked := node.SinkBackend == pipewireAudioSinkFactory
	rate, rateSource := resolveNodeSampleRate(d, node.ProgramRoute, pipewireBacked)
	channelCount, chCountSource := resolveNodeChannelCount(d, node.ProgramRoute, audioNodeChannelCount(node), pipewireBacked)
	cfg = staticGstEngineConfig(assetDir, node)
	switch cfg.SinkFactory {
	case realAudioSinkFactory:
		// No fallback: a route reaching a physical ALSA device must be
		// built from that device's own probe evidence or refused (see
		// rebuildLocked).
	case pipewireAudioSinkFactory:
		// This node's own PipeWire graph discovery (merged into d by
		// discoverAudio) is consulted above like any other route, so a
		// node.ProgramRoute naming a PipeWire node this graph reports
		// already resolved to real evidence and skips both fallbacks
		// below. They remain the last resort: a route this pass's
		// PipeWire enumeration did not (yet) name, or could never read
		// at all, still ships rather than refuses, matching why this
		// backend exists.
		if rate <= 0 {
			rate, rateSource = scaffoldSampleRate, pipewireFallbackSampleRateSource(d)
		}
		if channelCount <= 0 {
			channelCount, chCountSource = audioNodeChannelCount(node), pipewireFallbackChannelCountSource(d)
		}
	default:
		if rate <= 0 {
			rate, rateSource = scaffoldSampleRate, "fallback: non-hardware sink, no advertised probe evidence for this route"
		}
		if channelCount <= 0 {
			channelCount, chCountSource = audioNodeChannelCount(node), "fallback: non-hardware sink, bindings' highest program or LTC channel index"
		}
	}
	cfg.SampleRate = rate
	cfg.ChannelCount = channelCount
	return cfg, rateSource, chCountSource
}

// pipewireNoProbeSampleRateSource and pipewireNoProbeChannelCountSource
// report a pipewiresink route's fallback rate and channel count
// honestly: "no probe evidence" would read as an ALSA refusal outcome
// (see [noProbeEvidenceSource]), but this value was never a probe result
// at all, just this node's own configured channel floor and a fixed
// 48 kHz, chosen because no device probe is possible while PipeWire
// holds the card.
const (
	pipewireNoProbeSampleRateSource   = "assumed: PipeWire holds the card, so it could not be checked"
	pipewireNoProbeChannelCountSource = "assumed from the highest channel in use: PipeWire holds the card"
)

// pipewireFallbackSampleRateSource and pipewireFallbackChannelCountSource
// report why a pipewiresink route fell back to a guessed rate or channel
// count when this node's own PipeWire graph discovery named no matching
// route: [pipewireNoProbeSampleRateSource]/[pipewireNoProbeChannelCountSource]
// when this node's PipeWire graph simply does not (yet) name this route,
// or a reason naming the actual read failure when d.PipeWireEnumeratedReason
// shows pw-dump ran but could not be parsed: an operator reading either
// value must be able to tell "not found" from "could not be read" apart.
func pipewireFallbackSampleRateSource(d audio.Discovery) string {
	if d.PipeWireEnumeratedReason != "" {
		return "assumed: PipeWire outputs could not be read: " + d.PipeWireEnumeratedReason
	}
	return pipewireNoProbeSampleRateSource
}

func pipewireFallbackChannelCountSource(d audio.Discovery) string {
	if d.PipeWireEnumeratedReason != "" {
		return "assumed from the highest channel in use. PipeWire outputs could not be read: " + d.PipeWireEnumeratedReason
	}
	return pipewireNoProbeChannelCountSource
}

// scaffoldSampleRate is the rate a config falls back to when this node
// has no probe evidence for the bound route: a non-hardware sink
// ([envGstAudioSinkOverride], which accepts whatever it is handed) or a
// [pipewireAudioSinkFactory] route (whose card an ALSA probe can never
// reach while PipeWire holds it). In both cases the value is scaffolding
// rather than a claim about a device; see [pipewireNoProbeSampleRateSource]
// for how that is reported for the PipeWire case. A route bound to the
// real [realAudioSinkFactory] gets no such substitution: see
// [audioEngineRebuilder.rebuild].
const scaffoldSampleRate = 48000

// staticGstEngineConfig builds the part of a [gstengine.Config] that
// needs no route probe: SinkFactory and its route property from
// [audioEngineSinkFactoryAndProps] (production "alsasink"/"device" or
// "pipewiresink"/"target-object" per node.SinkBackend, or the test-only
// [envGstAudioSinkOverride] with no properties at all), ProgramChannels
// and LTCChannel from the binding, and ChannelCount at the binding's own
// floor. SampleRate is left at zero
// and ChannelCount may still be raised: the caller fills both in from a
// real probe once one is safe to run (see [audioEngineRebuilder.rebuild],
// which validates a config built from this BEFORE touching the outgoing
// engine, so a structurally invalid binding never costs a working engine
// its device).
func staticGstEngineConfig(assetDir string, node audioNodeConfig) gstengine.Config {
	sinkFactory, props := audioEngineSinkFactoryAndProps(node)
	return gstengine.Config{
		SinkFactory:     sinkFactory,
		SinkProperties:  props,
		ProgramChannels: node.ProgramChannels,
		LTCChannel:      node.LTCChannel,
		ChannelCount:    audioNodeChannelCount(node),
		Resolve:         gstAssetResolver(assetDir),
	}
}

// newGstEngine constructs the real playback engine from cfg. A
// package-level var, matching audioDiscoverer's own injection
// convention, so audioengine_test.go can prove [audioEngineRebuilder.rebuild]'s
// ordering with an engine double instead of linking GStreamer.
//
// [gstengine.New] returns a non-nil error ONLY when cfg fails
// cfg.Validate(); a genuinely bad or busy device never surfaces as an
// error here (that surfaces later, from the built engine's own
// Available). rebuild's own err != nil branch below is therefore
// unreachable in production, since it only ever calls newGstEngine with
// a cfg already proven to pass Validate() (see rebuild's earlier
// staticCfg.Validate() call, which differs only in SampleRate, and
// rebuild refuses outright rather than calling this when the resolved
// rate or channel count is not positive). It is kept as a
// defensive backstop, not as the meaningful failure path for a bad
// device: that path is [gstengine.Engine.Available] reporting false,
// which rebuild binds and logs like any other outcome.
var newGstEngine = func(cfg gstengine.Config) (audio.Engine, error) {
	return gstengine.New(cfg)
}

// audioEngineRebuilder rebuilds this node's real playback engine every
// time a genuinely newer audio.node binding arrives ([audioBinding]'s
// onNode callback). onNode runs with its own lock released, so two
// deliveries can call [audioEngineRebuilder.rebuild] from different
// goroutines; mu serializes them so at most one rebuild runs at a time,
// and each releases what it displaces before the next one starts (see
// [audioEngineRebuilder.bind]), except the displaced engine's own pipeline
// resources when its teardown times out rather than confirming NULL:
// [gstengine.Engine.Close] leaves those unreleased on purpose rather than
// risk a use-after-free against a state change its own abandoned goroutine
// may still be driving. Serialization alone does not order
// revisions: an older delivery's rebuild can still acquire mu AFTER a
// newer delivery's rebuild already bound its engine. builtRevision and
// haveBuilt (also guarded by mu) are what make a slower rebuild unable to
// overwrite a faster, later one: rebuild drops any revision older than
// the one already bound instead of running.
//
// A gstengine holds its output device until it is closed (see
// [closeReplacedEngine]), so rebuild validates the new binding
// structurally, THEN closes the outgoing engine, THEN probes the route
// and builds the replacement, never the reverse, or the probe observes
// the device still busy and the replacement is opened against a device
// that is not free (the defect this ordering exists to avoid).
// [audio.Manager.RebindEngine] both invalidates every session with a
// live engine handle and detaches the outgoing engine from
// [audio.SwitchableEngine], in that order, so a session in flight is
// failed visibly before its handle can reach a closed engine, and no
// in-flight call can reach the outgoing engine after this method starts
// closing it.
//
// A route bound to the real [realAudioSinkFactory] is only ever built
// from this node's own probe evidence. When discovery recorded none for
// it, rebuild REFUSES to build rather than substituting a rate and
// channel count the device never advertised, and binds an engine that
// reports that refusal. Measured on a MOTU M4: the substituted pair
// (48000Hz, the bindings' own highest channel index) is a combination
// that device does not offer at all, while its advertised pair is
// 44100Hz across 4 channels, so the guess turned a binding redelivered
// at boot into an engine that could not reach PLAYING. Waiting for probe
// evidence instead was rejected: [buildGstEngineConfig] runs discovery
// inline on this very call, so "no evidence" means the probe just ran
// against this route and found nothing, and waiting would only hold
// rebuild's own lock, and every later revision behind it, retrying work
// that belongs to discovery. A later revision, or a redelivery of this
// one, rebuilds normally.
//
// While the outgoing engine is closed and the replacement is
// not yet bound, [audio.SwitchableEngine] reports
// [audio.SwitchableEngineRebindInProgressReason] rather than
// [audio.SwitchableEngineNoBindingReason]: a binding WAS delivered, so a
// caller must not read this window as "never configured", and a session
// command attempted in it classifies as [pkgaudio.FaultRouteChanged]
// rather than [pkgaudio.FaultOther].
type audioEngineRebuilder struct {
	// ctx bounds RebindEngine's own retry work (prepare/Load/Start for
	// every deferred session) — the agent's shutdown-signal context, so
	// a binding delivered while the agent is exiting does not run that
	// work uncancellably. Never context.Background(): RestoreAll gets
	// the same sigCtx at startup, and this is the same guarantee for
	// every rebind after it.
	ctx        context.Context
	assetDir   string
	switchable *audio.SwitchableEngine
	mgr        *audio.Manager
	logger     *slog.Logger

	// onAvailabilityChange, when set, is called after every rebuildLocked
	// call that actually bound an engine (either branch that calls
	// [audioEngineRebuilder.bind]), so the reserved capability
	// advertisement re-detects and republishes on the same event that
	// changed what [audio.SwitchableEngine.Available] would now report,
	// never on a separate poll or timer. This is the only place
	// [audio.SwitchableEngine.Set] is ever called (see rebuildLocked), so
	// hooking it here catches every availability transition this node can
	// produce: a binding arriving, a rebind that fails to build (route
	// change, no probe evidence), and a later rebind that recovers.
	// Set via [audioEngineRebuilder.SetAvailabilityChangeCallback], never
	// passed to the constructor: it needs the MQTT connection built after
	// this rebuilder is (see agent.go).
	onAvailabilityChange func()

	// phcInterfaceSource, when set, reports the network interface this
	// node's currently accepted node.clock configuration names (RES-019
	// section 7.2 candidate A, ADR-046: the audio pipeline clock is the
	// SAME PHC node.clock.ptp.* already evaluates, read independently of
	// whatever lock state that provider reports: rate-locking to the
	// card's own oscillator needs no grandmaster at all). ok is false
	// when no node.clock.configure has ever been accepted. nil (a node
	// started with no clock manager wired, or a test that never calls
	// [audioEngineRebuilder.SetPHCInterfaceSource]) means never attempt
	// a PHC clock at all: the engine builds exactly as it did before
	// this field existed. Set via [audioEngineRebuilder.
	// SetPHCInterfaceSource], matching onAvailabilityChange's identical
	// post-construction wiring convention (clockBind is built after this
	// rebuilder, see agent.go).
	phcInterfaceSource func() (iface string, ok bool)

	mu            sync.Mutex
	haveBuilt     bool
	builtRevision int64
	builtNode     audioNodeConfig

	// outputHeld is set once an outgoing engine's Close timed out. Its pipeline
	// may still hold the output, so a later failed build names that as the cause.
	outputHeld bool

	// heldNode is the audioNodeConfig the currently bound real engine was
	// built from, valid only when heldNodeOK is true (set ONLY on
	// rebuildLocked's truly successful branch, engine.Available() == true
	// after a real build; cleared to false on every other outcome). See
	// [audioEngineRebuilder.HeldNode]: this is what lets a post-bind
	// capability detection avoid re-probing a device the engine it just
	// bound is actively playing through, which real ALSA hardware
	// reports EBUSY for a second, concurrent open.
	heldNode   audioNodeConfig
	heldNodeOK bool
}

func newAudioEngineRebuilder(ctx context.Context, assetDir string, switchable *audio.SwitchableEngine, mgr *audio.Manager, logger *slog.Logger) *audioEngineRebuilder {
	return &audioEngineRebuilder{ctx: ctx, assetDir: assetDir, switchable: switchable, mgr: mgr, logger: logger}
}

// SetAvailabilityChangeCallback installs f as [audioEngineRebuilder]'s own
// onAvailabilityChange hook, matching [audioBinding.SetNodeBrokenCheck]'s
// own post-construction setter convention (both need a dependency built
// after their owning struct). Guarded by r.mu, the same lock bind reads
// it under (via rebuildLocked's callers), so this is safe to call
// concurrently with an in-flight rebuild racing in from an already-
// subscribed connection; agent.go still calls it exactly once.
//
// f is also called once, immediately, right after it is installed. This
// closes the residual race a plain assignment leaves open: newMQTTConn's
// subscription can already be live, and so able to deliver a real
// audio.node.configure and run rebuild, before this setter's own call
// site in agent.go executes (audioEngineRebuilder is necessarily
// constructed before the Publisher this callback needs exists, so the
// setter cannot run any earlier). A bind that fires while
// onAvailabilityChange is still nil publishes nothing on its own; this
// unconditional catch-up call runs a fresh detection immediately after
// wiring completes regardless, and since that detection reads
// audioEngineAvailable() fresh rather than a stale snapshot from
// whatever bind may have been missed, it reports the CURRENT state
// correctly whether or not anything was actually missed.
func (r *audioEngineRebuilder) SetAvailabilityChangeCallback(f func()) {
	r.mu.Lock()
	r.onAvailabilityChange = f
	r.mu.Unlock()
	f()
}

// SetPHCInterfaceSource installs f as this rebuilder's own
// phcInterfaceSource. Unlike SetAvailabilityChangeCallback, f is not
// called immediately: it is only ever read from inside a rebuild, which
// happens naturally on the next audio.node.configure delivery or restore
// retry, and a pipeline's clock cannot change without a rebuild anyway
// (cfg.Clock's own doc comment), so there is no residual race to close
// here.
func (r *audioEngineRebuilder) SetPHCInterfaceSource(f func() (string, bool)) {
	r.mu.Lock()
	r.phcInterfaceSource = f
	r.mu.Unlock()
}

// installAudioCapabilityRepublish wires rebuilder's availability-change
// hook to scheduleCapabilityDetection: a binding arriving, failing to
// build, or later recovering all change what audioEngineAvailable() (and
// so the reserved audio playback/mix/transition capability set alongside
// "audio.engine") would now report; without this, the retained hello
// only reflects that evidence as of the last MQTT (re)connect, so a
// binding delivered after connect ships no capability signal at all
// until the next reconnect, and a binding lost after connect leaves a
// stale positive standing indefinitely.
//
// Called only from [connectAndInstallCapabilityRepublish]; see that
// function's own doc comment for why the call lives there rather than as
// a bare statement in Run: extracting this function alone, and testing
// only it directly, does NOT exercise Run's own call site at all, which
// a review round confirmed by deleting that call site outright and
// finding go test ./internal/agent/ still green.
func installAudioCapabilityRepublish(rebuilder *audioEngineRebuilder, ctx context.Context, pub Publisher, cfg config.Config, bootID string, startedAt time.Time, status *fppConnectHTTPStatus, logger *slog.Logger) {
	var advertisedLTC atomic.Bool
	rebuilder.SetAvailabilityChangeCallback(func() {
		scheduleCapabilityDetection(ctx, pub, cfg, bootID, startedAt, status, logger)
		// Detection republishes hello, but never runs for a configured
		// capability list, which still gains or loses the timecode test.
		if hasLTC := hasLTCOutput(); len(cfg.Capabilities) != 0 && advertisedLTC.Swap(hasLTC) != hasLTC {
			go republishConfiguredHello(ctx, pub, cfg, bootID, startedAt, status, logger)
		}
	})
}

func republishConfiguredHello(ctx context.Context, pub Publisher, cfg config.Config, bootID string, startedAt time.Time, status *fppConnectHTTPStatus, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, advertiseTimeout)
	defer cancel()
	if _, err := publishHello(ctx, pub, cfg, bootID, startedAt, cfg.Capabilities, resolveInboundListener(cfg, status, logger)); err != nil {
		logPublishFailure(logger, "hello (timecode output change)", cfg.NodeID, err)
	}
}

// connectAndInstallCapabilityRepublish is Run's own single call site for
// both constructing this node's MQTT connection and wiring
// installAudioCapabilityRepublish onto the result (the two cannot be
// separated, since that wiring needs a live Publisher connect alone
// produces). connect is Run's real newMQTTConn dial, injected so a test
// can call this SAME function (not a hand-copy of it) with a fake
// connector instead, exercising the actual production statement
// sequence, installAudioCapabilityRepublish's call included, without
// dialing a real broker: see
// TestConnectAndInstallCapabilityRepublishWiresTheRealCallSite, which is
// mutation-checked against exactly this function's own body (delete the
// installAudioCapabilityRepublish call here and that test fails; the
// narrower TestInstallAudioCapabilityRepublishRepublishesOnRebuild below
// does not, since it calls installAudioCapabilityRepublish directly and
// so cannot see whether Run's own call site still exists).
func connectAndInstallCapabilityRepublish(connect func() (Conn, error), rebuilder *audioEngineRebuilder, ctx context.Context, cfg config.Config, bootID string, startedAt time.Time, status *fppConnectHTTPStatus, logger *slog.Logger) (Conn, error) {
	conn, err := connect()
	if err != nil {
		return nil, err
	}
	installAudioCapabilityRepublish(rebuilder, ctx, conn, cfg, bootID, startedAt, status, logger)
	return conn, nil
}

// validationSampleRate is a placeholder used only to satisfy
// cfg.Validate()'s SampleRate>0 check before the real route probe runs.
// It never reaches a built engine: [buildGstEngineConfig] overwrites
// SampleRate with real probe evidence after the outgoing engine closes.
const validationSampleRate = 1

// audioRebuildOutcome is what one [audioEngineRebuilder.rebuildResult]
// call actually did — reported back to internal/agent's own automatic
// restore-retry driver (audiorestoreretry.go) so it can tell an
// attempt that genuinely ran the probe-and-build sequence apart from a
// dropped, stale revision, and can report "why the last attempt did not
// build an engine" (docs/build/IDENTIFIER-REGISTER.md
// audio_session.restore.last_reason) without re-deriving it from a log
// line.
type audioRebuildOutcome struct {
	// Attempted is false only when node.Revision was dropped as older
	// than the one already bound, or when [rebuildIfUnavailable] declined
	// to act at all (see Skipped below). The retry driver replays the
	// same, already-accepted binding on every automatic attempt, so a
	// dropped revision can only happen there if a genuinely newer binding
	// raced in concurrently and won.
	Attempted bool
	// Skipped is true only when [rebuildIfUnavailable] found the engine
	// already available, checked atomically with that decision, and did
	// nothing at all — no invalidation, no close, no probe, no build.
	// Always false for [rebuild]/[rebuildResult], which never skip.
	Skipped bool
	// Available and Reason mirror the bound engine's own
	// [audio.Engine.Available] at the moment this call bound it — Reason
	// is populated whenever Available is false, and meaningless
	// (untouched) when Attempted is false.
	Available bool
	Reason    string
}

// rebuild is the onNode callback [audioBinding] invokes for every
// genuinely newer audio.node.configure delivery; it discards the
// [audioRebuildOutcome] [rebuildResult] returns, since a coordinator-
// pushed binding has nowhere to report it. See [rebuildResult]'s own doc
// comment for the actual rebuild logic.
func (r *audioEngineRebuilder) rebuild(node audioNodeConfig) {
	r.rebuildResult(node)
}

// rebuildResult is [rebuild]'s own body, returning what it actually did.
// A genuinely newer audio.node.configure delivery always rebuilds,
// regardless of the currently bound engine's own availability — an
// operator or the coordinator asked for this specific binding, and a
// stale-availability skip would silently ignore that request. See
// [rebuildIfUnavailable] for the automatic retry driver's own,
// availability-gated entry point.
func (r *audioEngineRebuilder) rebuildResult(node audioNodeConfig) audioRebuildOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rebuildLocked(node)
}

// rebuildIfUnavailable is the automatic retry driver's own entry point
// (audiorestoreretry.go), replacing a separate, unsynchronised
// engineAvailable() read the driver used to take before calling rebuild:
// that shape was a TOCTOU — a genuine audio.node.configure delivery
// (a real [rebuild] call, from [audioBinding]'s onNode callback on
// another goroutine) could finish in the gap between the driver's stale
// read and its own rebuild call, and the driver, still trusting that
// stale "unavailable" answer, would call rebuild anyway and tear the
// concurrent delivery's own working engine back down — failing every
// session that binding had just restored, for no benefit to the one
// session the retry was trying to help.
//
// This closes that gap by checking [audio.SwitchableEngine.Available]
// itself, under the SAME r.mu that guards every rebuild: no rebuild,
// concurrent or otherwise, can complete between this check and this
// call's own decision to act, because both run under one lock
// acquisition. If the engine already reports available, this returns
// immediately (Skipped: true, Attempted: false) without touching
// anything — no invalidation, no close, no probe, no build; whatever is
// keeping a session pending in that case is not a device problem, and
// rebuilding would only risk the sessions that ARE working.
func (r *audioEngineRebuilder) rebuildIfUnavailable(node audioNodeConfig) audioRebuildOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ok, _ := r.switchable.Available(); ok {
		return audioRebuildOutcome{Skipped: true}
	}
	return r.rebuildLocked(node)
}

// rebuildLocked is [rebuildResult]'s and [rebuildIfUnavailable]'s shared
// body. Caller holds r.mu. Every ordering and behavior guarantee in this
// method's own package doc comment (validate, rebind, close, probe,
// build — every probe call site after the close) is unchanged from the
// single rebuildResult this was split out of; this only adds the return
// value alongside each existing return point.
func (r *audioEngineRebuilder) rebuildLocked(node audioNodeConfig) audioRebuildOutcome {
	// applyNode orders acceptance, not execution: it records a newer
	// revision and releases its own lock before calling onNode, so an
	// older delivery's rebuild can still reach mu after a newer one has
	// already bound its engine. Running it would tear the newer binding
	// down and leave the node playing a superseded one.
	if r.haveBuilt && node.Revision < r.builtRevision {
		if r.logger != nil {
			r.logger.Warn("dropped an audio.node revision older than the one currently bound",
				"revision", node.Revision, "bound_revision", r.builtRevision)
		}
		return audioRebuildOutcome{}
	}

	// RES-019 section 8: bound independently of whether the engine build
	// below succeeds. This is a scheduling adjustment, not part of the
	// playback engine itself, and a node with no working audio output
	// still owes a refusal at the correct instant rather than a silently
	// wrong one.
	r.mgr.SetOutputLatency(node.OutputLatency.effectiveOutputLatencyUs())

	staticCfg := staticGstEngineConfig(r.assetDir, node)
	staticCfg.SampleRate = validationSampleRate
	if err := staticCfg.Validate(); err != nil {
		if r.logger != nil {
			r.logger.Error("audio.node.configure delivered a binding this node cannot build an engine from", "revision", node.Revision, "error", err)
		}
		return audioRebuildOutcome{Attempted: true, Available: false, Reason: err.Error()}
	}

	prev := r.mgr.RebindEngine(r.ctx, r.switchable, nil, audio.RebindReasonEngineRebind)
	if !closeReplacedEngine(prev, r.logger) {
		r.outputHeld = true
	}

	cfg, rateSource, channelCountSource := buildGstEngineConfig(context.Background(), r.assetDir, node)
	if cfg.SampleRate <= 0 || cfg.ChannelCount <= 0 {
		reason := r.heldOutputReasonOr(fmt.Sprintf("This node has not found output %s, so it plays no audio. Check the output and its cable.", node.ProgramRoute))
		if r.logger != nil {
			r.logger.Error("refused to build the real audio engine against a route with no probe evidence", "revision", node.Revision, "program_route", node.ProgramRoute,
				"sample_rate_source", rateSource, "channel_count_source", channelCountSource)
		}
		r.heldNodeOK = false
		r.bind(gstengine.NewUnavailable(reason))
		r.builtRevision, r.builtNode = node.Revision, node
		r.haveBuilt = true
		return audioRebuildOutcome{Attempted: true, Available: false, Reason: reason}
	}
	// PHC pipeline clock only for pipewiresink (ADR-046): alsasink
	// already lets the card provide the clock with no slaving, and an
	// external clock would put GstAudioBaseSink into skew stepping.
	if node.SinkBackend == pipewireAudioSinkFactory {
		cfg.Clock, cfg.ClockKind, cfg.ClockUnavailableReason = r.buildPipelineClockLocked()
	} else {
		cfg.ClockUnavailableReason = "This output uses the sound card's own clock, so no network clock is applied."
	}
	engine, err := newGstEngine(cfg)
	if err != nil {
		// See newGstEngine's doc comment: production never reaches this
		// branch, since cfg already passed the identical structural
		// Validate() above. Kept as a defensive backstop only. Still
		// binds an explicitly unavailable engine (matching the "no probe
		// evidence" branch above) rather than returning with the outgoing
		// engine merely detached: an available-to-unavailable transition
		// is a withdrawal like any other capability publish, not a
		// special case that gets to skip re-detection.
		if cfg.Clock != nil {
			_ = cfg.Clock.Close()
		}
		if r.logger != nil {
			r.logger.Error("failed to build the real audio engine after releasing the outgoing one; this node has no audio engine until the next audio.node.configure", "revision", node.Revision, "error", err)
		}
		reason := r.heldOutputReasonOr(err.Error())
		r.heldNodeOK = false
		r.bind(gstengine.NewUnavailable(reason))
		r.builtRevision, r.builtNode = node.Revision, node
		r.haveBuilt = true
		return audioRebuildOutcome{Attempted: true, Available: false, Reason: reason}
	}
	ok, reason := engine.Available()
	if r.outputHeld {
		if ok {
			if r.logger != nil {
				r.logger.Warn("built the audio engine although an earlier engine did not finish shutting down", "revision", node.Revision)
			}
		} else {
			if r.logger != nil {
				r.logger.Error("the audio engine did not start and an earlier engine did not finish shutting down", "revision", node.Revision, "unavailable_reason", reason)
			}
			closeReplacedEngine(engine, r.logger)
			engine, reason = gstengine.NewUnavailable(outputHeldReason), outputHeldReason
		}
	}
	if r.logger != nil {
		r.logger.Info("rebuilt the real audio engine from a delivered audio.node binding",
			"revision", node.Revision, "program_route", node.ProgramRoute,
			"sample_rate", cfg.SampleRate, "sample_rate_source", rateSource,
			"channel_count", cfg.ChannelCount, "channel_count_source", channelCountSource,
			"available", ok, "unavailable_reason", reason)
	}
	r.heldNode, r.heldNodeOK = node, ok
	r.bind(engine)
	// Advanced only on a revision whose engine is actually bound, so the
	// guard above never drops a revision on the strength of a failed build.
	r.builtRevision, r.builtNode = node.Revision, node
	r.haveBuilt = true
	return audioRebuildOutcome{Attempted: true, Available: ok, Reason: reason}
}

// rebuildForClockChange rebuilds the bound PipeWire engine from the node it
// was built from, through the same path an audio.node delivery takes, so its
// pipeline clock follows a changed node.clock interface. alsasink takes no clock.
func (r *audioEngineRebuilder) rebuildForClockChange() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.haveBuilt || r.builtNode.SinkBackend != pipewireAudioSinkFactory {
		return
	}
	if r.logger != nil {
		r.logger.Info("rebuilding the audio engine because the node.clock interface changed", "revision", r.builtNode.Revision)
	}
	r.rebuildLocked(r.builtNode)
}

// HeldNode reports the audioNodeConfig the currently bound real engine
// was built from, and true only when that engine genuinely reports
// itself available right now. A second, concurrent probe of ok's
// ProgramRoute or LTCRoute must not be attempted: on real ALSA hardware
// it would observe snd_pcm_open EBUSY against the device the engine
// itself is successfully playing through, and a caller must never let
// that busy result overwrite the far stronger evidence an actively
// bound engine already is (probe.go's own ProbeResult.Busy doc
// comment states this exact rule). Safe for concurrent use.
func (r *audioEngineRebuilder) HeldNode() (node audioNodeConfig, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.heldNode, r.heldNodeOK
}

// newPHCReader opens index as a [gstengine.ClockReader]: a package var,
// matching this file's own newGstEngine injection convention, so a test
// can exercise [audioEngineRebuilder.buildPipelineClockLocked] without a
// real PHC device.
var newPHCReader = func(index int) (gstengine.ClockReader, error) {
	return clock.OpenPHC(index)
}

// newRealtimeReader opens this host's own CLOCK_REALTIME as a
// [gstengine.ClockReader]: a package var, matching newPHCReader's own
// injection convention, so a test can exercise
// [audioEngineRebuilder.buildPipelineClockLocked]'s no-PHC branch without
// depending on this test host's real network interfaces.
var newRealtimeReader = func() gstengine.ClockReader {
	return clock.NewRealtimeReader()
}

// phcIndexForInterface reports iface's PHC index: a package var over
// [clock.PHCIndexForInterface], matching newPHCReader's identical
// injection convention, so a test can exercise
// [audioEngineRebuilder.buildPipelineClockLocked]'s branches without
// depending on this test host's real network interfaces (this platform
// may not even support PHC lookups at all, see clock/phc_other.go).
var phcIndexForInterface = clock.PHCIndexForInterface

// buildPipelineClockLocked attempts to open this node's pipeline clock
// off the network interface its currently accepted node.clock
// configuration names (RES-019 section 7.2 candidate A, ADR-046). Caller
// holds r.mu.
//
// reader is nil with no reason at all in the ordinary, unconfigured
// case: r.phcInterfaceSource is nil (no clock manager wired), or it
// reports ok=false (no node.clock.configure ever accepted) or an empty
// interface. That is not a failure: it is exactly what this node
// reported before this seam existed, so [Config.ClockUnavailableReason]
// is left empty rather than manufacturing a reason for nothing having
// been configured.
//
// A named interface with genuinely no associated PHC (found == false, no
// error) is likewise not a failure: [clock.NewRealtimeReader] is
// returned instead, kind [gstengine.ClockKindRealtime], proven by hand
// on a Raspberry Pi 3B+ node whose interface has no PHC hardware at all,
// where GStreamer's own default clock left the output pipeline prerolled
// forever and CLOCK_REALTIME played correctly. reader is nil WITH a
// reason only for a real operational failure: the PHC lookup itself
// erroring, or a named PHC that could not be opened; [Engine.
// installClock] carries that reason through to node.audio.engine.
// clock_reason unchanged.
func (r *audioEngineRebuilder) buildPipelineClockLocked() (reader gstengine.ClockReader, kind string, unavailableReason string) {
	if r.phcInterfaceSource == nil {
		return nil, "", ""
	}
	iface, ok := r.phcInterfaceSource()
	if !ok || iface == "" {
		return nil, "", ""
	}
	index, found, err := phcIndexForInterface(iface)
	if err != nil {
		return nil, "", fmt.Sprintf("PHC lookup for interface %s failed: %v", iface, err)
	}
	if !found {
		return newRealtimeReader(), gstengine.ClockKindRealtime, ""
	}
	rd, err := newPHCReader(index)
	if err != nil {
		return nil, "", fmt.Sprintf("opening the PHC device for interface %s failed: %v", iface, err)
	}
	return rd, gstengine.ClockKindPHC, ""
}

// bind installs engine as this node's current engine through
// [audio.Manager.RebindEngine], so the swap and the retry of every
// restore deferred while no engine was bound run under the manager's
// rebindMu and cannot interleave with a concurrent binding. The engine
// RebindEngine hands back is closed as a defensive backstop: under
// [audioEngineRebuilder.rebuild]'s own mu it is always nil today, since
// rebuild's earlier detach-and-close step already released whatever
// this node held before probing and building the replacement.
func (r *audioEngineRebuilder) bind(engine audio.Engine) {
	closeReplacedEngine(r.mgr.RebindEngine(r.ctx, r.switchable, engine, audio.RebindReasonEngineRebind), r.logger)
	if r.onAvailabilityChange != nil {
		r.onAvailabilityChange()
	}
}

// audioSettingsFromWire converts a decoded "audio.settings.configure"
// payload into [audio.Settings] — the same conversion boundary
// audioNodeConfig/gstengine.Config crosses, kept as its own small
// function so agent.go's wiring reads as one call rather than an inline
// struct literal.
func audioSettingsFromWire(p audioSettingsConfig) audio.Settings {
	leadMs := audio.DefaultSettings.MultisyncStartLeadMs
	if p.MultisyncStartLeadMs != nil {
		leadMs = *p.MultisyncStartLeadMs
	}
	return audio.Settings{
		DriftIgnoreThresholdMs:    p.DriftIgnoreThresholdMs,
		DefaultFadeCurve:          pkgaudio.FadeCurve(p.DefaultFadeCurve),
		DefaultFadeDurationMs:     p.DefaultFadeDurationMs,
		DefaultMaxBackgroundGain:  pkgaudio.Ceiling(p.DefaultMaxBackgroundGain),
		DuckTargetGain:            pkgaudio.Gain(p.DuckTargetGain),
		DuckFadeDurationMs:        p.DuckFadeDurationMs,
		DuckRestoreFadeDurationMs: p.DuckRestoreFadeDurationMs,
		LTCFrameRate:              pkgaudio.LTCFrameRate(p.LTCFrameRate),
		LTCDefaultStartOffset:     pkgaudio.LTCTimecode(p.LTCDefaultStartOffset),
		MultisyncStartLeadMs:      leadMs,
	}
}

// outputHeldReason replaces a failed build's reason while an earlier
// engine's Close has timed out; only an agent restart frees that output.
const outputHeldReason = "Audio output did not start because the previous output did not shut down. Restart the ShowMesh agent on this node."

// heldOutputReasonOr returns outputHeldReason while an earlier Close has
// timed out, and reason otherwise. Caller holds r.mu.
func (r *audioEngineRebuilder) heldOutputReasonOr(reason string) string {
	if r.outputHeld {
		return outputHeldReason
	}
	return reason
}

// closeReplacedEngine releases an outgoing engine's own resources and
// reports whether it did. Only [gstengine.ErrCloseIncomplete] reports
// false: that teardown timed out and the output may still be held.
func closeReplacedEngine(prev audio.Engine, logger *slog.Logger) (released bool) {
	closer, ok := prev.(interface{ Close() error })
	if !ok {
		return true
	}
	err := closer.Close()
	if err == nil {
		return true
	}
	if logger != nil {
		logger.Error("the audio engine a rebind replaced did not shut down cleanly", "error", err)
	}
	return !errors.Is(err, gstengine.ErrCloseIncomplete)
}
