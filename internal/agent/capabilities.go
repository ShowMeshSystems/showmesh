package agent

import (
	"context"
	"slices"
	"sync"

	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
	"github.com/showmeshsystems/showmesh/pkg/capability"
)

// candidateShowPixelFormats are the show.surface pixelFormat values probed. Only "rgb" is listed because
// [pipeline.GstVideoFormatForPixelFormat] maps nothing else, so render.surface.apply refuses the rest
// even where GStreamer itself negotiates them.
var candidateShowPixelFormats = []string{"rgb"}

// capabilityDetector is [detectCapabilities], overridable by tests (a
// package-level var, matching this codebase's assetHTTPClient/
// ProcessStarter injection convention) so advertise_test.go can prove
// publishHello's wiring without shelling out to a real gst-launch-1.0 —
// this seam's own detection is proven separately, and for real, by
// capabilities_test.go and the agent run captured in this seam's report.
var capabilityDetector = detectCapabilities

// detectCapabilities probes real GStreamer and NDI state on every connect, so a later-installed runtime
// needs no restart; element existence is not evidence (see [pipeline.ProbeNDISend]). A probe past ctx's
// deadline detects nothing. It runs apart from the hello publish, which it must never delay.
func detectCapabilities(ctx context.Context) capability.Set {
	set := capability.Set{}
	if c, ok := detectClockPTPCapability(); ok {
		set = append(set, c)
	}

	if _, ok, _ := pipeline.ResolveGstLaunch(); !ok {
		// No gst-launch-1.0 at all: every probe below shells out to it, so
		// there is nothing left to evidence.
		return set
	}

	set = append(set, capability.Capability{ID: "process.supervise", Version: 1})

	if formats := detectRenderSurfaceFormats(ctx); len(formats) > 0 {
		set = append(set, capability.Capability{
			ID:         "render.surface",
			Version:    1,
			Attributes: map[string]any{"pixelFormats": formats},
		})
	}

	if probe := pipeline.ProbeNDISend(ctx, nil); probe.Available {
		set = append(set, capability.Capability{ID: "transport.ndi.send", Version: 1})
	}
	// transport.ndi.send is never advertised on a failed probe — support
	// for one transport is never evidence for another (ADR-026 decision 4),
	// and an absent capability is this project's existing vocabulary for
	// "not usable," not a value this function invents a reason string for.

	set = append(set, detectAudioCapabilities(ctx)...)

	return set
}

// hasLTCOutput reports whether this node's audio settings give it a timecode channel.
func hasLTCOutput() bool {
	node, ok := audioConfiguredNode()
	return ok && node.LTCChannel > 0
}

// withSoftwareCapabilities adds what this agent build supports without
// probing: test timecode only on a node with a timecode channel to play it.
func withSoftwareCapabilities(caps capability.Set) capability.Set {
	caps = slices.Clone(caps)
	ids := []capability.ID{capability.CueTestTriggers}
	if hasLTCOutput() {
		ids = append(ids, capability.AudioLTCTest)
	}
	for _, id := range ids {
		if _, ok := caps.Lookup(id); !ok {
			caps = append(caps, capability.Capability{ID: id, Version: 1})
		}
	}
	return caps
}

// detectRenderSurfaceFormats returns the candidates that reach PLAYING in the exact pipeline
// render.surface.apply builds. A caps-string probe is not evidence: on GStreamer 1.24 it succeeds
// where that pipeline's rawvideoparse is rejected.
func detectRenderSurfaceFormats(ctx context.Context) []string {
	fdsrcIsLive := pipeline.FdsrcSupportsIsLive(nil)
	var ok []string
	for _, showFormat := range candidateShowPixelFormats {
		if pipeline.ProbeFSEQSourceFormat(ctx, nil, showFormat, fdsrcIsLive).Available {
			ok = append(ok, showFormat)
		}
	}
	return ok
}

// detectedCapabilityCache holds the last detection result so a reconnect's hello need not wait.
// have == false means detection never completed, which is not the same as finding nothing.
var detectedCapabilityCache = &capabilityCache{}

type capabilityCache struct {
	mu   sync.Mutex
	set  capability.Set
	have bool
}

// snapshot returns the cache's current contents and whether detection has
// ever completed. Safe for concurrent use with store.
func (c *capabilityCache) snapshot() (capability.Set, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.set, c.have
}

// store replaces the cache's contents with a fresh detection result.
func (c *capabilityCache) store(set capability.Set) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.set = set
	c.have = true
}

// reset clears the cache back to its zero value (have == false). A pointer
// var with a lock-then-mutate reset, rather than a value var reassigned
// wholesale, so nothing ever copies the embedded sync.Mutex — tests use
// this between runs since detectedCapabilityCache is process-lifetime
// state shared across every test in this package.
func (c *capabilityCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.set = nil
	c.have = false
}
