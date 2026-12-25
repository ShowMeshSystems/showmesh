package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
)

const allowedBuiltInActionBody = `{
	"show": "halloween-2026", "label": "Relay on", "description": "", "safetyClass": "none",
	"target": {"integration": "mqtt", "broker": "built-in",
		"publish": {"topic": "showmesh-actions/relay/set", "payload": "ON", "qos": 1, "retain": false},
		"expect": {"kind": "none"}}
}`

// TestActionSavedForAnotherBrokerNamedBuiltIn covers an action whose topic was
// valid when saved and is outside what the built-in broker allows now.
func TestActionSavedForAnotherBrokerNamedBuiltIn(t *testing.T) {
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	deps := showConfigTestDeps(svc, st)
	brokers := &fakeMQTTBrokerRegistry{}
	deps.MQTTBrokers = brokers
	before := testBuiltInBroker
	before.TopicPrefix = ""
	src := &storeBrokerSource{st: st, builtIn: &before}
	deps.IntegrationBrokers = src
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})
	mustPutShow(t, api, token, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutAction(t, api, token, "relay-on", allowedBuiltInActionBody)
	mustPutAction(t, api, token, "old-relay", strings.NewReplacer("showmesh-actions/", "home/", "relay-on", "old-relay").Replace(allowedBuiltInActionBody))
	src.builtIn = &testBuiltInBroker

	for id, wantState := range map[string]string{"relay-on": "ok", "old-relay": "broken"} {
		_, body := doRequest(t, api.Handler, http.MethodGet, "/api/v1/actions/"+id+"/binding", bearer(token))
		binding := decodeMap(t, body)["binding"].(map[string]any)
		if binding["state"] != wantState || (wantState == "broken" && !strings.Contains(binding["reason"].(string), "Pick the broker this action was made for, or start the topic with showmesh-actions/.")) {
			t.Errorf("%s binding = %v, want %s", id, binding, wantState)
		}
	}

	resp, body := doRawRequest(t, api.Handler, invokeActionRequest("old-relay", "key-1", token))
	result, _ := decodeMap(t, body)["result"].(map[string]any)
	if resp.StatusCode != http.StatusOK || result["outcome"] != "failed" || !strings.Contains(result["outcomeReason"].(string), "home/relay/set") || brokers.publishCount() != 0 {
		t.Fatalf("invoke = %d, published %d times: %s", resp.StatusCode, brokers.publishCount(), body)
	}
	doRawRequest(t, api.Handler, invokeActionRequest("relay-on", "key-2", token))
	if brokers.publishCount() != 1 {
		t.Fatalf("an allowed action published %d times, want 1", brokers.publishCount())
	}
}

func TestTopicRefusalCoversNightPathsButNotEmergencyStopOrSitePower(t *testing.T) {
	h, st := nightCueTestHandlers(t)
	brokers := &fakeMQTTBrokerRegistry{}
	h.deps.MQTTBrokers = brokers
	h.deps.IntegrationBrokers = &storeBrokerSource{st: st, builtIn: &testBuiltInBroker}
	ctx := context.Background()
	target := mqttTarget(config.MQTTExpectKindNone, nil)
	target.Broker = config.BuiltInIntegrationBrokerID
	putNightAction(t, st, "old-relay", config.ShowActionPayload{Label: "Old relay", Target: target})

	if res := h.nightDispatchCueMQTT(ctx, testNow, target); res.dispatched || res.outcome != nightCueOutcomeFailed || res.reason == "" {
		t.Errorf("night cue = %+v, want failed with a reason", res)
	}
	h.nightEvaluateInterlockRuleLive(ctx, config.NightInterlockRule{Name: "door", Signal: "old-relay", Posture: config.NightInterlockPostureBlock})
	if brokers.publishCount() != 0 {
		t.Fatalf("night paths published %d times, want none", brokers.publishCount())
	}

	if r := h.emergencyStopRunOneFollowUp(ctx, "key", "old-relay", authContext{}, ""); r.Outcome != outcomeWordUnconfirmable || brokers.publishCount() != 1 {
		t.Errorf("emergency stop action = %+v after %d publishes, want it sent as before", r, brokers.publishCount())
	}
	if _, outcome, reason := h.dispatchActionByID(ctx, "old-relay", "cmd", authContext{}, ""); outcome != outcomeWordUnconfirmable || brokers.publishCount() != 2 {
		t.Errorf("site power action = %s %q after %d publishes, want it sent as before", outcome, reason, brokers.publishCount())
	}
}

func TestTopicRefusalCoversActionsACueFires(t *testing.T) {
	setup := newAudioDispatchTestSetup(t, fixedClock(testNow))
	nodeID, act := cueActionFixture(t, setup, testNow, "old-relay")
	putConfigForTest(t, setup.st, config.ShowActionConfigKind, "old-relay", strings.Replace(allowedBuiltInActionBody, "showmesh-actions/", "home/", 1))
	setup.pub.result = cueActivationNodeResultPayload(true, cueActivationNodeOutcomeAuthorized)
	h := newCueActionHandlers(setup, testNow, &fakeResolumeActionDispatcher{})
	brokers := &fakeMQTTBrokerRegistry{}
	h.deps.MQTTBrokers = brokers
	h.deps.IntegrationBrokers = &storeBrokerSource{st: setup.st, builtIn: &testBuiltInBroker}
	act.ScheduledAtNs = new(int64)

	h.dispatchCueActivationsWithActions(context.Background(), testNow, map[string]cueactivation.Activation{nodeID: act}, 1, cueActivationIssuer{PrincipalID: "system:test"}, nil)
	h.cueActivationFailToBlackWG.Wait()
	rec, err := setup.st.GetCommandByIdempotencyKey(context.Background(), cueActionIdempotencyKey(cueActionsActivationKey(act, 1), 0, "old-relay"))
	if err != nil || !strings.Contains(rec.OutcomeReason, "home/relay/set") || brokers.publishCount() != 0 {
		t.Fatalf("reason %q, %v, after %d publishes, want a refusal and none", rec.OutcomeReason, err, brokers.publishCount())
	}
}
