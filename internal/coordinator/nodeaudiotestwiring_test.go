package coordinator

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// A node that was unreachable when a night opened keeps playing its audio
// test unless Run passes that node's hello on to the API, and unless the API
// is there to receive it.
func TestRunPassesNodeHellosToTheAudioTestStop(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "coordinator.go", nil, 0)
	if err != nil {
		t.Fatalf("parse coordinator.go: %v", err)
	}
	calls := func(root ast.Node) map[string]bool {
		found := map[string]bool{}
		ast.Inspect(root, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				found[types.ExprString(call)] = true
			}
			return true
		})
		return found
	}
	var onHello ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == 1 && types.ExprString(a.Lhs[0]) == "onHello" {
			onHello = a.Rhs[0]
		}
		return true
	})
	if onHello == nil {
		t.Fatal("coordinator.go no longer assigns onHello")
	}
	inHello := calls(onHello)
	for _, call := range []string{"helloAPI.Load()", "a.NodeHello(ctx, nodeID)"} {
		if !inHello[call] {
			t.Errorf("onHello does not call %s", call)
		}
	}
	inRun := calls(file)
	for _, call := range []string{"inventory.WithOnHello(onHello)", "helloAPI.Store(apiInst)", "inventory.WithAudioSink(audioReports)", "a.NodeAudioReport(ctx, nodeID)",
		"api.ReconcileStrandedNodeAudioTestStops(ctx, apiDeps, time.Now, logger)", "apiInst.StopNodeAudioTestsIfClosed(ctx)"} {
		if !inRun[call] {
			t.Errorf("coordinator.go does not call %s", call)
		}
	}
}
