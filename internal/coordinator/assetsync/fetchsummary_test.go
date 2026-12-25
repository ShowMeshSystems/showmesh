package assetsync

import (
	"testing"

	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

func TestFetchFailureSummaryNamesTheFileAndTheNode(t *testing.T) {
	for _, tc := range []struct{ outcome, reason, want string }{
		{mqttproto.OutcomeFailed, "The disk is full.", "The file a.fseq was not copied to node n1: The disk is full."},
		{mqttproto.OutcomeRefused, "It is busy.", "Node n1 refused the file a.fseq: It is busy."},
		{mqttproto.OutcomeUnconfirmed, "", "The file a.fseq was sent to node n1, but the copy was not confirmed."},
	} {
		if got := fetchFailureSummary("n1", "a.fseq", tc.outcome, tc.reason); got != tc.want {
			t.Errorf("%s: summary = %q, want %q", tc.outcome, got, tc.want)
		}
	}
}
