package resolume

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/pkg/resolumecomp"
)

const (
	testGroupOne   ObjectID = 4000000000001
	testGroupTwo   ObjectID = 4000000000002
	testLayerThree ObjectID = 3000000000003
	testLayerFour  ObjectID = 3000000000004
	testColumnTwo  ObjectID = 5000000000002
	testColumnDk2  ObjectID = 5000000000101
	testClipOld    ObjectID = 6000000000050
	testClipOther  ObjectID = 6000000000060
)

// groupFixture has layers One and Two (clips in column 1) and Three (empty
// there) in group 1, and layer Four, which has its own column 1 clip, in group 2.
func groupFixture(t *testing.T, now *time.Time) (*ActionDispatcher, *fakeArena) {
	t.Helper()
	g := func(i int) *int { return &i }
	deck1, deck2 := testDeckOne.String(), testDeckTwo.String()
	comp := &resolumecomp.Composition{
		Name:        "group fixture",
		WrittenBy:   resolumecomp.WrittenBy{Product: "Resolume Arena", Major: 7, Minor: 23, Micro: 2, Revision: 1},
		Decks:       []resolumecomp.Deck{{ID: deck1, Name: "Deck One"}, {ID: deck2, Name: "Deck Two"}},
		LayerGroups: []resolumecomp.LayerGroup{{ID: testGroupOne.String()}, {ID: testGroupTwo.String(), Index: 1}},
		Layers: []resolumecomp.Layer{
			{ID: testLayerOne.String(), Index: 0, Name: "One", LayerGroupIndex: g(0)},
			{ID: testLayerTwo.String(), Index: 1, Name: "Two", LayerGroupIndex: g(0)},
			{ID: testLayerThree.String(), Index: 2, Name: "Three", LayerGroupIndex: g(0)},
			{ID: testLayerFour.String(), Index: 3, Name: "Four", LayerGroupIndex: g(1)},
		},
		Columns: []resolumecomp.Column{
			{ID: testColumnOne.String(), DeckID: deck1, Index: 0},
			{ID: testColumnTwo.String(), DeckID: deck1, Index: 1},
			{ID: testColumnDk2.String(), DeckID: deck2, Index: 0},
		},
		Clips: []resolumecomp.Clip{
			{ID: testClipA.String(), DeckID: deck1, LayerIndex: 0, ColumnIndex: 0, Name: "A"},
			{ID: testClipB.String(), DeckID: deck1, LayerIndex: 1, ColumnIndex: 0, Name: "B"},
			{ID: testClipOther.String(), DeckID: deck1, LayerIndex: 3, ColumnIndex: 0, Name: "Other"},
			{ID: testClipC.String(), DeckID: deck2, LayerIndex: 0, ColumnIndex: 0, Name: "C"},
		},
		PersistentClips: []resolumecomp.Clip{{ID: testPersistA.String(), LayerIndex: 2, ColumnIndex: 1, Name: "Logo"}},
	}
	arena := newFakeArena(now)
	arena.failStatus = map[string]int{}
	arena.decks[testDeckTwo] = &faDeck{name: "Deck Two"}
	for i, id := range []ObjectID{testLayerOne, testLayerTwo, testLayerThree, testLayerFour} {
		arena.layers[id] = &faLayer{bypassedParamID: ParameterID(9000 + 2*i), masterParamID: ParameterID(9001 + 2*i), master: 1, activeClip: idPtr(testClipOld)}
	}
	for clip, layer := range map[ObjectID]ObjectID{testClipA: testLayerOne, testClipB: testLayerTwo, testPersistA: testLayerThree, testClipOther: testLayerFour} {
		arena.clips[clip] = &faClip{connected: "Disconnected", ownerLayer: layer}
	}
	return newTestActionDispatcherWithComposition(t, arena, now, identifiedSnapshot(*now), comp), arena
}

func dispatchGroup(t *testing.T, d *ActionDispatcher, name ActionName, p ActionParams, want ActionOutcomeState) ActionOutcome {
	t.Helper()
	out, err := d.Dispatch(context.Background(), name, p)
	if err != nil {
		t.Fatalf("Dispatch error = %v", err)
	}
	if out.State != want {
		t.Fatalf("State = %q, want %q (reason: %s)", out.State, want, out.Reason)
	}
	return out
}

func requireWrites(t *testing.T, a *fakeArena, want ...string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	var got []string
	for _, r := range a.requests {
		if !strings.HasPrefix(r, "GET ") {
			got = append(got, strings.TrimPrefix(r, "POST /api/v1/composition/"))
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("writes = %v, want %v", got, want)
	}
}

func clearOf(id ObjectID) string   { return "layers/by-id/" + id.String() + "/clear" }
func connectOf(id ObjectID) string { return "clips/by-id/" + id.String() + "/connect" }

var launchGroupOne = ActionParams{GroupID: testGroupOne, ColumnID: testColumnOne}

func TestLaunchGroupColumnConnectsClipsAndClearsEmptySlots(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.layers[testLayerThree].hasTransition = true
	arena.layers[testLayerThree].transitionSecs = 4
	arena.layers[testLayerThree].pendingClearDelay = 4 * time.Second // longer than a launch's own deadline

	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
	if !out.ConfirmedAt.After(out.DispatchedAt) {
		t.Errorf("ConfirmedAt %s is not after DispatchedAt %s", out.ConfirmedAt, out.DispatchedAt)
	}
	requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB), clearOf(testLayerThree))
	if got := arena.layers[testLayerFour].activeClip; got == nil || *got != testClipOld {
		t.Errorf("layer outside the group changed: active clip = %v", got)
	}

	record := d.collector.RecoveryRecord()
	if e := findRecoveryEntry(t, record, "One"); e.State != RecoveryLayerClip || e.ClipID != testClipA {
		t.Errorf("recovery for One = %+v, want clip A", e)
	}
	if e := findRecoveryEntry(t, record, "Three"); e.State != RecoveryLayerDark {
		t.Errorf("recovery for Three = %+v, want dark", e)
	}
	if e := findRecoveryEntry(t, record, "Four"); e.State != RecoveryLayerUnknown {
		t.Errorf("recovery for Four = %+v, want untouched", e)
	}
}

// A persistent clip fills its column on every deck, so its slot is not empty.
func TestLaunchGroupColumnLaunchesAPersistentClip(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	dispatchGroup(t, d, ActionLaunchGroupColumn, ActionParams{GroupID: testGroupOne, ColumnID: testColumnTwo}, ActionConfirmed)
	requireWrites(t, arena, clearOf(testLayerOne), clearOf(testLayerTwo), connectOf(testPersistA))
}

func TestLaunchGroupColumnLeavesLayersThatIgnoreColumnTriggers(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.layers[testLayerThree].ignoreColumnTrigger = true
	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
	requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB))
	if !strings.Contains(out.Reason, `"Three"`) {
		t.Errorf("Reason = %q, want it to name the layer left alone", out.Reason)
	}

	arena.layers[testLayerOne].ignoreColumnTrigger = true
	arena.layers[testLayerTwo].ignoreColumnTrigger = true
	arena.requests = nil
	dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionRefused)
	requireWrites(t, arena)
}

func TestLaunchGroupColumnUnconfirmedWhenOneLayerDoesNotFollow(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.layers[testLayerThree].pendingClearDelay = time.Hour
	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionUnconfirmed)
	if !strings.Contains(out.Reason, `"Three"`) {
		t.Errorf("Reason = %q, want it to name layer Three", out.Reason)
	}
	if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), "One"); e.State != RecoveryLayerUnknown {
		t.Errorf("an unconfirmed launch recorded %+v", e)
	}
}

func TestLaunchGroupColumnAlreadyPlayingIsUnconfirmable(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.clips[testClipA].connected, arena.clips[testClipB].connected = "Connected", "Connected"
	arena.layers[testLayerOne].activeClip = idPtr(testClipA)
	arena.layers[testLayerTwo].activeClip = idPtr(testClipB)
	arena.layers[testLayerThree].activeClip = nil
	dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionUnconfirmable)
	requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB), clearOf(testLayerThree))
}

func TestLaunchGroupColumnNamesAFailedLayerAndSendsTheRest(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.failStatus["POST /api/v1/composition/"+connectOf(testClipA)] = http.StatusNotFound
	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionFailed)
	if !strings.Contains(out.Reason, `"One"`) || strings.Contains(out.Reason, `"Two"`) || !strings.Contains(out.Reason, "404") {
		t.Errorf("Reason = %q, want layer One and its 404 only", out.Reason)
	}
	requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB), clearOf(testLayerThree))
}

func TestLaunchGroupColumnRefusalsSendNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		params ActionParams
		spoil  func(*fakeArena)
	}{
		"deck not selected": {params: ActionParams{GroupID: testGroupOne, ColumnID: testColumnDk2}},
		"unknown group":     {params: ActionParams{GroupID: 1, ColumnID: testColumnOne}},
		"unknown column":    {params: ActionParams{GroupID: testGroupOne, ColumnID: 1}},
		"unreadable layer": {params: launchGroupOne, spoil: func(a *fakeArena) {
			a.failStatus["GET /api/v1/composition/layers/by-id/"+testLayerTwo.String()] = http.StatusInternalServerError
		}},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			if tt.spoil != nil {
				tt.spoil(arena)
			}
			out := dispatchGroup(t, d, ActionLaunchGroupColumn, tt.params, ActionRefused)
			if out.Reason == "" {
				t.Error("Reason is empty")
			}
			requireWrites(t, arena)
		})
	}
}

func TestClearGroupClearsOnlyItsOwnLayers(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionConfirmed)
	requireWrites(t, arena, clearOf(testLayerOne), clearOf(testLayerTwo), clearOf(testLayerThree))
	if arena.layers[testLayerFour].activeClip == nil {
		t.Error("the layer outside the group was cleared")
	}
	record := d.collector.RecoveryRecord()
	if e := findRecoveryEntry(t, record, "Two"); e.State != RecoveryLayerDark {
		t.Errorf("recovery for Two = %+v, want dark", e)
	}
	if e := findRecoveryEntry(t, record, "Four"); e.State != RecoveryLayerUnknown {
		t.Errorf("recovery for Four = %+v, want untouched", e)
	}
}

func TestClearGroupOutcomes(t *testing.T) {
	layerGet := "GET /api/v1/composition/layers/by-id/" + testLayerOne.String()
	for name, tt := range map[string]struct {
		setup func(*fakeArena)
		want  ActionOutcomeState
		names string
	}{
		"already clear": {func(a *fakeArena) {
			for _, l := range a.layers {
				l.activeClip = nil
			}
		}, ActionUnconfirmable, ""},
		"never clears":     {func(a *fakeArena) { a.layers[testLayerTwo].pendingClearDelay = time.Hour }, ActionUnconfirmed, `"Two"`},
		"one clear fails":  {func(a *fakeArena) { a.failStatus["POST /api/v1/composition/"+clearOf(testLayerOne)] = 500 }, ActionFailed, `"One"`},
		"baseline failure": {func(a *fakeArena) { a.failStatus[layerGet] = 500 }, ActionUnconfirmable, "was sent"},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			tt.setup(arena)
			out := dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, tt.want)
			if !strings.Contains(out.Reason, tt.names) {
				t.Errorf("Reason = %q, want it to contain %q", out.Reason, tt.names)
			}
			requireWrites(t, arena, clearOf(testLayerOne), clearOf(testLayerTwo), clearOf(testLayerThree))
		})
	}
}

func TestClearGroupUnknownGroupIsRefused(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: 1}, ActionRefused)
	requireWrites(t, arena)
}

// Reads stamped at the send instant prove nothing about what followed it.
func TestGroupActionsIgnoreEvidenceNotAfterTheSend(t *testing.T) {
	for _, name := range []ActionName{ActionLaunchGroupColumn, ActionClearGroup} {
		now := time.Now()
		d, _ := groupFixture(t, &now)
		frozen, polls := now, 0
		d.now = func() time.Time { return frozen }
		d.sleep = func(time.Duration) { polls++; frozen = frozen.Add(time.Nanosecond) }
		dispatchGroup(t, d, name, launchGroupOne, ActionConfirmed)
		if polls == 0 {
			t.Errorf("%s confirmed from a read made at the send instant", name)
		}
	}
}

// One request that never answers must not stop the others from being sent.
func TestClearGroupSendsPastAHungLayer(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	slots := []groupSlot{{layerID: testLayerOne, label: "One"}, {layerID: testLayerTwo, label: "Two"}}
	d.collector.client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, testLayerOne.String()) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_, bad := d.writeSlots(ctx, d.openWindow(), ActionClearGroup, "The layer group clear", slots)
	if bad == nil || bad.State != ActionUnconfirmed || !strings.Contains(bad.Reason, `"One"`) {
		t.Fatalf("outcome = %+v, want unconfirmed naming One", bad)
	}
	requireWrites(t, arena, clearOf(testLayerTwo))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
