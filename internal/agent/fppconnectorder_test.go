package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

func fppConnectPushMessage(t *testing.T, clock *fakeClock, id, ranges string) (topic string, payload []byte) {
	t.Helper()
	cmd := baseFPPConnectConfigureCmd("cmd-"+id, "key-"+id)
	cmd.Params["channelRanges"] = ranges
	return buildCmdMessage(t, clock, cmd)
}

func TestReceiveAppliesFPPConnectPushesInArrivalOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := newFPPConnectState()
		ops := fppConnectOperations(state, t.TempDir(), discardLogger())
		configure := ops[actionFPPConnectConfigure]
		releaseFirst := make(chan struct{})
		ops[actionFPPConnectConfigure] = func(ctx context.Context, params map[string]any, now func() time.Time) (OperationResult, error) {
			if params["channelRanges"] == "0-149" {
				<-releaseFirst
			}
			return configure(ctx, params, now)
		}
		otherRan := false
		ops["agent.other"] = func(_ context.Context, _ map[string]any, now func() time.Time) (OperationResult, error) {
			otherRan = true
			return OperationResult{Confirmed: true, Signal: "agent.other", ExecutedAt: now(), ObservedAt: now()}, nil
		}
		clock := &fakeClock{t: time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)}
		h := newTestHandler(ops, clock)
		pub := newFakePublisher()

		for _, push := range []struct{ id, ranges string }{{"older", "0-149"}, {"newer", "0-299"}} {
			topic, payload := fppConnectPushMessage(t, clock, push.id, push.ranges)
			h.receive(context.Background(), pub, topic, payload)
			synctest.Wait()
		}
		if got := state.ChannelRanges(); got != "" {
			t.Errorf("channel ranges while the older push is still running = %q, want the newer push to wait", got)
		}

		// A command that only mentions the action name is not a push, and no
		// other command waits for one.
		other := baseFPPConnectConfigureCmd("cmd-other", "key-other")
		other.Action = "agent.other"
		other.Params = map[string]any{"note": actionFPPConnectConfigure}
		topic, payload := buildCmdMessage(t, clock, other)
		h.receive(context.Background(), pub, topic, payload)
		synctest.Wait()
		if !otherRan {
			t.Error("another command waited for a running FPP Connect push")
		}

		close(releaseFirst)
		synctest.Wait()
		if got := state.ChannelRanges(); got != "0-299" {
			t.Errorf("channel ranges = %q, want the newer push's 0-299", got)
		}
		var results []string
		for _, call := range pub.snapshot() {
			result := decodeResultFromCall(t, call)
			if result.Outcome != mqttproto.OutcomeConfirmed {
				t.Errorf("result for %s = %s, want confirmed", result.CommandID, result.Outcome)
			}
			results = append(results, result.CommandID)
		}
		if len(results) != 3 || results[0] != "cmd-other" || results[1] != "cmd-older" || results[2] != "cmd-newer" {
			t.Errorf("results = %v, want cmd-other, cmd-older, cmd-newer", results)
		}
	})
}

func TestFPPConnectPushIsReappliedUnlessItIsARedelivery(t *testing.T) {
	const older, newer = "0-149", "0-299"
	type delivery struct{ commandID, key, ranges, want string }
	tests := []struct {
		name       string
		deliveries []delivery
	}{
		{"a new push repeating an earlier key is applied", []delivery{
			{"cmd-1", "key-newer", newer, newer},
			{"cmd-2", "key-older", older, older},
			{"cmd-3", "key-newer", newer, newer},
		}},
		{"a redelivered older push does not replace a newer one", []delivery{
			{"cmd-1", "key-older", older, older},
			{"cmd-2", "key-newer", newer, newer},
			{"cmd-1", "key-older", older, newer},
		}},
		{"redeliveries after a re-applied push change nothing", []delivery{
			{"cmd-1", "key-newer", newer, newer},
			{"cmd-2", "key-older", older, older},
			{"cmd-3", "key-newer", newer, newer},
			{"cmd-2", "key-older", older, newer},
			{"cmd-1", "key-newer", newer, newer},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			state := newFPPConnectState()
			clock := &fakeClock{t: time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)}
			h := newTestHandler(fppConnectOperations(state, dir, discardLogger()), clock)
			for i, d := range tt.deliveries {
				cmd := baseFPPConnectConfigureCmd(d.commandID, d.key)
				cmd.Params["channelRanges"] = d.ranges
				topic, payload := buildCmdMessage(t, clock, cmd)
				pub := newFakePublisher()
				h.HandleMessage(context.Background(), pub, topic, payload)
				if got := state.ChannelRanges(); got != d.want {
					t.Fatalf("after delivery %d: channel ranges = %q, want %q", i+1, got, d.want)
				}
				calls := pub.snapshot()
				if len(calls) != 1 {
					t.Fatalf("delivery %d: %d results published, want 1", i+1, len(calls))
				}
				if got := decodeResultFromCall(t, calls[0]); got.CommandID != d.commandID || got.Outcome != mqttproto.OutcomeConfirmed {
					t.Errorf("delivery %d: result = %s %s, want %s confirmed", i+1, got.CommandID, got.Outcome, d.commandID)
				}
			}
			restored := newFPPConnectState()
			if ok, err := restored.Load(dir); err != nil || !ok || restored.ChannelRanges() != newer {
				t.Errorf("saved channel ranges = %q (loaded %v, err %v), want %q", restored.ChannelRanges(), ok, err, newer)
			}
		})
	}
}
