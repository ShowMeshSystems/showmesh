package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
)

// showmeshctl surface for the status each ShowMesh Companion reports.

type companionCapability struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

type companionShowTimecode struct {
	State     string  `json:"state"`
	FrameRate *string `json:"frameRate"`
}

type companionArming struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type companionResolumeSupervision struct {
	State         string `json:"state"`
	ReportedState string `json:"reportedState"`
	Reason        string `json:"reason"`
}

type companionTimecode struct {
	State             string  `json:"state"`
	ReportedState     string  `json:"reportedState"`
	Reason            string  `json:"reason"`
	DetectedFrameRate *string `json:"detectedFrameRate"`
	LastFrameAgeMs    *int64  `json:"lastFrameAgeMs"`
}

type companionFacts struct {
	Version      string                       `json:"version"`
	Capabilities []companionCapability        `json:"capabilities"`
	Arming       companionArming              `json:"arming"`
	Resolume     companionResolumeSupervision `json:"resolumeSupervision"`
	Timecode     companionTimecode            `json:"timecode"`
}

type companionRateComparison struct {
	Result  string `json:"result"`
	Message string `json:"message"`
}

type companionStatus struct {
	CompanionID    string                  `json:"companionId"`
	Name           string                  `json:"name"`
	PrincipalID    string                  `json:"principalId"`
	PrincipalName  string                  `json:"principalName"`
	Reporting      bool                    `json:"reporting"`
	LastReportAt   string                  `json:"lastReportAt"`
	Message        string                  `json:"message"`
	NameConflict   *string                 `json:"nameConflict"`
	RateComparison companionRateComparison `json:"rateComparison"`
	Current        *companionFacts         `json:"current"`
	LastKnown      *companionFacts         `json:"lastKnown"`
}

type companionStatusListResponse struct {
	ServerTime               time.Time             `json:"serverTime"`
	ReportIntervalSeconds    int                   `json:"reportIntervalSeconds"`
	NotReportingAfterSeconds int                   `json:"notReportingAfterSeconds"`
	ShowTimecode             companionShowTimecode `json:"showTimecode"`
	Companions               []companionStatus     `json:"companions"`
}

func cmdCompanion(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printCompanionUsage(stderr)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "-help", "--help", "help":
		printCompanionUsage(stdout)
		return exitOK
	case "list":
		return cmdCompanionList(rest, stdout, stderr, clock)
	case "show":
		return cmdCompanionShow(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl companion: unknown subcommand %q\n\n", sub)
		printCompanionUsage(stderr)
		return exitUsage
	}
}

func printCompanionUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: showmeshctl companion <subcommand> [flags]

What each ShowMesh Companion reports about its own computer. A Resolume
process running there, or timecode arriving there, does not show that
Resolume is working or received the timecode.

Subcommands:
  list                   every companion, and whether it is reporting
  show <companion-id>    one companion in full

Run "showmeshctl companion <subcommand> --help" for flags.
`)
}

func fetchCompanions(g *globalFlags, clock func() time.Time, stderr io.Writer) (companionStatusListResponse, error) {
	c, err := newRequestClient(g)
	if err != nil {
		return companionStatusListResponse{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()
	var resp companionStatusListResponse
	if err := c.getJSON(ctx, "/api/v1/companion-status", nil, &resp); err != nil {
		return companionStatusListResponse{}, err
	}
	printClockSkew(stderr, resp.ServerTime, clock())
	return resp, nil
}

func cmdCompanionList(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl companion list", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl companion list [flags]")
		_, _ = fmt.Fprintln(stderr, "\nEvery companion that has reported (GET /api/v1/companion-status).")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "companion list", err)
	}
	if len(fs.Args()) > 0 {
		fs.Usage()
		return exitUsage
	}
	resp, err := fetchCompanions(g, clock, stderr)
	if err != nil {
		return reportError(stderr, "companion list", err)
	}
	if g.output == outputJSON {
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "companion list", err)
		}
		return exitOK
	}
	if len(resp.Companions) == 0 {
		_, _ = fmt.Fprintln(stdout, "No companion has reported. A companion is optional.")
		return exitOK
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tNAME\tACCOUNT\tREPORTING\tLAST REPORT\tARMING\tRESOLUME PROCESS\tTIMECODE\tRATE")
	for _, c := range resp.Companions {
		reporting, arming, resolume, timecode := "no", "-", "-", "-"
		if c.Reporting && c.Current != nil {
			reporting = "yes"
			arming = c.Current.Arming.State
			resolume = companionStateWord(c.Current.Resolume.State, c.Current.Resolume.ReportedState)
			timecode = companionStateWord(c.Current.Timecode.State, c.Current.Timecode.ReportedState)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", c.CompanionID, c.Name, c.PrincipalName, reporting,
			c.LastReportAt, arming, resolume, timecode, companionRateWord(c.RateComparison.Result))
	}
	_ = tw.Flush()
	for _, c := range resp.Companions {
		if c.NameConflict != nil {
			_, _ = fmt.Fprintf(stdout, "\n%s, account %s: %s\n", c.CompanionID, c.PrincipalName, *c.NameConflict)
		}
		if c.RateComparison.Result == "mismatch" {
			_, _ = fmt.Fprintf(stdout, "\n%s, account %s: %s\n", c.CompanionID, c.PrincipalName, c.RateComparison.Message)
		}
	}
	return exitOK
}

// companionStateWord shows the companion's own word when the coordinator
// does not know it.
func companionStateWord(state, reported string) string {
	if state == "unknown" && reported != "" {
		return fmt.Sprintf("unknown (%q)", reported)
	}
	return state
}

func companionRateWord(result string) string {
	return strings.ReplaceAll(result, "_", " ")
}

func cmdCompanionShow(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	fs, g := newFlagSet("showmeshctl companion show", stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: showmeshctl companion show [flags] <companion-id>")
		_, _ = fmt.Fprintln(stderr, "\nOne companion in full, read from GET /api/v1/companion-status. When two")
		_, _ = fmt.Fprintln(stderr, "accounts report under the same companion ID, both are shown.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return flagParseExit(err)
	}
	if err := validateOutput(g); err != nil {
		return reportError(stderr, "companion show", err)
	}
	if len(fs.Args()) != 1 {
		fs.Usage()
		return exitUsage
	}
	resp, err := fetchCompanions(g, clock, stderr)
	if err != nil {
		return reportError(stderr, "companion show", err)
	}
	matches := []companionStatus{}
	for _, c := range resp.Companions {
		if c.CompanionID == fs.Arg(0) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 0 {
		_, _ = fmt.Fprintf(stderr, "showmeshctl companion show: No companion with ID %q has reported. Run \"showmeshctl companion list\" to see the ones that have.\n", fs.Arg(0))
		return exitNotFound
	}
	if g.output == outputJSON {
		resp.Companions = matches
		if err := printJSON(stdout, resp); err != nil {
			return reportError(stderr, "companion show", err)
		}
		return exitOK
	}
	for i, c := range matches {
		if i > 0 {
			_, _ = fmt.Fprintln(stdout)
		}
		printCompanionDetail(stdout, c, resp.ShowTimecode)
	}
	return exitOK
}

func printCompanionDetail(w io.Writer, c companionStatus, show companionShowTimecode) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	row := func(label, value string) { _, _ = fmt.Fprintf(tw, "%s\t%s\n", label, dashIfEmpty(value)) }
	row("COMPANION", c.CompanionID)
	row("NAME", c.Name)
	row("ACCOUNT", c.PrincipalName)
	row("STATUS", c.Message)
	row("LAST REPORT", c.LastReportAt)
	if c.NameConflict != nil {
		row("NAME CONFLICT", *c.NameConflict)
	}
	showRate := strings.ReplaceAll(show.State, "_", " ")
	if show.FrameRate != nil {
		showRate = *show.FrameRate
	}
	row("SHOW TIMECODE RATE", showRate)
	row("RATE COMPARISON", companionRateWord(c.RateComparison.Result)+": "+c.RateComparison.Message)

	facts, prefix := c.Current, ""
	if facts == nil {
		facts, prefix = c.LastKnown, "LAST KNOWN "
	}
	if facts == nil {
		_ = tw.Flush()
		return
	}
	withReason := func(state, reason string) string {
		if reason == "" {
			return state
		}
		return state + ": " + reason
	}
	capabilities := make([]string, 0, len(facts.Capabilities))
	for _, capability := range facts.Capabilities {
		capabilities = append(capabilities, fmt.Sprintf("%s v%d", capability.ID, capability.Version))
	}
	row(prefix+"VERSION", facts.Version)
	row(prefix+"CAPABILITIES", strings.Join(capabilities, ", "))
	row(prefix+"ARMING", withReason(facts.Arming.State, facts.Arming.Reason))
	row(prefix+"RESOLUME PROCESS", withReason(companionStateWord(facts.Resolume.State, facts.Resolume.ReportedState), facts.Resolume.Reason))
	row(prefix+"TIMECODE", withReason(companionStateWord(facts.Timecode.State, facts.Timecode.ReportedState), facts.Timecode.Reason))
	detected, age := "", ""
	if facts.Timecode.DetectedFrameRate != nil {
		detected = *facts.Timecode.DetectedFrameRate
	}
	if facts.Timecode.LastFrameAgeMs != nil {
		age = fmt.Sprintf("%d ms before the last report", *facts.Timecode.LastFrameAgeMs)
	}
	row(prefix+"DETECTED RATE", detected)
	row(prefix+"LAST FRAME", age)
	_ = tw.Flush()
}
