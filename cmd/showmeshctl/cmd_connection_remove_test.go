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

type sentDelete struct{ path, body, ifMatch string }

// connectionServer answers reads with list, records deletes and refuses them
// when refusal is set. It fails the test on a PUT.
func connectionServer(t *testing.T, list, refusal string) (*httptest.Server, *[]sentDelete) {
	t.Helper()
	var sent []sentDelete
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ShowMesh-API-Version", "1")
		switch r.Method {
		case http.MethodDelete:
			b, _ := io.ReadAll(r.Body)
			sent = append(sent, sentDelete{r.URL.Path, string(b), r.Header.Get("If-Match")})
			if refusal != "" {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_, _ = fmt.Fprintf(w, `{"type":"about:blank","title":"Delete refused","status":409,"detail":%q}`, refusal)
				return
			}
		case http.MethodGet:
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, list)
	}))
	t.Cleanup(ts.Close)
	return ts, &sent
}

func TestCmdFPPRemove(t *testing.T) {
	const list = `{"serverTime":"2026-10-20T06:00:00Z","kind":"fpp.endpoints","revision":3,"payload":{"endpoints":[]},"updatedAt":"2026-10-20T06:00:00Z","source":"api","restartRequiredReason":"No restart is needed."}`
	run := func(ts *httptest.Server, args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := cmdFPP(append([]string{"remove", "--server", ts.URL, "--token", "t"}, args...), &stdout, &stderr, time.Now)
		return code, stdout.String(), stderr.String()
	}

	ts, sent := connectionServer(t, list, "")
	if code, _, stderr := run(ts, "barn"); code != exitUsage || len(*sent) != 0 || !strings.Contains(stderr, "--confirm") {
		t.Errorf("without --confirm: code %d, sent %v, stderr %s", code, *sent, stderr)
	}
	code, stdout, stderr := run(ts, "--confirm", "barn")
	if code != exitOK || !strings.Contains(stdout, "FPP barn removed") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if want := (sentDelete{"/api/v1/config/fpp.endpoints/barn", `{"confirm":true}`, ""}); len(*sent) != 1 || (*sent)[0] != want {
		t.Errorf("sent %v, want %v", *sent, want)
	}

	const refusal = `Not deleted: FPP barn is still used by show Halloween.`
	ts, _ = connectionServer(t, list, refusal)
	if code, _, stderr := run(ts, "--confirm", "barn"); code == exitOK || !strings.Contains(stderr, refusal) {
		t.Errorf("refused delete: code %d, stderr %q, want the coordinator's text", code, stderr)
	}
}

func TestCmdResolumeInstanceRemove(t *testing.T) {
	run := func(ts *httptest.Server, args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := cmdResolumeInstance(append([]string{"remove", "--server", ts.URL, "--token", "t"}, args...), &stdout, &stderr, time.Now)
		return code, stdout.String(), stderr.String()
	}
	const path = "/api/v1/config/resolume.instances/"
	for name, tc := range map[string]struct {
		args []string
		want sentDelete
	}{
		"bare":     {nil, sentDelete{path + "arena-1", `{"confirm":true}`, `"2"`}},
		"with id":  {[]string{"other"}, sentDelete{path + "other", `{"confirm":true}`, `"2"`}},
		"if-match": {[]string{"--if-match", "1"}, sentDelete{path + "arena-1", `{"confirm":true}`, `"1"`}},
		"force":    {[]string{"--force"}, sentDelete{path + "arena-1", `{"confirm":true}`, ""}},
	} {
		t.Run(name, func(t *testing.T) {
			ts, sent := connectionServer(t, testResolumeInstancesOSCResponse, "")
			if code, _, stderr := run(ts, tc.args...); code != exitOK {
				t.Fatalf("exit code = %d; stderr=%s", code, stderr)
			}
			if len(*sent) != 1 || (*sent)[0] != tc.want {
				t.Errorf("sent %v, want %v", *sent, tc.want)
			}
		})
	}

	const refusal = `Not deleted: Resolume arena-1 is still used by action Lights up.`
	ts, _ := connectionServer(t, testResolumeInstancesOSCResponse, refusal)
	if code, _, stderr := run(ts); code == exitOK || !strings.Contains(stderr, refusal) {
		t.Errorf("refused delete: code %d, stderr %q, want the coordinator's text", code, stderr)
	}

	empty := strings.Replace(testResolumeInstancesOSCResponse, `{"id":"arena-1","url":"http://10.0.1.30:8080","oscPort":7001,"control":"osc"}`, "", 1)
	ts, sent := connectionServer(t, empty, "")
	if code, _, stderr := run(ts); code != exitOK || len(*sent) != 0 || !strings.Contains(stderr, "Nothing was removed") {
		t.Errorf("nothing configured: code %d, sent %v, stderr %q", code, *sent, stderr)
	}
}
