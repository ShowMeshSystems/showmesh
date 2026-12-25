package versions

import (
	"reflect"
	"testing"
)

func TestPluginWarning(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"0.5.0", "Player p1 runs FPP plugin 0.5.0. Install 0.6.0 or newer on it."},
		{"0.6.0-rc.1", "Player p1 runs FPP plugin 0.6.0-rc.1. Install 0.6.0 or newer on it."},
		{MinPluginVersion, ""},
		{"v0.6.0", ""},
		{"0.9.4", ""},
		{"0.10.0", ""},
		{"1.0.0", "Player p1 runs FPP plugin 1.0.0 from another season. Install 0.6.0 or a newer 0.x plugin on it."},
		{"dev", ""},
		{"not-a-version", ""},
		{"", ""},
	} {
		if got := PluginWarning("p1", tc.version); got != tc.want {
			t.Errorf("PluginWarning(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestPluginWarningsStatesEachVersionOnce(t *testing.T) {
	got := PluginWarnings([]PluginVersion{{"a", "0.5.0"}, {"b", "0.5.0"}, {"c", "0.6.0"}, {"d", "0.4.0"}})
	want := []string{
		"Players a and b run FPP plugin 0.5.0. Install 0.6.0 or newer on them.",
		"Player d runs FPP plugin 0.4.0. Install 0.6.0 or newer on it.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PluginWarnings = %q, want %q", got, want)
	}
}

func TestPluginVersionCheckedOnlyForReleaseNumbers(t *testing.T) {
	for version, want := range map[string]bool{"0.6.0": true, "0.10.0": true, "dev": false, "garbage": false, "0.6": false} {
		if got := PluginVersionChecked(version); got != want {
			t.Errorf("PluginVersionChecked(%q) = %v, want %v", version, got, want)
		}
	}
}
