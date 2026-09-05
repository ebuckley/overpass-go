package ifelse

import (
	"testing"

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

func newElseMarker(gs *statement.GlobalSettings) *Else {
	e := &Else{}
	e.Init(1, gs.Errors, e)
	return e
}

// countingChild is a fake statement.Statement that increments a counter
// each time Execute runs, so tests can prove which branch actually ran
// rather than just "did it error".
type countingChild struct {
	statement.Base
	name  string
	count *int
}

func (c *countingChild) Name() string       { return c.name }
func (c *countingChild) ResultName() string { return "" }
func (c *countingChild) Execute(rman *resource.Manager) {
	*c.count++
}

func newCountingChild(gs *statement.GlobalSettings, name string, count *int) *countingChild {
	c := &countingChild{name: name, count: count}
	c.Init(1, gs.Errors, c)
	return c
}

// fakeNewer stands in for a real "newer" statement — only its Name() is
// consulted by If's AddStatement.
type fakeNewer struct {
	statement.Base
}

func (f *fakeNewer) Name() string                   { return "newer" }
func (f *fakeNewer) ResultName() string             { return "" }
func (f *fakeNewer) Execute(rman *resource.Manager) {}

// namedNonEvaluator is a statement.Statement (not an evaluator.Evaluator)
// with a settable name, used to exercise If's "first child must be an
// Evaluator" rejection independent of the "newer" special case.
type namedNonEvaluator struct {
	statement.Base
	name string
}

func (n *namedNonEvaluator) Name() string                   { return n.name }
func (n *namedNonEvaluator) ResultName() string             { return "" }
func (n *namedNonEvaluator) Execute(rman *resource.Manager) {}

// buildIf constructs an If with the given criterion-literal value, a
// counting substatement, an else marker, and a counting else-statement, then
// returns the If along with pointers to the two counters.
func buildIf(t *testing.T, gs *statement.GlobalSettings, criterionValue string) (s *If, thenCount, elseCount *int) {
	t.Helper()
	s = NewIf(1, map[string]string{}, gs).(*If)
	s.AddStatement(newLiteral(t, gs, criterionValue), "")

	thenCount = new(int)
	s.AddStatement(newCountingChild(gs, "then-child", thenCount), "")

	s.AddStatement(newElseMarker(gs), "")

	elseCount = new(int)
	s.AddStatement(newCountingChild(gs, "else-child", elseCount), "")

	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	return s, thenCount, elseCount
}

func TestTruthyCriterionRunsSubstatementsNotElse(t *testing.T) {
	gs := newGS()
	s, thenCount, elseCount := buildIf(t, gs, "yes")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *thenCount != 1 {
		t.Fatalf("expected substatements to run exactly once, ran %d times", *thenCount)
	}
	if *elseCount != 0 {
		t.Fatalf("expected else statements not to run, ran %d times", *elseCount)
	}
}

func TestFalsyEmptyStringCriterionRunsElseNotSubstatements(t *testing.T) {
	gs := newGS()
	s, thenCount, elseCount := buildIf(t, gs, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *thenCount != 0 {
		t.Fatalf("expected substatements not to run, ran %d times", *thenCount)
	}
	if *elseCount != 1 {
		t.Fatalf("expected else statements to run exactly once, ran %d times", *elseCount)
	}
}

func TestFalsyLiteralZeroCriterionRunsElseNotSubstatements(t *testing.T) {
	gs := newGS()
	s, thenCount, elseCount := buildIf(t, gs, "0")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *thenCount != 0 {
		t.Fatalf("expected substatements not to run, ran %d times", *thenCount)
	}
	if *elseCount != 1 {
		t.Fatalf("expected else statements to run exactly once, ran %d times", *elseCount)
	}
}

// TestNonNumericTruthyStringRunsTrueBranch pins the evals_to_true quirk: a
// non-empty, non-numeric string like "abc" is truthy (parsing as float64
// fails, so the "OR parse fails" half of the condition makes it true).
func TestNonNumericTruthyStringRunsTrueBranch(t *testing.T) {
	gs := newGS()
	s, thenCount, elseCount := buildIf(t, gs, "abc")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *thenCount != 1 {
		t.Fatalf("expected substatements to run exactly once (non-numeric truthy quirk), ran %d times", *thenCount)
	}
	if *elseCount != 0 {
		t.Fatalf("expected else statements not to run, ran %d times", *elseCount)
	}
}

func TestTruthyNumericCriterionRunsSubstatements(t *testing.T) {
	gs := newGS()
	s, thenCount, elseCount := buildIf(t, gs, "42")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if *thenCount != 1 {
		t.Fatalf("expected substatements to run exactly once, ran %d times", *thenCount)
	}
	if *elseCount != 0 {
		t.Fatalf("expected else statements not to run, ran %d times", *elseCount)
	}
}

func TestNoElseBlockAndFalsyCriterionRunsNothing(t *testing.T) {
	gs := newGS()
	s := NewIf(1, map[string]string{}, gs).(*If)
	s.AddStatement(newLiteral(t, gs, ""), "")

	thenCount := new(int)
	s.AddStatement(newCountingChild(gs, "then-child", thenCount), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	// Must not panic and must not record any runtime errors.
	s.Execute(rman)

	if *thenCount != 0 {
		t.Fatalf("expected substatements not to run, ran %d times", *thenCount)
	}
}

func TestFirstChildNotEvaluatorIsStaticErrorAndCriterionStaysUnset(t *testing.T) {
	gs := newGS()
	s := NewIf(1, map[string]string{}, gs).(*If)

	nonEval := &namedNonEvaluator{name: "print"}
	nonEval.Init(1, gs.Errors, nonEval)
	s.AddStatement(nonEval, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a non-Evaluator first child")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "An If statement must have an Evaluator as first sub-statement." {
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
	s := NewIf(1, map[string]string{}, gs).(*If)
	s.AddStatement(newLiteral(t, gs, "1"), "")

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
	if len(s.substatements) != 0 || len(s.elseStatements) != 0 {
		t.Fatalf("expected the \"newer\" child not to be appended anywhere")
	}
}

func TestIfRejectsAnyAttribute(t *testing.T) {
	gs := newGS()
	NewIf(1, map[string]string{"foo": "bar"}, gs)

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for an unknown attribute on if")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `Unknown attribute "foo" for element "if".` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the unknown-attribute message, got %v", gs.Errors.StaticErrors())
	}
}

func TestElseRejectsAnyAttribute(t *testing.T) {
	gs := newGS()
	NewElse(1, map[string]string{"foo": "bar"}, gs)

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for an unknown attribute on else")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `Unknown attribute "foo" for element "else".` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the unknown-attribute message, got %v", gs.Errors.StaticErrors())
	}
}
