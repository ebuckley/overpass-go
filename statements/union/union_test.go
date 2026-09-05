package union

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
// *datatypes.Set under name when Execute runs, optionally also publishing a
// second fixed set under a different name (to exercise MoveAllInward's
// "everything else the body wrote gets carried out" behavior).
type fakeChild struct {
	statement.Base
	name string
	set  *datatypes.Set

	extraName string
	extraSet  *datatypes.Set
}

func (f *fakeChild) Name() string       { return "fake-child" }
func (f *fakeChild) ResultName() string { return f.name }
func (f *fakeChild) Execute(rman *resource.Manager) {
	rman.SwapSet(f.name, f.set)
	if f.extraName != "" {
		rman.SwapSet(f.extraName, f.extraSet)
	}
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

// fakeNewer stands in for a real "newer" statement — only its Name() is
// consulted by union's AddStatement before rejection.
type fakeNewer struct {
	statement.Base
}

func (f *fakeNewer) Name() string                   { return "newer" }
func (f *fakeNewer) ResultName() string             { return "_" }
func (f *fakeNewer) Execute(rman *resource.Manager) {}

// fakeNoResult stands in for a statement with no result name (e.g. print).
type fakeNoResult struct {
	statement.Base
}

func (f *fakeNoResult) Name() string                   { return "fake-no-result" }
func (f *fakeNoResult) ResultName() string             { return "" }
func (f *fakeNoResult) Execute(rman *resource.Manager) {}

func nodeIDs(t *testing.T, set *datatypes.Set) []datatypes.ObjectID {
	t.Helper()
	var ids []datatypes.ObjectID
	for _, elems := range set.Nodes {
		for _, n := range elems {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

func TestTwoChildrenOverlappingElementsDedupe(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)

	a := newFakeChild(gs, "a", 1, 2)
	b := newFakeChild(gs, "b", 2, 3)
	s.AddStatement(a, "")
	s.AddStatement(b, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	got := rman.GetSet("_")
	ids := nodeIDs(t, got)
	if len(ids) != 3 {
		t.Fatalf("expected 3 deduped nodes (1,2,3), got %v", ids)
	}
}

func TestNewerChildIsStaticallyRejected(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)

	n := &fakeNewer{}
	n.Init(1, gs.Errors, n)
	s.AddStatement(n, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a \"newer\" child")
	}
	if len(s.substatements) != 0 {
		t.Fatalf("expected the \"newer\" child not to be appended, got %d substatements", len(s.substatements))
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
		if msg == "Element \"fake-no-result\" cannot be subelement of element \"union\"." {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the standard substatement-rejection message, got %v", gs.Errors.StaticErrors())
	}
}

func TestSetPublishedUnderOtherNameSurvivesMoveAllInward(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)

	extra := datatypes.NewSet()
	extra.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 99}}

	a := newFakeChild(gs, "a", 1)
	a.extraName = "extra"
	a.extraSet = extra
	s.AddStatement(a, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	got := rman.GetSet("extra")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 99 {
		t.Fatalf("expected set published under \"extra\" during union's children to survive into the parent, got %+v", got)
	}
}
