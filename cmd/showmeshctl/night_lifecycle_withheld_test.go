package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNightSessionDetailPrintsWithheldCommands(t *testing.T) {
	withheld := []nightWithheldCommandWire{{Command: "start-night", WithheldReason: "A weather delay is active. Press Resume on the weather delay banner to end it."}}
	const line = "  - start-night: A weather delay is active. Press Resume on the weather delay banner to end it.\n"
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

func TestNightCommandJSONKeepsAnEmptyWithheldList(t *testing.T) {
	for body, want := range map[string]bool{
		`{"session":{"withheldCommands":[]}}`: true,
		`{"session":{}}`:                      false,
	} {
		var resp nightCommandResponseWire
		if err := json.Unmarshal([]byte(body), &resp); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := printJSON(&out, resp); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), `"withheldCommands": []`); got != want || strings.Contains(out.String(), "withheldCommands") != want {
			t.Errorf("%s printed the list = %v, want %v:\n%s", body, got, want, out.String())
		}
	}
}
