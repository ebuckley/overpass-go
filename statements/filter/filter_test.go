package filter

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

// newFilter builds a filter over the expression `t[key] == value`, the shape
// almost every real `(if: ...)` takes.
func newFilter(t *testing.T, gs *statement.GlobalSettings, key, value string) *Statement {
	t.Helper()

	eq := statement.Create("eval-equal", 1, nil, gs)
	eq.AddStatement(statement.Create("tag-value", 1, map[string]string{"k": key}, gs), "")
	eq.AddStatement(statement.Create("eval-literal", 1, map[string]string{"value": value}, gs), "")

	s := New(1, nil, gs).(*Statement)
	s.AddStatement(eq, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	return s
}

func nodeIDs(m map[datatypes.Index][]datatypes.NodeSkeleton) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for _, elems := range m {
		for _, e := range elems {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func TestFilterKeepsOnlyElementsWhoseExpressionIsTrue(t *testing.T) {
	gs := newGS()
	s := newFilter(t, gs, "amenity", "cafe")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
		{ID: 2, Tags: map[string]string{"amenity": "pub"}},
		{ID: 3, Tags: map[string]string{"amenity": "cafe"}},
		{ID: 4}, // no tags at all
	}

	s.QueryConstraint().FilterExpensive(s, rman, set)

	got := nodeIDs(set.Nodes)
	if len(got) != 2 {
		t.Fatalf("expected 2 surviving nodes, got %v", got)
	}
	for _, id := range got {
		if id != 1 && id != 3 {
			t.Errorf("unexpected surviving node %d", id)
		}
	}
}

// Each element is evaluated against its own context, which is the whole point
// of the statement: filtering ways and relations must consult the way's and the
// relation's own tags, not some other element's.
func TestFilterAppliesToEveryElementType(t *testing.T) {
	gs := newGS()
	s := newFilter(t, gs, "name", "keep")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	keep := map[string]string{"name": "keep"}
	drop := map[string]string{"name": "drop"}

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1, Tags: keep}, {ID: 2, Tags: drop}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 3, Tags: keep}, {ID: 4, Tags: drop}}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 5, Tags: keep}, {ID: 6, Tags: drop}}
	set.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 7, Tags: keep}, {ID: 8, Tags: drop}}
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{
		{Type: "x", ID: 9, Tags: datatypes.NewTagList(keep)}, {Type: "x", ID: 10, Tags: datatypes.NewTagList(drop)}}
	// The attic containers are always empty in this rewrite (no history), but
	// the C++ filter walks them, so this one does too.
	set.AtticNodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 11, Tags: keep}, {ID: 12, Tags: drop}}

	s.QueryConstraint().FilterExpensive(s, rman, set)

	if got := len(set.Nodes[datatypes.UnindexedBucket]); got != 1 {
		t.Errorf("nodes: kept %d, want 1", got)
	}
	if got := len(set.Ways[datatypes.UnindexedBucket]); got != 1 {
		t.Errorf("ways: kept %d, want 1", got)
	}
	if got := len(set.Relations[datatypes.UnindexedBucket]); got != 1 {
		t.Errorf("relations: kept %d, want 1", got)
	}
	if got := len(set.Areas[datatypes.UnindexedBucket]); got != 1 {
		t.Errorf("areas: kept %d, want 1", got)
	}
	if got := len(set.Deriveds[datatypes.UnindexedBucket]); got != 1 {
		t.Errorf("deriveds: kept %d, want 1", got)
	}
	if got := len(set.AtticNodes[datatypes.UnindexedBucket]); got != 1 {
		t.Errorf("attic nodes: kept %d, want 1", got)
	}
}

// An index whose elements are all dropped is removed from the map, so that the
// resulting Set reports itself empty. See the package doc comment for the C++
// difference here.
func TestFilterDropsAnIndexThatLosesEveryElement(t *testing.T) {
	gs := newGS()
	s := newFilter(t, gs, "amenity", "cafe")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "pub"}},
	}

	s.QueryConstraint().FilterExpensive(s, rman, set)

	if len(set.Nodes) != 0 {
		t.Fatalf("expected the emptied index to be dropped, got %v", set.Nodes)
	}
	if !set.Empty() {
		t.Fatal("expected the resulting set to report itself empty")
	}
}

// filter.cc:69-70 returns early when there is no criterion, so the set passes
// through untouched rather than being emptied.
func TestFilterWithNoCriterionIsANoOp(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}

	s.QueryConstraint().FilterExpensive(s, rman, set)

	if got := len(set.Nodes[datatypes.UnindexedBucket]); got != 2 {
		t.Fatalf("expected both nodes to survive a criterion-less filter, got %d", got)
	}
}

// The cheap phase is deliberately empty (filter.cc:35), so a query's cheap
// prefilter pass must not drop anything.
func TestFilterCheapPhaseDoesNothing(t *testing.T) {
	gs := newGS()
	s := newFilter(t, gs, "amenity", "cafe")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "pub"}},
	}

	s.QueryConstraint().FilterCheap(rman, set)

	if got := len(set.Nodes[datatypes.UnindexedBucket]); got != 1 {
		t.Fatalf("cheap filter dropped an element; it must be a no-op, got %d", got)
	}
}

func TestDeliversDataIsIDsRequired(t *testing.T) {
	gs := newGS()
	s := newFilter(t, gs, "amenity", "cafe")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	if got := s.QueryConstraint().DeliversData(rman); got != statement.IDsRequired {
		t.Fatalf("DeliversData = %v; want IDsRequired", got)
	}
}

// A standalone filter publishes an empty set under "_" — the degenerate
// behavior of filter.cc:167-176, which filters an empty Set and transfers it.
func TestStandaloneExecutePublishesAnEmptySet(t *testing.T) {
	gs := newGS()
	s := newFilter(t, gs, "amenity", "cafe")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	pre := datatypes.NewSet()
	pre.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}}
	rman.SwapSet("_", pre)

	s.Execute(rman)

	out := rman.GetSet("_")
	if out == nil {
		t.Fatal(`expected "_" to be bound after Execute`)
	}
	if !out.Empty() {
		t.Fatalf("expected an empty set, got %v", out)
	}
}

func TestResultNameIsAlwaysUnderscore(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	if got := s.ResultName(); got != "_" {
		t.Fatalf("ResultName = %q; want %q", got, "_")
	}
}

func TestFilterTakesNoAttributes(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"into": "x"}, gs)

	requireError(t, gs, `Unknown attribute "into" for element "filter".`)
}

func TestSecondEvaluatorIsAStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	s.AddStatement(statement.Create("eval-literal", 1, map[string]string{"value": "1"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors after one evaluator: %v", gs.Errors.StaticErrors())
	}

	s.AddStatement(statement.Create("eval-literal", 1, map[string]string{"value": "2"}, gs), "")
	requireError(t, gs, "A filter statement can have at most one evaluator statement.")
}

func TestNonEvaluatorChildIsAStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)

	n := &fakeNonEvaluator{}
	n.Init(1, gs.Errors, n)
	s.AddStatement(n, "")

	requireError(t, gs, `Element "fake-non-evaluator" cannot be subelement of element "filter".`)
}

// A criterion that is not a comparison at all still works: any truthy valuation
// keeps the element, which is how `(if: t["name"])` ("has a non-empty name")
// behaves.
func TestBareTagValueCriterionKeepsElementsWithANonEmptyTag(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	s.AddStatement(statement.Create("tag-value", 1, map[string]string{"k": "name"}, gs), "")
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"name": "Somewhere"}},
		{ID: 2, Tags: map[string]string{"name": ""}},  // present but empty: falsy
		{ID: 3, Tags: map[string]string{"name": "0"}}, // numeric zero: also falsy
		{ID: 4},
	}

	s.QueryConstraint().FilterExpensive(s, rman, set)

	got := nodeIDs(set.Nodes)
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("expected only node 1 to survive, got %v", got)
	}
}

func requireError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			return
		}
	}
	t.Fatalf("expected static error %q, got %v", want, gs.Errors.StaticErrors())
}

type fakeNonEvaluator struct {
	statement.Base
}

func (f *fakeNonEvaluator) Name() string                   { return "fake-non-evaluator" }
func (f *fakeNonEvaluator) ResultName() string             { return "_" }
func (f *fakeNonEvaluator) Execute(rman *resource.Manager) {}

// Compile-time check that the constraint satisfies the interface `query` uses.
var _ statement.QueryConstraint = (*constraint)(nil)
