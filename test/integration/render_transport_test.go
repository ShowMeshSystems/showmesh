//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
)

// The transport probe end to end with a real agent, broker, coordinator and showmeshctl, on a machine with no
// NDI runtime. The coordinator has no dispatcher for render.transport.probe, so the test publishes it
// to the agent's cmd topic itself.
func TestRenderTransportProbeReachesObservationsAndCLI(t *testing.T) {
	dataDir := t.TempDir()
	coord := startCoordinator(t, dataDir, "coord-"+uniqueSuffix())

	const nodeID = "render-transport-01"
	agent := startAgent(t, agentConfig{nodeID: nodeID, label: "Render transport node"})
	defer agent.sigkill(t)

	cli, w := startCmdClient(t, nodeID)
	defer func() { _ = cli.Disconnect(&paho.Disconnect{ReasonCode: 0}) }()

	awaitAgentReceivingCommands(t, cli, w, nodeID)

	// render.transport.probe refuses a surface this node has never applied, so that a mistyped
	// or stale id cannot create a phantom surface. "garage" is applied first.
	applyCmd := echoCmd(nodeID, "cmd-transport-apply-1", "idem-transport-apply-1", "")
	applyCmd.Action = "render.surface.apply"
	// A real dispatch always sends complete surface geometry, with or without a sequence, and
	// buildFSEQAssignment refuses a bare or partial-geometry apply.
	applyCmd.Params = map[string]any{
		"surfaceId":    "garage",
		"channelRange": map[string]any{"startChannel": 1, "channelCount": 12},
		"geometry":     map[string]any{"width": 2, "height": 2, "pixelFormat": "rgb"},
		"frameRate":    40,
	}
	dispatchCmd(t, cli, nodeID, applyCmd)
	applyResult := waitForResult(t, w, applyCmd.CommandID, 15*time.Second)
	if applyResult.Outcome != "confirmed" {
		t.Fatalf("setup render.surface.apply outcome = %q, want confirmed; reason=%q (agent logs:\n%s)",
			applyResult.Outcome, applyResult.Reason, agent.logs.String())
	}

	probeCmd := echoCmd(nodeID, "cmd-transport-probe-1", "idem-transport-probe-1", "")
	probeCmd.Action = "render.transport.probe"
	probeCmd.Params = map[string]any{"surfaceId": "garage"}
	dispatchCmd(t, cli, nodeID, probeCmd)

	// Confirmed is expected to be FALSE: this machine has no NDI runtime,
	// so a real state-transition probe genuinely fails. A result of
	// "confirmed" here would mean the probe stopped being real.
	result := waitForResult(t, w, probeCmd.CommandID, 15*time.Second)
	if result.Outcome != "unconfirmed" {
		t.Fatalf("render.transport.probe outcome = %q, want unconfirmed (this machine has no NDI runtime); reason=%q (agent logs:\n%s)",
			result.Outcome, result.Reason, agent.logs.String())
	}

	// --- GET /api/v1/observations carries the real probe evidence ---
	waitFor(t, 15*time.Second, 250*time.Millisecond, func() bool {
		status, body := coord.getRaw(t, "/api/v1/observations?resourceKind=surface&resourceId=garage")
		return status == 200 && containsAll(string(body), `"surface.transport.available"`, `"value":false`)
	}, "GET /api/v1/observations to report surface.transport.available = false for garage")

	status, obsBody := coord.getRaw(t, "/api/v1/observations?resourceKind=surface&resourceId=garage")
	if status != 200 {
		t.Fatalf("GET /api/v1/observations: status = %d, body: %s", status, obsBody)
	}
	if !containsAll(string(obsBody), `"surface.transport.reason"`) {
		t.Errorf("GET /api/v1/observations body missing surface.transport.reason: %s", obsBody)
	}

	// --- the real showmeshctl binary reads the same evidence and exits 22 ---
	exitCode, stdout, stderr := runShowmeshctl(t, 15*time.Second,
		"render", "transport", "--server", "http://"+coord.httpAddr, "garage")
	if exitCode != 22 {
		t.Fatalf("showmeshctl render transport exit code = %d, want 22 (exitRenderUnavailable); stdout=%q stderr=%q", exitCode, stdout, stderr)
	}
	if !strings.Contains(stdout, "UNAVAILABLE") {
		t.Errorf("showmeshctl render transport stdout = %q, want it to say UNAVAILABLE", stdout)
	}
}
