//go:build cgo

package gstengine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// branchForSource must not hold e.mu across obj.GetParent, a cgo walk of any depth that would block other
// engine calls. Checked in source (no deferred Unlock): a slow-walk test crashes the test binary.
func TestBranchForSourceNeverHoldsTheLockAcrossGetParent(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "engine_cgo.go", nil, 0)
	if err != nil {
		t.Fatalf("parsing engine_cgo.go: %v", err)
	}

	var fn *ast.FuncDecl
	ast.Inspect(f, func(n ast.Node) bool {
		d, ok := n.(*ast.FuncDecl)
		if ok && d.Name.Name == "branchForSource" {
			fn = d
			return false
		}
		return true
	})
	if fn == nil {
		t.Fatal("could not find func (e *Engine) branchForSource in engine_cgo.go")
	}

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		d, ok := n.(*ast.DeferStmt)
		if !ok {
			return true
		}
		sel, ok := d.Call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "Unlock" {
			t.Fatalf("%s: branchForSource defers e.mu.Unlock, which holds the lock for the function's entire "+
				"lifetime — including the obj.GetParent() walk, a cgo call that can run arbitrarily long. Lock "+
				"and unlock e.mu individually around each map read instead.", fset.Position(d.Pos()))
		}
		return true
	})
}
