package api

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

func assertNightSummaries(t *testing.T, st *store.Store, category string, want []string) {
	t.Helper()
	var got []string
	for _, ev := range nightEventsByCategory(t, st, category) {
		got = append(got, ev.Summary)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s events:\n%s\nwant:\n%s", category, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func createNightChangeSession(t *testing.T, st *store.Store, state string) store.NightSessionRecord {
	t.Helper()
	if err := st.CreateNightSession(context.Background(), store.NightSessionRecord{
		ID: "sess-1", ConfigObjectID: "halloween-main", ConfigRevision: 1,
		State: state, StateEnteredAt: testNow, Cycle: 1,
	}, testNow); err != nil {
		t.Fatalf("create night session: %v", err)
	}
	return mustGetCurrentSession(t, st)
}

// Every write of a night session has to pass the one place that records its events.
// It looks at every mention of the store methods, so a method value counts too.
func TestNightSessionIsWrittenOnlyWhereItsEventsAreRecorded(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("list package files: %v (%d found)", err, len(files))
	}
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n := nightSessionWriteMentions(t, src)
		if f == "nightchangeevents.go" {
			seen = n
		} else if n > 0 {
			t.Errorf("%s writes a night session directly; use nightUpdateSessionTx or nightCreateSessionTx", f)
		}
	}
	if seen != 2 {
		t.Fatalf("nightchangeevents.go has %d session writes, want 2, so this check no longer matches the code", seen)
	}

	for _, body := range []string{"tx.UpdateNightSession(ctx)", "write := tx.UpdateNightSession; write(ctx)", "(*store.Tx).CreateNightSession(tx, ctx)"} {
		if n := nightSessionWriteMentions(t, []byte("package p\nfunc f() { "+body+" }")); n != 1 {
			t.Errorf("%q: found %d session writes, want 1", body, n)
		}
	}
}

func nightSessionWriteMentions(t *testing.T, src []byte) int {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	n := 0
	ast.Inspect(file, func(node ast.Node) bool {
		if sel, ok := node.(*ast.SelectorExpr); ok && (sel.Sel.Name == "CreateNightSession" || sel.Sel.Name == "UpdateNightSession") {
			n++
		}
		return true
	})
	return n
}

func TestNightChangeEvents_DegradedOnceThenRecoveredByANewNight(t *testing.T) {
	rig := newNightEventRig(t, nil)
	mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
	h := &handlers{deps: rig.api.h.deps, clock: fixedClock(testNow), logger: testLogger()}
	reason := nightDegradedReason(nightDegradedStartTimeLostFact)
	stale := mustGetCurrentSession(t, rig.st)
	for range 3 {
		h.nightDegradeSession(context.Background(), testNow, stale, reason)
	}

	degraded := nightEventsByCategory(t, rig.st, eventCategoryNightDegraded)
	if len(degraded) != 1 {
		t.Fatalf("degraded events = %d, want 1", len(degraded))
	}
	if degraded[0].Severity != "warning" || degraded[0].Summary != "The night is degraded: "+reason || eventDetails(t, degraded[0])["reason"] != reason {
		t.Fatalf("degraded event = %q %q %s", degraded[0].Severity, degraded[0].Summary, degraded[0].Details)
	}

	mustNightCommand(t, rig.api, rig.token, nightCommandEndSession)
	assertNightSummaries(t, rig.st, eventCategoryNightRecovered, nil)
	next := mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)

	recovered := nightEventsByCategory(t, rig.st, eventCategoryNightRecovered)
	if len(recovered) != 1 || recovered[0].Summary != "A new night replaced the degraded one." || eventDetails(t, recovered[0])["sessionId"] != next.Session.ID {
		t.Fatalf("recovered events = %+v, want one for session %s", recovered, next.Session.ID)
	}
	changed := nightEventsByCategory(t, rig.st, eventCategoryNightStateChanged)
	if len(changed) != 3 {
		t.Fatalf("state events = %d, want prepared, ended, prepared", len(changed))
	}
	if d := eventDetails(t, changed[2]); d["from"] != nightStateStopped || d["to"] != nightStatePreparing {
		t.Fatalf("last state event details = %v, want stopped to preparing", d)
	}
}

func TestNightChangeEvents_RestartThatCannotCarryOnRecordsDegradedOnce(t *testing.T) {
	_, st := nightLoopTestHandlers(t, fixedClock(testNow), &fakeObservationLister{})
	createNightChangeSession(t, st, nightStateTransitionToResting)
	deps := Dependencies{NightSessions: st}
	for range 2 {
		restart, err := ReconcileNightSessionOnStartup(context.Background(), deps, fixedClock(testNow), testLogger())
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		loop := NewNightLoop(deps, Options{Clock: fixedClock(testNow), Logger: testLogger(), NightLoopInterval: time.Hour})
		loop.CheckRestart(restart)
		loop.h.nightTick(context.Background(), testNow)
		loop.h.nightTick(context.Background(), testNow)
	}
	assertNightSummaries(t, st, eventCategoryNightDegraded, []string{"The night is degraded: " + nightDegradedReason(nightDegradedRestartUnknownFact)})
	assertNightSummaries(t, st, eventCategoryNightStateChanged, nil)
}

func TestNightChangeEvents_RolledBackChangeLeavesNoEvent(t *testing.T) {
	h, st := nightLoopTestHandlers(t, fixedClock(testNow), &fakeObservationLister{})
	rec := createNightChangeSession(t, st, nightStateLive)
	failing := &failingNightStore{NightSessionStore: st, at: nightFailBeforeCommit}
	h.deps.NightSessions = failing
	end := func() {
		h.nightCommit(context.Background(), testNow, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
			cur.State, cur.Degraded, cur.DegradedReason = nightStateTransitionToResting, true, nightDegradedReason(nightDegradedNoReasonFact)
			return cur
		})
	}

	end()
	if got := mustGetCurrentSession(t, st); got.State != nightStateLive || got.Degraded {
		t.Fatalf("session = %q degraded %v, want the change rolled back", got.State, got.Degraded)
	}
	assertNightSummaries(t, st, eventCategoryNightStateChanged, nil)
	assertNightSummaries(t, st, eventCategoryNightDegraded, nil)

	failing.at = nightFailNever
	end()
	assertNightSummaries(t, st, eventCategoryNightStateChanged, []string{"The show ended."})
	if got := len(nightEventsByCategory(t, st, eventCategoryNightDegraded)); got != 1 {
		t.Fatalf("degraded events = %d, want 1", got)
	}
}

func TestNightChangeEvents_AFailedEventNeverHoldsTheNightBack(t *testing.T) {
	for _, raise := range []string{"ABORT", "ROLLBACK", nightFailAtCommit} {
		t.Run(raise, func(t *testing.T) {
			rig := newNightEventRig(t, nil)
			mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
			before := len(nightEventsByCategory(t, rig.st, eventCategoryNightStateChanged))
			rig.failEvents(t, eventCategoryNightStateChanged, raise)
			h := &handlers{deps: rig.api.h.deps, clock: fixedClock(testNow), logger: testLogger()}

			rec := mustGetCurrentSession(t, rig.st)
			h.nightCommit(context.Background(), testNow, rec.ID, rec.State, func(cur store.NightSessionRecord) store.NightSessionRecord {
				cur.State = nightStatePreshow
				return cur
			})
			if got := rig.sessionState(t); got != nightStatePreshow {
				t.Fatalf("state after the loop's change = %q, want preshow", got)
			}
			out := mustNightCommand(t, rig.api, rig.token, nightCommandEndSession)
			if got := rig.sessionState(t); got != nightStateStopped {
				t.Fatalf("state after End session = %q, want stopped", got)
			}
			if !strings.Contains(out.Command.Reason, nightEventUnsavedReason) {
				t.Fatalf("reason = %q, want it to say the event history has no entry", out.Command.Reason)
			}
			mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
			if got := rig.sessionState(t); got != nightStatePreparing {
				t.Fatalf("state after Prepare site = %q, want preparing", got)
			}
			if got := len(nightEventsByCategory(t, rig.st, eventCategoryNightStateChanged)); got != before {
				t.Fatalf("state events = %d, want %d, so the event write did not fail", got, before)
			}
		})
	}
}

func TestNightChangeEvents_StopHoldAndResumeShow(t *testing.T) {
	r := newResumeHarness(t)
	r.createLiveSession()
	r.levelOneStop()
	r.tickIdle(3)
	assertNightSummaries(t, r.st, eventCategoryNightStateChanged, nil)

	if code, body := r.post("/api/v1/night/commands/resume-show", ``); code != http.StatusAccepted {
		t.Fatalf("resume-show: %d %s, want 202", code, body)
	}
	r.tickIdle(1)
	assertNightSummaries(t, r.st, eventCategoryNightStateChanged, []string{"The show is starting again from the top.", "The show started."})
}

func TestNightChangeEvents_WeatherDelayResume(t *testing.T) {
	for _, tc := range []struct {
		state string
		want  []string
	}{
		{nightStateLive, []string{"The show is starting again from the top."}},
		{nightStateRestingIntershow, nil},
	} {
		t.Run(tc.state, func(t *testing.T) {
			r := newResumeHarness(t)
			r.createSession(store.NightSessionRecord{State: tc.state, StateEnteredAt: r.now.Add(-time.Minute), Cycle: 3})
			r.h.weatherDelayResumeNightSession(context.Background(), r.now, r.h.nightStops().askStart())
			assertNightSummaries(t, r.st, eventCategoryNightStateChanged, tc.want)
		})
	}
}

func TestNightChangeEvents_ASlowPruneDoesNotCostTheEvent(t *testing.T) {
	r := newResumeHarness(t)
	r.createSession(store.NightSessionRecord{State: nightStateLive, StateEnteredAt: r.now, Cycle: 1})
	execRawSQL(t, r.storeDir, slowRowsSQL+`
		INSERT INTO events (recorded_at, source, resource_kind, resource_id, category, severity, summary, details)
		VALUES ('2000-01-01T00:00:00.000000000Z', 'test', 'node', 'n1', 'expired', 'informational', 'Expired.', '{}');
		CREATE TRIGGER slow_prune BEFORE DELETE ON events
		BEGIN SELECT count(*) FROM slow_rows a, slow_rows b, slow_rows c WHERE a.n + b.n + c.n = OLD.seq; END;
	`)
	move := func(from, to string) {
		r.h.nightCommit(context.Background(), r.now, "sess-1", from, func(cur store.NightSessionRecord) store.NightSessionRecord {
			cur.State = to
			return cur
		})
	}

	move(nightStateLive, nightStateTransitionToResting)
	move(nightStateTransitionToResting, nightStateRestingIntershow)
	assertNightSummaries(t, r.st, eventCategoryNightStateChanged, []string{"The show ended.", "The display is resting until the next show."})
	if got := len(nightEventsByCategory(t, r.st, "expired")); got != 1 {
		t.Fatalf("expired events = %d, want 1: a night event must not prune", got)
	}

	execRawSQL(t, r.storeDir, `DROP TRIGGER slow_prune`)
	if _, err := r.st.AppendEvent(context.Background(), nightEventRecord(r.now, "other", "informational", "Another writer.", nil)); err != nil {
		t.Fatalf("append an ordinary event: %v", err)
	}
	if got := len(nightEventsByCategory(t, r.st, "expired")); got != 0 {
		t.Fatalf("expired events after an ordinary event = %d, want 0: it still has to prune", got)
	}
}
