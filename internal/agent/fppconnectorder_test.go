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
