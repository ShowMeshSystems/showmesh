package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/copycheck"
)

var citationPattern = regexp.MustCompile(
	`(?i)\bADR[- ]?\d+|\bRES-\d+|-SPEC\b|\bsection\s+\d|\bdecision\s+\d|\.md\b|` +
		`\b(docs|cmd|internal|pkg|api|deploy|bench|scripts|test|ui)/[\w.-]`,
)

// "principal" and "revision" are command and flag names, so they are allowed.
var bannedPattern = func() *regexp.Regexp {
	var words []string
	for _, w := range copycheck.BannedWords {
		if !slices.Contains([]string{"principal", "revision"}, w) {
			words = append(words, regexp.QuoteMeta(w))
		}
	}
	return regexp.MustCompile(`(?i)\b(` + strings.Join(words, "|") + `)\b`)
}()

// The old message style, "issue-token: ...". main.go's healthcheck lines keep it.
var commandPrefixPattern = regexp.MustCompile(`^[a-z-]+: `)

// badCopy returns the offending fragment of each string literal in src.
// Import paths are not text anyone reads, so they are skipped.
func badCopy(t *testing.T, filename string, src any) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		t.Fatalf("parsing %s: %v", filename, err)
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		if _, ok := n.(*ast.ImportSpec); ok {
			return false
		}
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("unquoting %s: %v", lit.Value, err)
		}
		patterns := []*regexp.Regexp{citationPattern, bannedPattern}
		if filename == "subcommands.go" {
			patterns = append(patterns, commandPrefixPattern)
		}
		for _, p := range patterns {
			if m := p.FindString(value); m != "" {
				found = append(found, fset.Position(lit.Pos()).String()+": "+strconv.Quote(m)+" in "+lit.Value)
			}
		}
		return true
	})
	return found
}

func TestOperatorStringsCarryNoCitationOrBannedWord(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("reading package directory: %v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		for _, bad := range badCopy(t, name, nil) {
			t.Error(bad)
		}
	}
}

func TestCopyGuardRejects(t *testing.T) {
	for _, text := range []string{
		"see ADR-012", "RES-004", "read docs/build/BUILD-LOG.md", "internal/coordinator/store",
		"section 5", "decision 9", "STEP-9-SPEC", "the epoch moved",
	} {
		if got := badCopy(t, "x.go", "package x\nvar s = "+strconv.Quote(text)); len(got) == 0 {
			t.Errorf("%q passed the guard", text)
		}
	}
	if got := badCopy(t, "x.go", "package x\nvar s = \"principal revision\""); len(got) != 0 {
		t.Errorf("exempt words were rejected: %v", got)
	}
}

func TestCopyGuardRejectsACommandPrefixInSubcommandsOnly(t *testing.T) {
	src := "package x\nvar s = \"issue-token: %v\""
	if got := badCopy(t, "subcommands.go", src); len(got) == 0 {
		t.Error("a command-name prefix passed the guard")
	}
	if got := badCopy(t, "main.go", src); len(got) != 0 {
		t.Errorf("main.go was checked for prefixes: %v", got)
	}
}
