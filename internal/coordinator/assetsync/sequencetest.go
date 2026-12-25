package assetsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
)

// Night session states in which no night is open (the api package's own
// nightStateInactive and nightStateStopped).
const (
	nightSessionStateInactive = "inactive"
	nightSessionStateStopped  = "stopped"
)

// NightSessionOpen reports whether a night session exists that has not
// stopped. Sequence testing (ADR-067) is off while one does.
func NightSessionOpen(ctx context.Context, st *store.Store) (bool, error) {
	open, _, err := CurrentNightSession(ctx, st)
	return open, err
}

// CurrentNightSession is [NightSessionOpen] plus the id of the session that
// answer came from, empty when no session has ever existed.
func CurrentNightSession(ctx context.Context, st *store.Store) (open bool, sessionID string, err error) {
	rec, ok, err := st.GetCurrentNightSession(ctx)
	if err != nil {
		return false, "", fmt.Errorf("get current night session: %w", err)
	}
	if !ok {
		return false, "", nil
	}
	return rec.State != nightSessionStateInactive && rec.State != nightSessionStateStopped, rec.ID, nil
}

// SequenceTestingEnabled reports whether showID's test mappings run now.
func SequenceTestingEnabled(ctx context.Context, st *store.Store) (bool, error) {
	open, err := NightSessionOpen(ctx, st)
	return !open, err
}

// SequenceTestMappings returns showID's stored test mappings as filename ->
// Cue, empty when none are saved. It does not check the night gate.
func SequenceTestMappings(ctx context.Context, st *store.Store, showID string) (map[string]string, error) {
	obj, err := st.GetConfigObject(ctx, config.ShowSequenceTestConfigKind, showID)
	if errors.Is(err, store.ErrConfigObjectNotFound) || (err == nil && obj.CurrentRevision == 0) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get show.sequencetest %q: %w", showID, err)
	}
	rev, err := st.GetConfigRevision(ctx, config.ShowSequenceTestConfigKind, showID, obj.CurrentRevision)
	if err != nil {
		return nil, fmt.Errorf("read show.sequencetest %q revision %d: %w", showID, obj.CurrentRevision, err)
	}
	var p config.SequenceTestPayload
	if err := json.Unmarshal([]byte(rev.PayloadJSON), &p); err != nil {
		return nil, fmt.Errorf("decode show.sequencetest %q: %w", showID, err)
	}
	out := make(map[string]string, len(p.Entries))
	for _, e := range p.Entries {
		out[e.SequenceFilename] = e.Cue
	}
	return out, nil
}

// sequenceTestTriggers returns Cue -> mapped filenames for showID, empty for a
// node that does not advertise [capability.CueTestTriggers]. Nodes gate the night.
func sequenceTestTriggers(ctx context.Context, st *store.Store, showID, nodeID string) (map[string][]string, error) {
	rec, err := st.GetNode(ctx, nodeID)
	if errors.Is(err, store.ErrNodeNotFound) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get node %q: %w", nodeID, err)
	}
	if rec.Hello == nil {
		return map[string][]string{}, nil
	}
	if _, ok := rec.Hello.Capabilities.Lookup(capability.CueTestTriggers); !ok {
		return map[string][]string{}, nil
	}
	mappings, err := SequenceTestMappings(ctx, st, showID)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(mappings))
	for filename, cue := range mappings {
		out[cue] = append(out[cue], filename)
	}
	return out, nil
}

// sortedTestTriggers sorts filenames, nil when empty so the field is omitted.
func sortedTestTriggers(filenames []string) []string {
	if len(filenames) == 0 {
		return nil
	}
	out := slices.Clone(filenames)
	slices.Sort(out)
	return slices.Compact(out)
}

// PlaylistSequenceFilenameClaims returns filename -> the Cues showID's FPP
// playlist entries play for it, the claims a test mapping may not contradict.
func PlaylistSequenceFilenameClaims(ctx context.Context, st *store.Store, showID string) (map[string][]string, error) {
	seeds, err := cueSequenceFilenameTriggerSeeds(ctx, st, showID)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for cue, filenames := range seeds {
		for _, f := range filenames {
			out[f] = append(out[f], cue)
		}
	}
	return out, nil
}

// RenderSequenceFilenameClaims returns filename -> the Cues whose render
// output is that file on some surfaced node of showID. Only Cues that reach a
// node count: playlist-referenced, announcement, or one of mappedCues.
func RenderSequenceFilenameClaims(ctx context.Context, st *store.Store, showID string, mappedCues []string) (map[string][]string, error) {
	reaches, err := referencedCueIDs(ctx, st, showID)
	if err != nil {
		return nil, err
	}
	for _, id := range mappedCues {
		reaches[id] = true
	}

	cueObjs, err := st.ListConfigObjects(ctx, config.ShowCueConfigKind)
	if err != nil {
		return nil, fmt.Errorf("list show.cue objects: %w", err)
	}
	renders := map[string]string{} // Cue -> render sequence
	for _, obj := range cueObjs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := st.GetConfigRevision(ctx, config.ShowCueConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, fmt.Errorf("read show.cue %q revision %d: %w", obj.ID, obj.CurrentRevision, err)
		}
		payload, verr := config.DecodeShowCuePayload(rev.PayloadJSON, alwaysTrue, alwaysTrue, nil)
		if verr != nil {
			return nil, fmt.Errorf("decode stored show.cue %q: %s", obj.ID, verr.Detail)
		}
		if payload.Show != showID || payload.Outputs.Render == nil {
			continue
		}
		if reaches[obj.ID] || payload.Outputs.Announcement != nil {
			renders[obj.ID] = payload.Outputs.Render.Sequence
		}
	}

	nodes, err := surfaceNodeIDs(ctx, st, showID)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, nodeID := range nodes {
		expected, err := ExpectedAssetsForNode(ctx, st, showID, nodeID)
		if err != nil {
			return nil, err
		}
		bySequence := map[string][]ExpectedAsset{}
		for _, a := range expected.Assets {
			bySequence[a.SequenceID] = append(bySequence[a.SequenceID], a)
		}
		for cue, sequence := range renders {
			if filename, _ := resolveAssetFor(bySequence, sequence, "fseq"); filename != "" {
				out[filename] = append(out[filename], cue)
			}
		}
	}
	for filename, cues := range out {
		slices.Sort(cues)
		out[filename] = slices.Compact(cues)
	}
	return out, nil
}

// SequenceTestUncheckedWarning is the readiness message when the check cannot read.
const SequenceTestUncheckedWarning = "The saved test sequences could not be checked. Run readiness again."

// SequenceTestClaimWarnings returns one operator message per file in showID's
// saved test list that another Cue now plays or renders.
func SequenceTestClaimWarnings(ctx context.Context, st *store.Store, showID string) ([]string, error) {
	mappings, err := SequenceTestMappings(ctx, st, showID)
	if err != nil || len(mappings) == 0 {
		return nil, err
	}
	playlist, err := PlaylistSequenceFilenameClaims(ctx, st, showID)
	if err != nil {
		return nil, err
	}
	render, err := RenderSequenceFilenameClaims(ctx, st, showID, slices.Collect(maps.Values(mappings)))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, filename := range slices.Sorted(maps.Keys(mappings)) {
		if other, claimed := config.SequenceTestOtherCue(playlist, filename, mappings[filename]); claimed {
			out = append(out, fmt.Sprintf("A playlist of this show plays %s for cue %s. Change or remove the row for %s on the Sequence testing page.", filename, other, filename))
		} else if other, claimed := config.SequenceTestOtherCue(render, filename, mappings[filename]); claimed {
			out = append(out, fmt.Sprintf("Cue %s renders %s. Change or remove the row for %s on the Sequence testing page.", other, filename, filename))
		}
	}
	return out, nil
}
