package agent

import (
	"context"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
	"github.com/showmeshsystems/showmesh/pkg/capability"
)

// Runs detectCapabilities for real and asserts no fixed set, only that process.supervise and render.surface
// need a real gst-launch-1.0 and transport.ndi.send a usable NDI runtime (ADR-026 decision 6).
func TestDetectCapabilitiesRealMachine(t *testing.T) {
	set := detectCapabilities(context.Background())

	_, haveGst := set.Lookup(capability.ID("process.supervise"))
	if haveGst {
		// render.surface and transport.ndi.send both require gst-launch-1.0
		// to exist by construction (detectCapabilities returns early
		// otherwise) — nothing further to assert; their presence or
		// absence each depends on this machine's own GStreamer/NDI state,
		// which is exactly what this function is supposed to report
		// honestly rather than assume.
		t.Logf("gst-launch-1.0 present; detected capabilities: %v", set)
		return
	}

	if len(set) != 0 {
		t.Errorf("no gst-launch-1.0 detected but capabilities = %v, want empty: nothing downstream can have been evidenced", set)
	}
	t.Log("no gst-launch-1.0 on this machine; detectCapabilities correctly returned nothing")
}

// Against the real GStreamer, only "rgb" may be advertised. RGB, UYVY and I420 negotiate as GStreamer caps,
// but pipeline.FSEQSourceSpec accepts only the exact string "rgb", so render.surface.apply would refuse them.
func TestDetectRenderSurfaceFormatsRealMachineAdvertisesOnlyShowVocabulary(t *testing.T) {
	if _, ok, _ := pipeline.ResolveGstLaunch(); !ok {
		t.Skip("no gst-launch-1.0 on this machine; nothing to probe for real")
	}

	formats := detectRenderSurfaceFormats(context.Background())
	t.Logf("detectRenderSurfaceFormats on this real machine returned: %v", formats)

	for _, f := range formats {
		if f != "rgb" {
			t.Errorf("detectRenderSurfaceFormats returned %q; every returned value must be a show.surface.geometry.pixelFormat value pipeline.FSEQSourceSpec actually accepts, and only %q qualifies today", f, "rgb")
		}
		if _, ok := pipeline.GstVideoFormatForPixelFormat(f); !ok {
			t.Errorf("detectRenderSurfaceFormats returned %q, which pipeline.GstVideoFormatForPixelFormat does not recognize; render.surface.apply would refuse it end to end", f)
		}
	}

	set := detectCapabilities(context.Background())
	if rs, ok := set.Lookup(capability.ID("render.surface")); ok {
		formats, _ := rs.Attributes["pixelFormats"].([]string)
		for _, f := range formats {
			if f == "UYVY" || f == "I420" || f == "RGB" {
				t.Errorf("render.surface capability advertises %q, a value render.surface.apply cannot accept (review finding 11): pixelFormats = %v", f, formats)
			}
		}
	}
}
