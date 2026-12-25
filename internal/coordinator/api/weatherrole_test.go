package api

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// registeredWriteRoutes is every non-GET pattern this package registers on
// a mux, read from its source so a new route is covered without a list.
func registeredWriteRoutes(t *testing.T) []string {
	t.Helper()
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				t.Errorf("%s registers a route whose pattern is not a string literal, so this test cannot check it", f.Name())
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(pattern, "GET ") {
				routes = append(routes, pattern)
			}
			return true
		})
	}
	if len(routes) < 100 {
		t.Fatalf("found only %d write routes; the scan no longer matches how routes are registered", len(routes))
	}
	return routes
}

func newWeatherRoleTestAPI(t *testing.T) (*API, identity.Service, *store.Store) {
	t.Helper()
	now := time.Now()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(now))
	api := New(Dependencies{
		Nodes: &fakeNodeLister{}, Observations: &fakeObservationLister{},
		Events: &fakeEventReader{}, Collectors: &fakeCollectorStatusLister{},
		Identity: svc, Config: st, WeatherDelay: st, WeatherDelayTrigger: st,
	}.withDefaults(), Options{Clock: fixedClock(now), Logger: testLogger()})
	t.Cleanup(weatherDelayCancelShutdownBackground.Wait)
	return api, svc, st
}

func roleAuth(t *testing.T, svc identity.Service, name string, role identity.Role) map[string]string {
	t.Helper()
	return map[string]string{"Authorization": "Bearer " + mustIssueToken(t, svc, mustCreatePrincipal(t, svc, name, role).ID)}
}

func TestWeatherRoleIsRefusedOnEveryOtherWriteRoute(t *testing.T) {
	allowed := map[string]bool{
		"POST /api/v1/weather-delay/start":        true,
		"POST /api/v1/weather-delay/cancel-night": true,
		"DELETE /api/v1/session":                  true,
	}
	// These four authenticate by a password or one-time code in the body and
	// ignore the caller's token, so no role can be refused or gain by them.
	bodyCredential := map[string]bool{
		"POST /api/v1/session":                        true,
		"POST /api/v1/bootstrap":                      true,
		"POST /api/v1/node-enrollments/redeem":        true,
		"POST /api/v1/integrations/fpp/pairing/claim": true,
	}
	api, svc, _ := newWeatherRoleTestAPI(t)
	auth := roleAuth(t, svc, "lightning-detector", identity.RoleWeather)
	placeholder := regexp.MustCompile(`\{[^}]+\}`)

	seen := map[string]bool{}
	for _, route := range registeredWriteRoutes(t) {
		seen[route] = true
		if allowed[route] || bodyCredential[route] {
			continue
		}
		method, path, ok := strings.Cut(route, " ")
		if !ok {
			t.Errorf("route %q names no method", route)
			continue
		}
		resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, method, placeholder.ReplaceAllString(path, "x"), `{}`, auth))
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s as weather: status = %d, want 403; body: %s", route, resp.StatusCode, body)
		}
	}
	for _, set := range []map[string]bool{allowed, bodyCredential} {
		for route := range set {
			if !seen[route] {
				t.Errorf("excepted route %q is not registered", route)
			}
		}
	}

	// Last, because it revokes the credential the loop above used.
	resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodDelete, "/api/v1/session", ``, auth))
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		t.Errorf("DELETE /api/v1/session as weather: status = %d, want it accepted; body: %s", resp.StatusCode, body)
	}
}

func TestWeatherRoleStartAndCancelNameTheAccountInTheAuditLog(t *testing.T) {
	api, svc, st := newWeatherRoleTestAPI(t)
	p := mustCreatePrincipal(t, svc, "lightning-detector", identity.RoleWeather)
	auth := map[string]string{"Authorization": "Bearer " + mustIssueToken(t, svc, p.ID)}

	for _, tc := range []struct{ path, action, key string }{
		{"/api/v1/weather-delay/start", identity.AuditActionShowWeatherDelayStart, "key-start"},
		{"/api/v1/weather-delay/cancel-night", identity.AuditActionShowWeatherDelayCancelNight, "key-cancel"},
	} {
		resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPost, tc.path, `{"idempotencyKey":"`+tc.key+`"}`, auth))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s as weather: status = %d, want 200; body: %s", tc.path, resp.StatusCode, body)
		}
		entries, err := svc.ListAudit(context.Background(), 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range entries {
			if e.Action == tc.action && e.IdempotencyKey == tc.key {
				found = true
				if e.PrincipalID != p.ID || e.PrincipalName != "lightning-detector" {
					t.Errorf("%s audit actor = %q (%q), want lightning-detector", tc.action, e.PrincipalName, e.PrincipalID)
				}
			}
		}
		if !found {
			t.Errorf("no %s audit entry", tc.action)
		}
	}

	resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPost, "/api/v1/weather-delay/resume", `{"idempotencyKey":"key-resume"}`, auth))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("resume as weather: status = %d, want 403; body: %s", resp.StatusCode, body)
	}
	state, err := st.GetWeatherDelayState(context.Background())
	if err != nil || !state.Active || state.StartedBy != p.ID {
		t.Fatalf("state after refused resume = %+v (err %v), want still active and started by the weather account", state, err)
	}
}

func TestWeatherDelayDecisionAndTriggerRoutesByRole(t *testing.T) {
	routes := map[string]string{
		"/api/v1/weather-delay/decision":          `{"id":"missing","answer":"dismiss"}`,
		"/api/v1/weather-delay/triggers/detector": `{"kind":"bogus"}`,
	}
	for role, wantRefused := range map[identity.Role]bool{
		identity.RoleOperator: false, identity.RoleAdmin: false,
		identity.RoleScheduler: true, identity.RoleViewer: true, identity.RoleWeather: true,
	} {
		api, svc, _ := newWeatherRoleTestAPI(t)
		auth := roleAuth(t, svc, "p-1", role)
		for path, reqBody := range routes {
			resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPost, path, reqBody, auth))
			if refused := resp.StatusCode == http.StatusForbidden; refused != wantRefused {
				t.Errorf("%s as %s: status = %d, want refused = %v; body: %s", path, role, resp.StatusCode, wantRefused, body)
			}
			if wantRefused && !strings.Contains(string(body), "show:weatherdelay:decide") {
				t.Errorf("%s as %s: refusal does not name the missing scope: %s", path, role, body)
			}
		}
	}
}

// TestWeatherRoleReadsFollowTheReadSetting holds the role to no read of its
// own: the delay state is readable only while reads are open to everyone.
func TestWeatherRoleReadsFollowTheReadSetting(t *testing.T) {
	for closed, want := range map[bool]int{false: http.StatusOK, true: http.StatusForbidden} {
		svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
		api := New(Dependencies{
			Nodes: &fakeNodeLister{}, Observations: &fakeObservationLister{},
			Events: &fakeEventReader{}, Collectors: &fakeCollectorStatusLister{},
			Identity: svc, Config: st, WeatherDelay: st, WeatherDelayTrigger: st,
		}.withDefaults(), Options{CloseReads: closed, Clock: fixedClock(testNow), Logger: testLogger()})
		resp, body := doRequest(t, api.Handler, "GET", "/api/v1/weather-delay", roleAuth(t, svc, "p-1", identity.RoleWeather))
		if resp.StatusCode != want {
			t.Errorf("GET /weather-delay as weather, reads closed = %v: status = %d, want %d; body: %s", closed, resp.StatusCode, want, body)
		}
	}
}
