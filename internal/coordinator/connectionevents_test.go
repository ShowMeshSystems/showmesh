package coordinator

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/collector"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fpp"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/resolume"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

var connectionTestStart = time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)

type connectionCase struct {
	name, source      string
	kind              observation.ResourceKind
	signal            observation.SignalID
	lost, returned    string
	lostText, backTxt string
}

var connectionCases = []connectionCase{
	{"fpp", "fpp-rest", observation.ResourceFPP, fpp.SignalReachable, "fpp.lost", "fpp.returned",
		"FPP player main stopped answering. Check its power and network.", "FPP player main is answering again."},
	{"resolume", "resolume-rest", observation.ResourceResolume, resolume.SignalReachable, "resolume.lost", "resolume.returned",
		"Resolume main stopped answering. Check that Arena is running and its computer is on the network.", "Resolume main is answering again."},
}

func (cc connectionCase) obs(t *testing.T, state observation.State, sec int) observation.Observation {
	t.Helper()
	res := observation.ResourceRef{Kind: cc.kind, ID: "main"}
	at := connectionTestStart.Add(time.Duration(sec) * time.Second)
	opts := []observation.Option{observation.WithSource(cc.source), observation.WithCollectedAt(at)}
	var o observation.Observation
	var err error
	switch state {
	case observation.StateCurrent:
		o, err = observation.Measured(res, cc.signal, true, at, opts...)
	case observation.StateCollectionFailed:
		o, err = observation.CollectionFailed(res, cc.signal, "no answer", opts...)
	default:
		o, err = observation.NotCollected(res, cc.signal, "not yet", opts...)
	}
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func newTestConnectionEvents() *connectionEvents {
	return newConnectionEvents(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func drainSummaries(c *connectionEvents) []string {
	var out []string
	for len(c.queue) > 0 {
		out = append(out, (<-c.queue).Summary)
	}
	return out
}

func TestFPPAndResolumeConnectionEvents(t *testing.T) {
	const up, down, unknown = observation.StateCurrent, observation.StateCollectionFailed, observation.StateNotCollected
	type step struct {
		state  observation.State
		sec    int
		forget bool
	}
	for _, cc := range connectionCases {
		first := strings.TrimSuffix(cc.backTxt, " again.") + "."
		for name, tc := range map[string]struct {
			steps []step
			want  []string
		}{
			"lost and returned":     {[]step{{state: up}, {state: down, sec: 15}, {state: down, sec: 30}, {state: down, sec: 45}, {state: up, sec: 60}}, []string{cc.lostText, cc.backTxt}},
			"one missed poll":       {[]step{{state: up}, {state: down, sec: 15}, {state: up, sec: 30}}, nil},
			"quick retry":           {[]step{{state: up}, {state: down, sec: 15}, {state: down, sec: 17}, {state: up, sec: 30}}, nil},
			"silent start up":       {[]step{{state: up}, {state: up, sec: 15}}, nil},
			"silent start down":     {[]step{{state: down}, {state: down, sec: 15}}, nil},
			"down at start returns": {[]step{{state: down}, {state: down, sec: 15}, {state: up, sec: 30}}, []string{first}},
			"added while off":       {[]step{{state: up}, {forget: true}, {state: down, sec: 15}, {state: down, sec: 30}, {state: up, sec: 45}}, []string{first}},
			"unknown is not a loss": {[]step{{state: up}, {state: unknown, sec: 15}, {state: unknown, sec: 60}}, nil},
			"removed then added":    {[]step{{state: up}, {state: down, sec: 15}, {state: down, sec: 30}, {forget: true}, {state: up, sec: 45}}, []string{cc.lostText}},
			"removed while missing": {[]step{{state: up}, {state: down, sec: 15}, {forget: true}, {state: down, sec: 30}, {state: down, sec: 45}}, nil},
		} {
			t.Run(cc.name+"/"+name, func(t *testing.T) {
				c := newTestConnectionEvents()
				for _, s := range tc.steps {
					if s.forget {
						c.Forget(cc.kind, "main")
						continue
					}
					c.Observe(context.Background(), []observation.Observation{cc.obs(t, s.state, s.sec)})
				}
				if got := drainSummaries(c); !slices.Equal(got, tc.want) {
					t.Fatalf("events = %v, want %v", got, tc.want)
				}
			})
		}
	}
}

func TestFPPSinkWritesConnectionEventsFromOneSourceOnly(t *testing.T) {
	for _, cc := range connectionCases {
		t.Run(cc.name, func(t *testing.T) {
			st, err := store.Open(t.Context(), t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			written := make(chan struct{}, 8)
			c := newConnectionEvents(st, func() { written <- struct{}{} }, logger)
			go c.Run(t.Context())
			sink := &fppSink{st: st, logger: logger, connections: c}
			other := cc
			other.source = "fpp-mqtt"
			record := func(o observation.Observation) {
				sink.RecordObservations(t.Context(), []observation.Observation{o}, false)
			}

			record(cc.obs(t, observation.StateCurrent, 0))
			for _, sec := range []int{15, 30} {
				record(cc.obs(t, observation.StateCollectionFailed, sec))
				record(other.obs(t, observation.StateCurrent, sec+1))
				record(other.obs(t, observation.StateCollectionFailed, sec+12))
			}
			record(cc.obs(t, observation.StateCurrent, 60))

			for range 2 {
				select {
				case <-written:
				case <-time.After(5 * time.Second):
					t.Fatal("event was not written")
				}
			}
			events, _, err := st.ListEvents(t.Context(), 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) != 2 || events[0].Summary != cc.lostText || events[1].Summary != cc.backTxt {
				t.Fatalf("events = %+v", events)
			}
			if events[0].OccurredAt == nil || !events[0].OccurredAt.Equal(connectionTestStart.Add(15*time.Second)) {
				t.Fatalf("lost OccurredAt = %v, want the first missed poll", events[0].OccurredAt)
			}
		})
	}
}

func TestFPPSinkIsNotHeldByABlockedEventWrite(t *testing.T) {
	cc := connectionCases[0]
	c := newTestConnectionEvents()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	c.write = func(context.Context, store.EventRecord) error { <-release; return errors.New("store stuck") }
	go c.Run(t.Context())

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range connectionEventQueueSize * 2 {
			base := i * 60
			c.Observe(context.Background(), []observation.Observation{cc.obs(t, observation.StateCurrent, base)})
			c.Observe(context.Background(), []observation.Observation{cc.obs(t, observation.StateCollectionFailed, base+15)})
			c.Observe(context.Background(), []observation.Observation{cc.obs(t, observation.StateCollectionFailed, base+30)})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("polling waited on the event write")
	}
}

func TestResolumeShowModeAddsNoConnectionEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"name":"Arena","major":7,"minor":1,"micro":0,"revision":1}`)
	}))
	t.Cleanup(srv.Close)
	now := connectionTestStart
	col, err := resolume.New("main", srv.URL, resolume.Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	c := newTestConnectionEvents()
	m := &resolumeManager{connections: c, bundle: &resolumeBundle{wiring: resolumeWiring{collector: col}}}
	poll := func() {
		obs, _ := col.Poll(context.Background())
		if !slices.ContainsFunc(obs, decidesConnection) {
			t.Fatalf("poll gave no reachability: %+v", obs)
		}
		c.Observe(context.Background(), obs)
		now = now.Add(15 * time.Second)
	}

	poll()
	m.SetWebSocketEnabled(false)
	if col.Footprint().WebSocketEnabled() {
		t.Fatal("show mode did not close the WebSocket")
	}
	poll()
	poll()
	if got := drainSummaries(c); got != nil {
		t.Fatalf("events = %v, want none", got)
	}
	if s := c.states[observation.ResourceRef{Kind: observation.ResourceResolume, ID: "main"}]; s == nil || !s.answered || s.lost {
		t.Fatalf("state = %+v, want answering", s)
	}
}

func TestConnectionEventsSayWhenTheDeviceRepliedWithAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		newCollector func(url string, now func() time.Time) (collector.Collector, error)
		want         string
	}{
		"fpp": {
			func(url string, now func() time.Time) (collector.Collector, error) {
				return fpp.New("main", url, fpp.Options{Now: now})
			},
			"FPP player main answered with an error. Check FPP itself.",
		},
		"resolume": {
			func(url string, now func() time.Time) (collector.Collector, error) {
				return resolume.New("main", url, resolume.Options{Now: now})
			},
			"Resolume main answered with an error. Check Arena itself.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var failing atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if failing.Load() {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = io.WriteString(w, `{}`)
			}))
			t.Cleanup(srv.Close)
			now := connectionTestStart
			col, err := tc.newCollector(srv.URL, func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			c := newTestConnectionEvents()
			for i := range 3 {
				failing.Store(i > 0)
				obs, _ := col.Poll(context.Background())
				c.Observe(context.Background(), obs)
				now = now.Add(15 * time.Second)
			}
			if got := drainSummaries(c); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("events = %v, want %q", got, tc.want)
			}
		})
	}
}

func TestConnectionEventsIgnoreAStoppedCollectorsPoll(t *testing.T) {
	c := newTestConnectionEvents()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Observe(ctx, []observation.Observation{connectionCases[0].obs(t, observation.StateCurrent, 0)})
	if len(c.states) != 0 {
		t.Fatalf("states = %v, want none", c.states)
	}
}

func TestConnectionEventsRunRetriesAndContinuesAfterAFailedWrite(t *testing.T) {
	c := newTestConnectionEvents()
	c.retryWait = time.Millisecond
	tried := map[string]int{}
	saved := make(chan string, 4)
	c.write = func(_ context.Context, ev store.EventRecord) error {
		tried[ev.Category]++
		if ev.Category == "never" || tried[ev.Category] < 3 {
			return errors.New("store busy")
		}
		saved <- ev.Category
		return nil
	}
	for _, category := range []string{"never", "later"} {
		c.enqueue(store.EventRecord{Category: category})
	}
	go c.Run(t.Context())
	select {
	case got := <-saved:
		// Reading tried is safe: the writes happened before this receive.
		if got != "later" || tried["never"] != connectionEventAttempts || tried["later"] != 3 {
			t.Fatalf("saved %q after attempts %v", got, tried)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run stopped after a failed write")
	}
}

func TestConnectionEventsRunStopsOnCancel(t *testing.T) {
	c := newTestConnectionEvents()
	c.retryWait = time.Hour
	wrote := make(chan struct{}, 1)
	c.write = func(context.Context, store.EventRecord) error {
		wrote <- struct{}{}
		return errors.New("store busy")
	}
	c.enqueue(store.EventRecord{Category: "fpp.lost"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	<-wrote
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop while waiting to retry")
	}
}

func TestResolumeRemovalForgetsItsConnection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := newTestConnectionEvents()
	cc := connectionCases[1]
	c.Observe(context.Background(), []observation.Observation{cc.obs(t, observation.StateCurrent, 0)})
	m := &resolumeManager{
		connections: c, logger: logger, runner: collector.NewRunner(&fppSink{}, logger),
		bundle: &resolumeBundle{instance: config.ResolumeInstance{ID: "main"}, cancel: func() {}},
	}
	m.reconcile(context.Background(), nil)
	if len(c.states) != 0 {
		t.Fatalf("states = %v, want none", c.states)
	}
}
