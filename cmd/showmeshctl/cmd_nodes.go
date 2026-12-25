package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"time"
)

func cmdNodes(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl nodes", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl nodes [flags]")
		_, _ = fmt.Fprintln(stderr, "\nList the node inventory (GET /api/v1/nodes).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "nodes", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "nodes", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp nodesResponse
	raw, err := c.getJSONKeepingRaw(ctx, "/api/v1/nodes", nil, &resp)
	if err != nil {
		return reportError(stderr, "nodes", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSONBody(stdout, raw); err != nil {
			return reportError(stderr, "nodes", err)
		}
		return exitOK
	}
	printNodesTable(stdout, resp)
	return exitOK
}

func cmdNode(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) > 0 {
		switch args[0] {
		case "enroll":
			return cmdNodeEnroll(args[1:], stdout, stderr, clock)
		case "enrollments":
			return cmdNodeEnrollments(args[1:], stdout, stderr, clock)
		}
	}
	fs, g := newFlagSet("showmeshctl node", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl node [flags] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nShow one node in detail (GET /api/v1/nodes/{nodeId}).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "node", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	nodeID := rest[0]

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "node", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	body, err := c.getRaw(ctx, "/api/v1/nodes/"+url.PathEscape(nodeID), nil)
	if err != nil {
		return reportError(stderr, "node", err)
	}

	n, serverTime, err := decodeSingleNode(body)
	if err != nil {
		return reportError(stderr, "node", err)
	}
	printClockSkew(stderr, serverTime, clock())

	// --output json prints the coordinator's body as sent, wrapped as
	// {"serverTime":..., "node":{...}}, so scripts read .node.id.
	if g.output == outputJSON {
		if err := printJSONBody(stdout, body); err != nil {
			return reportError(stderr, "node", err)
		}
		return exitOK
	}
	printNodeDetail(stdout, n, serverTime)
	return exitOK
}

// decodeSingleNode decodes only the wrapped {"serverTime", "node"} shape. Tolerating a
// bare node object would hide a server contract violation.
func decodeSingleNode(body []byte) (n node, serverTime time.Time, err error) {
	var wrapped nodeResponse
	if jsonErr := json.Unmarshal(body, &wrapped); jsonErr != nil {
		return node{}, time.Time{}, newCLIError(exitAPIError,
			"decoding node response as {\"serverTime\":..., \"node\":...}: %v", jsonErr)
	}
	if wrapped.ServerTime.IsZero() {
		return node{}, time.Time{}, newCLIError(exitAPIError,
			missingServerTimeMessage)
	}
	if wrapped.Node.NodeID == "" {
		return node{}, time.Time{}, newCLIError(exitAPIError,
			"node response's \"node\" object is missing nodeId")
	}
	return wrapped.Node, wrapped.ServerTime, nil
}
