package resolume

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/sendsignal"
	"github.com/showmeshsystems/showmesh/pkg/resolumecomp"
)

const (
	testGroupOne   ObjectID = 4000000000001
	testGroupTwo   ObjectID = 4000000000002
	testGroupEmpty ObjectID = 4000000000003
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
		LayerGroups: []resolumecomp.LayerGroup{{ID: testGroupOne.String()}, {ID: testGroupTwo.String(), Index: 1}, {ID: testGroupEmpty.String(), Index: 2}},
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
	arena.layers[testLayerOne].slots = []string{slotJSON(testClipA, "Disconnected", "Layer Determined"), emptySlot}
	arena.layers[testLayerTwo].slots = []string{slotJSON(testClipB, "Disconnected", "Off"), emptySlot}
	arena.layers[testLayerThree].slots = []string{emptySlot, slotJSON(testPersistA, "Disconnected", "Off")}
	arena.layers[testLayerFour].slots = []string{slotJSON(testClipOther, "Disconnected", "Off"), emptySlot}
	for _, l := range arena.layers {
		l.ignoreTrigger = triggerOff
	}
	arena.groups = map[ObjectID]string{
		testGroupOne:   groupJSON(triggerOff, testLayerOne, testLayerTwo, testLayerThree),
		testGroupTwo:   groupJSON(triggerOff, testLayerFour),
		testGroupEmpty: groupJSON(triggerOff),
	}
	return newTestActionDispatcherWithComposition(t, arena, now, identifiedSnapshot(*now), comp), arena
}

const (
	triggerOff = `{"id":1,"value":false}`
	triggerOn  = `{"id":1,"value":true}`
)

var emptySlot = slotJSON(6000000000999, "Empty", "Layer Determined")

func slotJSON(id ObjectID, connected, ignore string) string {
	return fmt.Sprintf(`{"id":%d,"connected":{"id":1,"value":%q},"ignorecolumntrigger":{"id":2,"value":%q}}`, int64(id), connected, ignore)
}

func groupJSON(ignore string, layers ...ObjectID) string {
	parts := make([]string, len(layers))
	for i, id := range layers {
		parts[i] = fmt.Sprintf(`{"id":%d,"name":{"id":3,"value":"Live %d"}}`, int64(id), i+1)
	}
	return fmt.Sprintf(`{"id":1,"ignorecolumntrigger":%s,"layers":[%s]}`, ignore, strings.Join(parts, ","))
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

func clearOf(id ObjectID) string      { return "layers/by-id/" + id.String() + "/clear" }
func clearGroupOf(id ObjectID) string { return "layergroups/by-id/" + id.String() + "/clear" }
func connectOf(id ObjectID) string    { return "clips/by-id/" + id.String() + "/connect" }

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
	arena.layers[testLayerThree].ignoreTrigger = triggerOn
	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
	requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB))
	if !strings.Contains(out.Reason, `"Three"`) {
		t.Errorf("Reason = %q, want it to name the layer left alone", out.Reason)
	}

	arena.layers[testLayerOne].ignoreTrigger = triggerOn
	arena.layers[testLayerTwo].ignoreTrigger = triggerOn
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
	layerGet := "GET /api/v1/composition/layers/by-id/" + testLayerTwo.String()
	for name, tt := range map[string]struct {
		params ActionParams
		spoil  func(*fakeArena)
		says   string
	}{
		"deck not selected": {ActionParams{GroupID: testGroupOne, ColumnID: testColumnDk2}, nil,
			`This column is on deck "Deck Two", which is not selected, so nothing was sent. Select that deck, then retry.`},
		"unknown group":    {ActionParams{GroupID: 1, ColumnID: testColumnOne}, nil, "Upload the composition again"},
		"unknown column":   {ActionParams{GroupID: testGroupOne, ColumnID: 1}, nil, "Upload the composition again"},
		"unreadable layer": {launchGroupOne, func(a *fakeArena) { a.failStatus[layerGet] = 500 }, `"Two" could not be read`},
		"unreadable group": {launchGroupOne, func(a *fakeArena) { delete(a.groups, testGroupOne) }, "could not be read"},
		"clip added to an empty slot": {launchGroupOne, func(a *fakeArena) {
			a.layers[testLayerThree].slots[0] = slotJSON(77, "Disconnected", "Off")
		}, "Upload the composition again"},
		"clip playing in a slot the upload has empty": {launchGroupOne, func(a *fakeArena) {
			a.layers[testLayerThree].slots[0] = slotJSON(77, "Connected & previewing", "Off")
		}, "Upload the composition again"},
		"clip replaced": {launchGroupOne, func(a *fakeArena) {
			a.layers[testLayerOne].slots[0] = slotJSON(77, "Disconnected", "Off")
		}, "Upload the composition again"},
		"clip removed":            {launchGroupOne, func(a *fakeArena) { a.layers[testLayerOne].slots[0] = emptySlot }, "Upload the composition again"},
		"slots not reported":      {launchGroupOne, func(a *fakeArena) { a.layers[testLayerThree].slots = nil }, `"Three"`},
		"slot state not reported": {launchGroupOne, func(a *fakeArena) { a.layers[testLayerThree].slots[0] = `{"id":5}` }, `"Three"`},
		"slot setting unknown": {launchGroupOne, func(a *fakeArena) {
			a.layers[testLayerThree].slots[0] = slotJSON(5, "Empty", "Something New")
		}, "could not tell"},
		"layer setting missing":   {launchGroupOne, func(a *fakeArena) { a.layers[testLayerThree].ignoreTrigger = "" }, "could not tell"},
		"layer setting valueless": {launchGroupOne, func(a *fakeArena) { a.layers[testLayerThree].ignoreTrigger = `{"id":1}` }, "could not tell"},
		"group has no layers":     {ActionParams{GroupID: testGroupEmpty, ColumnID: testColumnOne}, nil, "Add layers to it in Arena"},
		"group answer too large": {launchGroupOne, func(a *fakeArena) {
			a.groups[testGroupOne] = `{"pad":"` + strings.Repeat("x", maxGroupResponseBytes) + `"}`
		}, "Arena's answer for layer group 1 was too large to read, so nothing was sent."},
		"layer added to the group": {launchGroupOne, func(a *fakeArena) {
			a.groups[testGroupOne] = groupJSON(triggerOff, testLayerOne, testLayerTwo, testLayerThree, testLayerFour)
		}, "Upload the composition again"},
		"layer moved out of the group": {launchGroupOne, func(a *fakeArena) {
			a.groups[testGroupOne] = groupJSON(triggerOff, testLayerOne, testLayerTwo)
		}, "Upload the composition again"},
		"one layer swapped for another": {launchGroupOne, func(a *fakeArena) {
			a.groups[testGroupOne] = groupJSON(triggerOff, testLayerOne, testLayerTwo, testLayerFour)
		}, "Upload the composition again"},
		"group layers not reported": {launchGroupOne, func(a *fakeArena) { a.groups[testGroupOne] = `{"id":1}` }, "Upload the composition again"},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			d.collector.recoverySetClip(testLayerOne, testClipOld, RecoverySourceAction, now)
			if tt.spoil != nil {
				tt.spoil(arena)
			}
			out := dispatchGroup(t, d, ActionLaunchGroupColumn, tt.params, ActionRefused)
			if !strings.Contains(out.Reason, tt.says) {
				t.Errorf("Reason = %q, want it to contain %q", out.Reason, tt.says)
			}
			if strings.Count(out.Reason, "Check ") > 1 {
				t.Errorf("Reason = %q gives the advice twice", out.Reason)
			}
			if strings.Contains(out.Reason, "00000000") {
				t.Errorf("Reason = %q shows an Arena object id", out.Reason)
			}
			requireWrites(t, arena)
			if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), "One"); e.State != RecoveryLayerClip {
				t.Errorf("a refusal changed the recovery record: %+v", e)
			}
		})
	}
}

// An ignoring clip or empty slot leaves its layer alone, unlike an ignoring layer
// it does so for this column only.
func TestLaunchGroupColumnLeavesIgnoringSlotsAlone(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.layers[testLayerOne].slots[0] = slotJSON(testClipA, "Disconnected", "On")
	arena.layers[testLayerThree].slots[0] = slotJSON(5, "Empty", "On")
	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
	requireWrites(t, arena, connectOf(testClipB))
	if !strings.Contains(out.Reason, `"One", "Three"`) {
		t.Errorf("Reason = %q, want it to name the layers left alone", out.Reason)
	}
	for _, id := range []ObjectID{testLayerOne, testLayerThree} {
		if got := arena.layers[id].activeClip; got == nil || *got != testClipOld {
			t.Errorf("layer %s changed: active clip = %v", id, got)
		}
	}
}

func TestLaunchGroupColumnRefusesWhenTheDeckChangesDuringTheReads(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	d.collector.client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "layers/by-id/"+testLayerThree.String()) {
			arena.mu.Lock()
			arena.decks[testDeckOne].selected = false
			arena.mu.Unlock()
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionRefused)
	requireWrites(t, arena)
}

func TestClearGroupClearsOnlyItsOwnLayers(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionConfirmed)
	requireWrites(t, arena, clearGroupOf(testGroupOne))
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
		"never clears":                 {func(a *fakeArena) { a.layers[testLayerTwo].pendingClearDelay = time.Hour }, ActionUnconfirmed, `"Two"`},
		"one clear fails":              {func(a *fakeArena) { a.failStatus["POST /api/v1/composition/"+clearOf(testLayerOne)] = 500 }, ActionFailed, `"One"`},
		"one clear fails, others sent": {func(a *fakeArena) { a.failStatus["POST /api/v1/composition/"+clearOf(testLayerOne)] = 500 }, ActionFailed, "The other layers were sent."},
		"two clears fail alike": {func(a *fakeArena) {
			a.failStatus["POST /api/v1/composition/"+clearOf(testLayerOne)] = 500
			a.failStatus["POST /api/v1/composition/"+clearOf(testLayerThree)] = 500
		}, ActionFailed, `Layer "One", "Three": Resolume request failed: HTTP 500. The`},
		"baseline failure": {func(a *fakeArena) { a.failStatus[layerGet] = 500 }, ActionUnconfirmable, "was sent"},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			withoutGroupClear(arena, http.StatusMethodNotAllowed)
			tt.setup(arena)
			out := dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, tt.want)
			if !strings.Contains(out.Reason, tt.names) {
				t.Errorf("Reason = %q, want it to contain %q", out.Reason, tt.names)
			}
			requireWrites(t, arena, clearGroupOf(testGroupOne), clearOf(testLayerOne), clearOf(testLayerTwo), clearOf(testLayerThree))
		})
	}
}

// withoutGroupClear makes the fake an Arena that has no group clear route.
func withoutGroupClear(a *fakeArena, status int) {
	a.failStatus["POST /api/v1/composition/"+clearGroupOf(testGroupOne)] = status
}

func TestClearGroupWithOneRequestOutcomes(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*fakeArena)
		want  ActionOutcomeState
		says  string
	}{
		"never clears":     {func(a *fakeArena) { a.layers[testLayerTwo].pendingClearDelay = time.Hour }, ActionUnconfirmed, `"Two"`},
		"rejected":         {func(a *fakeArena) { withoutGroupClear(a, 500) }, ActionFailed, "The layer group clear failed. Resolume request failed: HTTP 500. Check Arena, then retry."},
		"layer unreadable": {func(a *fakeArena) { a.failStatus["GET /api/v1/composition/layers/by-id/"+testLayerTwo.String()] = 500 }, ActionUnconfirmable, "was sent"},
		"group unreadable": {func(a *fakeArena) {
			a.failStatus["GET /api/v1/composition/layergroups/by-id/"+testGroupOne.String()] = 500
		}, ActionUnconfirmable, "was sent"},
		"layers not reported": {func(a *fakeArena) { a.groups[testGroupOne] = `{"id":1}` }, ActionUnconfirmable, "was sent"},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			d.collector.recoverySetClip(testLayerTwo, testClipB, RecoverySourceAction, now)
			tt.setup(arena)
			out := dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, tt.want)
			if !strings.Contains(out.Reason, tt.says) {
				t.Errorf("Reason = %q, want it to contain %q", out.Reason, tt.says)
			}
			requireWrites(t, arena, clearGroupOf(testGroupOne))
			if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), "Two"); e.State != RecoveryLayerUnknown {
				t.Errorf("recovery for Two = %+v, want unknown", e)
			}
		})
	}
}

// Layer Four joined the group in Arena, but the group cannot be read. Recovery
// must not bring back the clip this clear may have taken off it.
func TestClearGroupWithUnknownLayersDropsEveryRecoveryEntry(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	d.collector.recoverySetClip(testLayerFour, testClipOther, RecoverySourceAction, now)
	arena.groups[testGroupOne] = `{"id":1}`
	dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionUnconfirmable)
	if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), "Four"); e.State != RecoveryLayerUnknown {
		t.Errorf("recovery for Four = %+v, want unknown", e)
	}
}

func TestClearGroupRefusals(t *testing.T) {
	for name, tt := range map[string]struct {
		group ObjectID
		says  string
	}{
		"unknown group": {1, "Upload the composition again"},
		"no layers":     {testGroupEmpty, "Check that this is the right group."},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			out := dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: tt.group}, ActionRefused)
			if !strings.Contains(out.Reason, tt.says) {
				t.Errorf("Reason = %q, want it to contain %q", out.Reason, tt.says)
			}
			requireWrites(t, arena)
		})
	}
}

// With no group clear route and no layer list, there is nothing to send, and
// nothing changed, so recovery keeps what it knew.
func TestClearGroupFailsWhenItCannotTellTheLayersToClear(t *testing.T) {
	for name, body := range map[string]string{
		"group unreadable":    "",
		"layers not reported": `{"id":1}`,
		"layer without an id": `{"id":1,"layers":[{"id":3000000000001},{}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			d.collector.recoverySetClip(testLayerOne, testClipA, RecoverySourceAction, now)
			withoutGroupClear(arena, http.StatusNotFound)
			delete(arena.groups, testGroupOne)
			if body != "" {
				arena.groups[testGroupOne] = body
			}
			out := dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionFailed)
			if !strings.Contains(out.Reason, "Clear the layers one at a time.") {
				t.Errorf("Reason = %q, want a next step", out.Reason)
			}
			requireWrites(t, arena, clearGroupOf(testGroupOne))
			if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), "One"); e.State != RecoveryLayerClip {
				t.Errorf("recovery for One = %+v, want it kept", e)
			}
		})
	}
}

// Layer Two left the group in Arena since the upload; Four and one the upload
// never had joined it.
func TestClearGroupFollowsTheLiveGroup(t *testing.T) {
	const added ObjectID = 3000000000077
	now := time.Now()
	d, arena := groupFixture(t, &now)
	withoutGroupClear(arena, http.StatusNotFound)
	arena.layers[added] = &faLayer{activeClip: idPtr(testClipOld)}
	arena.groups[testGroupOne] = groupJSON(`{"id":1}`, testLayerOne, testLayerFour, added)
	dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionConfirmed)
	requireWrites(t, arena, clearGroupOf(testGroupOne), clearOf(testLayerOne), clearOf(testLayerFour), clearOf(added))

	arena.layers[added].activeClip = idPtr(testClipOld)
	arena.layers[added].pendingClearDelay = time.Hour
	out := dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionUnconfirmed)
	if !strings.Contains(out.Reason, `"Live 3"`) {
		t.Errorf("Reason = %q, want Arena's own name for the added layer", out.Reason)
	}
}

func TestLaunchGroupColumnReadTimeoutSaysArenaDidNotAnswer(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.perRequestDelay = MaxBaselinePhaseBudget
	out := dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionRefused)
	if want := "Resolume did not answer in time, so nothing was sent. Check that Arena is running."; out.Reason != want {
		t.Errorf("Reason = %q, want %q", out.Reason, want)
	}
	requireWrites(t, arena)
}

// A group with its own columns has this setting on, so it must not matter.
func TestLaunchGroupColumnDisregardsTheGroupsOwnIgnoreSetting(t *testing.T) {
	for _, setting := range []string{triggerOn, `{"id":1}`, `null`} {
		now := time.Now()
		d, arena := groupFixture(t, &now)
		arena.groups[testGroupOne] = groupJSON(setting, testLayerOne, testLayerTwo, testLayerThree)
		dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
		requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB), clearOf(testLayerThree))
	}
}

// Three's empty slot in this file has a saved setting, so the upload counts it
// as a clip while Arena reports it empty. Uploading again cannot change that.
func TestLaunchGroupColumnWithASettingSavedOnAnEmptySlot(t *testing.T) {
	const slotID ObjectID = 6000000000070
	f, err := os.Open("testdata/group-empty-slot-setting.avc")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	comp, err := resolumecomp.Parse(f)
	if err != nil || len(comp.Clips) != 3 {
		t.Fatalf("Parse = %+v, err %v, want the empty slot counted as a third clip", comp, err)
	}
	for name, tt := range map[string]struct {
		slot   string
		state  ActionOutcomeState
		writes []string
	}{
		"follows column triggers": {slotJSON(slotID, "Empty", "Off"), ActionConfirmed, []string{connectOf(testClipA), connectOf(testClipB), clearOf(testLayerThree)}},
		"ignores column triggers": {slotJSON(slotID, "Empty", "On"), ActionConfirmed, []string{connectOf(testClipA), connectOf(testClipB)}},
		"another slot is there":   {slotJSON(77, "Empty", "Off"), ActionRefused, nil},
		"persistent clip over it": {slotJSON(testPersistA, "Disconnected", "Off"), ActionConfirmed, []string{connectOf(testClipA), connectOf(testClipB), connectOf(testPersistA)}},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			_, arena := groupFixture(t, &now)
			arena.layers[testLayerThree].slots[0] = tt.slot
			d := newTestActionDispatcherWithComposition(t, arena, &now, identifiedSnapshot(now), comp)
			dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, tt.state)
			requireWrites(t, arena, tt.writes...)
		})
	}
}

// A slot that ignores column triggers is skipped even when the upload is stale.
func TestLaunchGroupColumnSkipsAnIgnoringSlotTheUploadDoesNotKnow(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.layers[testLayerThree].slots[0] = slotJSON(77, "Connected", "On")
	dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
	requireWrites(t, arena, connectOf(testClipA), connectOf(testClipB))
}

// A cue holds its next action until this one signals that it was sent, so the
// signal must come before the confirming reads even when nothing answered.
func TestGroupActionSignalsSentWhenEveryRequestTimesOut(t *testing.T) {
	for name, tt := range map[string]struct {
		action       ActionName
		groupMissing bool
	}{
		"launch":          {ActionLaunchGroupColumn, false},
		"clear":           {ActionClearGroup, false},
		"clear by layers": {ActionClearGroup, true},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			if tt.groupMissing {
				withoutGroupClear(arena, http.StatusNotFound)
			}
			var sent atomic.Bool
			var readsBeforeSignal, readsAfterSignal, writes atomic.Int32
			d.collector.client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					if writes.Load() > 0 && !sent.Load() {
						readsBeforeSignal.Add(1)
					} else if sent.Load() {
						readsAfterSignal.Add(1)
					}
					return http.DefaultTransport.RoundTrip(r)
				}
				if tt.groupMissing && strings.HasSuffix(r.URL.Path, clearGroupOf(testGroupOne)) {
					return http.DefaultTransport.RoundTrip(r)
				}
				writes.Add(1)
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			d.collector.client.requestTimeout = 100 * time.Millisecond
			out, err := d.Dispatch(sendsignal.WithHook(ctx, func() { sent.Store(true) }), tt.action, launchGroupOne)
			if err != nil || out.State != ActionUnconfirmed || !strings.Contains(out.Reason, "did not answer in time") {
				t.Fatalf("outcome = %+v, err %v, want unconfirmed for want of an answer", out, err)
			}
			if !sent.Load() || readsBeforeSignal.Load() != 0 || readsAfterSignal.Load() == 0 {
				t.Errorf("signaled %t, reads before it %d, after it %d; want the signal before the confirming reads",
					sent.Load(), readsBeforeSignal.Load(), readsAfterSignal.Load())
			}
		})
	}
}

// Without this, recovery after an Arena crash relaunches a clip on a layer the
// operator had cleared.
func TestGroupActionNotFullyConfirmedDropsTheRecoveryRecord(t *testing.T) {
	for name, tt := range map[string]struct {
		spoil func(*fakeArena)
		want  ActionOutcomeState
	}{
		"rejected":         {func(a *fakeArena) { a.failStatus["POST /api/v1/composition/"+clearOf(testLayerTwo)] = 500 }, ActionFailed},
		"unconfirmed":      {func(a *fakeArena) { a.layers[testLayerTwo].pendingClearDelay = time.Hour }, ActionUnconfirmed},
		"baseline failure": {func(a *fakeArena) { a.failStatus["GET /api/v1/composition/layers/by-id/"+testLayerTwo.String()] = 500 }, ActionUnconfirmable},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
			withoutGroupClear(arena, http.StatusNotFound)
			tt.spoil(arena)
			dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, tt.want)
			for _, layer := range []string{"One", "Two", "Three"} {
				if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), layer); e.State != RecoveryLayerUnknown || e.Reason == "" {
					t.Errorf("recovery for %s = %+v, want unknown with a reason", layer, e)
				}
			}
		})
	}
}

// Repeating a launch that is already showing must not cost the group its recovery.
func TestRepeatedGroupLaunchKeepsTheRecoveryRecord(t *testing.T) {
	now := time.Now()
	d, _ := groupFixture(t, &now)
	dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionConfirmed)
	dispatchGroup(t, d, ActionLaunchGroupColumn, launchGroupOne, ActionUnconfirmable)
	if e := findRecoveryEntry(t, d.collector.RecoveryRecord(), "One"); e.State != RecoveryLayerClip || e.ClipID != testClipA {
		t.Errorf("recovery for One = %+v, want clip A kept", e)
	}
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

// Layer One's request hangs. The others are still sent, and the confirming
// reads decide the result: confirmed when Arena acted on it anyway.
func TestGroupActionWithATimedOutRequestStillReadsTheResult(t *testing.T) {
	for name, tt := range map[string]struct {
		action    ActionName
		delivered bool
		want      ActionOutcomeState
	}{
		"clear reached Arena":  {ActionClearGroup, true, ActionConfirmed},
		"clear was lost":       {ActionClearGroup, false, ActionUnconfirmed},
		"launch reached Arena": {ActionLaunchGroupColumn, true, ActionConfirmed},
		"launch was lost":      {ActionLaunchGroupColumn, false, ActionUnconfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, arena := groupFixture(t, &now)
			withoutGroupClear(arena, http.StatusNotFound)
			hung := clearOf(testLayerOne)
			want := []string{hung, clearOf(testLayerTwo), clearOf(testLayerThree)}
			if tt.action == ActionLaunchGroupColumn {
				hung = connectOf(testClipA)
				want = []string{hung, connectOf(testClipB), clearOf(testLayerThree)}
			}
			if !tt.delivered {
				want = want[1:]
			}
			d.collector.client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.URL.Path, hung) {
					return http.DefaultTransport.RoundTrip(r)
				}
				if tt.delivered {
					if resp, err := http.DefaultTransport.RoundTrip(r); err == nil {
						_ = resp.Body.Close()
					}
				}
				<-r.Context().Done()
				arena.mu.Lock()
				now = now.Add(30 * time.Second) // past any confirm deadline
				arena.mu.Unlock()
				return nil, r.Context().Err()
			})
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			out, err := d.Dispatch(ctx, tt.action, launchGroupOne)
			if err != nil || out.State != tt.want {
				t.Fatalf("State = %q, err %v, want %q (reason: %s)", out.State, err, tt.want, out.Reason)
			}
			if tt.want == ActionUnconfirmed && !strings.Contains(out.Reason, `did not answer in time for layer "One"`) {
				t.Errorf("Reason = %q, want it to name layer One", out.Reason)
			}
			if tt.action == ActionClearGroup {
				want = append([]string{clearGroupOf(testGroupOne)}, want...)
			}
			requireWrites(t, arena, want...)
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A group read repeats each layer in full, so a large group passes the limit
// that fits a single layer.
func TestClearGroupReadsALargeGroup(t *testing.T) {
	now := time.Now()
	d, arena := groupFixture(t, &now)
	arena.groups[testGroupOne] = strings.Replace(arena.groups[testGroupOne], `"id":1`,
		`"pad":"`+strings.Repeat("x", 2*maxByIDResponseBytes)+`","id":1`, 1)
	dispatchGroup(t, d, ActionClearGroup, ActionParams{GroupID: testGroupOne}, ActionConfirmed)
}

func TestGroupActionFailuresGiveTheAdviceOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		action ActionName
		method string
		want   ActionOutcomeState
	}{
		"read":        {ActionLaunchGroupColumn, http.MethodGet, ActionRefused},
		"launch send": {ActionLaunchGroupColumn, http.MethodPost, ActionFailed},
		"clear send":  {ActionClearGroup, http.MethodPost, ActionFailed},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			d, _ := groupFixture(t, &now)
			d.collector.client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == tt.method {
					return nil, syscall.ECONNREFUSED
				}
				return http.DefaultTransport.RoundTrip(r)
			})
			out := dispatchGroup(t, d, tt.action, launchGroupOne, tt.want)
			if strings.Count(out.Reason, "Check ") != 1 {
				t.Errorf("Reason = %q, want one piece of advice", out.Reason)
			}
		})
	}
}
