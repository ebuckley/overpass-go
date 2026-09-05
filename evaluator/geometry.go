// This file ports the evaluators whose value is a *geometry* rather than a
// string: item_geometry.h's geom() and length(), explicit_geometry.h's pt(),
// lstr() and poly(), geometry_endomorphisms.h's center(), trace() and hull(),
// and aggregators.h's gcat(). They are what writes `::geom=` on a derived
// element, and therefore what makes <point>, <vertex>, <linestring> and
// <group> reachable at all.
//
// # How a geometry-valued evaluator fits an interface built for strings
//
// The C++ splits the two in the type system: Evaluator::return_type() answers
// string or geometry, get_string_task() builds one kind of task and
// get_geometry_task() the other, and a Return_Type_Checker at parse time
// refuses an evaluator of the wrong kind where a caller needs the other. This
// rewrite has never ported Return_Type_Checker — ql/value.go's doc comment
// says why, and until this phase the reason was that every evaluator was
// string-valued and the check could not fail.
//
// GeometryEvaluator is the smallest thing that changes: an optional extra
// interface beside Evaluator, holding EvalGeometry. An evaluator that has a
// geometry valuation implements both; every other evaluator implements only
// Evaluator, and a caller that needs geometry finds out with a type
// assertion. `set-prop` in geometry mode does exactly that, and gcat, center,
// hull, trace, lstr and poly do it to their children.
//
// **The cost of the choice, stated plainly: a wrong-typed expression is
// caught at run time rather than at parse time, and is silent.** `make
// x(::geom=t["ref"])` records no static error here, where the C++ refuses it
// while parsing; the property is simply not set. In the other direction
// `make x(a=gcat(geom()))` gives an empty tag, because gcat's *string*
// valuation is "" — which is what the C++'s own null Eval_Task reads as too,
// so that half agrees. Adding the checker would mean giving every one of the
// forty-odd evaluators a return type and threading a checker through every
// maker, which is a change to a subsystem this phase does not otherwise
// touch. It is written down here and in PLAN.md instead.
//
// The string valuations of the geometry evaluators are the C++'s own, and
// they are odd on purpose: Evaluator_Geometry reads as the fixed text
// "<Opaque_Geometry>", Evaluator_Point as "<Point_Geometry>",
// Evaluator_Linestring as "<Linestring_Geometry>" and Evaluator_Polygon as
// "<Polygon_Geometry>" (item_geometry.h:165, explicit_geometry.h:120, 227,
// 341). center, hull, trace and gcat have no string task at all — their
// get_string_task returns a null pointer — which reads as "" everywhere a
// null task is held.

package evaluator

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

// The C++ statement names of the geometry evaluators.
const (
	geometryName   = "eval-geometry"
	lengthName     = "eval-length"
	pointName      = "eval-point"
	linestringName = "eval-linestring"
	polygonName    = "eval-polygon"
	centerName     = "eval-center"
	traceName      = "eval-trace"
	hullName       = "eval-hull"
	geomConcatName = "eval-geom-concat"
)

func init() {
	statement.Register(geometryName, NewItemGeometry)
	statement.Register(lengthName, NewLength)
	statement.Register(pointName, NewPoint)
	statement.Register(linestringName, newLineOrPolygon(linestringName))
	statement.Register(polygonName, newLineOrPolygon(polygonName))
	for name, def := range geometryEndomorphismDefs {
		statement.Register(name, newGeometryEndomorphism(name, def))
	}
	statement.Register(geomConcatName, NewGeomConcat)
}

// GeometryEvaluator is an Evaluator that also has a geometry valuation — the
// Go analogue of an Evaluator whose return_type() is Statement::geometry and
// whose get_geometry_task() is not null. See the file doc comment for why it
// is an optional second interface rather than a widening of Evaluator.
//
// ok is false for the C++'s null Opaque_Geometry pointer, which is not the
// same as a Null_Geometry: a null pointer means "there is no answer" and is
// skipped by every caller that folds several, while a Null_Geometry is an
// answer that happens to be empty.
type GeometryEvaluator interface {
	Evaluator
	EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geom geometry.Geometry, ok bool)
}

// ElementGeometry returns the geometry of the element ctx names, read out of
// txn. It is Set_With_Context::get_context's `current_geometry`
// (statements/evaluator.cc:220-443) together with new_opaque_geometry
// (254-330), which build the *full* geometry with no output mode to gate it.
//
// A node is its own coordinate; a way and a relation are what geomstore
// builds at DetailFull, which is the same Linestring / Partial_Way /
// Compound / Partial_Relation choice new_opaque_geometry makes; an area has
// none, because the C++ passes a null geometry pointer for one; and a derived
// element carries its own.
func ElementGeometry(ctx *EvalContext, txn store.Transaction) geometry.Geometry {
	switch {
	case !ctx.HasElement():
		return geometry.Null()
	case ctx.Node != nil:
		return geomstore.ForNode(*ctx.Node)
	case ctx.Way != nil:
		return geomstore.ForWay(*ctx.Way, txn, nil, geomstore.DetailFull)
	case ctx.Relation != nil:
		return geomstore.ForRelation(*ctx.Relation, txn, nil, geomstore.DetailFull)
	case ctx.Derived != nil:
		return ctx.Derived.Geom
	}
	return geometry.Null()
}

// ---------------------------------------------------------------------
// geom() and length()
// ---------------------------------------------------------------------

// ItemGeometry ports Evaluator_Geometry (item_geometry.h:118-172): the
// geometry of the current element.
type ItemGeometry struct {
	statement.Base
}

// NewItemGeometry constructs an eval-geometry. It takes no attributes.
func NewItemGeometry(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	statement.EvalAttributesArray(geometryName, map[string]string{}, attributes, gs.Errors)
	g := &ItemGeometry{}
	g.Init(lineNumber, gs.Errors, g)
	return g
}

func (g *ItemGeometry) Name() string                   { return geometryName }
func (g *ItemGeometry) ResultName() string             { return "" }
func (g *ItemGeometry) Execute(rman *resource.Manager) {}

// EvalString is the Const_Eval_Task of item_geometry.h:165 — a placeholder
// text rather than a serialization, and the C++'s own.
func (g *ItemGeometry) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	return "<Opaque_Geometry>"
}

// EvalGeometry ports Geometry_Geometry_Task (item_geometry.h:121-146). With no
// current element it has no answer at all, which is that task's `eval()`
// overload returning a null pointer.
func (g *ItemGeometry) EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	if !ctx.HasElement() {
		return geometry.Null(), false
	}
	return ElementGeometry(ctx, rman.Transaction()), true
}

// Length ports Evaluator_Length (item_geometry.h:186-238): the length of the
// current element's geometry in metres, to three decimal places.
//
// A node, an area and a derived element are "0" whatever they hold — the C++
// answers "0" for those three types without looking at the geometry at all,
// so a derived element carrying a line still has length "0".
type Length struct {
	statement.Base
}

// NewLength constructs an eval-length. It takes no attributes.
func NewLength(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	statement.EvalAttributesArray(lengthName, map[string]string{}, attributes, gs.Errors)
	l := &Length{}
	l.Init(lineNumber, gs.Errors, l)
	return l
}

func (l *Length) Name() string                   { return lengthName }
func (l *Length) ResultName() string             { return "" }
func (l *Length) Execute(rman *resource.Manager) {}

// EvalString ports Length_Eval_Task (item_geometry.h:189-211).
func (l *Length) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if ctx == nil || (ctx.Way == nil && ctx.Relation == nil) {
		return "0"
	}
	return fixedToString(geometry.LengthChecked(ElementGeometry(ctx, rman.Transaction()), func() {
		rman.HealthCheck(0, 0)
	}), 3)
}

// ---------------------------------------------------------------------
// pt(), lstr() and poly()
// ---------------------------------------------------------------------

// Point ports Evaluator_Point (explicit_geometry.h:41-129): a point at the
// latitude and longitude its two string-valued children evaluate to.
type Point struct {
	statement.Base
	lat, lon Evaluator
}

// NewPoint constructs an eval-point. It takes no attributes.
func NewPoint(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	statement.EvalAttributesArray(pointName, map[string]string{}, attributes, gs.Errors)
	p := &Point{}
	p.Init(lineNumber, gs.Errors, p)
	return p
}

func (p *Point) Name() string                   { return pointName }
func (p *Point) ResultName() string             { return "" }
func (p *Point) Execute(rman *resource.Manager) {}

// AddStatement ports Evaluator_Point::add_statement (explicit_geometry.cc:
// 84-104): the first evaluator child is the latitude, the second the
// longitude, and a third is a static error with the C++'s own wording.
func (p *Point) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		p.Errors.AddStaticError(statement.SubstatementError(pointName, child.Name()))
		return
	}
	if p.lat == nil {
		p.lat = ev
		return
	}
	if p.lon == nil {
		p.lon = ev
		return
	}
	p.Errors.AddStaticError("eval-point must have exactly two evaluator substatements.")
}

// EvalString is the Const_Eval_Task of explicit_geometry.h:120.
func (p *Point) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	return "<Point_Geometry>"
}

// EvalGeometry ports Eval_Point_Geometry_Task::make_point
// (explicit_geometry.cc:22-31): a coordinate outside the legal range, or one
// that is not a number, gives a Null_Geometry rather than an error.
func (p *Point) EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	if p.lat == nil || p.lon == nil {
		return geometry.Null(), true
	}
	lat, latOK := tryDouble(p.lat.EvalString(rman, ctx))
	lon, lonOK := tryDouble(p.lon.EvalString(rman, ctx))
	if latOK && lat >= -90 && lat <= 90 && lonOK && lon >= -180 && lon <= 180 {
		return geometry.Point(lat, lon), true
	}
	return geometry.Null(), true
}

// LineOrPolygon ports Evaluator_Linestring (explicit_geometry.h:134-238) and
// Evaluator_Polygon (243-357), which differ only in what they do with their
// children: a linestring takes the *center* of each child, a polygon takes
// each child's *line* and normalizes the result under the right-hand rule.
type LineOrPolygon struct {
	statement.Base
	name     string
	children []Evaluator
}

func newLineOrPolygon(name string) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)
		l := &LineOrPolygon{name: name}
		l.Init(lineNumber, gs.Errors, l)
		return l
	}
}

func (l *LineOrPolygon) Name() string                   { return l.name }
func (l *LineOrPolygon) ResultName() string             { return "" }
func (l *LineOrPolygon) Execute(rman *resource.Manager) {}

// AddStatement takes any number of evaluator children, which is
// Evaluator_Linestring::add_statement (explicit_geometry.cc:186-196).
func (l *LineOrPolygon) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		l.Errors.AddStaticError(statement.SubstatementError(l.name, child.Name()))
		return
	}
	l.children = append(l.children, ev)
}

// EvalString is the Const_Eval_Task of explicit_geometry.h:227 and 341.
func (l *LineOrPolygon) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if l.name == polygonName {
		return "<Polygon_Geometry>"
	}
	return "<Linestring_Geometry>"
}

// EvalGeometry ports make_linestring (explicit_geometry.cc:114-139) and
// make_polygon (219-244).
//
// Both skip a child that has no geometry valuation at all: the C++ drops a
// null get_geometry_task while it builds its task list (explicit_geometry.h:
// 229-238), so `lstr(pt(1,2), t["ref"])` is a line of one point rather than
// an error. A child that has a geometry but no center, or no line, is
// skipped the same way one step later.
func (l *LineOrPolygon) EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	if l.name == polygonName {
		var rings [][]geo.Point
		for _, child := range l.children {
			g, ok := childGeometry(child, rman, ctx)
			if !ok {
				continue
			}
			if line := g.LineGeometry(); len(line) >= 2 {
				rings = append(rings, line)
			}
		}
		return geometry.RHRPolygon(geometry.FreePolygon(rings)), true
	}

	var points []geo.Point
	for _, child := range l.children {
		g, ok := childGeometry(child, rman, ctx)
		if !ok {
			continue
		}
		if p, ok := g.Center(); ok {
			points = append(points, p)
		}
	}
	return geometry.Linestring(points), true
}

// childGeometry evaluates one child for its geometry, and reports false when
// the child has none to give — either because it is not a GeometryEvaluator
// (the C++'s null get_geometry_task) or because it answered with the C++'s
// null pointer.
func childGeometry(child Evaluator, rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	ge, ok := child.(GeometryEvaluator)
	if !ok {
		return geometry.Null(), false
	}
	return ge.EvalGeometry(rman, ctx)
}

// ---------------------------------------------------------------------
// center(), trace() and hull()
// ---------------------------------------------------------------------

// geometryEndomorphismDef is one entry of the C++'s
// Evaluator_Geometry_Endom_Syntax family: the QL function name and the
// process() that turns one geometry into another.
type geometryEndomorphismDef struct {
	funcName string
	process  func(geometry.Geometry, func()) geometry.Geometry
}

// geometryEndomorphismDefs maps each C++ statement name to its function name
// and semantics (geometry_endomorphisms.cc:28-79).
var geometryEndomorphismDefs = map[string]geometryEndomorphismDef{
	centerName: {"center", func(g geometry.Geometry, _ func()) geometry.Geometry { return processCenter(g) }},
	traceName:  {"trace", geometry.TraceChecked},
	hullName:   {"hull", func(g geometry.Geometry, _ func()) geometry.Geometry { return geometry.Hull(g) }},
}

// processCenter ports Evaluator_Center::process (geometry_endomorphisms.cc:
// 28-41): the center of the argument's bounding box, or nothing when it has
// no bounding box.
func processCenter(g geometry.Geometry) geometry.Geometry {
	if p, ok := g.Center(); ok {
		return geometry.Point(p.Lat, p.Lon)
	}
	return geometry.Null()
}

// GeometryEndomorphism ports Evaluator_Geometry_Unary_Function
// (unary_functions.h:75-92) and the three classes built on it: one geometry
// child, one geometry result.
type GeometryEndomorphism struct {
	statement.Base
	name    string
	process func(geometry.Geometry, func()) geometry.Geometry
	rhs     Evaluator
}

func newGeometryEndomorphism(name string, def geometryEndomorphismDef) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)
		e := &GeometryEndomorphism{name: name, process: def.process}
		e.Init(lineNumber, gs.Errors, e)
		return e
	}
}

func (e *GeometryEndomorphism) Name() string                   { return e.name }
func (e *GeometryEndomorphism) ResultName() string             { return "" }
func (e *GeometryEndomorphism) Execute(rman *resource.Manager) {}

// AddStatement ports Evaluator_Geometry_Unary_Function::add_statement
// (unary_functions.cc:57-70).
func (e *GeometryEndomorphism) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		e.Errors.AddStaticError(statement.SubstatementError(e.name, child.Name()))
		return
	}
	if e.rhs != nil {
		e.Errors.AddStaticError(e.name + " must have exactly one evaluator substatement.")
		return
	}
	e.rhs = ev
}

// EvalString is "": Evaluator_Geometry_Unary_Function::get_string_task
// returns a null pointer (unary_functions.h:86), and a null task reads as the
// empty string wherever one is held.
func (e *GeometryEndomorphism) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	return ""
}

// EvalGeometry ports Unary_Geometry_Eval_Task::eval (unary_functions.cc:
// 73-125) together with each process(): a child with no geometry gives no
// geometry, and the process runs on whatever the child gave otherwise.
func (e *GeometryEndomorphism) EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	if e.rhs == nil {
		return geometry.Null(), false
	}
	g, ok := childGeometry(e.rhs, rman, ctx)
	if !ok {
		return geometry.Null(), false
	}
	return e.process(g, func() { rman.HealthCheck(0, 0) }), true
}

// ---------------------------------------------------------------------
// gcat()
// ---------------------------------------------------------------------

// GeomConcat ports Evaluator_Geom_Concat_Value (aggregators.h:444-467): the
// one aggregator that folds geometries rather than strings, and therefore the
// one Phase 14 left out.
//
// It is an Evaluator_Aggregator like the other six — a named input set and
// one child evaluator, run once per element of that set — but its combiner is
// a Geometry_Aggregator, and all that combiner does is collect: the result is
// a Compound_Geometry with one component per element, in the C++'s container
// order, repetitions kept.
//
// It shares aggregators.go's cost difference: the fold runs again on each
// call, because this rewrite has no task-building phase to hold the answer.
type GeomConcat struct {
	statement.Base
	input string
	rhs   Evaluator
}

// NewGeomConcat constructs an eval-geom-concat. Attribute: from (default
// "_").
func NewGeomConcat(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_"}
	statement.EvalAttributesArray(geomConcatName, full, attributes, gs.Errors)

	g := &GeomConcat{input: full["from"]}
	g.Init(lineNumber, gs.Errors, g)
	return g
}

func (g *GeomConcat) Name() string                   { return geomConcatName }
func (g *GeomConcat) ResultName() string             { return "" }
func (g *GeomConcat) Execute(rman *resource.Manager) {}

// AddStatement is Evaluator_Aggregator::add_statement (aggregators.cc:37-46),
// the C++'s own "substatements" plural included.
func (g *GeomConcat) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		g.Errors.AddStaticError(statement.SubstatementError(geomConcatName, child.Name()))
		return
	}
	if g.rhs == nil {
		g.rhs = ev
		return
	}
	g.Errors.AddStaticError(geomConcatName + " must have exactly one evaluator substatements.")
}

// EvalString is "": get_string_task asks for a Value_Aggregator and gcat has
// none (aggregators.h:465), so the C++ returns a null task.
func (g *GeomConcat) EvalString(rman *resource.Manager, ctx *EvalContext) string { return "" }

// EvalGeometry ports Evaluator_Aggregator::get_geometry_task (aggregators.cc:
// 108-135) with gcat's own combiner (519-536). A missing child, a child with
// no geometry valuation, and a missing input set all give "no answer", which
// is the null task the C++ returns; a set with elements but no geometry among
// them gives an empty compound, because the combiner only makes one on its
// first component.
func (g *GeomConcat) EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	if g.rhs == nil {
		return geometry.Null(), false
	}
	if _, ok := g.rhs.(GeometryEvaluator); !ok {
		return geometry.Null(), false
	}
	set := rman.GetSet(g.input)
	if set == nil {
		return geometry.Null(), false
	}

	var comps []geometry.Geometry
	any := false
	consume := func(elemCtx *EvalContext) {
		c, ok := childGeometry(g.rhs, rman, elemCtx)
		if !ok {
			return
		}
		any = true
		comps = append(comps, c)
	}

	var iteration uint64
	evalOver(rman, &iteration, set.Nodes, consume, func(i datatypes.Index, n *datatypes.NodeSkeleton) *EvalContext { return NodeContext(i, n) })
	evalOver(rman, &iteration, set.AtticNodes, consume, func(i datatypes.Index, n *datatypes.NodeSkeleton) *EvalContext { return NodeContext(i, n) })
	evalOver(rman, &iteration, set.Ways, consume, func(i datatypes.Index, w *datatypes.WaySkeleton) *EvalContext { return WayContext(i, w) })
	evalOver(rman, &iteration, set.AtticWays, consume, func(i datatypes.Index, w *datatypes.WaySkeleton) *EvalContext { return WayContext(i, w) })
	evalOver(rman, &iteration, set.Relations, consume, func(i datatypes.Index, r *datatypes.RelationSkeleton) *EvalContext { return RelationContext(i, r) })
	evalOver(rman, &iteration, set.AtticRelations, consume, func(i datatypes.Index, r *datatypes.RelationSkeleton) *EvalContext { return RelationContext(i, r) })
	evalOver(rman, &iteration, set.Areas, consume, func(i datatypes.Index, a *datatypes.Area) *EvalContext { return AreaContext(i, a) })
	evalOver(rman, &iteration, set.Deriveds, consume, func(i datatypes.Index, d *datatypes.Derived) *EvalContext { return DerivedContext(i, d) })

	if !any {
		return geometry.Null(), false
	}
	return geometry.Compound(comps), true
}
