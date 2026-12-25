package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Shared plumbing for every "showmeshctl fpp <verb>" write subcommand: each dispatches one action to
// POST /api/v1/fpp/{instanceId}/commands and reports the outcome under the same honesty rules
// (ADR-003, ADR-020), so each subcommand file is only flags and a params map.

// minFPPCommandClientTimeout is the smallest request budget for "fpp <verb>": it must outlast the server's
// 20s confirmation deadline, or "unconfirmed" is never seen. It is a separate literal (no pkg/command
// import), checked by TestCLIStopPlaylistTimeoutSurvivesServerConfirmDeadline. 15s margin NOT MEASURED.
const minFPPCommandClientTimeout = 35 * time.Second

// effectiveFPPCommandTimeout returns flagTimeout, raised to [minFPPCommandClientTimeout] when smaller.
// A too-small --timeout is raised, not refused, and [dispatchFPPCommand] says so on stderr.
func effectiveFPPCommandTimeout(flagTimeout time.Duration) time.Duration {
	if flagTimeout < minFPPCommandClientTimeout {
		return minFPPCommandClientTimeout
	}
	return flagTimeout
}

// newIdempotencyKey mints a fresh, random idempotency key: 16 bytes of
// crypto/rand, hex-encoded. Deliberately NOT pkg/command.NewIdempotencyKey
// — see types.go's fppCommandRequest doc comment and importgraph_test.go's
// forbiddenImports comment for why this program mints its own value
// independently rather than importing the coordinator's shared package for
// it. Shared by every "fpp <verb>" write subcommand: each mints its OWN
// key per invocation, never reusing one across two calls — see
// fppCommandRequest.IdempotencyKey's own doc comment for why reuse is a
// footgun this function exists to keep a caller from stepping on by
// accident.
func newIdempotencyKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", newCLIError(exitAPIError, "generating an idempotency key: %v", err)
	}
	return hex.EncodeToString(buf), nil
}

// dispatchFPPCommand is the request/response core shared by every
// "showmeshctl fpp <verb>" write subcommand: build a client on this
// command's own [minFPPCommandClientTimeout]-floored budget, mint a fresh
// idempotency key, POST {action, idempotencyKey, params} to
// /api/v1/fpp/{instanceId}/commands, and report the outcome per
// [reportFPPCommandResult]'s own honesty rules.
//
// params is nil for a zero-parameter primitive (stopPlaylist,
// pausePlaylist, resumePlaylist, nextPlaylistItem, prevPlaylistItem):
// fppCommandRequest.Params carries a "params,omitempty" tag, so a nil map
// encodes as an OMITTED "params" key on the wire — never "null", never an
// explicit "{}" — matching docs/bench/fpp-command-vocabulary.md section 2's
// own absent/null/empty distinction, applied here to this program's
// OUTBOUND request rather than the coordinator's inbound decode.
func dispatchFPPCommand(stdout, stderr io.Writer, clock func() time.Time, g *globalFlags, cmdLabel, instanceID, action string, params map[string]any) int {
	timeout := effectiveFPPCommandTimeout(g.timeout)
	// Say so when the floor fires. A silent wait reads as "the flag was honored and
	// the coordinator is very slow".
	if timeout != g.timeout {
		_, _ = fmt.Fprintf(stderr,
			"showmeshctl %s: --timeout %s is below this command's own minimum request budget of %s; using %s "+
				"instead. The coordinator holds an unresolved command's response open for its full confirmation "+
				"deadline before answering, so a shorter client budget can only ever produce a false "+
				"transport-timeout failure for a healthy, still-working conversation — never a genuinely faster "+
				"answer.\n",
			cmdLabel, g.timeout, minFPPCommandClientTimeout, timeout)
	}
	c, err := newClient(g.server, g.token, &http.Client{Timeout: timeout})
	if err != nil {
		return reportError(stderr, cmdLabel, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	key, err := newIdempotencyKey()
	if err != nil {
		return reportError(stderr, cmdLabel, err)
	}

	var resp fppCommandResponse
	reqErr := c.postJSON(ctx, "/api/v1/fpp/"+url.PathEscape(instanceID)+"/commands",
		fppCommandRequest{Action: action, IdempotencyKey: key, Params: params}, &resp)
	if reqErr != nil {
		// Covers every 4xx/5xx this endpoint can answer generically,
		// including the 409s docs/bench/fpp-command-vocabulary.md section
		// 5 and fppcommand_primitives.go's ValidateParams/PreDispatchCheck
		// produce (a replayed key reused with different params or a
		// different target, and startPlaylist's own ifBusy=refuse guard):
		// client.go's decodeProblemError already surfaces the RFC 9457
		// problem's title AND detail verbatim (problem.go's fppStartPlaylist*
		// and fppCommandReplay*ConflictProblem constructors put what is
		// actually playing, and which params differed, into that detail
		// text), so reportError below prints exactly what the operator
		// needs — including "how to override" (ifBusy=replace) and which
		// parameters differed — without this CLI inventing its own second
		// copy of that wording.
		return reportError(stderr, cmdLabel, reqErr)
	}
	printClockSkew(stderr, resp.ServerTime, clock())

	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, cmdLabel, err)
		}
		return exitCodeForCommandResult(resp.Command)
	}
	return reportFPPCommandResult(stdout, stderr, cmdLabel, resp.Command)
}

// reportFPPCommandResult prints result's outcome honestly to stdout and
// returns the exit code it maps to — exitOK only for a genuinely
// "confirmed" outcome, [exitCommandUnconfirmed] for "unconfirmed", never
// the reverse. This is where ADR-003 actually gets enforced at this
// program's own boundary: it would be trivial (and wrong) to treat any 2xx
// HTTP response as success and print "OK" — this function's entire job is
// to refuse that shortcut. cmdLabel is this invocation's own name (e.g.
// "fpp stop-playlist", "fpp start-playlist"), used exactly where
// reportError already uses it, so stderr diagnostics stay consistent
// across every subcommand in this package.
//
// outcomeReason is surfaced on stdout whenever the server sent one — not
// only on "unconfirmed". This matters specifically for
// stopPlaylistGracefully (docs/bench/fpp-command-vocabulary.md section
// 3.3/4): its own predicate can answer "confirmed" while FPP has only
// entered a stopping state and the show is still running, and its
// outcomeReason says so explicitly ("FPP accepted the graceful stop and
// the show is winding down, but has NOT stopped yet"). Printing a bare
// "confirmed" for that case, or substituting a cheerier CLI-invented
// summary in its place, would let an operator read the show as stopped
// when it is not — this function never omits or replaces the reason
// string the server went to the trouble of writing, on a confirmed
// outcome or otherwise.
func reportFPPCommandResult(stdout, stderr io.Writer, cmdLabel string, result fppCommandResult) int {
	if result.Replay {
		_, _ = fmt.Fprintf(stderr, "showmeshctl %s: this idempotency key was already used; "+
			"returning the ORIGINAL command's result (id %s), nothing was dispatched\n", cmdLabel, result.ID)
	}
	if result.AttributionDegraded {
		_, _ = fmt.Fprintf(stderr, "showmeshctl %s: WARNING: the coordinator's audit write "+
			"failed for this command; it proceeded anyway, with degraded "+
			"attribution recorded only to its own stderr\n", cmdLabel)
	}

	switch result.Outcome {
	case "confirmed":
		if result.OutcomeReason != "" {
			_, _ = fmt.Fprintf(stdout, "confirmed: %s on %s (command %s): %s\n",
				result.Action, result.InstanceID, result.ID, result.OutcomeReason)
		} else {
			_, _ = fmt.Fprintf(stdout, "confirmed: %s on %s (command %s)\n",
				result.Action, result.InstanceID, result.ID)
		}
		return exitOK
	case "unconfirmed":
		_, _ = fmt.Fprintf(stdout, "unconfirmed: %s on %s: %s (command %s)\n",
			result.Action, result.InstanceID, result.OutcomeReason, result.ID)
		return exitCommandUnconfirmed
	default:
		// Empty outcome: the one accepted race a REPLAY response can
		// return (v1.FPPCommandResult.Outcome's own doc comment) — the
		// original request's own dispatch/confirmation had not finished
		// when this replay was answered. Honestly reported, never
		// printed as either "confirmed" or "unconfirmed" it did not
		// actually claim.
		_, _ = fmt.Fprintf(stdout, "pending: %s on %s: command %s has not yet resolved (state %s)\n",
			result.Action, result.InstanceID, result.ID, result.OutcomeState)
		return exitCommandUnconfirmed
	}
}

// exitCodeForCommandResult maps a decoded command result to this program's
// exit code convention, for --output json's caller (which prints the raw
// decoded response rather than [reportFPPCommandResult]'s own text and so
// needs the same confirmed/unconfirmed -> exit code mapping applied
// separately).
func exitCodeForCommandResult(result fppCommandResult) int {
	if result.Outcome == "confirmed" {
		return exitOK
	}
	return exitCommandUnconfirmed
}
