package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const companionListBody = `{"serverTime":"2026-12-24T20:10:00Z","reportIntervalSeconds":5,"notReportingAfterSeconds":15,
"showTimecode":{"state":"set","frameRate":"30"},"companions":[
 {"companionId":"booth","name":"Booth Mac","principalId":"p1","principalName":"mac-1","reporting":true,
  "lastReportAt":"2026-12-24T20:09:58Z","message":"This companion is reporting.",
  "nameConflict":"Another account is reporting under this companion name. Give each companion its own name.",
  "rateComparison":{"result":"mismatch","message":"RATES DIFFER"},
  "current":{"version":"0.3.0","capabilities":[{"id":"process.supervise","version":1}],
   "arming":{"state":"armed","reason":"Following Show Night: live."},
   "resolumeSupervision":{"state":"unknown","reportedState":"napping","reason":""},
   "timecode":{"state":"locked","reportedState":"locked","reason":"","detectedFrameRate":"25","lastFrameAgeMs":40}},"lastKnown":null},
 {"companionId":"booth","name":"Booth Mac","principalId":"p2","principalName":"mac-2","reporting":false,
  "lastReportAt":"2026-12-24T19:00:00Z","message":"This companion is not reporting.","nameConflict":null,
  "rateComparison":{"result":"not_comparable","message":"NOT REPORTING"},"current":null,
  "lastKnown":{"version":"0.2.0","capabilities":[],"arming":{"state":"disarmed","reason":""},
   "resolumeSupervision":{"state":"present","reportedState":"present","reason":""},
   "timecode":{"state":"no-lock","reportedState":"no-lock","reason":"","detectedFrameRate":null,"lastFrameAgeMs":null}}}
]}`

func runCompanion(t *testing.T, body string, args ...string) (int, string, string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/companion-status" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("ShowMesh-API-Version", "1")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	args = append([]string{"companion", args[0], "--server", ts.URL}, args[1:]...)
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr, fixedClock(mustParse(t, "2026-12-24T20:10:00Z")))
	return code, stdout.String(), stderr.String()
}

func TestCmdCompanionListNeverPrintsOldValuesAsCurrent(t *testing.T) {
	code, out, errOut := runCompanion(t, companionListBody, "list")
	if code != exitOK {
		t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, errOut)
	}
	for _, want := range []string{"armed", `unknown ("napping")`, "RATES DIFFER", "Another account is reporting"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output lacks %q:\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "mac-2") && (strings.Contains(line, "disarmed") || strings.Contains(line, "no-lock") || !strings.Contains(line, "2026-12-24T19:00:00Z")) {
			t.Errorf("stopped companion's row shows old values or no last report: %q", line)
		}
	}
}

func TestCmdCompanionShowMarksOldValuesAndShowsBothAccounts(t *testing.T) {
	code, out, errOut := runCompanion(t, companionListBody, "show", "booth")
	if code != exitOK {
		t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, errOut)
	}
	current, stopped, found := strings.Cut(out, "\n\n")
	if !found || strings.Contains(current, "LAST KNOWN") || !strings.Contains(current, "Following Show Night: live.") {
		t.Errorf("reporting companion printed wrong:\n%s", out)
	}
	if !strings.Contains(stopped, "LAST KNOWN ARMING") || strings.Contains(stopped, "\nARMING") {
		t.Errorf("stopped companion's values are not marked as old:\n%s", stopped)
	}

	code, out, _ = runCompanion(t, companionListBody, "show", "--output", "json", "booth")
	var decoded companionStatusListResponse
	if err := json.Unmarshal([]byte(out), &decoded); code != exitOK || err != nil || len(decoded.Companions) != 2 {
		t.Errorf("json output code %d err %v:\n%s", code, err, out)
	}
}

func TestCmdCompanionShowUnknownAndEmptyList(t *testing.T) {
	if code, _, errOut := runCompanion(t, companionListBody, "show", "stage"); code != exitNotFound || !strings.Contains(errOut, "stage") {
		t.Errorf("show of an unknown companion = %d %q, want exitNotFound naming it", code, errOut)
	}
	empty := `{"serverTime":"2026-12-24T20:10:00Z","reportIntervalSeconds":5,"notReportingAfterSeconds":15,"showTimecode":{"state":"not_set","frameRate":null},"companions":[]}`
	if code, out, _ := runCompanion(t, empty, "list"); code != exitOK || !strings.Contains(out, "No companion has reported") {
		t.Errorf("empty list = %d %q", code, out)
	}
}
