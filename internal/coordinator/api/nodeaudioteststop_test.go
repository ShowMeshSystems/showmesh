package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

const (
	stopUnconfirmedEvent = "warning audio.test.stop_unconfirmed"
	stoppedEvent         = "informational audio.test.stopped"
)

// stopStateFixture is a node audio test fixture whose clock the test moves.
type stopStateFixture struct {
	*nodeAudioTestFixture
	offset atomic.Int64
}

func newStopStateFixture(t *testing.T) *stopStateFixture {
	t.Helper()
	f := &stopStateFixture{}
	f.nodeAudioTestFixture = newNodeAudioTestFixtureAt(t, f.now, nil)
	return f
}

func (f *stopStateFixture) now() time.Time          { return testNow.Add(time.Duration(f.offset.Load())) }
func (f *stopStateFixture) advance(d time.Duration) { f.offset.Add(int64(d)) }

// report delivers an audio report received now and measured at observedAt. An
// empty state leaves the test out of it.
func (f *stopStateFixture) report(state string, observedAt time.Time) {
	engine := engineObservation(observedAt)
	engine.CollectedAt = f.now()
	obs := []observation.Observation{engine}
	if state != "" {
		obs = append(obs, sessionStateObservation(nodeAudioTestSessionID, state, observedAt, f.now()))
	}
	f.audio.setObservations("node-a", obs)
	f.api.NodeAudioReport(context.Background(), "node-a")
	f.api.h.nodeAudioTestStops.Wait()
}

func (f *stopStateFixture) wantStop(t *testing.T, by string, since time.Time) {
	t.Helper()
	got := f.list(t)
	if by == "" {
		if got.StopUnconfirmed || got.StopUnconfirmedSince != nil || got.StopUnconfirmedBy != "" || got.StopUnconfirmedReason != "" {
			t.Fatalf("stop state = %+v, want none", got)
		}
		return
	}
	if !got.StopUnconfirmed || got.StopUnconfirmedBy != by || !strings.Contains(got.StopUnconfirmedReason, "may still be playing") ||
		got.StopUnconfirmedSince == nil || *got.StopUnconfirmedSince != formatTime(since) && *got.StopUnconfirmedSince != formatTime(since.UTC()) {
		t.Fatalf("stop state = %+v, want unconfirmed by %s since %s", got, by, since)
	}
}

func (f *stopStateFixture) wantEvents(t *testing.T, want ...string) {
	t.Helper()
	if got := f.testEvents(t); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// playThenLoseTheStop plays a test, then presses Stop with the node silent.
func (f *stopStateFixture) playThenLoseTheStop(t *testing.T) time.Time {
	t.Helper()
	f.command(t, "play", playSong)
	f.advance(time.Minute)
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	f.command(t, "stop", "")
	return f.now()
}

func TestNodeAudioTestOperatorStopNotConfirmed(t *testing.T) {
	f := newStopStateFixture(t)
	f.command(t, "play", playSong)
	f.wantStop(t, "", time.Time{})
	since := f.playThenLoseTheStop(t)
	f.wantStop(t, nodeAudioTestStopByOperator, since)

	c := newOpenAPICompiler(t)
	_, body := f.do(t, http.MethodGet, "", "")
	assertMatchesSchema(t, c, "NodeAudioTestResponse", []byte(body))

	// A second lost stop, a refusing node and an unanswered Play keep the
	// first time and add no event.
	f.advance(time.Minute)
	f.command(t, "stop", "")
	f.report("playing", f.now())
	f.command(t, "play", playSong)
	f.pub.awaitErr = nil
	f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "engine is busy")
	f.command(t, "stop", "")
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	f.wantEvents(t, stopUnconfirmedEvent)

	f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "session does not exist")
	f.advance(time.Second)
	f.command(t, "stop", "")
	f.wantStop(t, "", time.Time{})
	f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
}

func TestNodeAudioTestStopClearsOnlyOnNewerReport(t *testing.T) {
	for _, state := range []string{"stopped", "completed", "failed", ""} {
		f := newStopStateFixture(t)
		f.report("playing", f.now())
		since := f.playThenLoseTheStop(t)

		f.report(state, since.Add(-time.Second))
		f.wantStop(t, nodeAudioTestStopByOperator, since)
		f.advance(time.Second)
		f.report(state, f.now())
		f.wantStop(t, nodeAudioTestStopByOperator, since)

		// Arriving late is not enough: the node measured this one before.
		f.advance(20 * time.Second)
		f.report(state, since.Add(-time.Second))
		f.wantStop(t, nodeAudioTestStopByOperator, since)
		for _, running := range []string{"playing", "paused", "stopping", "unknown"} {
			f.report(running, f.now())
			f.wantStop(t, nodeAudioTestStopByOperator, since)
		}
		f.audio.setObservations("node-a", fullReport("stopped"))
		f.api.NodeAudioReport(context.Background(), "node-a")
		f.api.h.nodeAudioTestStops.Wait()
		f.wantStop(t, nodeAudioTestStopByOperator, since)
		f.wantEvents(t, stopUnconfirmedEvent)

		f.report(state, f.now())
		f.wantStop(t, "", time.Time{})
		f.report(state, f.now())
		f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
	}
}

func TestNodeAudioTestStopSurvivesARestart(t *testing.T) {
	f := newStopStateFixture(t)
	since := f.playThenLoseTheStop(t)
	deps := f.api.h.deps
	f.audio.setObservations("node-a", nil)
	f.api = New(deps, Options{Clock: f.now, Logger: testLogger()})
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	f.advance(time.Minute)
	f.report("", f.now())
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	f.advance(time.Minute)
	f.report("", f.now())
	f.wantStop(t, "", time.Time{})
	f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
}

func (f *stopStateFixture) sweep(t *testing.T) int {
	t.Helper()
	n, err := ReconcileStrandedNodeAudioTestStops(context.Background(), f.api.h.deps, f.now, testLogger())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	return n
}

// strand stores a command the way a coordinator that then exits leaves it.
func (f *stopStateFixture) strand(t *testing.T, key, action, params, issuer string) {
	t.Helper()
	if _, err := f.st.InsertCommand(context.Background(), store.CommandRecord{
		ID: key, IdempotencyKey: key, Action: action, TargetKind: "node", TargetID: "node-a", ParamsJSON: params,
		IssuerPrincipalID: issuer, IssuerPrincipalName: issuer, ConfirmationMethod: "evidence", State: "pending",
	}); err != nil {
		t.Fatalf("insert %s: %v", key, err)
	}
}

func TestStrandedNodeAudioTestStopsAreRecordedOnce(t *testing.T) {
	const testParams = `{"sessionId":"node-test"}`
	for _, tc := range []struct{ name, action, params, issuer, by string }{
		{"operator stop", "audio.session.stop", testParams, "admin-1", nodeAudioTestStopByOperator},
		{"automatic stop", "audio.session.stop", testParams, "system:node-audio-test", nodeAudioTestStopByAutomatic},
		{"silence", audioNodeSilenceAction, `{}`, "admin-1", nodeAudioTestStopByOperator},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopStateFixture(t)
			f.command(t, "play", playSong)
			f.advance(time.Minute)
			f.strand(t, "k", tc.action, tc.params, tc.issuer)
			f.strand(t, "other", "audio.session.stop", `{"sessionId":"night-bed"}`, "admin-1")
			sentAt := f.now()
			f.advance(time.Minute)
			f.audio.setObservations("node-a", nil)
			if n := f.sweep(t); n != 1 {
				t.Fatalf("resolved %d commands, want 1", n)
			}
			f.wantStop(t, tc.by, sentAt)
			if rec, err := f.st.GetCommand(context.Background(), "k"); err != nil || rec.ResolvedAt == nil || rec.OutcomeReason != nodeAudioTestStrandedReason {
				t.Errorf("command = %+v (err %v), want it resolved with the reason", rec, err)
			}
			if rec, err := f.st.GetCommand(context.Background(), "other"); err != nil || rec.ResolvedAt != nil {
				t.Errorf("another session's stop = %+v (err %v), want it left alone", rec, err)
			}

			// The retained report comes first after a restart, measured before
			// the stop by a clock that runs ahead. The next one is news.
			retained := f.now().Add(3 * time.Minute)
			f.report("", retained)
			f.wantStop(t, tc.by, sentAt)
			f.advance(time.Minute)
			f.report("", retained)
			f.wantStop(t, tc.by, sentAt)
			f.report("", f.now().Add(5*time.Minute))
			f.wantStop(t, "", time.Time{})
			if n := f.sweep(t); n != 0 {
				t.Errorf("a second restart resolved %d commands, want 0", n)
			}
			f.wantStop(t, "", time.Time{})
			f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
		})
	}
	t.Run("no test", func(t *testing.T) {
		f := newStopStateFixture(t)
		f.strand(t, "k", audioNodeSilenceAction, `{}`, "admin-1")
		if n := f.sweep(t); n != 1 {
			t.Errorf("resolved %d commands, want 1", n)
		}
		f.wantStop(t, "", time.Time{})
		f.wantEvents(t)
	})
	t.Run("state not stored", func(t *testing.T) {
		f := newStopStateFixture(t)
		f.command(t, "play", playSong)
		f.advance(time.Second)
		f.strand(t, "k", audioNodeSilenceAction, `{}`, "admin-1")
		deps := f.api.h.deps
		deps.AudioSessions = failingSessionWrites{AudioSessionStore: f.st}
		if n, err := ReconcileStrandedNodeAudioTestStops(context.Background(), deps, f.now, testLogger()); n != 0 || err != nil {
			t.Fatalf("resolved %d (err %v), want the command kept for the next start", n, err)
		}
		if n := f.sweep(t); n != 1 {
			t.Errorf("the next start resolved %d commands, want 1", n)
		}
		f.wantEvents(t, stopUnconfirmedEvent)
	})
}

// failingSessionWrites fails each write, or holds it until its deadline.
type failingSessionWrites struct {
	AudioSessionStore
	hang bool
}

func (s failingSessionWrites) PutAudioSession(ctx context.Context, rec store.AudioSessionRecord) error {
	if s.hang && rec.ID == nodeAudioTestStopStateID {
		<-ctx.Done()
		return ctx.Err()
	}
	if s.hang {
		return s.AudioSessionStore.PutAudioSession(ctx, rec)
	}
	return errors.New("disk")
}

func TestNodeAudioTestStuckStateWriteIsBounded(t *testing.T) {
	f := newStopStateFixture(t)
	f.command(t, "play", playSong)
	deps := f.api.h.deps
	deps.AudioSessions = failingSessionWrites{AudioSessionStore: f.st, hang: true}
	f.api = New(deps, Options{Clock: f.now, Logger: testLogger()})
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	began := time.Now()
	f.command(t, "stop", "")
	if took := time.Since(began); took < time.Second || took > 6*time.Second {
		t.Errorf("the stop answered after %s, want about 2s", took)
	}
}

func TestNodeAudioTestStopIsRecordedAfterTheCallerLeaves(t *testing.T) {
	f := newStopStateFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.api.h.failNodeAudioTestStop(ctx, "node-a", nodeAudioTestSentStop{at: testNow, by: nodeAudioTestStopByOperator, mayPlay: true}); err != nil {
		t.Fatal(err)
	}
	f.wantStop(t, nodeAudioTestStopByOperator, testNow)
}

func TestNodeAudioTestReplayedStopSaysNothingNew(t *testing.T) {
	f := newStopStateFixture(t)
	f.command(t, "play", playSong)
	stop := func() {
		resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/sessions/node-test/stop", `{"revision":1,"idempotencyKey":"same"}`, f.token))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("stop: status = %d; %s", resp.StatusCode, raw)
		}
	}
	stop()
	f.report("", f.now())
	since := f.playThenLoseTheStop(t)
	f.advance(time.Second)
	stop()
	f.wantStop(t, nodeAudioTestStopByOperator, since)
}

func TestNodeAudioTestStopDuringAPlayIsRecorded(t *testing.T) {
	for _, step := range []string{"clear", "apply", "start"} {
		t.Run(step, func(t *testing.T) {
			f := newStopStateFixture(t)
			f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "engine is busy")
			var since time.Time
			f.pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.session." + step: func() {
				f.advance(time.Second)
				since = f.now()
				f.command(t, "stop", "")
				f.advance(time.Second)
				f.report("", f.now().Add(time.Minute))
			}}
			if got := f.command(t, "play", playSong); got.Outcome != "started" {
				t.Fatalf("play = %+v, want started", got)
			}
			f.wantStop(t, nodeAudioTestStopByOperator, since)
		})
	}
	t.Run("play begins after the stop is sent", func(t *testing.T) {
		f := newStopStateFixture(t)
		f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "engine is busy")
		h, ctx := f.api.h, context.Background()
		sent := h.noteNodeAudioTestStopSent(ctx, "node-a", nodeAudioTestStopByOperator, f.now())()
		if sent.mayPlay {
			t.Fatal("a node with no test is said to have one")
		}
		defer h.nodeAudioTestStarts.begin("node-a")()
		if err := h.failNodeAudioTestStop(ctx, "node-a", sent); err != nil {
			t.Fatal(err)
		}
		f.wantStop(t, nodeAudioTestStopByOperator, sent.at)
	})
}

// A report without the test proves nothing while a Play is about to start one.
func TestNodeAudioTestReportDuringAPlayDoesNotClear(t *testing.T) {
	f := newStopStateFixture(t)
	since := f.playThenLoseTheStop(t)
	started := f.api.h.nodeAudioTestStarts.begin("node-a")
	f.advance(time.Minute)
	f.report("", f.now())
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	started()
	f.report("", f.now())
	f.advance(time.Second)
	f.report("", f.now())
	f.wantStop(t, "", time.Time{})
}

// A lost stop, then a Play whose answers are lost too: a report from between
// the two is newer than the stop but older than the test now playing.
func TestNodeAudioTestReportFromBeforeTheStartEndsNothing(t *testing.T) {
	for _, state := range []string{"completed", ""} {
		f := newStopStateFixture(t)
		f.report("playing", f.now())
		since := f.playThenLoseTheStop(t)
		f.advance(20 * time.Second)
		beforeStart := f.now()
		f.report("playing", beforeStart)
		f.advance(time.Second)
		f.command(t, "play", playSong)
		stored := func() string {
			rec, err := f.st.GetAudioSession(context.Background(), "node-a", nodeAudioTestSessionID)
			if err != nil {
				t.Fatal(err)
			}
			return rec.DesiredJSON
		}
		playing := stored()
		if !strings.Contains(playing, `"media"`) {
			t.Fatalf("stored test = %s, want one that was sent", playing)
		}
		for range 2 {
			f.advance(20 * time.Second)
			f.report(state, beforeStart)
			f.wantStop(t, nodeAudioTestStopByOperator, since)
			if got := stored(); got != playing {
				t.Fatalf("state %q: the stored test became %s, want it unchanged", state, got)
			}
		}
		f.report(state, f.now())
		f.wantStop(t, "", time.Time{})
		if got := stored(); got != nodeAudioTestStoppedDesired {
			t.Errorf("state %q: the stored test is %s, want it marked over", state, got)
		}
		f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
	}
}

// A node whose clock runs ahead must not clear a stop with a report from
// before the test that the broker delivers again.
func TestNodeAudioTestRedeliveredReportDoesNotClear(t *testing.T) {
	const ahead = 5 * time.Minute
	f := newStopStateFixture(t)
	beforePlay := f.now().Add(ahead)
	f.report("", beforePlay)
	f.advance(20 * time.Second)
	f.report("", f.now().Add(ahead))
	since := f.playThenLoseTheStop(t)
	f.advance(time.Minute)
	f.report("", beforePlay)
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	f.report("", f.now().Add(ahead))
	f.wantStop(t, "", time.Time{})
}

func TestNodeAudioTestReportedOverIsNotStoppedAgain(t *testing.T) {
	f := newStopStateFixture(t)
	f.playThenLoseTheStop(t)
	f.openNight(t)
	for range 2 {
		f.advance(time.Minute)
		f.report("completed", f.now())
	}
	sent := f.pub.count()
	for range 4 {
		f.hello(t)
		f.advance(time.Minute)
		f.report("completed", f.now())
	}
	if got := f.pub.count(); got != sent {
		t.Errorf("4 reconnects sent %d commands, want none for a test that is over", got-sent)
	}
	f.command(t, "stop", "")
	f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
}

func TestNodeAudioTestFinishedByItselfIsMarkedOver(t *testing.T) {
	f := newStopStateFixture(t)
	settled := func() bool {
		rec, err := f.st.GetAudioSession(context.Background(), "node-a", nodeAudioTestSessionID)
		if err != nil {
			t.Fatal(err)
		}
		return rec.DesiredJSON == nodeAudioTestStoppedDesired
	}
	old := f.now()
	f.command(t, "play", playSong)
	f.advance(time.Minute)
	f.report("", old) // delivered again from before the test
	f.report("playing", f.now())
	f.advance(20 * time.Second)
	f.report("", old)
	f.report("playing", f.now())
	if settled() {
		t.Fatal("a playing test was marked over")
	}
	f.advance(20 * time.Second)
	f.report("completed", f.now())
	if !settled() {
		t.Fatal("a finished test was not marked over")
	}
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	f.command(t, "stop", "")
	f.wantStop(t, "", time.Time{})
	f.pub.awaitErr = nil
	f.advance(time.Second)
	f.command(t, "play", playSong)
	if settled() {
		t.Error("a new test is still marked over")
	}
}

func TestNodeAudioTestRestartDuringATestReportsNoStop(t *testing.T) {
	f := newStopStateFixture(t)
	f.command(t, "play", playSong)
	f.api = New(f.api.h.deps, Options{Clock: f.now, Logger: testLogger()})
	f.api.StopNodeAudioTestsIfClosed(context.Background())
	f.api.h.nodeAudioTestStops.Wait()
	f.wantStop(t, "", time.Time{})
	f.wantEvents(t)
	if got := f.actions(); got != "clear,apply,start" {
		t.Errorf("commands = %s, want the restart to leave the test alone", got)
	}
}

func TestNodeAudioTestStopClearsOnSilence(t *testing.T) {
	f := newStopStateFixture(t)
	since := f.playThenLoseTheStop(t)
	silence := func(key string) {
		resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/silence", `{"idempotencyKey":"`+key+`"}`, f.token))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("silence: status = %d; %s", resp.StatusCode, raw)
		}
	}
	sessions := []map[string]any{{"sessionId": nodeAudioTestSessionID, "outcome": "stopped", "reason": ""}}
	f.pub.awaitErr = nil
	f.advance(time.Second)
	f.pub.resultsByAction[audioNodeSilenceAction] = audioNodeSilenceAgentEvidence(mqttproto.OutcomeUnconfirmed, sessions)
	silence("one")
	f.wantStop(t, nodeAudioTestStopByOperator, since)

	f.pub.resultsByAction[audioNodeSilenceAction] = audioNodeSilenceAgentEvidence(mqttproto.OutcomeConfirmed, sessions)
	silence("two")
	f.wantStop(t, "", time.Time{})

	// The stored answer to an old Silence says nothing about a newer stop.
	since = f.playAgainThenLoseTheStop(t)
	silence("two")
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent, stopUnconfirmedEvent)
}

func TestNodeAudioTestLostSilenceIsRecorded(t *testing.T) {
	silence := func(t *testing.T, f *stopStateFixture) time.Time {
		t.Helper()
		f.advance(time.Minute)
		doRawRequest(t, f.api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/silence", `{}`, f.token))
		return f.now()
	}
	for name, lose := range map[string]func(*stopStateFixture){
		"no answer": func(f *stopStateFixture) { f.pub.awaitErr = broker.ErrResponseDeadlineExceeded },
		"not sent":  func(f *stopStateFixture) { f.pub.publishErr = errors.New("broker is down") },
		"not confirmed": func(f *stopStateFixture) {
			f.pub.resultsByAction[audioNodeSilenceAction] = audioNodeSilenceAgentEvidence(mqttproto.OutcomeUnconfirmed, nil)
		},
		"refused by the node": func(f *stopStateFixture) {
			f.pub.resultsByAction[audioNodeSilenceAction] = mqttproto.ResultPayload{Outcome: mqttproto.OutcomeRefused, Reason: "unknown operation"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStopStateFixture(t)
			lose(f)
			silence(t, f)
			f.wantStop(t, "", time.Time{})
			f.pub.awaitErr, f.pub.publishErr = nil, nil
			f.report("", f.now())
			f.command(t, "play", playSong)
			lose(f)
			f.wantStop(t, nodeAudioTestStopByOperator, silence(t, f))
			f.wantEvents(t, stopUnconfirmedEvent)
		})
	}
}

func (f *stopStateFixture) playAgainThenLoseTheStop(t *testing.T) time.Time {
	t.Helper()
	f.report("", f.now())
	since := f.playThenLoseTheStop(t)
	f.pub.awaitErr = nil
	return since
}

// Stops sent by the general session route count too, and so does the clear a
// Play begins with, once the node has answered it.
func TestNodeAudioTestStopStateFollowsEveryRoute(t *testing.T) {
	f := newStopStateFixture(t)
	f.command(t, "play", playSong)
	f.advance(time.Minute)
	f.report("playing", f.now())
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	since := f.now()
	resp, raw := doRawRequest(t, f.api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/sessions/node-test/stop", `{"revision":1}`, f.token))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: status = %d; %s", resp.StatusCode, raw)
	}
	f.wantStop(t, nodeAudioTestStopByOperator, since)
	f.pub.awaitErr = nil
	f.advance(time.Second)
	f.command(t, "play", playSong)
	f.wantStop(t, "", time.Time{})
}

func TestNodeAudioTestStopOnANodeWithNoTestRecordsNothing(t *testing.T) {
	f := newStopStateFixture(t)
	f.pub.awaitErr = broker.ErrResponseDeadlineExceeded
	for range 2 {
		f.command(t, "stop", "")
		f.advance(time.Second)
	}
	f.wantStop(t, "", time.Time{})
	f.wantEvents(t)
}

func TestNodeAudioTestLateTimeoutDoesNotUndoAConfirmedStop(t *testing.T) {
	f := newStopStateFixture(t)
	h, ctx := f.api.h, context.Background()
	h.confirmNodeAudioTestStop(ctx, "node-a", testNow.Add(5*time.Second))
	fail := func(at time.Time) {
		if err := h.failNodeAudioTestStop(ctx, "node-a", nodeAudioTestSentStop{at: at, by: nodeAudioTestStopByOperator, mayPlay: true}); err != nil {
			t.Fatal(err)
		}
	}
	fail(testNow)
	f.wantStop(t, "", time.Time{})
	fail(testNow.Add(10 * time.Second))
	h.confirmNodeAudioTestStop(ctx, "node-a", testNow.Add(5*time.Second))
	f.wantStop(t, nodeAudioTestStopByOperator, testNow.Add(10*time.Second))
}

func TestNodeAudioTestAutomaticStopNotConfirmedWhileStarting(t *testing.T) {
	f := newStopStateFixture(t)
	f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "engine is busy")
	f.pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.session.start": func() { f.openNight(t) }}
	f.do(t, http.MethodPost, "/play", playSong)
	f.wantStop(t, nodeAudioTestStopByAutomatic, testNow)
	f.wantEvents(t, stopUnconfirmedEvent)
}

// Not parallel: it shortens the shared retry delay.
func TestNodeAudioTestAutomaticStopNotConfirmedWhenTestsReopen(t *testing.T) {
	old := nodeAudioTestStopRetryDelay
	nodeAudioTestStopRetryDelay = time.Millisecond
	t.Cleanup(func() { nodeAudioTestStopRetryDelay = old })
	f := newStopStateFixture(t)
	f.command(t, "play", playSong)
	f.pub.resultsByAction["audio.session.stop"] = nodeRefusal("stop", "engine is busy")
	f.pub.onAwaitResponseForNode = map[string]func(){"node-a:audio.session.stop": func() {
		req := newJSONRequest(t, http.MethodPut, "/api/v1/config/show.mode", `{"mode":"program"}`, map[string]string{"Authorization": "Bearer " + f.token})
		if resp, body := doRawRequest(t, f.api.Handler, req); resp.StatusCode != http.StatusOK {
			t.Errorf("PUT show.mode: status = %d; %s", resp.StatusCode, body)
		}
	}}
	f.advance(time.Minute)
	f.saveShowMode(t, config.ShowModeShow)
	if got := f.actions(); got != "clear,apply,start,stop" {
		t.Fatalf("commands = %s, want the retries to end when tests reopened", got)
	}
	f.wantStop(t, nodeAudioTestStopByAutomatic, f.now())
	f.wantEvents(t, stopUnconfirmedEvent)
}
