package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"time"
)

// This file is "showmeshctl audio ltc-test status|start|stop" over
// /api/v1/nodes/{nodeId}/audio/ltc-test: send test timecode from a node.

// minAudioLTCTestStartClientTimeout covers a start and the stop that follows
// it when tests closed meanwhile, at 15 seconds each, plus a margin.
const minAudioLTCTestStartClientTimeout = 45 * time.Second

type audioLTCTestResponse struct {
	ServerTime       time.Time `json:"serverTime"`
	NodeID           string    `json:"nodeId"`
	Allowed          bool      `json:"allowed"`
	NotAllowedReason string    `json:"notAllowedReason"`
	TimeLimitSeconds int       `json:"timeLimitSeconds"`
	TestRunning      *bool     `json:"testRunning"`
}

type audioLTCTestStartRequest struct {
	StartTimecode string `json:"startTimecode,omitempty"`
	FrameRate     string `json:"frameRate,omitempty"`
}

type audioLTCTestCommandResponse struct {
	ServerTime time.Time                 `json:"serverTime"`
	Command    audioLTCTestCommandResult `json:"command"`
}

type audioLTCTestCommandResult struct {
	CommandID           string     `json:"commandId"`
	Action              string     `json:"action"`
	NodeID              string     `json:"nodeId"`
	Outcome             string     `json:"outcome"`
	Reason              string     `json:"reason"`
	StartTimecode       string     `json:"startTimecode,omitempty"`
	FrameRate           string     `json:"frameRate,omitempty"`
	TimeLimitSeconds    int        `json:"timeLimitSeconds,omitempty"`
	DispatchedAt        time.Time  `json:"dispatchedAt"`
	ResolvedAt          *time.Time `json:"resolvedAt"`
	AttributionDegraded bool       `json:"attributionDegraded"`
}

func cmdAudioLTCTest(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printAudioLTCTestUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printAudioLTCTestUsage(stdout)
		return exitOK
	case "status", "start", "stop":
		return cmdAudioLTCTestCommand(rest, stdout, stderr, clock, sub)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl audio ltc-test: unknown subcommand %q\n\n", sub)
		printAudioLTCTestUsage(stderr)
		return exitUsage
	}
}

func printAudioLTCTestUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl audio ltc-test <subcommand> [flags] <node-id>

Send test timecode from the node that carries it, to check the equipment that
receives it without running a show (requires audio:command). Start is refused
in show mode, while a night session is open, during a weather delay, and while
a show is sending timecode. A test ends by itself after a time limit, and at
once when a show starts, a night opens or show mode turns on.

Subcommands:
  status <node-id>   whether a test is running, whether one is allowed now,
                     and how long one lasts
  start <node-id>    start test timecode, replacing a test already running
                       --start-time HH:MM:SS:FF   the first timecode sent
                       --frame-rate <rate>        24, 25, 29.97 or 30
                     both default to the audio settings
  stop <node-id>     stop the test; a show's own timecode is never stopped
`)
}

func cmdAudioLTCTestCommand(args []string, stdout, stderr io.Writer, clock func() time.Time, op string) int {
	label := "audio ltc-test " + op
	fs, g := newFlagSet("showmeshctl "+label, stderr)
	var req audioLTCTestStartRequest
	if op == "start" {
		fs.StringVar(&req.StartTimecode, "start-time", "", "the first timecode sent, as HH:MM:SS:FF; unset uses the audio settings")
		fs.StringVar(&req.FrameRate, "frame-rate", "", "24, 25, 29.97 or 30; unset uses the audio settings")
	}
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stderr, "usage: showmeshctl %s [flags] <node-id>\n", label)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, label, err)
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return exitUsage
	}

	timeout := g.timeout
	switch op {
	case "start":
		timeout = max(timeout, minAudioLTCTestStartClientTimeout)
	case "stop":
		timeout = max(timeout, minAudioSessionCommandClientTimeout)
	}
	if timeout != g.timeout {
		_, _ = fmt.Fprintf(stderr, "showmeshctl %s: --timeout %s is too short for this command. Using %s instead.\n", label, g.timeout, timeout)
	}
	c, err := newClientWithTimeout(g, timeout)
	if err != nil {
		return reportError(stderr, label, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	path := "/api/v1/nodes/" + url.PathEscape(fs.Arg(0)) + "/audio/ltc-test"
	if op == "status" {
		return showAudioLTCTest(ctx, c, g, path, stdout, stderr, clock)
	}
	var body any = struct{}{}
	if op == "start" {
		body = req
	}
	var resp audioLTCTestCommandResponse
	if err := c.postJSON(ctx, path+"/"+op, body, &resp); err != nil {
		return reportError(stderr, label, err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())
	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, label, err)
		}
		return exitCodeForAudioLTCTest(op, resp.Command)
	}
	return reportAudioLTCTestResult(stdout, op, resp.Command)
}

func showAudioLTCTest(ctx context.Context, c *client, g *globalFlags, path string, stdout, stderr io.Writer, clock func() time.Time) int {
	const label = "audio ltc-test status"
	var resp audioLTCTestResponse
	raw, err := c.getJSONKeepingRaw(ctx, path, nil, &resp)
	if err != nil {
		return reportError(stderr, label, err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())
	if g.output == outputJSON {
		if err := printJSONBody(stdout, raw); err != nil {
			return reportError(stderr, label, err)
		}
		return exitOK
	}
	switch {
	case resp.TestRunning == nil:
		_, _ = fmt.Fprintf(stdout, "%s has not reported whether a timecode test is running.\n", resp.NodeID)
	case *resp.TestRunning:
		_, _ = fmt.Fprintf(stdout, "A timecode test is running on %s.\n", resp.NodeID)
	default:
		_, _ = fmt.Fprintf(stdout, "No timecode test is running on %s.\n", resp.NodeID)
	}
	if resp.Allowed {
		_, _ = fmt.Fprintf(stdout, "A timecode test is allowed on %s now.\n", resp.NodeID)
	} else {
		_, _ = fmt.Fprintf(stdout, "A timecode test is not allowed on %s now: %s\n", resp.NodeID, resp.NotAllowedReason)
	}
	_, _ = fmt.Fprintf(stdout, "A test ends by itself after %s.\n", time.Duration(resp.TimeLimitSeconds)*time.Second)
	return exitOK
}

func reportAudioLTCTestResult(stdout io.Writer, op string, result audioLTCTestCommandResult) int {
	code := exitCodeForAudioLTCTest(op, result)
	switch {
	case code == exitAPIError:
		_, _ = fmt.Fprintf(stdout, "The coordinator reported the outcome %q, which this program does not know. "+
			"Do not take it as success (command %s).\n", result.Outcome, result.CommandID)
	case code != exitOK:
		_, _ = fmt.Fprintf(stdout, "%s: %s on %s: %s (command %s)\n", result.Outcome, result.Action, result.NodeID, result.Reason, result.CommandID)
	case op == "start":
		_, _ = fmt.Fprintf(stdout, "started: %s sends timecode from %s at frame rate %s (command %s)\n",
			result.NodeID, result.StartTimecode, result.FrameRate, result.CommandID)
		_, _ = fmt.Fprintf(stdout, "The test ends by itself after %s.\n", time.Duration(result.TimeLimitSeconds)*time.Second)
	default:
		_, _ = fmt.Fprintf(stdout, "stopped: no timecode test is running on %s (command %s)\n", result.NodeID, result.CommandID)
	}
	return code
}

// exitCodeForAudioLTCTest is success only for the one outcome op asks for.
func exitCodeForAudioLTCTest(op string, result audioLTCTestCommandResult) int {
	want := map[string]string{"start": "started", "stop": "stopped"}[op]
	switch result.Outcome {
	case want:
		return exitOK
	case "refused", "failed", "unconfirmable", "":
		return exitCommandUnconfirmed
	default:
		return exitAPIError
	}
}
