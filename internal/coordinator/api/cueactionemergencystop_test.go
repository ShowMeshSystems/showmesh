package api

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
)

// loopCueStopRig is a cue activation loop and an API built over the same
// dependencies, with a cue whose first action is held until a stop command
// reaches the player.
type loopCueStopRig struct {
	setup  *audioDispatchTestSetup
	loop   *CueActivationLoop
	api    *API
	token  string
	nodeID string
	act    cueactivation.Activation
	gate   *gatedResolumeDispatcher
}

func newLoopCueStopRig(t *testing.T, night func(*store.Store) NightSessionStore) *loopCueStopRig {
	t.Helper()
	now := testNow
	setup := newAudioDispatchTestSetup(t, fixedClock(now))
	r := &loopCueStopRig{setup: setup, gate: newGatedLaunchColumn(false, false)}
	r.nodeID, r.act = cueActionFixture(t, setup, now, "song-one-column", "blackout-now")
	r.act.ScheduledAtNs = new(int64)
	setup.pub.result = cueActivationNodeResultPayload(true, cueActivationNodeOutcomeAuthorized)
	r.token = mustIssueToken(t, setup.svc, mustCreatePrincipal(t, setup.svc, "admin-1", identity.RoleAdmin).ID)

	release := sync.OnceFunc(func() { close(r.gate.release) })
	t.Cleanup(release)
	finished := make(chan struct{})
	var once sync.Once
	srv, _ := newFakeFPPCommandServerWithSideEffect(t, 200, "Stopped", func() {
		once.Do(func() {
			release()
			go func() { r.loop.h.cueActivationFailToBlackWG.Wait(); close(finished) }()
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Error("the cue's actions did not finish while the first stop command was in flight")
			}
		})
	})

	deps := setup.deps()
	deps.FPP = &fakeFPPLister{views: []FPPInstanceView{{InstanceID: "player-01", Endpoint: srv.URL}}}
	deps.AssetManifests = setup.st
	deps.ResolumeActions = r.gate
	deps.NightSessions = night(setup.st)
	opts := Options{
		Clock: fixedClock(now), Logger: testLogger(),
		FPPCommandConfirmDeadline: 50 * time.Millisecond, FPPCommandPollInterval: 10 * time.Millisecond,
	}
	r.loop, r.api = NewCueActivationLoop(deps, opts), New(deps, opts)

	old := cueActionsSendBudget
	cueActionsSendBudget = 50 * time.Millisecond
	t.Cleanup(func() { cueActionsSendBudget = old })
	return r
}

func (r *loopCueStopRig) startCue(occurrence int64) {
	r.loop.h.dispatchCueActivationsWithActions(context.Background(), testNow, map[string]cueactivation.Activation{r.nodeID: r.act}, occurrence, cueActivationIssuer{PrincipalID: "system:test"}, nil)
}

func (r *loopCueStopRig) assertSecondActionHeld(t *testing.T) {
	t.Helper()
	if got := resolumeCallActions(&r.gate.fakeResolumeActionDispatcher); len(got) != 1 || got[0] != "launchColumn" {
		t.Fatalf("resolume calls = %v, want only the action already in flight before the stop", got)
	}
	rec, err := r.setup.st.GetCommandByIdempotencyKey(context.Background(), cueActionIdempotencyKey(cueActionsActivationKey(r.act, 1), 1, "blackout-now"))
	if err != nil {
		t.Fatalf("held action's row: %v", err)
	}
	if o := cueActionOutcomeFromRecord("blackout-now", rec); o.Outcome != outcomeWordRefused || o.OutcomeReason != cueActionStoppedReason {
		t.Fatalf("held action = %+v, want refused because the show was stopped", o)
	}
}

func sharedNightStore(st *store.Store) NightSessionStore { return st }

func openNightForCueStop(t *testing.T, st *store.Store) {
	t.Helper()
	rec := store.NightSessionRecord{ID: "sess-1", ConfigObjectID: "halloween-main", ConfigRevision: 1, State: nightStateLive, StateEnteredAt: testNow, Cycle: 1}
	if err := st.CreateNightSession(context.Background(), rec, testNow); err != nil {
		t.Fatalf("create night session: %v", err)
	}
}

func TestLoopCueActionsAreHeldAfterAnEmergencyStop(t *testing.T) {
	for _, route := range []string{"stop", "stop-power-down", "hard-stop/fire"} {
		for _, nightOpen := range []bool{true, false} {
			name := route + "/no night open"
			if nightOpen {
				name = route + "/night open"
			}
			t.Run(name, func(t *testing.T) {
				r := newLoopCueStopRig(t, sharedNightStore)
				if nightOpen {
					openNightForCueStop(t, r.setup.st)
				}
				r.startCue(1)
				postEmergencyStop(t, r.api, r.token, route)
				r.assertSecondActionHeld(t)
			})
		}
	}
}

// unkeyableNightStore cannot be a map key.
type unkeyableNightStore struct {
	NightSessionStore
	_ []int
}

type brokenNightStore struct{ NightSessionStore }

func (*brokenNightStore) GetCurrentNightSession(context.Context) (store.NightSessionRecord, bool, error) {
	return store.NightSessionRecord{}, false, errors.New("injected night read failure")
}

func (*brokenNightStore) InTx(context.Context, func(context.Context, *store.Tx) error) error {
	return errors.New("injected night write failure")
}

func TestLoopCueActionsAreHeldWhateverTheNightStore(t *testing.T) {
	for name, night := range map[string]func(*store.Store) NightSessionStore{
		"no night store":        func(*store.Store) NightSessionStore { return nil },
		"unkeyable night store": func(st *store.Store) NightSessionStore { return unkeyableNightStore{NightSessionStore: st} },
		"night step fails":      func(st *store.Store) NightSessionStore { return &brokenNightStore{st} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newLoopCueStopRig(t, night)
			r.startCue(1)
			postEmergencyStop(t, r.api, r.token, "stop")
			r.assertSecondActionHeld(t)
		})
	}
}

// nightReadHook runs hook once, during the stop's night step.
type nightReadHook struct {
	NightSessionStore
	once sync.Once
	hook func()
}

func (n *nightReadHook) GetCurrentNightSession(ctx context.Context) (store.NightSessionRecord, bool, error) {
	n.once.Do(n.hook)
	return n.NightSessionStore.GetCurrentNightSession(ctx)
}

func TestLoopCueStartedDuringTheNightStepIsHeld(t *testing.T) {
	night := &nightReadHook{}
	r := newLoopCueStopRig(t, func(st *store.Store) NightSessionStore {
		night.NightSessionStore = st
		return night
	})
	night.hook = func() { r.startCue(1) }
	openNightForCueStop(t, r.setup.st)
	postEmergencyStop(t, r.api, r.token, "stop-power-down")
	r.assertSecondActionHeld(t)
}

func TestLoopCueStartedAfterAnEmergencyStopSendsItsActions(t *testing.T) {
	r := newLoopCueStopRig(t, sharedNightStore)
	postEmergencyStop(t, r.api, r.token, "stop")
	r.startCue(1)
	r.loop.h.cueActivationFailToBlackWG.Wait()
	if got := resolumeCallActions(&r.gate.fakeResolumeActionDispatcher); len(got) != 2 || got[0] != "launchColumn" || got[1] != "blackout" {
		t.Fatalf("resolume calls = %v, want [launchColumn blackout]", got)
	}
}
