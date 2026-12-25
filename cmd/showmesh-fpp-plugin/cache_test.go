package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func fixtureMacroConfig(revision int, label string, steps ...configShowMacroStep) showMacroConfigResponse {
	return showMacroConfigResponse{
		Revision: revision,
		Payload:  configShowMacro{Label: label, Steps: steps},
	}
}

// wantNoCacheStatement is the exact no-cache sentence for macroID. Compare for equality:
// a substring check passes if the "none" fallback sentence is substituted for it.
func wantNoCacheStatement(macroID string) string {
	return fmt.Sprintf("Macro %q local policy unknown: no cached definition.", macroID)
}

// TestLocalPolicyStatementNoCache asserts the exact no-cache sentence, so the default
// "nothing runs locally" text cannot be substituted for it (section 8.1).
func TestLocalPolicyStatementNoCache(t *testing.T) {
	dir := t.TempDir()
	got := localPolicyStatement(dir, "unknown-macro", time.Now())
	want := wantNoCacheStatement("unknown-macro")
	if got != want {
		t.Errorf("localPolicyStatement with no cache =\n\t%q\nwant exactly\n\t%q", got, want)
	}
	// Belt-and-braces structural check, independent of the exact wording
	// above: a genuinely cached statement always renders at least one
	// per-step line (see the step loop below, "\n  step %q: ..."),
	// because a cache hit requires entry.Steps to be non-empty. The
	// no-cache branch must never render one, regardless of what prose it
	// uses.
	if strings.Contains(got, "\n  step ") {
		t.Errorf("no-cache statement contains a per-step line, which must never happen with nothing cached: %q", got)
	}
}

func TestUpdateMacroCacheThenLocalPolicyStatement(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 8, 14, 17, 0, 0, 0, time.UTC)
	cfg := fixtureMacroConfig(4, "Begin Set",
		configShowMacroStep{ID: "projectors", LocalFallback: configShowMacroLocalFallback{
			Class: "coordinator-required", Reason: "projector control runs on the coordinator",
		}},
		configShowMacroStep{ID: "start", LocalFallback: configShowMacroLocalFallback{
			Class: "none", Reason: "no local delivery path exists for this step",
		}},
	)
	if err := updateMacroCache(dir, "projectors-on", cfg, now); err != nil {
		t.Fatal(err)
	}

	later := now.Add(90 * time.Minute)
	got := localPolicyStatement(dir, "projectors-on", later)

	if !strings.Contains(got, "Begin Set") {
		t.Errorf("statement does not name the macro's own LABEL (the prose an operator reads, not just its id): %q", got)
	}
	if !strings.Contains(got, "projectors-on") {
		t.Errorf("statement does not name the macro id: %q", got)
	}
	if !strings.Contains(got, "version 4") {
		t.Errorf("statement does not name the cached revision: %q", got)
	}
	if !strings.Contains(got, `"projectors"`) || !strings.Contains(got, "Coordinator execution required") {
		t.Errorf("statement does not describe the coordinator-required step: %q", got)
	}
	if !strings.Contains(got, "projector control runs on the coordinator") {
		t.Errorf("statement does not carry the DEFINITION'S OWN reason text for the coordinator-required step: %q", got)
	}
	if !strings.Contains(got, `"start"`) || !strings.Contains(got, "No local execution") {
		t.Errorf("statement does not describe the none-fallback step: %q", got)
	}
	if !strings.Contains(got, "no local delivery path exists for this step") {
		t.Errorf("statement does not carry the definition's own reason text for the none-fallback step: %q", got)
	}
}

func TestLocalPolicyStatementFallsBackToMacroIDWhenLabelIsEmpty(t *testing.T) {
	// A definition with an empty label (allowed on the wire — ConfigShowMacro
	// requires the key but not a non-empty value) must not render as a
	// literal empty string where the macro's name should read.
	dir := t.TempDir()
	now := time.Now()
	cfg := fixtureMacroConfig(1, "", configShowMacroStep{ID: "s1", LocalFallback: configShowMacroLocalFallback{Class: "silence", Reason: "r"}})
	if err := updateMacroCache(dir, "macro-x", cfg, now); err != nil {
		t.Fatal(err)
	}
	got := localPolicyStatement(dir, "macro-x", now)
	if !strings.Contains(got, "macro-x") {
		t.Errorf("statement should fall back to the macro id when label is empty: %q", got)
	}
}

func TestLocalPolicyStatementDoesNotConfuseDifferentMacros(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	cfg := fixtureMacroConfig(1, "Macro A", configShowMacroStep{ID: "s1", LocalFallback: configShowMacroLocalFallback{Class: "silence", Reason: "r"}})
	if err := updateMacroCache(dir, "macro-a", cfg, now); err != nil {
		t.Fatal(err)
	}

	got := localPolicyStatement(dir, "macro-b", now)
	want := wantNoCacheStatement("macro-b")
	if got != want {
		t.Errorf("statement for uncached macro-b =\n\t%q\nwant exactly\n\t%q (must not leak macro-a's cached policy)", got, want)
	}
}

func TestCachedRevisionFor(t *testing.T) {
	dir := t.TempDir()
	if _, ok := cachedRevisionFor(dir, "macro-a"); ok {
		t.Fatal("expected no cached revision before anything is cached")
	}
	cfg := fixtureMacroConfig(9, "Macro A")
	if err := updateMacroCache(dir, "macro-a", cfg, time.Now()); err != nil {
		t.Fatal(err)
	}
	rev, ok := cachedRevisionFor(dir, "macro-a")
	if !ok || rev != 9 {
		t.Errorf("cachedRevisionFor = (%d, %v), want (9, true)", rev, ok)
	}
	if _, ok := cachedRevisionFor(dir, "macro-b"); ok {
		t.Error("expected no cached revision for a different, never-cached macro id")
	}
}
