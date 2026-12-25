package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

const restingRenderTestHash = "sha256:resting-loop-bytes"

// restingRenderDispatchFixture is an active show with render node render-01
// holding a surface and an inventoried FSEQ for the active night session's
// resting sequence "resting-loop".
func restingRenderDispatchFixture(t *testing.T, setup *audioDispatchTestSetup, now time.Time) *handlers {
	t.Helper()
	const showID, nodeID = "halloween-2026", "render-01"
	ctx := context.Background()
	putShowForTest(t, setup.st, showID, "Halloween 2026")
	declareNodeForTest(t, setup.st, nodeID)
	surface, err := config.EncodeShowSurfacePayload(config.ShowSurfacePayload{
		Show: showID, Name: "garage", Node: nodeID,
		ChannelRange: config.ShowSurfaceChannelRange{StartChannel: 1, ChannelCount: 12},
		Geometry:     config.ShowSurfaceGeometry{Width: 2, Height: 2, PixelFormat: config.ShowSurfacePixelFormatRGB},
		FrameRate:    40,
		Output:       config.ShowSurfaceOutput{Transport: config.ShowSurfaceTransportNDI, NDI: &config.ShowSurfaceNDIOutput{SourceName: "test"}},
	})
	if err != nil {
		t.Fatalf("encode surface: %v", err)
	}
	putConfigForTest(t, setup.st, config.ShowSurfaceConfigKind, "garage", surface)
	if _, _, err := setup.st.CreateAsset(ctx, store.AssetRecord{
		ID: "resting-loop-render-01", ShowID: showID, SequenceID: "resting-loop",
		TargetKind: store.AssetTargetKindNode, TargetID: nodeID, MediaType: "fseq",
		ContentHash: restingRenderTestHash, RuntimeFilename: "RestingLoop.fseq",
		SizeBytes: 1024, Backend: "volume", StorageKey: restingRenderTestHash,
	}); err != nil {
		t.Fatalf("create resting asset: %v", err)
	}
	if err := setup.st.ReplaceNodeAssetInventory(ctx, nodeID,
		[]store.NodeAssetInventoryRecord{{NodeID: nodeID, ContentHash: restingRenderTestHash, RuntimeFilename: "RestingLoop.fseq", SizeBytes: 1024, VerifiedAt: now}},
		store.NodeAssetReportRecord{NodeID: nodeID, ReportedAt: now, Complete: true},
	); err != nil {
		t.Fatalf("replace node asset inventory: %v", err)
	}
	night, err := config.EncodeNightSessionPayload(config.NightSessionPayload{
		Show: showID, Label: "resting render",
		ShowPlaylist: config.NightSessionFPPPlaylist{FPPInstanceID: "fpp-main", Playlist: "show"},
		Resting: config.NightSessionResting{
			FPPInstanceID: "fpp-main", Playlist: "resting",
			TimelineAsset: config.NightSessionAssetRef{Show: showID, Sequence: "resting-loop", Target: "fpp-main"},
		},
		AnnouncementDefaultPolicy: config.NightSessionAnnouncementPolicyDefault,
	})
	if err != nil {
		t.Fatalf("encode night.session: %v", err)
	}
	putConfigForTest(t, setup.st, config.NightSessionConfigKind, "night", night)
	pointer, err := config.EncodeNightSessionActivePayload(config.NightSessionActivePayload{Session: "night"})
	if err != nil {
		t.Fatalf("encode night.session.active: %v", err)
	}
	putConfigForTest(t, setup.st, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID, pointer)
	putActiveShowForTest(t, setup.st, showID)

	deps := setup.deps()
	deps.AssetManifests = setup.st
	return &handlers{deps: deps.withDefaults(), clock: fixedClock(now), logger: testLogger()}
}

func restingRenderTestEvidence(now time.Time) nightRestingRenderEvidence {
	return nightRestingRenderEvidence{
		key: "s1:1:resting-intershow:x", attempt: 1, show: "halloween-2026", sequence: "resting-loop",
		runnerInstance: "fpp-main", positionMS: 1200, evidenceAt: now,
	}
}

func TestNightDispatchRestingRenderActivatesTheRestingEntry(t *testing.T) {
	now := testNow
	setup := newAudioDispatchTestSetup(t, fixedClock(now))
	h := restingRenderDispatchFixture(t, setup, now)
	setup.pub.result = cueActivationNodeResultPayload(true, cueActivationNodeOutcomeAuthorized)

	confirmed, pending := h.nightDispatchRestingRender(context.Background(), now, restingRenderTestEvidence(now), map[string]bool{}, cueActivationIssuer{PrincipalID: "night:s1"})
	if pending != 0 || len(confirmed) != 1 || confirmed[0] != "render-01" {
		t.Fatalf("confirmed = %v pending = %d, want [render-01] and 0", confirmed, pending)
	}
	if setup.pub.lastAction != "cue.activate" {
		t.Fatalf("published action = %q, want cue.activate", setup.pub.lastAction)
	}
	if got := setup.pub.lastParams["cueId"]; got != cuecatalog.RestingEntryID("resting-loop") {
		t.Fatalf("activation cueId = %v, want the resting entry", got)
	}
}

// mapRestingTestCue declares nodeID and maps a test-only cue that renders the
// resting sequence.
func mapRestingTestCue(t *testing.T, st *store.Store, nodeID string) {
	t.Helper()
	const showID = "halloween-2026"
	mustDeclareNode(t, st, nodeID)
	if err := st.UpsertHello(context.Background(), nodeID, store.HelloRecord{
		Capabilities: capability.Set{{ID: capability.CueTestTriggers, Version: 1}}, Provenance: store.ProvenanceAgentReport,
	}); err != nil {
		t.Fatalf("UpsertHello: %v", err)
	}
	cue, err := config.EncodeShowCuePayload(config.ShowCuePayload{
		Show: showID, Name: "Resting test",
		Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "resting-loop"}},
	})
	if err != nil {
		t.Fatalf("encode show.cue: %v", err)
	}
	putConfigForTest(t, st, config.ShowCueConfigKind, "resting-test", cue)
	mapping, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: showID, Entries: []config.SequenceTestEntry{{SequenceFilename: "RestingLoop.fseq", Cue: "resting-test"}},
	})
	if err != nil {
		t.Fatalf("encode show.sequencetest: %v", err)
	}
	putConfigForTest(t, st, config.ShowSequenceTestConfigKind, showID, mapping)
}

func TestNightCheckRestingRenderSaysANodeWithoutTheFileStaysDark(t *testing.T) {
	const showID = "halloween-2026"
	now := testNow
	setup := newAudioDispatchTestSetup(t, fixedClock(now))
	h := restingRenderDispatchFixture(t, setup, now)
	mapRestingTestCue(t, setup.st, "render-02")
	surface, err := config.EncodeShowSurfacePayload(config.ShowSurfacePayload{
		Show: showID, Name: "porch", Node: "render-02",
		ChannelRange: config.ShowSurfaceChannelRange{StartChannel: 1, ChannelCount: 12},
		Geometry:     config.ShowSurfaceGeometry{Width: 2, Height: 2, PixelFormat: config.ShowSurfacePixelFormatRGB},
		FrameRate:    40,
		Output:       config.ShowSurfaceOutput{Transport: config.ShowSurfaceTransportNDI, NDI: &config.ShowSurfaceNDIOutput{SourceName: "test-2"}},
	})
	if err != nil {
		t.Fatalf("encode surface: %v", err)
	}
	putConfigForTest(t, setup.st, config.ShowSurfaceConfigKind, "porch", surface)

	checks := h.nightCheckRestingRender(context.Background(), config.NightSessionPayload{
		Show: showID, Resting: config.NightSessionResting{TimelineAsset: config.NightSessionAssetRef{Show: showID, Sequence: "resting-loop"}},
	})
	if len(checks) != 1 || checks[0].name != nightRestingRenderCheckPrefix+"render-02" ||
		checks[0].health != nightCheckStateNotConfigured || !strings.Contains(checks[0].reason, "stays dark") {
		t.Fatalf("checks = %+v, want render-02 not configured and staying dark", checks)
	}
}

func TestNightRestingRenderReachesANodeWhoseOnlyRestingCueIsForSequenceTesting(t *testing.T) {
	const showID = "halloween-2026"
	now := testNow
	ctx := context.Background()
	setup := newAudioDispatchTestSetup(t, fixedClock(now))
	h := restingRenderDispatchFixture(t, setup, now)
	setup.pub.result = cueActivationNodeResultPayload(true, cueActivationNodeOutcomeAuthorized)
	mapRestingTestCue(t, setup.st, "render-01")

	active, err := assetsync.ResolveActiveShow(ctx, setup.st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}
	catalog, err := assetsync.ResolveCueCatalog(ctx, setup.st, active, "render-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	if len(catalog.Entries) != 1 || catalog.Entries[0].CueID != "resting-test" {
		t.Fatalf("Entries = %+v, want only the test cue", catalog.Entries)
	}

	confirmed, pending := h.nightDispatchRestingRender(ctx, now, restingRenderTestEvidence(now), map[string]bool{}, cueActivationIssuer{PrincipalID: "night:s1"})
	if pending != 0 || len(confirmed) != 1 || confirmed[0] != "render-01" {
		t.Errorf("confirmed = %v pending = %d, want [render-01] and 0", confirmed, pending)
	}
	if got := setup.pub.lastParams["cueId"]; got != cuecatalog.RestingEntryID("resting-loop") {
		t.Errorf("activation cueId = %v, want the resting entry", got)
	}

	checks := h.nightCheckRestingRender(ctx, config.NightSessionPayload{
		Show: showID, Resting: config.NightSessionResting{TimelineAsset: config.NightSessionAssetRef{Show: showID, Sequence: "resting-loop"}},
	})
	if len(checks) != 1 || checks[0].health != nightHealthHealthy() || strings.Contains(checks[0].reason, "through Cue") {
		t.Errorf("checks = %+v, want one healthy check that does not credit the test cue", checks)
	}
}

func TestNightDispatchRestingRenderCountsANodeThatRefused(t *testing.T) {
	now := testNow
	setup := newAudioDispatchTestSetup(t, fixedClock(now))
	h := restingRenderDispatchFixture(t, setup, now)
	setup.pub.result = cueActivationNodeResultPayload(false, "apply-failed")

	confirmed, pending := h.nightDispatchRestingRender(context.Background(), now, restingRenderTestEvidence(now), map[string]bool{}, cueActivationIssuer{PrincipalID: "night:s1"})
	if len(confirmed) != 0 || pending != 1 {
		t.Fatalf("confirmed = %v pending = %d, want none and 1", confirmed, pending)
	}
}

func TestNightDispatchRestingRenderSkipsNodesAlreadyDone(t *testing.T) {
	now := testNow
	setup := newAudioDispatchTestSetup(t, fixedClock(now))
	h := restingRenderDispatchFixture(t, setup, now)
	setup.pub.result = mqttproto.ResultPayload{}

	confirmed, pending := h.nightDispatchRestingRender(context.Background(), now, restingRenderTestEvidence(now), map[string]bool{"render-01": true}, cueActivationIssuer{PrincipalID: "night:s1"})
	if len(confirmed) != 0 || pending != 0 || setup.pub.count() != 0 {
		t.Fatalf("confirmed = %v pending = %d published = %d, want nothing sent", confirmed, pending, setup.pub.count())
	}
}

func TestNightRestingSequencePlayingNeedsTheRestingFileFromTheRestingPlaylist(t *testing.T) {
	anchor := nightContentAnchor{Playlist: "resting"}
	playing := nightPlaybackObservation{
		Current: true, Status: fppStatusValuePlaying,
		Playlist: "resting", PlaylistCurrent: true, Item: "RestingLoop.fseq", ItemCurrent: true,
	}
	if !nightRestingSequencePlaying(playing, anchor, "RestingLoop.fseq") {
		t.Fatal("resting file playing from the resting playlist was not accepted")
	}
	cases := map[string]func(o *nightPlaybackObservation){
		"another sequence":    func(o *nightPlaybackObservation) { o.Item = "Thriller.fseq" },
		"another playlist":    func(o *nightPlaybackObservation) { o.Playlist = "show" },
		"idle":                func(o *nightPlaybackObservation) { o.Status = "idle" },
		"stale status":        func(o *nightPlaybackObservation) { o.Current = false },
		"stale sequence name": func(o *nightPlaybackObservation) { o.ItemCurrent = false },
		"stale playlist name": func(o *nightPlaybackObservation) { o.PlaylistCurrent = false },
	}
	for name, mutate := range cases {
		obs := playing
		mutate(&obs)
		if nightRestingSequencePlaying(obs, anchor, "RestingLoop.fseq") {
			t.Errorf("%s: accepted as resting playing", name)
		}
	}
	if nightRestingSequencePlaying(playing, anchor, "") {
		t.Error("an unknown resting file was accepted")
	}
}
