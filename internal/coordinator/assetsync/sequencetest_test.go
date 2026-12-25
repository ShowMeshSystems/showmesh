package assetsync

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
)

func TestCueCatalogCarriesTestTriggersWhetherOrNotANightIsOpen(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	declareNode(t, st, "audio-01")
	advertiseCaps(t, st, "audio-01", capability.Set{{ID: capability.CueTestTriggers, Version: 1}})
	putShow(t, st, "halloween-2026", "Halloween 2026")
	putAudioNode(t, st, "audio-01")
	putCue(t, st, "thriller", "halloween-2026", config.ShowCuePayload{
		Name:    "Thriller",
		Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "thriller-audio"}, LTC: &config.ShowCueLTCOutput{}},
	})
	putCue(t, st, "new-song", "halloween-2026", config.ShowCuePayload{
		Name:    "New song",
		Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "new-song-audio"}, LTC: &config.ShowCueLTCOutput{}},
	})
	putPlaylist(t, st, "main", simplePlaylist("halloween-2026", "thriller"))
	putActiveShow(t, st, "halloween-2026")
	active, err := ResolveActiveShow(ctx, st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}
	before, err := ResolveCueCatalog(ctx, st, active, "audio-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}

	payload, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "halloween-2026", Entries: []config.SequenceTestEntry{{SequenceFilename: "NewSong.fseq", Cue: "new-song"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	putConfigRev(t, st, config.ShowSequenceTestConfigKind, "halloween-2026", 1, payload)

	day, err := ResolveCueCatalog(ctx, st, active, "audio-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	idx := slices.IndexFunc(day.Entries, func(e cuecatalog.Entry) bool { return e.CueID == "new-song" })
	if idx < 0 {
		t.Fatalf("entries = %+v, want new-song included by its test mapping", day.Entries)
	}
	if got := day.Entries[idx].TestTriggers; !slices.Equal(got, []string{"NewSong.fseq"}) {
		t.Fatalf("new-song TestTriggers = %v, want [NewSong.fseq]", got)
	}
	if slices.Contains(day.Entries[idx].Triggers, "NewSong.fseq") {
		t.Fatalf("new-song Triggers = %v, want the test filename kept out of Triggers", day.Entries[idx].Triggers)
	}
	if len(day.Conflicts) != 0 {
		t.Fatalf("Conflicts = %+v, want none: a test cue plays instead of a playlist entry", day.Conflicts)
	}
	if day.Revision == before.Revision {
		t.Fatal("catalog revision did not change when a test mapping was added")
	}

	if err := st.CreateNightSession(ctx, store.NightSessionRecord{ID: "night-1", State: "preshow", StateEnteredAt: time.Unix(2000, 0).UTC()}, time.Unix(2000, 0).UTC()); err != nil {
		t.Fatalf("create night session: %v", err)
	}
	night, err := ResolveCueCatalog(ctx, st, active, "audio-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	if night.Revision != day.Revision {
		t.Fatal("catalog revision changed when the night session opened, want it unchanged")
	}

	if err := st.UpdateNightSession(ctx, store.NightSessionRecord{ID: "night-1", State: "stopped", StateEnteredAt: time.Unix(3000, 0).UTC()}, time.Unix(3000, 0).UTC()); err != nil {
		t.Fatalf("stop night session: %v", err)
	}
	stopped, err := ResolveCueCatalog(ctx, st, active, "audio-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	if stopped.Revision != day.Revision {
		t.Fatal("catalog revision changed when the night session stopped, want it unchanged")
	}
}

func TestCueCatalogWithoutTestMappingsOmitsTestTriggersOnTheWire(t *testing.T) {
	raw, err := json.Marshal(cuecatalog.Entry{CueID: "c", Triggers: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "testTriggers") {
		t.Fatalf("entry JSON = %s, want no testTriggers key so older agents compute the same revision", raw)
	}
}

func advertiseCaps(t *testing.T, st *store.Store, nodeID string, caps capability.Set) {
	t.Helper()
	if err := st.UpsertHello(context.Background(), nodeID, store.HelloRecord{Capabilities: caps, Provenance: store.ProvenanceAgentReport}); err != nil {
		t.Fatalf("upsert hello %q: %v", nodeID, err)
	}
}

func TestCueCatalogForANodeWithoutTheCapabilityIgnoresTestMappings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hello bool
	}{{"no hello", false}, {"old agent hello", true}} {
		t.Run(tc.name, func(t *testing.T) {
			st := openTestStore(t)
			ctx := context.Background()
			declareNode(t, st, "audio-01")
			if tc.hello {
				advertiseCaps(t, st, "audio-01", capability.Set{{ID: "process.supervise", Version: 1}})
			}
			putShow(t, st, "halloween-2026", "Halloween 2026")
			putAudioNode(t, st, "audio-01")
			putCue(t, st, "thriller", "halloween-2026", config.ShowCuePayload{
				Name:    "Thriller",
				Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "thriller-audio"}, LTC: &config.ShowCueLTCOutput{}},
			})
			putCue(t, st, "new-song", "halloween-2026", config.ShowCuePayload{
				Name:    "New song",
				Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: "new-song-audio"}, LTC: &config.ShowCueLTCOutput{}},
			})
			putPlaylist(t, st, "main", simplePlaylist("halloween-2026", "thriller"))
			putActiveShow(t, st, "halloween-2026")
			active, err := ResolveActiveShow(ctx, st)
			if err != nil {
				t.Fatalf("ResolveActiveShow: %v", err)
			}
			before, err := ResolveCueCatalog(ctx, st, active, "audio-01")
			if err != nil {
				t.Fatalf("ResolveCueCatalog: %v", err)
			}

			payload, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
				Show: "halloween-2026", Entries: []config.SequenceTestEntry{
					{SequenceFilename: "NewSong.fseq", Cue: "new-song"},
					{SequenceFilename: "ThrillerAlt.fseq", Cue: "thriller"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			putConfigRev(t, st, config.ShowSequenceTestConfigKind, "halloween-2026", 1, payload)

			after, err := ResolveCueCatalog(ctx, st, active, "audio-01")
			if err != nil {
				t.Fatalf("ResolveCueCatalog: %v", err)
			}
			if after.Revision != before.Revision {
				t.Fatalf("revision = %s, want %s: a node without cue.testtriggers must get the catalog it had before", after.Revision, before.Revision)
			}
			for _, e := range after.Entries {
				if e.CueID == "new-song" || len(e.TestTriggers) != 0 {
					t.Fatalf("entries = %+v, want no test-only Cue and no testTriggers", after.Entries)
				}
			}
		})
	}
}

func TestRenderSequenceFilenameClaimsFollowCuesThatReachANode(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	putShow(t, st, "halloween-2026", "Halloween 2026")
	declareNode(t, st, "render-01")
	declareNode(t, st, "render-02")
	putSurface(t, st, "roof", "halloween-2026", "render-01")
	putSurface(t, st, "garage", "halloween-2026", "render-02")
	render := func(id, sequence string) {
		putCue(t, st, id, "halloween-2026", config.ShowCuePayload{
			Name: id, Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: sequence}},
		})
	}
	render("thriller", "thriller")
	render("draft", "draft")
	render("mapped", "mapped")
	duck := -12.0
	putCue(t, st, "announce", "halloween-2026", config.ShowCuePayload{
		Name: "announce",
		Outputs: config.ShowCueOutputs{
			Render:       &config.ShowCueRenderOutput{Sequence: "announce"},
			Audio:        &config.ShowCueAudioOutput{Asset: "announce-audio"},
			Announcement: &config.ShowCueAnnouncementOutput{Policy: "duck", DuckGainDb: &duck},
		},
	})
	createAsset(t, st, "halloween-2026", "announce", store.AssetTargetKindShow, "", "h4", "Announce.fseq")
	putPlaylist(t, st, "main", simplePlaylist("halloween-2026", "thriller"))
	createAsset(t, st, "halloween-2026", "thriller", store.AssetTargetKindNode, "render-02", "h1", "Thriller.fseq")
	createAsset(t, st, "halloween-2026", "draft", store.AssetTargetKindShow, "", "h2", "Draft.fseq")
	createAsset(t, st, "halloween-2026", "mapped", store.AssetTargetKindShow, "", "h3", "Mapped.fseq")

	claims, err := RenderSequenceFilenameClaims(ctx, st, "halloween-2026", []string{"mapped"})
	if err != nil {
		t.Fatalf("RenderSequenceFilenameClaims: %v", err)
	}
	if !slices.Equal(claims["Thriller.fseq"], []string{"thriller"}) {
		t.Fatalf("claims = %v, want the node-targeted file claimed by thriller", claims)
	}
	if !slices.Equal(claims["Mapped.fseq"], []string{"mapped"}) {
		t.Fatalf("claims = %v, want the mapped Cue's render file claimed", claims)
	}
	if !slices.Equal(claims["Announce.fseq"], []string{"announce"}) {
		t.Fatalf("claims = %v, want the unreferenced announcement Cue's render file claimed", claims)
	}
	if _, ok := claims["Draft.fseq"]; ok {
		t.Fatalf("claims = %v, want a draft Cue to claim nothing", claims)
	}
}

// Each change below happens after the test list was saved clean.
func TestSequenceTestClaimWarningsFollowChangesMadeAfterTheSave(t *testing.T) {
	const show = "halloween-2026"
	warning := []string{"Cue other renders Other.fseq. Change or remove the row for Other.fseq on the Sequence testing page."}
	render := func(t *testing.T, st *store.Store, sequence string) {
		putCue(t, st, "other", show, config.ShowCuePayload{
			Name: "Other", Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: sequence}},
		})
	}
	inPlaylist := func(t *testing.T, st *store.Store) {
		putPlaylist(t, st, "main", simplePlaylist(show, "other"))
	}
	surface := func(t *testing.T, st *store.Store) { putSurface(t, st, "roof", show, "render-01") }
	upload := func(t *testing.T, st *store.Store) {
		createAsset(t, st, show, "other", store.AssetTargetKindShow, "", "h1", "Other.fseq")
	}
	for _, tc := range []struct {
		name          string
		before, after func(t *testing.T, st *store.Store)
		want          []string
	}{
		{"draft cue joins a playlist", func(t *testing.T, st *store.Store) {
			render(t, st, "other")
			surface(t, st)
			upload(t, st)
		}, inPlaylist, warning},
		{"render sequence changes", func(t *testing.T, st *store.Store) {
			render(t, st, "unused")
			inPlaylist(t, st)
			surface(t, st)
			upload(t, st)
		}, func(t *testing.T, st *store.Store) {
			raw, err := config.EncodeShowCuePayload(config.ShowCuePayload{
				Show: show, Name: "Other", Outputs: config.ShowCueOutputs{Render: &config.ShowCueRenderOutput{Sequence: "other"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			putConfigRev(t, st, config.ShowCueConfigKind, "other", 2, raw)
		}, warning},
		{"fseq uploaded later", func(t *testing.T, st *store.Store) {
			render(t, st, "other")
			inPlaylist(t, st)
			surface(t, st)
		}, upload, warning},
		{"surface added", func(t *testing.T, st *store.Store) {
			render(t, st, "other")
			inPlaylist(t, st)
			upload(t, st)
		}, surface, warning},
		{"playlist plays the file for another cue", func(t *testing.T, st *store.Store) {
			render(t, st, "other")
		}, func(t *testing.T, st *store.Store) {
			p := simplePlaylist(show, "other")
			p.Entries[0].FPP.ExpectedSequenceFilename = "Other.fseq"
			putPlaylist(t, st, "main", p)
		}, []string{"A playlist of this show plays Other.fseq for cue other. Change or remove the row for Other.fseq on the Sequence testing page."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := openTestStore(t)
			ctx := context.Background()
			putShow(t, st, show, "Halloween 2026")
			declareNode(t, st, "render-01")
			tc.before(t, st)
			payload, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
				Show: show, Entries: []config.SequenceTestEntry{{SequenceFilename: "Other.fseq", Cue: "mapped"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			putConfigRev(t, st, config.ShowSequenceTestConfigKind, show, 1, payload)

			got, err := SequenceTestClaimWarnings(ctx, st, show)
			if err != nil || len(got) != 0 {
				t.Fatalf("before the change: warnings = %q, err = %v; want none", got, err)
			}
			tc.after(t, st)
			got, err = SequenceTestClaimWarnings(ctx, st, show)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("after the change: warnings = %q, err = %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestSequenceTestClaimWarningsWithNoSavedListIsEmpty(t *testing.T) {
	st := openTestStore(t)
	putShow(t, st, "halloween-2026", "Halloween 2026")
	got, err := SequenceTestClaimWarnings(context.Background(), st, "halloween-2026")
	if err != nil || len(got) != 0 {
		t.Fatalf("warnings = %q, err = %v; want none", got, err)
	}
}
