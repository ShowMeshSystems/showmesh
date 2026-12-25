package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func runAudioLTCTest(t *testing.T, outcome, reason string, args ...string) (code int, stdout, stderr, request string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		request = strings.TrimSpace(r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/nodes/node-a/audio/ltc-test") + " " + string(raw))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprintf(w, `{"serverTime":"2026-08-18T22:00:00Z","nodeId":"node-a","allowed":%t,"notAllowedReason":%q,"timeLimitSeconds":600,"testRunning":%s}`, reason == "", reason, outcome)
			return
		}
		_, _ = fmt.Fprintf(w, `{"serverTime":"2026-08-18T22:00:00Z","command":{"commandId":"c","action":"audio.ltc_test.start","nodeId":"node-a",
			"outcome":%q,"reason":%q,"startTimecode":"01:00:00:00","frameRate":"25","timeLimitSeconds":600,
			"dispatchedAt":"2026-08-18T22:00:00Z","resolvedAt":null,"attributionDegraded":false}}`, outcome, reason)
	}))
	defer ts.Close()
	var out, errOut bytes.Buffer
	code = cmdAudio(append([]string{"ltc-test", args[0], "--server", ts.URL}, args[1:]...), &out, &errOut, time.Now)
	return code, out.String(), errOut.String(), request
}

func TestCmdAudioLTCTest(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, reason string
		args                  []string
		code                  int
		request, stdout       string
	}{
		{"allowed", "null", "", []string{"status", "node-a"}, exitOK, "GET", "node-a has not reported whether a timecode test is running.\nA timecode test is allowed on node-a now.\nA test ends by itself after 10m0s."},
		{"running", "true", "Show mode is on.", []string{"status", "node-a"}, exitOK, "GET", "A timecode test is running on node-a.\nA timecode test is not allowed on node-a now: Show mode is on."},
		{"not running", "false", "", []string{"status", "node-a"}, exitOK, "GET", "No timecode test is running on node-a."},
		{"start", "started", "", []string{"start", "node-a"}, exitOK, "POST /start {}", "sends timecode from 01:00:00:00 at frame rate 25"},
		{"start with values", "started", "", []string{"start", "--start-time", "01:00:00:00", "--frame-rate", "25", "node-a"}, exitOK,
			`POST /start {"startTimecode":"01:00:00:00","frameRate":"25"}`, "The test ends by itself after 10m0s."},
		{"start refused", "refused", "No timecode output.", []string{"start", "node-a"}, exitCommandUnconfirmed, "POST /start {}", "No timecode output."},
		{"start answered stopped", "stopped", "", []string{"start", "node-a"}, exitAPIError, "POST /start {}", "Do not take it as success"},
		{"stop", "stopped", "", []string{"stop", "node-a"}, exitOK, "POST /stop {}", "no timecode test is running on node-a"},
		{"stop unanswered", "unconfirmable", "The node did not answer.", []string{"stop", "node-a"}, exitCommandUnconfirmed, "POST /stop {}", "The node did not answer."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr, request := runAudioLTCTest(t, tc.outcome, tc.reason, tc.args...)
			if code != tc.code || request != tc.request || !strings.Contains(stdout, tc.stdout) {
				t.Errorf("exit = %d, request = %q, stdout = %q, want %d, %q, %q; stderr=%s", code, request, stdout, tc.code, tc.request, tc.stdout, stderr)
			}
		})
	}
	if code, stdout, _, _ := runAudioLTCTest(t, "started", "", "start", "--output", "json", "node-a"); code != exitOK || !strings.Contains(stdout, `"timeLimitSeconds": 600`) {
		t.Errorf("json: exit = %d, stdout = %s", code, stdout)
	}
	if code, _, _, request := runAudioLTCTest(t, "", "", "start"); code != exitUsage || request != "" {
		t.Errorf("no node: exit = %d, request = %q, want a usage error and nothing sent", code, request)
	}
}
