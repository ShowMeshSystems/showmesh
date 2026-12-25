//go:build !cgo

package gstengine

import (
	"context"
	"fmt"
	"time"

	agentaudio "github.com/showmeshsystems/showmesh/internal/agent/audio"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// unavailableReason is truthful about this build, never a fake or a test
// double: this binary was compiled with CGO_ENABLED=0, so go-gst's cgo
// bindings are not linked in and no GStreamer backend exists here at all.
const unavailableReason = "built without cgo: no GStreamer backend is linked into this binary"

// Engine is a same-shaped, non-functional stand-in for the cgo-built
// Engine, present so this package always compiles under
// CGO_ENABLED=0 (the coordinator's static, distroless build). Every call
// fails with the same reason [Engine.Available] reports.
type Engine struct{}

// New validates cfg and returns an [Engine] whose [Engine.Available]
// always reports false with [unavailableReason] — this build has no
// GStreamer backend regardless of cfg.
func New(cfg Config) (*Engine, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	// This build never uses cfg.Clock (no pipeline is ever built to set
	// it on), so it is released immediately rather than left open for
	// this Engine's unused lifetime.
	if cfg.Clock != nil {
		_ = cfg.Clock.Close()
	}
	return &Engine{}, nil
}

// NewUnavailable matches the cgo build's own constructor for an Engine
// that was never built. This build has no GStreamer backend at all, so
// reason is recorded and every call still fails with
// [unavailableReason], the truthful fact about this binary.
func NewUnavailable(string) *Engine {
	return &Engine{}
}

func (e *Engine) unavailable() error {
	return fmt.Errorf("gstengine: %s", unavailableReason)
}

func (e *Engine) Load(context.Context, agentaudio.EngineHandle, pkgaudio.MediaRef, time.Duration) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Start(context.Context, agentaudio.EngineHandle, time.Duration) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Pause(context.Context, agentaudio.EngineHandle) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Resume(context.Context, agentaudio.EngineHandle) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Seek(context.Context, agentaudio.EngineHandle, time.Duration) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Stop(context.Context, agentaudio.EngineHandle) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) SetGain(context.Context, agentaudio.EngineHandle, pkgaudio.Gain) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Fade(context.Context, agentaudio.EngineHandle, pkgaudio.Fade) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

func (e *Engine) Release(context.Context, agentaudio.EngineHandle) error {
	return e.unavailable()
}

func (e *Engine) Observe(context.Context, agentaudio.EngineHandle) (agentaudio.EngineObservation, error) {
	return agentaudio.EngineObservation{}, e.unavailable()
}

// LiveHandles always fails: this build has no GStreamer backend and so
// holds no handles at all.
func (e *Engine) LiveHandles(context.Context) ([]agentaudio.EngineHandle, error) {
	return nil, e.unavailable()
}

// Mute always fails: this build has no GStreamer backend and so holds no
// handles to mute.
func (e *Engine) Mute(context.Context, agentaudio.EngineHandle) error {
	return e.unavailable()
}

// ReleaseAll always fails: this build has no GStreamer backend and so
// holds no branches to release.
func (e *Engine) ReleaseAll(context.Context, ...agentaudio.EngineHandle) ([]agentaudio.EngineHandle, error) {
	return nil, e.unavailable()
}

// Close is a no-op: this build holds no pipeline and no device.
func (e *Engine) Close() error { return nil }

// Available always reports false: this build has no GStreamer backend.
func (e *Engine) Available() (bool, string) {
	return false, unavailableReason
}

var _ agentaudio.Engine = (*Engine)(nil)
var _ agentaudio.LTCGenerator = (*Engine)(nil)
var _ agentaudio.GlitchObserver = (*Engine)(nil)

// StartLTC always fails: this build has no GStreamer backend.
func (e *Engine) StartLTC(context.Context, agentaudio.LTCSpec) (agentaudio.LTCObservation, error) {
	obs := agentaudio.LTCObservation{State: agentaudio.LTCUnsupported, Reason: unavailableReason, ObservedAt: time.Now()}
	return obs, e.unavailable()
}

// StopLTC always fails: this build has no GStreamer backend.
func (e *Engine) StopLTC(context.Context) (agentaudio.LTCObservation, error) {
	obs := agentaudio.LTCObservation{State: agentaudio.LTCUnsupported, Reason: unavailableReason, ObservedAt: time.Now()}
	return obs, e.unavailable()
}

// ObserveLTC always reports unsupported: this build has no GStreamer
// backend.
func (e *Engine) ObserveLTC(context.Context) agentaudio.LTCObservation {
	return agentaudio.LTCObservation{State: agentaudio.LTCUnsupported, Reason: unavailableReason, ObservedAt: time.Now()}
}

// GlitchCounts always reports "not collected": this build has no
// GStreamer bus to observe warning or QoS messages from.
// PresentedElapsed reports not collected: this build links no GStreamer
// backend, so there is no output pipeline and no sink clock to read.
func (e *Engine) PresentedElapsed(_ context.Context) (time.Duration, bool, string) {
	return 0, false, unavailableReason
}

func (e *Engine) GlitchCounts() (agentaudio.GlitchCounts, bool) {
	return agentaudio.GlitchCounts{}, false
}

// SinkBackend always reports "": this build never built a pipeline
// against any sink factory.
func (e *Engine) SinkBackend() string { return "" }

// SinkTarget always reports "": this build never built a pipeline
// against any sink factory, so no target-object was ever set.
func (e *Engine) SinkTarget() string { return "" }

// ClockSource always reports "", "": this build never attempted a
// pipeline clock at all.
func (e *Engine) ClockSource() (source, reason string) { return "", "" }

var _ agentaudio.AlignmentObserver = (*Engine)(nil)

// Alignment reports not known: this build has no GStreamer backend, so
// there is no pipeline, no branch, and no LTC generator to sample.
func (e *Engine) Alignment(context.Context, agentaudio.EngineHandle) (agentaudio.AlignmentSample, bool, string) {
	return agentaudio.AlignmentSample{}, false, unavailableReason
}
