package fppcommand

import (
	"errors"
	"net/http"
)

// ErrPluginRouteMissing means a ShowMesh plugin route answered 404 or 410: the
// plugin is not loaded, was unloaded, or is too old to have the route.
var ErrPluginRouteMissing = errors.New("fppcommand: the ShowMesh plugin route is not there (http status 404 or 410)")

func pluginRouteGone(status int) bool {
	return status == http.StatusNotFound || status == http.StatusGone
}
