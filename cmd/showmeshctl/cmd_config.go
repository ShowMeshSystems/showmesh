package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// `config get`, `config set` and `config revisions` for fpp.endpoints. `config set` refuses before
// sending when it finds no "endpoints" key, bare or in `config get --output json` form, because an
// absent list would wipe every configured endpoint.

func cmdConfig(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printConfigUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printConfigUsage(stdout)
		return exitOK
	case "get":
		return cmdConfigGet(rest, stdout, stderr, clock)
	case "set":
		return cmdConfigSet(rest, stdout, stderr, clock)
	case "revisions":
		return cmdConfigRevisions(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl config: unknown subcommand %q\n\n", sub)
		printConfigUsage(stderr)
		return exitUsage
	}
}

func printConfigUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl config <subcommand> [flags]

Read or write the coordinator's fpp.endpoints configuration: the list
of FPP instances the coordinator polls, moved out
of SHOWMESH_FPP_ENDPOINTS into the coordinator's authoritative store.
Every subcommand requires the config:write scope (admin only) — there is
no config:read scope; reading this surface is exactly as sensitive as
writing it.

Subcommands:
  get         show the active configuration
  set         write a new configuration revision (reads a payload from
              --file, or from stdin if --file is not given)
  revisions   list revision history, newest first

"config set" accepts EITHER a bare {"endpoints":[...]} payload, or the
full object "config get --output json" prints (endpoints nested under
"payload") — so "config get --output json | config set" (or the same
piped through an edit in between) genuinely round-trips. It refuses,
before sending anything, if it cannot find an "endpoints" key in either
shape; it never sends a request with a nil or absent endpoints list.

A configuration change here takes effect without a restart:
command dispatch resolves the endpoint list per request, and the
collector set follows within about ten seconds. "showmeshctl config set"
and "showmeshctl config get" both print this fact; do not skip it when
scripting against this command.

While SHOWMESH_FPP_ENDPOINTS is still set in the coordinator's own
environment, "config set" is refused outright (409): remove it from the
coordinator's environment and restart the coordinator once, then retry.

Run "showmeshctl config <subcommand> --help" for flags specific to one
subcommand.
`)
}

// cmdConfigGet implements `showmeshctl config get`
// (GET /api/v1/config/fpp.endpoints).
func cmdConfigGet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl config get", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl config get [flags]")
		_, _ = fmt.Fprintln(stderr, "\nShow the active fpp.endpoints configuration.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "config get", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "config get", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp fppEndpointsConfigResponse
	if err := c.getJSON(ctx, "/api/v1/config/fpp.endpoints", nil, &resp); err != nil {
		return reportError(stderr, "config get", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "config get", err)
		}
		return exitOK
	}
	printFPPEndpointsConfig(stdout, resp)
	return exitOK
}

// cmdConfigSet implements `config set` (PUT /api/v1/config/fpp.endpoints), reading --file or stdin.
// [parseConfigSetPayload] lists the accepted shapes, so `config get --output json` output can be edited
// and sent back.
func cmdConfigSet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl config set", stderr)
	var file string
	fs.StringVar(&file, "file", "", "path to a JSON file like {\"endpoints\":[{\"id\":...,\"url\":...}]}; default stdin")
	ifMatchFlag, forceFlag := registerIfMatchFlags(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl config set [flags]")
		_, _ = fmt.Fprintln(stderr, "\nWrite a new fpp.endpoints configuration revision (requires config:write,")
		_, _ = fmt.Fprintln(stderr, "admin only). Validated before activation: an invalid payload is rejected")
		_, _ = fmt.Fprintln(stderr, "and appends no revision.")
		_, _ = fmt.Fprintln(stderr, "\nThis takes effect without a restart: dispatch resolves the")
		_, _ = fmt.Fprintln(stderr, "endpoint list per request, and the collector set follows within about")
		_, _ = fmt.Fprintln(stderr, "ten seconds.")
		_, _ = fmt.Fprintln(stderr, "\nAccepts {\"endpoints\":[...]} or the output of \"config get --output json\".")
		_, _ = fmt.Fprintln(stderr, "\nSends If-Match by default (an operator's payload \"revision\" if the input")
		_, _ = fmt.Fprintln(stderr, "is \"config get --output json\"'s own shape, otherwise a fresh read), refusing")
		_, _ = fmt.Fprintln(stderr, "with a 409 if the configuration changed since it was read.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "config set", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	raw, err := readConfigPayload(file)
	if err != nil {
		return reportError(stderr, "config set", newCLIError(exitUsage, "%v", err))
	}
	payloadRevision, _ := wrapperRevision(raw)
	raw, err = unwrapConfigGetResponse(raw)
	if err != nil {
		return reportError(stderr, "config set", newCLIError(exitUsage, "%v", err))
	}

	payload, err := parseConfigSetPayload(raw)
	if err != nil {
		return reportError(stderr, "config set", newCLIError(exitUsage, "%v", err))
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "config set", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	ifMatchRevision, ifMatchSet := ifMatchFlag()
	ifMatch, err := resolveIfMatch(forceFlag(), ifMatchRevision, ifMatchSet, payloadRevision, func() (int64, error) {
		var r fppEndpointsConfigResponse
		if err := c.getJSON(ctx, "/api/v1/config/fpp.endpoints", nil, &r); err != nil {
			return 0, err
		}
		return r.Revision, nil
	})
	if err != nil {
		return reportError(stderr, "config set", err)
	}

	var resp fppEndpointsConfigResponse
	if err := c.putJSON(ctx, "/api/v1/config/fpp.endpoints", ifMatch, payload, &resp); err != nil {
		return reportError(stderr, "config set", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "config set", err)
		}
		return exitOK
	}
	printFPPEndpointsConfig(stdout, resp)
	_, _ = fmt.Fprintf(stderr, "\nshowmeshctl config set: revision %d is now active. %s\n", resp.Revision, resp.RestartRequiredReason)
	return exitOK
}

// readConfigPayload reads file's contents, or stdin when file is "".
func readConfigPayload(file string) ([]byte, error) {
	if file == "" {
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("reading payload from stdin: %w", err)
		}
		return raw, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("reading payload from %s: %w", file, err)
	}
	return raw, nil
}

// unwrapConfigGetResponse generalizes parseConfigSetPayload's own wrapper
// detection (below) to every config kind: every "<kind> get --output
// json" response is the same five-field wrapper (kind, revision, payload,
// updatedAt, source), and every "<kind> set" command's own decoder wants
// the bare payload object those responses carry under "payload" — so this
// is what makes "<kind> get --output json | <kind> set" a round trip that
// actually works, for every kind, not just fpp.endpoints.
//
// The wrapper shape is recognised ONLY on a positive, specific signature:
// a top-level "payload" key present TOGETHER WITH the wrapper's own
// marker keys "kind" and "revision", which are present in every get
// response. This is deliberately not "has a payload key" alone — a bare
// payload could legitimately have its own field named "payload", and a
// permissive match would silently misinterpret it instead of refusing.
//
//   - No "payload" key at the top level: raw is returned unchanged — this
//     is today's behavior, the bare payload shape.
//   - "payload" key present together with both "kind" and "revision": the
//     wrapper shape. Its payload value is returned. A JSON `null` payload
//     is refused rather than silently unwrapped to a zero value — a JSON
//     null is not an absent key.
//   - "payload" key present without both "kind" and "revision": refused
//     as ambiguous, naming both shapes this helper accepts, rather than
//     guessing which one was meant.
//
// raw that does not parse as a JSON object at all (invalid JSON, a JSON
// array, ...) is returned unchanged; the caller's own per-kind decode is
// what reports the appropriate parse error for that shape.
func unwrapConfigGetResponse(raw []byte) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return raw, nil
	}

	payloadRaw, hasPayload := top["payload"]
	if !hasPayload {
		return raw, nil
	}

	_, hasKind := top["kind"]
	_, hasRevision := top["revision"]
	if !hasKind || !hasRevision {
		return nil, errors.New(
			`"payload" needs "kind" and "revision" beside it; pass "get --output json" output`)
	}

	if bytes.Equal(bytes.TrimSpace(payloadRaw), []byte("null")) {
		return nil, errors.New(
			`"payload" is null, not an object; pass the output of "get --output json"`)
	}

	return payloadRaw, nil
}

// parseConfigSetPayload accepts a bare {"endpoints":[...]} body or the `config get` response with endpoints
// under "payload", told apart by top-level key. A missing or null "endpoints" is refused: this independent
// client must never send a body that wipes every configured endpoint.
func parseConfigSetPayload(raw []byte) (configFPPEndpointsPayload, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return configFPPEndpointsPayload{}, fmt.Errorf(
			`payload must be a JSON object like {"endpoints":[{"id":...,"url":...}]}: %w`, err)
	}

	endpointsRaw, ok := top["endpoints"]
	source := `the top-level "endpoints" key`
	if !ok {
		payloadRaw, hasPayload := top["payload"]
		if !hasPayload {
			return configFPPEndpointsPayload{}, errors.New(
				`no "endpoints" key found; pass {"endpoints":[...]} or "config get" JSON output`)
		}
		var payloadFields map[string]json.RawMessage
		if err := json.Unmarshal(payloadRaw, &payloadFields); err != nil {
			return configFPPEndpointsPayload{}, fmt.Errorf(`"payload" must be a JSON object matching {"endpoints":[...]}: %w`, err)
		}
		endpointsRaw, ok = payloadFields["endpoints"]
		if !ok {
			return configFPPEndpointsPayload{}, errors.New(
				`"payload" has no "endpoints" key; pass the output of "config get --output json"`)
		}
		source = `"payload"'s "endpoints" key`
	}

	if bytes.Equal(bytes.TrimSpace(endpointsRaw), []byte("null")) {
		return configFPPEndpointsPayload{}, fmt.Errorf(
			`%s is null, not an array; pass "endpoints": [] to configure none`, source)
	}

	var endpoints []configFPPEndpoint
	if err := json.Unmarshal(endpointsRaw, &endpoints); err != nil {
		return configFPPEndpointsPayload{}, fmt.Errorf(`%s must be an array of {"id":string,"url":string}: %w`, source, err)
	}
	return configFPPEndpointsPayload{Endpoints: endpoints}, nil
}

// cmdConfigRevisions implements `showmeshctl config revisions`
// (GET /api/v1/config/fpp.endpoints/revisions).
func cmdConfigRevisions(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl config revisions", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl config revisions [flags]")
		_, _ = fmt.Fprintln(stderr, "\nList fpp.endpoints revision history, newest first. Metadata only —")
		_, _ = fmt.Fprintln(stderr, "no payload; rollback tooling is deliberately out of scope.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "config revisions", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "config revisions", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp configRevisionsResponse
	if err := c.getJSON(ctx, "/api/v1/config/fpp.endpoints/revisions", nil, &resp); err != nil {
		return reportError(stderr, "config revisions", err)
	}

	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "config revisions", err)
		}
		return exitOK
	}
	printConfigRevisionsTable(stdout, resp)
	return exitOK
}
