package fppcommand

import "errors"

// ErrPluginRouteMissing means a ShowMesh plugin route answered 404: the
// plugin is not loaded, or is too old to have the route.
var ErrPluginRouteMissing = errors.New("fppcommand: the ShowMesh plugin route is not there (http status 404)")
