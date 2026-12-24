package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/displayceiling"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
)

// Each plugin call is driven against a player answering 404, answering 500
// and not answering, through the real fppcommand client.

const pluginMissingText = "is not loaded or is too old. Install or reinstall it in FPP's Plugin Manager."

func pluginPlayer(t *testing.T, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	if status == 0 {
		srv.Close()
	} else {
		t.Cleanup(srv.Close)
	}
	return srv.URL
}

// assertThreePluginTexts requires three different texts, with only the 404
// one naming the plugin as not loaded.
func assertThreePluginTexts(t *testing.T, got map[int]string) {
	t.Helper()
	if !strings.Contains(got[404], "ShowMesh plugin on ") || !strings.Contains(got[404], pluginMissingText) {
		t.Errorf("404 text = %q, want the plugin not loaded sentence", got[404])
	}
	for _, status := range []int{500, 0} {
		if got[status] == "" || strings.Contains(got[status], "is not loaded") {
			t.Errorf("status %d text = %q, want its own message", status, got[status])
		}
	}
	if got[500] == got[0] {
		t.Errorf("500 and no answer share the text %q", got[0])
	}
}

func TestPluginRouteTextsForTransitionGain(t *testing.T) {
	got := map[int]string{}
	for _, status := range []int{404, 500, 0} {
		api, _, token := transitionGainAPI(t, pluginPlayer(t, status))
		_, body := doRawRequest(t, api.Handler, transitionGainRequest(t, `{"targetPercent":75,"fadeSeconds":30}`, token))
		got[status] = decodeTransitionGain(t, body)[0].Reason
	}
	assertThreePluginTexts(t, got)
}

func TestPluginRouteTextsForDefinitionRepublish(t *testing.T) {
	got := map[int]string{}
	for _, status := range []int{404, 500, 0} {
		api, _, token := definitionRepublishAPI(t, pluginPlayer(t, status))
		resp, body := doRawRequest(t, api.Handler, definitionRepublishRequest(t, "bench-fpp", "", token))
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("status %d: response = %d; body: %s", status, resp.StatusCode, body)
		}
		var problem struct{ Detail string }
		if err := json.Unmarshal(body, &problem); err != nil {
			t.Fatalf("decode: %v; body: %s", err, body)
		}
		// The raw transport error names a different port each run.
		got[status] = problem.Detail
	}
	assertThreePluginTexts(t, got)
}

func TestPluginRouteTextsForExcludedRanges(t *testing.T) {
	got := map[int]string{}
	for _, status := range []int{404, 500, 0} {
		api, _, token := ceilingAPI(t, pluginPlayer(t, status))
		_, body := doRawRequest(t, api.Handler, excludedRangesRequest(t, "bench-fpp", `{"ranges":[]}`, token))
		var problem struct{ Detail string }
		if err := json.Unmarshal(body, &problem); err != nil {
			t.Fatalf("decode: %v; body: %s", err, body)
		}
		got[status] = problem.Detail
	}
	assertThreePluginTexts(t, got)
}

func TestExcludedRangesReadBack404SaysThePluginIsNotThere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	api, _, token := ceilingAPI(t, srv.URL)
	resp, body := doRawRequest(t, api.Handler, excludedRangesRequest(t, "bench-fpp", `{"ranges":[]}`, token))
	var out excludedRangesResponseForTest
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v; body: %s", err, body)
	}
	if resp.StatusCode != http.StatusOK || out.Command.Outcome != outcomeWordUnconfirmed || !strings.Contains(out.Command.OutcomeReason, pluginMissingText) {
		t.Fatalf("response = %d %+v, want unconfirmed naming the plugin", resp.StatusCode, out.Command)
	}
}

// A start against a player answering 404 still refuses the gate, as before.
func TestPluginRouteTextsForWeatherDelayStart(t *testing.T) {
	outcomes, reasons := map[int]string{}, map[int]string{}
	for _, status := range []int{404, 500, 0} {
		now := time.Now()
		svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(now))
		admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
		api := New(Dependencies{
			Nodes: &fakeNodeLister{}, Observations: &fakeObservationLister{},
			Events: &fakeEventReader{}, Collectors: &fakeCollectorStatusLister{},
			Identity: svc, Config: st, Commands: st, WeatherDelay: st,
			FPP:                   &fakeFPPLister{views: []FPPInstanceView{{InstanceID: "player-01", Endpoint: pluginPlayer(t, status)}}},
			WeatherDelayPublisher: &fakeWeatherDelayPublisher{},
		}.withDefaults(), Options{Clock: fixedClock(now), Logger: testLogger(), FPPCommandConfirmDeadline: 50 * time.Millisecond, FPPCommandPollInterval: 10 * time.Millisecond})

		auth := map[string]string{"Authorization": "Bearer " + mustIssueToken(t, svc, admin.ID)}
		resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPost, "/api/v1/weather-delay/start", `{"idempotencyKey":"key-1"}`, auth))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d: start = %d; body: %s", status, resp.StatusCode, body)
		}
		var out struct {
			Result struct {
				Targets []struct{ TargetKind, Outcome, OutcomeReason string }
			}
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		for _, tg := range out.Result.Targets {
			if tg.TargetKind == v1.WeatherDelayTargetKindGate {
				outcomes[status], reasons[status] = tg.Outcome, tg.OutcomeReason
			}
		}
	}
	if outcomes[404] != "refused" || outcomes[500] != "failed" || outcomes[0] != "failed" {
		t.Errorf("gate outcomes = %v, want 404 refused and the others failed", outcomes)
	}
	assertThreePluginTexts(t, reasons)
}

func TestPluginRouteTextsForNightLightsFade(t *testing.T) {
	got := map[int]string{}
	for _, status := range []int{404, 500, 0} {
		rig := newNightGainRig(t, nil)
		rig.h.nightGainWriter = nil
		rig.h.deps.FPP.(*fakeFPPLister).views = []FPPInstanceView{{InstanceID: "bench-fpp", Endpoint: pluginPlayer(t, status)}}
		res := rig.h.nightApplyLightingFade(context.Background(), "dim",
			config.ShowActionTarget{Integration: config.ShowActionIntegrationFPP, InstanceID: "bench-fpp"},
			nightLightingFade{TargetPercent: 0, FadeSeconds: 3}, "cue-1")
		if !res.failed {
			t.Fatalf("status %d: result = %+v, want failed", status, res)
		}
		got[status] = res.note
	}
	assertThreePluginTexts(t, got)
}

// The brightness read's 404 reaches the operator through this document.
func TestPluginRouteTextInTheBrightnessDocument(t *testing.T) {
	setup := newFPPCommandTestSetup(t, fixedClock(testNow))
	setup.fppLister.views = []FPPInstanceView{{InstanceID: "bench-fpp", Endpoint: "http://bench-fpp"}}
	rec := newTestReconciler(setup)
	rec.Observe(displayceiling.Reading{InstanceID: "bench-fpp", ReceivedAt: testNow, NotFound: true})
	deps := setup.deps()
	deps.DisplayCeiling = rec
	api := New(deps, Options{Clock: fixedClock(testNow), Logger: testLogger()})
	operator := mustCreatePrincipal(t, setup.svc, "operator-1", identity.RoleOperator)
	_, body := doRawRequest(t, api.Handler, brightnessRequest(t, http.MethodGet, "/api/v1/fpp/brightness", "", mustIssueToken(t, setup.svc, operator.ID)))
	if !strings.Contains(string(body), "FPP bench-fpp cannot follow display brightness because the ShowMesh plugin on it is not loaded") {
		t.Fatalf("body = %s, want the plugin not loaded sentence", body)
	}
}
