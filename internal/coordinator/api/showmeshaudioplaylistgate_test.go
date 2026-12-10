package api

import (
	"context"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// Saving a showmesh-audio playlist re-applies it to nodes only while a
// night session is in a state that plays the background bed.
func TestShowmeshAudioPlaylistEditStartsBackgroundAudioOnlyDuringARunningNight(t *testing.T) {
	cases := []struct {
		name      string
		nightSet  bool
		state     string
		wantStart bool
	}{
		{name: "no night session", wantStart: false},
		{name: "night ended", nightSet: true, state: nightStateStopped, wantStart: false},
		{name: "night preshow", nightSet: true, state: nightStatePreshow, wantStart: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
			setup.pub.result = confirmedAudioResult()
			nodeID, active := showmeshAudioDispatchTestFixture(t, setup)
			if tc.nightSet {
				rec := store.NightSessionRecord{ID: "night-1", State: tc.state, StateEnteredAt: testNow, Cycle: 1}
				if err := setup.st.CreateNightSession(context.Background(), rec, testNow); err != nil {
					t.Fatalf("create night session: %v", err)
				}
			}

			h := &handlers{deps: setup.deps().withDefaults(), clock: fixedClock(testNow), logger: testLogger()}
			h.deps.AssetManifests = setup.st
			h.deps.NightSessions = setup.st
			h.deps.Nodes = &fakeNodeLister{views: []inventory.NodeView{{NodeID: nodeID}}}

			h.reapplyShowmeshAudioPlaylistIfActive(context.Background(), testNow, active.ShowID, "background", 2)

			setup.pub.mu.Lock()
			defer setup.pub.mu.Unlock()
			var audioActions []string
			for _, d := range setup.pub.dispatched {
				if sessionID, _ := d.Params["sessionId"].(string); sessionID == "cue-activation:background" {
					audioActions = append(audioActions, d.Action)
				}
			}
			started := len(audioActions) == 3 && audioActions[2] == "audio.session.start"
			if tc.wantStart && !started {
				t.Fatalf("background session commands = %v, want apply, prepare, start", audioActions)
			}
			if !tc.wantStart && len(audioActions) != 0 {
				t.Fatalf("background session commands = %v, want none", audioActions)
			}
		})
	}
}
