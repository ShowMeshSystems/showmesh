package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// This file tests BUILD-PLAN Step 7 seam B's three write subcommands:
// discover, declare, undeclare. Each drives a real httptest.Server, exactly
// like this package's other cmd_*_test.go files, so the request this
// program actually issues (method, path, body) is what is under test, not
// a mock of the client.

func TestCmdDiscoverPrintsProposals(t *testing.T) {
	var gotMethod, gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		_, _ = fmt.Fprint(w, `{"serverTime":"2026-08-10T21:00:00Z",
			"run":{"id":"run-1","startedAt":"2026-08-10T21:00:00Z","finishedAt":"2026-08-10T21:00:01Z",
			       "complete":true,"reason":null,"foundCount":2,
			       "initiatedByPrincipalId":"p1","initiatedByPrincipalName":"admin-1"},
			"proposals":[{"nodeId":"shed-01","source":"node"},{"nodeId":"player-01","source":"fpp"}]}`)
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	code := cmdDiscover([]string{"--server", ts.URL, "--token", "t"}, &stdout, &stderr, fixedClock(mustParse(t, "2026-08-10T21:00:00Z")))
	if code != exitOK {
		t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, stderr.String())
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/api/v1/discovery/runs" {
		t.Errorf("path = %q, want /api/v1/discovery/runs", gotPath)
	}

	out := stdout.String()
	if !strings.Contains(out, "shed-01") || !strings.Contains(out, "player-01") {
		t.Errorf("output missing proposals:\n%s", out)
	}
	if !strings.Contains(out, "showmeshctl declare") {
		t.Errorf("output does not point at `showmeshctl declare` for promoting a proposal:\n%s", out)
	}
}

func TestCmdDiscoverNoProposalsStatesHonestLimit(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		_, _ = fmt.Fprint(w, `{"serverTime":"2026-08-10T21:00:00Z",
			"run":{"id":"run-1","startedAt":"2026-08-10T21:00:00Z","finishedAt":"2026-08-10T21:00:01Z",
			       "complete":true,"reason":null,"foundCount":0,
			       "initiatedByPrincipalId":"p1","initiatedByPrincipalName":"admin-1"},
			"proposals":[]}`)
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	code := cmdDiscover([]string{"--server", ts.URL, "--token", "t"}, &stdout, &stderr, fixedClock(mustParse(t, "2026-08-10T21:00:00Z")))
	if code != exitOK {
		t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	// B1's honest consequence: this program must not imply discovery finds
	// equipment it structurally cannot.
	if !strings.Contains(out, "never contacted ShowMesh") {
		t.Errorf("output does not state the no-active-probing limitation:\n%s", out)
	}
}

func TestCmdDiscoverForbiddenNamesScope(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("ShowMesh-API-Version", "1")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"type":"https://showmesh.dev/problems/forbidden","title":"Forbidden","status":403,"detail":"this principal does not hold the required scope: config:write","serverTime":"2026-08-10T21:00:00Z"}`)
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	code := cmdDiscover([]string{"--server", ts.URL, "--token", "t"}, &stdout, &stderr, fixedClock(mustParse(t, "2026-08-10T21:00:00Z")))
	if code != exitForbidden {
		t.Fatalf("exit code = %d, want exitForbidden (%d); stderr=%s", code, exitForbidden, stderr.String())
	}
	if !strings.Contains(stderr.String(), "config:write") {
		t.Errorf("stderr = %q, want it to name the missing scope", stderr.String())
	}
}

func TestCmdDeclareSendsLabelAndNotes(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody declareNodeRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		_, _ = fmt.Fprint(w, `{"serverTime":"2026-08-10T21:00:00Z","declaration":{
			"declared":true,"label":"Shed controller","notes":"north yard","declaredAt":"2026-08-10T21:00:00Z",
			"declaredByPrincipalId":"p1","declaredByPrincipalName":"admin-1",
			"discoveryState":"unknown","discoveryReason":"no discovery run history is available",
			"lastDiscoveryRunId":null,"lastDiscoveredAt":null}}`)
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	code := cmdDeclare([]string{"--server", ts.URL, "--token", "t", "--label", "Shed controller", "--notes", "north yard", "shed-01"},
		&stdout, &stderr, fixedClock(mustParse(t, "2026-08-10T21:00:00Z")))
	if code != exitOK {
		t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, stderr.String())
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/api/v1/nodes/shed-01/declaration" {
		t.Errorf("path = %q, want /api/v1/nodes/shed-01/declaration", gotPath)
	}
	if gotBody.Label == nil || *gotBody.Label != "Shed controller" || gotBody.Notes == nil || *gotBody.Notes != "north yard" {
		t.Errorf("request body = %+v, want label/notes forwarded", gotBody)
	}
	if !strings.Contains(stdout.String(), "Shed controller") {
		t.Errorf("output missing declared label:\n%s", stdout.String())
	}
}

// TestCmdDeclareWithNoFlagsOmitsLabelAndNotesFromTheRequest is DEFECT 6's
// own regression coverage: before the fix, cmdDeclare sent
// {"label":"","notes":""} on EVERY invocation regardless of whether
// --label/--notes were passed, so a bare `showmeshctl declare shed-01`
// after an earlier `showmeshctl declare --label "Shed controller"
// shed-01` silently erased the label. Broken deliberately to confirm this
// fails first: reverting cmdDeclare's fs.Visit gating (declareNodeRequest{Label:
// &label, Notes: &notes} unconditionally) makes gotBody.Label/Notes both
// non-nil pointers to "" here, and this test catches that immediately.
func TestCmdDeclareWithNoFlagsOmitsLabelAndNotesFromTheRequest(t *testing.T) {
	var gotBody declareNodeRequest
	var gotBodyRaw []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBodyRaw, _ = io.ReadAll(r.Body)
		_ = json.Unmarshal(gotBodyRaw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		_, _ = fmt.Fprint(w, `{"serverTime":"2026-08-10T21:00:00Z","declaration":{
			"declared":true,"label":"Shed controller","notes":"north yard","declaredAt":"2026-08-10T21:00:00Z",
			"declaredByPrincipalId":"p1","declaredByPrincipalName":"admin-1",
			"discoveryState":"unknown","discoveryReason":"no discovery run history is available",
			"lastDiscoveryRunId":null,"lastDiscoveredAt":null,
			"notSeenAsOfRunId":null,"notSeenAsOfRunFinishedAt":null}}`)
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	code := cmdDeclare([]string{"--server", ts.URL, "--token", "t", "shed-01"},
		&stdout, &stderr, fixedClock(mustParse(t, "2026-08-10T21:00:00Z")))
	if code != exitOK {
		t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, stderr.String())
	}
	if gotBody.Label != nil || gotBody.Notes != nil {
		t.Errorf("request body = %+v (raw %s), want both label and notes ABSENT (nil) when neither flag was passed",
			gotBody, gotBodyRaw)
	}
}

func TestNodeDeleteCommandsPrintTheListAndDeleteOnlyWithConfirm(t *testing.T) {
	const preview = `{"serverTime":"2026-08-10T21:00:00Z","nodeId":"shed-01","fingerprint":"abc","summary":"Deleting shed-01 removes 1 item and changes 1 other.","blockedReason":"",
		"objects":[{"kind":"show.cue","id":"c1","name":"Opening","show":"halloween","outcome":"changed","loses":["The audio no longer names shed-01."],"after":["The audio plays on barn."]}],
		"showsWithoutAudioNode":[{"id":"halloween","name":"Halloween","summary":"This show is left with no audio node set."}]}`
	for _, cmd := range []struct {
		name, path string
		run        func([]string, io.Writer, io.Writer, func() time.Time) int
	}{
		{"undeclare", "/api/v1/nodes/shed-01/declaration", cmdUndeclare},
		{"audio node delete", "/api/v1/config/audio.node/shed-01", cmdAudioNodeDelete},
	} {
		for _, confirm := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s confirm=%v", cmd.name, confirm), func(t *testing.T) {
				var calls []string
				var body map[string]any
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls = append(calls, r.Method+" "+r.URL.Path)
					w.Header().Set("ShowMesh-API-Version", "1")
					if r.Method == http.MethodGet {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, preview)
						return
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					w.WriteHeader(http.StatusNoContent)
				}))
				defer ts.Close()

				args := []string{"--server", ts.URL, "--token", "t"}
				want := []string{"GET " + cmd.path + "/delete-preview"}
				if confirm {
					args, want = append(args, "--confirm"), append(want, "DELETE "+cmd.path)
				}
				var stdout, stderr bytes.Buffer
				if code := cmd.run(append(args, "shed-01"), &stdout, &stderr, fixedClock(mustParse(t, "2026-08-10T21:00:00Z"))); code != exitOK {
					t.Fatalf("exit code = %d, want exitOK; stderr=%s", code, stderr.String())
				}
				if !slices.Equal(calls, want) {
					t.Errorf("calls = %q, want %q", calls, want)
				}
				if confirm && (body["confirm"] != true || body["previewFingerprint"] != "abc") {
					t.Errorf("delete body = %v, want confirm and the preview's fingerprint", body)
				}
				for _, line := range []string{"show.cue c1 (Opening) in show halloween", "The audio no longer names shed-01.", "The audio plays on barn.", "show Halloween. This show is left"} {
					if !strings.Contains(stdout.String(), line) {
						t.Errorf("output is missing %q:\n%s", line, stdout.String())
					}
				}
				if strings.Contains(stdout.String(), "Nothing was changed") == confirm {
					t.Errorf("output with confirm=%v:\n%s", confirm, stdout.String())
				}
			})
		}
	}
}
