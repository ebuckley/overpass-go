package evaluator

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/resource"
	"overpass-go/statement"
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
	if got := l.EvalString(rman); got != "hello" {
		t.Fatalf("expected %q, got %q", "hello", got)
	}
}

func TestLiteralDefaultValueIsEmptyString(t *testing.T) {
	gs := newGS()
	l := newLiteral(t, gs, "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := l.EvalString(rman); got != "" {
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

	if got := tv.EvalString(rman); got != "cafe" {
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
		if got := tv.EvalString(rman); got != "cafe" {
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

	if got := tv.EvalString(rman); got != "residential" {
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

	if got := tv.EvalString(rman); got != "multipolygon" {
		t.Fatalf("expected %q, got %q", "multipolygon", got)
	}
}

func TestTagValueReturnsEmptyWhenSetMissing(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "nonexistent", "k": "amenity"}, gs).(*TagValue)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := tv.EvalString(rman); got != "" {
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

	if got := tv.EvalString(rman); got != "" {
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

func newBinaryOp(t *testing.T, gs *statement.GlobalSettings, op string, left, right statement.Statement) *BinaryOp {
	t.Helper()
	s := NewBinaryOp(1, map[string]string{"op": op}, gs)
	b := s.(*BinaryOp)
	b.AddStatement(left, "")
	b.AddStatement(right, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	return b
}

func TestBinaryOpEqualsTrue(t *testing.T) {
	gs := newGS()
	b := newBinaryOp(t, gs, "==", newLiteral(t, gs, "a"), newLiteral(t, gs, "a"))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := b.EvalString(rman); got != "1" {
		t.Fatalf("expected \"1\" for equal literals, got %q", got)
	}
}

func TestBinaryOpEqualsFalse(t *testing.T) {
	gs := newGS()
	b := newBinaryOp(t, gs, "==", newLiteral(t, gs, "a"), newLiteral(t, gs, "b"))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := b.EvalString(rman); got != "" {
		t.Fatalf("expected \"\" for unequal literals, got %q", got)
	}
}

func TestBinaryOpNotEqualsTrue(t *testing.T) {
	gs := newGS()
	b := newBinaryOp(t, gs, "!=", newLiteral(t, gs, "a"), newLiteral(t, gs, "b"))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := b.EvalString(rman); got != "1" {
		t.Fatalf("expected \"1\" for unequal literals with !=, got %q", got)
	}
}

func TestBinaryOpNotEqualsFalse(t *testing.T) {
	gs := newGS()
	b := newBinaryOp(t, gs, "!=", newLiteral(t, gs, "a"), newLiteral(t, gs, "a"))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := b.EvalString(rman); got != "" {
		t.Fatalf("expected \"\" for equal literals with !=, got %q", got)
	}
}

func TestBinaryOpStaticErrorOnBadOp(t *testing.T) {
	gs := newGS()
	NewBinaryOp(1, map[string]string{"op": "<="}, gs)

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a bad op")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `eval-binary-op: attribute "op" must be "==" or "!=".` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the bad-op message, got %v", gs.Errors.StaticErrors())
	}
}

func TestBinaryOpStaticErrorOnThirdChild(t *testing.T) {
	gs := newGS()
	s := NewBinaryOp(1, map[string]string{"op": "=="}, gs)
	b := s.(*BinaryOp)
	b.AddStatement(newLiteral(t, gs, "a"), "")
	b.AddStatement(newLiteral(t, gs, "b"), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors after two valid children: %v", gs.Errors.StaticErrors())
	}

	b.AddStatement(newLiteral(t, gs, "c"), "")
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a third child")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "Element <eval-literal> cannot appear as sub-element of <eval-binary-op>." {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the standard substatement-rejection message, got %v", gs.Errors.StaticErrors())
	}
}

// fakeNonEvaluator is a statement.Statement that does not implement
// Evaluator, used to exercise BinaryOp's AddStatement type-assertion
// rejection.
type fakeNonEvaluator struct {
	statement.Base
}

func (f *fakeNonEvaluator) Name() string                   { return "fake-non-evaluator" }
func (f *fakeNonEvaluator) ResultName() string             { return "_" }
func (f *fakeNonEvaluator) Execute(rman *resource.Manager) {}

func TestBinaryOpStaticErrorOnNonEvaluatorChild(t *testing.T) {
	gs := newGS()
	s := NewBinaryOp(1, map[string]string{"op": "=="}, gs)
	b := s.(*BinaryOp)

	n := &fakeNonEvaluator{}
	n.Init(1, gs.Errors, n)
	b.AddStatement(n, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a non-Evaluator child")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "Element <fake-non-evaluator> cannot appear as sub-element of <eval-binary-op>." {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the standard substatement-rejection message, got %v", gs.Errors.StaticErrors())
	}
}

// TestTagValueEqualsLiteralComposition exercises the realistic shape an
// `if` condition would use: TagValue == Literal.
func TestTagValueEqualsLiteralComposition(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"from": "_", "k": "amenity"}, gs)
	lit := newLiteral(t, gs, "cafe")
	b := newBinaryOp(t, gs, "==", tv, lit)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("_", set)

	if got := b.EvalString(rman); got != "1" {
		t.Fatalf("expected \"1\" for matching tag value, got %q", got)
	}

	set2 := datatypes.NewSet()
	set2.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "restaurant"}},
	}
	rman.SwapSet("_", set2)

	if got := b.EvalString(rman); got != "" {
		t.Fatalf("expected \"\" for non-matching tag value, got %q", got)
	}
}
