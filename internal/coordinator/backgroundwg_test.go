package coordinator

import (
	"go/ast"
	"go/token"
	"strconv"
	"testing"
)

// Shutdown can only wait for, and name, what Run starts through
// spawnBackground, so no closure in Run may start a goroutine itself either.
// The HTTP listener is the one exception: stopping the server ends it.
func TestRunStartsNoGoroutineOutsideSpawnBackground(t *testing.T) {
	fset, run := parseRun(t)

	listeners, names := 0, map[string]int{}
	ast.Inspect(run.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			isListener := false
			ast.Inspect(n, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "ListenAndServe" {
					isListener = true
				}
				return true
			})
			if isListener {
				listeners++
			} else {
				t.Errorf("line %d starts a goroutine shutdown does not wait for; use spawnBackground", fset.Position(n.Pos()).Line)
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Go" || sel.Sel.Name == "AfterFunc") {
				t.Errorf("line %d starts a goroutine with %s that shutdown does not wait for; use spawnBackground", fset.Position(n.Pos()).Line, sel.Sel.Name)
			}
			id, ok := n.Fun.(*ast.Ident)
			if !ok || id.Name != "spawnBackground" {
				return true
			}
			line := fset.Position(n.Pos()).Line
			lit, ok := n.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("line %d does not name its background task with a string", line)
				return true
			}
			name, _ := strconv.Unquote(lit.Value)
			if first, used := names[name]; name == "" || used {
				t.Errorf("line %d names its background task %q, which is empty or already used at line %d", line, name, first)
			}
			names[name] = line
		}
		return true
	})
	if listeners != 1 {
		t.Errorf("found %d HTTP listener goroutines, want 1", listeners)
	}
	if len(names) < 11 {
		t.Errorf("found %d named background tasks in Run, want at least 11", len(names))
	}
}
