package evaluator

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

// geomRman is a Manager over a small store: four nodes, a way through three of
// them, and a relation with one member of each type.
func geomRman(gs *statement.GlobalSettings) *resource.Manager {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 51, Lon: 7})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 52, Lon: 8})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 53, Lon: 9})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 1}, {Type: "way", Ref: 10}}})
	return resource.NewManager(resource.Limits{}, gs.Errors, tx)
}

// newGeomEval builds one evaluator by name with the given children attached,
// and returns it as a GeometryEvaluator.
func newGeomEval(t *testing.T, gs *statement.GlobalSettings, name string, children ...statement.Statement) GeometryEvaluator {
	t.Helper()
	s := statement.Create(name, 1, nil, gs)
	if s == nil {
		t.Fatalf("statement.Create(%q) returned nil", name)
	}
	for _, c := range children {
		s.AddStatement(c, "")
	}
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors building %s: %v", name, gs.Errors.StaticErrors())
	}
	ge, ok := s.(GeometryEvaluator)
	if !ok {
		t.Fatalf("%s is not a GeometryEvaluator", name)
	}
	return ge
}

// point builds a pt(lat, lon) evaluator out of two literals.
func point(t *testing.T, gs *statement.GlobalSettings, lat, lon string) statement.Statement {
	t.Helper()
	s := statement.Create(pointName, 1, nil, gs)
	s.AddStatement(newLiteral(t, gs, lat), "")
	s.AddStatement(newLiteral(t, gs, lon), "")
	return s
}

// ---------------------------------------------------------------------
// geom() and length()
// ---------------------------------------------------------------------

// TestItemGeometryReadsEachElementType pins what ElementGeometry builds for
// each of the five contexts an evaluator can be in.
func TestItemGeometryReadsEachElementType(t *testing.T) {
	gs := newGS()
	rman := geomRman(gs)
	g := newGeomEval(t, gs, geometryName)

	node, _ := rman.Transaction().NodeByID(1)
	if got, ok := g.EvalGeometry(rman, NodeContext(0, &node)); !ok || got.Kind() != geometry.KindPoint {
		t.Errorf("a node gave kind %v (ok=%v), want KindPoint", got.Kind(), ok)
	}

	way, _ := rman.Transaction().WayByID(10)
	if got, _ := g.EvalGeometry(rman, WayContext(0, &way)); len(got.LineGeometry()) != 3 {
		t.Errorf("a way gave %v, want a three-point line", got.LineGeometry())
	}

	rel, _ := rman.Transaction().RelationByID(20)
	if got, _ := g.EvalGeometry(rman, RelationContext(0, &rel)); len(got.Components()) != 2 {
		t.Errorf("a relation gave %d components, want 2", len(got.Components()))
	}

	area := datatypes.Area{ID: 1}
	if got, _ := g.EvalGeometry(rman, AreaContext(0, &area)); got.Kind() != geometry.KindNull {
		t.Errorf("an area gave kind %v, want KindNull", got.Kind())
	}

	derived := datatypes.Derived{Type: "d", ID: 1, Geom: geometry.Point(1, 2)}
	if got, _ := g.EvalGeometry(rman, DerivedContext(0, &derived)); got.Kind() != geometry.KindPoint {
		t.Errorf("a derived element gave kind %v, want its own KindPoint", got.Kind())
	}
}

// TestItemGeometryWithoutAnElementHasNoAnswer pins the null-pointer case: with
// no current element the C++ task returns 0, which is not a Null_Geometry.
func TestItemGeometryWithoutAnElementHasNoAnswer(t *testing.T) {
	gs := newGS()
	if _, ok := newGeomEval(t, gs, geometryName).EvalGeometry(geomRman(gs), nil); ok {
		t.Error("geom() with no current element should have no answer at all")
	}
}

// TestItemGeometryStringValuationIsThePlaceholder pins the C++'s own
// Const_Eval_Task text, which is what `make x(a=geom())` writes into a tag.
func TestItemGeometryStringValuationIsThePlaceholder(t *testing.T) {
	gs := newGS()
	got := newGeomEval(t, gs, geometryName).EvalString(geomRman(gs), nil)
	if got != "<Opaque_Geometry>" {
		t.Errorf("EvalString() = %q, want %q", got, "<Opaque_Geometry>")
	}
}

// TestLengthIsZeroForEveryTypeButWaysAndRelations pins Length_Eval_Task's
// per-type table, which answers "0" for a node without looking at any
// geometry.
func TestLengthIsZeroForEveryTypeButWaysAndRelations(t *testing.T) {
	gs := newGS()
	rman := geomRman(gs)
	l := statement.Create(lengthName, 1, nil, gs).(Evaluator)

	node, _ := rman.Transaction().NodeByID(1)
	if got := l.EvalString(rman, NodeContext(0, &node)); got != "0" {
		t.Errorf("a node gave %q, want %q", got, "0")
	}
	if got := l.EvalString(rman, nil); got != "0" {
		t.Errorf("no element gave %q, want %q", got, "0")
	}

	way, _ := rman.Transaction().WayByID(10)
	got := l.EvalString(rman, WayContext(0, &way))
	want := fixedToString(geometry.Length(geometry.Linestring(
		[]geo.Point{{Lat: 51, Lon: 7}, {Lat: 52, Lon: 8}, {Lat: 53, Lon: 9}})), 3)
	if got != want {
		t.Errorf("a way gave %q, want %q", got, want)
	}
}

// ---------------------------------------------------------------------
// pt(), lstr() and poly()
// ---------------------------------------------------------------------

// TestPointBuildsAPoint and the two after it pin make_point's range check,
// which answers with a Null_Geometry rather than an error.
func TestPointBuildsAPoint(t *testing.T) {
	gs := newGS()
	g := newGeomEval(t, gs, pointName, newLiteral(t, gs, "51.5"), newLiteral(t, gs, "7.25"))
	got, ok := g.EvalGeometry(geomRman(gs), nil)
	if !ok || got.Kind() != geometry.KindPoint {
		t.Fatalf("Kind() = %v (ok=%v), want KindPoint", got.Kind(), ok)
	}
	if p, _ := got.Center(); p != (geo.Point{Lat: 51.5, Lon: 7.25}) {
		t.Errorf("Center() = %+v, want 51.5/7.25", p)
	}
}

func TestPointOutOfRangeIsNull(t *testing.T) {
	gs := newGS()
	g := newGeomEval(t, gs, pointName, newLiteral(t, gs, "91"), newLiteral(t, gs, "7"))
	if got, _ := g.EvalGeometry(geomRman(gs), nil); got.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", got.Kind())
	}
}

func TestPointOfNonNumbersIsNull(t *testing.T) {
	gs := newGS()
	g := newGeomEval(t, gs, pointName, newLiteral(t, gs, "north"), newLiteral(t, gs, "east"))
	if got, _ := g.EvalGeometry(geomRman(gs), nil); got.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", got.Kind())
	}
}

// TestPointRefusesAThirdChild pins the static error, which has the same shape
// as every other "exactly N substatements" message.
func TestPointRefusesAThirdChild(t *testing.T) {
	gs := newGS()
	s := statement.Create(pointName, 1, nil, gs)
	s.AddStatement(newLiteral(t, gs, "51"), "")
	s.AddStatement(newLiteral(t, gs, "7"), "")
	s.AddStatement(newLiteral(t, gs, "9"), "")
	if !gs.Errors.HasStaticError() {
		t.Fatal("expected a static error for a third child")
	}
}

// TestLinestringTakesEachChildsCenter pins make_linestring: a child's *center*
// is what becomes a vertex, so a child that is itself a line contributes one
// point and not its own.
func TestLinestringTakesEachChildsCenter(t *testing.T) {
	gs := newGS()
	g := newGeomEval(t, gs, linestringName,
		point(t, gs, "51", "7"), point(t, gs, "52", "8"), point(t, gs, "53", "9"))
	got, _ := g.EvalGeometry(geomRman(gs), nil)
	if len(got.LineGeometry()) != 3 {
		t.Fatalf("LineGeometry() = %v, want three points", got.LineGeometry())
	}
}

// TestLinestringSkipsAChildWithNoGeometry pins the drop rule: the C++ throws
// away a null geometry task while it builds its list, so a string-valued child
// is silently absent rather than an error.
func TestLinestringSkipsAChildWithNoGeometry(t *testing.T) {
	gs := newGS()
	g := newGeomEval(t, gs, linestringName,
		point(t, gs, "51", "7"), newLiteral(t, gs, "not a geometry"), point(t, gs, "52", "8"))
	got, _ := g.EvalGeometry(geomRman(gs), nil)
	if len(got.LineGeometry()) != 2 {
		t.Errorf("LineGeometry() = %v, want the two real points", got.LineGeometry())
	}
}

// TestPolygonTakesEachChildsLine pins make_polygon, and that its result is
// already the right-hand-rule form rather than the free one.
func TestPolygonTakesEachChildsLine(t *testing.T) {
	gs := newGS()
	ring := newGeomEval(t, gs, linestringName,
		point(t, gs, "51.001", "7"), point(t, gs, "51", "6.999"),
		point(t, gs, "50.999", "7"), point(t, gs, "51", "7.001"))
	g := newGeomEval(t, gs, polygonName, ring.(statement.Statement))

	got, _ := g.EvalGeometry(geomRman(gs), nil)
	if got.Kind() != geometry.KindRHRPolygon {
		t.Fatalf("Kind() = %v, want KindRHRPolygon", got.Kind())
	}
	if len(got.MultilineGeometry()) != 1 || len(got.MultilineGeometry()[0]) != 5 {
		t.Errorf("MultilineGeometry() = %v, want one closed ring of five points", got.MultilineGeometry())
	}
}

// ---------------------------------------------------------------------
// center(), trace() and hull()
// ---------------------------------------------------------------------

// TestCenterOfALine pins Evaluator_Center::process, which is the center of the
// argument's bounding box and not the middle of its points.
func TestCenterOfALine(t *testing.T) {
	gs := newGS()
	line := newGeomEval(t, gs, linestringName,
		point(t, gs, "51", "7"), point(t, gs, "52", "8"), point(t, gs, "51.1", "7.1"))
	g := newGeomEval(t, gs, centerName, line.(statement.Statement))

	got, _ := g.EvalGeometry(geomRman(gs), nil)
	if p, ok := got.Center(); !ok || p != (geo.Point{Lat: 51.5, Lon: 7.5}) {
		t.Errorf("Center() = %+v, want 51.5/7.5", p)
	}
}

// TestCenterOfNothingIsNull pins the other branch of the same process.
func TestCenterOfNothingIsNull(t *testing.T) {
	gs := newGS()
	g := newGeomEval(t, gs, centerName, statement.Create(linestringName, 1, nil, gs))
	if got, _ := g.EvalGeometry(geomRman(gs), nil); got.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", got.Kind())
	}
}

// TestGeometryEndomorphismWithoutAChildHasNoAnswer pins that a missing child
// gives the C++'s null pointer rather than an empty geometry.
func TestGeometryEndomorphismWithoutAChildHasNoAnswer(t *testing.T) {
	gs := newGS()
	for _, name := range []string{centerName, traceName, hullName} {
		if _, ok := newGeomEval(t, gs, name).EvalGeometry(geomRman(gs), nil); ok {
			t.Errorf("%s with no child should have no answer", name)
		}
	}
}

// TestGeometryEndomorphismHasNoStringValuation pins that get_string_task
// returns a null task for all three, which reads as "".
func TestGeometryEndomorphismHasNoStringValuation(t *testing.T) {
	gs := newGS()
	for _, name := range []string{centerName, traceName, hullName, geomConcatName} {
		s := statement.Create(name, 1, nil, gs).(Evaluator)
		if got := s.EvalString(geomRman(gs), nil); got != "" {
			t.Errorf("%s.EvalString() = %q, want %q", name, got, "")
		}
	}
}

// TestGeometryEndomorphismRefusesASecondChild pins the static error.
func TestGeometryEndomorphismRefusesASecondChild(t *testing.T) {
	gs := newGS()
	s := statement.Create(hullName, 1, nil, gs)
	s.AddStatement(point(t, gs, "51", "7"), "")
	s.AddStatement(point(t, gs, "52", "8"), "")
	if !gs.Errors.HasStaticError() {
		t.Fatal("expected a static error for a second child")
	}
	want := "eval-hull must have exactly one evaluator substatement."
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		found = found || msg == want
	}
	if !found {
		t.Errorf("expected %q, got %v", want, gs.Errors.StaticErrors())
	}
}

// ---------------------------------------------------------------------
// gcat()
// ---------------------------------------------------------------------

// gcatOver builds `gcat(geom())` over a named set and evaluates it.
func gcatOver(t *testing.T, gs *statement.GlobalSettings, rman *resource.Manager, from string) (geometry.Geometry, bool) {
	t.Helper()
	attrs := map[string]string{}
	if from != "" {
		attrs["from"] = from
	}
	s := statement.Create(geomConcatName, 1, attrs, gs)
	s.AddStatement(statement.Create(geometryName, 1, nil, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	return s.(GeometryEvaluator).EvalGeometry(rman, nil)
}

// TestGeomConcatFoldsASetInContainerOrder pins the whole aggregator: one
// component per element, nodes before ways before relations before derived
// elements.
func TestGeomConcatFoldsASetInContainerOrder(t *testing.T) {
	gs := newGS()
	rman := geomRman(gs)

	set := datatypes.NewSet()
	node, _ := rman.Transaction().NodeByID(1)
	way, _ := rman.Transaction().WayByID(10)
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{node}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{way}
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{Type: "d", ID: 1, Geom: geometry.Point(1, 2)}}
	rman.SwapSet("_", set)

	got, ok := gcatOver(t, gs, rman, "")
	if !ok {
		t.Fatal("gcat over a set with three elements should have an answer")
	}
	comps := got.Components()
	if len(comps) != 3 {
		t.Fatalf("Components() = %d, want 3", len(comps))
	}
	if comps[0].Kind() != geometry.KindPoint || comps[1].Kind() != geometry.KindWay ||
		comps[2].Kind() != geometry.KindPoint {
		t.Errorf("component kinds = %v %v %v, want point, way, point",
			comps[0].Kind(), comps[1].Kind(), comps[2].Kind())
	}
}

// TestGeomConcatOfAnEmptySetHasNoAnswer pins the combiner detail that makes
// `make hull(::geom=hull(gcat(geom())))` over nothing print an element with no
// geometry: the compound is only made on the first component, so with none
// there is no answer at all.
func TestGeomConcatOfAnEmptySetHasNoAnswer(t *testing.T) {
	gs := newGS()
	rman := geomRman(gs)
	rman.SwapSet("_", datatypes.NewSet())
	if _, ok := gcatOver(t, gs, rman, ""); ok {
		t.Error("gcat over an empty set should have no answer")
	}
}

// TestGeomConcatOfAMissingSetHasNoAnswer pins the same for a set that was
// never written.
func TestGeomConcatOfAMissingSetHasNoAnswer(t *testing.T) {
	gs := newGS()
	if _, ok := gcatOver(t, gs, geomRman(gs), "never_written"); ok {
		t.Error("gcat over a set that does not exist should have no answer")
	}
}

// TestGeomConcatWithAStringChildHasNoAnswer pins the run-time half of the
// choice geometry.go documents: a child with no geometry valuation is not a
// static error here, and the aggregator simply has nothing to fold.
func TestGeomConcatWithAStringChildHasNoAnswer(t *testing.T) {
	gs := newGS()
	rman := geomRman(gs)
	s := statement.Create(geomConcatName, 1, nil, gs)
	s.AddStatement(newLiteral(t, gs, "not a geometry"), "")
	if _, ok := s.(GeometryEvaluator).EvalGeometry(rman, nil); ok {
		t.Error("gcat over a string-valued child should have no answer")
	}
}
