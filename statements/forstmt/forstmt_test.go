package forstmt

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

// recorder is a substatement that records the contents of the group bound
// under `into` each time it runs — the only way to observe what `for` grouped,
// since the group's key is not exposed (see the package doc comment).
type recorder struct {
	statement.Base
	into   string
	groups [][]datatypes.ObjectID
}

func (r *recorder) Name() string       { return "recorder" }
func (r *recorder) ResultName() string { return "" }

func (r *recorder) Execute(rman *resource.Manager) {
	var ids []datatypes.ObjectID
	set := rman.GetSet(r.into)
	if set == nil {
		r.groups = append(r.groups, nil)
		return
	}
	for _, elems := range set.Nodes {
		for _, e := range elems {
			ids = append(ids, e.ID)
		}
	}
	for _, elems := range set.Ways {
		for _, e := range elems {
			ids = append(ids, e.ID)
		}
	}
	r.groups = append(r.groups, ids)
}

// newFor builds `for.from->.into (t[key]) { recorder }`.
func newFor(t *testing.T, gs *statement.GlobalSettings, from, into, key string) (*Statement, *recorder) {
	t.Helper()

	s := New(1, map[string]string{"from": from, "into": into}, gs).(*Statement)
	s.AddStatement(statement.Create("tag-value", 1, map[string]string{"k": key}, gs), "")

	rec := &recorder{into: into}
	rec.Init(1, gs.Errors, rec)
	s.AddStatement(rec, "")

	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	return s, rec
}

func TestGroupsElementsByEvaluatorValue(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "src", "grp", "amenity")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
		{ID: 2, Tags: map[string]string{"amenity": "pub"}},
		{ID: 3, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("src", src)

	s.Execute(rman)

	if len(rec.groups) != 2 {
		t.Fatalf("expected the body to run once per distinct value (2), ran %d times: %v",
			len(rec.groups), rec.groups)
	}
	// Groups run in sorted key order, so "cafe" comes before "pub".
	if len(rec.groups[0]) != 2 {
		t.Errorf("first group (cafe) = %v; want two elements", rec.groups[0])
	}
	if len(rec.groups[1]) != 1 || rec.groups[1][0] != 2 {
		t.Errorf("second group (pub) = %v; want just node 2", rec.groups[1])
	}
}

// Group order is the C++'s std::map ordering, which is the only ordering the
// statement guarantees.
func TestGroupsRunInSortedKeyOrder(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "src", "grp", "k")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"k": "c"}},
		{ID: 2, Tags: map[string]string{"k": "a"}},
		{ID: 3, Tags: map[string]string{"k": "b"}},
	}
	rman.SwapSet("src", src)

	s.Execute(rman)

	want := []datatypes.ObjectID{2, 3, 1} // a, b, c
	if len(rec.groups) != 3 {
		t.Fatalf("expected 3 groups, got %v", rec.groups)
	}
	for i, id := range want {
		if len(rec.groups[i]) != 1 || rec.groups[i][0] != id {
			t.Errorf("group %d = %v; want just node %d", i, rec.groups[i], id)
		}
	}
}

// Elements that share a missing tag share the "" group, rather than each
// getting their own — the evaluator's valuation is the key, whatever it is.
func TestElementsWithNoValueShareTheEmptyGroup(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "src", "grp", "amenity")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1},
		{ID: 2, Tags: map[string]string{"other": "x"}},
		{ID: 3, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("src", src)

	s.Execute(rman)

	if len(rec.groups) != 2 {
		t.Fatalf("expected 2 groups ({\"\", \"cafe\"}), got %v", rec.groups)
	}
	if len(rec.groups[0]) != 2 {
		t.Errorf(`the "" group = %v; want nodes 1 and 2`, rec.groups[0])
	}
}

// Mixed element types group together on a shared valuation, which is what makes
// `for` a grouping over the whole set rather than per container.
func TestGroupsAcrossElementTypes(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "src", "grp", "ref")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"ref": "A"}},
	}
	src.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 2, Tags: map[string]string{"ref": "A"}},
		{ID: 3, Tags: map[string]string{"ref": "B"}},
	}
	rman.SwapSet("src", src)

	s.Execute(rman)

	if len(rec.groups) != 2 {
		t.Fatalf("expected 2 groups, got %v", rec.groups)
	}
	if len(rec.groups[0]) != 2 {
		t.Errorf("group A = %v; want the node and the way together", rec.groups[0])
	}
}

// An empty input set means no groups at all, so the body never runs.
func TestEmptyInputRunsTheBodyZeroTimes(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "src", "grp", "amenity")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", datatypes.NewSet())

	s.Execute(rman)

	if len(rec.groups) != 0 {
		t.Fatalf("expected the body never to run, ran %d times", len(rec.groups))
	}
}

// from == into is the case for.cc:200 singles out: the base set is the content
// swapped out of `into`, not a fresh lookup.
func TestFromEqualToIntoGroupsTheOldIntoContents(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "_", "_", "amenity")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
		{ID: 2, Tags: map[string]string{"amenity": "pub"}},
	}
	rman.SwapSet("_", src)

	s.Execute(rman)

	if len(rec.groups) != 2 {
		t.Fatalf("expected 2 groups from the old into contents, got %v", rec.groups)
	}
}

// for.cc:182-183 returns before touching any set when there is no evaluator, so
// a pre-existing `into` binding survives untouched.
func TestNoEvaluatorLeavesIntoUntouched(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "src", "into": "grp"}, gs).(*Statement)
	// Attaching a non-evaluator first child records the error and leaves the
	// evaluator slot unset.
	rec := &recorder{into: "grp"}
	rec.Init(1, gs.Errors, rec)
	s.AddStatement(rec, "")
	requireError(t, gs, "A For statement must have an Evaluator as first sub-statement.")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	pre := datatypes.NewSet()
	pre.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 99}}
	rman.SwapSet("grp", pre)

	s.Execute(rman)

	out := rman.GetSet("grp")
	if out == nil || len(out.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the pre-existing into binding to survive, got %v", out)
	}
	if len(rec.groups) != 0 {
		t.Fatalf("expected the body never to run, ran %d times", len(rec.groups))
	}
}

// The first-child slot stays open after a rejected child, so a second
// non-evaluator produces the error again rather than being appended as a body
// statement (for.cc:54-57).
func TestFirstChildSlotStaysOpenAfterARejectedChild(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)

	first := &recorder{into: "_"}
	first.Init(1, gs.Errors, first)
	s.AddStatement(first, "")

	second := &recorder{into: "_"}
	second.Init(1, gs.Errors, second)
	s.AddStatement(second, "")

	count := 0
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "A For statement must have an Evaluator as first sub-statement." {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("expected the message twice (the slot stays open), got %d: %v",
			count, gs.Errors.StaticErrors())
	}
	if len(s.substatements) != 0 {
		t.Fatalf("expected no body statements, got %d", len(s.substatements))
	}
}

// A nil first child is how the QL parser reports an empty `for () {...}`.
func TestNilFirstChildIsTheSameError(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	s.AddStatement(nil, "")
	requireError(t, gs, "A For statement must have an Evaluator as first sub-statement.")
}

func TestNewerChildIsRejected(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	s.AddStatement(statement.Create("eval-literal", 1, map[string]string{"value": "x"}, gs), "")

	newer := &fakeNewer{}
	newer.Init(1, gs.Errors, newer)
	s.AddStatement(newer, "")

	requireError(t, gs, `"newer" can appear only inside "query" statements.`)
	if len(s.substatements) != 0 {
		t.Fatalf("expected the newer child not to be appended, got %d", len(s.substatements))
	}
}

// The grouping expression sees each element's own context, so grouping by a
// property function works as well as grouping by a tag.
func TestGroupingByAnElementProperty(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "src", "into": "grp"}, gs).(*Statement)
	s.AddStatement(statement.Create("eval-type", 1, nil, gs), "")
	rec := &recorder{into: "grp"}
	rec.Init(1, gs.Errors, rec)
	s.AddStatement(rec, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	src.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 3}}
	rman.SwapSet("src", src)

	s.Execute(rman)

	// Two groups: "node" then "way".
	if len(rec.groups) != 2 {
		t.Fatalf("expected 2 groups by type(), got %v", rec.groups)
	}
	if len(rec.groups[0]) != 2 || len(rec.groups[1]) != 1 {
		t.Errorf("expected the two nodes then the one way, got %v", rec.groups)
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

type fakeNewer struct {
	statement.Base
}

func (f *fakeNewer) Name() string                   { return "newer" }
func (f *fakeNewer) ResultName() string             { return "" }
func (f *fakeNewer) Execute(rman *resource.Manager) {}

// A `from` naming nothing falls back to the swapped-out `into` contents, which
// for a fresh manager is empty — so the body never runs (for.cc:201-203).
func TestMissingFromSetRunsTheBodyZeroTimes(t *testing.T) {
	gs := newGS()
	s, rec := newFor(t, gs, "nosuchset", "grp", "amenity")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	if len(rec.groups) != 0 {
		t.Fatalf("expected the body never to run, ran %d times", len(rec.groups))
	}
}

// A nil non-first child is silently dropped, matching for.cc:59's
// `else if (statement)` guard.
func TestNilBodyChildIsSilentlyDropped(t *testing.T) {
	gs := newGS()
	s := New(1, nil, gs).(*Statement)
	s.AddStatement(statement.Create("eval-literal", 1, map[string]string{"value": "x"}, gs), "")

	s.AddStatement(nil, "")

	if gs.Errors.HasStaticError() {
		t.Fatalf("expected no static error for a nil body child, got %v", gs.Errors.StaticErrors())
	}
	if len(s.substatements) != 0 {
		t.Fatalf("expected the nil child not to be appended, got %d", len(s.substatements))
	}
}

// Name and ResultName round out the Statement interface.
func TestNameAndResultName(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"into": "grp"}, gs).(*Statement)
	if s.Name() != "for" {
		t.Errorf("Name = %q; want %q", s.Name(), "for")
	}
	if s.ResultName() != "grp" {
		t.Errorf("ResultName = %q; want %q", s.ResultName(), "grp")
	}
}
