package assetsync

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
)

// putRestingNight writes night.session "night" for showID whose resting
// sequence is sequence, and points night.session.active at it when active.
func putRestingNight(t *testing.T, st *store.Store, showID, sequence string, active bool) {
	t.Helper()
	raw, err := config.EncodeNightSessionPayload(config.NightSessionPayload{
		Show: showID, Label: "resting render test",
		ShowPlaylist: config.NightSessionFPPPlaylist{FPPInstanceID: "fpp-main", Playlist: "show"},
		Resting: config.NightSessionResting{
			FPPInstanceID: "fpp-main", Playlist: "resting",
			TimelineAsset: config.NightSessionAssetRef{Show: showID, Sequence: sequence, Target: "fpp-main"},
		},
		AnnouncementDefaultPolicy: config.NightSessionAnnouncementPolicyDefault,
	})
	if err != nil {
		t.Fatalf("encode night.session payload: %v", err)
	}
	putConfig(t, st, config.NightSessionConfigKind, "night", raw)
	if active {
		pointer, err := config.EncodeNightSessionActivePayload(config.NightSessionActivePayload{Session: "night"})
		if err != nil {
			t.Fatalf("encode night.session.active payload: %v", err)
		}
		putConfig(t, st, config.NightSessionActiveConfigKind, config.NightSessionActiveObjectID, pointer)
	}
}

// restingRenderFixture is one show with render node media-01 holding a
// surface and an FSEQ for "resting-loop", and a playlist with one Cue.
func restingRenderFixture(t *testing.T) *store.Store {
	t.Helper()
	st := openTestStore(t)
	declareNode(t, st, "media-01")
	putShow(t, st, "halloween-2026", "Halloween 2026")
	putSurface(t, st, "wall-1", "halloween-2026", "media-01")
	putCue(t, st, "opener-cue", "halloween-2026", config.ShowCuePayload{
		Name:    "Opener",
		Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "opener"}},
	})
	putPlaylist(t, st, "main", simplePlaylist("halloween-2026", "opener-cue"))
	putActiveShow(t, st, "halloween-2026")
	createAssetWithMediaType(t, st, "halloween-2026", "resting-loop", store.AssetTargetKindNode, "media-01", "fseq",
		"sha256:"+strings.Repeat("b", 64), "RestingLoop.fseq")
	return st
}

func resolveRestingCatalog(t *testing.T, st *store.Store, nodeID string) Catalog {
	t.Helper()
	ctx := context.Background()
	active, err := ResolveActiveShow(ctx, st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}
	catalog, err := ResolveCueCatalog(ctx, st, active, nodeID)
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	return catalog
}

func TestCueCatalogCarriesRestingEntryForNodeHoldingTheSequence(t *testing.T) {
	st := restingRenderFixture(t)
	without := resolveRestingCatalog(t, st, "media-01")
	if without.Resting != nil {
		t.Fatalf("Resting = %+v with no night session, want nil", without.Resting)
	}

	putRestingNight(t, st, "halloween-2026", "resting-loop", true)
	catalog := resolveRestingCatalog(t, st, "media-01")
	if catalog.Resting == nil {
		t.Fatal("Resting = nil, want the resting-loop entry")
	}
	r := catalog.Resting
	if r.CueID != cuecatalog.RestingEntryID("resting-loop") || r.CueRevision != cuecatalog.RestingEntryRevision {
		t.Fatalf("resting entry identity = %q rev %d", r.CueID, r.CueRevision)
	}
	if r.Outputs.Render == nil || r.Outputs.Render.Filename != "RestingLoop.fseq" ||
		len(r.Outputs.Render.AssetHashes) != 1 || r.Outputs.Render.AssetHashes[0] != "sha256:"+strings.Repeat("b", 64) {
		t.Fatalf("resting render output = %+v, want RestingLoop.fseq with its hash", r.Outputs.Render)
	}
	if r.Outputs.Audio != nil || len(r.Triggers) != 0 {
		t.Fatalf("resting entry = %+v, want render only and no triggers", r)
	}
	if _, ok := cueOutputsByID(catalog.Entries, r.CueID); ok {
		t.Fatal("Entries holds the resting entry, want it only in AllEntries")
	}
	if _, ok := cueOutputsByID(catalog.AllEntries(), r.CueID); !ok {
		t.Fatal("AllEntries is missing the resting entry")
	}
	if catalog.Revision == without.Revision {
		t.Fatal("catalog revision did not change when the resting entry was added")
	}
	if !catalog.HasAnyOutput() {
		t.Fatal("HasAnyOutput = false, want true")
	}

	assertRoundTripRevisionAgrees(t, catalog)
}

func TestCueCatalogOmitsRestingEntry(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, st *store.Store)
		node  string
	}{
		{"night session not active", func(t *testing.T, st *store.Store) {
			putRestingNight(t, st, "halloween-2026", "resting-loop", false)
		}, "media-01"},
		{"night session for another show", func(t *testing.T, st *store.Store) {
			putShow(t, st, "christmas-2026", "Christmas 2026")
			putRestingNight(t, st, "christmas-2026", "resting-loop", true)
		}, "media-01"},
		{"node does not hold the sequence", func(t *testing.T, st *store.Store) {
			putRestingNight(t, st, "halloween-2026", "other-loop", true)
		}, "media-01"},
		{"node holds the file but no surface", func(t *testing.T, st *store.Store) {
			declareNode(t, st, "audio-01")
			createAssetWithMediaType(t, st, "halloween-2026", "resting-loop", store.AssetTargetKindNode, "audio-01", "fseq",
				"sha256:"+strings.Repeat("c", 64), "RestingLoop.fseq")
			putRestingNight(t, st, "halloween-2026", "resting-loop", true)
		}, "audio-01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := restingRenderFixture(t)
			tc.setup(t, st)
			catalog := resolveRestingCatalog(t, st, tc.node)
			if catalog.Resting != nil || catalog.RestingCoveredByCue != "" {
				t.Fatalf("Resting = %+v, covered by %q, want neither", catalog.Resting, catalog.RestingCoveredByCue)
			}
		})
	}
}

func TestCueCatalogLetsACueThatRendersTheRestingSequenceWin(t *testing.T) {
	st := restingRenderFixture(t)
	putCue(t, st, "resting-cue", "halloween-2026", config.ShowCuePayload{
		Name:    "Resting in the show",
		Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "resting-loop"}},
	})
	putConfigRev(t, st, config.ShowPlaylistConfigKind, "main", 2, mustEncodePlaylist(t, simplePlaylist("halloween-2026", "opener-cue", "resting-cue")))
	putRestingNight(t, st, "halloween-2026", "resting-loop", true)

	catalog := resolveRestingCatalog(t, st, "media-01")
	if catalog.Resting != nil {
		t.Fatalf("Resting = %+v, want nil when a Cue already renders the sequence", catalog.Resting)
	}
	if catalog.RestingCoveredByCue != "resting-cue" {
		t.Fatalf("RestingCoveredByCue = %q, want resting-cue", catalog.RestingCoveredByCue)
	}
}

// mapCuesForTesting maps cueIDs for sequence testing on media-01.
func mapCuesForTesting(t *testing.T, st *store.Store, cueIDs ...string) {
	t.Helper()
	advertiseCaps(t, st, "media-01", capability.Set{{ID: capability.CueTestTriggers, Version: 1}})
	p := config.SequenceTestPayload{Show: "halloween-2026"}
	for _, id := range cueIDs {
		p.Entries = append(p.Entries, config.SequenceTestEntry{SequenceFilename: id + ".fseq", Cue: id})
	}
	raw, err := config.EncodeSequenceTestPayload(p)
	if err != nil {
		t.Fatalf("encode sequence test payload: %v", err)
	}
	putConfigRev(t, st, config.ShowSequenceTestConfigKind, "halloween-2026", 1, raw)
}

func TestCueCatalogRestingEntryByTheKindOfCueThatRendersTheSequence(t *testing.T) {
	cases := []struct {
		name          string
		cues          []string
		playlist      []string
		testMapped    []string
		wantResting   bool
		wantCoveredBy string
		// wantRevision pins shows without test-only cues, whose catalog must not move.
		wantRevision string
	}{
		{name: "no cue", playlist: []string{"opener-cue"}, wantResting: true, wantRevision: "47775e64822b23a4adebcf2426ebccec633af0f3471d6ee762d1c26f063de572"},
		{name: "show cue", cues: []string{"resting-show"}, playlist: []string{"opener-cue", "resting-show"},
			wantCoveredBy: "resting-show", wantRevision: "4352f200d855fff35cb5b441bfd9c80cc3a6cdd619749e4ba37d2d90f275a1a3"},
		{name: "test-only cue", cues: []string{"a-resting-test"}, playlist: []string{"opener-cue"},
			testMapped: []string{"a-resting-test"}, wantResting: true},
		{name: "test-only cue sorted before a show cue", cues: []string{"a-resting-test", "resting-show"},
			playlist: []string{"opener-cue", "resting-show"}, testMapped: []string{"a-resting-test"}, wantCoveredBy: "resting-show"},
		{name: "show cue also mapped for testing", cues: []string{"resting-show"}, playlist: []string{"opener-cue", "resting-show"},
			testMapped: []string{"resting-show"}, wantCoveredBy: "resting-show"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := restingRenderFixture(t)
			for _, id := range tc.cues {
				putCue(t, st, id, "halloween-2026", config.ShowCuePayload{
					Name:    id,
					Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "resting-loop"}},
				})
			}
			putConfigRev(t, st, config.ShowPlaylistConfigKind, "main", 2, mustEncodePlaylist(t, simplePlaylist("halloween-2026", tc.playlist...)))
			if len(tc.testMapped) > 0 {
				mapCuesForTesting(t, st, tc.testMapped...)
			}
			putRestingNight(t, st, "halloween-2026", "resting-loop", true)

			catalog := resolveRestingCatalog(t, st, "media-01")
			if len(catalog.Entries) != 1+len(tc.cues) {
				t.Fatalf("Entries = %+v, want the opener and %v", catalog.Entries, tc.cues)
			}
			if (catalog.Resting != nil) != tc.wantResting || catalog.RestingCoveredByCue != tc.wantCoveredBy {
				t.Fatalf("Resting = %+v covered by %q, want resting %v covered by %q",
					catalog.Resting, catalog.RestingCoveredByCue, tc.wantResting, tc.wantCoveredBy)
			}
			if tc.wantRevision != "" && catalog.Revision != tc.wantRevision {
				t.Fatalf("Revision = %s, want %s", catalog.Revision, tc.wantRevision)
			}
			assertRoundTripRevisionAgrees(t, catalog)
		})
	}
}

func TestCueCatalogGivesATestOnlyCueNoShowTriggers(t *testing.T) {
	cases := []struct {
		name             string
		cue, sequence    string
		inPlaylist       bool
		wantTriggers     []string
		wantTestTriggers []string
	}{
		{name: "test-only cue rendering the resting sequence", cue: "resting-test", sequence: "resting-loop",
			wantTriggers: []string{}, wantTestTriggers: []string{"resting-test.fseq"}},
		{name: "test-only cue rendering a show cue's sequence", cue: "z-test-opener", sequence: "opener",
			wantTriggers: []string{}, wantTestTriggers: []string{"z-test-opener.fseq"}},
		{name: "show cue also mapped for testing", cue: "resting-show", sequence: "resting-loop", inPlaylist: true,
			wantTriggers: []string{"RestingLoop.fseq"}, wantTestTriggers: []string{"resting-show.fseq"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := restingRenderFixture(t)
			createAssetWithMediaType(t, st, "halloween-2026", "opener", store.AssetTargetKindNode, "media-01", "fseq",
				"sha256:"+strings.Repeat("d", 64), "Opener.fseq")
			putCue(t, st, tc.cue, "halloween-2026", config.ShowCuePayload{
				Name:    tc.cue,
				Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: tc.sequence}},
			})
			if tc.inPlaylist {
				putConfigRev(t, st, config.ShowPlaylistConfigKind, "main", 2, mustEncodePlaylist(t, simplePlaylist("halloween-2026", "opener-cue", tc.cue)))
			}
			mapCuesForTesting(t, st, tc.cue)

			catalog := resolveRestingCatalog(t, st, "media-01")
			got := map[string]cuecatalog.Entry{}
			for _, e := range catalog.Entries {
				got[e.CueID] = e
			}
			e := got[tc.cue]
			if e.Outputs.Render == nil || e.Outputs.Render.Filename == "" {
				t.Fatalf("%s = %+v, want a render file", tc.cue, e)
			}
			if !reflect.DeepEqual(e.Triggers, tc.wantTriggers) || !reflect.DeepEqual(e.TestTriggers, tc.wantTestTriggers) {
				t.Errorf("%s triggers = %#v test triggers = %#v, want %#v and %#v", tc.cue, e.Triggers, e.TestTriggers, tc.wantTriggers, tc.wantTestTriggers)
			}
			if opener := got["opener-cue"]; !reflect.DeepEqual(opener.Triggers, []string{"Opener.fseq"}) {
				t.Errorf("opener-cue triggers = %#v, want its own file", opener.Triggers)
			}
			assertRoundTripRevisionAgrees(t, catalog)
		})
	}
}

func mustEncodePlaylist(t *testing.T, p config.ShowPlaylistPayload) string {
	t.Helper()
	raw, err := config.EncodeShowPlaylistPayload(p)
	if err != nil {
		t.Fatalf("encode show.playlist payload: %v", err)
	}
	return raw
}
