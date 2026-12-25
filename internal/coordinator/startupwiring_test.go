package coordinator

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/api"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
)

func parseRun(t *testing.T) (*token.FileSet, *ast.FuncDecl) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "coordinator.go", nil, 0)
	if err != nil {
		t.Fatalf("parse coordinator.go: %v", err)
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "Run" {
			return fset, fn
		}
	}
	t.Fatal("could not find func Run in coordinator.go")
	return nil, nil
}

// A closure in Run may already be running on a broker goroutine, so Run must
// not assign a variable, or a field of one, after a closure that uses it.
func TestRunDoesNotAssignAVariableAfterAClosureCapturesIt(t *testing.T) {
	fset, run := parseRun(t)

	var closures []*ast.FuncLit
	ast.Inspect(run.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			closures = append(closures, lit)
		}
		return true
	})
	if len(closures) == 0 {
		t.Fatal("found no closures in Run; this test no longer checks anything")
	}

	uses := func(lit *ast.FuncLit, target *ast.Ident) bool {
		found := false
		ast.Inspect(lit.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Obj != nil && id.Obj == target.Obj {
				found = true
			}
			return !found
		})
		return found
	}
	ast.Inspect(run.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range assign.Lhs {
			if field, ok := lhs.(*ast.SelectorExpr); ok {
				lhs = field.X
			}
			id, ok := lhs.(*ast.Ident)
			if !ok || id.Obj == nil {
				continue
			}
			for _, lit := range closures {
				if lit.End() < assign.Pos() && uses(lit, id) {
					t.Errorf("line %d assigns %s after the closure at line %d captured it; use lateRef",
						fset.Position(assign.Pos()).Line, id.Name, fset.Position(lit.Pos()).Line)
				}
			}
		}
		return true
	})
}

// Shutdown waits only for goroutines started through spawnBackground. The HTTP
// listener is the one exception: srv.Shutdown ends it.
func TestRunStartsEveryLoopThroughSpawnBackground(t *testing.T) {
	fset, run := parseRun(t)

	called := func(n ast.Node) map[string]int {
		names := map[string]int{}
		ast.Inspect(n, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				switch fn := call.Fun.(type) {
				case *ast.Ident:
					names[fn.Name]++
				case *ast.SelectorExpr:
					names[fn.Sel.Name]++
				}
			}
			return true
		})
		return names
	}

	joined := map[string]int{}
	ast.Inspect(run.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.GoStmt:
			if called(n)["ListenAndServe"] == 0 {
				t.Errorf("line %d starts a goroutine shutdown does not wait for; use spawnBackground", fset.Position(n.Pos()).Line)
			}
			return false
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "spawnBackground" {
				for name, count := range called(n.Args[0]) {
					joined[name] += count
				}
				return false
			}
		}
		return true
	})
	for name, want := range map[string]int{
		"RunActionInvokeReconciliationLoop":  1,
		"RunResyncRequestReconciliationLoop": 1,
		"reconcileFPPCollectors":             2,
	} {
		if joined[name] != want {
			t.Errorf("%s is started through spawnBackground %d time(s), want %d", name, joined[name], want)
		}
	}
}

// stuckFPPEndpoints answers the seeding read, then holds the next one until
// its context ends, like a store read that never completes.
type stuckFPPEndpoints struct {
	mu    sync.Mutex
	reads int
	stuck chan struct{}
}

func (s *stuckFPPEndpoints) Current(ctx context.Context) []config.FPPEndpoint {
	s.mu.Lock()
	s.reads++
	read := s.reads
	s.mu.Unlock()
	if read == 1 {
		return nil
	}
	if read == 2 {
		close(s.stuck)
	}
	<-ctx.Done()
	return nil
}

func TestReconciliationLoopsReturnWhenTheirContextEnds(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	st, _ := newTestConfigSyncDeps(t)
	deps := api.Dependencies{Commands: st}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	source := &stuckFPPEndpoints{stuck: make(chan struct{})}
	loops := map[string]func(){
		"action invocations": func() { api.RunActionInvokeReconciliationLoop(ctx, deps, time.Now, logger) },
		"re-sync requests":   func() { api.RunResyncRequestReconciliationLoop(ctx, deps, time.Now, logger) },
		"fpp collectors, during a pass": func() {
			reconcileFPPCollectors(ctx, collector.NewRunner(discardSink{}, logger), source,
				func(id, _ string) (collector.Collector, error) { return stubCollector{id: id}, nil }, time.Millisecond, logger)
		},
	}
	done := map[string]chan struct{}{}
	for name, loop := range loops {
		ch := make(chan struct{})
		done[name] = ch
		go func() {
			defer close(ch)
			loop()
		}()
	}

	<-source.stuck
	cancel()
	timeout := time.After(5 * time.Second)
	for name, ch := range done {
		select {
		case <-ch:
		case <-timeout:
			t.Fatalf("the loop for %s was still running 5 s after its context ended", name)
		}
	}
}

func TestLateRefSkipsUntilSetAndLogsOnce(t *testing.T) {
	var logs bytes.Buffer
	ref := lateRef[int]{name: "thing", logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}

	for range 3 {
		if got := ref.Get(); got != nil {
			t.Fatalf("Get before Set = %v, want nil", got)
		}
	}
	if got := strings.Count(logs.String(), "level=DEBUG"); got != 1 {
		t.Fatalf("logged %d debug lines for three early calls, want 1:\n%s", got, logs.String())
	}

	value := 7
	var wg sync.WaitGroup
	wg.Go(func() { ref.Get() })
	ref.Set(&value)
	wg.Wait()
	if got := ref.Get(); got != &value {
		t.Fatalf("Get after Set = %v, want the value that was set", got)
	}
}
