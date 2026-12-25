package api

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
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
	var deps Dependencies
	f.nodeAudioTestFixture = newNodeAudioTestFixture(t, func(d *Dependencies) { deps = *d })
	f.api = New(deps, Options{Clock: f.now, Logger: testLogger()})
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
		got.StopUnconfirmedSince == nil || *got.StopUnconfirmedSince != formatTime(since) {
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
	f.wantStop(t, "", time.Time{})
	f.wantEvents(t, stopUnconfirmedEvent, stoppedEvent)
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
	h.failNodeAudioTestStop(ctx, "node-a", testNow, nodeAudioTestStopByOperator)
	f.wantStop(t, "", time.Time{})
	h.failNodeAudioTestStop(ctx, "node-a", testNow.Add(10*time.Second), nodeAudioTestStopByOperator)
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
