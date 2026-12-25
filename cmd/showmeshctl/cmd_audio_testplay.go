package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"
)

// This file is "showmeshctl audio test list|play|pause|resume|stop" over
// /api/v1/nodes/{nodeId}/audio/test: play one held audio file on a node.

// minAudioTestStartClientTimeout covers the most commands the coordinator
// waits for in one play, at 15 seconds each, plus a margin.
const minAudioTestStartClientTimeout = 80 * time.Second

type audioTestFile struct {
	ContentHash string `json:"contentHash"`
	Name        string `json:"name"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"sizeBytes"`
}

type audioTestResponse struct {
	ServerTime       time.Time       `json:"serverTime"`
	NodeID           string          `json:"nodeId"`
	SessionID        string          `json:"sessionId"`
	Allowed          bool            `json:"allowed"`
	NotAllowedReason string          `json:"notAllowedReason"`
	FilesReportedAt  *time.Time      `json:"filesReportedAt"`
	FilesReason      string          `json:"filesReason"`
	Files            []audioTestFile `json:"files"`

	// Absent unless a stop is unconfirmed.
	StopUnconfirmed       bool       `json:"stopUnconfirmed"`
	StopUnconfirmedSince  *time.Time `json:"stopUnconfirmedSince"`
	StopUnconfirmedReason string     `json:"stopUnconfirmedReason"`
}

type audioTestPlayRequest struct {
	ContentHash string `json:"contentHash"`
}

func cmdAudioTest(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printAudioTestUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printAudioTestUsage(stdout)
		return exitOK
	case "list":
		return cmdAudioTestList(rest, stdout, stderr, clock)
	case "play":
		return cmdAudioTestCommand(rest, stdout, stderr, clock, "play", minAudioTestStartClientTimeout)
	case "pause":
		return cmdAudioTestCommand(rest, stdout, stderr, clock, "pause", minAudioSessionCommandClientTimeout)
	case "resume":
		return cmdAudioTestCommand(rest, stdout, stderr, clock, "resume", minAudioTestStartClientTimeout)
	case "stop":
		return cmdAudioTestCommand(rest, stdout, stderr, clock, "stop", minAudioSessionCommandClientTimeout)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl audio test: unknown subcommand %q\n\n", sub)
		printAudioTestUsage(stderr)
		return exitUsage
	}
}

func printAudioTestUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl audio test <subcommand> [flags] <node-id> [<file>]

Play one audio file a node already holds, to check its sound (requires
audio:command). Each node runs one test at a time, and playing another file
replaces it. Play and resume are refused in show mode, while a night session
is open, and while other audio is active on the node. A running test stops
when a night opens or show mode turns on.

Subcommands:
  list <node-id>          the audio files the node holds, whether a test is
                          allowed now, and whether an earlier test may still
                          be playing
  play <node-id> <file>   play a file from its beginning; <file> is a name or
                          content hash from "showmeshctl audio test list"
  pause <node-id>         pause the test
  resume <node-id>        continue a paused test
  stop <node-id>          stop the test
`)
}

func audioTestPath(nodeID string) string {
	return "/api/v1/nodes/" + url.PathEscape(nodeID) + "/audio/test"
}

func cmdAudioTestList(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	const label = "audio test list"
	fs, g := newFlagSet("showmeshctl "+label, stderr)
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
	c, err := newClientWithTimeout(g, g.timeout)
	if err != nil {
		return reportError(stderr, label, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp audioTestResponse
	raw, err := c.getJSONKeepingRaw(ctx, audioTestPath(fs.Arg(0)), nil, &resp)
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
	if resp.Allowed {
		_, _ = fmt.Fprintf(stdout, "A test is allowed on %s now.\n", resp.NodeID)
	} else {
		_, _ = fmt.Fprintf(stdout, "A test is not allowed on %s now: %s\n", resp.NodeID, resp.NotAllowedReason)
	}
	if resp.StopUnconfirmed {
		_, _ = fmt.Fprintln(stdout, resp.StopUnconfirmedReason)
		if resp.StopUnconfirmedSince != nil {
			_, _ = fmt.Fprintf(stdout, "The stop was sent at %s.\n", resp.StopUnconfirmedSince.Format(time.RFC3339))
		}
	}
	if resp.FilesReason != "" {
		_, _ = fmt.Fprintln(stdout, resp.FilesReason)
	}
	if len(resp.Files) == 0 {
		if resp.FilesReason == "" {
			_, _ = fmt.Fprintf(stdout, "%s holds no audio files.\n", resp.NodeID)
		}
		return exitOK
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tFILE ON NODE\tBYTES\tCONTENT HASH")
	for _, f := range resp.Files {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", f.Name, f.Filename, f.SizeBytes, f.ContentHash)
	}
	_ = tw.Flush()
	return exitOK
}

// resolveAudioTestFile turns a name or hash into the hash to send. A hash the
// list does not have is sent as it is, so the coordinator answers for it.
func resolveAudioTestFile(resp audioTestResponse, file string) (string, error) {
	var matches []string
	for _, f := range resp.Files {
		if f.ContentHash == file {
			return file, nil
		}
		if f.Name == file || f.Filename == file {
			matches = append(matches, f.ContentHash)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		return "", newCLIError(exitUsage, "%s holds more than one file named %s. Pass one of these content hashes instead: %s.",
			resp.NodeID, file, strings.Join(matches, ", "))
	case strings.HasPrefix(file, "sha256:"):
		return file, nil
	}
	return "", newCLIError(exitNotFound, "%s holds no audio file named %s. Run \"showmeshctl audio test list %s\" to see its files.",
		resp.NodeID, file, resp.NodeID)
}

func cmdAudioTestCommand(args []string, stdout, stderr io.Writer, clock func() time.Time, op string, minTimeout time.Duration) int {
	label := "audio test " + op
	operands, wantArgs := "<node-id>", 1
	if op == "play" {
		operands, wantArgs = "<node-id> <file>", 2
	}
	fs, g := newFlagSet("showmeshctl "+label, stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stderr, "usage: showmeshctl %s [flags] %s\n", label, operands)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, label, err)
	}
	if fs.NArg() != wantArgs {
		fs.Usage()
		return exitUsage
	}
	nodeID := fs.Arg(0)

	timeout := max(g.timeout, minTimeout)
	if timeout != g.timeout {
		_, _ = fmt.Fprintf(stderr, "showmeshctl %s: --timeout %s is too short for this command. Using %s instead.\n", label, g.timeout, timeout)
	}
	c, err := newClientWithTimeout(g, timeout)
	if err != nil {
		return reportError(stderr, label, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var body any = struct{}{}
	if op == "play" {
		var list audioTestResponse
		if err := c.getJSON(ctx, audioTestPath(nodeID), nil, &list); err != nil {
			return reportError(stderr, label, err)
		}
		hash, err := resolveAudioTestFile(list, fs.Arg(1))
		if err != nil {
			return reportError(stderr, label, err)
		}
		body = audioTestPlayRequest{ContentHash: hash}
	}
	var resp audioSessionCommandResponse
	if err := c.postJSON(ctx, audioTestPath(nodeID)+"/"+op, body, &resp); err != nil {
		return reportError(stderr, label, err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())
	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, label, err)
		}
		return exitCodeForAudioSessionCommandResult(resp.Command)
	}
	return reportAudioSessionCommandResult(stdout, label, resp.Command)
}
