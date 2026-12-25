package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

type withheldFixture struct {
	t       *testing.T
	api     *API
	st      *store.Store
	deps    Dependencies
	token   string
	admin   string
	brokers *fakeMQTTBrokerRegistry
	advance func(time.Duration)

	delayRevision int64
}

// newWithheldFixture wires a coordinator whose night commands can really be
// sent. interlockJSON may be empty.
func newWithheldFixture(t *testing.T, interlockJSON string) *withheldFixture {
	t.Helper()
	advance, clock := mutableClock(testNow)
	svc, st, _ := newTestIdentityServiceWithStore(t, clock)
	f := &withheldFixture{t: t, st: st, advance: advance, brokers: &fakeMQTTBrokerRegistry{}}
	f.admin = mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	f.token = mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator).ID)

	deps, obs := nightControlTestDeps(svc, st)
	deps.FPP = nightWireFPPForReadiness(t)
	deps.AssetBackend = nightTestAssetBackend(t)
	deps.MQTTBrokers = f.brokers
	deps.WeatherDelay = st
	f.deps = deps
	f.api = New(deps, Options{Clock: clock, Logger: testLogger(), NightReadinessMaxAge: time.Hour,
		StreamTickInterval: time.Hour, StreamKeepaliveInterval: time.Hour, StreamSubscriberBuffer: 1024})

	mustPutShow(t, f.api, f.admin, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutShow(t, f.api, f.admin, "christmas-2026", `{"name":"Christmas 2026"}`)
	mustPutShowAction(t, f.api, f.admin, "lighting-fade-out", validShowActionFPPBody)
	mustPutShowAction(t, f.api, f.admin, "cooldown-check", validCooldownCheckActionBody)
	mustCreateNightSessionFSEQAsset(t, st, deps.AssetBackend, "halloween-2026", "resting-loop", "player-01")
	mustPutNightSession(t, f.api, f.admin, "halloween-main", nightSessionBodyWithRawInterlock(interlockJSON))
	mustActivateNightSession(t, f.api, f.admin, "halloween-main")
	setHealthyFPPReachable(obs, testNow)
	return f
}

func (f *withheldFixture) reasons() map[string]string {
	f.t.Helper()
	return withheldByCommand(f.t, mustGetNightSession(f.t, f.api).Session)
}

func withheldByCommand(t *testing.T, s v1.NightSessionState) map[string]string {
	t.Helper()
	if s.WithheldCommands == nil {
		t.Fatal("the current session carries no withheldCommands")
	}
	out := map[string]string{}
	for _, w := range s.WithheldCommands {
		out[w.Command] = w.WithheldReason
	}
	return out
}

func (f *withheldFixture) setDelay(active bool, kind string) {
	f.t.Helper()
	f.delayRevision++
	if err := f.st.SetWeatherDelayState(context.Background(), store.WeatherDelayStateRecord{Active: active, Kind: kind, Revision: f.delayRevision, StartedAt: testNow}); err != nil {
		f.t.Fatalf("set weather delay: %v", err)
	}
}

// requireRefused sends cmd and requires the refusal to be the text the session showed.
func (f *withheldFixture) requireRefused(cmd string) string {
	f.t.Helper()
	shown := f.reasons()[cmd]
	if shown == "" {
		f.t.Fatalf("%s has no withheldReason, want one", cmd)
	}
	status, p := nightCommandProblem(f.t, f.api, f.token, cmd)
	if status != http.StatusConflict || p.Detail != shown {
		f.t.Fatalf("%s answered %d %q, but the session showed %q", cmd, status, p.Detail, shown)
	}
	return shown
}

func (f *withheldFixture) requireNotWithheld(cmd string) {
	f.t.Helper()
	if got, ok := f.reasons()[cmd]; ok {
		f.t.Fatalf("%s is withheld with %q, want no reason", cmd, got)
	}
}

// TestNightWithheldReasonsMatchEveryStateRefusal sends every command in every
// state and requires a 409 exactly where the session showed a reason, with that text.
func TestNightWithheldReasonsMatchEveryStateRefusal(t *testing.T) {
	// The accepted commands change the session, so prepare-site, which replaces it, goes last.
	commands := []string{"resume-show", "request-final-show", "start-night", "start-preshow", "run-readiness",
		"fade-out-night", "power-down-presentation", "end-session", "prepare-site"}
	states := []string{"", nightStatePreparing, nightStatePreshow, nightStateTransitionToShow, nightStateLive, nightStateTransitionToResting,
		nightStateRestingIntershow, nightStateEndOfNightResting, nightStateFadingOut, nightStateStopped}
	seen := map[string]int{}
	for _, state := range states {
		for _, variant := range []string{"plain", "held", "degraded", "held and degraded"} {
			if state == "" && variant != "plain" {
				continue
			}
			for _, delay := range []string{"", weatherdelay.KindDelay, weatherdelay.KindCancelNight} {
				t.Run(fmt.Sprintf("%s/%s/%s", state, variant, delay), func(t *testing.T) {
					f := newWithheldFixture(t, "")
					ctx := context.Background()
					rec := store.NightSessionRecord{ID: "seeded-1", ConfigObjectID: "halloween-main", ConfigRevision: 1, State: state, StateEnteredAt: testNow}
					if strings.Contains(variant, "held") {
						rec.StopHold = &store.NightSessionStopHold{Reason: nightStopHoldReason, At: testNow}
					}
					if strings.Contains(variant, "degraded") {
						rec.Degraded, rec.DegradedReason = true, nightDegradedReason(nightDegradedNoReasonFact)
					}
					if state != "" {
						if err := f.st.CreateNightSession(ctx, rec, testNow); err != nil {
							t.Fatal(err)
						}
					}
					if delay != "" {
						f.setDelay(true, delay)
					}
					shown := f.reasons()
					for _, cmd := range commands {
						resp, body := nightCommandRaw(t, f.api, f.token, cmd)
						want, withheld := shown[cmd]
						if (resp.StatusCode == http.StatusConflict) != withheld || (!withheld && resp.StatusCode != http.StatusAccepted) {
							t.Errorf("%s: status %d, but the session showed withheld=%v %q; body: %s", cmd, resp.StatusCode, withheld, want, body)
							continue
						}
						if withheld {
							seen[cmd]++
							var p v1.Problem
							if err := json.Unmarshal(body, &p); err != nil || p.Detail != want {
								t.Errorf("%s refused with %q, but the session showed %q", cmd, p.Detail, want)
							}
							continue
						}
						if state != "" {
							if err := f.st.UpdateNightSession(ctx, rec, testNow); err != nil {
								t.Fatal(err)
							}
						}
					}
				})
			}
		}
	}
	for _, cmd := range nightRefusableCommands {
		if seen[cmd] == 0 {
			t.Errorf("no case refused %s", cmd)
		}
	}
	for _, cmd := range []string{"fade-out-night", "power-down-presentation", "end-session"} {
		if seen[cmd] != 0 {
			t.Errorf("%s was withheld", cmd)
		}
	}
}

func TestNightWithheldPrepareSiteNamesTheNightSettings(t *testing.T) {
	f := newWithheldFixture(t, "")
	f.requireNotWithheld("prepare-site")

	mustPutShowActive(t, f.api, f.admin, "christmas-2026")
	if got := f.requireRefused("prepare-site"); !strings.Contains(got, "Christmas 2026") {
		t.Fatalf("reason = %q, want the selected show named", got)
	}

	bare, st, token, _ := bareNightAPI(t)
	f = &withheldFixture{t: t, api: bare, st: st, token: token}
	if got := f.requireRefused("prepare-site"); got != nightNoDefinitionReason {
		t.Fatalf("reason = %q, want %q", got, nightNoDefinitionReason)
	}
}

func bareNightAPI(t *testing.T) (*API, *store.Store, string, Dependencies) {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator).ID)
	deps, _ := nightControlTestDeps(svc, st)
	return New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()}), st, token, deps
}

func TestNightWithheldAnotherShowSelectedDuringTheNight(t *testing.T) {
	f := newWithheldFixture(t, "")
	mustNightCommand(t, f.api, f.token, "prepare-site")
	mustPutShowActive(t, f.api, f.admin, "christmas-2026")
	f.requireRefused("start-preshow")
	mustPutShowActive(t, f.api, f.admin, "halloween-2026")
	mustNightCommand(t, f.api, f.token, "run-readiness")
	mustNightCommand(t, f.api, f.token, "start-preshow")
	f.requireNotWithheld("start-night")
	mustPutShowActive(t, f.api, f.admin, "christmas-2026")
	f.requireRefused("start-night")
}

func TestNightWithheldStartNightReadiness(t *testing.T) {
	f := newWithheldFixture(t, "")
	mustNightCommand(t, f.api, f.token, "prepare-site")
	mustNightCommand(t, f.api, f.token, "start-preshow")
	if got := f.requireRefused("start-night"); got != nightReadinessNotRunReason {
		t.Fatalf("reason = %q, want %q", got, nightReadinessNotRunReason)
	}
	mustNightCommand(t, f.api, f.token, "run-readiness")
	f.requireNotWithheld("start-night")

	f.advance(-time.Minute)
	f.requireRefused("start-night")

	// Start night checks an old result again itself, so it is not withheld.
	f.advance(3 * time.Hour)
	f.requireNotWithheld("start-night")
	mustNightCommand(t, f.api, f.token, "start-night")
}

func TestNightWithheldSafetyChecks(t *testing.T) {
	fixed := func(phase string) string {
		return strings.Replace(nightBlockInterlockJSON("cooldown", phase), "authorized-operator", "none", 1)
	}
	toPhase := func(f *withheldFixture, phase string) {
		f.brokers.msg.Payload = []byte("false")
		if phase == "prepare-site" {
			return
		}
		mustNightCommand(f.t, f.api, f.token, "prepare-site")
		if phase == "run-readiness" {
			return
		}
		mustNightCommand(f.t, f.api, f.token, "run-readiness")
		if phase == "start-night" {
			mustNightCommand(f.t, f.api, f.token, "start-preshow")
		}
	}
	for _, phase := range []string{"prepare-site", "run-readiness", "start-preshow", "start-night"} {
		t.Run(phase+" with an override", func(t *testing.T) {
			f := newWithheldFixture(t, nightBlockInterlockJSON("cooldown", phase))
			toPhase(f, phase)
			f.requireNotWithheld(phase)
			if status, _ := nightCommandProblem(t, f.api, f.token, phase); status != http.StatusConflict {
				t.Fatalf("%s: status = %d, want the check to refuse it", phase, status)
			}
		})
	}
	for _, phase := range []string{"prepare-site", "run-readiness"} {
		t.Run(phase+" needs a live signal", func(t *testing.T) {
			f := newWithheldFixture(t, fixed(phase))
			toPhase(f, phase)
			f.requireNotWithheld(phase)
		})
	}
	for _, phase := range []string{"start-preshow", "start-night"} {
		t.Run(phase+" without an override", func(t *testing.T) {
			f := newWithheldFixture(t, fixed(phase))
			toPhase(f, phase)
			f.requireRefused(phase)
		})
	}
}

func TestNightWithheldOnlyOnTheCurrentSession(t *testing.T) {
	f := newWithheldFixture(t, "")
	first := mustNightCommandWithKey(t, f.api, f.token, "prepare-site", "key-1").Session
	byID := func(id string) v1.NightSessionState {
		_, body := doRequest(t, f.api.Handler, "GET", "/api/v1/night/sessions/"+id, nil)
		var out v1.NightSessionResponse
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode: %v; body: %s", err, body)
		}
		return out.Session
	}
	if got := withheldByCommand(t, byID(first.ID)); got["start-night"] == "" {
		t.Fatalf("the current session read by id shows %v, want start-night withheld", got)
	}
	mustNightCommand(t, f.api, f.token, "end-session")
	f.advance(time.Minute)
	mustNightCommand(t, f.api, f.token, "prepare-site")

	if got := byID(first.ID).WithheldCommands; got != nil {
		t.Fatalf("a past session carries %v, want nothing", got)
	}
	replay := mustNightCommandWithKey(t, f.api, f.token, "prepare-site", "key-1").Session
	if replay.ID != first.ID || replay.WithheldCommands != nil {
		t.Fatalf("a replay answered session %s with %v, want %s with nothing", replay.ID, replay.WithheldCommands, first.ID)
	}
}

type unreadableWeatherDelayStore struct{ WeatherDelayStore }

func (unreadableWeatherDelayStore) GetWeatherDelayState(context.Context) (store.WeatherDelayStateRecord, error) {
	return store.WeatherDelayStateRecord{}, errors.New("injected: disk full")
}

func TestNightWithheldLeavesOutARuleItCannotRead(t *testing.T) {
	f := newWithheldFixture(t, "")
	deps := f.deps
	deps.WeatherDelay = unreadableWeatherDelayStore{}
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger(), NightReadinessMaxAge: time.Hour})
	got := withheldByCommand(t, mustGetNightSession(t, api).Session)
	for _, cmd := range []string{"start-preshow", "start-night", "resume-show"} {
		if got[cmd] != "" {
			t.Errorf("%s shows %q while the weather delay cannot be read", cmd, got[cmd])
		}
	}
	if got["run-readiness"] == "" || got["request-final-show"] == "" {
		t.Errorf("withheld = %v, want the commands a weather delay does not hold still named", got)
	}

	f = newWithheldFixture(t, strings.Replace(nightBlockInterlockJSON("cooldown", "start-preshow"), "authorized-operator", "none", 1))
	deps = f.deps
	deps.NightSessions = &nightSessionStoreWithReadinessErr{Store: f.st, err: errors.New("injected: disk full")}
	api = New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger(), NightReadinessMaxAge: time.Hour})
	unreadable := func(cmd string) {
		t.Helper()
		if got := withheldByCommand(t, mustGetNightSession(t, api).Session)[cmd]; got != "" {
			t.Errorf("%s shows %q while readiness cannot be read", cmd, got)
		}
	}
	mustNightCommand(t, f.api, f.token, "prepare-site")
	f.requireRefused("start-preshow")
	unreadable("start-preshow")
	f.brokers.msg.Payload = []byte("true")
	mustNightCommand(t, f.api, f.token, "run-readiness")
	mustNightCommand(t, f.api, f.token, "start-preshow")
	unreadable("start-night")
}

func TestStreamNightSessionFollowsTheWeatherDelay(t *testing.T) {
	f := newWithheldFixture(t, "")
	mustNightCommand(t, f.api, f.token, "prepare-site")
	hub := f.api.Hub
	_, sub := hub.subscribe(false, nil)
	next := func() []v1.NightSessionState {
		hub.render(context.Background())
		var out []v1.NightSessionState
		for {
			select {
			case pf := <-sub.frames:
				if pf.nightSession != nil {
					out = append(out, pf.nightSession.Session)
				}
			default:
				return out
			}
		}
	}
	step := func(name, want string) {
		t.Helper()
		frames := next()
		if len(frames) != 1 {
			t.Fatalf("%s sent %d nightSession.changed frames, want 1", name, len(frames))
		}
		if got := withheldByCommand(t, frames[0])["start-preshow"]; got != want {
			t.Fatalf("%s: start-preshow shows %q, want %q", name, got, want)
		}
		if again := next(); len(again) != 0 {
			t.Fatalf("%s: a second pass with no change sent %d frames", name, len(again))
		}
	}
	step("first pass", "")
	f.setDelay(true, weatherdelay.KindDelay)
	step("delay start", "A weather delay is active. Press Resume on the weather delay banner to end it.")
	f.setDelay(true, weatherdelay.KindCancelNight)
	step("cancel", "Tonight's show was cancelled for weather. Clear the cancellation to start a show.")
	f.setDelay(false, "")
	step("delay end", "")
}

type noListConfig struct {
	nightConfigReader
	t *testing.T
}

func (c noListConfig) ListConfigObjects(context.Context, string) ([]store.ConfigObjectRecord, error) {
	c.t.Error("the refusal listed every night definition")
	return nil, nil
}

func TestNightShowRefusalListsNoNightDefinitions(t *testing.T) {
	f := newWithheldFixture(t, "")
	mustPutShowActive(t, f.api, f.admin, "christmas-2026")
	p, err := nightNewNightShowRefusal(context.Background(), noListConfig{nightConfigReader: f.st, t: t})
	if err != nil || p == nil {
		t.Fatalf("refusal = %v, %v, want one for the other show", p, err)
	}
}
