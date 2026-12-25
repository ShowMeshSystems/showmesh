package main

import "testing"

// TestExitCodeForProblemConflict: these endpoints' 409s map to exitConflict, by problem type or by
// status fallback, never exitAPIError, so a script can tell a deliberate refusal from a broken
// coordinator.
func TestExitCodeForProblemConflict(t *testing.T) {
	t.Run("by recognized type", func(t *testing.T) {
		p := &problem{Type: problemConflict, Title: "Start Playlist refused", Status: 409}
		got := exitCodeForProblem(409, p)
		if got != exitConflict {
			t.Errorf("exitCodeForProblem(409, conflict) = %d, want exitConflict (%d)", got, exitConflict)
		}
		if got == exitAPIError {
			t.Fatal("a deliberate 409 conflict must not collapse into exitAPIError (6), the generic \"coordinator " +
				"returned some other error\" code — a script cannot tell a refusal apart from a malfunction that way")
		}
	})

	// problemFPPStartPlaylistBusy lands on exitConflict by its own case, not only the
	// status fallback.
	t.Run("by recognized type (fpp-start-playlist-busy)", func(t *testing.T) {
		p := &problem{Type: problemFPPStartPlaylistBusy, Title: "Start Playlist refused: a different playlist is currently playing", Status: 409}
		got := exitCodeForProblem(409, p)
		if got != exitConflict {
			t.Errorf("exitCodeForProblem(409, fpp-start-playlist-busy) = %d, want exitConflict (%d)", got, exitConflict)
		}
	})

	t.Run("via status fallback when type is unrecognized", func(t *testing.T) {
		// contract §6.2 additive tolerance: an older build of this CLI
		// talking to a newer coordinator must still classify a 409 it does
		// not recognize the type URI for, exactly like the existing
		// forbidden/rate-limited fallback tests do.
		got := exitCodeForProblem(409, nil)
		if got != exitConflict {
			t.Errorf("exitCodeForProblem(409, nil) = %d, want exitConflict (%d) via status fallback", got, exitConflict)
		}
	})
}
