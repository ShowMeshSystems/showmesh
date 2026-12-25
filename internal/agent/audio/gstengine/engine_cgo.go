//go:build cgo

package gstengine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	glib "github.com/go-gst/go-glib/pkg/glib/v2"
	gobject "github.com/go-gst/go-glib/pkg/gobject/v2"
	"github.com/go-gst/go-gst/pkg/gst"
	"github.com/go-gst/go-gst/pkg/gstaudio"

	agentaudio "github.com/showmeshsystems/showmesh/internal/agent/audio"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// requiredElementFactories are the GStreamer elements the output topology
// needs regardless of configuration. cfg.SinkFactory is checked
// separately since it is configuration, not a fixed requirement.
// interleaveSampleFormat is the sample format every channel negotiates
// immediately before interleave's sink pads, program mixer, silence, and
// LTC alike. interleave requires every sink pad to agree on one format;
// left to negotiate independently, different branches can settle on
// different ones depending on timing, which breaks interleave's per-pad
// width bookkeeping.
const interleaveSampleFormat = "F32LE"

var requiredElementFactories = []string{
	"audiomixer", "interleave", "deinterleave", "audioconvert",
	"audioresample", "capsfilter", "volume", "decodebin", "filesrc",
	"queue", "audiotestsrc", "appsrc",
}

// Engine is the real [agentaudio.Engine] backend: one continuously
// running GStreamer pipeline for the node's audio output device.
// Concurrent sessions are flat branches sharing that one pipeline, mixed
// per program channel and interleaved onto the configured output layout.
type Engine struct {
	cfg Config

	availOK     bool
	availReason string

	pipeline gst.Pipeline

	// channelMixers holds one audiomixer per cfg.ProgramChannels entry,
	// same order, each already linked into the interleave stage.
	channelMixers []gst.Element

	// ltc is non-nil exactly when cfg.LTCChannel != 0, owning that
	// channel's appsrc and the state of whatever LTC run drives it.
	ltc *ltcChannel

	mu      sync.Mutex
	handles map[agentaudio.EngineHandle]*branch

	// inFlightReplacements holds every swap replacement built but not
	// yet swapped into handles or torn down, never reachable through
	// handles, so Close must sweep it too. Guarded by e.mu.
	inFlightReplacements map[*branch]*inFlightReplacement

	// retiringBranches holds every branch a swap has already muted and
	// re-pointed handles away from, whose teardown is still running on
	// its own goroutine (see retireAsync). Guarded by e.mu.
	retiringBranches map[*branch]struct{}

	// releaseGate admits one [Engine.ReleaseAll] sweep at a time, and is
	// a channel rather than a mutex so waiting for it honours the
	// caller's ctx: a second emergency stop must never be held past its
	// own budget by the first. It is taken only after that call has
	// already muted everything it targets.
	releaseGate chan struct{}

	// teardownTurn admits one branch teardown at a time on this shared
	// pipeline. Two GStreamer state changes in flight at once against
	// sibling elements of the same pipeline were observed deferring
	// behind each other past their own bounds; every teardown caller
	// passes through here, so that can never happen. It is held only
	// around the state change and element removal, never while waiting.
	teardownTurn chan struct{}

	// elementIndex maps every one of a branch's own element names (all
	// eight from [branch.elements], not only filesrc/decodebin — every
	// one of them is a direct sibling in the shared pipeline, per
	// branch's own doc comment, so any of them can be a bus error's
	// source, not only decodebin's dynamically created internal children)
	// to that branch, for [Engine.branchForSource] to attribute a bus
	// error to the right branch. It is populated as soon as a branch's
	// element names are known — before the elements themselves exist and
	// before the branch is confirmed loaded and added to handles — since
	// a decode error arrives exactly during that unconfirmed window.
	elementIndex map[string]*branch

	nextID atomic.Uint64

	// lagFloor is how far the mixers have stood behind the pipeline clock,
	// fed by watchBus and read when a branch joins; see [mixerLagFloor].
	lagFloor      mixerLagFloor
	lagUnreadable sync.Once

	brokenMu     sync.Mutex
	brokenReason string

	// startedAt is this Engine instance's counting epoch for
	// GlitchCounts.Since -- a fresh Engine on every rebind, so a
	// consumer reading a falling count can tell it apart from a reset.
	startedAt time.Time

	// streamWarningCount/resourceWarningCount/otherWarningCount and
	// qosCount are cumulative bus-message counts watchBus has observed
	// since startedAt, classified by GError domain (see
	// classifyWarningDomain). Plain atomics, not mutex-guarded, matching
	// nextID: watchBus runs on its own goroutine and these are read from
	// GlitchCounts by a report loop with no other reason to take e.mu.
	streamWarningCount   atomic.Uint64
	resourceWarningCount atomic.Uint64
	otherWarningCount    atomic.Uint64
	qosCount             atomic.Uint64

	// lastWarningLogNano bounds warning log volume (see watchBus); owned
	// solely by the watchBus goroutine, so a plain field, not an atomic.
	lastWarningLogNano int64

	// anyTeardownIncomplete latches true the moment any branch teardown
	// ever defers (see errTeardownDeferredForRace) or the final pipeline
	// transition to NULL times out. It is engine-scoped rather than
	// derived from Close's own fan-out because a branch can defer during
	// a Release that ran before Close and already deleted the handle
	// from e.handles, so Close's fan-out over the handles it still holds
	// would otherwise never see that branch and would report a false
	// clean Close.
	anyTeardownIncomplete atomic.Bool

	// pipelineStateAtClose is the pipeline's own GStreamer state, read
	// once by Close immediately before releasing its reference to
	// e.pipeline (see releaseBus: go-gst's finalizer does not reliably
	// reclaim a GStreamer object's own internal resources, so Close
	// drops this reference explicitly rather than leaving it for GC,
	// which makes the live object unsafe to query afterward). Zero value
	// when Close's own SetState(NULL) attempt was abandoned or deferred
	// rather than confirmed.
	pipelineStateAtClose gst.State

	// clockStatus is [Engine.ClockSource]'s own evidence: which clock
	// this pipeline actually runs on, and why. Set by installClock
	// before the pipeline's first state change, and updated again by
	// phcClockGetTime the moment a PHC read fails, so a clock that goes
	// unreadable after install stops claiming [clockSourcePHC] on the
	// wire. An atomic.Pointer, not plain fields: phcClockGetTime writes
	// from GStreamer's own scheduling thread while ClockSource reads
	// from a report goroutine, and backend/reason must always be read
	// together as the pair that was true at the same instant.
	clockStatus atomic.Pointer[clockStatus]

	// clockLastNanos caches the most recent successful cfg.Clock.Now()
	// reading in nanoseconds, so a transient read failure returns the
	// last known value instead of blocking or erroring out of a callback
	// GStreamer's own scheduling thread invokes. Seeded by installClock
	// from its own successful read, so a failure on the very first
	// callback reports that reading rather than the Unix epoch.
	clockLastNanos atomic.Int64

	closeOnce sync.Once
	closeErr  error
	done      chan struct{}
}

var _ agentaudio.Engine = (*Engine)(nil)
var _ agentaudio.GlitchObserver = (*Engine)(nil)

// New builds and starts the output pipeline described by cfg. It never
// fails on missing plugins, a missing device, or any other environment
// gap — those are reported truthfully by [Engine.Available] instead, so a
// caller can construct one Engine at startup and query it rather than
// handling a constructor error that would otherwise hide the reason.
// New only fails for a structurally invalid cfg.
func New(cfg Config) (*Engine, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	gst.Init()

	e := &Engine{
		cfg:                  cfg,
		handles:              make(map[agentaudio.EngineHandle]*branch),
		inFlightReplacements: make(map[*branch]*inFlightReplacement),
		retiringBranches:     make(map[*branch]struct{}),
		elementIndex:         make(map[string]*branch),
		releaseGate:          make(chan struct{}, 1),
		teardownTurn:         make(chan struct{}, 1),
		done:                 make(chan struct{}),
		startedAt:            time.Now(),
	}

	if reason := e.checkPrerequisites(); reason != "" {
		e.availReason = reason
		return e, nil
	}

	if err := e.buildPipeline(); err != nil {
		e.releaseAfterFailedBuild()
		e.availReason = fmt.Sprintf("could not build output pipeline: %v", err)
		return e, nil
	}
	// Started before the settle window below, not after it: LTC is the
	// only channel whose source is fed from Go, so its own pad does not
	// negotiate until the feeder pushes, and a layout the device refuses
	// on that pad would otherwise surface just after the build had
	// already reported success.
	if e.ltc != nil {
		e.ltc.feedStarted.Store(true)
		go e.runLTCFeeder(e.ltc)
	}
	if err := e.awaitSustainedPlaying(); err != nil {
		e.releaseAfterFailedBuild()
		e.availReason = fmt.Sprintf("could not build output pipeline: %v", err)
		return e, nil
	}

	e.availOK = true
	go e.watchBus()
	return e, nil
}

// releaseAfterFailedBuild returns a partially built pipeline to NULL so
// a build that could not reach sustained playback does not keep holding
// the output device. An engine reporting itself unavailable while its
// ALSA route reads as state OPEN in /proc/asound is unrecoverable short
// of restarting the agent, since nothing else can claim that device and
// no operator action reclaims it. It delegates to [Engine.Close], which
// already stops the LTC feeder before flushing the pipeline to NULL in
// the one order that does not deadlock a feeder blocked under
// backpressure; a later Close by the caller observes the same idempotent
// outcome. Available() keeps reporting the build's own reason rather
// than Close's, since availOK was never set.
func (e *Engine) releaseAfterFailedBuild() {
	if e.pipeline == nil {
		return
	}
	if err := e.Close(); err != nil {
		slog.Warn("gstengine: a failed output pipeline build did not fully release its device", "error", err)
	}
}

// NewUnavailable returns an Engine that was never built and reports
// false with reason from [Engine.Available], refusing every call the way
// any other unavailable Engine does. It exists so a caller that must
// refuse to build at all -- a node whose bound route has no probe
// evidence, where inventing a sample rate or channel count would open a
// real device with a layout it never advertised -- can still bind
// something that states why, rather than leaving nothing bound and
// having the node report a rebuild that is not actually in progress.
// It holds no device and needs no Close, though Close is safe.
func NewUnavailable(reason string) *Engine {
	return &Engine{
		availReason:          reason,
		handles:              make(map[agentaudio.EngineHandle]*branch),
		inFlightReplacements: make(map[*branch]*inFlightReplacement),
		retiringBranches:     make(map[*branch]struct{}),
		elementIndex:         make(map[string]*branch),
		releaseGate:          make(chan struct{}, 1),
		teardownTurn:         make(chan struct{}, 1),
		done:                 make(chan struct{}),
	}
}

// checkPrerequisites reports the reason Available() would give right now
// were the pipeline never even attempted, or "" if every fixed and
// configured element is present and the sink is constructible.
func (e *Engine) checkPrerequisites() string {
	var missing []string
	for _, name := range requiredElementFactories {
		if gst.ElementFactoryFind(name) == nil {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Sprintf("required GStreamer elements not in registry: %s", strings.Join(missing, ", "))
	}
	probe := gst.ElementFactoryMake(e.cfg.SinkFactory, "")
	if probe == nil {
		return fmt.Sprintf("configured sink %q could not be constructed from the GStreamer registry", e.cfg.SinkFactory)
	}
	return ""
}

// Available reports whether this Engine can actually play anything.
// false is only ever backed by a specific reason recorded at
// construction or set by the bus watcher on a pipeline-level failure —
// never a bare false with no explanation, and never true because cfg
// merely claims a device exists.
func (e *Engine) Available() (bool, string) {
	if !e.availOK {
		return false, e.availReason
	}
	e.brokenMu.Lock()
	reason := e.brokenReason
	e.brokenMu.Unlock()
	if reason != "" {
		return false, reason
	}
	return true, ""
}

// closedReason is [Engine.Close]'s standing unavailability reason. A
// closed engine holds no device and must never report itself playable.
const closedReason = "engine was closed and released its output device"

// errCloseIncomplete marks a Close whose teardown did not fully finish
// within its bound: a branch teardown deferred to an abandoned state
// change (whether during this Close's own fan-out, or earlier via a
// Release Close never got to run itself), or the final pipeline
// transition to NULL itself timed out. A caller sees Available()==false
// and every further call refused either way, but this distinguishes
// "torn down cleanly, the device is free" from "teardown abandoned,
// elements or the device itself may still be live", the fact a caller
// rebuilding a replacement engine against the same device needs before
// assuming the device was actually released; internal/agent's rebuild
// names it as the cause when the next build fails. Not wrapped in
// [pkgaudio.ErrEnginePipelineCrash]: Close itself, and the branch or
// pipeline-NULL timeout that produced this, are not the shared pipeline
// reporting its own bus-level failure, the class brokenErr reports, so
// this classifies as [pkgaudio.FaultOther] instead of overloading a
// class that means something more specific elsewhere in this same file.
var errCloseIncomplete = ErrCloseIncomplete

// Close tears every branch down, stops the bus watcher, and returns the
// output pipeline to NULL so the device it held is released. Required
// before building a replacement Engine against the same device, since
// the outgoing pipeline keeps the device open until it does. Idempotent:
// a second call observes the same closeErr the first one computed,
// rather than re-running teardown or reporting a different outcome.
func (e *Engine) Close() error {
	e.closeOnce.Do(func() {
		// markBroken's first-write-wins guard is what makes this
		// deterministic: recording closedReason before any teardown step
		// runs guarantees it beats any bus error that step goes on to
		// cause (an unindexed branch mid-teardown, the shared topology
		// during SetState(NULL)), rather than racing watchBus for it.
		e.markBroken(closedReason)
		close(e.done)
		e.mu.Lock()
		branches := make([]*branch, 0, len(e.handles)+len(e.inFlightReplacements)+len(e.retiringBranches))
		for h, b := range e.handles {
			branches = append(branches, b)
			delete(e.handles, h)
		}
		// Neither set is reachable through handles; their own goroutines
		// own removing entries, so this only reads them. teardown is
		// idempotent, so racing one of those goroutines is harmless.
		for b := range e.inFlightReplacements {
			branches = append(branches, b)
		}
		for b := range e.retiringBranches {
			branches = append(branches, b)
		}
		e.mu.Unlock()
		var wg sync.WaitGroup
		for _, b := range branches {
			wg.Add(1)
			go func(b *branch) {
				defer wg.Done()
				_ = bestEffortTeardown(b)
			}(b)
		}
		wg.Wait()

		// Signal first, then flush the pipeline to NULL: a feeder blocked
		// inside PushBuffer under backpressure only returns once the
		// pipeline stops accepting data.
		if e.ltc != nil {
			close(e.ltc.stopFeed)
		}
		// This still attempts the pipeline's own transition to NULL even
		// when a branch teardown already deferred: skipping it answers
		// the only question a caller like closeReplacedEngine asks,
		// whether the device is free, with a permanent no, converting a
		// branch-scoped element leak into a device-scoped one recoverable
		// only by restarting the process. Setting the bin to NULL does
		// recurse into any still-abandoned child element a deferred
		// branch left attached, which is the same concurrent SetState
		// the branch-level guard exists to avoid causing itself, but this
		// call is bounded by ctx, so the worst case is one bounded wait
		// before reporting incomplete, not an unbounded hang.
		if e.pipeline != nil {
			e.reattachRemainingBranches()
			ctx, cancel := context.WithTimeout(context.Background(), teardownTimeout)
			err := boundedCall(ctx, func() error {
				if e.pipeline.SetState(gst.StateNull) == gst.StateChangeFailure {
					return errors.New("output pipeline refused to reach NULL")
				}
				return nil
			})
			cancel()
			if err != nil {
				slog.Warn("gstengine: output pipeline did not reach NULL within the shutdown timeout", "error", err)
				e.anyTeardownIncomplete.Store(true)
			} else {
				// See pipelineStateAtClose's doc comment: read before
				// the reference is dropped, not after. Set to nil once
				// released, not left dangling, so any caller that still
				// checks "if e.pipeline != nil" (as this same block
				// does) sees a released pipeline as absent rather than
				// touching a freed object.
				e.pipelineStateAtClose, _, _ = e.pipeline.GetState(0)
				// Unref and nil under one hold of e.mu: watchBus reads
				// e.pipeline under the same lock, and must never see a
				// reference this function has already released.
				e.mu.Lock()
				if obj, ok := e.pipeline.(gobject.Object); ok {
					gobject.UnsafeObjectUnref(obj)
				}
				e.pipeline = nil
				e.mu.Unlock()
			}
		}
		if e.ltc != nil {
			if e.ltc.feedStarted.Load() {
				select {
				case <-e.ltc.feedDone:
				case <-time.After(ltcFeederShutdownTimeout):
					slog.Warn("gstengine: LTC feeder did not exit within the shutdown timeout")
				}
			}
			e.ltc.closeEncoder()
		}
		if e.cfg.Clock != nil {
			if err := e.cfg.Clock.Close(); err != nil {
				slog.Warn("gstengine: failed to close the pipeline clock's PHC device", "error", err)
			}
		}

		if e.anyTeardownIncomplete.Load() {
			e.closeErr = errCloseIncomplete
		}
	})
	return e.closeErr
}

// reattachRemainingBranches lets the pipeline's own NULL transition reach
// every branch a teardown detached but never removed. elementIndex also
// holds branches still being built, whose elements must not be read here.
func (e *Engine) reattachRemainingBranches() {
	e.mu.Lock()
	remaining := make(map[*branch]struct{})
	for _, b := range e.elementIndex {
		if b.detached.Load() {
			remaining[b] = struct{}{}
		}
	}
	e.mu.Unlock()
	for b := range remaining {
		b.setElementsLocked(false)
	}
}

// markTeardownDeferred latches anyTeardownIncomplete; see its doc
// comment for why this must be engine-scoped rather than derived only
// from Close's own fan-out.
func (e *Engine) markTeardownDeferred() {
	e.anyTeardownIncomplete.Store(true)
}

func (e *Engine) markBroken(reason string) {
	e.brokenMu.Lock()
	if e.brokenReason == "" {
		e.brokenReason = reason
	}
	e.brokenMu.Unlock()
}

// breakOnBusError records an output error as the standing reason. It may
// replace mixerEndedReason, since a mixer also ends when the output after
// it fails and the two race, but never any other reason.
func (e *Engine) breakOnBusError(source, text string, gerr error) {
	slog.Error("gstengine: output pipeline error", "source", source, "error", warningText(text, gerr))
	e.brokenMu.Lock()
	if e.brokenReason == "" || e.brokenReason == mixerEndedReason {
		e.brokenReason = fmt.Sprintf("output pipeline error: %s", text)
	}
	e.brokenMu.Unlock()
}

// buildPipeline assembles the fixed topology: one audiomixer per program
// channel, an interleave stage with one sink pad requested per output
// channel in ascending 1-based order (request order is what places
// content on a given output channel index — see the phase 1 spike),
// silence on every channel cfg.ProgramChannels does not claim, and the
// configured sink. Channels left silent are deliberately the only shape
// of the LTC seam this package provides.
func (e *Engine) buildPipeline() error {
	pipelineElem := gst.ElementFactoryMake("pipeline", "")
	pipeline, ok := pipelineElem.(gst.Pipeline)
	if !ok {
		return errors.New("could not create a gst.Pipeline")
	}
	bin, ok := pipeline.(gst.Bin)
	if !ok {
		return errors.New("pipeline does not implement gst.Bin")
	}

	interleave := gst.ElementFactoryMake("interleave", "interleave")
	if interleave == nil {
		return errors.New("could not create interleave")
	}

	sink, err := newSinkFactoryElement(e.cfg)
	if err != nil {
		return err
	}
	// qos on: a GstBaseSink-derived sink otherwise never posts a QOS bus
	// message for a buffer it drops or skips to keep pace with the
	// clock, so GlitchCounts.QosEvents would read zero forever
	// regardless of what the pipeline actually does. Only a bin (a
	// test-only sink shape -- see sinkformat_real_integration_test.go)
	// lacks this GstBaseSink property directly; every real named sink
	// factory has it.
	if _, isBin := sink.(gst.Bin); !isBin {
		sink.SetObjectProperty("qos", true)
	}
	// positionBits is one GstAudioChannelPosition bitmask per output
	// channel (see [channelPositionBits]), or nil when the sink itself
	// does not require a positioned layout at e.cfg.ChannelCount --
	// discovered by querying sink's own accepted caps (see
	// [probeSinkChannelPositions]) rather than assumed from the channel
	// count alone. channel-positions-from-input is true only when
	// positionBits is set: each channel's own capsfilter below then
	// carries an explicit single-bit channel-mask, and interleave adopts
	// it verbatim rather than emitting the unpositioned mask a positioned
	// sink (e.g. a raw hw: ALSA route) refuses.
	positionBits := probeSinkChannelPositions(sink, e.cfg.ChannelCount, e.cfg.SampleRate)
	interleave.SetObjectProperty("channel-positions-from-input", len(positionBits) > 0)
	if !bin.Add(interleave) {
		return errors.New("could not add interleave to pipeline")
	}
	if !bin.Add(sink) {
		return errors.New("could not add sink to pipeline")
	}
	if err := linkInterleaveToSink(bin, interleave, sink, e.cfg.ChannelCount, positionBits); err != nil {
		return err
	}
	dropLeakedQosEvents(interleave)

	programSet := make(map[int]int, len(e.cfg.ProgramChannels)) // channel index -> position in ProgramChannels
	for pos, ch := range e.cfg.ProgramChannels {
		programSet[ch] = pos
	}

	channelMixers := make([]gst.Element, len(e.cfg.ProgramChannels))
	for ch := 1; ch <= e.cfg.ChannelCount; ch++ {
		sinkPad := interleave.RequestPadSimple("sink_%u")
		if sinkPad == nil {
			return fmt.Errorf("interleave refused a sink pad request for channel %d", ch)
		}
		var maskBit uint64
		if len(positionBits) > 0 {
			maskBit = positionBits[ch-1]
		}
		if pos, isProgram := programSet[ch]; isProgram {
			// force-live: with ignore-inactive-pads alone, a mixer whose first
			// deadline passes before the keep-alive delivers skips every pad
			// and ends its stream for good. force-live is construct-only.
			mixer := gst.ElementFactoryMakeWithProperties("audiomixer", map[string]any{
				"name":                 fmt.Sprintf("mixer-ch%d", ch),
				"ignore-inactive-pads": true,
				"force-live":           true,
			})
			if mixer == nil {
				return fmt.Errorf("could not create audiomixer for channel %d", ch)
			}
			e.breakOnMixerEOS(mixer)
			if !bin.Add(mixer) {
				return fmt.Errorf("could not add audiomixer for channel %d", ch)
			}
			// Every sink pad interleave collects from must negotiate the
			// same sample format, or its cross-pad width bookkeeping
			// breaks; left unconstrained, this mixer path and the LTC or
			// silence chains on other channels can each independently
			// negotiate a different one. Pinning it here removes the race.
			mixerCaps := gst.ElementFactoryMake("capsfilter", fmt.Sprintf("mixer-caps-ch%d", ch))
			if mixerCaps == nil {
				return fmt.Errorf("could not create mixer output capsfilter for channel %d", ch)
			}
			mixerCaps.SetObjectProperty("caps", gst.CapsFromString(channelCapsString(e.cfg.SampleRate, maskBit)))
			if !bin.Add(mixerCaps) {
				return fmt.Errorf("could not add mixer output capsfilter for channel %d", ch)
			}
			if !mixer.Link(mixerCaps) {
				return fmt.Errorf("could not link channel %d mixer to its output capsfilter", ch)
			}
			if mixerCaps.GetStaticPad("src").Link(sinkPad) != gst.PadLinkOK {
				return fmt.Errorf("could not link channel %d mixer to interleave", ch)
			}
			if err := addMixerKeepAlive(bin, mixer, ch, e.cfg.SampleRate); err != nil {
				return err
			}
			channelMixers[pos] = mixer
			continue
		}

		if ch == e.cfg.LTCChannel {
			ltc, err := newLTCChannel(bin, e.cfg.SampleRate, maskBit)
			if err != nil {
				return fmt.Errorf("could not build LTC chain for channel %d: %w", ch, err)
			}
			if ltc.queue.GetStaticPad("src").Link(sinkPad) != gst.PadLinkOK {
				return fmt.Errorf("could not link LTC chain to interleave for channel %d", ch)
			}
			e.ltc = ltc
			continue
		}

		silenceSrc := gst.ElementFactoryMake("audiotestsrc", fmt.Sprintf("silence-ch%d", ch))
		if silenceSrc == nil {
			return fmt.Errorf("could not create silence source for channel %d", ch)
		}
		silenceSrc.SetObjectProperty("is-live", true)
		silenceSrc.SetObjectProperty("wave", int32(4)) // GST_AUDIO_TEST_SRC_WAVE_SILENCE
		conv := gst.ElementFactoryMake("audioconvert", fmt.Sprintf("silence-conv-ch%d", ch))
		caps := gst.ElementFactoryMake("capsfilter", fmt.Sprintf("silence-caps-ch%d", ch))
		if conv == nil || caps == nil {
			return fmt.Errorf("could not create silence chain for channel %d", ch)
		}
		caps.SetObjectProperty("caps", gst.CapsFromString(channelCapsString(e.cfg.SampleRate, maskBit)))
		for _, el := range []gst.Element{silenceSrc, conv, caps} {
			if !bin.Add(el) {
				return fmt.Errorf("could not add silence element to pipeline for channel %d", ch)
			}
		}
		if !silenceSrc.Link(conv) || !conv.Link(caps) {
			return fmt.Errorf("could not link silence chain for channel %d", ch)
		}
		if caps.GetStaticPad("src").Link(sinkPad) != gst.PadLinkOK {
			return fmt.Errorf("could not link silence chain to interleave for channel %d", ch)
		}
	}

	e.pipeline = pipeline
	e.channelMixers = channelMixers
	if e.ltc != nil {
		e.ltc.bindPipeline(pipeline)
	}

	// Before the first state change, never after: measurements proved a
	// clock set once a pipeline is already PLAYING
	// does not reach an already-playing sink.
	e.installClock(pipeline)

	if pipeline.SetState(gst.StatePlaying) == gst.StateChangeFailure {
		return fmt.Errorf("output pipeline refused to reach PLAYING: %s", firstBusErrorText(pipeline))
	}
	return nil
}

// firstBusErrorText drains pipeline's own bus for the GStreamer element
// error behind a synchronous SetState(PLAYING) failure. MEASURED on
// node-01: a PipeWire socket permission denial and a channel-count
// mismatch both surfaced as the identical "refused to reach PLAYING",
// sending an hour of investigation at the wrong cause. Returns a stated
// absence rather than fabricating a diagnosis when no message arrives
// within the short window a synchronous failure's own message needs to
// land.
func firstBusErrorText(pipeline gst.Pipeline) string {
	bus := pipeline.GetBus()
	defer releaseBus(bus)
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return "no GStreamer error message arrived on the bus"
		}
		msg := bus.TimedPop(gst.ClockTime(remaining))
		if msg == nil {
			return "no GStreamer error message arrived on the bus"
		}
		msgType := msg.Type()
		var text string
		if msgType == gst.MessageError {
			text, _ = msg.ParseError()
		}
		gst.UnsafeMessageUnref(msg)
		if msgType == gst.MessageError {
			return text
		}
	}
}

// clockSourcePHC, clockSourceRealtime and clockSourceDefault are
// [Engine.ClockSource]'s own closed vocabulary
// (docs/build/IDENTIFIER-REGISTER.md's node.audio.engine.clock_source
// reservation). clockSourcePHC and clockSourceRealtime are aliases of
// [ClockKindPHC] and [ClockKindRealtime]: the reported source is always
// exactly the kind of clock actually installed.
const (
	clockSourcePHC      = ClockKindPHC
	clockSourceRealtime = ClockKindRealtime
	clockSourceDefault  = "default"
)

// phcClockName is the [gstaudio.NewAudioClock] instance name this
// package's pipeline clock reports under GStreamer's own debug logging;
// it has no other meaning.
const phcClockName = "showmesh-phc-clock"

// clockStatus is [Engine.clockStatus]'s payload: backend is always one
// of [clockSourcePHC] or [clockSourceDefault]; reason is empty exactly
// when backend is [clockSourcePHC], or when it is [clockSourceDefault]
// because no PHC clock was configured for this node at all.
type clockStatus struct {
	backend string
	reason  string
}

// installClock configures pipeline's own running clock from cfg.Clock,
// or leaves it on GStreamer's default (system) clock, recording which
// one it chose, and why, in e.clockStatus for [Engine.ClockSource].
// Called from buildPipeline before the pipeline's first state change;
// see that call site's own comment for why this ordering is load-bearing.
//
// cfg.Clock is read exactly once here, to confirm it is genuinely
// readable before handing GStreamer a clock that might not be: a PHC
// device that fails this first read is not fatal (RES-019 section 7.2:
// "the provider must report that failure honestly rather than silently
// falling back to anything else"; the engine reports it and falls back
// to the default clock, matching a node with no clock configuration).
func (e *Engine) installClock(pipeline gst.Pipeline) {
	if e.cfg.Clock == nil {
		e.clockStatus.Store(&clockStatus{backend: clockSourceDefault, reason: e.cfg.ClockUnavailableReason})
		return
	}
	now, err := e.cfg.Clock.Now()
	if err != nil {
		e.clockStatus.Store(&clockStatus{backend: clockSourceDefault, reason: fmt.Sprintf("configured pipeline clock is unreadable: %v", err)})
		slog.Warn("gstengine: configured pipeline clock is unreadable; the output pipeline runs on the default clock instead", "error", err)
		return
	}
	e.clockLastNanos.Store(now.UnixNano())
	pipeline.UseClock(gstaudio.NewAudioClock(phcClockName, e.phcClockGetTime))
	e.clockStatus.Store(&clockStatus{backend: e.cfg.clockKind()})
}

// phcClockGetTime is this pipeline's [gstaudio.AudioClockGetTimeFunc]:
// called from GStreamer's own scheduling, so it must be cheap and must
// never block. cfg.Clock is already open (kept for the engine's whole
// life, see cfg.Clock's own doc comment), so the only cost per call is
// the clock_gettime syscall itself, no open/close pair. A transient read
// failure returns the last known-good reading (clockLastNanos) instead
// of blocking or erroring out of a callback with no error return.
func (e *Engine) phcClockGetTime(gst.Clock) gst.ClockTime {
	t, err := e.cfg.Clock.Now()
	if err != nil {
		e.clockStatus.Store(&clockStatus{backend: clockSourceDefault, reason: fmt.Sprintf("configured pipeline clock became unreadable: %v", err)})
		return gst.ClockTime(e.clockLastNanos.Load())
	}
	nanos := t.UnixNano()
	e.clockLastNanos.Store(nanos)
	// A prior call may have reported clockSourceDefault after a transient
	// read failure; this read succeeded, so the pipeline is in fact still
	// running on the installed clock (UseClock is never undone) and the
	// report must say so again rather than staying pinned to the one
	// failure forever.
	if status := e.clockStatus.Load(); status == nil || status.backend != e.cfg.clockKind() {
		e.clockStatus.Store(&clockStatus{backend: e.cfg.clockKind()})
	}
	return gst.ClockTime(nanos)
}

// SinkBackend reports the GStreamer element factory name this engine's
// output pipeline was built (or attempted) against:
// docs/build/IDENTIFIER-REGISTER.md's node.audio.engine.sink_backend
// reservation. Empty for an [NewUnavailable] engine, which was never
// handed a cfg at all.
func (e *Engine) SinkBackend() string {
	return e.cfg.SinkFactory
}

// SinkTarget reports the PipeWire node name this engine's pipewiresink
// was configured to target: docs/build/IDENTIFIER-REGISTER.md's
// node.audio.engine.sink_target reservation. Empty when SinkBackend is
// not "pipewiresink", when no target-object property was set (the
// binding named none, so pipewiresink plays to PipeWire's own default
// sink), or for an [NewUnavailable] engine.
//
// This reports what the pipeline was CONFIGURED to target, not confirmed
// evidence that PipeWire actually resolved and linked to a node by that
// name: pipewiresink accepts an unrecognized target-object value without
// raising a GStreamer bus error, so an invalid name is not distinguishable
// from a valid one by anything this engine observes. See this field's own
// IDENTIFIER-REGISTER.md entry.
func (e *Engine) SinkTarget() string {
	v, _ := e.cfg.SinkProperties["target-object"].(string)
	return v
}

// ClockSource reports which clock this engine's pipeline actually runs
// on: [clockSourcePHC], [clockSourceRealtime], or [clockSourceDefault]
// once buildPipeline has run, or "" for an [NewUnavailable] engine that
// never attempted a pipeline at all. reason is non-empty whenever source
// is [clockSourceDefault] because a configured clock could not be used;
// empty when nothing was configured, or when a clock was successfully
// installed.
func (e *Engine) ClockSource() (source, reason string) {
	status := e.clockStatus.Load()
	if status == nil {
		return "", ""
	}
	return status.backend, status.reason
}

// buildSettleWindow is how long [New] watches the freshly started
// pipeline's own bus before reporting a successful build. A device that refuses the
// negotiated layout accepts the state change and then fails from its
// streaming thread instead, so SetState(PLAYING) succeeding is not
// evidence the route opened -- MEASURED against a sink demanding a
// channel layout the pipeline cannot produce, the error lands roughly
// 30ms after the transition returns. Without this window an engine
// reports available=true and goes unavailable within the same second,
// which reads as a working rebuild that later broke rather than as the
// failed rebuild it is.
const buildSettleWindow = 300 * time.Millisecond

// awaitSustainedPlaying reports the first error a freshly started
// pipeline puts on its own bus within [buildSettleWindow], or nil if it
// is still running at the end of it. Messages consumed here never reach
// [Engine.watchBus], which only starts once this returns nil.
func (e *Engine) awaitSustainedPlaying() error {
	bus := e.pipeline.GetBus()
	defer releaseBus(bus)
	deadline := time.Now().Add(buildSettleWindow)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		msg := bus.TimedPop(gst.ClockTime(remaining))
		if msg == nil {
			return nil
		}
		msgType := msg.Type()
		var text string
		if msgType == gst.MessageError {
			text, _ = msg.ParseError()
		}
		gst.UnsafeMessageUnref(msg)
		if msgType == gst.MessageError {
			return fmt.Errorf("output pipeline failed to sustain PLAYING: %s", text)
		}
	}
}

// releaseBus drops this package's own reference to a bus returned by
// GetBus. Each GetBus call takes a fresh reference go-gst's own
// finalizer never reclaims in practice, so every caller must release it
// explicitly rather than letting it go out of scope.
func releaseBus(bus gst.Bus) {
	if obj, ok := bus.(gobject.Object); ok {
		gobject.UnsafeObjectUnref(obj)
	}
}

// newSinkFactoryElement constructs the pipeline's terminal sink element
// from cfg.SinkFactory/cfg.SinkProperties. A package var, matching this
// package's own test-injection convention elsewhere in this codebase
// (e.g. probe.go's runProbeProcess), so a test can substitute a
// caps-restricted sink bin that no single registered element factory
// name alone can express -- see sinkformat_real_integration_test.go.
var newSinkFactoryElement = func(cfg Config) (gst.Element, error) {
	sink := gst.ElementFactoryMake(cfg.SinkFactory, "sink")
	if sink == nil {
		return nil, fmt.Errorf("could not create sink %q", cfg.SinkFactory)
	}
	for k, v := range cfg.SinkProperties {
		// A GstStructure property only takes its serialized string form.
		if s, ok := v.(string); ok && k == "stream-properties" {
			gst.UtilSetObjectArg(sink, k, s)
			continue
		}
		sink.SetObjectProperty(k, v)
	}
	return sink, nil
}

// channelCapsString builds the single-channel caps string every chain
// feeding one of interleave's request pads negotiates: the fixed interior
// format and rate, and, when maskBit is nonzero, an explicit
// channel-mask claiming exactly the one [channelPositionBits] position
// assigned to that channel. maskBit is 0 for a sink
// [probeSinkChannelPositions] found no positioned layout for, in which
// case the caps carry no mask and interleave falls back to its own
// unpositioned output.
func channelCapsString(sampleRate int, maskBit uint64) string {
	caps := fmt.Sprintf("audio/x-raw,format=%s,rate=%d,channels=1", interleaveSampleFormat, sampleRate)
	if maskBit != 0 {
		caps += fmt.Sprintf(",channel-mask=(bitmask)0x%x", maskBit)
	}
	return caps
}

// linkInterleaveToSink connects interleave's output to sink through an
// audioconvert/audioresample pair, so the sink negotiates its own format
// and rate rather than being handed the interior pipeline's fixed
// interleaveSampleFormat directly. A discovery probe of the same device
// already runs its throwaway signal through exactly this
// audioconvert!audioresample shape (probe.go's ProbeOutput) before
// reaching alsasink; linking interleave straight to sink instead builds
// a pipeline discovery never actually proved, and a raw hw: route that
// only accepts an integer PCM format (S24_3LE, S32LE, ...) goes
// not-negotiated even though discovery already confirmed it works. At a
// rate the sink already shares, audioresample is a measured passthrough;
// a genuinely different rate is measured to actually resample every
// channel this chain carries, LTC's generated waveform included -- LTC
// is not a special case here, it just rides the same interleave-to-sink
// boundary every other channel does.
//
// channelCount, and positionBits' combined mask when positionBits is
// set, are pinned in a capsfilter placed after the resampler.
// Pinning channelCount alone is not enough once interleave can emit a
// positioned layout: audioconvert refuses to remix one unpositioned
// layout onto another (measured, and still what protects an
// unpositioned channelCount this sink has no fallback for), but given
// two positioned layouts it will build a downmix/remix matrix between
// them rather than refuse -- measured directly: with only channelCount
// pinned, a sink fixed to a positioned mask interleave was NOT assigned
// still negotiates, and each output channel becomes a silent blend of
// several input channels instead of the exact one it was assigned. The
// mask pin turns that into a loud link-time refusal instead, because a
// show channel silently landing on the wrong physical output, or
// several blended together, is worse than this route failing to open.
func linkInterleaveToSink(bin gst.Bin, interleave, sink gst.Element, channelCount int, positionBits []uint64) error {
	convert := gst.ElementFactoryMake("audioconvert", "sink-convert")
	resample := gst.ElementFactoryMake("audioresample", "sink-resample")
	caps := gst.ElementFactoryMake("capsfilter", "sink-caps")
	if convert == nil || resample == nil || caps == nil {
		return errors.New("could not create sink-side format adaptation chain")
	}
	sinkCaps := fmt.Sprintf("audio/x-raw,channels=%d", channelCount)
	if len(positionBits) > 0 {
		var mask uint64
		for _, bit := range positionBits {
			mask |= bit
		}
		sinkCaps += fmt.Sprintf(",channel-mask=(bitmask)0x%x", mask)
	}
	caps.SetObjectProperty("caps", gst.CapsFromString(sinkCaps))
	for _, el := range []gst.Element{convert, resample, caps} {
		if !bin.Add(el) {
			return errors.New("could not add sink format adaptation element to pipeline")
		}
	}
	if !interleave.Link(convert) {
		return errors.New("could not link interleave to sink format converter")
	}
	if !convert.Link(resample) {
		return errors.New("could not link sink format converter to resampler")
	}
	if !resample.Link(caps) {
		return errors.New("could not link sink resampler to channel-count capsfilter")
	}
	if !caps.Link(sink) {
		return errors.New("could not link interleave's format adaptation chain to sink")
	}
	return nil
}

// dropLeakedQosEvents drops each GST_EVENT_QOS on interleave's src pad
// because interleave.c (GStreamer 1.26.2) refuses an upstream QOS event
// without unreffing it; the sink's own bus QOS message is unaffected.
func dropLeakedQosEvents(interleave gst.Element) {
	interleave.GetStaticPad("src").AddProbe(gst.PadProbeTypeEventUpstream,
		func(pad gst.Pad, info *gst.PadProbeInfo) gst.PadProbeReturn {
			ev := info.GetEvent()
			if ev == nil {
				return gst.PadProbeOK
			}
			// Must drop this reference ourselves rather than wait on GC.
			isQos := ev.GetType() == gst.EventQos
			gst.UnsafeEventUnref(ev)
			if isQos {
				return gst.PadProbeDrop
			}
			return gst.PadProbeOK
		})
}

// mixerEndedReason is the standing reason once a mixer has ended its stream.
const mixerEndedReason = "This node's audio output stopped and nothing is playing. Check the audio output, then start the audio again."

// breakOnMixerEOS makes the engine report itself unavailable once mixer
// ends its stream. Its keep-alive never ends, so that is always a fault,
// and only a rebuilt engine plays again.
func (e *Engine) breakOnMixerEOS(mixer gst.Element) {
	mixer.GetStaticPad("src").AddProbe(gst.PadProbeTypeEventDownstream, func(_ gst.Pad, info *gst.PadProbeInfo) gst.PadProbeReturn {
		if ev := info.GetEvent(); ev != nil {
			if ev.GetType() == gst.EventEOS {
				slog.Error("gstengine: an output mixer ended its stream", "mixer", mixer.GetName())
				e.markBroken(mixerEndedReason)
			}
			gst.UnsafeEventUnref(ev)
		}
		return gst.PadProbeOK
	})
}

// newKeepAliveSource constructs one channel's keep-alive source. A package
// var, like [newSinkFactoryElement], so a test can delay its first buffer.
var newKeepAliveSource = func(ch int) gst.Element {
	return gst.ElementFactoryMake("audiotestsrc", fmt.Sprintf("keepalive-ch%d", ch))
}

// addMixerKeepAlive gives mixer one permanently connected silent sink pad,
// so a GstAggregator-based mixer with no branch loaded still produces
// output instead of stalling the whole interleave chain downstream of it.
// ignore-inactive-pads, already set on mixer, is what lets a branch's own
// pad go quiet without stalling this one.
func addMixerKeepAlive(bin gst.Bin, mixer gst.Element, ch int, sampleRate int) error {
	src := newKeepAliveSource(ch)
	conv := gst.ElementFactoryMake("audioconvert", fmt.Sprintf("keepalive-conv-ch%d", ch))
	resample := gst.ElementFactoryMake("audioresample", fmt.Sprintf("keepalive-resample-ch%d", ch))
	caps := gst.ElementFactoryMake("capsfilter", fmt.Sprintf("keepalive-caps-ch%d", ch))
	if src == nil || conv == nil || resample == nil || caps == nil {
		return fmt.Errorf("could not create mixer keep-alive chain for channel %d", ch)
	}
	src.SetObjectProperty("is-live", true)
	src.SetObjectProperty("wave", int32(4)) // GST_AUDIO_TEST_SRC_WAVE_SILENCE
	caps.SetObjectProperty("caps", gst.CapsFromString(fmt.Sprintf("audio/x-raw,format=%s,rate=%d,channels=1", interleaveSampleFormat, sampleRate)))
	for _, el := range []gst.Element{src, conv, resample, caps} {
		if !bin.Add(el) {
			return fmt.Errorf("could not add mixer keep-alive element for channel %d", ch)
		}
	}
	if !src.Link(conv) || !conv.Link(resample) || !resample.Link(caps) {
		return fmt.Errorf("could not link mixer keep-alive chain for channel %d", ch)
	}
	pad := mixer.RequestPadSimple("sink_%u")
	if pad == nil {
		return fmt.Errorf("mixer for channel %d refused a keep-alive sink pad", ch)
	}
	if caps.GetStaticPad("src").Link(pad) != gst.PadLinkOK {
		return fmt.Errorf("could not link mixer keep-alive source for channel %d", ch)
	}
	return nil
}

// watchBus watches e.pipeline's bus until Close signals e.done. New
// starts this on its own goroutine as its very last step, so a caller
// that calls Close immediately after New returns can run Close to
// completion, including nilling e.pipeline (see Close's own doc comment
// on that write), before this goroutine ever gets scheduled: reading
// e.pipeline once, under the same e.mu Close's write uses, and checking
// e.done, both before ever touching the pipeline, is what keeps that
// window from reaching a nil (or freed) pipeline.
func (e *Engine) watchBus() {
	select {
	case <-e.done:
		return
	default:
	}
	e.mu.Lock()
	pipeline := e.pipeline
	e.mu.Unlock()
	if pipeline == nil {
		return
	}
	bus := pipeline.GetBus()
	defer releaseBus(bus)
	var lagSampledAt time.Time
	for {
		select {
		case <-e.done:
			return
		default:
		}
		if time.Since(lagSampledAt) >= mixerLagSampleInterval {
			lagSampledAt = time.Now()
			e.sampleMixerLag()
		}
		msg := bus.TimedPop(gst.ClockTime(200 * time.Millisecond))
		if msg == nil {
			continue
		}
		switch msg.Type() {
		case gst.MessageError:
			text, gerr := msg.ParseError()
			if b := e.branchForSource(msg.Source()); b != nil {
				b.reportLoadError(classifyBranchError(text, gerr))
				gst.UnsafeMessageUnref(msg)
				continue
			}
			// An error a torn-down branch posted can still be queued here
			// after its elements left the pipeline. Only a fault in an
			// element still attached to this pipeline breaks the engine;
			// a stop must never break it for the next show.
			if src, obj := msg.Source(), gst.Object(pipeline); src != nil && !src.HasAsAncestor(obj) {
				gst.UnsafeMessageUnref(msg)
				continue
			}
			source := ""
			if src := msg.Source(); src != nil {
				source = src.GetName()
			}
			e.breakOnBusError(source, text, gerr)
		case gst.MessageWarning:
			// Counts unconditionally; classifyWarningDomain and
			// maybeLogWarning explain the split and the log's rate limit.
			text, gerr := msg.ParseWarning()
			switch classifyWarningDomain(gerr) {
			case warningDomainStream:
				e.streamWarningCount.Add(1)
			case warningDomainResource:
				e.resourceWarningCount.Add(1)
			default:
				e.otherWarningCount.Add(1)
			}
			e.maybeLogWarning(msg, text, gerr)
		case gst.MessageQos:
			// A downstream element dropped/skipped a buffer for the clock.
			e.qosCount.Add(1)
		}
		gst.UnsafeMessageUnref(msg)
	}
}

// warningDomainStream, warningDomainResource, and warningDomainOther are
// classifyWarningDomain's result vocabulary.
const (
	warningDomainStream   = "stream"
	warningDomainResource = "resource"
	warningDomainOther    = "other"
)

// classifyWarningDomain buckets a WARNING's GError by domain. Not
// confirmed to identify an ALSA xrun/underrun: alsasink logs a
// recovered xrun via GST_WARNING_OBJECT, a debug call, never a bus
// message, so no domain here is known to correlate with one.
func classifyWarningDomain(gerr error) string {
	ge, ok := gerr.(*glib.GError)
	if !ok {
		return warningDomainOther
	}
	switch ge.Quark() {
	case uint32(gst.StreamErrorQuark()):
		return warningDomainStream
	case uint32(gst.ResourceErrorQuark()):
		return warningDomainResource
	default:
		return warningDomainOther
	}
}

// warningLogInterval bounds watchBus's WARNING log rate; the count is
// never gated by this, only the synchronous log write is.
const warningLogInterval = time.Second

// maybeLogWarning logs msg at most once per warningLogInterval.
func (e *Engine) maybeLogWarning(msg *gst.Message, text string, gerr error) {
	now := time.Now().UnixNano()
	if now-e.lastWarningLogNano < int64(warningLogInterval) {
		return
	}
	e.lastWarningLogNano = now
	source := ""
	if src := msg.Source(); src != nil {
		source = src.GetName()
	}
	slog.Warn("gstengine: output pipeline warning", "source", source, "error", warningText(text, gerr))
}

// warningText prefers gerr's own message when GStreamer supplied one,
// matching [classifyBranchError]'s identical text/gerr precedence for
// MessageError.
func warningText(text string, gerr error) string {
	if gerr != nil {
		return gerr.Error()
	}
	return text
}

// GlitchCounts reports this Engine's cumulative bus-level glitch counts
// since e.startedAt. Always known=true: a real Engine always counts,
// even when the count is genuinely zero -- the distinction
// [agentaudio.GlitchObserver] exists to preserve against a backend (e.g.
// gstengine's own cgo-less stub) that never collects this evidence.
func (e *Engine) GlitchCounts() (agentaudio.GlitchCounts, bool) {
	return agentaudio.GlitchCounts{
		Since:            e.startedAt,
		StreamWarnings:   e.streamWarningCount.Load(),
		ResourceWarnings: e.resourceWarningCount.Load(),
		OtherWarnings:    e.otherWarningCount.Load(),
		QosEvents:        e.qosCount.Load(),
	}, true
}

// PresentedElapsed reports the shared output pipeline's current running
// time: clock time minus base time, where the pipeline clock is the one
// the sink provides (this engine never calls UseClock, so GStreamer's
// default selection takes the sink's own clock for a non-live pipeline).
// That is the presented sample count over the nominal rate, read at the
// output, and it is deliberately NOT any element's position query, which
// a decoder well ahead of the speaker would answer from the wrong end of
// the pipeline.
//
// UNVERIFIED HERE, AND IT BOUNDS WHAT THIS READING IS WORTH: a source
// forcing clock selection before the sink has acquired its ring buffer
// leaves the pipeline running on the system clock rather than the card,
// which a separate lane is measuring and fixing. Until that lands, this
// reports whatever clock the pipeline actually selected, which on such a
// node is the system clock. It is still the output's own running time
// and never the decode frontier; it is not yet confirmed to be the
// card's.
//
// Reported unknown before the pipeline first reaches PLAYING, when it has
// no running time at all, rather than as a zero that would read as "the
// output has presented nothing".
func (e *Engine) PresentedElapsed(_ context.Context) (time.Duration, bool, string) {
	if ok, reason := e.Available(); !ok {
		return 0, false, reason
	}
	rt := e.pipeline.GetCurrentRunningTime()
	if rt == gst.ClockTimeNone {
		return 0, false, "this node's output pipeline has no running time yet; it has not reached PLAYING"
	}
	return time.Duration(rt), true, ""
}

// branchForSource walks msg's originating object up through its parents,
// returning the branch it belongs to, or nil when the error is not
// attributable to any live branch (a fault in the shared output topology
// itself, e.g. the sink or a channel mixer).
// e.mu is taken only around each individual map read, never across
// obj.GetParent() — a cgo call that can walk arbitrary depth into
// decodebin's internal decoder chain — so a slow or deep walk never
// blocks every other handle-addressed engine call behind it.
func (e *Engine) branchForSource(src gst.Object) *branch {
	for obj := src; obj != nil; obj = obj.GetParent() {
		name := obj.GetName()
		e.mu.Lock()
		b, ok := e.elementIndex[name]
		e.mu.Unlock()
		if ok {
			return b
		}
	}
	return nil
}

// indexBranch registers every one of b's own element names so a bus
// error naming any of them, or any of their internal children, attributes
// back to b — see elementIndex's doc comment for why this happens before
// b is loaded.
func (e *Engine) indexBranch(b *branch) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, name := range b.elementNames {
		e.elementIndex[name] = b
	}
}

func (e *Engine) unindexBranch(b *branch) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, name := range b.elementNames {
		delete(e.elementIndex, name)
	}
}

// inFlightReplacement is one swap replacement's entry in
// inFlightReplacements: handle is what its swap is replacing, so
// [Engine.ReleaseAll] can honor its own except list against a swap still
// in flight. handoff, set only by ReleaseAll itself, under e.mu, is
// where [Engine.commitSwap] deposits the branch when it discovers that
// exact ReleaseAll already overtook its swap, instead of tearing the
// branch down itself: see ReleaseAll's own doc comment for why one
// goroutine must own every teardown this sweep causes.
type inFlightReplacement struct {
	handle  agentaudio.EngineHandle
	handoff chan *branch
}

// trackReplacement and untrackReplacement add and remove b from
// inFlightReplacements; see that field's doc comment for why Close and
// [Engine.ReleaseAll] both need this set. commitSwap also removes its
// own entry directly, under the same lock as the decision that makes it,
// so untrackReplacement's own removal here is a harmless no-op by the
// time it runs in the common case; it stays the one path that always
// runs, so a swap that returns early (a build or prepare failure, never
// reaching commitSwap at all) still cleans up its own entry.
func (e *Engine) trackReplacement(b *branch, handle agentaudio.EngineHandle) {
	e.mu.Lock()
	e.inFlightReplacements[b] = &inFlightReplacement{handle: handle}
	e.mu.Unlock()
}

func (e *Engine) untrackReplacement(b *branch) {
	e.mu.Lock()
	entry := e.inFlightReplacements[b]
	delete(e.inFlightReplacements, b)
	e.mu.Unlock()
	// A claimed swap must answer its claim on every exit path, commit or
	// not: a nil answer tells the waiting stop there is no replacement to
	// take over, rather than leaving it waiting out its whole budget.
	if entry != nil && entry.handoff != nil {
		entry.handoff <- nil
	}
}

// classifyBranchError maps a branch-scoped GStreamer error onto this
// package's fault sentinels. A media_disappeared classification never
// reaches here: Load stats the resolved path before touching GStreamer
// at all, so every error a branch's own elements can still produce is a
// decode-class failure — the file existed but could not be prepared.
func classifyBranchError(text string, gerr error) error {
	msg := text
	if gerr != nil {
		msg = gerr.Error()
	}
	return fmt.Errorf("%w: %s", pkgaudio.ErrEngineDecodeFailure, msg)
}

// boundedCall runs fn on its own goroutine and returns its error, or
// ctx.Err() if ctx is done first. A blocking C call that ctx gives up on
// keeps running in the abandoned goroutine — cgo has no mechanism to
// interrupt it — so this bounds the caller, not the underlying call.
//
// The done case re-checks ctx.Err() before trusting fn's result: select
// picks uniformly at random among ready cases, so an already-expired (or
// very tight) ctx racing a fast fn can make the done case win even though
// ctx.Done() is also ready, reporting a bounded success that discarded its
// own deadline. Re-checking after receiving keeps that outcome
// deterministic without skipping fn: every caller here already treats a
// ctx error as the safe branch (Close leaves the pipeline reference alone
// rather than touch it while its abandoned goroutine might still be
// racing it; seekTo leaves segmentStart unmoved and marks the branch's
// anchor unknown), so preferring ctx.Err() on a tie reports a condition
// those callers were already written to handle, not a new one.
func boundedCall(ctx context.Context, fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
