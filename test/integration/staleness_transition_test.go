//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

// A node that simply stops sending must still get its offline transition into event history, so reads of the
// node list record transitions. Two properties: the SSE hub's render tick records it with no API client at all,
// and concurrent readers of one transition record exactly one event.

// TestStalenessDrivenTransitionRecordedByHubTickAloneNoAPICallEver is
// property 1, the load-bearing one.
//
// It brings a real agent online the ordinary, message-driven way (which
// is itself the one node-related API read this test needs, to establish
// the "was online" baseline in inventory.Manager's own per-process
// lastLiveness map — see that field's doc comment: the FIRST liveness
// observation for a node never itself produces an event, so there must be
// a prior baseline for a later change to be detected against). It then
// freezes the agent process with SIGSTOP rather than killing it: the TCP
// connection to the broker stays fully open (no FIN, no RST), so the
// broker has nothing to fire a Last Will over, and no further message of
// any kind ever arrives for this node again. From that point until the
// final check, this test issues no request to any endpoint that touches
// api.Dependencies.Nodes (no GET /api/v1/nodes, no GET
// /api/v1/nodes/{id}, no GET /api/v1/observations with a node-inclusive
// filter) — only GET /api/v1/events, which internal/coordinator/api's
// handleEvents never routes through Nodes.Snapshot at all. So the ONLY
// thing in the entire window that can have caused the coordinator to
// notice this node go stale is the SSE hub's own background render tick
// (api's default 5s StreamTickInterval, which calls Nodes.Snapshot on
// every tick regardless of subscriber count — see stream.go's render).
func TestStalenessDrivenTransitionRecordedByHubTickAloneNoAPICallEver(t *testing.T) {
	requireBroker(t)
	coord := startCoordinator(t, t.TempDir(), "coord-"+uniqueSuffix())

	nodeID := "freeze-" + uniqueSuffix()
	agent := startAgent(t, agentConfig{nodeID: nodeID})
	waitOnline(t, coord, nodeID) // establishes the "was online" baseline via real messages

	agent.sigstop(t)
	defer agent.sigcont(t) // resume it so ordinary cleanup can terminate it cleanly

	// testStalenessWindow (compressed under this suite; see
	// harness_test.go) must elapse, and then at least one hub render tick
	// (fixed at 5s in production, not overridable) must land after that —
	// sized with real margin so this is not a race against the tick's own
	// timer phase.
	time.Sleep(testStalenessWindow + 8*time.Second)

	status, body := coord.getRaw(t, "/api/v1/events") // does not touch Nodes.Snapshot
	if status != http.StatusOK {
		t.Fatalf("GET /api/v1/events: status %d, body: %s", status, body)
	}

	events := controlPlaneEventsFor(t, body, nodeID)
	// waitOnline already recorded one control_plane event (the online baseline), so "at least one"
	// proves nothing. A second event with a liveness other than "online" is required.
	if len(events) < 2 {
		t.Fatalf("only %d control_plane event(s) recorded for node %s (want 2: the online baseline plus a later staleness-driven change) — "+
			"the SSE hub's own render tick must be sufficient on its own to detect and record the second transition, and this test called no "+
			"endpoint besides GET /api/v1/events (which never touches Nodes.Snapshot) after freezing the agent; body: %s", len(events), nodeID, body)
	}
	last := events[len(events)-1]
	if last.Details["to"] == "online" {
		t.Fatalf("the only events recorded for node %s still end on \"online\" (%+v) — no staleness-driven transition away from online was ever recorded; body: %s", nodeID, events, body)
	}
}

// rawControlPlaneEvent is one element of GET /api/v1/events, decoded only
// as far as this file's tests need: which resource, what category, and
// the from/to pair inventory.go's observeLiveness stamps into Details.
type rawControlPlaneEvent struct {
	Resource struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	} `json:"resource"`
	Category string            `json:"category"`
	Details  map[string]string `json:"details"`
}

// controlPlaneEventsFor decodes body (a raw GET /api/v1/events response)
// and returns every "control_plane" category event for nodeID, in the
// order the response carries them (ascending by seq — see
// TestAPIEventsOrderedAscendingBySeq in ordering_test.go).
func controlPlaneEventsFor(t *testing.T, body []byte, nodeID string) []rawControlPlaneEvent {
	t.Helper()
	var resp struct {
		Events []rawControlPlaneEvent `json:"events"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode /api/v1/events: %v; body: %s", err, body)
	}
	var out []rawControlPlaneEvent
	for _, e := range resp.Events {
		if e.Resource.Kind == "node" && e.Resource.ID == nodeID && e.Category == "control_plane" {
			out = append(out, e)
		}
	}
	return out
}

// TestConcurrentReadersDoNotDoubleRecordATransition freezes the agent with SIGSTOP and fires concurrent
// GET /api/v1/nodes requests as staleness tips over, racing inventory.Manager's lastLiveness bookkeeping
// to prove that one transition records exactly one event.
func TestConcurrentReadersDoNotDoubleRecordATransition(t *testing.T) {
	requireBroker(t)
	coord := startCoordinator(t, t.TempDir(), "coord-"+uniqueSuffix())

	nodeID := "race-" + uniqueSuffix()
	agent := startAgent(t, agentConfig{nodeID: nodeID})
	waitOnline(t, coord, nodeID)

	agent.sigstop(t)
	defer agent.sigcont(t)

	// Wait until staleness has just set in, then hammer /api/v1/nodes with
	// many concurrent readers at once — every one of them is a genuine
	// Nodes.Snapshot call via livenessObservingNodeLister, all racing to
	// be the one that records the transition.
	time.Sleep(testStalenessWindow + 3*time.Second)

	const concurrentReaders = 25
	var wg sync.WaitGroup
	wg.Add(concurrentReaders)
	for i := 0; i < concurrentReaders; i++ {
		go func() {
			defer wg.Done()
			coord.getRaw(t, "/api/v1/nodes")
		}()
	}
	wg.Wait()

	// Give the store a brief moment to settle (AppendEvent calls triggered
	// by the burst above are not necessarily synchronously visible the
	// instant getRaw's own HTTP response returned), then read events once.
	time.Sleep(500 * time.Millisecond)

	status, body := coord.getRaw(t, "/api/v1/events")
	if status != http.StatusOK {
		t.Fatalf("GET /api/v1/events: status %d, body: %s", status, body)
	}

	// Exactly 2: the online baseline plus the staleness transition. More means readers double-recorded;
	// only 1 means the transition was never recorded.
	events := controlPlaneEventsFor(t, body, nodeID)
	if len(events) != 2 {
		t.Fatalf("control_plane events recorded for node %s = %d, want exactly 2 (the online baseline, then exactly one staleness-driven change, "+
			"even though %d readers raced to observe it concurrently); body: %s", nodeID, len(events), concurrentReaders, body)
	}
	if events[0].Details["to"] != "online" {
		t.Errorf("first recorded event for %s has to=%q, want \"online\" (the baseline established by waitOnline); events: %+v", nodeID, events[0].Details["to"], events)
	}
	if events[1].Details["to"] == "online" {
		t.Errorf("second recorded event for %s still has to=\"online\"; want the staleness-driven change away from it; events: %+v", nodeID, events)
	}
}
