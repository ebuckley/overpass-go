package retro

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func newLiteral(t *testing.T, gs *statement.GlobalSettings, value string) statement.Statement {
	t.Helper()
	s := evaluator.NewLiteral(1, map[string]string{"value": value}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing literal(%q): %v", value, gs.Errors.StaticErrors())
	}
	return s
}

// countingPublisher is a fake statement.Statement that increments a counter
// and publishes a fixed *datatypes.Set under name each time Execute runs, so
// tests can both prove it ran and inspect whether the publish is visible
// after retro's Execute returns.
type countingPublisher struct {
	statement.Base
	count *int
	name  string
}

func (c *countingPublisher) Name() string       { return "counting-publisher" }
func (c *countingPublisher) ResultName() string { return "" }
func (c *countingPublisher) Execute(rman *resource.Manager) {
	*c.count++
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}}
	rman.SwapSet(c.name, set)
}

func newCountingPublisher(gs *statement.GlobalSettings, name string, count *int) *countingPublisher {
	c := &countingPublisher{name: name, count: count}
	c.Init(1, gs.Errors, c)
	return c
}

// fakeNewer stands in for a real "newer" statement — only its Name() is
// consulted by retro's AddStatement.
type fakeNewer struct {
	statement.Base
}

func (f *fakeNewer) Name() string                   { return "newer" }
func (f *fakeNewer) ResultName() string             { return "" }
func (f *fakeNewer) Execute(rman *resource.Manager) {}

// namedNonEvaluator is a statement.Statement (not an evaluator.Evaluator)
// with a settable name, used to exercise retro's "first child must be an
// Evaluator" rejection independent of the "newer" special case.
type namedNonEvaluator struct {
	statement.Base
	name string
}

func (n *namedNonEvaluator) Name() string                   { return n.name }
func (n *namedNonEvaluator) ResultName() string             { return "" }
func (n *namedNonEvaluator) Execute(rman *resource.Manager) {}

func TestValidTimestampRunsSubstatementsOnceButDoesNotPropagateOutput(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "2020-01-01T00:00:00Z"), "")

	count := new(int)
	s.AddStatement(newCountingPublisher(gs, "published", count), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *count != 1 {
		t.Fatalf("expected the substatement to run exactly once, ran %d times", *count)
	}

	// retro's Execute pushes and pops a frame around the substatement run
	// without propagating its output back out (no MoveAllInward call — see
	// the package doc comment and retro.h's own "currently undefined"
	// comment on cross-block variable visibility), so the published set must
	// NOT be visible from the enclosing scope after Execute returns.
	if got := rman.GetSet("published"); got != nil {
		t.Fatalf("expected \"published\" set not to be visible after retro's Execute returns, got %+v", got)
	}
}

func TestEmptyStringTimestampIsSilentNoOp(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, ""), "")

	count := new(int)
	s.AddStatement(newCountingPublisher(gs, "published", count), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *count != 0 {
		t.Fatalf("expected the substatement never to run, ran %d times", *count)
	}
	if gs.Errors.HasStaticError() || len(gs.Errors.RuntimeErrors()) != 0 {
		t.Fatalf("expected no errors recorded for an empty timestamp no-op")
	}
}

func TestUnparseableTimestampIsSilentNoOp(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "not-a-date"), "")

	count := new(int)
	s.AddStatement(newCountingPublisher(gs, "published", count), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *count != 0 {
		t.Fatalf("expected the substatement never to run, ran %d times", *count)
	}
	if len(gs.Errors.RuntimeErrors()) != 0 {
		t.Fatalf("expected no runtime errors recorded for an unparseable timestamp no-op, got %v", gs.Errors.RuntimeErrors())
	}
}

func TestFirstChildNotEvaluatorIsStaticErrorAndCriterionStaysUnset(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	nonEval := &namedNonEvaluator{name: "print"}
	nonEval.Init(1, gs.Errors, nonEval)
	s.AddStatement(nonEval, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a non-Evaluator first child")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "A Retro statement must have an Evaluator as first sub-statement." {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the Evaluator-required message, got %v", gs.Errors.StaticErrors())
	}
	if s.criterion != nil {
		t.Fatalf("expected criterion to stay unset after a rejected first child")
	}
}

func TestNewerChildAfterCriterionIsStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "2020-01-01T00:00:00Z"), "")

	n := &fakeNewer{}
	n.Init(1, gs.Errors, n)
	s.AddStatement(n, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a \"newer\" child")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `"newer" can appear only inside "query" statements.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the newer-rejection message, got %v", gs.Errors.StaticErrors())
	}
	// Unlike if/else, retro appends even the rejected "newer" child (mirrors
	// retro.cc:48-54's lack of an else branch after the newer check).
	if len(s.substatements) != 1 {
		t.Fatalf("expected the \"newer\" child to still be appended, got %d substatements", len(s.substatements))
	}
}

func TestRetroRejectsAnyAttribute(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"foo": "bar"}, gs)

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for an unknown attribute on retro")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `Unknown attribute "foo" for element "retro".` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the unknown-attribute message, got %v", gs.Errors.StaticErrors())
	}
}
