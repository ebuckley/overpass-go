package dispatch

import (
	"testing"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

type execFuncStatement struct {
	statement.Base
	fn func(rman *resource.Manager)
}

func (s *execFuncStatement) Name() string       { return "exec-func" }
func (s *execFuncStatement) ResultName() string { return "" }
func (s *execFuncStatement) Execute(rman *resource.Manager) {
	s.fn(rman)
}

func newExecFuncStatement(errs *diagnostics.ErrorOutput, fn func(rman *resource.Manager)) statement.Statement {
	s := &execFuncStatement{fn: fn}
	s.Init(0, errs, s)
	return s
}

func TestRunTopLevelExecutesInOrder(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	rman := resource.NewManager(resource.Limits{}, errs, nil)

	var order []int
	stmts := []statement.Statement{
		newExecFuncStatement(errs, func(rman *resource.Manager) { order = append(order, 1) }),
		newExecFuncStatement(errs, func(rman *resource.Manager) { order = append(order, 2) }),
	}

	if err := RunTopLevel(stmts, rman); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Fatalf("expected statements executed in order, got %v", order)
	}
}

func TestRunTopLevelRecoversResourceError(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	rman := resource.NewManager(resource.Limits{}, errs, nil)

	stmts := []statement.Statement{
		newExecFuncStatement(errs, func(rman *resource.Manager) {
			panic(diagnostics.ResourceError{Message: "Query timed out."})
		}),
	}

	err := RunTopLevel(stmts, rman)
	if err == nil {
		t.Fatalf("expected RunTopLevel to convert the panic into a returned error")
	}
	if err.Error() != "Query timed out." {
		t.Fatalf("resource error = %q, want C++ resource text", err)
	}
}

func TestRunTopLevelDoesNotSwallowUnknownPanics(t *testing.T) {
	errs := diagnostics.NewErrorOutput()
	rman := resource.NewManager(resource.Limits{}, errs, nil)

	stmts := []statement.Statement{
		newExecFuncStatement(errs, func(rman *resource.Manager) {
			panic("not a recognized hard-error type")
		}),
	}

	defer func() {
		if recover() == nil {
			t.Fatalf("expected an unrecognized panic to propagate past RunTopLevel")
		}
	}()
	RunTopLevel(stmts, rman)
}
