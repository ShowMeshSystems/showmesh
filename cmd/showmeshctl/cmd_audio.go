package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// This file is showmeshctl's audio surface: "audio settings
// get|set|revisions" over GET/PUT /api/v1/config/audio.settings, and
// "audio node list|get|set|revisions" over
// GET/PUT /api/v1/config/audio.node[/{id}[/revisions]]. Declares its own
// wire types rather than importing internal/coordinator/api/v1 (the
// import-graph test forbids it), matching cmd_render.go/cmd_surface.go's
// identical precedent one kind over. configRevisionsResponse (types.go) is
// already kind-agnostic and reused verbatim. The node list has its own
// audioNodeListResponse/audioNodeSummary instead of reusing
// showConfigObjectsListResponse: the list carries channel placement that
// shape has no field for.

// configAudioSettingsPayload mirrors v1.ConfigAudioSettingsPayload.
type configAudioSettingsPayload struct {
	DriftIgnoreThresholdMs     int     `json:"driftIgnoreThresholdMs"`
	DefaultFadeCurve           string  `json:"defaultFadeCurve"`
	DefaultFadeDurationMs      int     `json:"defaultFadeDurationMs"`
	DefaultMaxBackgroundGainDb float64 `json:"defaultMaxBackgroundGainDb"`
	DuckTargetGainDb           float64 `json:"duckTargetGainDb"`
	DuckFadeDurationMs         int     `json:"duckFadeDurationMs"`
	DuckRestoreFadeDurationMs  int     `json:"duckRestoreFadeDurationMs"`
	LTCFrameRate               string  `json:"ltcFrameRate"`
	LTCDefaultStartOffset      string  `json:"ltcDefaultStartOffset"`

	// The only two fields here the COORDINATOR reads rather than a node:
	// the two terms it adds to a scheduled start's T0.
	ScheduledStartDeliveryBoundMs int `json:"scheduledStartDeliveryBoundMs"`
	ScheduledStartMarginMs        int `json:"scheduledStartMarginMs"`

	// The same two terms for a start where the clock holder confirmed a
	// prepare of that session. Optional on write; absent means the default.
	PreparedStartDeliveryBoundMs int `json:"preparedStartDeliveryBoundMs"`
	PreparedStartMarginMs        int `json:"preparedStartMarginMs"`

	// MultisyncFallbackWindowMs is also read by the coordinator only
	// (ADR-051 decision 4): how long it waits for a node's own MultiSync
	// start evidence before dispatching with no scheduled instant instead.
	MultisyncFallbackWindowMs int `json:"multisyncFallbackWindowMs"`

	// MultisyncStartLeadMs is read by the NODE, not the coordinator
	// (ADR-051 decision 1): the fixed lead a MultiSync-triggered Cue
	// audio start waits past the START packet's own arrival.
	MultisyncStartLeadMs int `json:"multisyncStartLeadMs"`
}

type audioSettingsConfigResponse struct {
	ServerTime             time.Time                  `json:"serverTime"`
	Kind                   string                     `json:"kind"`
	Revision               int64                      `json:"revision"`
	Payload                configAudioSettingsPayload `json:"payload"`
	UpdatedAt              time.Time                  `json:"updatedAt"`
	CreatedByPrincipalID   *string                    `json:"createdByPrincipalId"`
	CreatedByPrincipalName *string                    `json:"createdByPrincipalName"`
	Source                 string                     `json:"source"`
}

// configAudioNode mirrors v1.ConfigAudioNode. LTCRoute and LTCChannel
// carry omitempty for the same reason the server side does: a
// program-only node declares neither, and the API refuses an ltcRoute
// present but empty. Omitting the pair is how "this node emits no LTC"
// is expressed on the wire.
type configAudioNode struct {
	ProgramRoute    string `json:"programRoute"`
	LTCRoute        string `json:"ltcRoute,omitempty"`
	ProgramChannels []int  `json:"programChannels"`
	LTCChannel      int    `json:"ltcChannel,omitempty"`

	// LocalClockOverride mirrors v1.ConfigAudioNode.LocalClockOverride
	// (ADR-052): absent means this node's local clock is derived from its
	// program route.
	LocalClockOverride string  `json:"localClockOverride,omitempty"`
	Role               string  `json:"role,omitempty"`
	Zone               *string `json:"zone,omitempty"`

	// SinkBackend mirrors v1.ConfigAudioNode.SinkBackend: "alsasink" or
	// "pipewiresink" (ADR-046). Optional on the wire; absent decodes to
	// "alsasink" server-side.
	SinkBackend string `json:"sinkBackend,omitempty"`

	// PipewireTargetNode mirrors v1.ConfigAudioNode.PipewireTargetNode:
	// present only when SinkBackend is "pipewiresink".
	PipewireTargetNode *string `json:"pipewireTargetNode,omitempty"`

	// OutputLatency mirrors v1.ConfigAudioOutputLatency. This is a
	// full-replacement PUT; "audio node set" itself reads the node's
	// current value forward when no --output-latency-* flag is given, so
	// nil here never reaches the wire as a silent reset.
	OutputLatency *configAudioOutputLatency `json:"outputLatency,omitempty"`
}

// configAudioOutputLatency mirrors v1.ConfigAudioOutputLatency. ValueUs is
// a pointer for the same reason: a stored measured value of exactly 0
// must round-trip through a GET and back out a carry-forward PUT.
type configAudioOutputLatency struct {
	ValueUs       *int    `json:"valueUs,omitempty"`
	Method        string  `json:"method,omitempty"`
	MeasuredAt    *string `json:"measuredAt,omitempty"`
	Reference     string  `json:"reference,omitempty"`
	Confidence    string  `json:"confidence,omitempty"`
	Configuration string  `json:"configuration,omitempty"`
}

// audioNodeSummary mirrors v1.AudioNodeSummary: one element of an audio.node
// list, carrying ProgramChannels and LTCChannel so an operator can see
// channel placement without fetching each node individually.
type audioNodeSummary struct {
	ID              string    `json:"id"`
	Label           string    `json:"label"`
	ProgramChannels []int     `json:"programChannels"`
	LTCChannel      int       `json:"ltcChannel,omitempty"`
	CurrentRevision int64     `json:"currentRevision"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// audioNodeListResponse is the body of GET /config/audio.node.
type audioNodeListResponse struct {
	ServerTime time.Time          `json:"serverTime"`
	Kind       string             `json:"kind"`
	Objects    []audioNodeSummary `json:"objects"`
}

type audioNodeConfigResponse struct {
	ServerTime             time.Time       `json:"serverTime"`
	Kind                   string          `json:"kind"`
	ID                     string          `json:"id"`
	Revision               int64           `json:"revision"`
	Payload                configAudioNode `json:"payload"`
	UpdatedAt              time.Time       `json:"updatedAt"`
	CreatedByPrincipalID   *string         `json:"createdByPrincipalId"`
	CreatedByPrincipalName *string         `json:"createdByPrincipalName"`
	Source                 string          `json:"source"`
}

func cmdAudio(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printAudioUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printAudioUsage(stdout)
		return exitOK
	case "settings":
		return cmdAudioSettings(rest, stdout, stderr, clock)
	case "node":
		return cmdAudioNode(rest, stdout, stderr, clock)
	case "session":
		return cmdAudioSession(rest, stdout, stderr, clock)
	case "gain":
		return cmdAudioGain(rest, stdout, stderr, clock)
	case "output":
		return cmdAudioOutput(rest, stdout, stderr, clock)
	case "silence":
		return cmdAudioSilence(rest, stdout, stderr, clock)
	case "test":
		return cmdAudioTest(rest, stdout, stderr, clock)
	case "ltc-test":
		return cmdAudioLTCTest(rest, stdout, stderr, clock)
	case "alignment-run":
		return cmdAudioAlignmentRun(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl audio: unknown subcommand %q\n\n", sub)
		printAudioUsage(stderr)
		return exitUsage
	}
}

func printAudioUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl audio <subcommand> [flags]

The audio engine's own configuration. "settings" is the
audio.settings singleton: engine-wide operator defaults (drift ignore
threshold, default fade curve/duration, default background gain ceiling).
"node" is the audio.node collection: which discovered output route on one
node carries program, which carries LTC, and the operator-declared clock
domain they share. A write to "node" is refused unless the node has
ALREADY ADVERTISED both routes in its own capability report — the
coordinator never accepts a route name on the operator's claim alone.

Subcommands:
  settings get|set|revisions   audio.settings configuration (see
                                "showmeshctl audio settings --help")
  node list|get|set|revisions  audio.node configuration (see
                                "showmeshctl audio node --help")
  session <op>                 dispatch a playback session command (see
                                "showmeshctl audio session --help")
  gain set|fade                dispatch audio.gain.set/audio.gain.fade (see
                                "showmeshctl audio gain --help")
  output mute|unmute           dispatch audio.output.mute/audio.output.unmute
                                (see "showmeshctl audio output --help")
  silence <node-id>            dispatch audio.node.silence: the unconditional
                                per-node emergency stop (see
                                "showmeshctl audio silence --help")
  test list|play|pause|resume|stop
                                play one audio file on a node as a test (see
                                "showmeshctl audio test --help")
  ltc-test status|start|stop    send test timecode from a node (see
                                "showmeshctl audio ltc-test --help")
  alignment-run start|stop|list|get
                                a long-run program-to-LTC drift recording
                                (see "showmeshctl audio alignment-run --help")

Run "showmeshctl audio <subcommand> --help" for flags specific to one
subcommand.
`)
}

// --- audio settings ---

func cmdAudioSettings(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printAudioSettingsUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printAudioSettingsUsage(stdout)
		return exitOK
	case "get":
		return cmdAudioSettingsGet(rest, stdout, stderr, clock)
	case "set":
		return cmdAudioSettingsSet(rest, stdout, stderr, clock)
	case "revisions":
		return cmdAudioSettingsRevisions(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl audio settings: unknown subcommand %q\n\n", sub)
		printAudioSettingsUsage(stderr)
		return exitUsage
	}
}

func printAudioSettingsUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl audio settings <subcommand> [flags]

Read or write the coordinator's audio.settings configuration:
driftIgnoreThresholdMs (default 40, derived from a measured sink whose
routine skew correction is 20.0 ms), defaultFadeCurve (only "linear"
ships today), defaultFadeDurationMs,
defaultMaxBackgroundGainDb (DECIBELS: 0 dB is unity gain, at most +12 dB;
a linear-looking 0.5 here is only half a decibel, not a halving, so enter
-6.02 if you meant half amplitude),
duckTargetGainDb (how far a bed drops under an announcement, also in
decibels: must be negative and at least -60 dB, where -60 dB is silence.
The shipped value is PROVISIONAL and has never been heard on real
speakers),
duckFadeDurationMs (how long, in milliseconds, a bed takes to fade DOWN
into a duck; must be positive),
duckRestoreFadeDurationMs (how long a bed takes to fade back UP once its
last ducker releases it; must be positive, and is deliberately longer
than duckFadeDurationMs by default: fast down, slower back up),
ltcFrameRate (one of 24, 25, 29.97, 30 — non-drop-frame at every rate),
ltcDefaultStartOffset (HH:MM:SS:FF, a session's own audio.session.apply
ltcStartOffset overrides this),
and the three terms the COORDINATOR reads rather than a node:
scheduledStartDeliveryBoundMs (how long a start command is assumed
to take to reach the slowest target and finish its preroll),
scheduledStartMarginMs (deliberate slack held back beyond it), and
multisyncFallbackWindowMs (how long, after dispatching an activation, it
waits for a node's own evidence that a MultiSync START packet already
started that cue's audio before it dispatches with no scheduled instant
instead). All three are guesses, not measurements.
preparedStartDeliveryBoundMs and preparedStartMarginMs are the same two
terms for a start where every node has the audio loaded ahead of the
start, so the wait covers delivery and not a load. Both are optional: a
write that leaves one out sets it to its default (250 and 500).
multisyncStartLeadMs is read by the NODE, not the coordinator: the fixed
lead a MultiSync-triggered Cue audio start waits past the START packet's
own arrival before presenting the first sample, pushed to every node on
write and on hello.
Every subcommand requires the config:write scope (admin only) — there is
no config:read scope.

This never 404s: nothing ever written reports the built-in default with
revision 0 and source "default".

Subcommands:
  get         show the active configuration (or the built-in default)
  set         write a new configuration revision — a FULL REPLACEMENT
              (reads a payload from --file, or from stdin if --file is
              not given); every field is required
  revisions   list revision history, newest first

Run "showmeshctl audio settings <subcommand> --help" for flags specific to
one subcommand.
`)
}

func cmdAudioSettingsGet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio settings get", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio settings get [flags]")
		_, _ = fmt.Fprintln(stderr, "\nShow the active audio.settings configuration.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio settings get", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio settings get", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp audioSettingsConfigResponse
	if err := c.getJSON(ctx, "/api/v1/config/audio.settings", nil, &resp); err != nil {
		return reportError(stderr, "audio settings get", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio settings get", err)
		}
		return exitOK
	}
	printAudioSettingsConfig(stdout, resp)
	return exitOK
}

// cmdAudioSettingsSet implements `audio settings set`: a FULL REPLACEMENT
// — every field of the payload is required. The payload is read from
// --file, or from stdin when --file is not given, and sent to the
// coordinator verbatim as json.RawMessage after only a shape check (a JSON
// object) — this command never decodes it into configAudioSettingsPayload
// and re-encodes, because that would silently turn an operator's omitted
// field into an explicit zero value the server would then accept, making
// the server's field_required/field_null refusals unreachable through this
// emergency-path client. Matches cmd_action.go/cmd_macro.go's identical
// pass-through precedent one config kind over.
func cmdAudioSettingsSet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio settings set", stderr)
	var file string
	fs.StringVar(&file, "file", "", "path to a JSON settings file; reads stdin if not given")
	ifMatchFlag, forceFlag := registerIfMatchFlags(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio settings set [flags]")
		_, _ = fmt.Fprintln(stderr, "\nWrite a new audio.settings configuration revision (requires config:write,")
		_, _ = fmt.Fprintln(stderr, "admin only). A FULL REPLACEMENT: every field is required — an absent field")
		_, _ = fmt.Fprintln(stderr, "is refused by name, never silently defaulted or carried forward from the")
		_, _ = fmt.Fprintln(stderr, "previous revision.")
		_, _ = fmt.Fprintln(stderr, "Validated before activation: an invalid payload is rejected and appends no")
		_, _ = fmt.Fprintln(stderr, "revision.")
		_, _ = fmt.Fprintln(stderr, "Accepts a bare payload or the output of \"audio settings get --output json\".")
		_, _ = fmt.Fprintln(stderr, "\nSends If-Match by default (an operator's payload \"revision\" if the input")
		_, _ = fmt.Fprintln(stderr, "is that get command's own shape, otherwise a fresh read), refusing with a")
		_, _ = fmt.Fprintln(stderr, "409 if the configuration changed since it was read.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio settings set", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	raw, err := readConfigPayload(file)
	if err != nil {
		return reportError(stderr, "audio settings set", newCLIError(exitUsage, "%v", err))
	}
	payloadRevision, _ := wrapperRevision(raw)
	raw, err = unwrapConfigGetResponse(raw)
	if err != nil {
		return reportError(stderr, "audio settings set", newCLIError(exitUsage, "%v", err))
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return reportError(stderr, "audio settings set", newCLIError(exitUsage, "payload must be a JSON object matching configAudioSettingsPayload: %v", err))
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio settings set", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	const audioSettingsAPIPath = "/api/v1/config/audio.settings"
	ifMatchRevision, ifMatchSet := ifMatchFlag()
	ifMatch, err := resolveIfMatch(forceFlag(), ifMatchRevision, ifMatchSet, payloadRevision, func() (int64, error) {
		var r audioSettingsConfigResponse
		if err := c.getJSON(ctx, audioSettingsAPIPath, nil, &r); err != nil {
			return 0, err
		}
		return r.Revision, nil
	})
	if err != nil {
		return reportError(stderr, "audio settings set", err)
	}

	var resp audioSettingsConfigResponse
	if err := c.putJSON(ctx, audioSettingsAPIPath, ifMatch, json.RawMessage(raw), &resp); err != nil {
		return reportError(stderr, "audio settings set", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio settings set", err)
		}
		return exitOK
	}
	printAudioSettingsConfig(stdout, resp)
	_, _ = fmt.Fprintf(stderr, "\nshowmeshctl audio settings set: revision %d is now active.\n", resp.Revision)
	return exitOK
}

func cmdAudioSettingsRevisions(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio settings revisions", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio settings revisions [flags]")
		_, _ = fmt.Fprintln(stderr, "\nList audio.settings revision history, newest first (GET")
		_, _ = fmt.Fprintln(stderr, "/api/v1/config/audio.settings/revisions).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio settings revisions", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio settings revisions", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp configRevisionsResponse
	if err := c.getJSON(ctx, "/api/v1/config/audio.settings/revisions", nil, &resp); err != nil {
		return reportError(stderr, "audio settings revisions", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio settings revisions", err)
		}
		return exitOK
	}
	printConfigRevisionsTable(stdout, resp)
	return exitOK
}

// parseChannelList parses a comma-separated flag value into an ordered
// []int, one whole number per element. It does not itself enforce
// positivity or distinctness — the coordinator is the single source of
// truth for those rules and reports its own refusal by name.
func parseChannelList(csv string) ([]int, error) {
	parts := strings.Split(csv, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil, fmt.Errorf("%q is not a whole number", p)
		}
		out = append(out, n)
	}
	return out, nil
}

// --- audio node ---

func cmdAudioNode(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printAudioNodeUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printAudioNodeUsage(stdout)
		return exitOK
	case "list":
		return cmdAudioNodeList(rest, stdout, stderr, clock)
	case "get":
		return cmdAudioNodeGet(rest, stdout, stderr, clock)
	case "set":
		return cmdAudioNodeSet(rest, stdout, stderr, clock)
	case "revisions":
		return cmdAudioNodeRevisions(rest, stdout, stderr, clock)
	case "delete":
		return cmdAudioNodeDelete(rest, stdout, stderr, clock)
	case "choices":
		return cmdAudioNodeChoices(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl audio node: unknown subcommand %q\n\n", sub)
		printAudioNodeUsage(stderr)
		return exitUsage
	}
}

func printAudioNodeUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl audio node <subcommand> [flags]

Read or write the coordinator's audio.node configuration objects, one per
node: which discovered output route carries program and
which channels on it, which channel on that SAME route carries LTC, and
optionally the local clock, named only when the node cannot see it
(no software call proves two interfaces share one clock). Reads and
writes both require config:write, admin only.

"set" is refused with the node's own advertised routes named in the error
unless BOTH --program-route and --ltc-route are already present in that
node's own capability advertisement (audio.output.local / audio.output.ltc)
— never accepted on the operator's claim alone. --program-route and
--ltc-route must also name the SAME route, so timecode cannot drift
against the music. --program-channels lists distinct,
positive, 1-based indices (1,2 for reference stereo, 1 for mono);
--ltc-channel is a positive 1-based index that must not appear in
--program-channels. Advertise the node first (the agent must be running
and have probed its audio hardware) before configuring it here.
When the node reports the full channel count of --program-route, a
channel beyond that count is refused; "choices" lists what the node's own
outputs offer.

--role is one of "program", "program+ltc", or "zone"; omitted,
the coordinator defaults it to "program+ltc" (the role every node had
before this flag existed). At most one node across the installation may
carry "program+ltc" at a time — a second is refused, naming both node ids.
--zone names the independent speaker zone this node drives and is accepted
only when --role is "zone".

--sink-backend is one of "alsasink" or "pipewiresink"; omitted,
the coordinator defaults it to "alsasink". --pipewire-target-node names
the PipeWire node program audio targets and is accepted only when
--sink-backend is "pipewiresink". Neither flag is required: "set" reads
the node's current definition first and carries its sink-backend and
pipewire-target-node forward unchanged when the matching flag is omitted
(pipewire-target-node only when the effective sink-backend is
"pipewiresink"), so changing a route never resets them. --role and --zone
are not carried forward; every other flag reflects only what is passed on
this invocation.

Subcommands:
  list             enumerate audio.node objects (id is the node id)
  get <node-id>    show one node's full audio placement
  choices <node-id>
                   show the program and LTC channels the node's own
                   outputs offer, and whether manual entry is accepted
  set <node-id>    write a new audio.node revision (write, full
                   replacement)
  revisions <node-id>
                   list revision history, newest first
  delete <node-id> tombstone this object (write, requires --confirm; a
                   later "set" on the same id un-deletes it)

Run "showmeshctl audio node <subcommand> --help" for flags specific to one
subcommand.
`)
}

func cmdAudioNodeList(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio node list", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio node list [flags]")
		_, _ = fmt.Fprintln(stderr, "\nEnumerate audio.node objects (GET /api/v1/config/audio.node).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio node list", err)
	}
	if extra := fs.Args(); len(extra) > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio node list", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp audioNodeListResponse
	if err := c.getJSON(ctx, "/api/v1/config/audio.node", nil, &resp); err != nil {
		return reportError(stderr, "audio node list", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio node list", err)
		}
		return exitOK
	}
	printAudioNodesTable(stdout, resp)
	return exitOK
}

func cmdAudioNodeGet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio node get", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio node get [flags] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nShow one node's audio placement (GET /api/v1/config/audio.node/{id}).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio node get", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	id := rest[0]

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio node get", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp audioNodeConfigResponse
	if err := c.getJSON(ctx, "/api/v1/config/audio.node/"+url.PathEscape(id), nil, &resp); err != nil {
		return reportError(stderr, "audio node get", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio node get", err)
		}
		return exitOK
	}
	printAudioNodeDetail(stdout, resp)
	return exitOK
}

func cmdAudioNodeSet(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio node set", stderr)
	var programRoute, ltcRoute, programChannels, localClockOverride, role, zone, sinkBackend, pipewireTargetNode string
	var ltcChannel int
	fs.StringVar(&programRoute, "program-route", "", "the advertised output route to carry program audio (required)")
	fs.StringVar(&ltcRoute, "ltc-route", "", "the output that carries LTC; must equal --program-route (omit for no LTC)")
	fs.StringVar(&programChannels, "program-channels", "", "program channels in order, 1-based and comma-separated, e.g. 1,2 (required)")
	fs.IntVar(&ltcChannel, "ltc-channel", 0, "the 1-based LTC channel, not one of --program-channels (omit for no LTC)")
	fs.StringVar(&localClockOverride, "local-clock-override", "", "name this node's local clock; kept from the saved node when omitted")
	fs.StringVar(&role, "role", "", "one of program, program+ltc, or zone; omitted, defaults to program+ltc")
	fs.StringVar(&zone, "zone", "", "the speaker zone this node drives; only with --role zone")
	fs.StringVar(&sinkBackend, "sink-backend", "", "alsasink or pipewiresink; kept from the saved node, else alsasink")
	fs.StringVar(&pipewireTargetNode, "pipewire-target-node", "", "the PipeWire node to play to; only with --sink-backend pipewiresink")
	var outputLatencyUs int
	var outputLatencyMethod, outputLatencyMeasuredAt, outputLatencyReference, outputLatencyConfidence, outputLatencyConfiguration string
	fs.IntVar(&outputLatencyUs, "output-latency-us", 0, "measured output delay in microseconds; needed with a measured method")
	fs.StringVar(&outputLatencyMethod, "output-latency-method", "", "unmeasured, loopback, acoustic or declared; unmeasured clears a saved delay")
	fs.StringVar(&outputLatencyMeasuredAt, "output-latency-measured-at", "", "when the delay was measured, as an RFC 3339 time; needed when measured")
	fs.StringVar(&outputLatencyReference, "output-latency-reference", "", "what --output-latency-us was measured against; required with a measured method")
	fs.StringVar(&outputLatencyConfidence, "output-latency-confidence", "", "how far to trust the measured delay; needed with a measured method")
	fs.StringVar(&outputLatencyConfiguration, "output-latency-configuration", "", "the buffer and sample rate the delay was measured under; needed when measured")
	ifMatchFlag, forceFlag := registerIfMatchFlags(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio node set [flags] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nWrite a new audio.node revision (PUT /api/v1/config/audio.node/{id}).")
		_, _ = fmt.Fprintln(stderr, "Requires config:write, admin only.")
		_, _ = fmt.Fprintln(stderr, "\nThis is a FULL REPLACEMENT, but --local-clock-override, --sink-backend,")
		_, _ = fmt.Fprintln(stderr, "--pipewire-target-node and --output-latency-* are each kept from the")
		_, _ = fmt.Fprintln(stderr, "node's current definition when their flags are omitted, so changing a")
		_, _ = fmt.Fprintln(stderr, "route never resets a PipeWire-routed node back to alsasink or drops a")
		_, _ = fmt.Fprintln(stderr, "stored output-latency calibration. Every other flag reflects only what")
		_, _ = fmt.Fprintln(stderr, "is passed on this invocation. Refused unless the node has already")
		_, _ = fmt.Fprintln(stderr, "advertised the routes in its own capability report, never accepted on")
		_, _ = fmt.Fprintln(stderr, "the operator's claim alone. --program-route and --ltc-route must name")
		_, _ = fmt.Fprintln(stderr, "the same route.")
		_, _ = fmt.Fprintln(stderr, "\n--ltc-route and --ltc-channel are the one OPTIONAL pair, and they are")
		_, _ = fmt.Fprintln(stderr, "optional TOGETHER: omit both to declare a program-only node that emits")
		_, _ = fmt.Fprintln(stderr, "no LTC. That is the only way to declare a two-output interface, which")
		_, _ = fmt.Fprintln(stderr, "has no channel to spare for a discrete LTC signal. Passing one without")
		_, _ = fmt.Fprintln(stderr, "the other is refused here rather than sent.")
		_, _ = fmt.Fprintln(stderr, "\n--local-clock-override names this node's local clock for an arrangement the")
		_, _ = fmt.Fprintln(stderr, "node cannot see, such as two interfaces sharing external word clock. Omitted,")
		_, _ = fmt.Fprintln(stderr, "the local clock is the interface --program-route names. Pass it empty to clear")
		_, _ = fmt.Fprintln(stderr, "a stored value.")
		_, _ = fmt.Fprintln(stderr, "\n--output-latency-* is this node's calibrated static")
		_, _ = fmt.Fprintln(stderr, "output-chain delay. Every field is required together with a measured")
		_, _ = fmt.Fprintln(stderr, "--output-latency-method (loopback, acoustic, or declared). Omitting every")
		_, _ = fmt.Fprintln(stderr, "--output-latency-* flag carries this node's currently stored value forward")
		_, _ = fmt.Fprintln(stderr, "unchanged, read from the node just before this write.")
		_, _ = fmt.Fprintln(stderr, "\nSends If-Match by default (a fresh read of this node), refusing with a")
		_, _ = fmt.Fprintln(stderr, "409 if it changed since it was read.")
		_, _ = fmt.Fprintln(stderr, "\n--force only skips If-Match; it still attempts the same read the")
		_, _ = fmt.Fprintln(stderr, "carry-forward above needs. If that read also fails, the write proceeds")
		_, _ = fmt.Fprintln(stderr, "anyway (that is what --force is for), and this command prints a warning")
		_, _ = fmt.Fprintln(stderr, "naming each of those settings that")
		_, _ = fmt.Fprintln(stderr, "will therefore be reset instead of carried forward.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio node set", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	id := rest[0]
	// --ltc-channel's presence, not its value, decides whether it was
	// passed: fs.Visit walks only flags the operator actually set on this
	// invocation, so "--ltc-channel 0" (a value the coordinator alone is
	// the authority on rejecting, mirroring assets settings set's
	// identical fs.Visit-over-zero-value pattern) is sent through rather
	// than refused here as if it had been omitted.
	ltcChannelSet, zoneSet, sinkBackendSet, pipewireTargetNodeSet, outputLatencySet := false, false, false, false, false
	localClockOverrideSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "ltc-channel":
			ltcChannelSet = true
		case "local-clock-override":
			localClockOverrideSet = true
		case "zone":
			zoneSet = true
		case "sink-backend":
			sinkBackendSet = true
		case "pipewire-target-node":
			pipewireTargetNodeSet = true
		case "output-latency-us", "output-latency-method", "output-latency-measured-at",
			"output-latency-reference", "output-latency-confidence", "output-latency-configuration":
			outputLatencySet = true
		}
	})
	if programRoute == "" || programChannels == "" {
		_, _ = fmt.Fprintln(stderr, "showmeshctl audio node set: --program-route and --program-channels are both required")
		return exitUsage
	}
	// --ltc-route and --ltc-channel are optional TOGETHER: omitting both
	// declares a program-only node that emits no LTC, which is the only
	// shape a two-output interface can be declared in. Half a pair is
	// refused here rather than sent: the API refuses an empty ltcRoute as
	// field-empty, so passing --ltc-channel alone would otherwise cost a
	// round trip to earn a worse error message.
	wantLTC := ltcRoute != "" || ltcChannelSet
	if wantLTC && ltcRoute == "" {
		_, _ = fmt.Fprintln(stderr, "showmeshctl audio node set: --ltc-route is required when --ltc-channel is given; omit both to declare a program-only node that emits no LTC")
		return exitUsage
	}
	if wantLTC && !ltcChannelSet {
		_, _ = fmt.Fprintln(stderr, "showmeshctl audio node set: --ltc-channel is required when --ltc-route is given; omit both to declare a program-only node that emits no LTC")
		return exitUsage
	}
	channels, err := parseChannelList(programChannels)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "showmeshctl audio node set: --program-channels: %v\n", err)
		return exitUsage
	}

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio node set", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()
	apiPath := "/api/v1/config/audio.node/" + url.PathEscape(id)

	// A full-replacement PUT with --sink-backend, --pipewire-target-node,
	// or --output-latency-* omitted would otherwise reset those fields to
	// their zero value on any unrelated edit, and this command's own help
	// text used to instruct operators to repeat --output-latency-* on
	// every "set", which nobody reliably does. Read the node's current
	// value forward instead, the same carry-forward the UI already
	// performs on save. fetchCurrent is also reused below for If-Match
	// resolution, and its GET runs at most once, success or failure:
	// --force still attempts this read (a degraded read path is what
	// --force is for, not a reason to skip it), and each carry-forward
	// that finds it failed warns which field the write will therefore
	// reset instead of silently dropping it.
	var current *audioNodeConfigResponse
	var currentErr error
	fetchAttempted := false
	fetchCurrent := func() (*audioNodeConfigResponse, error) {
		if fetchAttempted {
			return current, currentErr
		}
		fetchAttempted = true
		var r audioNodeConfigResponse
		if err := c.getJSON(ctx, apiPath, nil, &r); err != nil {
			currentErr = err
			return nil, err
		}
		current = &r
		return current, nil
	}

	body := configAudioNode{
		ProgramRoute:    programRoute,
		ProgramChannels: channels,
		Role:            role,
	}
	if wantLTC {
		body.LTCRoute, body.LTCChannel = ltcRoute, ltcChannel
	}
	if zoneSet {
		body.Zone = &zone
	}
	// Carried forward for the same reason as sinkBackend below: a route
	// change must not silently drop an operator's local clock. Passing the
	// flag empty clears it.
	if localClockOverrideSet {
		body.LocalClockOverride = localClockOverride
	} else {
		cur, err := fetchCurrent()
		if err != nil {
			var ce *cliError
			if !errors.As(err, &ce) || ce.code != exitNotFound {
				if !forceFlag() {
					return reportError(stderr, "audio node set", err)
				}
				_, _ = fmt.Fprintf(stderr, "showmeshctl audio node set: --force: could not read this node's current localClockOverride (%v); this write will reset localClockOverride\n", err)
			}
		} else {
			body.LocalClockOverride = cur.Payload.LocalClockOverride
		}
	}
	if sinkBackendSet {
		body.SinkBackend = sinkBackend
	} else {
		cur, err := fetchCurrent()
		if err != nil {
			var ce *cliError
			if !errors.As(err, &ce) || ce.code != exitNotFound {
				if !forceFlag() {
					return reportError(stderr, "audio node set", err)
				}
				_, _ = fmt.Fprintf(stderr, "showmeshctl audio node set: --force: could not read this node's current sinkBackend (%v); this write will reset sinkBackend to the coordinator's default\n", err)
			}
		} else {
			body.SinkBackend = cur.Payload.SinkBackend
		}
	}
	if pipewireTargetNodeSet {
		body.PipewireTargetNode = &pipewireTargetNode
	} else if body.SinkBackend == "pipewiresink" {
		cur, err := fetchCurrent()
		if err != nil {
			var ce *cliError
			if !errors.As(err, &ce) || ce.code != exitNotFound {
				if !forceFlag() {
					return reportError(stderr, "audio node set", err)
				}
				_, _ = fmt.Fprintf(stderr, "showmeshctl audio node set: --force: could not read this node's current pipewireTargetNode (%v); this write will reset pipewireTargetNode\n", err)
			}
		} else {
			body.PipewireTargetNode = cur.Payload.PipewireTargetNode
		}
	}
	if outputLatencySet {
		ol := &configAudioOutputLatency{
			Method:    outputLatencyMethod,
			Reference: outputLatencyReference, Confidence: outputLatencyConfidence,
			Configuration: outputLatencyConfiguration,
		}
		if outputLatencyMethod != "" && outputLatencyMethod != "unmeasured" {
			v := outputLatencyUs
			ol.ValueUs = &v
		}
		if outputLatencyMeasuredAt != "" {
			ol.MeasuredAt = &outputLatencyMeasuredAt
		}
		body.OutputLatency = ol
	} else {
		cur, err := fetchCurrent()
		if err != nil {
			var ce *cliError
			if !errors.As(err, &ce) || ce.code != exitNotFound {
				if !forceFlag() {
					return reportError(stderr, "audio node set", err)
				}
				_, _ = fmt.Fprintf(stderr, "showmeshctl audio node set: --force: could not read this node's current outputLatency (%v); this write will reset outputLatency to unmeasured\n", err)
			}
		} else if cur.Payload.OutputLatency != nil && cur.Payload.OutputLatency.Method != "" && cur.Payload.OutputLatency.Method != "unmeasured" {
			body.OutputLatency = cur.Payload.OutputLatency
		}
	}
	ifMatchRevision, ifMatchSet := ifMatchFlag()
	ifMatch, err := resolveIfMatch(forceFlag(), ifMatchRevision, ifMatchSet, 0, func() (int64, error) {
		cur, err := fetchCurrent()
		if err != nil {
			return 0, err
		}
		return cur.Revision, nil
	})
	if err != nil {
		return reportError(stderr, "audio node set", err)
	}
	var resp audioNodeConfigResponse
	if err := c.putJSON(ctx, apiPath, ifMatch, body, &resp); err != nil {
		return reportError(stderr, "audio node set", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio node set", err)
		}
		return exitOK
	}
	printAudioNodeDetail(stdout, resp)
	return exitOK
}

func cmdAudioNodeRevisions(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio node revisions", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio node revisions [flags] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nList audio.node revision history, newest first (GET")
		_, _ = fmt.Fprintln(stderr, "/api/v1/config/audio.node/{id}/revisions).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio node revisions", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	id := rest[0]

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio node revisions", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var resp configRevisionsResponse
	if err := c.getJSON(ctx, "/api/v1/config/audio.node/"+url.PathEscape(id)+"/revisions", nil, &resp); err != nil {
		return reportError(stderr, "audio node revisions", err)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "audio node revisions", err)
		}
		return exitOK
	}
	printConfigRevisionsTable(stdout, resp)
	return exitOK
}

// cmdAudioNodeDelete lists what deleting a node's audio settings changes
// and, with --confirm, deletes them.
func cmdAudioNodeDelete(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl audio node delete", stderr)
	var confirm bool
	fs.BoolVar(&confirm, "confirm", false, "delete the audio settings; without it the list is printed and nothing changes")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl audio node delete [--confirm] <node-id>")
		_, _ = fmt.Fprintln(stderr, "\nDelete a node's audio settings and take the node out of everything that plays")
		_, _ = fmt.Fprintln(stderr, "audio on it (DELETE /api/v1/config/audio.node/{id}). Its surfaces, clock")
		_, _ = fmt.Fprintln(stderr, "settings and declaration stay. Without --confirm this prints what would")
		_, _ = fmt.Fprintln(stderr, "change and changes nothing. Revision history stays readable through \"audio")
		_, _ = fmt.Fprintln(stderr, "node revisions\". Refused while a night is open, a weather delay is active, FPP")
		_, _ = fmt.Fprintln(stderr, "is playing, or audio is active or a surface is showing content on the node.")
		_, _ = fmt.Fprintln(stderr, "Requires config:write (admin only).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "audio node delete", err)
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	id := rest[0]

	c, err := newRequestClient(g)
	if err != nil {
		return reportError(stderr, "audio node delete", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	var preview nodeDeletePreviewResponse
	if err := c.getJSON(ctx, "/api/v1/config/audio.node/"+url.PathEscape(id)+"/delete-preview", nil, &preview); err != nil {
		return reportError(stderr, "audio node delete", err)
	}
	printClockSkew(stderr, preview.ServerTime, clock())
	if err := printNodeDeletePreview(stdout, g.output, preview, confirm); err != nil {
		return reportError(stderr, "audio node delete", err)
	}
	if !confirm {
		return exitOK
	}

	body := audioNodeDeleteRequest{Confirm: true, PreviewFingerprint: preview.Fingerprint}
	if err := c.deleteJSON(ctx, "/api/v1/config/audio.node/"+url.PathEscape(id), body, nil); err != nil {
		return reportError(stderr, "audio node delete", err)
	}
	if g.output != outputJSON {
		_, _ = fmt.Fprintf(stdout, "\nAudio settings of node %s deleted.\n", id)
	}
	return exitOK
}

// --- printers ---

func printAudioSettingsConfig(w io.Writer, resp audioSettingsConfigResponse) {
	by := "(built-in default; no revision has ever been written)"
	if resp.CreatedByPrincipalName != nil {
		by = "by " + *resp.CreatedByPrincipalName
	}
	_, _ = fmt.Fprintf(w, "audio.settings revision %d (source %s, %s):\n", resp.Revision, resp.Source, by)
	_, _ = fmt.Fprintf(w, "  driftIgnoreThresholdMs:     %d\n", resp.Payload.DriftIgnoreThresholdMs)
	_, _ = fmt.Fprintf(w, "  defaultFadeCurve:           %s\n", resp.Payload.DefaultFadeCurve)
	_, _ = fmt.Fprintf(w, "  defaultFadeDurationMs:      %d\n", resp.Payload.DefaultFadeDurationMs)
	_, _ = fmt.Fprintf(w, "  defaultMaxBackgroundGainDb: %v dB\n", resp.Payload.DefaultMaxBackgroundGainDb)
	_, _ = fmt.Fprintf(w, "  duckTargetGainDb:           %v dB\n", resp.Payload.DuckTargetGainDb)
	_, _ = fmt.Fprintf(w, "  duckFadeDurationMs:         %d\n", resp.Payload.DuckFadeDurationMs)
	_, _ = fmt.Fprintf(w, "  duckRestoreFadeDurationMs:  %d\n", resp.Payload.DuckRestoreFadeDurationMs)
	_, _ = fmt.Fprintf(w, "  ltcFrameRate:               %s\n", resp.Payload.LTCFrameRate)
	_, _ = fmt.Fprintf(w, "  ltcDefaultStartOffset:      %s\n", resp.Payload.LTCDefaultStartOffset)
	_, _ = fmt.Fprintf(w, "  scheduledStartDeliveryBoundMs: %d\n", resp.Payload.ScheduledStartDeliveryBoundMs)
	_, _ = fmt.Fprintf(w, "  scheduledStartMarginMs:        %d\n", resp.Payload.ScheduledStartMarginMs)
	_, _ = fmt.Fprintf(w, "  preparedStartDeliveryBoundMs:  %d\n", resp.Payload.PreparedStartDeliveryBoundMs)
	_, _ = fmt.Fprintf(w, "  preparedStartMarginMs:         %d\n", resp.Payload.PreparedStartMarginMs)
	_, _ = fmt.Fprintf(w, "  multisyncFallbackWindowMs:     %d\n", resp.Payload.MultisyncFallbackWindowMs)
	_, _ = fmt.Fprintf(w, "  multisyncStartLeadMs:          %d\n", resp.Payload.MultisyncStartLeadMs)
}

// printAudioNodesTable renders an audio.node list with its channel
// placement, rather than reusing printShowConfigObjectsTable: audio.node
// carries no show reference (unlike the kinds that table serves), and its
// list is exactly where an operator needs program/LTC channel placement
// without fetching each node individually.
func printAudioNodesTable(w io.Writer, resp audioNodeListResponse) {
	if len(resp.Objects) == 0 {
		_, _ = fmt.Fprintln(w, "(no audio.node objects)")
		return
	}
	tw := newTabWriter(w)
	_, _ = fmt.Fprintln(tw, "ID\tLABEL\tPROGRAM CHANNELS\tLTC CHANNEL\tREVISION\tUPDATED")
	for _, o := range resp.Objects {
		ltc := "none"
		if o.LTCChannel != 0 {
			ltc = strconv.Itoa(o.LTCChannel)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%v\t%s\t%d\t%s\n", o.ID, o.Label, o.ProgramChannels, ltc, o.CurrentRevision, o.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"))
	}
	_ = tw.Flush()
}

func printAudioNodeDetail(w io.Writer, resp audioNodeConfigResponse) {
	p := resp.Payload
	_, _ = fmt.Fprintf(w, "Node ID:                %s\n", resp.ID)
	_, _ = fmt.Fprintf(w, "Program route:          %s\n", p.ProgramRoute)
	_, _ = fmt.Fprintf(w, "Program channels:       %v\n", p.ProgramChannels)
	// A program-only node carries neither LTC field. Say that outright
	// rather than rendering a blank route and "LTC channel: 0", which
	// reads as a real channel zero.
	if p.LTCRoute == "" && p.LTCChannel == 0 {
		_, _ = fmt.Fprintln(w, "LTC:                    none (program-only node)")
	} else {
		_, _ = fmt.Fprintf(w, "LTC route:              %s\n", p.LTCRoute)
		_, _ = fmt.Fprintf(w, "LTC channel:            %d\n", p.LTCChannel)
	}
	if p.LocalClockOverride == "" {
		_, _ = fmt.Fprintf(w, "Local clock:            derived from %s\n", p.ProgramRoute)
	} else {
		_, _ = fmt.Fprintf(w, "Local clock:            %s (named by an operator)\n", p.LocalClockOverride)
	}
	role := p.Role
	if role == "" {
		role = "program+ltc (default)"
	}
	_, _ = fmt.Fprintf(w, "Role:                   %s\n", role)
	if p.Zone != nil {
		_, _ = fmt.Fprintf(w, "Zone:                   %s\n", *p.Zone)
	}
	sinkBackend := p.SinkBackend
	if sinkBackend == "" {
		sinkBackend = "alsasink (default)"
	}
	_, _ = fmt.Fprintf(w, "Sink backend:           %s\n", sinkBackend)
	if p.PipewireTargetNode != nil {
		_, _ = fmt.Fprintf(w, "PipeWire target node:   %s\n", *p.PipewireTargetNode)
	}
	if p.OutputLatency == nil || p.OutputLatency.Method == "" || p.OutputLatency.Method == "unmeasured" {
		_, _ = fmt.Fprintln(w, "Output latency:         unmeasured (applies zero)")
	} else {
		ol := p.OutputLatency
		var valueUs int
		if ol.ValueUs != nil {
			valueUs = *ol.ValueUs
		}
		_, _ = fmt.Fprintf(w, "Output latency:         %d us (%s)\n", valueUs, ol.Method)
		if ol.MeasuredAt != nil {
			_, _ = fmt.Fprintf(w, "  measured at:          %s\n", *ol.MeasuredAt)
		}
		_, _ = fmt.Fprintf(w, "  reference:            %s\n", ol.Reference)
		_, _ = fmt.Fprintf(w, "  confidence:           %s\n", ol.Confidence)
		_, _ = fmt.Fprintf(w, "  configuration:        %s\n", ol.Configuration)
	}
	_, _ = fmt.Fprintf(w, "Revision:               %d\n", resp.Revision)
	_, _ = fmt.Fprintf(w, "Updated:                %s\n", resp.UpdatedAt.Format(time.RFC3339))
	if resp.CreatedByPrincipalName != nil {
		_, _ = fmt.Fprintf(w, "Created by:             %s\n", *resp.CreatedByPrincipalName)
	} else {
		_, _ = fmt.Fprintln(w, "Created by:             (unknown)")
	}
}
