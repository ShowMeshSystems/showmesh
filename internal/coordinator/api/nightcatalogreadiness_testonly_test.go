package api

import (
	"context"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
)

func TestNightCheckCatalogCurrentIgnoresANodeWithOnlyTestCues(t *testing.T) {
	api, st, token := newNightCatalogReadinessFixture(t, nil)
	ctx := context.Background()
	if err := st.UpsertHello(ctx, "render-01", store.HelloRecord{
		Capabilities: capability.Set{{ID: capability.CueTestTriggers, Version: 1}}, Provenance: store.ProvenanceAgentReport,
	}); err != nil {
		t.Fatalf("UpsertHello: %v", err)
	}
	mapping, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "halloween-2026", Entries: []config.SequenceTestEntry{{SequenceFilename: "Test.fseq", Cue: "graveyard"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
		Kind: config.ShowSequenceTestConfigKind, ObjectID: "halloween-2026", Revision: 1, PayloadJSON: mapping, Source: "api",
	}); err != nil {
		t.Fatalf("create sequence test revision: %v", err)
	}
	if _, err := st.ActivateConfigRevision(ctx, config.ShowSequenceTestConfigKind, "halloween-2026", 1); err != nil {
		t.Fatalf("activate sequence test revision: %v", err)
	}

	// Mixed node: thriller is in the playlist, graveyard is test-only.
	mustPutCue(t, api, token, "graveyard", `{"show":"halloween-2026","name":"Graveyard","outputs":{"render":{"sequence":"graveyard"}}}`)
	if check := nightCatalogCurrentCheck(t, api); check.health != nightHealthFailed() {
		t.Fatalf("mixed node: health = %q, want failed; reason: %s", check.health, check.reason)
	}

	// Test-only node: the playlist's cue no longer has an output on render-01.
	mustPutCue(t, api, token, "thriller", `{"show":"halloween-2026","name":"Thriller","outputs":{"audio":{"asset":"thriller-audio"}}}`)
	if checks := api.h.nightCheckCatalogCurrent(ctx, testNow, "halloween-2026"); len(checks) != 0 {
		t.Fatalf("test-only node: checks = %+v, want none", checks)
	}
}

func TestNightCheckCatalogCurrentIgnoresTimecodeWithoutAudioOnATestOnlyCue(t *testing.T) {
	api, st, token := newNightCatalogReadinessFixture(t, nil)
	ctx := context.Background()
	if err := st.UpsertHello(ctx, "render-01", store.HelloRecord{
		Capabilities: capability.Set{{ID: capability.CueTestTriggers, Version: 1}}, Provenance: store.ProvenanceAgentReport,
	}); err != nil {
		t.Fatalf("UpsertHello: %v", err)
	}
	mustDeclareNode(t, st, "audio-02")
	audioNode, err := config.EncodeAudioNodePayload(config.AudioNodePayload{
		ProgramRoute: "usb-interface", LTCRoute: "usb-interface", ProgramChannels: []int{1, 2}, LTCChannel: 3,
		Role: config.AudioNodeRoleProgramLTC,
	})
	if err != nil {
		t.Fatal(err)
	}
	programOnly, err := config.EncodeAudioNodePayload(config.AudioNodePayload{ProgramRoute: "usb-interface", ProgramChannels: []int{1, 2}, Role: config.AudioNodeRoleProgram})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "halloween-2026", Entries: []config.SequenceTestEntry{{SequenceFilename: "Test.fseq", Cue: "graveyard"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range []store.ConfigRevisionRecord{
		{Kind: config.AudioNodeConfigKind, ObjectID: "render-01", Revision: 1, PayloadJSON: audioNode, Source: "api"},
		{Kind: config.AudioNodeConfigKind, ObjectID: "audio-02", Revision: 1, PayloadJSON: programOnly, Source: "api"},
		{Kind: config.ShowSequenceTestConfigKind, ObjectID: "halloween-2026", Revision: 1, PayloadJSON: mapping, Source: "api"},
	} {
		if _, err := st.CreateConfigRevision(ctx, rec); err != nil {
			t.Fatalf("create %s revision: %v", rec.Kind, err)
		}
		if _, err := st.ActivateConfigRevision(ctx, rec.Kind, rec.ObjectID, 1); err != nil {
			t.Fatalf("activate %s revision: %v", rec.Kind, err)
		}
	}
	mustPutShow(t, api, token, "halloween-2026", `{"name":"Halloween 2026","notes":"","audioNodes":["render-01","audio-02"]}`)
	mustPutCue(t, api, token, "graveyard", `{"show":"halloween-2026","name":"Graveyard","outputs":{"audio":{"asset":"graveyard-audio","excludeNodes":["render-01"]},"ltc":{"startOffsetMillis":0}}}`)

	check := nightCatalogCurrentCheck(t, api)
	if strings.Contains(check.reason, "timecode without audio") {
		t.Fatalf("reason = %q, want the test-only cue ignored", check.reason)
	}
}

// restingOnlyNightFixture leaves render-01 drawing the resting sequence and no playlist cue.
func restingOnlyNightFixture(t *testing.T) (*API, *store.Store, string) {
	t.Helper()
	api, st, token := newNightCatalogReadinessFixture(t, nil)
	ctx := context.Background()
	mustPutCue(t, api, token, "thriller", `{"show":"halloween-2026","name":"Thriller","outputs":{"audio":{"asset":"thriller-audio"}}}`)
	if _, _, err := st.CreateAsset(ctx, store.AssetRecord{
		ID: "sha256:resting", ShowID: "halloween-2026", SequenceID: "resting-loop",
		TargetKind: store.AssetTargetKindNode, TargetID: "render-01", MediaType: "fseq",
		ContentHash: "sha256:resting", RuntimeFilename: "RestingLoop.fseq", SizeBytes: 1024,
		Backend: "volume", StorageKey: "sha256:resting",
	}); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	night, err := config.EncodeNightSessionPayload(config.NightSessionPayload{
		Show: "halloween-2026", Label: "night",
		ShowPlaylist: config.NightSessionFPPPlaylist{FPPInstanceID: "fpp-main", Playlist: "show"},
		Resting: config.NightSessionResting{
			FPPInstanceID: "fpp-main", Playlist: "resting",
			TimelineAsset: config.NightSessionAssetRef{Show: "halloween-2026", Sequence: "resting-loop", Target: "fpp-main"},
		},
		AnnouncementDefaultPolicy: config.NightSessionAnnouncementPolicyDefault,
	})
	if err != nil {
		t.Fatal(err)
	}
	pointer, err := config.EncodeNightSessionActivePayload(config.NightSessionActivePayload{Session: "night"})
	if err != nil {
		t.Fatal(err)
	}
	mustActivateConfig(t, st, config.NightSessionConfigKind, "night", night)
	mustActivateConfig(t, st, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID, pointer)
	return api, st, token
}

func mustActivateConfig(t *testing.T, st *store.Store, kind, id, payload string) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
		Kind: kind, ObjectID: id, Revision: 1, PayloadJSON: payload, Source: "api",
	}); err != nil {
		t.Fatalf("create %s revision: %v", kind, err)
	}
	if _, err := st.ActivateConfigRevision(ctx, kind, id, 1); err != nil {
		t.Fatalf("activate %s revision: %v", kind, err)
	}
}

func assertRestingNodeFailsStale(t *testing.T, api *API, st *store.Store, wantResting bool, wantCoveredBy string) {
	t.Helper()
	ctx := context.Background()
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}
	catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, "render-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	if (catalog.Resting != nil) != wantResting || catalog.RestingCoveredByCue != wantCoveredBy || catalog.HasReadinessOutput() {
		t.Fatalf("catalog = %+v, want resting %v covered by %q and no playlist output", catalog, wantResting, wantCoveredBy)
	}
	if check := nightCatalogCurrentCheck(t, api); check.health != nightHealthFailed() {
		t.Fatalf("health = %q, want failed; reason: %s", check.health, check.reason)
	}
}

func TestNightCheckCatalogCurrentFailsAStaleNodeWithOnlyARestingEntry(t *testing.T) {
	api, st, _ := restingOnlyNightFixture(t)
	assertRestingNodeFailsStale(t, api, st, true, "")
}

func TestNightCheckCatalogCurrentFailsAStaleNodeWhoseRestingSequenceATestOnlyCueCovers(t *testing.T) {
	api, st, token := restingOnlyNightFixture(t)
	if err := st.UpsertHello(context.Background(), "render-01", store.HelloRecord{
		Capabilities: capability.Set{{ID: capability.CueTestTriggers, Version: 1}}, Provenance: store.ProvenanceAgentReport,
	}); err != nil {
		t.Fatalf("UpsertHello: %v", err)
	}
	mapping, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "halloween-2026", Entries: []config.SequenceTestEntry{{SequenceFilename: "Test.fseq", Cue: "graveyard"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mustActivateConfig(t, st, config.ShowSequenceTestConfigKind, "halloween-2026", mapping)
	mustPutCue(t, api, token, "graveyard", `{"show":"halloween-2026","name":"Graveyard","outputs":{"render":{"sequence":"resting-loop"}}}`)
	assertRestingNodeFailsStale(t, api, st, false, "graveyard")
}
