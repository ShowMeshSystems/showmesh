package api

import (
	"context"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// A confirmed cue catalog deploy starts the background bed only while a
// night session is in a state that plays it.
func TestCueCatalogDeployStartsBackgroundAudioOnlyDuringARunningNight(t *testing.T) {
	cases := []struct {
		name      string
		nightSet  bool
		state     string
		wantStart bool
	}{
		{name: "no night session", wantStart: false},
		{name: "night ended", nightSet: true, state: nightStateStopped, wantStart: false},
		{name: "night live", nightSet: true, state: nightStateLive, wantStart: false},
		{name: "night preshow", nightSet: true, state: nightStatePreshow, wantStart: true},
		{name: "night end-of-night resting", nightSet: true, state: nightStateEndOfNightResting, wantStart: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
			nodeID, active := showmeshAudioDispatchTestFixture(t, setup)
			catalog, err := assetsync.ResolveCueCatalog(context.Background(), setup.st, active, nodeID)
			if err != nil {
				t.Fatalf("ResolveCueCatalog: %v", err)
			}
			setup.pub.result = confirmedAudioResult()
			setup.pub.resultsByAction = map[string]mqttproto.ResultPayload{
				"cuecatalog.deploy": {
					Outcome: mqttproto.OutcomeConfirmed,
					Evidence: &mqttproto.ResultEvidence{
						Signal: "node.cuecatalog.revision", Value: catalog.Revision,
						ObservedAt: &testNow, CollectedAt: testNow,
					},
				},
			}
			if tc.nightSet {
				rec := store.NightSessionRecord{ID: "night-1", State: tc.state, StateEnteredAt: testNow, Cycle: 1}
				if err := setup.st.CreateNightSession(context.Background(), rec, testNow); err != nil {
					t.Fatalf("create night session: %v", err)
				}
			}

			h := &handlers{deps: setup.deps().withDefaults(), clock: fixedClock(testNow), logger: testLogger()}
			h.deps.AssetManifests = setup.st
			h.deps.NightSessions = setup.st

			res := h.dispatchCueCatalogDeploy(context.Background(), testNow, nodeID, "deploy-1", false, cueCatalogDeployIssuer{PrincipalID: "test"})
			if res.Err != nil || res.Problem != nil {
				t.Fatalf("deploy: err = %v, problem = %+v", res.Err, res.Problem)
			}
			if res.Result.Outcome != mqttproto.OutcomeConfirmed {
				t.Fatalf("deploy outcome = %q, want confirmed", res.Result.Outcome)
			}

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
