package ql

import (
	"testing"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

// fakeCriterionMaker is a minimal CriterionMaker for testing the registry
// and dispatch logic (createCriterion) independently of any real leaf
// statement -- it records what it was called with rather than building a
// real statement.Statement.
type fakeCriterionMaker struct {
	standalone bool

	calledWith NodePtr
	called     bool
}

func (f *fakeCriterionMaker) CanStandalone(elementType string) bool { return f.standalone }

func (f *fakeCriterionMaker) CreateCriterion(node NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	f.called = true
	f.calledWith = node
	return fakeStatement{name: "fake", into: into}
}

// fakeStatement is a bare-bones statement.Statement for asserting dispatch
// results without depending on any real statements/* package (which would
// risk import cycles from this internal ql test file -- see parser_test.go
// in package ql_test for the real-statement integration tests).
type fakeStatement struct {
	name string
	into string
}

func (f fakeStatement) Name() string                                        { return f.name }
func (f fakeStatement) ResultName() string                                  { return f.into }
func (f fakeStatement) Execute(rman *resource.Manager)                      {}
func (f fakeStatement) QueryConstraint() statement.QueryConstraint          { return nil }
func (f fakeStatement) AddStatement(child statement.Statement, text string) {}
func (f fakeStatement) AddFinalText(text string)                            {}
func (f fakeStatement) DumpXML(indent string) string                        { return "" }
func (f fakeStatement) DumpCompactQL(indent string) string                  { return "" }
func (f fakeStatement) DumpPrettyQL(indent string) string                   { return "" }

func newTestGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func resetCriterionRegistryForTest(t *testing.T) {
	t.Helper()
	saved := criterionMakers
	criterionMakers = map[string]CriterionMaker{}
	t.Cleanup(func() { criterionMakers = saved })
}

func TestRegisterCriterionAndDispatchByKeyword(t *testing.T) {
	resetCriterionRegistryForTest(t)
	maker := &fakeCriterionMaker{standalone: true}
	RegisterCriterion("fakekw", maker)

	gs := newTestGS()
	tree := NewTree(New("fakekw:1,2"), gs.Errors, false)
	requireNoErrors(t, gs.Errors)

	stmt, canStandalone := createCriterion(tree.Root().Rhs(), "node", gs, "_")
	if !maker.called {
		t.Fatalf("expected the registered maker to be invoked")
	}
	if !canStandalone {
		t.Fatalf("expected CanStandalone to propagate true")
	}
	if stmt == nil || stmt.Name() != "fake" {
		t.Fatalf("expected the maker's own statement to be returned, got %v", stmt)
	}
}

func TestRegisterCriterionDuplicatePanics(t *testing.T) {
	resetCriterionRegistryForTest(t)
	RegisterCriterion("dupkw", &fakeCriterionMaker{})

	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("expected duplicate registration to panic")
		}
	}()
	RegisterCriterion("dupkw", &fakeCriterionMaker{})
}

func TestUnknownQueryClauseIsStaticError(t *testing.T) {
	resetCriterionRegistryForTest(t)

	gs := newTestGS()
	tree := NewTree(New("nosuchkeyword:1"), gs.Errors, false)
	requireNoErrors(t, gs.Errors)

	stmt, canStandalone := createCriterion(tree.Root().Rhs(), "node", gs, "_")
	if stmt != nil {
		t.Fatalf("expected no statement for an unknown criterion keyword, got %v", stmt)
	}
	if canStandalone {
		t.Fatalf("expected canStandalone false for an unknown criterion keyword")
	}
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error to be recorded")
	}
	want := "Unknown query clause"
	found := false
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error text %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestNumericOverrideSingleBareNumberBecomesID(t *testing.T) {
	resetCriterionRegistryForTest(t)
	maker := &fakeCriterionMaker{}
	RegisterCriterion("id", maker)

	gs := newTestGS()
	tree := NewTree(New("1234567"), gs.Errors, false)
	requireNoErrors(t, gs.Errors)

	if _, _ = createCriterion(tree.Root().Rhs(), "node", gs, "_"); !maker.called {
		t.Fatalf("expected a bare single number to dispatch to the \"id\" maker")
	}
}

func TestNumericOverrideCommaRootedListBecomesBbox(t *testing.T) {
	resetCriterionRegistryForTest(t)
	maker := &fakeCriterionMaker{}
	RegisterCriterion("bbox", maker)

	gs := newTestGS()
	tree := NewTree(New("50.1,7.1,50.2,7.2"), gs.Errors, false)
	requireNoErrors(t, gs.Errors)

	if _, _ = createCriterion(tree.Root().Rhs(), "node", gs, "_"); !maker.called {
		t.Fatalf("expected a bare comma-separated number list to dispatch to the \"bbox\" maker")
	}
}

func TestExplicitKeywordIsNotOverridden(t *testing.T) {
	resetCriterionRegistryForTest(t)
	idMaker := &fakeCriterionMaker{}
	RegisterCriterion("id", idMaker)

	gs := newTestGS()
	tree := NewTree(New("id:1234567"), gs.Errors, false)
	requireNoErrors(t, gs.Errors)

	if _, _ = createCriterion(tree.Root().Rhs(), "node", gs, "_"); !idMaker.called {
		t.Fatalf("expected an explicit \"id:\" keyword to dispatch to the \"id\" maker")
	}
}
