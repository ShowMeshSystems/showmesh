package agent

import (
	"context"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

type emittingLTCEngine struct{ *audio.FakeEngine }

func (e emittingLTCEngine) StartLTC(ctx context.Context, spec audio.LTCSpec) (audio.LTCObservation, error) {
	obs, err := e.FakeEngine.StartLTC(ctx, spec)
	e.EmitLTCFrame()
	return obs, err
}

func TestLTCTestCommandsReportWhatTheEngineConfirmed(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	dir := t.TempDir()
	fake := audio.NewFakeEngine(clock.now)
	mgr := audio.NewManager(emittingLTCEngine{fake}, audio.NewFileSessionStore(dir), dir, audio.RealDecoder{}, clock.now, nil)
	h := newTestHandler(audioLTCTestOperations(mgr), clock)
	reports := make(chan struct{}, 1)
	h.audioReportTrigger = reports
	send := func(id, action string, params map[string]any) mqttproto.ResultPayload {
		t.Helper()
		pub := newFakePublisher()
		topic, payload := buildCmdMessage(t, clock, mqttproto.CmdPayload{
			CommandID: id, IdempotencyKey: id, Action: action, Params: params,
			Target: mqttproto.CmdTarget{Kind: "node", ID: testNodeID}, Issuer: mqttproto.CmdIssuer{PrincipalID: "p"},
			ConfirmationMethod: confirmationMethodEvidence,
		})
		h.HandleMessage(context.Background(), pub, topic, payload)
		env, err := mqttproto.DecodeEnvelope(pub.snapshot()[0].payload)
		if err != nil {
			t.Fatal(err)
		}
		res, err := mqttproto.DecodeResultPayload(env)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	res := send("c1", "audio.ltc_test.start", map[string]any{"startTimecode": "02:00:00:00", "frameRate": "25"})
	value, _ := res.Evidence.Value.(map[string]any)
	if res.Outcome != mqttproto.OutcomeConfirmed || value["outcome"] != "started" || value["timeLimitSeconds"] != float64(600) {
		t.Fatalf("start = %+v value %v, want confirmed, started and the limit", res, value)
	}
	select {
	case <-reports:
	default:
		t.Error("the start did not ask for a new audio report")
	}
	if spec, running := fake.LastLTCRequest(); !running || spec.StartTimecode != "02:00:00:00" || spec.FrameRate != "25" {
		t.Errorf("engine run = %+v running=%v", spec, running)
	}
	if res := send("c2", "audio.ltc_test.stop", nil); res.Outcome != mqttproto.OutcomeConfirmed {
		t.Errorf("stop = %+v, want confirmed", res)
	}
	if _, running := fake.LastLTCRequest(); running {
		t.Error("the engine still sends timecode")
	}
	if res := send("c3", "audio.ltc_test.start", map[string]any{"startTimecode": "bad", "frameRate": "25"}); res.Outcome != mqttproto.OutcomeUnconfirmed || !isOperatorSentence(res.Reason) {
		t.Errorf("bad start = %+v, want it refused with a reason", res)
	}
}

func TestLTCTestWithNoAudioManagerSaysAudioIsNotSetUp(t *testing.T) {
	for action, op := range audioLTCTestOperations(nil) {
		if _, err := op(context.Background(), nil, time.Now); operatorReason(action, err) != reasonAudioNotSetUp {
			t.Errorf("%s: err = %v, want the not set up reason", action, err)
		}
	}
}

func TestLTCTestStartIsRefusedDuringAWeatherDelay(t *testing.T) {
	if weatherDelayRefusedOperations["audio.ltc_test.start"] == "" {
		t.Error("a weather delay does not refuse test timecode")
	}
	if weatherDelayRefusedOperations["audio.ltc_test.stop"] != "" {
		t.Error("a weather delay refuses stopping test timecode")
	}
}
