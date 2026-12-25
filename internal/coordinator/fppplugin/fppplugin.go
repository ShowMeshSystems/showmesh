// Package fppplugin holds the operator text for a ShowMesh plugin route an
// FPP player does not answer. It does no I/O, so read-only collectors can use it.
package fppplugin

// Missing is the text for a 404 or 410 from a plugin route. A 404 cannot tell
// an unloaded plugin from one too old for the route, so the text covers both.
func Missing(consequence, player string) string {
	return consequence + " because the ShowMesh plugin on " + player +
		" is not loaded or is too old. Install or reinstall it in FPP's Plugin Manager."
}
