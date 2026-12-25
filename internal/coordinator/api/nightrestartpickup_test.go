package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/fallbackhold"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

const pickupFades = `"lightsFadeOutMs": 5000, "lightsFadeInMs": 5000, `

// restart replaces the coordinator process: everything held in memory is
// gone, the store and the FPP reports stored so far stay, and outage passes.
func (n *lightsNight) restart(outage time.Duration) {
	n.t.Helper()
	n.h.lights().wait()
	nightLightsRegistry.Delete(n.st)
	n.advance(outage)
	restart, err := ReconcileNightSessionOnStartup(context.Background(), n.h.deps, n.h.clock, testLogger())
	if err != nil {
		n.t.Fatalf("reconcile: %v", err)
	}
	loop := NewNightLoop(n.h.deps, Options{
		Clock: n.h.clock, Logger: testLogger(), NightLoopInterval: time.Hour, NightReadinessMaxAge: time.Hour,
		FPPCommandConfirmDeadline: 50 * time.Millisecond, FPPCommandPollInterval: 10 * time.Millisecond,
	})
	loop.CheckRestart(restart)
	loop.h.nightGainWriter = n.h.nightGainWriter
	n.h = loop.h
	n.advance(time.Second)
}

func (n *lightsNight) count(event string) int {
	total := 0
	for _, e := range n.events() {
		if e == event {
			total++
		}
	}
	return total
}

func (n *lightsNight) mustStarts(playlist string, want int) {
	n.t.Helper()
	if got := n.count("start:" + playlist); got != want {
		n.t.Fatalf("%s was started %d times, want %d (events: %s)", playlist, got, want, joined(n.events()))
	}
}

func (n *lightsNight) mustDegraded(want string) {
	n.t.Helper()
	got := n.session()
	if !got.Degraded || !strings.Contains(got.DegradedReason, want) || !strings.HasSuffix(got.DegradedReason, nightRecoverAction) {
		n.t.Fatalf("degraded=%v reason=%q, want a degraded session whose reason contains %q and the recovery step", got.Degraded, got.DegradedReason, want)
	}
}

func (n *lightsNight) mustNotDegraded() {
	n.t.Helper()
	if got := n.session(); got.Degraded {
		n.t.Fatalf("the session degraded: %q", got.DegradedReason)
	}
}

func (n *lightsNight) update(mutate func(*store.NightSessionRecord)) {
	n.t.Helper()
	rec := n.session()
	mutate(&rec)
	if err := n.st.UpdateNightSession(context.Background(), rec, n.now); err != nil {
		n.t.Fatalf("update night session: %v", err)
	}
}

// toShowTransition leaves the night on its way into its first show, with the
// start still ahead.
func (n *lightsNight) toShowTransition() {
	n.t.Helper()
	n.prepareAndStartPreshow()
	mustNightCommand(n.t, n.api, n.token, "start-night")
	n.mustState("start-night", nightStateTransitionToShow)
}

// crashAfterShowStart sends the show start and then forgets that the session
// recorded it, as a crash between the two would.
func (n *lightsNight) crashAfterShowStart() {
	n.t.Helper()
	n.toShowTransition()
	for i := 0; i < 40; i++ {
		before := n.session()
		n.advance(time.Second)
		n.host.setPlaying("halloween-resting", 0)
		n.tick()
		if n.session().State == nightStateLive {
			if err := n.st.UpdateNightSession(context.Background(), before, n.now); err != nil {
				n.t.Fatalf("restore the session: %v", err)
			}
			if err := n.st.CloseNightCycleOutcome(context.Background(), before.ID, before.Cycle, n.now, store.NightCycleOutcomeUnknown, "test"); err != nil {
				n.t.Fatalf("close the outcome: %v", err)
			}
			n.mustState("crash", nightStateTransitionToShow)
			n.mustStarts("halloween-show", 1)
			return
		}
	}
	n.t.Fatal("the show never started")
}

func (n *lightsNight) toRestingTransition() {
	n.t.Helper()
	n.openToFirstShow()
	n.advance(30 * time.Second)
	n.host.setIdle()
	n.tick()
	n.mustState("show end", nightStateTransitionToResting)
}

func (n *lightsNight) setPlayback(status, playlist string) {
	at := n.now
	n.host.obs.setObs([]observation.Observation{
		statusObservation("player-01", status, at),
		playlistNameObservation("player-01", playlist, at),
		positionMSObservation("player-01", 1000, at),
	})
}

func (n *lightsNight) runFor(d time.Duration, report func()) {
	for end := n.now.Add(d); n.now.Before(end); {
		n.advance(time.Second)
		if report != nil {
			report()
		}
		n.tick()
	}
}

// tickUntil ticks with a fresh report each second until the session reaches want.
func (n *lightsNight) tickUntil(want string, report func()) {
	n.t.Helper()
	for i := 0; i < 15 && n.session().State != want; i++ {
		n.advance(time.Second)
		report()
		n.tick()
	}
	n.mustNotDegraded()
	n.mustState("carried on", want)
}

func TestNightRestart_LiveShowIsAdoptedAndFinishes(t *testing.T) {
	n := newLightsNight(t, "")
	n.openToFirstShow()
	n.restart(time.Minute)

	n.tick()
	if got := mustGetNightSession(t, n.api); got.Session.Transition.Reason != nightRestartCheckingReason || got.Session.Boundary.Reason != nightRestartCheckingReason {
		t.Fatalf("while waiting the API says %q / %q, want the checking reason", got.Session.Transition.Reason, got.Session.Boundary.Reason)
	}

	// A later item of the same playlist is still the show.
	n.advance(time.Second)
	n.setPlayback(fppStatusValuePlaying, "halloween-show")
	n.tick()
	n.mustNotDegraded()
	n.mustState("adopted", nightStateLive)
	if got := mustGetNightSession(t, n.api); got.Session.Transition.Reason == nightRestartCheckingReason {
		t.Fatal("the API still says it is checking after the show was adopted")
	}

	n.endShowIntoResting()
	n.mustStarts("halloween-show", 1)
}

func TestNightRestart_ShowStartedJustBeforeTheCrashIsAdopted(t *testing.T) {
	n := newLightsNight(t, "")
	n.crashAfterShowStart()
	cycle := n.session().Cycle
	n.restart(20 * time.Second)
	n.host.setPlaying("halloween-show", 21000)
	n.tick()

	got := n.session()
	if got.State != nightStateLive || got.Degraded || got.Cycle != cycle || !got.ShowCommitted {
		t.Fatalf("session = %+v, want the same cycle live", got)
	}
	n.runFor(5*time.Second, func() { n.host.setPlaying("halloween-show", 30000) })
	n.mustStarts("halloween-show", 1)
}

// The show anchor was saved but never confirmed; the adopted show also gets
// its own open outcome record.
func TestNightRestart_AcceptedShowStartFoundPlayingOpensItsOutcome(t *testing.T) {
	n := newLightsNight(t, "")
	n.toShowTransition()
	sent := n.now
	n.update(func(r *store.NightSessionRecord) {
		r.ContentAnchorJSON = encodeNightContentAnchor(nightContentAnchor{Purpose: nightAnchorPurposeShow, FPPInstanceID: "player-01", Playlist: "halloween-show", DispatchedAt: sent})
	})
	n.restart(20 * time.Second)
	n.host.setPlaying("halloween-show", 21000)
	n.tick()

	n.mustState("adopted", nightStateLive)
	open, err := n.st.ListOpenNightCycleOutcomes(context.Background())
	if err != nil || len(open) != 1 || open[0].Cycle != n.session().Cycle {
		t.Fatalf("open outcomes = %+v (err %v), want one for the adopted cycle", open, err)
	}
	n.mustStarts("halloween-show", 0)
}

func TestNightRestart_AcceptedShowStartNeverSeenGoesToRestingAndIsNotSentAgain(t *testing.T) {
	for _, savedAnchor := range []bool{true, false} {
		t.Run(fmt.Sprintf("saved=%v", savedAnchor), func(t *testing.T) {
			n := newLightsNight(t, "")
			wantStarts := 1
			if savedAnchor {
				wantStarts = 0
				n.toShowTransition()
				n.update(func(r *store.NightSessionRecord) {
					r.ContentAnchorJSON = encodeNightContentAnchor(nightContentAnchor{Purpose: nightAnchorPurposeShow, FPPInstanceID: "player-01", Playlist: "halloween-show", DispatchedAt: n.now})
				})
			} else {
				n.crashAfterShowStart()
			}
			id, cycle := n.session().ID, n.session().Cycle
			resting := n.count("start:halloween-resting")
			n.restart(5 * time.Minute)

			n.runFor(nightStartConfirmWindow-5*time.Second, n.host.setIdle)
			n.mustNotDegraded()
			n.mustState("inside the window", nightStateTransitionToShow)

			n.tickUntil(nightStateRestingIntershow, n.host.setIdle)
			n.mustStarts("halloween-show", wantStarts)
			n.mustStarts("halloween-resting", resting+1)
			outcomes, err := n.st.ListNightCycleOutcomes(context.Background(), id)
			if err != nil || len(outcomes) != 1 || outcomes[0].Cycle != cycle || outcomes[0].Outcome != store.NightCycleOutcomeUnknown {
				t.Fatalf("outcomes = %+v (err %v), want one unknown for cycle %d", outcomes, err, cycle)
			}
		})
	}
}

func TestNightRestart_AcceptedShowStartWithRestingStillPlayingDegrades(t *testing.T) {
	n := newLightsNight(t, "")
	n.crashAfterShowStart()
	n.restart(10 * time.Second)
	n.runFor(nightStartConfirmWindow+2*time.Second, func() { n.host.setPlaying("halloween-resting", 0) })
	n.mustDegraded("did not report playlist halloween-show playing")
	n.mustStarts("halloween-show", 1)
}

func TestNightRestart_ShowNotStartedYetStartsOnce(t *testing.T) {
	for name, report := range map[string]func(n *lightsNight){
		"resting": func(n *lightsNight) { n.host.setPlaying("halloween-resting", 0) },
		"idle":    func(n *lightsNight) { n.host.setIdle() },
	} {
		t.Run(name, func(t *testing.T) {
			n := newLightsNight(t, "")
			n.toShowTransition()
			n.host.setIdle()
			// The report from before the restart is still current, and must not count.
			n.restart(5 * time.Second)
			n.runFor(3*time.Second, nil)
			n.mustState("before any new report", nightStateTransitionToShow)
			n.mustStarts("halloween-show", 0)

			n.tickUntil(nightStateLive, func() { report(n) })
			n.mustStarts("halloween-show", 1)
		})
	}
}

// A start the previous process recorded as refused was never accepted, so it
// is still tried, with the retry window counted from the restart.
func TestNightRestart_RefusedShowStartIsStillTried(t *testing.T) {
	n := newLightsNight(t, "")
	n.toShowTransition()
	n.update(func(r *store.NightSessionRecord) {
		r.ContentAnchorJSON = encodeNightContentAnchor(nightContentAnchor{
			Purpose: nightAnchorPurposeShow, FPPInstanceID: "player-01", Playlist: "halloween-show",
			FirstAttemptAt: n.now.Add(-time.Minute), AttemptedAt: n.now,
		})
	})
	rec := n.session()
	if _, err := n.st.InsertCommand(context.Background(), store.CommandRecord{
		ID: "refused-1", IdempotencyKey: nightStartKey(rec, nightAnchorPurposeShow, n.now), Action: primitiveStartPlaylist.AuditAction,
		TargetKind: "fpp", TargetID: "player-01", State: "resolved", CreatedAt: n.now, DispatchedAt: &n.now, ResolvedAt: &n.now,
	}); err != nil {
		t.Fatal(err)
	}
	n.restart(nightDispatchRetryWindow)
	n.tickUntil(nightStateLive, n.host.setIdle)
	n.mustStarts("halloween-show", 1)
}

func TestNightRestart_ToRestingAdoptsOrStartsResting(t *testing.T) {
	t.Run("found playing before the start was saved", func(t *testing.T) {
		n := newLightsNight(t, pickupFades)
		n.toRestingTransition()
		starts := n.count("start:halloween-resting")
		n.restart(20 * time.Second)
		landed := len(n.landings())
		for i := 0; i < 3; i++ {
			n.host.setPlaying("halloween-resting", 5000)
			n.tick()
			n.advance(time.Second)
		}
		n.mustNotDegraded()
		n.mustState("adopted", nightStateRestingIntershow)
		n.mustStarts("halloween-resting", starts)
		if after := n.landings()[landed:]; joined(after) != "100" {
			t.Fatalf("gains after the restart = %v, want only the rise to 100, never a dim over resting", after)
		}
	})
	t.Run("start accepted, FPP idle", func(t *testing.T) {
		n := newLightsNight(t, "")
		n.toRestingTransition()
		n.update(func(r *store.NightSessionRecord) {
			r.ContentAnchorJSON = encodeNightContentAnchor(nightContentAnchor{Purpose: nightAnchorPurposeRestingOneShot, FPPInstanceID: "player-01", Playlist: "halloween-resting", DurationMS: 60000, DispatchedAt: n.now})
		})
		starts := n.count("start:halloween-resting")
		n.restart(time.Minute)
		for i := 0; i < 5 && n.session().State != nightStateRestingIntershow; i++ {
			n.host.setIdle()
			n.tick()
			n.advance(time.Second)
		}
		n.mustNotDegraded()
		n.mustState("resting started", nightStateRestingIntershow)
		n.mustStarts("halloween-resting", starts+1)
	})
	t.Run("shutdown asked for", func(t *testing.T) {
		n := newLightsNight(t, "")
		n.toRestingTransition()
		n.update(func(r *store.NightSessionRecord) { r.ShutdownIntent = "fade-out" })
		n.restart(time.Hour)
		n.tick()
		n.mustNotDegraded()
		n.mustState("no wait", nightStateFadingOut)
	})
}

func TestNightRestart_DegradesWithTheReasonAndRestoresTheLights(t *testing.T) {
	states := map[string]func(n *lightsNight){
		nightStateLive:                func(n *lightsNight) { n.openToFirstShow() },
		nightStateTransitionToShow:    func(n *lightsNight) { n.toShowTransition() },
		nightStateTransitionToResting: func(n *lightsNight) { n.toRestingTransition() },
		nightStateRestingIntershow:    func(n *lightsNight) { n.openToFirstShow(); n.endShowIntoResting() },
	}
	cases := []struct {
		name   string
		outage time.Duration
		report func(n *lightsNight)
		want   string
	}{
		{"another playlist", time.Minute, func(n *lightsNight) { n.setPlayback(fppStatusValuePlaying, "something-else") }, "found FPP player-01 playing something-else"},
		{"paused", time.Minute, func(n *lightsNight) { n.setPlayback(fppStatusValuePaused, "halloween-show") }, "found FPP player-01 paused"},
		{"no report", time.Minute, nil, "FPP player-01 has not reported what it is playing"},
		{"too long down", nightRestartMaxOutage + time.Second, func(n *lightsNight) { n.host.setIdle() }, "was stopped for more than 10 minutes"},
	}
	for state, reach := range states {
		for _, tc := range cases {
			t.Run(state+"/"+tc.name, func(t *testing.T) {
				n := newLightsNight(t, pickupFades)
				reach(n)
				n.mustState("setup", state)
				starts := n.count("start:halloween-show") + n.count("start:halloween-resting")
				n.restart(tc.outage)
				landed := len(n.landings())
				report := func() {}
				if tc.report != nil {
					report = func() { tc.report(n) }
				}
				report()
				n.tick()
				if tc.report == nil {
					n.mustNotDegraded()
					n.advance(nightRestartEvidenceWindow)
					n.tick()
				}
				n.mustDegraded(tc.want)
				if after := n.landings()[landed:]; len(after) == 0 || after[len(after)-1] != "100" {
					t.Fatalf("gains after the restart = %v, want the lights back at 100", after)
				}
				n.runFor(5*time.Second, report)
				if got := n.count("start:halloween-show") + n.count("start:halloween-resting"); got != starts {
					t.Fatalf("a degraded session started a playlist (events: %s)", joined(n.events()))
				}
			})
		}
	}
}

// Resting ended while the coordinator was down: inside the limit the next
// show still starts, once.
func TestNightRestart_RestingThatEndedDuringAShortOutageLeadsToOneShow(t *testing.T) {
	n := newLightsNight(t, "")
	n.openToFirstShow()
	n.endShowIntoResting()
	end := n.restingEnd()
	n.restart(end.Sub(n.now) + 30*time.Second)
	for i := 0; i < 10 && n.session().State != nightStateLive; i++ {
		n.host.setIdle()
		n.tick()
		n.advance(time.Second)
	}
	n.mustNotDegraded()
	n.mustState("next show", nightStateLive)
	n.mustStarts("halloween-show", 2)
}

func TestNightRestart_EndOfNightRestingCarriesOnOrDegradesWhenItStopped(t *testing.T) {
	for _, playing := range []bool{true, false} {
		t.Run(fmt.Sprintf("playing=%v", playing), func(t *testing.T) {
			n := newLightsNight(t, "")
			n.openToFirstShow()
			mustNightCommand(t, n.api, n.token, "request-final-show")
			n.advance(30 * time.Second)
			n.host.setIdle()
			n.tick()
			n.advance(time.Second)
			n.tick()
			n.mustState("setup", nightStateEndOfNightResting)
			starts := len(n.events())
			n.restart(time.Minute)
			if playing {
				n.host.setPlaying("halloween-resting", 0)
			} else {
				n.host.setIdle()
			}
			n.tick()
			if playing {
				n.mustNotDegraded()
				n.mustState("carried on", nightStateEndOfNightResting)
				if len(n.events()) != starts {
					t.Fatalf("the restart sent something: %s", joined(n.events()[starts:]))
				}
				return
			}
			n.mustDegraded("FPP is not playing what the night expects")
		})
	}
}

func TestNightRestart_WeatherDelayAndFallbackHoldsComeFirst(t *testing.T) {
	hold := map[string]func(t *testing.T, n *lightsNight) (release func()){
		"weather delay": func(t *testing.T, n *lightsNight) func() {
			set := func(active bool, revision int64) {
				if err := n.st.SetWeatherDelayState(context.Background(), store.WeatherDelayStateRecord{Active: active, Kind: weatherdelay.KindDelay, StartedAt: n.now, StartedBy: "op-1", Revision: revision}); err != nil {
					t.Fatal(err)
				}
			}
			n.h.deps.WeatherDelay = n.st
			set(true, 1)
			return func() { set(false, 2) }
		},
		"fallback program": func(t *testing.T, n *lightsNight) func() {
			holds := fallbackhold.NewService(n.st, n.now.Add(-time.Hour), testLogger())
			n.h.deps.FallbackHolds = holds
			views, err := n.h.deps.FPP.ListInstances(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			views[0].InstanceUUID = &store.FPPInstanceUUIDRecord{UUID: executorKeyTestInstanceUUID}
			n.h.deps.FPP = &fakeFPPLister{views: views}
			recordHoldReport(t, holds, fallbackhold.StateFallback, 1, n.now)
			return func() { recordHoldReport(t, holds, fallbackhold.StateNormal, 2, n.now) }
		},
	}
	for name, apply := range hold {
		t.Run(name, func(t *testing.T) {
			n := newLightsNight(t, "")
			n.toShowTransition()
			release := apply(t, n)
			n.restart(time.Minute)

			// What FPP plays under a hold is not judged, and nothing starts.
			n.runFor(5*time.Second, func() { n.setPlayback(fppStatusValuePlaying, "something-else") })
			n.mustNotDegraded()
			n.mustStarts("halloween-show", 0)

			release()
			n.tickUntil(nightStateLive, n.host.setIdle)
			n.mustStarts("halloween-show", 1)
		})
	}
}

func TestNightRestart_InterruptedCueTheShowWaitsForDegradesAndIsNamed(t *testing.T) {
	cue := strings.Replace(lightsQuietCue, `"offsetMs"`, `"barrier": true, "offsetMs"`, 1)
	n := newLightsNightWithCues(t, pickupFades, cue, "")
	n.toShowTransition()
	n.tick()
	rec := n.session()
	row, err := n.st.GetNightCueOutboxRow(context.Background(), rec.ID, rec.Cycle, nightPhaseEnterShow, "quiet")
	if err != nil {
		t.Fatalf("the cue never ran: %v", err)
	}
	row.State, row.Outcome, row.ResolvedAt = nightCueStateAmbiguous, nightCueOutcomeAmbiguous, &n.now
	if err := n.st.UpdateNightCueOutboxRow(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	n.restart(10 * time.Second)
	n.runFor(3*time.Second, func() { n.host.setPlaying("halloween-resting", 0) })
	n.mustDegraded("while cue quiet was running")
	n.mustStarts("halloween-show", 0)
	if landed := n.landings(); landed[len(landed)-1] != "100" {
		t.Fatalf("gains = %v, want the lights back at 100", landed)
	}
}

// The fade-out ran before the restart. Past the boundary the resting look
// stays dark until the show start has replaced it.
func TestNightRestart_RestingIsNotLitAgainPastTheBoundary(t *testing.T) {
	n := newLightsNight(t, pickupFades)
	n.toShowTransition()
	b, ok := decodeNightBoundary(n.session().BoundaryJSON)
	if !ok || b.ExpectedAt == nil {
		t.Fatal("no show start time")
	}
	for n.now.Before(b.ExpectedAt.Add(-time.Second)) {
		n.advance(time.Second)
		n.host.setPlaying("halloween-resting", 0)
		n.tick()
	}
	if landed := n.landings(); landed[len(landed)-1] != "0" {
		t.Fatalf("gains before the restart = %v, want the fade to 0 last", landed)
	}
	n.awaitShowGain = false
	n.restart(5 * time.Second)
	before := len(n.events())
	for i := 0; i < 5 && n.session().State != nightStateLive; i++ {
		n.host.setPlaying("halloween-resting", 0)
		n.tick()
		n.advance(time.Second)
	}
	n.mustState("launched", nightStateLive)
	after := n.events()[before:]
	start, gain := eventIndex(after, "start:halloween-show"), eventIndex(after, "gain:player-01:100:0s")
	if start < 0 || gain < 0 || gain < start {
		t.Fatalf("events after the restart = %v, want the show start before the gain returns to 100", after)
	}
}

func TestNightEnsureAnchor_ConfirmWindowCountsFromTheRestart(t *testing.T) {
	now := time.Date(2026, 10, 31, 22, 0, 0, 0, time.UTC)
	h, st := nightStartConfirmHandlers(t, now)
	rec := committedShowSession(t, st, now, now.Add(-time.Hour))
	h.nightLoopStartedAt = now.Add(-nightStartConfirmWindow / 2)
	ensure := func(at time.Time) {
		h.nightEnsureAnchor(context.Background(), at, rec, nightAnchorPurposeShow, "player-01", "halloween-show", false, 0, fppIfBusyRefuse)
	}
	ensure(now)
	if got := mustGetCurrentSession(t, st); got.Degraded {
		t.Fatalf("degraded inside the window: %q", got.DegradedReason)
	}
	ensure(now.Add(nightStartConfirmWindow))
	if got := mustGetCurrentSession(t, st); !got.Degraded {
		t.Fatal("not degraded after the window")
	}
}
