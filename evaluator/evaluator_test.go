package evaluator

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

func newLiteral(t *testing.T, gs *statement.GlobalSettings, value string) *Literal {
	t.Helper()
	s := NewLiteral(1, map[string]string{"value": value}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing literal(%q): %v", value, gs.Errors.StaticErrors())
	}
	return s.(*Literal)
}

func TestLiteralReturnsFixedValue(t *testing.T) {
	gs := newGS()
	l := newLiteral(t, gs, "hello")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := l.EvalString(rman, nil); got != "hello" {
		t.Fatalf("expected %q, got %q", "hello", got)
	}
}

func TestLiteralDefaultValueIsEmptyString(t *testing.T) {
	gs := newGS()
	l := newLiteral(t, gs, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := l.EvalString(rman, nil); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
}

func TestTagValueReadsFromFirstNode(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "_", "k": "amenity"}, gs).(*TagValue)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("_", set)

	if got := tv.EvalString(rman, nil); got != "cafe" {
		t.Fatalf("expected %q, got %q", "cafe", got)
	}
}

// TestTagValuePicksLowestIndexDeterministically proves the "sorted index"
// rule is load-bearing, not just untested plumbing: it seeds two indices
// with different tags and asserts the lower one always wins, repeated
// enough times that Go's randomized map iteration would eventually expose
// a missing sort.
func TestTagValuePicksLowestIndexDeterministically(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "_", "k": "amenity"}, gs).(*TagValue)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Nodes[datatypes.Index(200)] = []datatypes.NodeSkeleton{
		{ID: 2, Tags: map[string]string{"amenity": "bar"}},
	}
	set.Nodes[datatypes.Index(100)] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("_", set)

	for i := 0; i < 20; i++ {
		if got := tv.EvalString(rman, nil); got != "cafe" {
			t.Fatalf("expected the lowest-index node's tag %q deterministically, got %q (iteration %d)", "cafe", got, i)
		}
	}
}

func TestTagValueReadsFromFirstWay(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "_", "k": "highway"}, gs).(*TagValue)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 1, Tags: map[string]string{"highway": "residential"}},
	}
	rman.SwapSet("_", set)

	if got := tv.EvalString(rman, nil); got != "residential" {
		t.Fatalf("expected %q, got %q", "residential", got)
	}
}

func TestTagValueReadsFromFirstRelation(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "_", "k": "type"}, gs).(*TagValue)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 1, Tags: map[string]string{"type": "multipolygon"}},
	}
	rman.SwapSet("_", set)

	if got := tv.EvalString(rman, nil); got != "multipolygon" {
		t.Fatalf("expected %q, got %q", "multipolygon", got)
	}
}

func TestTagValueReturnsEmptyWhenSetMissing(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "nonexistent", "k": "amenity"}, gs).(*TagValue)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := tv.EvalString(rman, nil); got != "" {
		t.Fatalf("expected empty string for missing set, got %q", got)
	}
}

func TestTagValueReturnsEmptyWhenKeyMissing(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "_", "k": "amenity"}, gs).(*TagValue)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"shop": "bakery"}},
	}
	rman.SwapSet("_", set)

	if got := tv.EvalString(rman, nil); got != "" {
		t.Fatalf("expected empty string for missing key, got %q", got)
	}
}

func TestTagValueStaticErrorOnMissingK(t *testing.T) {
	gs := newGS()
	NewTagValue(1, map[string]string{"from": "_"}, gs)

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for missing k attribute")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `tag-value: attribute "k" must be set.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the missing-k message, got %v", gs.Errors.StaticErrors())
	}
}
