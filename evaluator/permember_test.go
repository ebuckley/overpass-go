package evaluator

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

// memStoreWithNodes is a store holding the given nodes, keyed by id, with
// their latitude and longitude.
func memStoreWithNodes(t *testing.T, coords map[datatypes.ObjectID][2]float64) store.Transaction {
	t.Helper()
	tx := store.NewMemTransaction()
	for id, c := range coords {
		tx.PutNode(datatypes.NodeSkeleton{ID: id, Lat: c[0], Lon: c[1]})
	}
	return tx
}

// newPerMember builds one of the two aggregators with a child.
func newPerMember(t *testing.T, gs *statement.GlobalSettings, name string, child Evaluator) *PerMemberAggregator {
	t.Helper()
	a := statement.Create(name, 1, nil, gs).(*PerMemberAggregator)
	a.AddStatement(child, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing %s: %v", name, gs.Errors.StaticErrors())
	}
	return a
}

// newMemberFn builds one of the five member functions.
func newMemberFn(t *testing.T, gs *statement.GlobalSettings, name string) *MemberFunction {
	t.Helper()
	f := statement.Create(name, 1, nil, gs).(*MemberFunction)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing %s: %v", name, gs.Errors.StaticErrors())
	}
	return f
}

// sampleRelation is a relation with three members of three kinds, each with a
// role, which is what tells mtype, ref and role apart.
func sampleRelation() datatypes.RelationSkeleton {
	return datatypes.RelationSkeleton{ID: 1, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 11, Role: "one"},
		{Type: "way", Ref: 22, Role: ""},
		{Type: "relation", Ref: 33, Role: "three"},
	}}
}

func TestPerMemberOverAWayVisitsEveryNodeReference(t *testing.T) {
	gs := newGS()
	a := newPerMember(t, gs, perMemberName, newMemberFn(t, gs, refName))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{50, 51, 52}}

	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != "50;51;52" {
		t.Fatalf("per_member(ref()) = %q, want %q", got, "50;51;52")
	}
}

func TestPerMemberOverARelationReadsTypeRefAndRole(t *testing.T) {
	gs := newGS()
	rel := sampleRelation()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	ctx := RelationContext(datatypes.UnindexedBucket, &rel)

	for _, c := range []struct{ fn, want string }{
		{posName, "1;2;3"},
		{memberTypeName, "node;way;relation"},
		{refName, "11;22;33"},
		{roleName, "one;;three"},
	} {
		a := newPerMember(t, gs, perMemberName, newMemberFn(t, gs, c.fn))
		if got := a.EvalString(rman, ctx); got != c.want {
			t.Errorf("per_member(%s) = %q, want %q", c.fn, got, c.want)
		}
	}
}

// TestPerMemberOverAWayCallsEveryMemberFunction pins the answers a way gives
// for the four non-geometric ones: its members are node references, so mtype()
// is always "node" and role() is always "".
func TestPerMemberOverAWayCallsEveryMemberFunction(t *testing.T) {
	gs := newGS()
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{50, 51}}
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	ctx := WayContext(datatypes.UnindexedBucket, &way)

	for _, c := range []struct{ fn, want string }{
		{posName, "1;2"},
		{memberTypeName, "node;node"},
		{refName, "50;51"},
		{roleName, ";"},
	} {
		a := newPerMember(t, gs, perMemberName, newMemberFn(t, gs, c.fn))
		if got := a.EvalString(rman, ctx); got != c.want {
			t.Errorf("per_member(%s) = %q, want %q", c.fn, got, c.want)
		}
	}
}

// TestPerMemberIsEmptyForEveryElementWithoutMembers pins the missing
// overloads: Per_Member_Eval_Task declares eval only for a way and a relation,
// so a node, an area and a derived element fall back to the no-element form.
func TestPerMemberIsEmptyForEveryElementWithoutMembers(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	node := datatypes.NodeSkeleton{ID: 1}
	area := datatypes.Area{ID: 1}
	derived := datatypes.Derived{ID: 1, Type: "x"}
	emptyWay := datatypes.WaySkeleton{ID: 1}

	for _, ctx := range []*EvalContext{
		nil,
		NodeContext(datatypes.UnindexedBucket, &node),
		AreaContext(datatypes.UnindexedBucket, &area),
		DerivedContext(datatypes.UnindexedBucket, &derived),
		WayContext(datatypes.UnindexedBucket, &emptyWay),
	} {
		a := newPerMember(t, gs, perMemberName, newMemberFn(t, gs, refName))
		if got := a.EvalString(rman, ctx); got != "" {
			t.Errorf("per_member(ref()) on %q = %q, want \"\"", ctx.TypeName(), got)
		}
	}
}

// TestPerVertexVisitsTheInnerVerticesOnly ports the three cases per_vertex
// distinguishes: too short to have an inner vertex, open, and closed.
func TestPerVertexVisitsTheInnerVerticesOnly(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	for _, c := range []struct {
		name string
		nds  []datatypes.ObjectID
		want string
	}{
		{"two nodes have no inner vertex", []datatypes.ObjectID{1, 2}, ""},
		{"open way drops the first and the last", []datatypes.ObjectID{1, 2, 3, 4}, "2;3"},
		{"closed way keeps the last as well", []datatypes.ObjectID{1, 2, 3, 1}, "2;3;1"},
	} {
		way := datatypes.WaySkeleton{ID: 1, NodeRefs: c.nds}
		a := newPerMember(t, gs, perVertexName, newMemberFn(t, gs, refName))
		if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != c.want {
			t.Errorf("%s: per_vertex(ref()) = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestPerVertexIsEmptyForARelation pins the overload per_vertex does not have.
// The C++ documents relations as "currently undefined" and answers "".
func TestPerVertexIsEmptyForARelation(t *testing.T) {
	gs := newGS()
	rel := sampleRelation()
	a := newPerMember(t, gs, perVertexName, newMemberFn(t, gs, refName))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	if got := a.EvalString(rman, RelationContext(datatypes.UnindexedBucket, &rel)); got != "" {
		t.Fatalf("per_vertex(ref()) on a relation = %q, want \"\"", got)
	}
}

// TestMemberFunctionOutsideAnAggregatorIsEmpty pins the answer with no member
// position in scope: every one of the five defines eval(key) as "", and none
// of them declares the whole-element overloads.
func TestMemberFunctionOutsideAnAggregatorIsEmpty(t *testing.T) {
	gs := newGS()
	rel := sampleRelation()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	ctx := RelationContext(datatypes.UnindexedBucket, &rel)

	for name := range memberFunctionDefs {
		f := newMemberFn(t, gs, name)
		if got := f.EvalString(rman, ctx); got != "" {
			t.Errorf("%s outside per_member = %q, want \"\"", name, got)
		}
	}
}

// TestBinaryOperatorForwardsTheMemberPosition is the reason PairOperator
// implements MemberEvaluator: without it `pos() + ":" + ref()` would answer
// ":" for every member.
func TestBinaryOperatorForwardsTheMemberPosition(t *testing.T) {
	gs := newGS()
	plus := func(lhs, rhs Evaluator) Evaluator {
		op := statement.Create("eval-plus", 1, nil, gs).(*PairOperator)
		op.AddStatement(lhs, "")
		op.AddStatement(rhs, "")
		return op
	}
	inner := plus(newMemberFn(t, gs, posName), newLiteral(t, gs, ":"))
	a := newPerMember(t, gs, perMemberName, plus(inner, newMemberFn(t, gs, refName)))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{50, 51}}

	want := "1:50;2:51"
	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != want {
		t.Fatalf("per_member(pos() + \":\" + ref()) = %q, want %q", got, want)
	}
}

// TestAUnaryFunctionForwardsTheMemberPosition pins that a one-argument
// function passes the position down. Unary_Eval_Task declares the four
// eval(pos, data, key) overloads and forwards through them
// (unary_functions.h:64-67, unary_functions.cc:106-127), and every string
// endomorphism, both prefix operators and the two one-argument lrs_* functions
// inherit that from Evaluator_Unary_Function.
func TestAUnaryFunctionForwardsTheMemberPosition(t *testing.T) {
	gs := newGS()
	number := statement.Create("eval-number", 1, nil, gs)
	number.AddStatement(newMemberFn(t, gs, posName), "")
	a := newPerMember(t, gs, perMemberName, number.(Evaluator))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{50, 51}}

	want := "1;2"
	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != want {
		t.Fatalf("per_member(number(pos())) = %q, want %q", got, want)
	}
}

// TestAnEvaluatorWithoutTheInterfaceDropsTheMemberPosition is the other half of
// the same choice, and it is a preserved quirk rather than a limitation. An
// aggregator's task is built once and holds a finished value
// (aggregators.cc:104's Const_Eval_Task), so it declares no eval(pos, ...)
// overload and the position stops there: the pos() inside it evaluates with no
// member context at all and answers "".
func TestAnEvaluatorWithoutTheInterfaceDropsTheMemberPosition(t *testing.T) {
	gs := newGS()
	agg := statement.Create("eval-set", 1, nil, gs)
	agg.AddStatement(newMemberFn(t, gs, posName), "")
	a := newPerMember(t, gs, perMemberName, agg.(Evaluator))

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 7}}
	rman.SwapSet("_", set)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{50, 51}}

	// The aggregator folds one element with no position, so pos() is "" and
	// set() has nothing to join -- twice, once per member.
	want := ";"
	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != want {
		t.Fatalf("per_member(set(pos())) = %q, want %q", got, want)
	}
}

// TestPerMemberAggregatorRefusesASecondEvaluator pins the C++'s own wording,
// including its "substatements" plural.
func TestPerMemberAggregatorRefusesASecondEvaluator(t *testing.T) {
	gs := newGS()
	a := newPerMember(t, gs, perMemberName, newMemberFn(t, gs, refName))
	a.AddStatement(newMemberFn(t, gs, posName), "")

	want := "eval-per-member must have exactly one evaluator substatements."
	if errs := gs.Errors.StaticErrors(); len(errs) != 1 || errs[0] != want {
		t.Fatalf("static errors = %v, want exactly [%q]", errs, want)
	}
}

// TestAngleOfARightAngledCorner checks the geometry half. The way turns
// through 90 degrees at its middle node; the sign says which way it turned.
func TestAngleOfARightAngledCorner(t *testing.T) {
	gs := newGS()
	a := newPerMember(t, gs, perVertexName, newMemberFn(t, gs, angleName))

	tx := memStoreWithNodes(t, map[datatypes.ObjectID][2]float64{
		1: {0.0, 0.0},
		2: {0.0, 1.0},
		3: {1.0, 1.0},
	})
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{1, 2, 3}}

	// One inner vertex, so one angle. At the equator a due-east leg followed
	// by a due-north one is a 90 degree left turn.
	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != "-90.000" {
		t.Fatalf("per_vertex(angle()) = %q, want %q", got, "-90.000")
	}
}

// TestAngleOfAStraightLineIsZero pins the degenerate branch's neighbor: three
// collinear points make no turn at all.
func TestAngleOfAStraightLineIsZero(t *testing.T) {
	gs := newGS()
	a := newPerMember(t, gs, perVertexName, newMemberFn(t, gs, angleName))

	tx := memStoreWithNodes(t, map[datatypes.ObjectID][2]float64{
		1: {0.0, 0.0},
		2: {0.0, 1.0},
		3: {0.0, 2.0},
	})
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{1, 2, 3}}

	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != "0.000" {
		t.Fatalf("per_vertex(angle()) = %q, want %q", got, "0.000")
	}
}

// TestAngleAtAnUnknownPositionIsNaN pins the zero-vector branch: the way is
// still one unbroken line, so the cartesian list is built, but the position
// past the end of the store keeps the zero vector and its cross product is
// degenerate.
func TestAngleAtAnUnknownPositionIsNaN(t *testing.T) {
	gs := newGS()
	a := newPerMember(t, gs, perVertexName, newMemberFn(t, gs, angleName))

	tx := memStoreWithNodes(t, map[datatypes.ObjectID][2]float64{
		1: {0.0, 0.0},
		2: {0.0, 1.0},
	})
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{1, 2, 3}}

	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != "NaN" {
		t.Fatalf("per_vertex(angle()) = %q, want %q", got, "NaN")
	}
}

// TestAngleWithoutAnyCoordinatesIsEmpty pins the one place this port answers
// where the C++ has no answer at all: a way with no known position has no
// cartesian list, and prettyprinted_angle then indexes an empty vector. See
// prettyprintedAngle's doc comment.
func TestAngleWithoutAnyCoordinatesIsEmpty(t *testing.T) {
	gs := newGS()
	a := newPerMember(t, gs, perVertexName, newMemberFn(t, gs, angleName))

	tx := memStoreWithNodes(t, nil)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	way := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{1, 2, 3}}

	if got := a.EvalString(rman, WayContext(datatypes.UnindexedBucket, &way)); got != "" {
		t.Fatalf("per_vertex(angle()) = %q, want \"\"", got)
	}
}
