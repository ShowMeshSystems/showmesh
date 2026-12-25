package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	assertNightSummaries(t, n.st, eventCategoryNightResumed, nil)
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

// The host lost power and came back with its clock behind. The outage cannot be
// measured, so the night stops there: no fade and no second start.
func TestNightRestart_ClockBehindAfterTheRestartDegrades(t *testing.T) {
	reports := map[string]func(n *lightsNight){
		"FPP idle":        func(n *lightsNight) { n.host.setIdle() },
		"FPP on the show": func(n *lightsNight) { n.host.setPlaying("halloween-show", 21000) },
	}
	states := map[string]func(n *lightsNight){
		"to show": func(n *lightsNight) { n.crashAfterShowStart() },
		"live":    func(n *lightsNight) { n.openToFirstShow() },
	}
	for state, reach := range states {
		for playing, report := range reports {
			for _, reportsStoppedEarlier := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/reports stopped earlier=%v", state, playing, reportsStoppedEarlier), func(t *testing.T) {
					n := newLightsNight(t, pickupFades)
					reach(n)
					if reportsStoppedEarlier {
						at := n.now.Add(-4 * time.Minute)
						n.host.obs.setObs([]observation.Observation{
							statusObservation("player-01", fppStatusValuePlaying, at),
							playlistNameObservation("player-01", "halloween-resting", at),
						})
					}
					n.restart(-3 * time.Minute)
					landed := len(n.landings())
					n.runFor(4*time.Minute, func() { report(n) })
					n.mustDegraded("cannot tell how long it was stopped")
					n.mustStarts("halloween-show", 1)
					if after := joined(n.landings()[landed:]); after != "100" {
						t.Fatalf("gains after the restart = %q, want only the lights restored to 100", after)
					}
				})
			}
		}
	}
}

// Without the saved session at startup nothing tells the states apart, so the
// first session seen is treated as left by the previous process.
func TestNightRestart_SessionUnreadAtStartupIsStillChecked(t *testing.T) {
	n := newLightsNight(t, "")
	n.crashAfterShowStart()
	n.restart(20 * time.Second)
	n.h.nightLeftBefore = NightRestart{SessionUnread: true}
	n.runFor(nightStartConfirmWindow-5*time.Second, n.host.setIdle)
	n.mustState("inside the window", nightStateTransitionToShow)
	n.tickUntil(nightStateRestingIntershow, n.host.setIdle)
	n.mustStarts("halloween-show", 1)
}

func TestReconcileOnStartup_NamesTheSessionEvenWhenItCannotBeRead(t *testing.T) {
	n := newLightsNight(t, "")
	n.toShowTransition()
	rec := n.session()
	got, err := ReconcileNightSessionOnStartup(context.Background(), n.h.deps, n.h.clock, testLogger())
	if err != nil || got.SessionUnread || got.SessionID != rec.ID || !got.StateEnteredAt.Equal(rec.StateEnteredAt) {
		t.Fatalf("restart = %+v (err %v), want session %s entered at %s", got, err, rec.ID, rec.StateEnteredAt)
	}
	deps := n.h.deps
	deps.NightSessions = unreadableNightStore{deps.NightSessions}
	if got, err := ReconcileNightSessionOnStartup(context.Background(), deps, n.h.clock, testLogger()); err == nil || !got.SessionUnread {
		t.Fatalf("restart = %+v (err %v), want an error and an unread session", got, err)
	}
}

type unreadableNightStore struct{ NightSessionStore }

func (unreadableNightStore) GetCurrentNightSession(context.Context) (store.NightSessionRecord, bool, error) {
	return store.NightSessionRecord{}, false, errors.New("the disk did not answer")
}

// An operator's own start during the confirm wait does not hide the night's.
func TestNightRestart_AnOperatorStartDoesNotHideTheShowStart(t *testing.T) {
	n := newLightsNight(t, "")
	n.crashAfterShowStart()
	n.restart(10 * time.Second)
	n.runFor(5*time.Second, n.host.setIdle)
	if _, err := n.st.InsertCommand(context.Background(), store.CommandRecord{
		ID: "operator-1", IdempotencyKey: "operator-1", Action: primitiveStartPlaylist.AuditAction,
		TargetKind: "fpp", TargetID: "player-01", State: "resolved", CreatedAt: n.now, DispatchedAt: &n.now, ResolvedAt: &n.now,
	}); err != nil {
		t.Fatal(err)
	}
	n.runFor(nightStartConfirmWindow-10*time.Second, n.host.setIdle)
	n.mustState("inside the window", nightStateTransitionToShow)
	n.tickUntil(nightStateRestingIntershow, n.host.setIdle)
	n.mustStarts("halloween-show", 1)
}

func (n *lightsNight) onlyOutcome() store.NightCycleOutcomeRecord {
	n.t.Helper()
	rows, err := n.st.ListNightCycleOutcomes(context.Background(), n.session().ID)
	if err != nil || len(rows) != 1 {
		n.t.Fatalf("outcomes = %+v (err %v), want one", rows, err)
	}
	return rows[0]
}

func TestNightRestart_AShowThatCarriesOnIsRecordedByItsOwnEnding(t *testing.T) {
	t.Run("still playing", func(t *testing.T) {
		n := newLightsNight(t, "")
		n.openToFirstShow()
		started := n.onlyOutcome().ShowStartedAt
		n.restart(time.Minute)
		if got := n.onlyOutcome(); got.EndedAt == nil || got.Reason != nightCycleRestartedReason {
			t.Fatalf("outcome before FPP reported = %+v, want the startup outcome", got)
		}
		n.host.setPlaying("halloween-show", 61000)
		n.tick()
		if got := n.onlyOutcome(); got.EndedAt != nil || got.Outcome != "" || !got.ShowStartedAt.Equal(started) {
			t.Fatalf("outcome of the show still playing = %+v, want it open since %s", got, started)
		}
		n.endShowIntoResting()
		if got := n.onlyOutcome(); got.EndedAt == nil || got.Outcome != store.NightCycleOutcomeUnknown || got.Reason != nightCycleUnknownOutcomeReason {
			t.Fatalf("outcome after the show ended = %+v, want what its ending showed", got)
		}
	})
	t.Run("not carried on", func(t *testing.T) {
		n := newLightsNight(t, "")
		n.openToFirstShow()
		n.restart(time.Minute)
		n.setPlayback(fppStatusValuePlaying, "something-else")
		n.tick()
		n.mustDegraded("playing something-else")
		if got := n.onlyOutcome(); got.Outcome != store.NightCycleOutcomeInterrupted || got.Reason != nightCycleRestartedReason {
			t.Fatalf("outcome = %+v, want it left interrupted", got)
		}
	})
	t.Run("stopped by an operator", func(t *testing.T) {
		n := newLightsNight(t, "")
		n.openToFirstShow()
		n.restart(time.Minute)
		rec := n.session()
		n.emergencyStop("stop")
		n.h.nightReopenShowOutcome(context.Background(), rec)
		if got := n.onlyOutcome(); got.EndedAt == nil {
			t.Fatalf("outcome = %+v, want a stopped show to stay closed", got)
		}
	})
}

// Position reports lost while the coordinator was down never make a finished
// show look like one that stopped early.
func TestNightResolveCycleOutcome_AReportFromBeforeTheRestartIsNotAnEarlyStop(t *testing.T) {
	started := time.Date(2026, 10, 31, 20, 0, 0, 0, time.UTC)
	fpp := &fakeFPPLister{views: []FPPInstanceView{fppViewWithUUID("player-01", "instance-uuid-1")}}
	h, st := nightLoopTestHandlersWithEntryEvidence(t, fixedClock(started), &fakeObservationLister{}, fpp)
	playlist := twoEntryShowPlaylist("player-01")
	putPlaylistForTest(t, st, "halloween-show", playlist)
	putPlaylistEntryObservationForTest(t, st, "instance-uuid-1", playlist.FPP.PlaylistName, "mainPlaylist", 0, 1, started.Add(5*time.Second))
	rec := store.NightSessionRecord{ID: "sess-1", StateEnteredAt: started}
	anchor := liveSessionAnchor("player-01", "halloween-show", "halloween-show.fseq", started)
	h.nightLeftBefore = NightRestart{SessionID: "sess-1", StateEnteredAt: started}
	for at, want := range map[time.Time]string{
		started.Add(time.Minute): store.NightCycleOutcomeUnknown,
		started:                  store.NightCycleOutcomeInterrupted,
	} {
		h.nightLoopStartedAt = at
		if got, _ := h.nightResolveCycleOutcome(context.Background(), rec, anchor); got != want {
			t.Errorf("restarted at %s: outcome = %q, want %q", at, got, want)
		}
	}
}

func (n *lightsNight) emergencyStop(level string) {
	n.t.Helper()
	post := func(path, body string) []byte {
		resp, out := doRawRequest(n.t, n.api.Handler, newJSONRequest(n.t, http.MethodPost, "/api/v1/emergency-stop/"+path, body, map[string]string{"Authorization": "Bearer " + n.token}))
		if resp.StatusCode != http.StatusOK {
			n.t.Fatalf("%s: %d %s", path, resp.StatusCode, out)
		}
		return out
	}
	if level != "hard-stop" {
		post(level, `{"idempotencyKey":"stop-1"}`)
		return
	}
	token, _ := decodeMap(n.t, post("hard-stop/arm", `{"idempotencyKey":"arm-1"}`))["armToken"].(string)
	post("hard-stop/fire", fmt.Sprintf(`{"idempotencyKey":"stop-1","armToken":%q}`, token))
}

func TestNightRestart_AStopDuringTheWaitWins(t *testing.T) {
	states := map[string]func(n *lightsNight){
		nightStateLive:             func(n *lightsNight) { n.openToFirstShow() },
		nightStateTransitionToShow: func(n *lightsNight) { n.toShowTransition() },
	}
	stops := map[string]struct {
		send  func(n *lightsNight)
		state string // "" keeps the state the stop found
	}{
		"stop":            {func(n *lightsNight) { n.emergencyStop("stop") }, ""},
		"stop-power-down": {func(n *lightsNight) { n.emergencyStop("stop-power-down") }, nightStateStopped},
		"hard-stop":       {func(n *lightsNight) { n.emergencyStop("hard-stop") }, nightStateStopped},
		"End session":     {func(n *lightsNight) { mustNightCommand(n.t, n.api, n.token, "end-session") }, nightStateStopped},
	}
	for state, reach := range states {
		for name, stop := range stops {
			t.Run(state+"/"+name, func(t *testing.T) {
				n := newLightsNight(t, "")
				reach(n)
				n.restart(time.Minute)
				n.tick()
				if got := mustGetNightSession(t, n.api); got.Session.Transition.Reason != nightRestartCheckingReason {
					t.Fatalf("the restart check is not waiting: %q", got.Session.Transition.Reason)
				}
				starts := n.count("start:halloween-show") + n.count("start:halloween-resting")

				stop.send(n)
				if name != "End session" && n.count("stop") == 0 {
					t.Fatalf("no stop reached FPP (events: %s)", joined(n.events()))
				}
				n.runFor(nightRestartEvidenceWindow+30*time.Second, n.host.setIdle)

				n.mustNotDegraded()
				want := stop.state
				if want == "" {
					want = state
					if n.session().StopHold == nil {
						t.Fatal("the stop did not hold the night")
					}
				}
				n.mustState("after the stop", want)
				if got := n.count("start:halloween-show") + n.count("start:halloween-resting"); got != starts {
					t.Fatalf("a playlist was started after the stop (events: %s)", joined(n.events()))
				}
			})
		}
	}
}

// Activity gets one entry for a night that carries on, and one for a night the
// restart degraded, never both.
func TestNightRestart_ActivityHasOneEntryForTheDecision(t *testing.T) {
	cases := map[string]struct {
		reach            func(n *lightsNight)
		report           func(n *lightsNight)
		pickedUp, reason []string
	}{
		"carries on": {
			func(n *lightsNight) { n.openToFirstShow() },
			func(n *lightsNight) { n.host.setPlaying("halloween-show", 61000) },
			[]string{nightPickedUpSummary}, nil,
		},
		"show adopted": {
			func(n *lightsNight) { n.crashAfterShowStart() },
			func(n *lightsNight) { n.host.setPlaying("halloween-show", 61000) },
			[]string{nightPickedUpShowSummary}, nil,
		},
		"show start never seen": {
			func(n *lightsNight) { n.crashAfterShowStart() },
			func(n *lightsNight) {
				if n.session().State == nightStateTransitionToShow {
					n.host.setIdle()
				}
			},
			[]string{nightPickedUpUnseenStartSummary}, nil,
		},
		"degraded": {
			func(n *lightsNight) { n.openToFirstShow() },
			func(n *lightsNight) { n.setPlayback(fppStatusValuePaused, "halloween-show") },
			nil, []string{"The night is degraded: " + nightDegradedReason(nightDegradedRestartPausedFact, "player-01")},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			n := newLightsNight(t, "")
			tc.reach(n)
			n.restart(time.Minute)
			n.runFor(nightStartConfirmWindow+5*time.Second, func() { tc.report(n) })
			assertNightSummaries(t, n.st, eventCategoryNightResumed, tc.pickedUp)
			assertNightSummaries(t, n.st, eventCategoryNightDegraded, tc.reason)
		})
	}
}

// The store has one connection, so a stuck reopen may not keep it from a stop.
func TestNightRestart_AStuckOutcomeReopenGivesTheStoreBack(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	ctx := context.Background()
	if err := r.st.CloseNightCycleOutcome(ctx, "sess-1", 3, r.now, store.NightCycleOutcomeInterrupted, nightCycleRestartedReason); err != nil {
		t.Fatal(err)
	}
	execRawSQL(t, r.storeDir, slowRowsSQL+`
		CREATE TRIGGER slow_reopen BEFORE UPDATE ON night_cycle_outcomes WHEN NEW.ended_at IS NULL
		BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c, slow_rows d WHERE a.n + b.n + c.n + d.n = NEW.cycle; END;
	`)
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	began := time.Now()
	r.h.nightReopenShowOutcome(bounded, mustGetCurrentSession(t, r.st))
	if took := time.Since(began); took < nightCycleCloseTimeout/2 || took > 5*nightCycleCloseTimeout {
		t.Fatalf("the stuck reopen held the store for %s, want about %s", took, nightCycleCloseTimeout)
	}
	r.fireEmergencyStop("stop", nil)
	rows, err := r.st.ListNightCycleOutcomes(ctx, "sess-1")
	if err != nil || len(rows) != 1 || rows[0].Reason != nightCycleRestartedReason {
		t.Fatalf("outcomes = %+v (err %v), want the startup outcome kept", rows, err)
	}
}
