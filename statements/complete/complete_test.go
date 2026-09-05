package complete

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// growingFake publishes one new node (its own call count, capped at
// ceiling) under name every time Execute runs, so that complete's
// UnionInward("_","_") fixed-point check keeps finding new elements until
// the cap is reached, then stops finding anything new — a realistic stand-in
// for a substatement whose own into equals complete's own from, exercising
// the same-name convergence mechanism documented on complete.Execute.
type growingFake struct {
	statement.Base
	name    string
	ceiling int
	calls   *int
}

func (f *growingFake) Name() string       { return "growing-fake" }
func (f *growingFake) ResultName() string { return f.name }
func (f *growingFake) Execute(rman *resource.Manager) {
	*f.calls++
	id := *f.calls
	if id > f.ceiling {
		id = f.ceiling
	}
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: datatypes.ObjectID(id)}}
	rman.SwapSet(f.name, set)
}

// alwaysGrowingFake publishes a brand-new, never-repeating node id every
// call, so it never lets complete's loop converge on its own — used to pin
// the exact off-by-one iteration count a small maxnum forces.
type alwaysGrowingFake struct {
	statement.Base
	name  string
	calls *int
}

func (f *alwaysGrowingFake) Name() string       { return "always-growing-fake" }
func (f *alwaysGrowingFake) ResultName() string { return f.name }
func (f *alwaysGrowingFake) Execute(rman *resource.Manager) {
	*f.calls++
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: datatypes.ObjectID(*f.calls)}}
	rman.SwapSet(f.name, set)
}

func nodeCount(s *datatypes.Set) int {
	if s == nil {
		return 0
	}
	n := 0
	for _, v := range s.Nodes {
		n += len(v)
	}
	return n
}

func TestLoopTerminatesOnConvergenceAndPublishesFullyConvergedSet(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement) // from="_", into="_"

	calls := 0
	child := &growingFake{name: "_", ceiling: 3, calls: &calls}
	child.Init(1, gs.Errors, child)
	s.AddStatement(child, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if calls != 4 {
		t.Fatalf("expected 4 body executions (3 growing + 1 confirming convergence), got %d", calls)
	}
	got := rman.GetSet("_")
	if nodeCount(got) != 3 {
		t.Fatalf("expected the fully-converged 3-element set to be published, got %+v", got)
	}
}

func TestInvalidMaxnumIsStaticErrorButFieldStaysDefault(t *testing.T) {
	for _, maxnum := range []string{"0", "-1", "2000000", "abc"} {
		gs := newGS()
		s := New(1, map[string]string{"maxnum": maxnum}, gs).(*Statement)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("maxnum=%q: expected a static error", maxnum)
		}
		if s.maxLoopNum != defaultMaxLoopNum {
			t.Fatalf("maxnum=%q: expected maxLoopNum to stay at the default %d, got %d", maxnum, defaultMaxLoopNum, s.maxLoopNum)
		}
	}
}

func TestSmallMaxnumForcesExactOffByOneIterationCount(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"maxnum": "1"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	if s.maxLoopNum != 1 {
		t.Fatalf("expected maxLoopNum=1, got %d", s.maxLoopNum)
	}

	calls := 0
	child := &alwaysGrowingFake{name: "_", calls: &calls}
	child.Init(1, gs.Errors, child)
	s.AddStatement(child, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	// do { ... } while (new_elements_found && ++cnt <= max_loop_num): the
	// first pass is unconditional, cnt starts at 0, so with an
	// always-growing body and maxnum=1 the loop runs maxLoopNum+1 = 2 times
	// total before ++cnt (=2) exceeds max_loop_num (=1).
	if calls != 2 {
		t.Fatalf("expected exactly 2 body executions for maxnum=1 with an always-growing body, got %d", calls)
	}
}
