package difference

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

// fakeChild is a minimal statement.Statement that publishes a fixed
// *datatypes.Set under name when Execute runs.
type fakeChild struct {
	statement.Base
	name string
	set  *datatypes.Set
}

func (f *fakeChild) Name() string       { return "fake-child" }
func (f *fakeChild) ResultName() string { return f.name }
func (f *fakeChild) Execute(rman *resource.Manager) {
	rman.SwapSet(f.name, f.set)
}

func newFakeChild(gs *statement.GlobalSettings, name string, ids ...datatypes.ObjectID) *fakeChild {
	set := datatypes.NewSet()
	for _, id := range ids {
		set.Nodes[datatypes.UnindexedBucket] = append(set.Nodes[datatypes.UnindexedBucket], datatypes.NodeSkeleton{ID: id})
	}
	f := &fakeChild{name: name, set: set}
	f.Init(1, gs.Errors, f)
	return f
}

// fakeNoResult stands in for a statement with no result name.
type fakeNoResult struct {
	statement.Base
}

func (f *fakeNoResult) Name() string                   { return "fake-no-result" }
func (f *fakeNoResult) ResultName() string             { return "" }
func (f *fakeNoResult) Execute(rman *resource.Manager) {}

func nodeIDs(s *datatypes.Set) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	if s == nil {
		return ids
	}
	for _, elems := range s.Nodes {
		for _, n := range elems {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

const differenceErrorMsg = "A set difference always requires exactly two substatements: " +
	"the set of elements to copy to the result minus " +
	"the set of elements to leave out in the result."

func TestZeroSubstatementsLeavesIntoUnpublishedWhenNeverSet(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if got := rman.GetSet("_"); got != nil {
		t.Fatalf("expected \"_\" to remain unpublished, got %+v", got)
	}
}

func TestZeroSubstatementsLeavesPriorValueUntouched(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	prior := datatypes.NewSet()
	prior.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 7}}
	rman.SwapSet("_", prior)

	s.Execute(rman)

	got := rman.GetSet("_")
	ids := nodeIDs(got)
	if len(ids) != 1 || ids[0] != 7 {
		t.Fatalf("expected the prior value under \"_\" to survive untouched, got %v", ids)
	}
}

func TestOneSubstatementBehavesAsIdentityCopy(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	a := newFakeChild(gs, "a", 1, 2, 3)
	s.AddStatement(a, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	got := nodeIDs(rman.GetSet("_"))
	if len(got) != 3 {
		t.Fatalf("expected identity copy of 3 elements, got %v", got)
	}
}

func TestTwoSubstatementsSubtractCorrectly(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	a := newFakeChild(gs, "a", 1, 2, 3)
	b := newFakeChild(gs, "b", 2)
	s.AddStatement(a, "")
	s.AddStatement(b, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	got := nodeIDs(rman.GetSet("_"))
	if len(got) != 2 {
		t.Fatalf("expected 2 elements (1,3) after subtracting {2}, got %v", got)
	}
	for _, id := range got {
		if id == 2 {
			t.Fatalf("expected id 2 to be subtracted out, got %v", got)
		}
	}
}

func TestThirdSubstatementIsStaticErrorWithExactWording(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	a := newFakeChild(gs, "a", 1)
	b := newFakeChild(gs, "b", 2)
	c := newFakeChild(gs, "c", 3)
	s.AddStatement(a, "")
	s.AddStatement(b, "")
	s.AddStatement(c, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a third substatement")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == differenceErrorMsg {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the exact two-substatements error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestChildWithEmptyResultNameIsStaticallyRejected(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	c := &fakeNoResult{}
	c.Init(1, gs.Errors, c)
	s.AddStatement(c, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a child with empty ResultName()")
	}
	if len(s.substatements) != 0 {
		t.Fatalf("expected the child not to be appended, got %d substatements", len(s.substatements))
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "Element \"fake-no-result\" cannot be subelement of element \"difference\"." {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the standard substatement-rejection message, got %v", gs.Errors.StaticErrors())
	}
}
