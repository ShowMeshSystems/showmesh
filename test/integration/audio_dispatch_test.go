//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
)

// Dispatches audio commands through a real coordinator, broker and agent, so the agent really parses them:
// it refuses any audio command without params.revision. A session.stop on an unapplied session is refused
// as "session does not exist" only after that parsing succeeds, so no media or pipeline is needed.

// dispatchAudioSessionCommand POSTs to
// /api/v1/nodes/{nodeId}/audio/sessions/{sessionId}/{op} through the real
// coordinator (never directly at the agent) and requires a 200 — a
// non-200 here means the request itself was refused before ever reaching
// the node, which every assertion in this file needs to rule out first.
func dispatchAudioSessionCommand(t *testing.T, coord *testCoordinator, token, nodeID, sessionID, op string, revision uint64) v1.AudioSessionCommandResult {
	t.Helper()
	body := map[string]any{"revision": revision, "idempotencyKey": "cmd-" + uniqueSuffix()}
	path := "/api/v1/nodes/" + nodeID + "/audio/sessions/" + sessionID + "/" + op
	status, respBody := postRawWithToken(t, coord, path, token, body)
	if status != http.StatusOK {
		t.Fatalf("dispatch %s: status = %d, want 200; body: %s", op, status, respBody)
	}
	var resp v1.AudioSessionCommandResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		t.Fatalf("decode dispatch %s response: %v; body: %s", op, err, respBody)
	}
	return resp.Command
}

// TestAudioSessionDispatchReachesRealAgentCommandHandler asserts that the real agent accepted and executed
// an HTTP-dispatched command, not merely that the coordinator believes it did.
func TestAudioSessionDispatchReachesRealAgentCommandHandler(t *testing.T) {
	requireBroker(t)

	nodeID := "audio-node-" + uniqueSuffix()
	assetDir := t.TempDir()
	startAgent(t, agentConfig{nodeID: nodeID, assetDir: assetDir})

	// Warm-up: a command published before the agent has subscribed is silently dropped, which would
	// time this test out for the wrong reason (see awaitAgentReceivingCommands).
	cli, w := startCmdClient(t, nodeID)
	awaitAgentReceivingCommands(t, cli, w, nodeID)

	dataDir := t.TempDir()
	adminToken := createAdminAndIssueToken(t, dataDir, "admin-1", "a-strong-password-1")
	coord := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: dataDir, clientID: "coord-" + uniqueSuffix(), bearerToken: adminToken,
	})

	sessionID := "night-session-" + uniqueSuffix()
	result := dispatchAudioSessionCommand(t, coord, adminToken, nodeID, sessionID, "stop", 1)

	if result.Outcome == "failed" && strings.Contains(strings.ToLower(result.Reason), "revision") {
		t.Fatalf("dispatch reported the pre-fix defect verbatim: outcome=%q reason=%q — params.revision never reached the agent", result.Outcome, result.Reason)
	}
	if result.Outcome != "refused" {
		t.Fatalf("outcome = %q, want %q (Manager.Stop's own clean refusal for an unknown session — reached only once revision parsing succeeds); reason = %q",
			result.Outcome, "refused", result.Reason)
	}
	if result.Reason != "session does not exist" {
		t.Fatalf("reason = %q, want %q verbatim from internal/agent/audio.Manager.Stop", result.Reason, "session does not exist")
	}
}

// TestAudioSessionDispatchApplyThenStopReachesRealAgentAcrossTwoCommands applies then stops one session:
// apply, which carries its own params, must be accepted, and the following stop must see the session as real.
func TestAudioSessionDispatchApplyThenStopReachesRealAgentAcrossTwoCommands(t *testing.T) {
	requireBroker(t)

	nodeID := "audio-node-" + uniqueSuffix()
	assetDir := t.TempDir()
	startAgent(t, agentConfig{nodeID: nodeID, assetDir: assetDir})

	cli, w := startCmdClient(t, nodeID)
	awaitAgentReceivingCommands(t, cli, w, nodeID)

	dataDir := t.TempDir()
	adminToken := createAdminAndIssueToken(t, dataDir, "admin-1", "a-strong-password-1")
	coord := startCoordinatorWithConfig(t, coordinatorConfig{
		dataDir: dataDir, clientID: "coord-" + uniqueSuffix(), bearerToken: adminToken,
	})

	sessionID := "apply-session-" + uniqueSuffix()

	applyBody := map[string]any{
		"revision":       1,
		"idempotencyKey": "cmd-apply-" + uniqueSuffix(),
		"params":         map[string]any{"sourceRole": "show"},
	}
	status, respBody := postRawWithToken(t, coord, "/api/v1/nodes/"+nodeID+"/audio/sessions/"+sessionID+"/apply", adminToken, applyBody)
	if status != http.StatusOK {
		t.Fatalf("apply: status = %d, want 200; body: %s", status, respBody)
	}
	var applyResp v1.AudioSessionCommandResponse
	if err := json.Unmarshal(respBody, &applyResp); err != nil {
		t.Fatalf("decode apply response: %v; body: %s", err, respBody)
	}
	if applyResp.Command.Outcome == "failed" && strings.Contains(strings.ToLower(applyResp.Command.Reason), "revision") {
		t.Fatalf("apply reported the pre-fix defect verbatim: outcome=%q reason=%q", applyResp.Command.Outcome, applyResp.Command.Reason)
	}
	// This agent's real playback engine (internal/agent/audio.
	// SwitchableEngine behind the real gstengine backend, Track C phase
	// 1b) has never received an audio.node.configure binding, so its own
	// Available() reports false and Manager's gateAvailability rewrites
	// apply's structural success (Position) to Unconfirmable with THAT
	// reason — still proof revision parsing succeeded, since a
	// params.revision failure would have reported Outcome "failed" with a
	// DIFFERENT reason instead.
	if applyResp.Command.Outcome != "unconfirmable" {
		t.Fatalf("apply outcome = %q, want %q (no audio.node binding has ever been delivered to this node); reason = %q",
			applyResp.Command.Outcome, "unconfirmable", applyResp.Command.Reason)
	}
	if applyResp.Command.Reason != audio.SwitchableEngineNoBindingReason {
		t.Fatalf("apply reason = %q, want the real engine's own no-binding reason", applyResp.Command.Reason)
	}

	stopResult := dispatchAudioSessionCommand(t, coord, adminToken, nodeID, sessionID, "stop", 2)
	if stopResult.Outcome == "failed" && strings.Contains(strings.ToLower(stopResult.Reason), "revision") {
		t.Fatalf("stop reported the pre-fix defect verbatim: outcome=%q reason=%q", stopResult.Outcome, stopResult.Reason)
	}
	if stopResult.Reason == "session does not exist" {
		t.Fatalf("stop reason = %q, but this session was just created by the apply above — the agent's session state did not persist across two real dispatches", stopResult.Reason)
	}
}
