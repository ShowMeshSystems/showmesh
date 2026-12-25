package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"time"
)

// This file implements BUILD-PLAN Step 7 seam B's three showmeshctl
// subcommands: `discover` (POST /api/v1/discovery/runs), `declare` (POST
// /api/v1/nodes/{nodeId}/declaration), and `undeclare` (DELETE
// /api/v1/nodes/{nodeId}/declaration). These are the first WRITE
// subcommands this program has ever had — doc.go's own claim ("there is no
// write or command subcommand, matching the API it talks to") is now
// narrower than it once was; see this task's report.
//
// Every write below is a real HTTP POST/DELETE, gated by config:write on
// the coordinator side (ADR-024 decision 4) exactly like any other client:
// this program holds no special privilege, and a --token minted for a
// principal without config:write gets the identical 403 a curl call would.

func cmdDiscover(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl discover", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl discover [flags]")
		_, _ = fmt.Fprintln(stderr, "\nRun a discovery pass (POST /api/v1/discovery/runs) and print what it found.")
		_, _ = fmt.Fprintln(stderr, "\nRequires config:write. A discovery run reads what this")
		_, _ = fmt.Fprintln(stderr, "coordinator already observes — agent hellos already in inventory, and")
		_, _ = fmt.Fprintln(stderr, "configured FPP instances — and proposes what is not currently declared. It")
		_, _ = fmt.Fprintln(stderr, "performs NO active probing (no mDNS, no subnet sweep, no MultiSync discover")
		_, _ = fmt.Fprintln(stderr, "ping) and cannot find equipment that has never talked to ShowMesh. It never")
		_, _ = fmt.Fprintln(stderr, "creates, modifies, or deletes a declaration by itself, use")
		_, _ = fmt.Fprintln(stderr, "`showmeshctl declare` to promote a proposal.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "discover", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "discover", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp discoveryRunResponse
	if err := c.postJSON(ctx, "/api/v1/discovery/runs", nil, &resp); err != nil {
		return reportError(stderr, "discover", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "discover", err)
		}
		return exitOK
	}
	printDiscoveryRunResult(stdout, resp)
	return exitOK
}

func cmdDeclare(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl declare", stderr)
	var label, notes string
	fs.StringVar(&label, "label", "", "label to set on the declaration")
	fs.StringVar(&notes, "notes", "", "notes to set on the declaration")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl declare [flags] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nPromote a node to declared, or update its label/notes")
		_, _ = fmt.Fprintln(stderr, "(POST /api/v1/nodes/{nodeId}/declaration). Requires config:write.")
		_, _ = fmt.Fprintln(stderr, "Idempotent: declaring an already-declared node with NEITHER")
		_, _ = fmt.Fprintln(stderr, "flag set leaves its label/notes exactly as they already were — only a flag")
		_, _ = fmt.Fprintln(stderr, "you actually pass changes anything, including setting one to empty with")
		_, _ = fmt.Fprintln(stderr, "-label='' — and never disturbs who first declared it or when.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "declare", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	nodeID := rest[0]

	// DEFECT 6: only a flag the operator ACTUALLY passed on this
	// invocation becomes part of the request body. fs.Visit calls back
	// only for flags set explicitly (the standard library's own
	// documented distinction from fs.VisitAll, which would visit every
	// flag regardless), so a bare `showmeshctl declare roof-01` after an
	// earlier `showmeshctl declare -label "Roof controller" roof-01` sends
	// `{}` — leaving the previously set label untouched — rather than the
	// `{"label":"","notes":""}` that used to erase it unconditionally.
	var body declareNodeRequest
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "label":
			body.Label = &label
		case "notes":
			body.Notes = &notes
		}
	})

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "declare", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp nodeDeclarationResponse
	if err := c.postJSON(ctx, "/api/v1/nodes/"+url.PathEscape(nodeID)+"/declaration", body, &resp); err != nil {
		return reportError(stderr, "declare", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "declare", err)
		}
		return exitOK
	}
	printNodeDeclarationResult(stdout, resp)
	return exitOK
}

// cmdUndeclare lists what deleting a node changes and, with --confirm,
// deletes it.
func cmdUndeclare(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl undeclare", stderr)
	var confirm bool
	fs.BoolVar(&confirm, "confirm", false, "delete the node; without it the list is printed and nothing changes")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl undeclare [--confirm] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nDelete a node with its audio settings, clock settings and surfaces, and take")
		_, _ = fmt.Fprintln(stderr, "it out of everything that names it (DELETE /api/v1/nodes/{nodeId}/declaration).")
		_, _ = fmt.Fprintln(stderr, "Without --confirm this prints what would change and changes nothing. With")
		_, _ = fmt.Fprintln(stderr, "--confirm it prints the same list, then deletes. Refused while a night is")
		_, _ = fmt.Fprintln(stderr, "open, a weather delay is active, FPP is playing, or audio is active or a")
		_, _ = fmt.Fprintln(stderr, "surface is showing content on the node. Requires config:write.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "undeclare", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	nodeID := rest[0]

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "undeclare", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var preview nodeDeletePreviewResponse
	if err := c.getJSON(ctx, "/api/v1/nodes/"+url.PathEscape(nodeID)+"/declaration/delete-preview", nil, &preview); err != nil {
		return reportError(stderr, "undeclare", err)
	}
	printClockSkew(stderr, preview.ServerTime, clock())
	if err := printNodeDeletePreview(stdout, g.output, preview, confirm); err != nil {
		return reportError(stderr, "undeclare", err)
	}
	if !confirm {
		return exitOK
	}

	body := deleteNodeDeclarationRequest{Confirm: true, PreviewFingerprint: preview.Fingerprint}
	if err := c.deleteJSON(ctx, "/api/v1/nodes/"+url.PathEscape(nodeID)+"/declaration", body, nil); err != nil {
		return reportError(stderr, "undeclare", err)
	}
	if g.output != outputJSON {
		_, _ = fmt.Fprintf(stdout, "\nNode %s deleted.\n", nodeID)
	}
	return exitOK
}
