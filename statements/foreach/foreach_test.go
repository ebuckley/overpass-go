package foreach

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

// countingFake is a minimal statement.Statement that, each time Execute
// runs, records how many elements it sees bound under `into` (asserted to
// be exactly one per foreach.cc's per-element loop body), and optionally
// also publishes a fixed set under a second, independent name (to exercise
// "a named set a body statement writes, other than into, persists after the
// loop").
type countingFake struct {
	statement.Base
	into string

	calls        *int
	elementCount *[]int // appended once per call: len(Nodes)+len(Ways)+... under `into`

	extraName string
	extraOnce *bool // if non-nil, only publish extraSet the first time Execute runs
	extraSet  *datatypes.Set
}

func (f *countingFake) Name() string       { return "counting-fake" }
func (f *countingFake) ResultName() string { return f.into }
func (f *countingFake) Execute(rman *resource.Manager) {
	*f.calls++
	set := rman.GetSet(f.into)
	*f.elementCount = append(*f.elementCount, totalElements(set))

	if f.extraName != "" && (f.extraOnce == nil || !*f.extraOnce) {
		if f.extraOnce != nil {
			*f.extraOnce = true
		}
		rman.SwapSet(f.extraName, f.extraSet)
	}
}

func totalElements(s *datatypes.Set) int {
	if s == nil {
		return 0
	}
	n := 0
	for _, v := range s.Nodes {
		n += len(v)
	}
	for _, v := range s.Ways {
		n += len(v)
	}
	for _, v := range s.Relations {
		n += len(v)
	}
	for _, v := range s.AtticNodes {
		n += len(v)
	}
	for _, v := range s.AtticWays {
		n += len(v)
	}
	for _, v := range s.AtticRelations {
		n += len(v)
	}
	for _, v := range s.Areas {
		n += len(v)
	}
	for _, v := range s.Deriveds {
		n += len(v)
	}
	return n
}

// fakeNewer stands in for a real "newer" statement.
type fakeNewer struct {
	statement.Base
}

func (f *fakeNewer) Name() string                   { return "newer" }
func (f *fakeNewer) ResultName() string             { return "_" }
func (f *fakeNewer) Execute(rman *resource.Manager) {}

func TestBodyRunsOncePerElementAcrossMultiTypeBaseSet(t *testing.T) {
	makeBaseSet := func() *datatypes.Set {
		set := datatypes.NewSet()
		set.Nodes[datatypes.Index(1)] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
		set.Ways[datatypes.Index(2)] = []datatypes.WaySkeleton{{ID: 10}}
		set.Relations[datatypes.Index(3)] = []datatypes.RelationSkeleton{{ID: 20}, {ID: 21}, {ID: 22}}
		return set
	}

	gs := newGS()
	s := New(1, map[string]string{"from": "src"}, gs).(*Statement)

	calls := 0
	var elementCounts []int
	child := &countingFake{into: "_", calls: &calls, elementCount: &elementCounts}
	child.Init(1, gs.Errors, child)
	s.AddStatement(child, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", makeBaseSet())
	s.Execute(rman)

	if calls != 6 {
		t.Fatalf("expected 6 total iterations (2 nodes + 1 way + 3 relations), got %d", calls)
	}
	for i, n := range elementCounts {
		if n != 1 {
			t.Fatalf("expected exactly 1 element bound under into on iteration %d, got %d", i, n)
		}
	}
}

func TestFromEqualsIntoUsesSwappedOutBaseSet(t *testing.T) {
	gs := newGS()
	// from defaults to "_", into defaults to "_": the special case where
	// foreach must iterate the very set it swapped out of its own result
	// name, not something separately bound under "src".
	s := New(1, map[string]string{}, gs).(*Statement)

	calls := 0
	var elementCounts []int
	child := &countingFake{into: "_", calls: &calls, elementCount: &elementCounts}
	child.Init(1, gs.Errors, child)
	s.AddStatement(child, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	base := datatypes.NewSet()
	base.Nodes[datatypes.Index(1)] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}
	rman.SwapSet("_", base)

	s.Execute(rman)

	if calls != 3 {
		t.Fatalf("expected 3 iterations (from==into falls back to the swapped-out base set), got %d", calls)
	}
}

func TestNamedSetWrittenByBodyOtherThanIntoPersistsAfterLoop(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"from": "src"}, gs).(*Statement)

	calls := 0
	var elementCounts []int
	extra := datatypes.NewSet()
	extra.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 99}}
	extraOnce := false
	child := &countingFake{
		into: "_", calls: &calls, elementCount: &elementCounts,
		extraName: "extra", extraOnce: &extraOnce, extraSet: extra,
	}
	child.Init(1, gs.Errors, child)
	s.AddStatement(child, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	base := datatypes.NewSet()
	base.Nodes[datatypes.Index(1)] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	rman.SwapSet("src", base)

	s.Execute(rman)

	got := rman.GetSet("extra")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 99 {
		t.Fatalf("expected \"extra\" published by the body to survive the loop, got %+v", got)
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
