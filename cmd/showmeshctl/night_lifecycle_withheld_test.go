package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestNightSessionDetailPrintsWithheldCommands(t *testing.T) {
	withheld := []nightWithheldCommandWire{{Command: "start-night", WithheldReason: "A weather delay is active. Resume the show to start it."}}
	const line = "  - start-night: A weather delay is active. Resume the show to start it.\n"
	for _, id := range []string{"", "sess-1"} {
		var out bytes.Buffer
		printNightSessionStateDetail(&out, nightSessionStateWire{ID: id, WithheldCommands: withheld})
		if !strings.Contains(out.String(), "Commands that would be refused now:\n"+line) {
			t.Errorf("session %q printed no withheld command:\n%s", id, out.String())
		}
		out.Reset()
		printNightSessionStateDetail(&out, nightSessionStateWire{ID: id})
		if strings.Contains(out.String(), "refused") {
			t.Errorf("session %q with nothing withheld printed a refusal heading:\n%s", id, out.String())
		}
	}
}
