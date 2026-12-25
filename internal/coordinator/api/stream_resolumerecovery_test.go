package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// This file is Track D seam D-3a's own addition to the change-stream test
// suite (build contract §1.7), added after review: seam E's TestStreamResolumeChangedDeliveredOnNotify/
// TestStreamResolumeChangedNotResentWhenNothingChanged (stream_test.go) are
// the pattern this file follows for the resolumerecovery:default resource.

// mutableResolumeRecoveryConfigStore is a minimal, in-memory ConfigStore
// fake carrying exactly one resolume.recovery revision — controllable by a
// test via setEnabled — mirroring mutableResolumeLister's own "just enough
// to drive the hub" posture (stream_test.go). Every other kind/id this
// interface could be asked about answers "not found"/"empty", since
// nothing in this seam's render path asks about any other kind.
type mutableResolumeRecoveryConfigStore struct {
	mu       sync.Mutex
	hasValue bool
	enabled  bool
}

func (s *mutableResolumeRecoveryConfigStore) setEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hasValue = true
	s.enabled = enabled
}

func (s *mutableResolumeRecoveryConfigStore) GetConfigObject(_ context.Context, kind, id string) (store.ConfigObjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind != config.ResolumeRecoveryConfigKind || !s.hasValue {
		return store.ConfigObjectRecord{}, store.ErrConfigObjectNotFound
	}
	return store.ConfigObjectRecord{Kind: kind, ID: id, CurrentRevision: 1}, nil
}

func (s *mutableResolumeRecoveryConfigStore) GetConfigObjectIncludingDeleted(ctx context.Context, kind, id string) (store.ConfigObjectRecord, error) {
	return s.GetConfigObject(ctx, kind, id)
}

func (s *mutableResolumeRecoveryConfigStore) GetConfigRevision(_ context.Context, kind, id string, revision int64) (store.ConfigRevisionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, err := config.EncodeResolumeRecoveryPayload(s.enabled)
	if err != nil {
		return store.ConfigRevisionRecord{}, err
	}
	return store.ConfigRevisionRecord{Kind: kind, ObjectID: id, Revision: revision, PayloadJSON: payload}, nil
}

func (s *mutableResolumeRecoveryConfigStore) ListConfigRevisions(context.Context, string, string) ([]store.ConfigRevisionRecord, error) {
	return nil, nil
}

func (s *mutableResolumeRecoveryConfigStore) ListConfigObjects(context.Context, string) ([]store.ConfigObjectRecord, error) {
	return nil, nil
}

func (s *mutableResolumeRecoveryConfigStore) ListDeletedConfigObjects(context.Context, string) ([]store.ConfigObjectRecord, error) {
	return nil, nil
}

var _ ConfigStore = (*mutableResolumeRecoveryConfigStore)(nil)

// mutableResolumeRecoveryProvider is a minimal ResolumeRecoveryProvider
// fake, controllable by a test via setRecord/setLastReport/setRestoreResult.
// Restore defaults to errResolumeRecoveryNotConfigured (matching
// noResolumeRecoveryProvider's own posture) until a test calls
// setRestoreResult, reused by resolumerecovery_test.go for the manual
// restore endpoint's own handler tests.
type mutableResolumeRecoveryProvider struct {
	mu                sync.Mutex
	record            []ResolumeRecoveryRecordEntryView
	last              *ResolumeRecoveryRestoreReportView
	restoreRep        ResolumeRecoveryRestoreReportView
	restoreErr        error
	restoreConfigured bool
	unconfigured      bool
}

// setUnconfigured makes Configured() report false — Track G seam G-2's own
// addition, for a test that wires this fake in but wants to simulate a
// resolumeManager currently holding zero instances (distinct from never
// being wired at all, which every existing test already covers via
// [noResolumeRecoveryProvider]).
func (p *mutableResolumeRecoveryProvider) setUnconfigured() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unconfigured = true
}

// Configured defaults to true: every test predating Track G seam G-2
// constructed this fake specifically to simulate "a real Resolume instance
// is configured", and that meaning must not change under them.
func (p *mutableResolumeRecoveryProvider) Configured() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.unconfigured
}

func (p *mutableResolumeRecoveryProvider) setRecord(r []ResolumeRecoveryRecordEntryView) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.record = r
}

func (p *mutableResolumeRecoveryProvider) setLastReport(r *ResolumeRecoveryRestoreReportView) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = r
}

func (p *mutableResolumeRecoveryProvider) Record() []ResolumeRecoveryRecordEntryView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.record
}

func (p *mutableResolumeRecoveryProvider) LastReport() *ResolumeRecoveryRestoreReportView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

// setRestoreResult makes Restore succeed with rep (Principal is overwritten
// with Restore's own principalName argument, matching the real
// implementation's contract per resolumerecovery_interfaces.go's doc
// comment).
func (p *mutableResolumeRecoveryProvider) setRestoreResult(rep ResolumeRecoveryRestoreReportView) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.restoreRep = rep
	p.restoreErr = nil
	p.restoreConfigured = true
}

// setRestoreErr makes Restore fail with err.
func (p *mutableResolumeRecoveryProvider) setRestoreErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.restoreErr = err
	p.restoreConfigured = true
}

func (p *mutableResolumeRecoveryProvider) Restore(_ context.Context, principalName string) (ResolumeRecoveryRestoreReportView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.restoreConfigured {
		return ResolumeRecoveryRestoreReportView{}, errResolumeRecoveryNotConfigured
	}
	if p.restoreErr != nil {
		return ResolumeRecoveryRestoreReportView{}, p.restoreErr
	}
	rep := p.restoreRep
	rep.Principal = principalName
	return rep, nil
}

var _ ResolumeRecoveryProvider = (*mutableResolumeRecoveryProvider)(nil)

// TestStreamResolumeRecoveryChangedOnToggleFlipAndRestore is build contract
// §1.7: the resolumerecovery:default resource moves on the stream both
// when the auto-restore toggle flips and when a restore finishes — the
// property named in the spec's own §10.6 property 1 ("an external process
// subscribes and learns... without polling"), applied here to the restore
// report itself rather than only resolume.reachable.
//
// Breaking: removed the render block's own `if h.updateRendered(key, proj)`
// call (always constructing pending regardless of the diff) — confirmed
// this test still passed (a positive-only test cannot catch a diff that
// fires too often), which is exactly why
// TestStreamResolumeRecoveryChangedNotResentWhenNothingChanged exists
// below; the mutation that actually turns THIS test red is removing the
// pendingFrame append (or the render block) entirely — confirmed and
// restored (see this file's own report).
func TestStreamResolumeRecoveryChangedOnToggleFlipAndRestore(t *testing.T) {
	cs := &mutableResolumeRecoveryConfigStore{}
	cs.setEnabled(true)
	rec := &mutableResolumeRecoveryProvider{}

	api := newStreamTestAPI(Dependencies{
		Nodes: &fakeNodeLister{}, FPP: &fakeFPPLister{}, Observations: &fakeObservationLister{},
		Events: &fakeEventReader{}, Collectors: &fakeCollectorStatusLister{},
		Config: cs, ResolumeRecovery: rec, ResolumeRecoverySettleSeconds: 8,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go api.Hub.Run(ctx)

	srv := httptest.NewServer(api.Handler)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/v1/stream")
	if err != nil {
		t.Fatalf("GET /api/v1/stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)

	if event, _ := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
		t.Fatalf("first event = %q, want stream.start", event)
	}

	// Baseline render: the resource is new, so this always produces one
	// frame regardless of the diff — establishes the "before" state the
	// next two steps each change exactly one fact away from.
	api.Hub.Notify()
	if event, _ := readEventWithTimeout(t, r, 5*time.Second); event != "resolumeRecovery.changed" {
		t.Fatalf("baseline Notify: event = %q, want resolumeRecovery.changed", event)
	}

	// Step 1: the toggle flips true -> false. Must move the resource.
	cs.setEnabled(false)
	api.Hub.Notify()
	event, data := readEventWithTimeout(t, r, 5*time.Second)
	if event != "resolumeRecovery.changed" {
		t.Fatalf("after toggle flip: event = %q, want resolumeRecovery.changed", event)
	}
	var togglePayload struct {
		AutoRestoreEnabled bool `json:"autoRestoreEnabled"`
	}
	if err := json.Unmarshal([]byte(data), &togglePayload); err != nil {
		t.Fatalf("decoding resolumeRecovery.changed data: %v\ndata: %s", err, data)
	}
	if togglePayload.AutoRestoreEnabled {
		t.Errorf("autoRestoreEnabled = true, want false after the toggle flip")
	}

	// Step 2: a restore finishes (LastReport moves from nil to a real
	// report). Must move the resource again, with no toggle change this
	// time — isolating that THIS is what moved it.
	rec.setLastReport(&ResolumeRecoveryRestoreReportView{
		StartedAt: "2026-08-16T00:00:00Z", FinishedAt: "2026-08-16T00:00:01Z",
		Trigger: "manual", Outcome: "restored", Principal: "admin",
		Layers: []ResolumeRecoveryRestoreLayerView{{Layer: "Whole House 1", Result: "restored"}},
	})
	api.Hub.Notify()
	event, data = readEventWithTimeout(t, r, 5*time.Second)
	if event != "resolumeRecovery.changed" {
		t.Fatalf("after restore finished: event = %q, want resolumeRecovery.changed", event)
	}
	var restorePayload struct {
		LastRestore *struct {
			Outcome string `json:"outcome"`
		} `json:"lastRestore"`
	}
	if err := json.Unmarshal([]byte(data), &restorePayload); err != nil {
		t.Fatalf("decoding resolumeRecovery.changed data: %v\ndata: %s", err, data)
	}
	if restorePayload.LastRestore == nil || restorePayload.LastRestore.Outcome != "restored" {
		t.Errorf("lastRestore = %+v, want outcome \"restored\"", restorePayload.LastRestore)
	}
}

// TestStreamResolumeRecoveryChangedSkippedWhenUnconfigured is Track G seam
// G-2's own regression test: replacing the `noResolumeRecoveryProvider`
// type assertion in stream.go's resolumerecovery branch with
// [ResolumeRecoveryProvider.Configured] must still skip the
// "resolumerecovery:default" resource entirely when nothing is configured
// — the exact posture the OLD type assertion gave for an unwired
// dependency, now reachable a second way: a WIRED dependency (this fake,
// not nil) that reports Configured()==false, matching what
// [resolumeManager] does with zero bundles (resolumemanager.go). Before the
// fix this branch ran unconditionally once ANY ResolumeRecoveryProvider was
// wired, which would have published a event.resolumerecovery frame
// claiming resolumeConfigured:true for a coordinator with nothing
// configured — proved wrong here by asserting silence instead.
func TestStreamResolumeRecoveryChangedSkippedWhenUnconfigured(t *testing.T) {
	cs := &mutableResolumeRecoveryConfigStore{}
	cs.setEnabled(true)
	rec := &mutableResolumeRecoveryProvider{}
	rec.setUnconfigured()

	api := newStreamTestAPI(Dependencies{
		Nodes: &fakeNodeLister{}, FPP: &fakeFPPLister{}, Observations: &fakeObservationLister{},
		Events: &fakeEventReader{}, Collectors: &fakeCollectorStatusLister{},
		Config: cs, ResolumeRecovery: rec, ResolumeRecoverySettleSeconds: 8,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go api.Hub.Run(ctx)

	srv := httptest.NewServer(api.Handler)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/v1/stream")
	if err != nil {
		t.Fatalf("GET /api/v1/stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)

	if event, _ := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
		t.Fatalf("first event = %q, want stream.start", event)
	}

	api.Hub.Notify()
	expectNoFrameWithin(t, r, 500*time.Millisecond,
		"resolumeRecovery.changed must not fire while ResolumeRecovery.Configured() is false")
}

// TestStreamResolumeRecoveryChangedNotResentWhenNothingChanged is build
// contract §1.7's quiet-system property: a second Notify with byte-
// identical toggle/record/lastRestore state must not produce a second
// frame. Breaking: production line broken was resolumeRecoveryChangedEventProjection
// changed to also set ServerTime (defeating updateRendered's own diff,
// which — per macroRunChangedEventProjection's identical established
// pattern — must diff on a projection that omits Seq/ServerTime) —
// confirmed this test goes red (a spurious second frame arrived), then
// restored.
func TestStreamResolumeRecoveryChangedNotResentWhenNothingChanged(t *testing.T) {
	cs := &mutableResolumeRecoveryConfigStore{}
	cs.setEnabled(true)
	rec := &mutableResolumeRecoveryProvider{}
	rec.setRecord([]ResolumeRecoveryRecordEntryView{{Layer: "Whole House 1", State: "dark"}})

	api := newStreamTestAPI(Dependencies{
		Nodes: &fakeNodeLister{}, FPP: &fakeFPPLister{}, Observations: &fakeObservationLister{},
		Events: &fakeEventReader{}, Collectors: &fakeCollectorStatusLister{},
		Config: cs, ResolumeRecovery: rec, ResolumeRecoverySettleSeconds: 8,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go api.Hub.Run(ctx)

	srv := httptest.NewServer(api.Handler)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/v1/stream")
	if err != nil {
		t.Fatalf("GET /api/v1/stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)

	if event, _ := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
		t.Fatalf("first event = %q, want stream.start", event)
	}

	// First Notify: genuinely new, so exactly one resolumeRecovery.changed.
	api.Hub.Notify()
	if event, _ := readEventWithTimeout(t, r, 5*time.Second); event != "resolumeRecovery.changed" {
		t.Fatalf("first Notify: event = %q, want resolumeRecovery.changed", event)
	}

	// Second Notify: nothing about the toggle, the record, or the last
	// restore has changed.
	api.Hub.Notify()

	select {
	case ev := <-func() chan string {
		ch := make(chan string, 1)
		go func() {
			event, _, err := nextRealEvent(r)
			if err == nil {
				ch <- event
			}
		}()
		return ch
	}():
		t.Fatalf("second Notify with nothing changed produced a spurious %q event; a quiet system must stay quiet", ev)
	case <-time.After(1 * time.Second):
		// Correct: StreamTickInterval is an hour in newStreamTestAPI, so
		// nothing else could legitimately produce a frame in this window.
	}
}
