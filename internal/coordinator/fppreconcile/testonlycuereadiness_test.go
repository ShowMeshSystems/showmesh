package fppreconcile

import (
	"context"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fpp"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
)

// testOnlyFixture gives node-1 one audio cue that only a sequence test row references.
func testOnlyFixture(t *testing.T, st *store.Store) config.ShowPlaylistPayload {
	t.Helper()
	showPayload, err := config.EncodeShowPayload(config.ShowPayload{Name: "Show One", AudioNodes: []string{"node-1"}})
	if err != nil {
		t.Fatalf("encode show payload: %v", err)
	}
	putConfig(t, st, config.ShowConfigKind, "show-1", showPayload)
	putActiveShow(t, st, "show-1")
	declareNode(t, st, "node-1")
	putAudioNode(t, st, "node-1")
	advertiseTestTriggers(t, st, "node-1")
	putCueWithAudio(t, st, "cue-test", "show-1")
	mapping, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "show-1", Entries: []config.SequenceTestEntry{{SequenceFilename: "Test.fseq", Cue: "cue-test"}},
	})
	if err != nil {
		t.Fatalf("encode sequence test payload: %v", err)
	}
	putConfig(t, st, config.ShowSequenceTestConfigKind, "show-1", mapping)
	return simpleFPPPlaylist("show-1", "inst-1", hash64("a1"), "cue-test")
}

func advertiseTestTriggers(t *testing.T, st *store.Store, nodeID string, extra ...capability.Capability) {
	t.Helper()
	caps := append(capability.Set{{ID: capability.CueTestTriggers, Version: 1}}, extra...)
	if err := st.UpsertHello(context.Background(), nodeID, store.HelloRecord{Capabilities: caps, Provenance: store.ProvenanceAgentReport}); err != nil {
		t.Fatalf("upsert hello: %v", err)
	}
}

func TestPlaylistReadinessWarningsIgnoreTestOnlyCues(t *testing.T) {
	joined := func(warnings []string, err error) (string, error) { return strings.Join(warnings, " "), err }
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, st *store.Store)
		check func(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error)
		want  string
	}{
		{
			name:  "no FPP sequence",
			check: cueMultisyncTriggerReadiness,
			want:  "has no FPP sequence",
		},
		{
			name: "not a MultiSync remote",
			setup: func(t *testing.T, st *store.Store) {
				putFPPEndpointUUID(t, st, fixtureFPPEndpoint, "inst-1")
				putFPPSignal(t, st, fixtureFPPEndpoint, fpp.SignalMultiSyncSystemHostnames, "other-host")
			},
			check: audioNodeNotMultisyncRemoteReadiness,
			want:  "MultiSync remote",
		},
		{
			name: "LTC capable but unconfigured",
			setup: func(t *testing.T, st *store.Store) {
				makeNodeProgramOnly(t, st, "node-1")
				advertiseTestTriggers(t, st, "node-1", capability.Capability{ID: "audio.output.ltc", Version: 1, Attributes: map[string]any{"routes": []any{"usb-interface"}}})
			},
			check: func(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error) {
				return joined(audioLTCCapableUnconfiguredReadiness(ctx, st, p))
			},
			want: "can send timecode",
		},
		{
			name: "audio route gone",
			setup: func(t *testing.T, st *store.Store) {
				advertiseTestTriggers(t, st, "node-1", capability.Capability{ID: "audio.output.local", Version: 1, Attributes: map[string]any{
					"missingRoutes": []any{map[string]any{"route": "usb-interface", "reason": "gone"}},
				}})
			},
			check: func(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error) {
				return joined(audioRouteMissingReadiness(ctx, st, p))
			},
			want: "no longer reports",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := openTestStore(t)
			ctx := context.Background()
			p := testOnlyFixture(t, st)
			if tc.setup != nil {
				tc.setup(t, st)
			}

			got, err := tc.check(ctx, st, p)
			if err != nil || got != "" {
				t.Fatalf("test-only cue: warning = %q, err = %v, want none", got, err)
			}

			putPlaylist(t, st, "playlist-1", p)
			got, err = tc.check(ctx, st, p)
			if err != nil || !strings.Contains(got, tc.want) {
				t.Fatalf("cue also in a playlist: warning = %q, err = %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestNodeCatalogReadinessIgnoresANodeWithOnlyTestCues(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	p := testOnlyFixture(t, st)

	condition, reason, err := nodeCatalogReadiness(ctx, st, p)
	if err != nil || condition != "" {
		t.Fatalf("test-only node: condition = %q (%s), err = %v, want none", condition, reason, err)
	}

	putCueWithAudio(t, st, "cue-show", "show-1")
	putPlaylist(t, st, "playlist-1", simpleFPPPlaylist("show-1", "inst-1", hash64("a1"), "cue-show"))
	condition, _, err = nodeCatalogReadiness(ctx, st, p)
	if err != nil || condition != ReadinessNodeCatalogStale {
		t.Fatalf("mixed node: condition = %q, err = %v, want %q", condition, err, ReadinessNodeCatalogStale)
	}
}

func TestNodeCatalogReadinessIgnoresATestOnlyCueThatRendersTheRestingSequence(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	putShow(t, st, "show-1", "Show One")
	putActiveShow(t, st, "show-1")
	declareNode(t, st, "media-01")
	advertiseTestTriggers(t, st, "media-01")

	surface, err := config.EncodeShowSurfacePayload(config.ShowSurfacePayload{
		Show: "show-1", Name: "wall-1", Node: "media-01",
		ChannelRange: config.ShowSurfaceChannelRange{StartChannel: 1, ChannelCount: 12},
		Geometry:     config.ShowSurfaceGeometry{Width: 2, Height: 2, PixelFormat: config.ShowSurfacePixelFormatRGB},
		FrameRate:    40,
		Output:       config.ShowSurfaceOutput{Transport: config.ShowSurfaceTransportNDI, NDI: &config.ShowSurfaceNDIOutput{SourceName: "test"}},
	})
	if err != nil {
		t.Fatalf("encode show.surface payload: %v", err)
	}
	night, err := config.EncodeNightSessionPayload(config.NightSessionPayload{
		Show: "show-1", Label: "night",
		ShowPlaylist: config.NightSessionFPPPlaylist{FPPInstanceID: "fpp-main", Playlist: "show"},
		Resting: config.NightSessionResting{
			FPPInstanceID: "fpp-main", Playlist: "resting",
			TimelineAsset: config.NightSessionAssetRef{Show: "show-1", Sequence: "resting-loop", Target: "fpp-main"},
		},
		AnnouncementDefaultPolicy: config.NightSessionAnnouncementPolicyDefault,
	})
	if err != nil {
		t.Fatalf("encode night.session payload: %v", err)
	}
	pointer, err := config.EncodeNightSessionActivePayload(config.NightSessionActivePayload{Session: "night"})
	if err != nil {
		t.Fatalf("encode night.session.active payload: %v", err)
	}
	mapping, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "show-1", Entries: []config.SequenceTestEntry{{SequenceFilename: "Test.fseq", Cue: "cue-test"}},
	})
	if err != nil {
		t.Fatalf("encode sequence test payload: %v", err)
	}
	putConfig(t, st, config.ShowSurfaceConfigKind, "wall-1", surface)
	putConfig(t, st, config.NightSessionConfigKind, "night", night)
	putConfig(t, st, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID, pointer)
	putConfig(t, st, config.ShowSequenceTestConfigKind, "show-1", mapping)
	putCueWithOutputs(t, st, "cue-test", "show-1", config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "resting-loop"}})

	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}
	catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, "media-01")
	if err != nil || len(catalog.Entries) != 1 || catalog.RestingCoveredByCue != "" {
		t.Fatalf("Entries = %+v covered by %q, err = %v, want cue-test and no covering cue", catalog.Entries, catalog.RestingCoveredByCue, err)
	}

	condition, reason, err := nodeCatalogReadiness(ctx, st, config.ShowPlaylistPayload{Show: "show-1"})
	if err != nil || condition != "" {
		t.Fatalf("condition = %q (%s), err = %v, want none", condition, reason, err)
	}
}
