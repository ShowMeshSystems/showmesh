package config

import (
	"strings"
	"testing"
)

func TestEncodeFPPEndpointsPayloadRoundTrips(t *testing.T) {
	in := []FPPEndpoint{{ID: "player-01", URL: "http://10.0.1.20"}, {ID: "shed", URL: "http://10.0.1.21"}}

	raw, err := EncodeFPPEndpointsPayload(in)
	if err != nil {
		t.Fatalf("EncodeFPPEndpointsPayload() error = %v", err)
	}

	got, err := DecodeFPPEndpointsPayload(raw)
	if err != nil {
		t.Fatalf("DecodeFPPEndpointsPayload() error = %v", err)
	}
	if !FPPEndpointsEqual(got, in) {
		t.Errorf("round trip = %+v, want %+v", got, in)
	}
}

// TestEncodeFPPEndpointsPayloadNilBecomesEmptyArray proves a nil input
// slice never encodes as JSON `null` — the exact "null is not an absent
// key" defect class CLAUDE.md's Step 5 lesson names. Before trusting this
// test, EncodeFPPEndpointsPayload's nil guard was removed and the raw
// output confirmed to contain "endpoints":null instead of
// "endpoints":[].
func TestEncodeFPPEndpointsPayloadNilBecomesEmptyArray(t *testing.T) {
	raw, err := EncodeFPPEndpointsPayload(nil)
	if err != nil {
		t.Fatalf("EncodeFPPEndpointsPayload(nil) error = %v", err)
	}
	if raw != `{"endpoints":[]}` {
		t.Errorf("EncodeFPPEndpointsPayload(nil) = %q, want {\"endpoints\":[]}", raw)
	}

	got, err := DecodeFPPEndpointsPayload(raw)
	if err != nil {
		t.Fatalf("DecodeFPPEndpointsPayload() error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("decoded = %+v, want empty, non-nil", got)
	}
}

func TestDecodeFPPEndpointsPayloadRejectsMalformedJSON(t *testing.T) {
	if _, err := DecodeFPPEndpointsPayload("not json"); err == nil {
		t.Fatalf("DecodeFPPEndpointsPayload(%q) error = nil, want an error", "not json")
	}
}

// TestFPPEndpointsEqualIsOrderInsensitive is the exact property BUILD-PLAN
// Step 7 seam A's spec names for the env->store disagreement rule:
// "comparison is over the set of id and url pairs, order-insensitive."
// Before trusting this test, FPPEndpointsEqual's sort step was removed
// (replaced with a positional comparison) and this exact input confirmed
// to report false when it must report true.
func TestFPPEndpointsEqualIsOrderInsensitive(t *testing.T) {
	a := []FPPEndpoint{{ID: "shed", URL: "http://10.0.1.21"}, {ID: "player-01", URL: "http://10.0.1.20"}}
	b := []FPPEndpoint{{ID: "player-01", URL: "http://10.0.1.20"}, {ID: "shed", URL: "http://10.0.1.21"}}

	if !FPPEndpointsEqual(a, b) {
		t.Errorf("FPPEndpointsEqual(%+v, %+v) = false, want true (same set, different order)", a, b)
	}
}

func TestFPPEndpointsEqualDetectsADifferentURL(t *testing.T) {
	a := []FPPEndpoint{{ID: "shed", URL: "http://10.0.1.21"}}
	b := []FPPEndpoint{{ID: "shed", URL: "http://10.0.1.99"}}

	if FPPEndpointsEqual(a, b) {
		t.Errorf("FPPEndpointsEqual(%+v, %+v) = true, want false (different url for the same id)", a, b)
	}
}

func TestFPPEndpointsEqualDetectsADifferentLength(t *testing.T) {
	a := []FPPEndpoint{{ID: "shed", URL: "http://10.0.1.21"}}
	b := []FPPEndpoint{{ID: "shed", URL: "http://10.0.1.21"}, {ID: "player-01", URL: "http://10.0.1.20"}}

	if FPPEndpointsEqual(a, b) {
		t.Errorf("FPPEndpointsEqual(%+v, %+v) = true, want false (different length)", a, b)
	}
}

func TestValidateFPPEndpointsExportedMatchesInternalValidation(t *testing.T) {
	valid := []FPPEndpoint{{ID: "player-01", URL: "http://10.0.1.20"}}
	if err := ValidateFPPEndpoints(valid); err != nil {
		t.Errorf("ValidateFPPEndpoints(%+v) error = %v, want nil", valid, err)
	}

	invalid := []FPPEndpoint{{ID: "player-01", URL: "not a url"}}
	if err := ValidateFPPEndpoints(invalid); err == nil {
		t.Errorf("ValidateFPPEndpoints(%+v) error = nil, want an error for a malformed URL", invalid)
	}
}

// TestValidateFPPEndpointsNamesTheKindNotTheEnvVar pins ADR-039's fix
// (decision 1): [ValidateFPPEndpoints] backs both LoadConfig's env parse
// and the store-backed config:write surface (`showmeshctl config set
// --file`, PUT /api/v1/config/fpp.endpoints), so its messages must lead
// with the "fpp.endpoints" kind rather than SHOWMESH_FPP_ENDPOINTS.
// SHOWMESH_FPP_ENDPOINTS is still named, but only after the kind, for a
// coordinator that has not migrated off it.
func TestValidateFPPEndpointsNamesTheKindNotTheEnvVar(t *testing.T) {
	invalid := []FPPEndpoint{{ID: "fpp1", URL: ""}}
	err := ValidateFPPEndpoints(invalid)
	if err == nil {
		t.Fatalf("ValidateFPPEndpoints(%+v) error = nil, want an error for an empty URL", invalid)
	}
	got := err.Error()
	if !strings.HasPrefix(got, "fpp.endpoints") {
		t.Fatalf(`ValidateFPPEndpoints(%+v) error = %q, want it to lead with the "fpp.endpoints" kind`, invalid, got)
	}
	if !containsAll(got, "fpp1", "must use http or https") {
		t.Errorf("ValidateFPPEndpoints(%+v) error = %q, want it to name the instance id and the defect", invalid, got)
	}
	kindIdx := strings.Index(got, "fpp.endpoints")
	envIdx := strings.Index(got, "SHOWMESH_FPP_ENDPOINTS")
	if envIdx < 0 || envIdx < kindIdx {
		t.Errorf("error = %q, want SHOWMESH_FPP_ENDPOINTS to appear only as a trailing hedge after the fpp.endpoints kind", got)
	}
}

func TestValidateFPPEndpointsRefusesAnIDAndSaysWhatToUse(t *testing.T) {
	const chars = " can use only lowercase letters, numbers and hyphens."
	const ends = " must start and end with a letter or number and be 64 characters or fewer."
	long := strings.Repeat("a", 70)
	cases := []struct{ id, want string }{
		{"FPP-Main", `FPP id "FPP-Main"` + chars + ` Use "fpp-main".`},
		{"FPP Main", `FPP id "FPP Main"` + chars + ` Use "fpp-main".`},
		{"fpp_main", `FPP id "fpp_main"` + chars + ` Use "fpp-main".`},
		{"-x-", `FPP id "-x-"` + ends + ` Use "x".`},
		{"---", `FPP id "---"` + ends},
		{"", `FPP id ""` + chars},
		{long, `FPP id "` + long + `"` + ends + ` Use "` + long[:64] + `".`},
		{"enroll", `FPP id "enroll" is reserved by ShowMesh. Use a different id.`},
		{"ENROLL", `FPP id "ENROLL"` + chars},
		{"FPP_MQTT", `FPP id "FPP_MQTT"` + chars},
		{"fpp-main", ""},
		{"a--b", ""},
	}
	for _, tc := range cases {
		err := ValidateFPPEndpoints([]FPPEndpoint{{ID: tc.id, URL: "http://10.0.1.20"}})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("id %q: error = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestValidateFPPEndpointsDoesNotSuggestAnIDInUse(t *testing.T) {
	err := ValidateFPPEndpoints([]FPPEndpoint{
		{ID: "FPP-Main", URL: "http://10.0.1.20"},
		{ID: "fpp-main", URL: "http://10.0.1.21"},
	})
	want := `FPP id "FPP-Main" can use only lowercase letters, numbers and hyphens. "fpp-main" is already used, so choose another id.`
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}
