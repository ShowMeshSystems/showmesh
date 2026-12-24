package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/sendsignal"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

func dropFailCommandsUpdateTrigger(t *testing.T, storeDir string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(storeDir, "showmesh.db"))
	if err != nil {
		t.Fatalf("open raw connection: %v", err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(context.Background(), `DROP TRIGGER fail_commands_update`); err != nil {
		t.Fatalf("drop fail_commands_update trigger: %v", err)
	}
}

func requireDispatchedAt(t *testing.T, st *store.Store, id string, want time.Time) store.CommandRecord {
	t.Helper()
	rec, err := st.GetCommand(context.Background(), id)
	if err != nil {
		t.Fatalf("get command %s: %v", id, err)
	}
	if rec.DispatchedAt == nil || !rec.DispatchedAt.Equal(want) {
		t.Fatalf("stored dispatched_at = %v, want %v", rec.DispatchedAt, want)
	}
	return rec
}

func requireResultDispatchedAt(t *testing.T, result map[string]any, want time.Time) {
	t.Helper()
	raw, _ := result["dispatchedAt"].(string)
	if got, err := parseTime(raw); err != nil || !got.Equal(want) {
		t.Errorf("result dispatchedAt = %v, want %s", result["dispatchedAt"], want)
	}
}

// publishedMQTTBroker reports its message published, then runs onAwait in
// place of the wait for an answer.
type publishedMQTTBroker struct {
	sends   atomic.Int32
	onAwait func()
}

func (b *publishedMQTTBroker) Publish(ctx context.Context, _, _ string, _ byte, _ bool, _ []byte) error {
	b.sends.Add(1)
	sendsignal.Sent(ctx)
	return nil
}

func (b *publishedMQTTBroker) AwaitResponse(ctx context.Context, _ string, _ broker.ResponseRequest) (broker.Message, error) {
	b.sends.Add(1)
	sendsignal.Sent(ctx)
	b.onAwait()
	return broker.Message{Payload: []byte("true")}, nil
}

func newMQTTInvokeAPI(t *testing.T, clock func() time.Time, brokers MQTTBrokerRegistry, wrap func(CommandStore) CommandStore) (*API, *store.Store, string) {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, clock)
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	deps := showConfigTestDeps(svc, st)
	deps.Commands = st
	if wrap != nil {
		deps.Commands = wrap(st)
	}
	deps.MQTTBrokers = brokers
	api := New(deps, Options{Clock: clock, Logger: testLogger()})
	mustPutShow(t, api, token, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutAction(t, api, token, "relay-check", validShowActionMQTTBooleanBody)
	return api, st, token
}

func invokeForResult(t *testing.T, api *API, id, key, token string) map[string]any {
	t.Helper()
	resp, body := doRawRequest(t, api.Handler, invokeActionRequest(id, key, token))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", resp.StatusCode, body)
	}
	return decodeMap(t, body)["result"].(map[string]any)
}

func TestActionInvokeMQTTDispatchTimeIsStoredWhileTheAnswerIsAwaited(t *testing.T) {
	var st *store.Store
	var during *time.Time
	brokers := &publishedMQTTBroker{onAwait: func() {
		for end := time.Now().Add(3 * time.Second); during == nil && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			rec, err := st.GetCommandByIdempotencyKey(context.Background(), "wait-key")
			if err != nil {
				t.Errorf("read the row during the wait: %v", err)
				return
			}
			if rec.State != "pending" {
				t.Errorf("state during the wait = %q, want pending", rec.State)
			}
			during = rec.DispatchedAt
		}
	}}
	api, opened, token := newMQTTInvokeAPI(t, time.Now, brokers, nil)
	st = opened

	result := invokeForResult(t, api, "relay-check", "wait-key", token)
	if during == nil {
		t.Fatal("dispatched_at was not stored while the answer was still awaited")
	}
	requireDispatchedAt(t, st, result["id"].(string), *during)
	requireResultDispatchedAt(t, result, *during)
}

func TestCueActionMQTTRefusedBeforePublishHasNoDispatchTime(t *testing.T) {
	setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
	_, act := cueActionFixture(t, setup, testNow)
	putConfigForTest(t, setup.st, "show.action", "relay-check", validShowActionMQTTBooleanBody)
	h := newCueActionHandlers(setup, testNow, &fakeResolumeActionDispatcher{})
	h.deps.MQTTBrokers = &fakeMQTTBrokerRegistry{err: broker.ErrResponseFailedBeforePublish}

	o, _ := h.fireOneCueAction(context.Background(), act, "activation-refused", 0, "relay-check",
		cueActivationIssuer{PrincipalID: "system:test"}, func() bool { return false }, func() string { return "" })
	if o.Outcome != outcomeWordFailed {
		t.Errorf("outcome = %q, want failed", o.Outcome)
	}
	rec, err := setup.st.GetCommandByIdempotencyKey(context.Background(), cueActionIdempotencyKey("activation-refused", 0, "relay-check"))
	if err != nil {
		t.Fatalf("get command: %v", err)
	}
	if rec.DispatchedAt != nil {
		t.Errorf("stored dispatched_at = %v, want null", rec.DispatchedAt)
	}
}

// The broker connection here is a real one that never comes up.
func TestActionInvokeMQTTWithTheBrokerConnectionDownHasNoDispatchTime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bm, err := broker.NewBrokerManager(ctx, config.Config{MQTTBroker: "mqtt://127.0.0.1:1", MQTTClientID: "test"}, testLogger(), nil, nil, nil)
	if err != nil {
		t.Fatalf("NewBrokerManager: %v", err)
	}
	brokers := broker.NewRegistry()
	if err := brokers.Register("home-automation", bm); err != nil {
		t.Fatalf("register broker: %v", err)
	}
	api, st, token := newMQTTInvokeAPI(t, fixedClock(testNow), brokers, nil)
	mustPutAction(t, api, token, "relay-on", validShowActionMQTTNoneBody)

	result := invokeForResult(t, api, "relay-on", "down-key", token)
	if result["outcome"] != outcomeWordFailed || result["dispatchedAt"] != nil {
		t.Errorf("outcome = %v, dispatchedAt = %v, want failed and null", result["outcome"], result["dispatchedAt"])
	}
	rec, err := st.GetCommand(context.Background(), result["id"].(string))
	if err != nil {
		t.Fatalf("get command: %v", err)
	}
	if rec.DispatchedAt != nil {
		t.Errorf("stored dispatched_at = %v, want null", rec.DispatchedAt)
	}
}

// failingDispatchTimeStore holds each write that carries only DispatchedAt
// until release closes, then fails it.
type failingDispatchTimeStore struct {
	CommandStore
	release  chan struct{}
	attempts atomic.Int32
	ended    atomic.Int32
	// endedAtFinal is ended's value when the resolving update arrived.
	endedAtFinal atomic.Int32
}

func (s *failingDispatchTimeStore) UpdateCommandOutcome(ctx context.Context, id string, upd store.CommandOutcomeUpdate) error {
	if upd.DispatchedAt != nil && upd.State == nil {
		s.attempts.Add(1)
		defer s.ended.Add(1)
		select {
		case <-s.release:
			return errors.New("injected dispatch-time failure")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if upd.State != nil && *upd.State == "resolved" {
		s.endedAtFinal.Store(s.ended.Load())
	}
	return s.CommandStore.UpdateCommandOutcome(ctx, id, upd)
}

func TestActionInvokeDispatchTimeWriteFailureChangesNothingElse(t *testing.T) {
	release := make(chan struct{})
	var waited time.Duration
	started := time.Now()
	brokers := &publishedMQTTBroker{onAwait: func() {
		waited = time.Since(started)
		close(release)
	}}
	var failing *failingDispatchTimeStore
	api, st, token := newMQTTInvokeAPI(t, fixedClock(testNow), brokers, func(c CommandStore) CommandStore {
		failing = &failingDispatchTimeStore{CommandStore: c, release: release}
		return failing
	})

	started = time.Now()
	result := invokeForResult(t, api, "relay-check", "time-write-fails", token)
	if waited >= actionInvokeBookkeepingBudget {
		t.Errorf("the wait for an answer began after %s, want it not held by the stuck write", waited)
	}
	if got := brokers.sends.Load(); got != 1 {
		t.Errorf("sends = %d, want exactly 1", got)
	}
	if got := failing.attempts.Load(); got != 1 {
		t.Errorf("dispatch-time writes = %d, want exactly 1", got)
	}
	if result["state"] != "resolved" || result["outcome"] != outcomeWordConfirmed {
		t.Errorf("state = %v, outcome = %v, want resolved and confirmed", result["state"], result["outcome"])
	}
	requireDispatchedAt(t, st, result["id"].(string), testNow)
}

func TestReconcileActionInvocationCopiesTheFPPChildDispatchTime(t *testing.T) {
	childSent, ownSent := testNow.Add(-time.Minute), testNow.Add(-2*time.Minute)
	for _, tc := range []struct {
		name       string
		own, child *time.Time
		want       *time.Time
	}{
		{"missing time is copied", nil, &childSent, &childSent},
		{"stored time is kept", &ownSent, &childSent, &ownSent},
		{"unsent child leaves it empty", nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
			deps := showConfigTestDeps(svc, st)
			deps.Commands = st
			ctx := context.Background()
			outer := strandActionInvokeCommand(t, st, "outer", "stop-now", tc.own)
			if _, err := st.InsertCommand(ctx, store.CommandRecord{
				ID: "child", IdempotencyKey: actionInvokeFPPChildIdempotencyKeyPrefix + outer.ID,
				Action: "fpp.stop_playlist", TargetKind: "fpp", TargetID: "bench-fpp",
				IssuerPrincipalID: "operator-1", IssuerPrincipalName: "operator-1",
				ConfirmationMethod: "evidence", State: "pending",
			}); err != nil {
				t.Fatalf("insert child: %v", err)
			}
			if err := st.UpdateCommandOutcome(ctx, "child", store.CommandOutcomeUpdate{DispatchedAt: tc.child}); err != nil {
				t.Fatalf("mark child dispatched: %v", err)
			}
			if n, err := ReconcileStrandedActionInvocations(ctx, deps, fixedClock(testNow), testLogger()); err != nil || n != 1 {
				t.Fatalf("reconcile = %d, %v; want 1 row settled", n, err)
			}
			if tc.want != nil {
				requireDispatchedAt(t, st, outer.ID, *tc.want)
				return
			}
			rec, err := st.GetCommand(ctx, outer.ID)
			if err != nil {
				t.Fatalf("get outer: %v", err)
			}
			if rec.DispatchedAt != nil {
				t.Errorf("dispatched_at = %v, want null", rec.DispatchedAt)
			}
		})
	}
}

func TestCueActionOutcomePersistFailureKeepsTheDispatchTime(t *testing.T) {
	setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
	_, act := cueActionFixture(t, setup, testNow, "song-one-column")
	sentAt := testNow.Add(-time.Second)
	dispatcher := &fakeResolumeActionDispatcher{results: map[string]ResolumeActionResult{
		"launchColumn": {Outcome: ResolumeOutcomeConfirmed, DispatchedAt: &sentAt},
	}}
	h := newCueActionHandlers(setup, testNow, dispatcher)
	installFailCommandsUpdateTrigger(t, setup.storeDir)

	fire := func() bool {
		o, fresh := h.fireOneCueAction(context.Background(), act, "activation-1", 0, "song-one-column",
			cueActivationIssuer{PrincipalID: "system:test"}, func() bool { return false }, func() string { return "" })
		if fresh && o.Outcome != outcomeWordConfirmed {
			t.Errorf("outcome = %q, want confirmed", o.Outcome)
		}
		return fresh
	}
	if !fire() || fire() {
		t.Error("want the first fire sent and the repeat replayed")
	}
	if got := dispatcher.callCount(); got != 1 {
		t.Errorf("sends = %d, want exactly 1", got)
	}
	row, err := setup.st.GetCommandByIdempotencyKey(context.Background(), cueActionIdempotencyKey("activation-1", 0, "song-one-column"))
	if err != nil {
		t.Fatalf("get command: %v", err)
	}
	if row = requireDispatchedAt(t, setup.st, row.ID, sentAt); row.State != "pending" {
		t.Errorf("state = %q, want pending", row.State)
	}

	dropFailCommandsUpdateTrigger(t, setup.storeDir)
	if n, err := ReconcileStrandedActionInvocations(context.Background(), h.deps, fixedClock(testNow.Add(time.Hour)), testLogger()); err != nil || n != 1 {
		t.Fatalf("reconcile = %d, %v; want 1 row settled", n, err)
	}
	if row = requireDispatchedAt(t, setup.st, row.ID, sentAt); row.State != "resolved" {
		t.Errorf("state = %q, want resolved", row.State)
	}
}

// The cue loop's own send signal must still fire for an mqtt action, before
// its answer arrives, or the next action waits for this one's confirmation.
func TestCueActionMQTTKeepsTheCallersSendSignal(t *testing.T) {
	setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
	_, act := cueActionFixture(t, setup, testNow)
	putConfigForTest(t, setup.st, "show.action", "relay-check", validShowActionMQTTBooleanBody)
	h := newCueActionHandlers(setup, testNow, &fakeResolumeActionDispatcher{})
	sent, sentBeforeAnswer := false, false
	h.deps.MQTTBrokers = &publishedMQTTBroker{onAwait: func() { sentBeforeAnswer = sent }}

	o, _ := h.fireOneCueAction(sendsignal.WithHook(context.Background(), func() { sent = true }), act, "activation-mqtt", 0, "relay-check",
		cueActivationIssuer{PrincipalID: "system:test"}, func() bool { return false }, func() string { return "" })
	if o.Outcome != outcomeWordConfirmed {
		t.Fatalf("outcome = %q (%s), want confirmed", o.Outcome, o.OutcomeReason)
	}
	if !sentBeforeAnswer {
		t.Error("the send signal did not reach the cue before the answer")
	}
}

// releaseOnOutcomeAudit frees the held dispatch-time write once the action's
// outcome audit is written.
type releaseOnOutcomeAudit struct {
	identity.Service
	release chan struct{}
}

func (a *releaseOnOutcomeAudit) WriteAudit(ctx context.Context, e identity.AuditEntry) error {
	if e.Kind == identity.AuditOutcome {
		close(a.release)
	}
	return a.Service.WriteAudit(ctx, e)
}

func TestCueActionDispatchTimeWriteRunsBesideTheAuditAndEndsBeforeTheFinalUpdate(t *testing.T) {
	setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
	_, act := cueActionFixture(t, setup, testNow, "song-one-column")
	sentAt := testNow.Add(-time.Second)
	h := newCueActionHandlers(setup, testNow, &fakeResolumeActionDispatcher{results: map[string]ResolumeActionResult{
		"launchColumn": {Outcome: ResolumeOutcomeConfirmed, DispatchedAt: &sentAt},
	}})
	release := make(chan struct{})
	held := &failingDispatchTimeStore{CommandStore: h.deps.Commands, release: release}
	h.deps.Commands = held
	h.deps.Identity = &releaseOnOutcomeAudit{Service: h.deps.Identity, release: release}

	started := time.Now()
	o, _ := h.fireOneCueAction(context.Background(), act, "activation-held", 0, "song-one-column",
		cueActivationIssuer{PrincipalID: "system:test"}, func() bool { return false }, func() string { return "" })
	if took := time.Since(started); took >= actionInvokeBookkeepingBudget {
		t.Errorf("the action took %s, want the held write not to run in front of the audit", took)
	}
	if o.Outcome != outcomeWordConfirmed {
		t.Errorf("outcome = %q, want confirmed", o.Outcome)
	}
	if attempts, ended := held.attempts.Load(), held.endedAtFinal.Load(); attempts != 1 || ended != 1 {
		t.Errorf("dispatch-time writes = %d, ended before the final update = %d, want 1 and 1", attempts, ended)
	}
}
