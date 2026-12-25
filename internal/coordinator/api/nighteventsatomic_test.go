package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

var errInjectedNightFailure = errors.New("injected night command failure")

// nightFailurePoint is where an injected failure lands relative to the commit.
type nightFailurePoint int

const (
	nightFailNever nightFailurePoint = iota
	nightFailBeforeCommit
	nightFailAfterCommit
)

type failingNightStore struct {
	NightSessionStore
	at nightFailurePoint
}

func (s *failingNightStore) InTx(ctx context.Context, fn func(context.Context, *store.Tx) error) error {
	err := s.NightSessionStore.InTx(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		if s.at == nightFailBeforeCommit {
			return errInjectedNightFailure
		}
		return nil
	})
	if err == nil && s.at == nightFailAfterCommit {
		return errInjectedNightFailure
	}
	return err
}

type failingAuditedWrite struct {
	identity.Service
	at nightFailurePoint
}

func (s *failingAuditedWrite) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	err := s.Service.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		entry, err := fn(ctx, tx)
		if err == nil && s.at == nightFailBeforeCommit {
			err = errInjectedNightFailure
		}
		return entry, err
	})
	if err == nil && s.at == nightFailAfterCommit {
		return errInjectedNightFailure
	}
	return err
}

// nightEventAppender holds one event until release, then passes it to the store.
type nightEventAppender struct {
	st       *store.Store
	started  chan struct{}
	release  chan struct{}
	deadline bool
}

func (a *nightEventAppender) AppendEvent(ctx context.Context, ev store.EventRecord) (int64, error) {
	_, a.deadline = ctx.Deadline()
	close(a.started)
	<-a.release
	return a.st.AppendEvent(ctx, ev)
}

// blockingCurrentNightStore holds every read of the current session until release.
type blockingCurrentNightStore struct {
	NightSessionStore
	started chan struct{}
	release chan struct{}
}

func (s *blockingCurrentNightStore) GetCurrentNightSession(ctx context.Context) (store.NightSessionRecord, bool, error) {
	close(s.started)
	<-s.release
	return s.NightSessionStore.GetCurrentNightSession(ctx)
}

type nightEventRig struct {
	api      *API
	st       *store.Store
	storeDir string
	token    string
	night    *failingNightStore
	audit    *failingAuditedWrite
}

func newNightEventRig(t *testing.T, adjust func(*Dependencies, *store.Store)) *nightEventRig {
	t.Helper()
	// Real time: the handler's socket write deadline is set from this clock.
	clock := fixedClock(time.Now())
	svc, st, storeDir := newTestIdentityServiceWithStore(t, clock)
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	adminToken := mustIssueToken(t, svc, admin.ID)
	operator := mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator)
	rig := &nightEventRig{
		st: st, storeDir: storeDir, token: mustIssueToken(t, svc, operator.ID),
		night: &failingNightStore{NightSessionStore: st}, audit: &failingAuditedWrite{Service: svc},
	}
	deps, _ := nightControlTestDeps(rig.audit, st)
	deps.NightSessions = rig.night
	if adjust != nil {
		adjust(&deps, st)
	}
	rig.api = New(deps, Options{Clock: clock, Logger: testLogger(), NightReadinessMaxAge: time.Hour})
	mustPutShow(t, rig.api, adminToken, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutShowAction(t, rig.api, adminToken, "lighting-fade-out", validShowActionFPPBody)
	mustCreateNightSessionAsset(t, st, "halloween-2026", "resting-loop", "player-01")
	mustPutNightSession(t, rig.api, adminToken, "halloween-main", validNightSessionBody)
	mustActivateNightSession(t, rig.api, adminToken, "halloween-main")
	return rig
}

func (r *nightEventRig) appliedFor(t *testing.T, command string) []store.EventRecord {
	t.Helper()
	var out []store.EventRecord
	for _, ev := range nightEventsByCategory(t, r.st, eventCategoryNightCommandApplied) {
		if eventDetails(t, ev)["command"] == command {
			out = append(out, ev)
		}
	}
	return out
}

func (r *nightEventRig) sessionState(t *testing.T) string {
	t.Helper()
	cur, ok, err := r.st.GetCurrentNightSession(context.Background())
	if err != nil {
		t.Fatalf("get current night session: %v", err)
	}
	if !ok {
		return ""
	}
	return cur.State
}

// failAppliedEvents makes every applied event write fail. raise is ABORT to undo only
// that statement, or ROLLBACK to undo the whole transaction as a full disk can.
func (r *nightEventRig) failAppliedEvents(t *testing.T, raise string) {
	t.Helper()
	r.failEvents(t, eventCategoryNightCommandApplied, raise)
}

// nightFailAtCommit lets the event insert succeed and breaks the COMMIT that follows it.
const nightFailAtCommit = "COMMIT"

func (r *nightEventRig) failEvents(t *testing.T, category, raise string) {
	t.Helper()
	if raise == nightFailAtCommit {
		r.execRaw(t, `
			CREATE TABLE commit_probe (node_id TEXT REFERENCES nodes (node_id) DEFERRABLE INITIALLY DEFERRED);
			CREATE TRIGGER fail_event AFTER INSERT ON events
			WHEN NEW.category = '`+category+`'
			BEGIN INSERT INTO commit_probe VALUES ('no-such-node'); END;
		`)
		return
	}
	r.execRaw(t, `
		CREATE TRIGGER fail_event BEFORE INSERT ON events
		WHEN NEW.category = '`+category+`'
		BEGIN SELECT RAISE(`+raise+`, 'injected event failure'); END;
	`)
}

func (r *nightEventRig) dropTrigger(t *testing.T, name string) {
	t.Helper()
	r.execRaw(t, `DROP TRIGGER `+name)
}

func (r *nightEventRig) execRaw(t *testing.T, stmt string) {
	t.Helper()
	execRawSQL(t, r.storeDir, stmt)
}

func execRawSQL(t *testing.T, storeDir, stmt string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(storeDir, "showmesh.db"))
	if err != nil {
		t.Fatalf("open raw connection: %v", err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(context.Background(), stmt); err != nil {
		t.Fatalf("run %q: %v", stmt, err)
	}
}

func TestNightEvents_AppliedEventCommitsWithItsCommand(t *testing.T) {
	cases := []struct {
		name, command, stateBefore, stateAfter string
		fail                                   func(*nightEventRig, nightFailurePoint)
	}{
		{"gated", nightCommandPrepareSite, "", nightStatePreparing, func(r *nightEventRig, at nightFailurePoint) { r.audit.at = at }},
		{"exempt", nightCommandEndSession, nightStatePreparing, nightStateStopped, func(r *nightEventRig, at nightFailurePoint) { r.night.at = at }},
	}
	for _, tc := range cases {
		for _, at := range []struct {
			name      string
			point     nightFailurePoint
			committed bool
		}{{"rolled back", nightFailBeforeCommit, false}, {"stopped after commit", nightFailAfterCommit, true}} {
			t.Run(tc.name+" "+at.name, func(t *testing.T) {
				rig := newNightEventRig(t, nil)
				if tc.stateBefore != "" {
					mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
				}
				tc.fail(rig, at.point)

				resp, body := nightCommandRaw(t, rig.api, rig.token, tc.command)
				if resp.StatusCode != http.StatusInternalServerError {
					t.Fatalf("status = %d, want 500 from the injected failure; body: %s", resp.StatusCode, body)
				}

				wantEvents, wantState := 0, tc.stateBefore
				if at.committed {
					wantEvents, wantState = 1, tc.stateAfter
				}
				if got := rig.sessionState(t); got != wantState {
					t.Fatalf("session state = %q, want %q", got, wantState)
				}
				if got := len(rig.appliedFor(t, tc.command)); got != wantEvents {
					t.Fatalf("applied events = %d, want %d", got, wantEvents)
				}
			})
		}
	}
}

func TestNightEvents_RepeatedCommandRecordsThatNoChangeWasNeeded(t *testing.T) {
	rig := newNightEventRig(t, nil)
	first := mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
	mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)

	got := rig.appliedFor(t, nightCommandPrepareSite)
	if len(got) != 2 {
		t.Fatalf("applied events = %d, want one per command", len(got))
	}
	if !strings.HasSuffix(got[0].Summary, " was applied.") || !strings.HasSuffix(got[1].Summary, " needed no change.") {
		t.Fatalf("summaries = %q, %q", got[0].Summary, got[1].Summary)
	}
	if d := eventDetails(t, got[1]); d["sessionId"] != first.Session.ID || d["outcome"] != nightOutcomeIdempotentNoOp {
		t.Fatalf("details = %v, want session %s and outcome %s", d, first.Session.ID, nightOutcomeIdempotentNoOp)
	}
}

func TestNightEvents_AuditFailureStillLeavesOneAppliedEvent(t *testing.T) {
	rig := newNightEventRig(t, nil)
	installFailAuditTrigger(t, rig.storeDir)

	for _, command := range []string{nightCommandPrepareSite, nightCommandEndSession} {
		out := mustNightCommand(t, rig.api, rig.token, command)
		if !out.Command.AttributionDegraded {
			t.Fatalf("%s: attributionDegraded = false, so the audit write did not fail", command)
		}
		got := rig.appliedFor(t, command)
		if len(got) != 1 {
			t.Fatalf("%s: applied events = %d, want exactly 1", command, len(got))
		}
		if d := eventDetails(t, got[0]); d["sessionId"] != out.Session.ID {
			t.Fatalf("%s: details = %v, want session %s", command, d, out.Session.ID)
		}
	}
}

func TestNightEvents_FailedEventWriteNeverFailsTheCommand(t *testing.T) {
	for _, auditFails := range []bool{false, true} {
		rig := newNightEventRig(t, nil)
		rig.failAppliedEvents(t, "ABORT")
		if auditFails {
			installFailAuditTrigger(t, rig.storeDir)
		}
		for _, step := range []struct{ command, state string }{
			{nightCommandPrepareSite, nightStatePreparing}, {nightCommandEndSession, nightStateStopped},
		} {
			mustNightCommand(t, rig.api, rig.token, step.command)
			if got := rig.sessionState(t); got != step.state {
				t.Fatalf("%s (audit fails: %v): state = %q, want %q", step.command, auditFails, got, step.state)
			}
		}
		if got := len(nightEventsByCategory(t, rig.st, eventCategoryNightCommandApplied)); got != 0 {
			t.Fatalf("applied events = %d, so the event write did not fail", got)
		}
	}
}

func TestNightEvents_EventFailureThatRollsBackNeverFailsAStopCommand(t *testing.T) {
	for command, state := range map[string]string{
		nightCommandEndSession:            nightStateStopped,
		nightCommandPowerDownPresentation: nightStateFadingOut,
		nightCommandFadeOutNight:          nightStateFadingOut,
	} {
		t.Run(command, func(t *testing.T) {
			healthy := newNightEventRig(t, nil)
			mustNightCommand(t, healthy.api, healthy.token, nightCommandPrepareSite)
			mustNightCommand(t, healthy.api, healthy.token, command)
			if got := healthy.sessionState(t); got != state {
				t.Fatalf("state with a working event history = %q, want %q", got, state)
			}

			rig := newNightEventRig(t, nil)
			mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
			rig.failAppliedEvents(t, "ROLLBACK")

			out := mustNightCommand(t, rig.api, rig.token, command)
			if out.Command.Outcome != nightOutcomeApplied || out.Command.AttributionDegraded {
				t.Fatalf("command = %+v, want applied with its audit entry", out.Command)
			}
			if got := rig.sessionState(t); got != state {
				t.Fatalf("state = %q, want %q", got, state)
			}
			if got := len(rig.appliedFor(t, command)); got != 0 {
				t.Fatalf("applied events = %d, so the event write did not fail", got)
			}
		})
	}
}

func TestNightEvents_EventFailureThatRollsBackNeverFailsAGatedCommand(t *testing.T) {
	rig := newNightEventRig(t, nil)
	rig.failAppliedEvents(t, "ROLLBACK")

	out := mustNightCommand(t, rig.api, rig.token, nightCommandPrepareSite)
	if out.Command.Outcome != nightOutcomeApplied || out.Command.AttributionDegraded {
		t.Fatalf("command = %+v, want applied with its audit entry", out.Command)
	}
	if got := rig.sessionState(t); got != nightStatePreparing {
		t.Fatalf("state = %q, want %q", got, nightStatePreparing)
	}
}

func TestNightEvents_EmergencyStopRecordsNoAppliedEvent(t *testing.T) {
	ctx := context.Background()
	for name, run := range map[string]func(*handlers) v1.EmergencyStopNightSessionOutcome{
		"power down": func(h *handlers) v1.EmergencyStopNightSessionOutcome {
			out, _ := h.nightEmergencyPowerDown(ctx, testNow, identity.AuditEntry{}, nightPowerDownRelease)
			return out
		},
		"end session": func(h *handlers) v1.EmergencyStopNightSessionOutcome {
			out, _ := h.nightEmergencyEndSession(ctx, testNow, identity.AuditEntry{}, func(store.NightSessionRecord) {})
			return out
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, st := nightLoopTestHandlers(t, fixedClock(testNow), &fakeObservationLister{})
			if err := st.CreateNightSession(ctx, store.NightSessionRecord{
				ID: "sess-1", ConfigObjectID: "halloween-main", ConfigRevision: 1,
				State: nightStateLive, StateEnteredAt: testNow, Cycle: 1,
			}, testNow); err != nil {
				t.Fatalf("create night session: %v", err)
			}
			if out := run(h); out.Outcome != nightOutcomeApplied {
				t.Fatalf("outcome = %+v, want applied", out)
			}
			if got := len(nightEventsByCategory(t, st, eventCategoryNightCommandApplied)); got != 0 {
				t.Fatalf("applied events = %d, want 0", got)
			}
		})
	}
}

func TestNightEvents_AutomaticReadinessRerunRecordsNoAppliedEvent(t *testing.T) {
	api, st, token, advance, obs := setupNightControlFixture(t, time.Minute)
	runToPreshow(t, api, token, obs, testNow)
	advance(2 * time.Minute)
	setHealthyFPPReachable(obs, testNow.Add(2*time.Minute))
	mustNightCommand(t, api, token, nightCommandStartNight)

	if got := len(nightEventsByCategory(t, st, eventCategoryNightReadinessComplete)); got != 2 {
		t.Fatalf("readiness runs = %d, want 2, so Start night did not rerun readiness", got)
	}
	counts := map[any]int{}
	for _, ev := range nightEventsByCategory(t, st, eventCategoryNightCommandApplied) {
		counts[eventDetails(t, ev)["command"]]++
	}
	if counts[nightCommandRunReadiness] != 1 || counts[nightCommandStartNight] != 1 {
		t.Fatalf("applied events by command = %v, want one run-readiness and one start-night", counts)
	}
}

// sendNightCommand posts to a real server and requires the whole body to arrive.
func sendNightCommand(t *testing.T, client *http.Client, url, token, command, body string) (int, v1.Problem) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/api/v1/night/commands/"+command, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("no response while the event history was blocked: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("response body did not finish while the event history was blocked: %v", err)
	}
	var p v1.Problem
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decode problem: %v; body: %s", err, raw)
	}
	return resp.StatusCode, p
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestNightEvents_RefusalArrivesBeforeItsEventAndSurvivesDisconnect(t *testing.T) {
	cases := []struct {
		name, command, body string
		status              int
		blockRead           bool
	}{
		{"event write blocked", nightCommandRunReadiness, `{}`, http.StatusConflict, false},
		{"session read blocked", nightCommandPrepareSite, `{"force":true}`, http.StatusBadRequest, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var appender *nightEventAppender
			rig := newNightEventRig(t, func(d *Dependencies, st *store.Store) {
				if !tc.blockRead {
					appender = &nightEventAppender{st: st, started: started, release: release}
					d.WeatherDelayEvents = appender
					return
				}
				d.NightSessions = &blockingCurrentNightStore{NightSessionStore: st, started: started, release: release}
			})

			disconnected, finished := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				go func() { <-r.Context().Done(); close(disconnected) }()
				rig.api.Handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			released := false
			defer func() {
				if !released {
					close(release)
				}
			}()

			client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
			status, p := sendNightCommand(t, client, srv.URL, rig.token, tc.command, tc.body)
			if status != tc.status {
				t.Fatalf("status = %d, want %d; problem: %+v", status, tc.status, p)
			}
			waitClosed(t, started, "the event record to start")
			if got := len(nightEventsByCategory(t, rig.st, eventCategoryNightCommandRefused)); got != 0 {
				t.Fatalf("refused events while blocked = %d, want 0", got)
			}

			client.CloseIdleConnections()
			waitClosed(t, disconnected, "the server to see the client disconnect")
			close(release)
			released = true
			waitClosed(t, finished, "the handler to finish")

			got := nightEventsByCategory(t, rig.st, eventCategoryNightCommandRefused)
			if len(got) != 1 {
				t.Fatalf("refused events = %d, want 1", len(got))
			}
			if d := eventDetails(t, got[0]); d["command"] != tc.command || d["sessionId"] != "" || d["reason"] != p.Detail {
				t.Fatalf("details = %v, want %s, no session, reason %q", d, tc.command, p.Detail)
			}
			if appender != nil && !appender.deadline {
				t.Fatal("the refusal was recorded with no time limit")
			}
		})
	}
}
