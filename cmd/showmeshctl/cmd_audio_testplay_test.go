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

const audioTestListBody = `{"serverTime":"2026-08-18T22:00:00Z","nodeId":"node-a","sessionId":"node-test",
	"allowed":false,"notAllowedReason":"A night session is open.","filesReportedAt":"2026-08-18T22:00:00Z","filesReason":"",
	"files":[{"contentHash":"sha256:one","name":"Song.mp3","filename":"Song.flac","sizeBytes":10},
	{"contentHash":"sha256:two","name":"Twin.wav","filename":"Twin.wav","sizeBytes":20},
	{"contentHash":"sha256:three","name":"Twin.wav","filename":"Twin.wav","sizeBytes":30}]}`

// runAudioTest runs one command against a fake coordinator and returns every
// request it got as "METHOD path body".
func runAudioTest(t *testing.T, outcome, reason string, args ...string) (code int, stdout, stderr string, requests []string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		requests = append(requests, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(raw)))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, audioTestListBody)
			return
		}
		_, _ = fmt.Fprintf(w, `{"serverTime":"2026-08-18T22:00:00Z","command":{"commandId":"c","idempotencyKey":"k",
			"action":"audio.session.start","nodeId":"node-a","sessionId":"node-test","replay":false,"outcome":%q,"reason":%q,
			"dispatchedAt":"2026-08-18T22:00:00Z","resolvedAt":null,"attributionDegraded":false}}`, outcome, reason)
	}))
	defer ts.Close()
	var out, errOut bytes.Buffer
	full := append([]string{"test", args[0], "--server", ts.URL}, args[1:]...)
	code = cmdAudio(full, &out, &errOut, time.Now)
	return code, out.String(), errOut.String(), requests
}

func TestCmdAudioTestList(t *testing.T) {
	code, stdout, stderr, _ := runAudioTest(t, "", "", "list", "node-a")
	if code != exitOK {
		t.Fatalf("exit = %d; stderr=%s", code, stderr)
	}
	for _, want := range []string{"not allowed on node-a now: A night session is open.", "Song.mp3", "Song.flac", "sha256:one"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if _, stdout, _, _ := runAudioTest(t, "", "", "list", "--output", "json", "node-a"); !strings.Contains(stdout, `"notAllowedReason"`) {
		t.Errorf("json output = %s", stdout)
	}
}

func TestCmdAudioTestListShowsAnUnconfirmedStop(t *testing.T) {
	const reason = "Node node-a did not confirm that its audio test stopped."
	if _, stdout, _, _ := runAudioTest(t, "", "", "list", "node-a"); strings.Contains(stdout, "stop") {
		t.Errorf("the normal list mentions a stop:\n%s", stdout)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ShowMesh-API-Version", "1")
		_, _ = fmt.Fprint(w, strings.Replace(audioTestListBody, `"allowed":false`,
			`"allowed":false,"stopUnconfirmed":true,"stopUnconfirmedSince":"2026-08-18T21:59:00Z","stopUnconfirmedBy":"operator","stopUnconfirmedReason":"`+reason+`"`, 1))
	}))
	defer ts.Close()
	var out, errOut bytes.Buffer
	if code := cmdAudio([]string{"test", "list", "--server", ts.URL, "node-a"}, &out, &errOut, time.Now); code != exitOK {
		t.Fatalf("exit = %d; stderr=%s", code, errOut.String())
	}
	for _, want := range []string{reason, "The stop was sent at 2026-08-18T21:59:00Z."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
}

func TestCmdAudioTestPlayResolvesNameOrHash(t *testing.T) {
	for file, hash := range map[string]string{"Song.mp3": "sha256:one", "Song.flac": "sha256:one", "sha256:two": "sha256:two", "sha256:gone": "sha256:gone"} {
		code, _, stderr, requests := runAudioTest(t, "started", "", "play", "node-a", file)
		want := `POST /api/v1/nodes/node-a/audio/test/play {"contentHash":"` + hash + `"}`
		if code != exitOK || len(requests) != 2 || requests[1] != want {
			t.Errorf("play %s: exit = %d, requests = %q, want %q; stderr=%s", file, code, requests, want, stderr)
		}
	}
	code, _, stderr, requests := runAudioTest(t, "started", "", "play", "node-a", "Twin.wav")
	if code != exitUsage || len(requests) != 1 || !strings.Contains(stderr, "sha256:two, sha256:three") {
		t.Errorf("ambiguous name: exit = %d, requests = %q, stderr = %s", code, requests, stderr)
	}
	code, _, stderr, requests = runAudioTest(t, "started", "", "play", "node-a", "Missing.wav")
	if code != exitNotFound || len(requests) != 1 || !strings.Contains(stderr, "node-a holds no audio file named Missing.wav") {
		t.Errorf("missing name: exit = %d, requests = %q, stderr = %s", code, requests, stderr)
	}
}

func TestCmdAudioTestPauseResumeStop(t *testing.T) {
	for op, outcome := range map[string]string{"pause": "position", "resume": "started", "stop": "stopped"} {
		code, _, stderr, requests := runAudioTest(t, outcome, "", op, "node-a")
		if code != exitOK || len(requests) != 1 || !strings.HasPrefix(requests[0], "POST /api/v1/nodes/node-a/audio/test/"+op) {
			t.Errorf("%s: exit = %d, requests = %q, stderr = %s", op, code, requests, stderr)
		}
	}
	code, stdout, _, _ := runAudioTest(t, "unconfirmable", "The node did not answer in time.", "stop", "node-a")
	if code != exitCommandUnconfirmed || !strings.Contains(stdout, "The node did not answer in time.") {
		t.Errorf("unanswered stop: exit = %d, stdout = %s", code, stdout)
	}
	if code, _, _, requests := runAudioTest(t, "", "", "play", "node-a"); code != exitUsage || len(requests) != 0 {
		t.Errorf("play with no file: exit = %d, requests = %q, want usage", code, requests)
	}
}
