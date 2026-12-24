package config

import (
	"strings"
	"testing"
)

func TestEncodeDecodeFPPMQTTPayloadRoundTrip(t *testing.T) {
	cfg := FPPMQTTConfig{
		BrokerURL: "tcp://broker:1883", Username: "showmesh",
		TopicPrefix: "falcon/player", Hosts: map[string]string{"player-01": "FPP-Player"},
	}
	raw, err := EncodeFPPMQTTPayload(cfg, true)
	if err != nil {
		t.Fatalf("EncodeFPPMQTTPayload: %v", err)
	}
	got, passwordSet, err := DecodeFPPMQTTPayload(raw)
	if err != nil {
		t.Fatalf("DecodeFPPMQTTPayload: %v", err)
	}
	if !FPPMQTTConfigEqual(got, cfg) {
		t.Errorf("round trip = %+v, want %+v", got, cfg)
	}
	if !passwordSet {
		t.Errorf("passwordSet = false, want true")
	}
}

func TestEncodeFPPMQTTPayloadNeverNullHosts(t *testing.T) {
	raw, err := EncodeFPPMQTTPayload(FPPMQTTConfig{}, false)
	if err != nil {
		t.Fatalf("EncodeFPPMQTTPayload: %v", err)
	}
	cfg, passwordSet, err := DecodeFPPMQTTPayload(raw)
	if err != nil {
		t.Fatalf("DecodeFPPMQTTPayload: %v", err)
	}
	if cfg.Hosts == nil {
		t.Errorf("decoded Hosts = nil, want a non-nil empty map")
	}
	if passwordSet {
		t.Errorf("passwordSet = true, want false")
	}
}

func TestFPPMQTTConfigEqual(t *testing.T) {
	a := FPPMQTTConfig{BrokerURL: "tcp://b:1883", Username: "u", TopicPrefix: "p", Hosts: map[string]string{"x": "y"}}
	b := FPPMQTTConfig{BrokerURL: "tcp://b:1883", Username: "u", TopicPrefix: "p", Hosts: map[string]string{"x": "y"}}
	if !FPPMQTTConfigEqual(a, b) {
		t.Errorf("identical configs reported unequal")
	}
	c := b
	c.Username = "different"
	if FPPMQTTConfigEqual(a, c) {
		t.Errorf("differing username reported equal")
	}
	d := b
	d.Hosts = map[string]string{"x": "different"}
	if FPPMQTTConfigEqual(a, d) {
		t.Errorf("differing host value reported equal")
	}
	e := b
	e.Hosts = map[string]string{"other": "y"}
	if FPPMQTTConfigEqual(a, e) {
		t.Errorf("differing host key reported equal")
	}
}

func TestValidateFPPMQTTConfigKindAcceptsBrokerWithNoHosts(t *testing.T) {
	cfg := FPPMQTTConfig{BrokerURL: "tcp://broker:1883"}
	if err := ValidateFPPMQTTConfigKind(cfg, nil); err != nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: a broker saved before any FPP player is mapped must be accepted, got %v", err)
	}
}

func TestValidateFPPMQTTConfigKindRejectsUserinfo(t *testing.T) {
	cfg := FPPMQTTConfig{
		BrokerURL: "tcp://user:pass@broker:1883",
		Hosts:     map[string]string{"player-01": "FPP-Player"},
	}
	if err := ValidateFPPMQTTConfigKind(cfg, nil); err == nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: want an error for userinfo embedded in the broker URL")
	}
}

func TestValidateFPPMQTTConfigKindRejectsHostIDNotInFPPEndpoints(t *testing.T) {
	cfg := FPPMQTTConfig{
		BrokerURL: "tcp://broker:1883",
		Hosts:     map[string]string{"player-01": "FPP-Player"},
	}
	if err := ValidateFPPMQTTConfigKind(cfg, nil); err == nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: want an error when the host id is not a configured fpp.endpoints id")
	}
	if err := ValidateFPPMQTTConfigKind(cfg, []FPPEndpoint{{ID: "player-01", URL: "http://player-01"}}); err != nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: unexpected error once the host id is a configured fpp.endpoints id: %v", err)
	}
}

func TestValidateFPPMQTTConfigKindRejectsDuplicateHostName(t *testing.T) {
	cfg := FPPMQTTConfig{
		Hosts: map[string]string{"player-01": "FPP-Player", "player-02": "FPP-Player"},
	}
	if err := ValidateFPPMQTTConfigKind(cfg, nil); err == nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: want an error when two instance ids share one HostName")
	}
}

func TestValidateFPPMQTTConfigKindAllowsUnconfigured(t *testing.T) {
	if err := ValidateFPPMQTTConfigKind(FPPMQTTConfig{}, nil); err != nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: unexpected error for a fully empty (unconfigured) payload: %v", err)
	}
}

// An unmatched host id reaches the operator raw through the config write
// surface, so it names the remedy and no environment variable.
func TestValidateFPPMQTTConfigKindHostIDNotInFPPEndpointsNamesTheRemedy(t *testing.T) {
	cfg := FPPMQTTConfig{
		BrokerURL: "tcp://broker:1883",
		Hosts:     map[string]string{"fpp1": "fpp-one"},
	}
	err := ValidateFPPMQTTConfigKind(cfg, nil)
	if err == nil {
		t.Fatalf("ValidateFPPMQTTConfigKind: want an error for host id %q with no configured fpp.endpoints", "fpp1")
	}
	got := err.Error()
	if !containsAll(got, `"fpp1"`, "not a configured FPP endpoint", "Add the endpoint or remove the host") {
		t.Errorf("error = %q, want the unmatched id, the fact and the remedy", got)
	}
	if strings.Contains(got, "SHOWMESH_") {
		t.Errorf("error = %q, must not name an environment variable", got)
	}
}

func TestValidateFPPMQTTConfigKindRefusesACapitalizedID(t *testing.T) {
	const base = `FPP id "FPP-Main" can use only lowercase letters, numbers and hyphens. Use "fpp-main" and keep any capitals in the host name.`
	for _, hostName := range []string{"FPP-Main", "fpp-main"} {
		err := ValidateFPPMQTTConfigKind(FPPMQTTConfig{Hosts: map[string]string{"FPP-Main": hostName}}, nil)
		want := base
		if err == nil || err.Error() != want {
			t.Errorf("host name %q: error = %v, want %q", hostName, err, want)
		}
	}

	_, err := parseFPPMQTTHosts("FPP-Main=FPP-Main")
	want := "SHOWMESH_FPP_MQTT_HOSTS: " + base
	if err == nil || err.Error() != want {
		t.Errorf("environment: error = %v, want %q", err, want)
	}
}

func TestValidateFPPMQTTHostIDKeepsTwoSentences(t *testing.T) {
	const tail = " keep any capitals in the host name."
	cases := []struct {
		id   string
		used map[string]bool
		want string
	}{
		{"---", nil, `FPP id "---" must start and end with a letter or number and be 64 characters or fewer. Keep any capitals in the host name.`},
		{"enroll", nil, `FPP id "enroll" is reserved by ShowMesh. Use a different id and` + tail},
		{"FPP-Main", map[string]bool{"fpp-main": true}, `FPP id "FPP-Main" can use only lowercase letters, numbers and hyphens. "fpp-main" is already used, so choose another id and` + tail},
	}
	for _, tc := range cases {
		err := validateFPPMQTTHostID(tc.id, "FPP-Main", tc.used)
		if err == nil || err.Error() != tc.want {
			t.Errorf("id %q: error = %v, want %q", tc.id, err, tc.want)
		}
	}
}
