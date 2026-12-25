//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"

	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// publishHelloBurst publishes hello for n never-seen node IDs from one test-only MQTT client,
// QoS 0 and not retained, back to back, so that many inventory writes land close together.
// It fails t on any connect or publish error, so callers have no error to check.
func publishHelloBurst(t *testing.T, n int) {
	t.Helper()
	// ADR-024 decision 10: the broker no longer allows anonymous
	// connections, and — deliberately — no credential for any of the four
	// real principal classes (each agent, the coordinator, the fpp role,
	// the healthcheck principal) can publish hello for arbitrary,
	// never-before-seen node IDs from one connection; that is exactly the
	// deferred item this ACL exists to close (see ADR-024's context
	// section). This helper needs a dedicated, clearly TEST-ONLY
	// credential instead — see envTestMQTTBurstPublisherUsername's doc
	// comment in harness_test.go and scripts/test-integration.sh's own
	// comment on the acl.conf stanza that grants it.
	if testMQTTBurstPublisherUsername == "" {
		t.Skipf("%s is not set; this test needs `make test-integration`'s broker, which provisions the dedicated test-only burst-publisher credential", envTestMQTTBurstPublisherUsername)
	}

	serverURL, err := url.Parse(brokerURL)
	if err != nil {
		t.Fatalf("parse broker url %q: %v", brokerURL, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	connected := make(chan struct{}, 1)
	cfg := autopaho.ClientConfig{
		ServerUrls:      []*url.URL{serverURL},
		KeepAlive:       30,
		ConnectTimeout:  10 * time.Second,
		ConnectUsername: testMQTTBurstPublisherUsername,
		ConnectPassword: []byte(testMQTTBurstPublisherPassword),
		OnConnectionUp: func(*autopaho.ConnectionManager, *paho.Connack) {
			select {
			case connected <- struct{}{}:
			default:
			}
		},
		ClientConfig: paho.ClientConfig{ClientID: "burst-publisher-" + uniqueSuffix()},
	}
	cm, err := autopaho.NewConnection(ctx, cfg)
	if err != nil {
		t.Fatalf("start burst publisher connection: %v", err)
	}
	defer func() { _ = cm.Disconnect(context.Background()) }()

	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatalf("burst publisher did not connect to the broker in time")
	}

	for i := 0; i < n; i++ {
		nodeID := fmt.Sprintf("burst-%s-%d", uniqueSuffix(), i)
		env, err := mqttproto.NewHelloEnvelope(nil, nodeID, mqttproto.HelloPayload{
			Platform: "p", AgentVersion: "v", BootID: "b", StartedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("build hello envelope %d: %v", i, err)
		}
		payload, err := json.Marshal(env)
		if err != nil {
			t.Fatalf("marshal hello envelope %d: %v", i, err)
		}
		topic, err := mqttproto.HelloTopic(nodeID)
		if err != nil {
			t.Fatalf("build hello topic %d: %v", i, err)
		}
		if _, err := cm.Publish(ctx, &paho.Publish{QoS: 0, Retain: false, Topic: topic, Payload: payload}); err != nil {
			t.Fatalf("publish hello %d: %v", i, err)
		}
	}
}

// readStreamFor opens GET /api/v1/stream with headers merged on top of the
// coordinator's own default auth header (if any), reads raw bytes for up to
// d, and returns whatever was captured plus the response's status code.
// Reading is bounded by a request context deadline, not resp.Body.Close —
// the streaming client this package needs must not carry the same
// http.Client.Timeout every other request uses (that would cut a healthy,
// idle stream exactly the way showmeshctl's own watch avoids it — see that
// package's cmdWatch doc comment).
func readStreamFor(t *testing.T, coord *testCoordinator, extraHeaders map[string]string, d time.Duration) (status int, raw string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, coord.url("/api/v1/stream"), nil)
	if err != nil {
		t.Fatalf("build stream request: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	if coord.token != "" {
		req.Header.Set("Authorization", "Bearer "+coord.token)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var buf strings.Builder
	r := bufio.NewReader(resp.Body)
	for {
		line, err := r.ReadString('\n')
		buf.WriteString(line)
		if err != nil {
			break
		}
	}
	return resp.StatusCode, buf.String()
}

// TestSSEStreamNeverEmitsIDLineAndIgnoresLastEventID pins contract section
// 6.4's two hardest-to-notice rules at the process level, over a real
// socket: no "id:" line is ever written (which would teach a browser's
// EventSource to resume from a local model OPERATOR-UI section 6 forbids
// resuming from), and a request carrying Last-Event-ID is served
// identically to one without it — never rejected, never given different
// content.
func TestSSEStreamNeverEmitsIDLineAndIgnoresLastEventID(t *testing.T) {
	requireBroker(t)
	coord := startCoordinator(t, t.TempDir(), "coord-"+uniqueSuffix())

	status, raw := readStreamFor(t, coord, map[string]string{"Last-Event-ID": "999999"}, 2*time.Second)
	if status != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", status)
	}
	if !strings.Contains(raw, "event: stream.start") {
		t.Fatalf("did not observe stream.start with Last-Event-ID set; captured:\n%s", raw)
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimRight(line, "\r")
		if strings.HasPrefix(trimmed, "id:") {
			t.Errorf("stream emitted a forbidden %q line; contract section 6.4 requires no id: line ever, ever", trimmed)
		}
	}
}

// TestAPICloseReadsEnforcedWhenSet is contract section 6.8 and Task F spec
// item 6's ADR-024 descendant: with SHOWMESH_API_CLOSE_READS=true and a
// real, per-principal bearer token (minted via the create-admin/
// issue-token host-level subcommands — ADR-024 decision 9's path,
// exercised here against the real coordinator binary, never a shared
// secret), every /api/v1/* request (including the SSE stream) is 401
// without a credential and 200 with the correct one, while /healthz and
// /readyz stay open.
//
// This replaces the retired TestAPITokenEnforcedWhenSet, which exercised
// SHOWMESH_API_TOKEN by passing coordinatorConfig.apiToken — a field that
// set that exact environment variable. ADR-024 decision 2 retires
// SHOWMESH_API_TOKEN outright: a coordinator carrying this record refuses
// to start at all when it is still set (config.checkAPITokenRetired), so
// the old test's own setup made every coordinator subprocess it started
// fail before ever reaching the behavior under test — this suite's CI-red
// state at HEAD.
func TestAPICloseReadsEnforcedWhenSet(t *testing.T) {
	requireBroker(t)
	dataDir := t.TempDir()
	name, password := "admin-"+uniqueSuffix(), "a-strong-password-1"
	token := createAdminAndIssueToken(t, dataDir, name, password)

	coord := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: dataDir, clientID: "coord-" + uniqueSuffix(), closeReads: true, bearerToken: token,
	})

	if status, _ := coord.getRawWithHeaders(t, "/healthz", nil); status != http.StatusOK {
		t.Errorf("/healthz status = %d, want 200 (probes stay open even with reads closed)", status)
	}
	if status, _ := coord.getRawWithHeaders(t, "/readyz", nil); status != http.StatusOK && status != http.StatusServiceUnavailable {
		t.Errorf("/readyz status = %d, want 200 or 503, but never 401", status)
	}

	if status, body := coord.getRawWithHeaders(t, "/api/v1/nodes", nil); status != http.StatusUnauthorized {
		t.Errorf("/api/v1/nodes with no Authorization header: status = %d, want 401; body: %s", status, body)
	}
	if status, body := coord.getRawWithHeaders(t, "/api/v1/nodes", map[string]string{"Authorization": "Bearer wrong-token"}); status != http.StatusUnauthorized {
		t.Errorf("/api/v1/nodes with a wrong token: status = %d, want 401; body: %s", status, body)
	}
	if status, body := coord.getRaw(t, "/api/v1/nodes"); status != http.StatusOK { // coord.getRaw attaches the correct token
		t.Errorf("/api/v1/nodes with the correct token: status = %d, want 200; body: %s", status, body)
	}

	// The stream too, per contract section 6.8's explicit "enforce it on
	// /api/v1/stream too".
	streamStatus, _ := readStreamFor(t, coord, map[string]string{"Authorization": ""}, 500*time.Millisecond)
	// net/http sends a header set to "" as an empty "Authorization:" line, not an absent one, so
	// this exercises a present but empty bearer credential, which must also answer 401.
	if streamStatus != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/stream with no valid token: status = %d, want 401", streamStatus)
	}
}

// TestAPIStreamOpensSuccessfullyWithCloseReadsEnabled proves that with reads closed and a
// valid credential, /api/v1/stream opens and delivers real frames, not only that it answers
// 401 without one. The stream is read with fetch because EventSource cannot set headers.
func TestAPIStreamOpensSuccessfullyWithCloseReadsEnabled(t *testing.T) {
	requireBroker(t)
	dataDir := t.TempDir()
	name, password := "admin-"+uniqueSuffix(), "a-strong-password-1"
	token := createAdminAndIssueToken(t, dataDir, name, password)

	coord := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: dataDir, clientID: "coord-" + uniqueSuffix(), closeReads: true, bearerToken: token,
	})

	status, raw := readStreamFor(t, coord, nil, 2*time.Second) // readStreamFor's nil extraHeaders still gets coord.token attached, since coord.token != ""
	if status != http.StatusOK {
		t.Fatalf("GET /api/v1/stream with the correct token: status = %d, want 200; body: %s", status, raw)
	}
	if !strings.Contains(raw, "event: stream.start") {
		t.Errorf("GET /api/v1/stream with the correct token never emitted stream.start; captured:\n%s", raw)
	}
	if !strings.Contains(raw, "\"snapshotRequired\":true") {
		t.Errorf("GET /api/v1/stream with the correct token: stream.start payload missing snapshotRequired:true; captured:\n%s", raw)
	}
}

// TestAPIFPPWireCarriesCollectionFailedAndLastPollError pins collection_failed and a non-null
// lastPollError on the wire, using a real coordinator with a valid but never-answering FPP
// endpoint (127.0.0.1:1), which produces both once the first poll completes.
func TestAPIFPPWireCarriesCollectionFailedAndLastPollError(t *testing.T) {
	requireBroker(t)
	instanceID := "unreachable-" + uniqueSuffix()
	coord := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: t.TempDir(), clientID: "coord-" + uniqueSuffix(),
		fppEndpoints: instanceID + "=http://127.0.0.1:1",
	})

	var body []byte
	waitFor(t, 15*time.Second, 100*time.Millisecond, func() bool {
		var status int
		status, body = coord.getRaw(t, "/api/v1/fpp/"+instanceID)
		return status == http.StatusOK && strings.Contains(string(body), "collection_failed")
	}, "the FPP collector's first poll against an unreachable endpoint to produce collection_failed evidence")

	// Raw-key checks against the literal bytes (contract section 1's
	// standing rule), not a re-decoded struct: this endpoint's whole point
	// here is proving these two exact strings/values reach the wire, which
	// a struct field that happened to rename its JSON tag would still let
	// pass if asserted only via Go equality on the decoded value.
	if !strings.Contains(string(body), `"state":"collection_failed"`) {
		t.Errorf(`GET /api/v1/fpp/%s never contains a literal "state":"collection_failed" observation; body: %s`, instanceID, body)
	}

	var resp struct {
		Instance struct {
			LastPollError *string `json:"lastPollError"`
		} `json:"instance"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode /api/v1/fpp/%s: %v; body: %s", instanceID, err, body)
	}
	if resp.Instance.LastPollError == nil {
		t.Fatalf(`GET /api/v1/fpp/%s: lastPollError = null, want a non-nil failure reason for an unreachable instance; body: %s`, instanceID, body)
	}
	if *resp.Instance.LastPollError == "" {
		t.Errorf("GET /api/v1/fpp/%s: lastPollError is present but empty, want a real failure class", instanceID)
	}
}

// TestAPINoTokenConfiguredServesUnauthenticated proves the documented
// default posture (contract section 6.8, ADR-024 decision 2): with
// SHOWMESH_API_CLOSE_READS unset (reads open by default), /api/v1/*
// answers with no Authorization header at all, and this coordinator
// logged the required startup warning about it.
func TestAPINoTokenConfiguredServesUnauthenticated(t *testing.T) {
	requireBroker(t)
	coord := startCoordinator(t, t.TempDir(), "coord-"+uniqueSuffix())

	if status, body := coord.getRawWithHeaders(t, "/api/v1/nodes", nil); status != http.StatusOK {
		t.Fatalf("/api/v1/nodes with auth disabled: status = %d, want 200; body: %s", status, body)
	}
	if !strings.Contains(coord.logs.String(), "NO AUTHENTICATION") {
		t.Errorf("coordinator log output does not contain the required startup warning naming the exposure; logs:\n%s", coord.logs.String())
	}
}

// TestAPIVersionNegotiation is Task F spec item 7: an unsupported
// ShowMesh-API-Version request header, and an unknown path version, both
// produce application/problem+json naming the supported versions — over a
// real socket against a real subprocess, not a handler called directly.
func TestAPIVersionNegotiation(t *testing.T) {
	requireBroker(t)
	coord := startCoordinator(t, t.TempDir(), "coord-"+uniqueSuffix())

	cases := []struct {
		name    string
		path    string
		headers map[string]string
	}{
		{name: "unsupported header version", path: "/api/v1/nodes", headers: map[string]string{"ShowMesh-API-Version": "2"}},
		{name: "garbage header version", path: "/api/v1/nodes", headers: map[string]string{"ShowMesh-API-Version": "garbage"}},
		{name: "unknown path version", path: "/api/v2/nodes", headers: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := coord.getRawWithHeaders(t, tc.path, tc.headers)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body: %s", status, body)
			}
			var problem map[string]any
			if err := json.Unmarshal(body, &problem); err != nil {
				t.Fatalf("decode problem body: %v; body: %s", err, body)
			}
			if problem["type"] != "https://showmesh.dev/problems/unsupported-api-version" {
				t.Errorf(`problem "type" = %v, want the unsupported-api-version URI`, problem["type"])
			}
			versions, ok := problem["supportedVersions"].([]any)
			if !ok || len(versions) == 0 {
				t.Errorf(`problem "supportedVersions" = %v, want a non-empty array`, problem["supportedVersions"])
			}
		})
	}

	// A header explicitly set to "1" (the version this coordinator serves)
	// must succeed, proving the check is a real negotiation, not a blanket
	// rejection of the header's presence.
	if status, body := coord.getRawWithHeaders(t, "/api/v1/nodes", map[string]string{"ShowMesh-API-Version": "1"}); status != http.StatusOK {
		t.Errorf(`status with ShowMesh-API-Version: "1" = %d, want 200; body: %s`, status, body)
	}
}

// TestEventsGaplessAndDuplicateFreeAcrossSnapshotBoundary takes a snapshot, causes real
// control-plane transitions, fetches from latestEventSeq, and requires exactly the events
// that happened after the snapshot: no gap, no duplicate.
func TestEventsGaplessAndDuplicateFreeAcrossSnapshotBoundary(t *testing.T) {
	requireBroker(t)
	coord := startCoordinator(t, t.TempDir(), "coord-"+uniqueSuffix())

	nodeID := "agent-" + uniqueSuffix()
	agent := startAgent(t, agentConfig{nodeID: nodeID})
	waitOnline(t, coord, nodeID)

	snap := coord.snapshot(t)
	before := snap.LatestEventSeq

	// Cause at least one more event: an unclean kill is a genuine, fast
	// control-plane transition (online -> offline).
	agent.sigkill(t)
	waitOffline(t, coord, nodeID)

	// Bounded poll for at least one new event past the snapshot boundary —
	// recordLivenessTransition runs asynchronously relative to this test.
	var events []struct {
		Seq uint64 `json:"seq"`
	}
	var latest uint64
	var gap bool
	waitFor(t, 15*time.Second, 100*time.Millisecond, func() bool {
		status, body := coord.getRaw(t, fmt.Sprintf("/api/v1/events?since=%d", before))
		if status != http.StatusOK {
			t.Fatalf("GET /api/v1/events?since=%d: status %d, body: %s", before, status, body)
		}
		var resp struct {
			Events []struct {
				Seq uint64 `json:"seq"`
			} `json:"events"`
			LatestSeq uint64 `json:"latestSeq"`
			Gap       bool   `json:"gap"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("decode events response: %v; body: %s", err, body)
		}
		events, latest, gap = resp.Events, resp.LatestSeq, resp.Gap
		return len(events) > 0
	}, "at least one event recorded after the snapshot boundary (a control-plane transition)")

	if gap {
		t.Errorf("gap = true immediately after a snapshot boundary with no retention pruning in play, want false")
	}
	if latest < before {
		t.Errorf("latestSeq = %d, want >= the pre-transition snapshot's latestEventSeq %d", latest, before)
	}

	seen := map[uint64]bool{}
	for _, ev := range events {
		if ev.Seq <= before {
			t.Errorf("event seq %d is <= the snapshot boundary %d; want only events strictly after it (no duplicate of pre-snapshot history)", ev.Seq, before)
		}
		if seen[ev.Seq] {
			t.Errorf("event seq %d appears more than once in one response", ev.Seq)
		}
		seen[ev.Seq] = true
	}
}

// TestSlowSSEConsumerGetsResetAndDisconnected forces overflow by construction: a tiny
// per-subscriber buffer and one render pass carrying hundreds of changes. Unread bodies and
// MQTT bursts depend on scheduling, and only an HTTP body read can tell that a stream ended.
func TestSlowSSEConsumerGetsResetAndDisconnected(t *testing.T) {
	requireBroker(t)

	// burst is a resource COUNT that must land in one render pass, not a
	// byte volume racing a kernel buffer (failure 3 above). Any value
	// comfortably above the subscriber buffer of 2 would do; a few hundred
	// keeps the margin visible without making phase 1 slow.
	const burst = 200

	// PHASE 1 exists only to leave a populated database behind. Nothing
	// about the stream is exercised here, and this coordinator gets the
	// ordinary production subscriber buffer because no assertion in this
	// phase depends on it. This one needs the real broker: the burst is
	// how the database gets populated. It may well pick up other tests'
	// retained node state from the shared broker too, which only ADDS
	// resources to the batch phase 2 depends on.
	dataDir := t.TempDir()
	seed := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: dataDir, clientID: "coord-seed-" + uniqueSuffix(),
	})
	publishHelloBurst(t, burst)
	waitForNodeCount(t, seed, burst)
	seed.shutdown()

	// A fresh hub has an empty lastRendered map, so its first render pushes every stored node at
	// once into a buffer of 2. No broker is reachable, so nothing (such as other tests' retained
	// messages) can trigger that pass before this test is connected to watch it.
	coord := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: dataDir, clientID: "coord-" + uniqueSuffix(),
		brokerURL:              fmt.Sprintf("tcp://127.0.0.1:%d", closedPort(t)),
		streamSubscriberBuffer: 2,
	})

	// Connect before that first tick. StreamTickInterval is 5s and not
	// overridable; startCoordinatorWithConfig has already waited for
	// /healthz to answer, so all that remains here is one HTTP request
	// against an already-listening server. The margin is roughly two
	// orders of magnitude, and is a SHOWMESH HYPOTHESIS in one direction
	// only: it has not been measured on a maximally loaded CI runner. If
	// it were ever missed, the timeout branch below reports "logged a
	// subscriber-buffer overflow: false" rather than blaming the
	// coordinator for something the harness failed to set up.
	req, err := http.NewRequest(http.MethodGet, coord.url("/api/v1/stream"), nil)
	if err != nil {
		t.Fatalf("build stream request: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", resp.StatusCode)
	}

	// Deliberately do not read resp.Body: this is the slow consumer the test names. It does not
	// by itself create the overflow; the single large render pass does.

	// Only a returning body read proves the coordinator ended the stream; a timeout fails the
	// test. A bare close also ends the body, so the body must contain the "event: stream.reset"
	// frame naming "subscriber_too_slow".
	type readResult struct {
		body bytes.Buffer
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		var res readResult
		_, res.err = res.body.ReadFrom(resp.Body)
		done <- res
	}()

	select {
	case res := <-done:
		// bytes.Buffer.ReadFrom reports a clean end of stream as a nil
		// error, not io.EOF (it treats io.EOF as success and swallows it),
		// so nil here IS the ordinary "the coordinator ended the response"
		// outcome. Anything non-nil is a transport-level failure worth
		// naming in the log, but either way the body assertions below —
		// not the error value — are what decide this test.
		if res.err != nil {
			t.Logf("stream ended with a transport error (still counts as ended): %v", res.err)
		}
		body := res.body.String()
		t.Logf("stream ended after %d total bytes read (a single render pass carrying at least %d changed nodes into a subscriber buffer of 2)", res.body.Len(), burst)
		if !strings.Contains(body, "event: stream.reset") {
			t.Fatalf("stream body never contained an \"event: stream.reset\" frame before the connection ended; body:\n%s", body)
		}
		if !strings.Contains(body, "subscriber_too_slow") {
			t.Fatalf("stream body contained a stream.reset frame but never named reason \"subscriber_too_slow\"; body:\n%s", body)
		}
	case <-time.After(20 * time.Second):
		// The hub logs when it finds a buffer full and queues stream.reset. No log line means the
		// overflow never happened or was not detected; a log line means the reset or close failed,
		// which is a defect in internal/coordinator/api.
		overflowed := strings.Contains(coord.logs.String(), "subscriber buffer overflowed")
		t.Fatalf("stream was not closed by the coordinator within the 20s wait bound; "+
			"a non-draining subscriber with a buffer of 2 receiving a render pass of %d changes must be disconnected per contract section 6.4 "+
			"(coordinator logged a subscriber-buffer overflow: %t — false narrows this to either an overflow that never happened or a "+
			"detection that no longer works; true means detection worked and the reset or the close did not)", burst, overflowed)
	}
}

// waitForNodeCount blocks until GET /api/v1/snapshot reports at least want
// nodes, failing t with the count actually reached once the bound elapses.
//
// waitForNodeCountBound is a SHOWMESH HYPOTHESIS, not a measured value:
// generous enough that ordinary broker and SQLite write latency for a few
// hundred hello messages never trips it, finite so a coordinator that
// silently stops ingesting fails the test instead of hanging it.
func waitForNodeCount(t *testing.T, coord *testCoordinator, want int) {
	t.Helper()
	const waitForNodeCountBound = 60 * time.Second
	deadline := time.Now().Add(waitForNodeCountBound)
	got := 0
	for time.Now().Before(deadline) {
		got = len(coord.snapshot(t).Nodes)
		if got >= want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("coordinator inventory reached only %d of %d nodes within %s", got, want, waitForNodeCountBound)
}
