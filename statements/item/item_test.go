package item

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/query"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func TestDefaultsAreUnderscore(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	if s.input != "_" || s.into != "_" {
		t.Fatalf("expected default from/into of \"_\", got input=%q into=%q", s.input, s.into)
	}
}

func TestFromIntoAttributes(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a", "into": "b"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	if s.input != "a" || s.into != "b" {
		t.Fatalf("expected input=a into=b, got input=%q into=%q", s.input, s.into)
	}
}

func TestSetShorthandSetsBothInputAndResultName(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"set": "foo"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	if s.input != "foo" {
		t.Fatalf("expected input=foo, got %q", s.input)
	}
	if s.ResultName() != "foo" {
		t.Fatalf("expected ResultName=foo, got %q", s.ResultName())
	}
}

func TestSetWithExplicitFromIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"set": "foo", "from": "bar"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected set+from conflict to be a static error")
	}
	want := "The attribute \"set\" of the element \"item\" can only be set " +
		"if the attributes \"from\" and \"into\" are both empty."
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

func TestSetWithExplicitIntoIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"set": "foo", "into": "bar"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected set+into conflict to be a static error")
	}
}

func TestUnknownAttributeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"bogus": "x"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unknown attribute to record a static error")
	}
}

func TestExecuteCopiesSet(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	s := New(1, map[string]string{"from": "a", "into": "b"}, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 7}}
	rman.SwapSet("a", src)

	s.Execute(rman)

	got := rman.GetSet("b")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 7 {
		t.Fatalf("expected node 7 copied into b, got %+v", got)
	}
	// The copy must be independent of the source (Union-based deep copy),
	// not an alias -- mutating the destination's map must not affect "a".
	got.Nodes[datatypes.UnindexedBucket] = append(got.Nodes[datatypes.UnindexedBucket], datatypes.NodeSkeleton{ID: 8})
	a := rman.GetSet("a")
	if len(a.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected mutating the copy not to affect the source set, got %+v", a.Nodes[datatypes.UnindexedBucket])
	}
}

func TestExecuteNoOpWhenFromEqualsInto(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	s := New(1, map[string]string{}, gs) // from == into == "_"

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	existing := datatypes.NewSet()
	existing.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 42}}
	rman.SwapSet("_", existing)

	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 42 {
		t.Fatalf("expected the pre-existing set under \"_\" to survive untouched, got %+v", got)
	}
}

func TestExecuteOnMissingFromYieldsEmptySet(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	s := New(1, map[string]string{"from": "nonexistent", "into": "b"}, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("b")
	if got == nil || !got.Empty() {
		t.Fatalf("expected an empty set published under b, got %+v", got)
	}
}

func TestQueryConstraintDeliversDataPrefersRanges(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()
	if qc == nil {
		t.Fatalf("expected item to expose a QueryConstraint")
	}
	if qc.DeliversData(nil) != statement.PreferRanges {
		t.Fatalf("expected DeliversData to always return PreferRanges")
	}
}

func TestQueryConstraintCollectNodesCopiesFromInput(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	rman.SwapSet("a", src)

	into := datatypes.NewSet()
	if ok := qc.CollectNodes(rman, into, nil, false); !ok {
		t.Fatalf("expected CollectNodes to report handled")
	}
	if len(into.Nodes[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected 2 nodes collected, got %+v", into.Nodes)
	}
}

func TestQueryConstraintCollectNodesMissingInputClearsInto(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "missing"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())

	into := datatypes.NewSet()
	into.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 99}}
	if ok := qc.CollectNodes(rman, into, nil, false); !ok {
		t.Fatalf("expected CollectNodes to report handled even when input is missing")
	}
	if len(into.Nodes) != 0 {
		t.Fatalf("expected into.Nodes cleared, got %+v", into.Nodes)
	}
}

func TestQueryConstraintFilterCheapKeepsOnlyElementsPresentInInput(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 2}}
	rman.SwapSet("a", src)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}

	qc.FilterCheap(rman, set)

	if len(set.Nodes[datatypes.UnindexedBucket]) != 1 || set.Nodes[datatypes.UnindexedBucket][0].ID != 2 {
		t.Fatalf("expected only id 2 to survive the filter, got %+v", set.Nodes[datatypes.UnindexedBucket])
	}
}

// TestQueryConstraintCollectNodesRestrictsToIDs covers collectFiltered's
// id-restricted path (CollectNodes with a non-empty ids list), plus its
// invertIDs half -- the two halves query's step-1 hook can hand it.
func TestQueryConstraintCollectNodesRestrictsToIDs(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}
	rman.SwapSet("a", src)

	into := datatypes.NewSet()
	if ok := qc.CollectNodes(rman, into, []datatypes.ObjectID{2}, false); !ok {
		t.Fatalf("expected CollectNodes to report handled")
	}
	got := into.Nodes[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("expected only node 2, got %+v", got)
	}

	inverted := datatypes.NewSet()
	if ok := qc.CollectNodes(rman, inverted, []datatypes.ObjectID{2}, true); !ok {
		t.Fatalf("expected CollectNodes to report handled")
	}
	if ids := nodeIDSet(inverted.Nodes[datatypes.UnindexedBucket]); len(ids) != 2 || !ids[1] || !ids[3] {
		t.Fatalf("expected nodes 1 and 3 with invertIDs, got %+v", inverted.Nodes[datatypes.UnindexedBucket])
	}
}

// TestQueryConstraintCollectCopiesWaysAndRelations covers Collect, the
// way+relation half of the interface (ids deliberately ignored -- see
// Collect's doc comment).
func TestQueryConstraintCollectCopiesWaysAndRelations(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10}}
	src.AtticWays[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 11}}
	src.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 20}}
	src.AtticRelations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 21}}
	rman.SwapSet("a", src)

	into := datatypes.NewSet()
	if ok := qc.Collect(rman, into, nil, false); !ok {
		t.Fatalf("expected Collect to report handled")
	}
	if len(into.Ways[datatypes.UnindexedBucket]) != 1 || into.Ways[datatypes.UnindexedBucket][0].ID != 10 {
		t.Fatalf("expected way 10 collected, got %+v", into.Ways)
	}
	if len(into.AtticWays[datatypes.UnindexedBucket]) != 1 || len(into.AtticRelations[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the attic halves collected too, got %+v / %+v", into.AtticWays, into.AtticRelations)
	}
	if len(into.Relations[datatypes.UnindexedBucket]) != 1 || into.Relations[datatypes.UnindexedBucket][0].ID != 20 {
		t.Fatalf("expected relation 20 collected, got %+v", into.Relations)
	}
}

func TestQueryConstraintCollectMissingInputClearsInto(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "missing"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	into := datatypes.NewSet()
	into.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 1}}
	into.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 2}}

	if ok := qc.Collect(rman, into, nil, false); !ok {
		t.Fatalf("expected Collect to report handled even when input is missing")
	}
	if len(into.Ways) != 0 || len(into.Relations) != 0 || len(into.AtticWays) != 0 || len(into.AtticRelations) != 0 {
		t.Fatalf("expected every way/relation container cleared, got %+v", into)
	}
}

// TestQueryConstraintCollectAllCopiesDeriveds covers CollectAll, the
// deriveds-only overload.
func TestQueryConstraintCollectAllCopiesDeriveds(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{Type: "count", ID: 1}}
	rman.SwapSet("a", src)

	into := datatypes.NewSet()
	if ok := qc.CollectAll(rman, into); !ok {
		t.Fatalf("expected CollectAll to report handled")
	}
	if len(into.Deriveds[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the derived element collected, got %+v", into.Deriveds)
	}

	missing := New(1, map[string]string{"from": "missing"}, gs).QueryConstraint()
	if ok := missing.CollectAll(rman, into); !ok {
		t.Fatalf("expected CollectAll to report handled even when input is missing")
	}
	if len(into.Deriveds) != 0 {
		t.Fatalf("expected into.Deriveds cleared, got %+v", into.Deriveds)
	}
}

// TestQueryConstraintFilterCheapCoversEveryContainer pins that FilterCheap
// filters all eight containers (both attic halves, areas and deriveds
// included), not just the current-node one the happy-path test above covers.
func TestQueryConstraintFilterCheapCoversEveryContainer(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "a"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.AtticNodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 2}}
	src.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 12}}
	src.AtticWays[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 14}}
	src.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 22}}
	src.AtticRelations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 24}}
	src.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 32}}
	src.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{ID: 42}}
	rman.SwapSet("a", src)

	set := datatypes.NewSet()
	set.AtticNodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 11}, {ID: 12}}
	set.AtticWays[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 13}, {ID: 14}}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 21}, {ID: 22}}
	set.AtticRelations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 23}, {ID: 24}}
	set.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 31}, {ID: 32}}
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{ID: 41}, {ID: 42}}

	qc.FilterCheap(rman, set)

	for _, c := range []struct {
		name string
		got  int
	}{
		{"attic nodes", len(set.AtticNodes[datatypes.UnindexedBucket])},
		{"ways", len(set.Ways[datatypes.UnindexedBucket])},
		{"attic ways", len(set.AtticWays[datatypes.UnindexedBucket])},
		{"relations", len(set.Relations[datatypes.UnindexedBucket])},
		{"attic relations", len(set.AtticRelations[datatypes.UnindexedBucket])},
		{"areas", len(set.Areas[datatypes.UnindexedBucket])},
		{"deriveds", len(set.Deriveds[datatypes.UnindexedBucket])},
	} {
		if c.got != 1 {
			t.Fatalf("expected exactly the one %s present in the input set to survive, got %d", c.name, c.got)
		}
	}
}

func TestQueryConstraintFilterCheapMissingInputClearsEverything(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "missing"}, gs)
	qc := s.QueryConstraint()

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 2}}
	set.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 3}}
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{ID: 4}}

	qc.FilterCheap(rman, set)

	if !set.Empty() {
		t.Fatalf("expected every container cleared when the input set is missing, got %+v", set)
	}
}

func TestStatementName(t *testing.T) {
	gs := newGS()
	if got := New(1, map[string]string{}, gs).Name(); got != "item" {
		t.Fatalf("expected Name()==\"item\", got %q", got)
	}
}

func nodeIDSet(ns []datatypes.NodeSkeleton) map[datatypes.ObjectID]bool {
	ids := make(map[datatypes.ObjectID]bool, len(ns))
	for _, n := range ns {
		ids[n.ID] = true
	}
	return ids
}

// TestIntegrationInsideQuery proves item actually composes as a
// QueryConstraint inside a real query.Statement, matching the integration
// pattern statements/query's own tests use for bbox-query/around/id-query/
// newer/user/changed.
func TestIntegrationInsideQuery(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "cafe"}})

	gs := newGS()
	qs := query.New(1, map[string]string{"type": "node"}, gs)

	// item restricts to a pre-published set containing only nodes 1 and 2.
	restrict := New(1, map[string]string{"from": "restrict"}, gs)
	qs.AddStatement(restrict, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	pre := datatypes.NewSet()
	pre.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	rman.SwapSet("restrict", pre)

	qs.Execute(rman)

	got := rman.GetSet("_")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected nodes 1 and 2 only, got %+v", got)
	}
	for _, n := range got.Nodes[datatypes.UnindexedBucket] {
		if n.ID != 1 && n.ID != 2 {
			t.Fatalf("expected only ids 1/2, got node %+v", n)
		}
	}
}
