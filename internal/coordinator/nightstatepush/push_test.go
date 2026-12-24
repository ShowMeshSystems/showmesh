package nightstatepush

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

type fakePublisher struct {
	mu   sync.Mutex
	sent []map[string]any
}

func (f *fakePublisher) Publish(_ context.Context, topic string, _ byte, _ bool, payload []byte) error {
	var env struct {
		Payload mqttproto.CmdPayload `json:"payload"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, map[string]any{"topic": topic, "action": env.Payload.Action, "open": env.Payload.Params["open"], "key": env.Payload.IdempotencyKey})
	return nil
}

func (f *fakePublisher) take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

func TestLoopSendsNightStateOnCreateStopAndResend(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, id := range []string{"node-a", "node-b"} {
		if err := st.UpsertHello(ctx, id, gatingHello()); err != nil {
			t.Fatalf("hello %s: %v", id, err)
		}
	}
	clock := time.Unix(1000, 0).UTC()
	pub := &fakePublisher{}
	loop := &Loop{Store: st, Pub: pub, Now: func() time.Time { return clock }, Poll: time.Second, Resend: time.Minute}

	expect := func(label string, open bool) {
		t.Helper()
		sent := pub.take()
		if len(sent) != 2 {
			t.Fatalf("%s: sent %d commands, want one per node: %+v", label, len(sent), sent)
		}
		for _, m := range sent {
			if m["action"] != Action || m["open"] != open {
				t.Fatalf("%s: sent %+v, want %s open=%v", label, m, Action, open)
			}
		}
	}

	loop.Pass(ctx)
	expect("first pass", false)
	loop.Pass(ctx)
	if sent := pub.take(); len(sent) != 0 {
		t.Fatalf("unchanged state resent before the resend interval: %+v", sent)
	}

	if err := st.CreateNightSession(ctx, store.NightSessionRecord{ID: "night-1", State: "preshow", StateEnteredAt: clock}, clock); err != nil {
		t.Fatalf("create night session: %v", err)
	}
	loop.Pass(ctx)
	expect("night created", true)

	if err := st.UpdateNightSession(ctx, store.NightSessionRecord{ID: "night-1", State: "stopped", StateEnteredAt: clock}, clock); err != nil {
		t.Fatalf("stop night session: %v", err)
	}
	loop.Pass(ctx)
	expect("night stopped", false)

	clock = clock.Add(time.Minute)
	loop.Pass(ctx)
	expect("periodic resend", false)
}

func gatingHello() store.HelloRecord {
	return store.HelloRecord{Capabilities: capability.Set{{ID: capability.CueTestTriggers, Version: 1}}, Provenance: store.ProvenanceAgentReport}
}

func TestKeyIsStableOnResendAndNewForEachChangeAndNode(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, id := range []string{"node-a", "node-b"} {
		if err := st.UpsertHello(ctx, id, gatingHello()); err != nil {
			t.Fatalf("hello %s: %v", id, err)
		}
	}
	clock := time.Unix(1200, 0).UTC()
	now := func() time.Time { return clock }
	pub := &fakePublisher{}
	loop := &Loop{Store: st, Pub: pub, Now: now, Poll: time.Second, Resend: time.Second}

	seen := map[any]bool{}
	step := func(label string) {
		t.Helper()
		clock = clock.Add(time.Second)
		loop.Pass(ctx)
		first := pub.take()
		clock = clock.Add(time.Second)
		loop.Pass(ctx)
		BestEffort(ctx, st, pub, now, "node-a", nil)
		again := pub.take()
		if len(first) != 2 || len(again) != 3 {
			t.Fatalf("%s: sent %d then %d commands, want 2 then 3", label, len(first), len(again))
		}
		if again[0]["key"] != first[0]["key"] || again[1]["key"] != first[1]["key"] || again[2]["key"] != first[0]["key"] {
			t.Fatalf("%s: key changed on resend: %+v then %+v", label, first, again)
		}
		for _, m := range first {
			if seen[m["key"]] {
				t.Fatalf("%s: key %v was already used for an earlier state or another node", label, m["key"])
			}
			seen[m["key"]] = true
		}
	}
	night := func(id, state string) store.NightSessionRecord {
		return store.NightSessionRecord{ID: id, State: state, StateEnteredAt: clock}
	}

	step("no session yet")
	if err := st.CreateNightSession(ctx, night("night-1", "preshow"), clock); err != nil {
		t.Fatal(err)
	}
	step("open")
	if err := st.UpdateNightSession(ctx, night("night-1", "stopped"), clock); err != nil {
		t.Fatal(err)
	}
	step("closed")
	if err := st.CreateNightSession(ctx, night("night-2", "preshow"), clock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	step("open again")

	BestEffort(ctx, st, pub, now, "node-a", nil)
	before := pub.take()
	clock = clock.Add(keyBucket)
	BestEffort(ctx, st, pub, now, "node-a", nil)
	if after := pub.take(); after[0]["key"] == before[0]["key"] {
		t.Fatalf("key %v survived into the next time bucket", after[0]["key"])
	}
}

func TestNodeWithoutTestTriggersGetsNoPush(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.UpsertHello(ctx, "plain", store.HelloRecord{Provenance: store.ProvenanceAgentReport}); err != nil {
		t.Fatal(err)
	}
	pub := &fakePublisher{}
	now := func() time.Time { return time.Unix(1000, 0).UTC() }
	(&Loop{Store: st, Pub: pub, Now: now, Poll: time.Second, Resend: time.Minute}).Pass(ctx)
	BestEffort(ctx, st, pub, now, "plain", nil)
	BestEffort(ctx, st, pub, now, "never-seen", nil)
	if sent := pub.take(); len(sent) != 0 {
		t.Fatalf("sent %+v to nodes that do not gate test triggers", sent)
	}
}
