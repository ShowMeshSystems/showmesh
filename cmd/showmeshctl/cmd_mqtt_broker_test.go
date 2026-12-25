package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCmdMQTTBrokerListPrintsNotices(t *testing.T) {
	const notice = "The built-in broker refuses the integration login. Restart the built-in broker."
	for body, want := range map[string]bool{
		`{"serverTime":"2026-12-01T18:05:00Z","brokers":[],"editsBlocked":"","notices":["` + notice + `"]}`: true,
		`{"serverTime":"2026-12-01T18:05:00Z","brokers":[],"editsBlocked":"","notices":[]}`:                 false,
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("ShowMesh-API-Version", "1")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
		for _, output := range []string{outputText, outputJSON} {
			var stdout, stderr bytes.Buffer
			code := run([]string{"mqtt-broker", "list", "--output", output, "--server", ts.URL}, &stdout, &stderr, fixedClock(mustParse(t, "2026-12-01T18:05:00Z")))
			if code != exitOK || strings.Contains(stdout.String(), notice) != want {
				t.Errorf("%s output = %d %q, notice shown want %v; stderr %s", output, code, stdout.String(), want, stderr.String())
			}
		}
		ts.Close()
	}
}

const mqttBrokerJSON = `{"id":"ha","url":"tcp://10.0.0.5:1883","username":"showmesh","passwordSet":true,"builtIn":false,"topicPrefix":"","revision":3,"source":"api"}`

func mqttBrokerServer(t *testing.T) (*httptest.Server, *[]releaseSettingsRequest) {
	t.Helper()
	var seen []releaseSettingsRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, releaseSettingsRequest{r.Method + " " + r.URL.Path, r.Header.Get("If-Match"), string(body)})
		w.Header().Set("ShowMesh-API-Version", "1")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/built-in"):
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"type":"` + problemConflict + `","title":"Broker change refused","status":409,
				"detail":"The built-in broker is always listed and cannot be changed or removed."}`))
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == integrationBrokerAPIPath:
			_, _ = w.Write([]byte(`{"serverTime":"2026-12-01T18:05:00Z","brokers":[` + mqttBrokerJSON + `],"editsBlocked":"Brokers are set on the coordinator.","notices":[]}`))
		default:
			_, _ = w.Write([]byte(`{"serverTime":"2026-12-01T18:05:00Z","broker":` + mqttBrokerJSON + `}`))
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &seen
}

func runMQTTBroker(t *testing.T, ts *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	full := append(append([]string{"mqtt-broker"}, args...), "--server", ts.URL)
	code := run(full, &stdout, &stderr, fixedClock(mustParse(t, "2026-12-01T18:05:00Z")))
	return code, stdout.String(), stderr.String()
}

func TestCmdMQTTBrokerListPrintsBrokersAndEditsBlocked(t *testing.T) {
	ts, _ := mqttBrokerServer(t)
	code, out, errOut := runMQTTBroker(t, ts, "list")
	if code != exitOK {
		t.Fatalf("exit code = %d; stderr=%s", code, errOut)
	}
	for _, want := range []string{"ha", "tcp://10.0.0.5:1883", "showmesh", "set", "Brokers are set on the coordinator."} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q is missing %q", out, want)
		}
	}
}

func TestCmdMQTTBrokerSetNeverPrintsThePassword(t *testing.T) {
	ts, seen := mqttBrokerServer(t)
	const secret = "ha-pass-71c2"
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{outputText, outputJSON} {
		code, out, errOut := runMQTTBroker(t, ts, "set", "ha", "--password-file", file, "--output", output)
		if code != exitOK || strings.Contains(out+errOut, secret) {
			t.Fatalf("%s set = %d, out %q, stderr %q", output, code, out, errOut)
		}
		if put := (*seen)[len(*seen)-1]; put.ifMatch != `"3"` || put.body != `{"password":"`+secret+`"}` {
			t.Fatalf("PUT = %+v", put)
		}
	}
}

func TestCmdMQTTBrokerSetClearPasswordSendsNull(t *testing.T) {
	ts, seen := mqttBrokerServer(t)
	if code, _, errOut := runMQTTBroker(t, ts, "set", "ha", "--clear-password"); code != exitOK {
		t.Fatalf("exit code = %d; stderr=%s", code, errOut)
	}
	if put := (*seen)[len(*seen)-1]; put.body != `{"password":null}` {
		t.Fatalf("PUT body = %q", put.body)
	}
}

func TestCmdMQTTBrokerRemove(t *testing.T) {
	ts, seen := mqttBrokerServer(t)
	code, out, errOut := runMQTTBroker(t, ts, "remove", "ha")
	if code != exitOK || !strings.Contains(out, "broker ha removed") {
		t.Fatalf("remove = %d %q; stderr=%s", code, out, errOut)
	}
	if req := (*seen)[0]; req.method != "DELETE "+integrationBrokerAPIPath+"/ha" || !strings.Contains(req.body, `"confirm":true`) {
		t.Fatalf("request = %+v", req)
	}
	code, out, errOut = runMQTTBroker(t, ts, "remove", "built-in")
	if code != exitConflict || out != "" || !strings.Contains(errOut, "cannot be changed or removed") {
		t.Fatalf("remove built-in = %d %q; stderr=%s", code, out, errOut)
	}
}
