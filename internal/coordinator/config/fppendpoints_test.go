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

// [ValidateFPPEndpoints] backs the API write path, so its messages must not
// send the operator to SHOWMESH_FPP_ENDPOINTS.
func TestValidateFPPEndpointsNamesTheKindNotTheEnvVar(t *testing.T) {
	invalid := []FPPEndpoint{{ID: "fpp1", URL: ""}}
	err := ValidateFPPEndpoints(invalid)
	if err == nil {
		t.Fatalf("ValidateFPPEndpoints(%+v) error = nil, want an error for an empty URL", invalid)
	}
	got := err.Error()
	if !containsAll(got, `FPP "fpp1"`, "must start with http:// or https://") {
		t.Errorf("ValidateFPPEndpoints(%+v) error = %q, want it to name the instance id and the defect", invalid, got)
	}
	if strings.Contains(got, "SHOWMESH_FPP_ENDPOINTS") {
		t.Errorf("error = %q, want the API message not to name the environment variable", got)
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
		{"---", `FPP id "---"` + ends + ` Choose another id.`},
		{"", `An FPP id is empty. Enter an id such as "fpp-main".`},
		{long, `FPP id "` + long + `"` + ends + ` Use "` + long[:64] + `".`},
		{"enroll", `FPP id "enroll" is reserved by ShowMesh. Use a different id.`},
		{"ENROLL", `FPP id "ENROLL"` + chars + ` Choose another id.`},
		{"FPP_MQTT", `FPP id "FPP_MQTT"` + chars + ` Choose another id.`},
		{strings.Repeat("A", 70), `FPP id "` + strings.Repeat("A", 70) + `" can use only lowercase letters, numbers and hyphens, up to 64 characters. Use "` + long[:64] + `".`},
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

func TestValidateFPPEndpointsMessages(t *testing.T) {
	ep := func(id, url string) FPPEndpoint { return FPPEndpoint{ID: id, URL: url} }
	cases := []struct {
		endpoints []FPPEndpoint
		want      string
	}{
		{[]FPPEndpoint{ep("fpp-mqtt", "http://10.0.1.20")}, `FPP id "fpp-mqtt" is reserved by ShowMesh. Use a different id.`},
		{[]FPPEndpoint{ep("a", "http://10.0.1.20"), ep("a", "http://10.0.1.21")}, `FPP id "a" is used by more than one player. Give each player its own id.`},
		{[]FPPEndpoint{ep("a", "http://user:hunter2@10.0.1.20/%zz")}, `The URL for FPP "a" is not valid. Enter one like http://10.0.1.20.`},
		{[]FPPEndpoint{ep("a", "ftp://user:hunter2@10.0.1.20")}, `The URL for FPP "a" must start with http:// or https://. Enter one like http://10.0.1.20.`},
		{[]FPPEndpoint{ep("a", "http://")}, `The URL for FPP "a" has no address. Enter one like http://10.0.1.20.`},
		{[]FPPEndpoint{ep("a", "http://user:hunter2@10.0.1.20")}, `The URL for FPP "a" contains a login. Remove the user name and password.`},
	}
	for _, tc := range cases {
		err := ValidateFPPEndpoints(tc.endpoints)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%v: error = %v, want %q", tc.endpoints, err, tc.want)
		}
	}
}

func TestValidateFPPEndpointsNeverRepeatsAURLPassword(t *testing.T) {
	for _, raw := range []string{
		"http://user:hunter2@10.0.1.20/%zz",
		"http://user:hunter2@[::1",
		"user:hunter2@10.0.1.20",
		"ftp://user:hunter2@10.0.1.20",
		"http://user:hunter2@",
		"http://user:hunter2@10.0.1.20",
	} {
		err := ValidateFPPEndpoints([]FPPEndpoint{{ID: "a", URL: raw}})
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("url %q: error = %v, want a refusal without the password", raw, err)
		}
	}
}
