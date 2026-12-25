package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/sendsignal"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/copycheck"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

const surfaceBlackoutAction = "render.surface.blackout"

// stuckStop is one kind of stop sent over the broker, against a real store.
type stuckStop struct {
	st       *store.Store
	storeDir string
	// send dispatches the stop and reports its answer.
	send func(key string) stuckStopAnswer
	// sent returns how many stops have reached the broker.
	sent func() int
	// failSends makes every later send fail before it reaches the broker.
	failSends func()
}

type stuckStopAnswer struct {
	outcome, reason string
	recordLost      bool
	replay          bool
	problem         *v1.Problem
	err             error
}

func newStuckSilence(t *testing.T) *stuckStop {
	setup := newAudioDispatchTestSetup(t, time.Now)
	setup.pub.result = audioNodeSilenceAgentEvidence(mqttproto.OutcomeConfirmed, nil)
	h := New(setup.deps(), Options{Logger: testLogger()}).h
	return &stuckStop{
		st: setup.st, storeDir: setup.storeDir, sent: setup.pub.count,
		failSends: func() { setup.pub.beforePublishErr = errors.New("no broker") },
		send: func(key string) stuckStopAnswer {
			r, problem, err := h.executeAudioNodeSilenceDispatch(context.Background(), time.Now(), AudioNodeSilenceDispatchInput{
				NodeID: "node-a", IdempotencyKey: key, IssuerID: "operator-1", IssuerName: "operator-1",
			})
			return stuckStopAnswer{r.Outcome, r.Reason, r.AttributionDegraded, r.Replay, problem, err}
		},
	}
}

func newStuckBlackout(t *testing.T) *stuckStop {
	setup := newRenderDispatchTestSetup(t, time.Now)
	msg := renderBlackoutResultMessage(t, "node-a", false)
	setup.pub.awaitResult = &msg
	h := New(setup.deps(), Options{Logger: testLogger()}).h
	return &stuckStop{
		st: setup.st, storeDir: setup.storeDir, sent: setup.pub.count,
		failSends: func() { setup.pub.err = errors.New("no broker") },
		send: func(key string) stuckStopAnswer {
			r, problem, err := h.executeRenderDispatch(context.Background(), time.Now(), blackoutInput(key))
			lost := r.OutcomeReason == blackoutUnsavedReason || r.OutcomeReason == blackoutUnconfirmedUnsavedReason
			return stuckStopAnswer{r.Outcome, r.OutcomeReason, lost, r.Replay, problem, err}
		},
	}
}

func blackoutInput(key string) renderDispatchInput {
	return renderDispatchInput{
		Action: surfaceBlackoutAction, NodeID: "node-a", SurfaceID: "wall-1",
		Params: map[string]any{"surfaceId": "wall-1"}, IdempotencyKey: key, DesiredState: "blackout",
		IssuerID: "operator-1", IssuerName: "operator-1",
	}
}

func eachStop(t *testing.T, fn func(t *testing.T, s *stuckStop)) {
	for name, build := range map[string]func(*testing.T) *stuckStop{
		"node silence": newStuckSilence, "surface blackout": newStuckBlackout,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fn(t, build(t))
		})
	}
}

// holdStore occupies the store's only connection until the returned function runs.
func holdStore(t *testing.T, st *store.Store) (release func()) {
	t.Helper()
	held, letGo, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = st.InTx(context.Background(), func(context.Context, *store.Tx) error {
			close(held)
			<-letGo
			return nil
		})
	}()
	<-held
	release = sync.OnceFunc(func() { close(letGo); <-done })
	t.Cleanup(release)
	return release
}

func waitForSent(t *testing.T, s *stuckStop, want int) {
	t.Helper()
	for deadline := time.Now().Add(stopBackstop); s.sent() < want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d stops were sent within %s of the store getting stuck, want %d", s.sent(), stopBackstop, want)
		}
	}
}

func TestStopWrites_AStuckStoreDoesNotHoldUpANodeStop(t *testing.T) {
	eachStop(t, func(t *testing.T, s *stuckStop) {
		release := holdStore(t, s.st)
		answers := make(chan stuckStopAnswer, 2)
		start := time.Now()
		go func() { answers <- s.send("key-1") }()
		waitForSent(t, s, 1)
		t.Logf("sent after %s", time.Since(start))
		// A retry finds no row to answer from, so it is sent as well.
		go func() { answers <- s.send("key-1") }()
		waitForSent(t, s, 2)

		for range 2 {
			a := <-answers
			if a.err != nil || a.problem != nil || a.outcome != "confirmed" || !a.recordLost {
				t.Fatalf("answer = %+v, want a confirmed stop that reports its lost record", a)
			}
		}
		release()

		if a := s.send("key-1"); a.err != nil || a.problem != nil || a.replay || a.recordLost || s.sent() != 3 {
			t.Fatalf("answer after the store recovered = %+v with %d sent, want a third send that was recorded", a, s.sent())
		}
		if a := s.send("key-1"); a.err != nil || a.problem != nil || !a.replay || a.outcome != "confirmed" || s.sent() != 3 {
			t.Fatalf("answer to a recorded key = %+v with %d sent, want a replay and no send", a, s.sent())
		}
	})
}

func TestStopWrites_ANodeStopThatCouldNotBeSentIsRecordedAsUnsent(t *testing.T) {
	eachStop(t, func(t *testing.T, s *stuckStop) {
		s.failSends()
		if a := s.send("key-1"); a.err == nil {
			t.Fatalf("answer = %+v, want an error", a)
		}
		rec, err := s.st.GetCommandByIdempotencyKey(context.Background(), "key-1")
		if err != nil || rec.DispatchedAt != nil {
			t.Fatalf("row = %+v, %v, want one that was never sent", rec, err)
		}
	})
}

func TestStopWrites_ANodeStopWithNoAuditEntryKeepsItsRow(t *testing.T) {
	eachStop(t, func(t *testing.T, s *stuckStop) {
		installFailAuditTrigger(t, s.storeDir)
		if a := s.send("key-1"); a.err != nil || a.problem != nil || a.outcome != "confirmed" || !a.recordLost {
			t.Fatalf("answer = %+v, want a confirmed stop that reports its lost record", a)
		}
		rec, err := s.st.GetCommandByIdempotencyKey(context.Background(), "key-1")
		if err != nil || rec.DispatchedAt == nil || rec.ResolvedAt == nil {
			t.Fatalf("row = %+v, %v, want one that was sent and resolved", rec, err)
		}
	})
}

// slowNodePublisher answers a command only once its row can be read.
type slowNodePublisher struct {
	AudioSessionPublisher
	st *store.Store
}

func (p slowNodePublisher) AwaitResponse(ctx context.Context, req broker.ResponseRequest) (broker.Message, error) {
	sendsignal.Sent(ctx)
	for deadline := time.Now().Add(stopBackstop); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if rec, err := p.st.GetCommandByIdempotencyKey(ctx, "key-1"); err == nil && rec.DispatchedAt != nil {
			return p.AudioSessionPublisher.AwaitResponse(ctx, req)
		}
	}
	return broker.Message{}, errors.New("no row was written while the node had not answered")
}

func TestStopWrites_ANodeStopIsRecordedBeforeTheNodeAnswers(t *testing.T) {
	t.Run("node silence", func(t *testing.T) {
		setup := newAudioDispatchTestSetup(t, time.Now)
		setup.pub.result = audioNodeSilenceAgentEvidence(mqttproto.OutcomeConfirmed, nil)
		deps := setup.deps()
		deps.AudioPublisher = slowNodePublisher{setup.pub, setup.st}
		r, _, err := New(deps, Options{Logger: testLogger()}).h.sendAudioNodeSilence(context.Background(), time.Now(),
			AudioNodeSilenceDispatchInput{NodeID: "node-a", IdempotencyKey: "key-1", IssuerID: "operator-1", IssuerName: "operator-1"})
		if err != nil || r.Outcome != "confirmed" || r.Replay {
			t.Fatalf("result = %+v, %v", r, err)
		}
	})
	t.Run("surface blackout", func(t *testing.T) {
		setup := newRenderDispatchTestSetup(t, time.Now)
		msg := renderBlackoutResultMessage(t, "node-a", false)
		setup.pub.awaitResult = &msg
		deps := setup.deps()
		deps.RenderPublisher = slowNodePublisher{setup.pub, setup.st}
		r, _, err := New(deps, Options{Logger: testLogger()}).h.executeRenderDispatch(context.Background(), time.Now(), blackoutInput("key-1"))
		if err != nil || r.Outcome != "confirmed" || r.Replay {
			t.Fatalf("result = %+v, %v", r, err)
		}
	})
}

func TestStopWrites_TheSilenceRequestReportsItsLostRecord(t *testing.T) {
	setup := newAudioDispatchTestSetup(t, time.Now)
	setup.pub.result = audioNodeSilenceAgentEvidence(mqttproto.OutcomeConfirmed, nil)
	token := mustIssueToken(t, setup.svc, mustCreatePrincipal(t, setup.svc, "operator-1", identity.RoleOperator).ID)
	log := &writeLog{}
	const sent = "sent"
	setup.pub.onAwaitResponse = func() { log.note(sent) }
	deps := setup.deps()
	deps.Identity = loggedIdentity{deps.Identity, log}
	api := New(deps, Options{Logger: testLogger()})
	execRawSQL(t, setup.storeDir, strings.Replace(stickAuditWritesSQL, "<>", "=", 1))

	resp, body := doRawRequest(t, api.Handler, newAudioRequest(t, http.MethodPost, "/api/v1/nodes/node-a/audio/silence", `{}`, token))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"attributionDegraded":true`) {
		t.Fatalf("silence: %d %s, want 200 with the lost record reported", resp.StatusCode, body)
	}
	if at, done := log.at(sent), log.at(silenceDone); at.IsZero() || !at.Before(done) {
		t.Fatalf("the silence was sent at %s, want it before its record finished at %s", at, done)
	}
}

func TestStopWrites_OtherRenderCommandsAreStillRecordedFirst(t *testing.T) {
	setup := newRenderDispatchTestSetup(t, time.Now)
	setup.pub.err = errors.New("no broker")
	in := blackoutInput("key-1")
	in.Action, in.DesiredState = "render.surface.clear", "stopped"
	release := holdStore(t, setup.st)
	h := New(setup.deps(), Options{Logger: testLogger()}).h
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _, err := h.executeRenderDispatch(ctx, time.Now(), in)
	release()
	if err == nil || !strings.Contains(err.Error(), "insert command") || setup.pub.count() != 0 {
		t.Fatalf("clear with a stuck store: %v with %d sent, want its row to come first", err, setup.pub.count())
	}
}

func TestStopWrites_BlackoutReasonsFollowTheCopyRules(t *testing.T) {
	for _, reason := range []string{blackoutUnsavedReason, blackoutUnconfirmedUnsavedReason} {
		if v := copycheck.Check(reason); len(v) != 0 {
			t.Errorf("reason %q breaks the copy rules: %+v", reason, v)
		}
	}
}
