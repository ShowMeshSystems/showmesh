package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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
