package assetsync

import (
	"context"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/pkg/capability"
)

func TestCueCatalogRevisionWithATestOnlyCueIsUnchanged(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	declareNode(t, st, "audio-01")
	advertiseCaps(t, st, "audio-01", capability.Set{{ID: capability.CueTestTriggers, Version: 1}})
	putShow(t, st, "halloween-2026", "Halloween 2026")
	putAudioNode(t, st, "audio-01")
	for _, id := range []string{"thriller", "new-song"} {
		putCue(t, st, id, "halloween-2026", config.ShowCuePayload{
			Name:    id,
			Outputs: config.ShowCueOutputs{Audio: &config.ShowCueAudioOutput{Asset: id + "-audio"}},
		})
	}
	putPlaylist(t, st, "main", simplePlaylist("halloween-2026", "thriller"))
	putActiveShow(t, st, "halloween-2026")
	payload, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "halloween-2026", Entries: []config.SequenceTestEntry{{SequenceFilename: "NewSong.fseq", Cue: "new-song"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	putConfigRev(t, st, config.ShowSequenceTestConfigKind, "halloween-2026", 1, payload)
	active, err := ResolveActiveShow(ctx, st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}

	got, err := ResolveCueCatalog(ctx, st, active, "audio-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	const want = "d1294e0645dbf835eaea3845e69c1584ce9092fddcc1637f4c61e511f31dfe1e"
	if got.Revision != want || len(got.Entries) != 2 {
		t.Fatalf("revision = %s with %d entries, want %s with 2", got.Revision, len(got.Entries), want)
	}
}

func TestCueCatalogReadinessEntriesKeepAnAnnouncementAlsoMappedForTesting(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	declareNode(t, st, "audio-01")
	advertiseCaps(t, st, "audio-01", capability.Set{{ID: capability.CueTestTriggers, Version: 1}})
	putShow(t, st, "halloween-2026", "Halloween 2026")
	putAudioNode(t, st, "audio-01")
	putCue(t, st, "welcome", "halloween-2026", config.ShowCuePayload{
		Name: "Welcome",
		Outputs: config.ShowCueOutputs{
			Audio:        &config.ShowCueAudioOutput{Asset: "welcome-audio"},
			Announcement: &config.ShowCueAnnouncementOutput{Policy: config.ShowCueAnnouncementPolicyMix},
		},
	})
	putActiveShow(t, st, "halloween-2026")
	payload, err := config.EncodeSequenceTestPayload(config.SequenceTestPayload{
		Show: "halloween-2026", Entries: []config.SequenceTestEntry{{SequenceFilename: "Welcome.fseq", Cue: "welcome"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	putConfigRev(t, st, config.ShowSequenceTestConfigKind, "halloween-2026", 1, payload)
	active, err := ResolveActiveShow(ctx, st)
	if err != nil {
		t.Fatalf("ResolveActiveShow: %v", err)
	}

	got, err := ResolveCueCatalog(ctx, st, active, "audio-01")
	if err != nil {
		t.Fatalf("ResolveCueCatalog: %v", err)
	}
	if len(got.ReadinessEntries()) != 1 || !got.HasReadinessOutput() {
		t.Fatalf("ReadinessEntries = %+v, want the announcement", got.ReadinessEntries())
	}
}
