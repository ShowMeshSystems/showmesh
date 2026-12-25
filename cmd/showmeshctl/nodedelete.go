package main

import (
	"fmt"
	"io"
	"time"
)

type nodeDeleteObject struct {
	Kind    string   `json:"kind"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Show    string   `json:"show"`
	Outcome string   `json:"outcome"`
	Loses   []string `json:"loses"`
	After   []string `json:"after"`
}

type nodeDeleteShow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

// nodeDeletePreviewResponse mirrors v1.NodeDeletePreviewResponse.
type nodeDeletePreviewResponse struct {
	ServerTime            time.Time          `json:"serverTime"`
	NodeID                string             `json:"nodeId"`
	Fingerprint           string             `json:"fingerprint"`
	Summary               string             `json:"summary"`
	BlockedReason         string             `json:"blockedReason"`
	Objects               []nodeDeleteObject `json:"objects"`
	ShowsWithoutAudioNode []nodeDeleteShow   `json:"showsWithoutAudioNode"`
}

// printNodeDeletePreview prints what a node delete changes. confirming is
// true when the delete follows, so the closing advice is left out.
func printNodeDeletePreview(w io.Writer, output string, p nodeDeletePreviewResponse, confirming bool) error {
	if output == outputJSON {
		return printJSON(w, p)
	}
	_, _ = fmt.Fprintln(w, p.Summary)
	for _, o := range p.Objects {
		_, _ = fmt.Fprintf(w, "\n%s: %s %s", o.Outcome, o.Kind, o.ID)
		if o.Name != o.ID {
			_, _ = fmt.Fprintf(w, " (%s)", o.Name)
		}
		if o.Show != "" && o.Show != o.ID {
			_, _ = fmt.Fprintf(w, " in show %s", o.Show)
		}
		_, _ = fmt.Fprintln(w)
		for _, line := range append(append([]string{}, o.Loses...), o.After...) {
			_, _ = fmt.Fprintln(w, "  "+line)
		}
	}
	for _, s := range p.ShowsWithoutAudioNode {
		_, _ = fmt.Fprintf(w, "\nWarning: show %s. %s\n", s.Name, s.Summary)
	}
	if confirming {
		return nil
	}
	if p.BlockedReason != "" {
		_, _ = fmt.Fprintln(w, "\nNothing was changed. "+p.BlockedReason)
		return nil
	}
	_, _ = fmt.Fprintln(w, "\nNothing was changed. To delete, run the same command with --confirm.")
	return nil
}
