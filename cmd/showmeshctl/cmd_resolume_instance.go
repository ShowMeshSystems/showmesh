package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"time"
)

// This file is Track G seam G-2's showmeshctl surface (ADR-039):
// `resolume instance list|set|remove`, over GET/PUT
// /api/v1/config/resolume.instances, DELETE
// /api/v1/config/resolume.instances/{id} and GET
// /api/v1/config/resolume.instances/revisions. Deliberately its own
// top-level subcommand tree under "resolume instance", not folded into
// `showmeshctl config` — that command's help text, payload shapes, and
// `409` behaviour are all fpp.endpoints-specific (cmd_config.go's own top
// comment), and this kind's payload, remedy text, and limit (at most one
// instance) all differ.
//
// At most one instance is accepted today (validated server-side —
// config.ValidateResolumeInstances), so "set" takes one (id, url) pair
// rather than a file of many, and "remove" takes an optional id: without
// one it deletes the configured instance.

// resolumeInstanceConfig is one element of resolumeInstancesPayload.instances
// (Track G seam G-2): the same (id, url) pair SHOWMESH_RESOLUME_URL/
// SHOWMESH_RESOLUME_ID carried.
type resolumeInstanceConfig struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	OSCPort int    `json:"oscPort,omitempty"`
	Control string `json:"control,omitempty"`
}

// resolumeInstancesPayload is the "resolume.instances" configuration
// kind's payload: the body PUT /api/v1/config/resolume.instances accepts,
// and the "payload" member of GET /api/v1/config/resolume.instances'
// response.
type resolumeInstancesPayload struct {
	Instances []resolumeInstanceConfig `json:"instances"`
}

// resolumeInstancesConfigResponse is the body of GET and PUT
// /api/v1/config/resolume.instances, mirroring fppEndpointsConfigResponse's
// shape exactly.
type resolumeInstancesConfigResponse struct {
	ServerTime             time.Time                `json:"serverTime"`
	Kind                   string                   `json:"kind"`
	Revision               int64                    `json:"revision"`
	Payload                resolumeInstancesPayload `json:"payload"`
	UpdatedAt              time.Time                `json:"updatedAt"`
	CreatedByPrincipalID   *string                  `json:"createdByPrincipalId"`
	CreatedByPrincipalName *string                  `json:"createdByPrincipalName"`
	Source                 string                   `json:"source"`
	RestartRequired        bool                     `json:"restartRequired"`
	RestartRequiredReason  string                   `json:"restartRequiredReason"`
}

// cmdResolumeInstance implements "showmeshctl resolume instance".
func cmdResolumeInstance(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printResolumeInstanceUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printResolumeInstanceUsage(stdout)
		return exitOK
	case "list":
		return cmdResolumeInstanceList(rest, stdout, stderr, clock)
	case "set":
		return cmdResolumeInstanceSet(rest, stdout, stderr, clock)
	case "remove":
		return cmdResolumeInstanceRemove(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl resolume instance: unknown subcommand %q\n\n", sub)
		printResolumeInstanceUsage(stderr)
		return exitUsage
	}
}

func printResolumeInstanceUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl resolume instance <subcommand> [flags]

Read or write the coordinator's resolume.instances configuration: which
Resolume Arena instance this coordinator
connects to, moved out of SHOWMESH_RESOLUME_URL/SHOWMESH_RESOLUME_ID into
the coordinator's authoritative store. Every subcommand requires the
config:write scope (admin only) — there is no config:read scope; reading
this surface is exactly as sensitive as writing it.

Subcommands:
  list      show the active configuration
  set       write a new configuration revision naming exactly one instance
            (--id, --url, optional --osc-port and --control); at most one
            instance is supported today; a new --id is refused while a show
            or weather delay power group still uses the old one
  remove    delete the configured instance; refused while a show, action or
            weather delay power group still uses it

A configuration change here takes effect without a restart: the
Resolume collector set follows within about ten seconds. "resolume
instance set" and "resolume instance list" both print this fact.

While SHOWMESH_RESOLUME_URL is still set in the coordinator's own
environment, "set" and "remove" are both refused outright (409): remove
SHOWMESH_RESOLUME_URL and SHOWMESH_RESOLUME_ID from the coordinator's
environment and restart the coordinator once, then retry.

Run "showmeshctl resolume instance <subcommand> --help" for flags specific
to one subcommand.
`)
}

// cmdResolumeInstanceList implements `showmeshctl resolume instance list`
// (GET /api/v1/config/resolume.instances).
func cmdResolumeInstanceList(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl resolume instance list", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl resolume instance list [flags]")
		_, _ = fmt.Fprintln(stderr, "\nShow the active resolume.instances configuration.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "resolume instance list", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "resolume instance list", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp resolumeInstancesConfigResponse
	if err := c.getJSON(ctx, "/api/v1/config/resolume.instances", nil, &resp); err != nil {
		return reportError(stderr, "resolume instance list", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "resolume instance list", err)
		}
		return exitOK
	}
	printResolumeInstancesConfig(stdout, resp)
	return exitOK
}

// cmdResolumeInstanceSet implements `showmeshctl resolume instance set`
// (PUT /api/v1/config/resolume.instances with exactly one instance).
func cmdResolumeInstanceSet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl resolume instance set", stderr)
	var id, url, control string
	var oscPort int
	fs.StringVar(&id, "id", "", "the instance id (required)")
	fs.StringVar(&url, "url", "", "the Resolume REST base URL, e.g. http://host:8080 (required)")
	fs.IntVar(&oscPort, "osc-port", 0, "Arena's OSC input port on the URL's host; 0 means 7000")
	fs.StringVar(&control, "control", "", "rest (the default) or osc, which sends Arena OSC only and never reads it")
	ifMatchFlag, forceFlag := registerIfMatchFlags(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl resolume instance set --id ID --url URL [flags]")
		_, _ = fmt.Fprintln(stderr, "\nWrite a new resolume.instances configuration revision naming exactly")
		_, _ = fmt.Fprintln(stderr, "one instance (requires config:write, admin only). Validated before")
		_, _ = fmt.Fprintln(stderr, "activation: an invalid payload, or one colliding with a configured")
		_, _ = fmt.Fprintln(stderr, "fpp.endpoints id, is rejected and appends no revision.")
		_, _ = fmt.Fprintln(stderr, "\nThis takes effect without a restart: the collector set")
		_, _ = fmt.Fprintln(stderr, "follows within about ten seconds.")
		_, _ = fmt.Fprintln(stderr, "\nSends If-Match by default (a fresh read), refusing with a 409 if the")
		_, _ = fmt.Fprintln(stderr, "configuration changed since it was read.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "resolume instance set", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}
	if id == "" || url == "" {
		_, _ = fmt.Fprintln(stderr, "showmeshctl resolume instance set: --id and --url are both required")
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "resolume instance set", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	const apiPath = "/api/v1/config/resolume.instances"
	ifMatchRevision, ifMatchSet := ifMatchFlag()
	ifMatch, err := resolveIfMatch(forceFlag(), ifMatchRevision, ifMatchSet, 0, func() (int64, error) {
		var r resolumeInstancesConfigResponse
		if err := c.getJSON(ctx, apiPath, nil, &r); err != nil {
			return 0, err
		}
		return r.Revision, nil
	})
	if err != nil {
		return reportError(stderr, "resolume instance set", err)
	}

	payload := resolumeInstancesPayload{Instances: []resolumeInstanceConfig{{ID: id, URL: url, OSCPort: oscPort, Control: control}}}
	var resp resolumeInstancesConfigResponse
	if err := c.putJSON(ctx, apiPath, ifMatch, payload, &resp); err != nil {
		return reportError(stderr, "resolume instance set", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "resolume instance set", err)
		}
		return exitOK
	}
	printResolumeInstancesConfig(stdout, resp)
	_, _ = fmt.Fprintf(stderr, "\nshowmeshctl resolume instance set: revision %d is now active. %s\n", resp.Revision, resp.RestartRequiredReason)
	return exitOK
}

// cmdResolumeInstanceRemove implements `showmeshctl resolume instance
// remove [id]` (DELETE /api/v1/config/resolume.instances/{id}). Without an
// id it deletes the configured instance.
func cmdResolumeInstanceRemove(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	const name = "resolume instance remove"
	fs, g := newFlagSet("showmeshctl "+name, stderr)
	ifMatchFlag, forceFlag := registerIfMatchFlags(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl resolume instance remove [flags] [id]")
		_, _ = fmt.Fprintln(stderr, "\nDelete the saved Resolume connection (requires config:write, admin")
		_, _ = fmt.Fprintln(stderr, "only). Without an id it deletes the configured instance. Refused while")
		_, _ = fmt.Fprintln(stderr, "a show, action or weather delay power group still uses it.")
		_, _ = fmt.Fprintln(stderr, "\nThis takes effect without a restart: the collector set")
		_, _ = fmt.Fprintln(stderr, "stops within about ten seconds.")
		_, _ = fmt.Fprintln(stderr, "\nSends If-Match by default (a fresh read), refusing with a 409 if the")
		_, _ = fmt.Fprintln(stderr, "configuration changed since it was read.")
		fs.PrintDefaults()
	}
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, name, err)
	}
	if len(pos) > 1 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, name, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var current resolumeInstancesConfigResponse
	if err := c.getJSON(ctx, "/api/v1/config/resolume.instances", nil, &current); err != nil {
		return reportError(stderr, name, err)
	}
	var id string
	switch {
	case len(pos) == 1:
		id = pos[0]
	case len(current.Payload.Instances) == 0:
		if g.output == outputJSON {
			if err := printJSON(stdout, current); err != nil {
				return reportError(stderr, name, err)
			}
		}
		_, _ = fmt.Fprintln(stderr, "No Resolume instance is configured. Nothing was removed.")
		return exitOK
	default:
		id = current.Payload.Instances[0].ID
	}
	ifMatchRevision, ifMatchSet := ifMatchFlag()
	ifMatch, err := resolveIfMatch(forceFlag(), ifMatchRevision, ifMatchSet, current.Revision, nil)
	if err != nil {
		return reportError(stderr, name, err)
	}

	var resp resolumeInstancesConfigResponse
	if err := c.deleteJSONIfMatch(ctx, "/api/v1/config/resolume.instances/"+url.PathEscape(id), ifMatch, configObjectDeleteRequest{Confirm: true}, &resp); err != nil {
		return reportError(stderr, name, err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, name, err)
		}
		return exitOK
	}
	printResolumeInstancesConfig(stdout, resp)
	_, _ = fmt.Fprintf(stderr, "\nshowmeshctl resolume instance remove: %s was removed. %s\n", id, resp.RestartRequiredReason)
	return exitOK
}
