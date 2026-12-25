package api

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/versions"
	"github.com/showmeshsystems/showmesh/internal/version"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// ReleaseChecker returns the cached newest-release answer without waiting on
// the network, and takes new settings for the running check.
type ReleaseChecker interface {
	Status() versions.Status
	SetSettings(versions.Settings)
}

const (
	nodeVersionNotReportedReason = "This node has not reported a version yet."
	pluginVersionUnreadReason    = "This player's plugin version has not been read yet. Check that the player is on."
	pluginVersionUncheckedReason = "This version is not a release number, so it was not checked."
)

// handleSystemVersions serves GET /api/v1/system/versions.
func (h *handlers) handleSystemVersions(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	nodeViews, err := h.deps.Nodes.Snapshot(r.Context(), now)
	if err != nil {
		h.writeInternalError(w, now, "list nodes", err)
		return
	}
	declByNodeID, _, err := fetchDeclarationContext(r.Context(), h.deps.Discovery)
	if err != nil {
		h.writeInternalError(w, now, "fetch node declarations", err)
		return
	}
	nodeViews = mergeDeclaredOnlyNodes(nodeViews, declByNodeID)
	fppViews, err := h.deps.FPP.ListInstances(r.Context())
	if err != nil {
		h.writeInternalError(w, now, "list fpp instances", err)
		return
	}

	nodes := make([]v1.SystemComponentVersion, 0, len(nodeViews))
	for _, nv := range nodeViews {
		c := v1.SystemComponentVersion{ID: nv.NodeID}
		if nv.Hello == nil || nv.Hello.AgentVersion == "" {
			c.Reason = strPtr(nodeVersionNotReportedReason)
		} else {
			c.Version = strPtr(nv.Hello.AgentVersion)
			if warning := versions.NodeWarning(nv.NodeID, nv.Hello.AgentVersion, version.Version); warning != "" {
				c.Mismatch, c.Warning = true, strPtr(warning)
			}
		}
		nodes = append(nodes, c)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })

	plugins := make([]v1.SystemComponentVersion, 0, len(fppViews))
	for _, fv := range fppViews {
		plugins = append(plugins, pluginComponentVersion(fv, now))
	}
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].ID < plugins[j].ID })

	var status versions.Status
	if h.deps.Releases != nil {
		status = h.deps.Releases.Status()
	}
	jsonWrite(w, v1.SystemVersionsResponse{
		ServerTime:  formatTime(now),
		Coordinator: v1.SystemCoordinatorVersion{Version: version.Version},
		Nodes:       nodes,
		Plugins:     plugins,
		Release:     mapSystemRelease(status, version.Version),
	})
}

// pluginComponentVersion shows a plugin's version only while its last read is current.
func pluginComponentVersion(fv FPPInstanceView, now time.Time) v1.SystemComponentVersion {
	c := v1.SystemComponentVersion{ID: fv.InstanceID, Reason: strPtr(pluginVersionUnreadReason)}
	resolved := ResolveObservations(fv.Observations)
	if v, ok := versions.CurrentPluginVersion(resolved, now); ok {
		c.Version, c.Reason = strPtr(v), nil
		if !versions.PluginVersionChecked(v) {
			c.Reason = strPtr(pluginVersionUncheckedReason)
		}
		if warning := versions.PluginWarning(fv.InstanceID, v); warning != "" {
			c.Mismatch, c.Warning = true, strPtr(warning)
		}
		return c
	}
	for _, o := range resolved {
		if o.Signal != versions.SignalPluginVersion {
			continue
		}
		switch {
		case o.StateAt(now) == observation.StateStale && o.ObservedAt != nil:
			c.Reason = strPtr("This player's plugin version was last read " + ageWords(now.Sub(*o.ObservedAt)) +
				" ago. Check that the player is on.")
		case o.Reason != "":
			c.Reason = strPtr(o.Reason)
		}
	}
	return c
}

// ageWords renders an age in its largest whole unit.
func ageWords(d time.Duration) string {
	n, unit := int(d/time.Second), "second"
	switch {
	case d >= 48*time.Hour:
		n, unit = int(d/(24*time.Hour)), "day"
	case d >= 2*time.Hour:
		n, unit = int(d/time.Hour), "hour"
	case d >= 2*time.Minute:
		n, unit = int(d/time.Minute), "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return strconv.Itoa(n) + " " + unit
}

func mapSystemRelease(s versions.Status, current string) v1.SystemRelease {
	out := v1.SystemRelease{CheckEnabled: s.Enabled, CheckIntervalSeconds: int64(s.Interval / time.Second)}
	if s.Problem != "" {
		out.Problem = strPtr(s.Problem)
	}
	if s.Release == nil {
		return out
	}
	out.CheckedAt = strPtr(formatTime(s.CheckedAt))
	out.Tag = strPtr(s.Release.Tag)
	if !s.Release.PublishedAt.IsZero() {
		out.PublishedAt = strPtr(formatTime(s.Release.PublishedAt))
	}
	out.InstallCommand = strPtr(versions.InstallCommand(s.Release.Tag))
	out.Available = versions.Newer(s.Release.Tag, current)
	return out
}
