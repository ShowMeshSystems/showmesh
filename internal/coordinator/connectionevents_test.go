package coordinator

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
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

func drainCategories(c *connectionEvents) []string {
	var out []string
	for len(c.queue) > 0 {
		out = append(out, (<-c.queue).Category)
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
		for name, tc := range map[string]struct {
			steps []step
			want  []string
		}{
			"lost and returned":     {[]step{{state: up}, {state: down, sec: 15}, {state: down, sec: 30}, {state: down, sec: 45}, {state: up, sec: 60}}, []string{cc.lost, cc.returned}},
			"one missed poll":       {[]step{{state: up}, {state: down, sec: 15}, {state: up, sec: 30}}, nil},
			"quick retry":           {[]step{{state: up}, {state: down, sec: 15}, {state: down, sec: 17}, {state: up, sec: 30}}, nil},
			"silent start up":       {[]step{{state: up}, {state: up, sec: 15}}, nil},
			"silent start down":     {[]step{{state: down}, {state: down, sec: 15}}, nil},
			"down at start returns": {[]step{{state: down}, {state: down, sec: 15}, {state: up, sec: 30}}, []string{cc.returned}},
			"unknown is not a loss": {[]step{{state: up}, {state: unknown, sec: 15}, {state: unknown, sec: 60}}, nil},
			"removed then added":    {[]step{{state: up}, {state: down, sec: 15}, {state: down, sec: 30}, {forget: true}, {state: up, sec: 45}}, []string{cc.lost}},
			"removed while missing": {[]step{{state: up}, {state: down, sec: 15}, {forget: true}, {state: down, sec: 30}, {state: down, sec: 45}}, nil},
		} {
			t.Run(cc.name+"/"+name, func(t *testing.T) {
				c := newConnectionEvents(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
				for _, s := range tc.steps {
					if s.forget {
						c.Forget(cc.kind, "main")
						continue
					}
					c.Observe(context.Background(), []observation.Observation{cc.obs(t, s.state, s.sec)})
				}
				if got := drainCategories(c); !slices.Equal(got, tc.want) {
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
	c := newConnectionEvents(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	c := newConnectionEvents(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m := &resolumeManager{connections: c}
	cc := connectionCases[1]
	c.Observe(context.Background(), []observation.Observation{cc.obs(t, observation.StateCurrent, 0)})
	m.SetWebSocketEnabled(false)
	c.Observe(context.Background(), []observation.Observation{cc.obs(t, observation.StateCurrent, 15)})
	if got := drainCategories(c); got != nil {
		t.Fatalf("events = %v, want none", got)
	}
}

func TestResolumeRemovalForgetsItsConnection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := newConnectionEvents(nil, nil, logger)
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
