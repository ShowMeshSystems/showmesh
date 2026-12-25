package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"time"
)

// cmdFPPRemove implements "showmeshctl fpp remove --confirm <instance-id>":
// DELETE /api/v1/config/fpp.endpoints/{id}, behind config:write.
func cmdFPPRemove(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	const name = "fpp remove"
	fs, g := newFlagSet("showmeshctl "+name, stderr)
	var confirm bool
	fs.BoolVar(&confirm, "confirm", false, "required: confirms deleting this FPP connection")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl fpp remove --confirm <instance-id>")
		_, _ = fmt.Fprintln(stderr, "\nDelete one saved FPP connection (requires config:write, admin only).")
		_, _ = fmt.Fprintln(stderr, "Refused while a show, action, night session, weather delay power group")
		_, _ = fmt.Fprintln(stderr, "or event feed host still uses it, and while a weather delay is active.")
		_, _ = fmt.Fprintln(stderr, "Every other FPP is left unchanged, and no restart is needed.")
		fs.PrintDefaults()
	}
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, name, err)
	}
	if len(pos) != 1 {
		fs.Usage()
		return exitUsage
	}
	id := pos[0]
	if !confirm {
		_, _ = fmt.Fprintf(stderr, "showmeshctl fpp remove: %s was not removed. Run it again with --confirm to delete the connection.\n", id)
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, name, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp fppEndpointsConfigResponse
	if err := c.deleteJSON(ctx, "/api/v1/config/fpp.endpoints/"+url.PathEscape(id), configObjectDeleteRequest{Confirm: true}, &resp); err != nil {
		return reportError(stderr, name, err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())
	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, name, err)
		}
		return exitOK
	}
	_, _ = fmt.Fprintf(stdout, "FPP %s removed. %s\n", id, resp.RestartRequiredReason)
	return exitOK
}
