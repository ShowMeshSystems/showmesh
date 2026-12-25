package versions

import (
	"strconv"
	"time"

	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// SignalPluginVersion is an FPP plugin's own release number, without a
// leading "v", or "dev".
const SignalPluginVersion observation.SignalID = "fpp.plugin.version"

// CurrentPluginVersion returns the version in obs when a plugin reported one
// and that report is still current.
func CurrentPluginVersion(obs []observation.Observation, now time.Time) (string, bool) {
	for _, o := range obs {
		if o.Signal != SignalPluginVersion || o.StateAt(now) != observation.StateCurrent {
			continue
		}
		v, ok := o.Value.(string)
		return v, ok
	}
	return "", false
}

// MinPluginVersion is the oldest FPP plugin this coordinator works with. Its
// major number is the season. docs/RELEASING.md says when it is raised.
const MinPluginVersion = "0.6.0"

// PluginVersion is one player and the version its plugin last reported.
type PluginVersion struct {
	PlayerID, Version string
}

// PluginWarning is the operator's one line for a plugin that is too old or
// from another season, or "" for any other. A version that cannot be read as
// a release number, such as "dev", is not judged.
func PluginWarning(playerID, pluginVersion string) string {
	if w := PluginWarnings([]PluginVersion{{playerID, pluginVersion}}); len(w) > 0 {
		return w[0]
	}
	return ""
}

// PluginVersionChecked reports whether pluginVersion is a release number
// that [PluginWarning] can judge.
func PluginVersionChecked(pluginVersion string) bool {
	_, ok := parse(pluginVersion)
	return ok
}

// PluginWarnings is [PluginWarning] for many players: one line per version
// that is not accepted, naming every player on it.
func PluginWarnings(players []PluginVersion) []string {
	oldest, _ := parse(MinPluginVersion)
	byVersion := map[string][]string{}
	otherSeason := map[string]bool{}
	var order []string
	for _, p := range players {
		have, ok := parse(p.Version)
		if !ok || (have.major == oldest.major && compare(have, oldest) >= 0) {
			continue
		}
		v := normalize(p.Version)
		if _, seen := byVersion[v]; !seen {
			order = append(order, v)
		}
		byVersion[v] = append(byVersion[v], p.PlayerID)
		otherSeason[v] = have.major != oldest.major
	}
	warnings := make([]string, 0, len(order))
	for _, v := range order {
		ids := byVersion[v]
		subject, verb, target := "Player "+ids[0], "runs", "it"
		switch {
		case len(ids) == 2:
			subject, verb, target = "Players "+ids[0]+" and "+ids[1], "run", "them"
		case len(ids) > 2:
			subject, verb, target = strconv.Itoa(len(ids))+" players", "run", "them"
		}
		fact := subject + " " + verb + " FPP plugin " + v
		if otherSeason[v] {
			warnings = append(warnings, fact+" from another season. Install "+MinPluginVersion+" or a newer "+
				strconv.Itoa(oldest.major)+".x plugin on "+target+".")
			continue
		}
		warnings = append(warnings, fact+". Install "+MinPluginVersion+" or newer on "+target+".")
	}
	return warnings
}
