// This file ports per_member.h/.cc: the seven evaluators that read one
// *member* of a way or a relation rather than the element as a whole.
//
// Two of them are aggregators in shape — per_member(x) and per_vertex(x) run
// their one child once per member (per vertex) and join the answers with ";".
// The other five say something about the member the enclosing aggregator is
// on: pos() its one-based position, mtype() and ref() the type and the id of
// what it references, role() its role, and angle() the turn the way makes
// there.
//
// # How a member position fits an interface built for whole elements
//
// The C++ carries the position as a third parameter of Eval_Task::eval, in
// four extra overloads — eval(pos, data, key) for a way and a relation, each
// current and attic (evaluator.h:250-257). What matters is that those
// overloads have a *default*: `{ return eval(data, key); }`. A task that does
// not declare them therefore drops the position silently and evaluates as if
// there were none.
//
// That default is the whole design, and it is why the position is not a field
// of EvalContext the way the iterated key is. The key flows to every leaf; the
// position flows only through the tasks that declare the overloads, and four
// C++ headers declare them: this file's five member functions, Binary_Eval_Task
// (binary_operators.h:119-122, which is the twelve infix operators),
// Ternary_Eval_Task (ternary_operator.h:75-78), and the two tasks of
// unary_functions.h — Unary_Eval_Task (64-67) and Binary_Func_Eval_Task
// (160-163), which between them carry both prefix operators, all six string
// endomorphisms and the whole lrs_* family, since every one of those derives
// from Evaluator_Unary_Function or Evaluator_Binary_Function.
//
// What drops the position is everything else, and the aggregators are the
// clearest case: an aggregator's task is built once and holds a finished value
// (aggregators.cc:104's Const_Eval_Task), so `per_member(set(pos()))` folds
// with no member context and the pos() inside it answers "".
//
// MemberEvaluator reproduces that exactly, and it is the second time this
// rewrite has answered a question this way — GeometryEvaluator (geometry.go)
// is the first. An evaluator that reads or forwards a member position
// implements it beside Evaluator; every other evaluator implements only
// Evaluator; EvalAt is the call that finds out with a type assertion and falls
// back to EvalString, which is the C++'s `{ return eval(data, key); }` default
// written once. Three types implement it here, and they cover the same ground
// the four C++ headers do: MemberFunction below, PairOperator and Ternary
// (operators.go), and PrefixOperator (operators.go), which is what the
// endomorphisms and the one-argument lrs_* functions are built from.
//
// **The cost, stated plainly: forgetting to implement MemberEvaluator on an
// evaluator that should forward the position is a silent wrong answer rather
// than a compile error.** That is the same cost the C++ carries — there,
// forgetting to declare the four overloads has the identical effect — so the
// port inherits the original's failure mode rather than inventing one. It is
// not a theoretical cost: the first draft of this phase left PrefixOperator
// out, and `per_member(number(pos()))` quietly answered "NaN;NaN" where the
// C++ answers "1;2". The review that found it also found the test that had
// been written to match the mistake.
//
// # What this rewrite's data model changes
//
// role() needs no role-id map. The C++ Role_Eval_Task holds the
// Prepare_Task_Context's `map< uint32, string >` and looks the member's role id
// up in it, because a relation member there stores a role *id*; a
// datatypes.RelationMember carries the role string itself. The null-map branch
// (which answers "") therefore has no analogue and is not ported.
//
// mtype() needs no member_type_name either, for the same reason:
// RelationMember.Type is already "node", "way" or "relation".

package evaluator

import (
	"math"
	"strings"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

// The C++ statement names of the per-member evaluators.
const (
	perMemberName  = "eval-per-member"
	perVertexName  = "eval-per-vertex"
	posName        = "eval-pos"
	memberTypeName = "eval-membertype"
	refName        = "eval-ref"
	roleName       = "eval-role"
	angleName      = "eval-angle"
)

func init() {
	statement.Register(perMemberName, newPerMemberAggregator(perMemberName))
	statement.Register(perVertexName, newPerMemberAggregator(perVertexName))
	for name, def := range memberFunctionDefs {
		statement.Register(name, newMemberFunction(name, def))
	}
}

// MemberEvaluator is an Evaluator that also has a per-member valuation — the
// Go analogue of an Eval_Task that declares the four eval(pos, data, key)
// overloads. See the file doc comment for why it is an optional second
// interface rather than a widening of Evaluator.
type MemberEvaluator interface {
	Evaluator
	// EvalMember is the value of this evaluator for member pos of the element
	// ctx names. pos is zero-based, as the C++'s is.
	EvalMember(rman *resource.Manager, ctx *EvalContext, pos int) string
}

// EvalAt is Eval_Task::eval(pos, data, key): the per-member valuation of e
// when it has one, and its ordinary valuation when it has not — which is the
// C++ base class's `{ return eval(data, key); }` default, written once here
// instead of being inherited eight times there.
func EvalAt(rman *resource.Manager, ctx *EvalContext, pos int, e Evaluator) string {
	if me, ok := e.(MemberEvaluator); ok {
		return me.EvalMember(rman, ctx, pos)
	}
	return e.EvalString(rman, ctx)
}

// ---------------------------------------------------------------------
// per_member(...) and per_vertex(...)
// ---------------------------------------------------------------------

// PerMemberAggregator ports Per_Member_Aggregator (per_member.h:35-64) and its
// two instances. Like operators.go and aggregators.go, one struct carries what
// the C++ splits into a template family, since the two differ only in which
// positions they visit.
type PerMemberAggregator struct {
	statement.Base
	name string
	rhs  Evaluator
}

func newPerMemberAggregator(name string) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)

		a := &PerMemberAggregator{name: name}
		a.Init(lineNumber, gs.Errors, a)
		return a
	}
}

func (a *PerMemberAggregator) Name() string                   { return a.name }
func (a *PerMemberAggregator) ResultName() string             { return "" }
func (a *PerMemberAggregator) Execute(rman *resource.Manager) {}

// AddStatement ports Per_Member_Aggregator::add_statement (per_member.cc:
// 24-33). The message for a second evaluator child says "exactly one evaluator
// substatements", the same wording quirk aggregators.go preserves, because it
// is the same sentence copied.
func (a *PerMemberAggregator) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		a.Errors.AddStaticError(statement.SubstatementError(a.name, child.Name()))
		return
	}
	if a.rhs == nil {
		a.rhs = ev
		return
	}
	a.Errors.AddStaticError(a.name + " must have exactly one evaluator substatements.")
}

// EvalString ports Per_Member_Eval_Task (per_member.cc:63-108) and
// Per_Vertex_Eval_Task (per_member.cc:137-163).
//
// Neither task declares an overload for a node, an area or a derived element,
// and per_vertex declares none for a relation either, so those fall back to
// the no-element eval(key), which is "". A missing child gives "" as well: the
// C++ returns a null task there and never builds the aggregator at all.
func (a *PerMemberAggregator) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if a.rhs == nil || ctx == nil {
		return ""
	}

	eval := func(pos int) string { return EvalAt(rman, ctx, pos, a.rhs) }

	if a.name == perVertexName {
		if ctx.Way == nil {
			return ""
		}
		return joinVertices(ctx.Way.NodeRefs, eval)
	}

	switch {
	case ctx.Way != nil:
		return joinMembers(len(ctx.Way.NodeRefs), eval)
	case ctx.Relation != nil:
		return joinMembers(len(ctx.Relation.Members), eval)
	}
	return ""
}

// joinMembers is Per_Member_Eval_Task's body: every position, joined with ";".
// An element with no members gives "" rather than one empty field.
func joinMembers(count int, eval func(pos int) string) string {
	if count == 0 {
		return ""
	}
	parts := make([]string, 0, count)
	for i := 0; i < count; i++ {
		parts = append(parts, eval(i))
	}
	return strings.Join(parts, ";")
}

// joinVertices is Per_Vertex_Eval_Task's body: the *inner* vertices of a way,
// which are every position but the first and the last, plus the last one again
// when the way is closed. A way with two node references or fewer has no inner
// vertex and gives "".
func joinVertices(nds []datatypes.ObjectID, eval func(pos int) string) string {
	if len(nds) <= 2 {
		return ""
	}
	parts := []string{eval(1)}
	for i := 2; i < len(nds)-1; i++ {
		parts = append(parts, eval(i))
	}
	if nds[0] == nds[len(nds)-1] {
		parts = append(parts, eval(len(nds)-1))
	}
	return strings.Join(parts, ";")
}

// ---------------------------------------------------------------------
// pos(), mtype(), ref(), role() and angle()
// ---------------------------------------------------------------------

// memberFunctionDef is one entry of the C++'s Member_Function_Maker family:
// the QL function name that spells it, and how to read the member off the
// context. evalMember is only ever called with a way or a relation in ctx,
// since those are the only two the pos overloads exist for.
type memberFunctionDef struct {
	funcName   string
	evalMember func(rman *resource.Manager, ctx *EvalContext, pos int) string
}

// memberFunctionDefs maps each C++ statement name to its function name and
// semantics (per_member.h:225-501).
var memberFunctionDefs = map[string]memberFunctionDef{
	posName:        {"pos", evalPos},
	memberTypeName: {"mtype", evalMemberType},
	refName:        {"ref", evalRef},
	roleName:       {"role", evalRole},
	angleName:      {"angle", evalAngle},
}

// MemberFunction is one member-dependent evaluator.
type MemberFunction struct {
	statement.Base
	name string
	def  memberFunctionDef
}

func newMemberFunction(name string, def memberFunctionDef) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)

		f := &MemberFunction{name: name, def: def}
		f.Init(lineNumber, gs.Errors, f)
		return f
	}
}

func (f *MemberFunction) Name() string                   { return f.name }
func (f *MemberFunction) ResultName() string             { return "" }
func (f *MemberFunction) Execute(rman *resource.Manager) {}

// EvalString is every member function's `eval(const std::string* key)`, which
// each of the five defines as "". None of them declares the whole-element
// overloads, so with no member position in scope — that is, outside a
// per_member or a per_vertex — this is the answer whatever the element.
func (f *MemberFunction) EvalString(rman *resource.Manager, ctx *EvalContext) string { return "" }

// EvalMember is the four eval(pos, data, key) overloads. A context that is
// neither a way nor a relation cannot reach here through EvalAt, because only
// the two aggregators call it and both check the element type first; the guard
// stands for a direct call.
func (f *MemberFunction) EvalMember(rman *resource.Manager, ctx *EvalContext, pos int) string {
	if ctx == nil || (ctx.Way == nil && ctx.Relation == nil) {
		return ""
	}
	return f.def.evalMember(rman, ctx, pos)
}

// evalPos ports Pos_Eval_Task (per_member.h:236-247): the one-based position,
// for a way and a relation alike.
func evalPos(rman *resource.Manager, ctx *EvalContext, pos int) string {
	return int64ToString(int64(pos) + 1)
}

// evalMemberType ports Membertype_Eval_Task (per_member.h:288-299). A way's
// members are its node references, so every one of them is a "node" with no
// further question asked.
func evalMemberType(rman *resource.Manager, ctx *EvalContext, pos int) string {
	if ctx.Way != nil {
		return "node"
	}
	if pos >= len(ctx.Relation.Members) {
		return ""
	}
	return ctx.Relation.Members[pos].Type
}

// evalRef ports Ref_Eval_Task (per_member.h:340-351): the referenced element's
// id.
func evalRef(rman *resource.Manager, ctx *EvalContext, pos int) string {
	if ctx.Way != nil {
		if pos >= len(ctx.Way.NodeRefs) {
			return ""
		}
		return int64ToString(int64(ctx.Way.NodeRefs[pos]))
	}
	if pos >= len(ctx.Relation.Members) {
		return ""
	}
	return int64ToString(int64(ctx.Relation.Members[pos].Ref))
}

// evalRole ports Role_Eval_Task (per_member.h:397-411): a way's node reference
// has no role and answers "", and a relation member answers with its own. See
// the file doc comment on the role-id map this rewrite does not need.
func evalRole(rman *resource.Manager, ctx *EvalContext, pos int) string {
	if ctx.Way != nil {
		return ""
	}
	if pos >= len(ctx.Relation.Members) {
		return ""
	}
	return ctx.Relation.Members[pos].Role
}

// evalAngle ports Angle_Eval_Task (per_member.h:462-478, per_member.cc:
// 229-301): the turn the way makes at this vertex, in degrees, positive
// clockwise.
//
// Only a way answers — the task declares no relation overload — and only at a
// vertex that has a segment on each side, which is every position but the last
// unless the way is closed.
//
// Not ported: the cache the C++ keeps of the last way's cartesian list. It is
// there so that a per_vertex over one way converts each coordinate once
// instead of once per vertex, and it changes no answer.
func evalAngle(rman *resource.Manager, ctx *EvalContext, pos int) string {
	if ctx.Way == nil {
		return ""
	}
	nds := ctx.Way.NodeRefs
	closed := len(nds) > 0 && nds[0] == nds[len(nds)-1]
	if pos+1 < len(nds) || closed {
		return prettyprintedAngle(cartesiansOfWay(ElementGeometry(ctx, rman.Transaction())), pos)
	}
	return ""
}

// cartesiansOfWay is keep_cartesians_up_to_date (per_member.cc:290-301): one
// unit-sphere vector per way position, and nothing at all when the geometry is
// not a single line. An unknown position keeps the zero vector, which is what
// the C++'s default-constructed Cartesian is.
func cartesiansOfWay(g geometry.Geometry) []geo.Vec3 {
	if !g.HasLineGeometry() {
		return nil
	}
	positions := g.PointList()
	cached := make([]geo.Vec3, len(positions))
	for i, p := range positions {
		if p.Known {
			cached[i] = geo.Cartesian(p.Point())
		}
	}
	return cached
}

// prettyprintedAngle ports Angle_Eval_Task::prettyprinted_angle (per_member.cc:
// 268-287). The angle is between the segment ending at this vertex and the one
// leaving it; on the last vertex of a closed way the leaving segment is the
// way's first one, which is what the wrap to cached[1] is.
//
// The three preserved answers: position 0 has no incoming segment and is "";
// a degenerate segment (either cross product shorter than 1e-10) is "NaN",
// which is what an unknown position gives, since it keeps the zero vector; and
// a scalar product that rounding pushed outside [-1, 1] is "0.000" rather than
// the NaN acos would give.
//
// **The one place this port answers where the C++ does not.** A way whose
// geometry is not one unbroken line leaves the cartesian list empty
// (per_member.cc:290-301's else branch clears the cache), and the C++ then
// indexes an empty vector, which is undefined behavior rather than a value.
// The bounds test below makes that "", the same answer the position gets when
// there is no incoming segment.
func prettyprintedAngle(cached []geo.Vec3, pos int) string {
	if pos == 0 || pos >= len(cached) {
		return ""
	}
	prev, mid := cached[pos-1], cached[pos]
	next := cached[1]
	if pos+1 < len(cached) {
		next = cached[pos+1]
	}

	in := geo.Vec3{
		X: mid.Y*prev.Z - mid.Z*prev.Y,
		Y: mid.Z*prev.X - mid.X*prev.Z,
		Z: mid.X*prev.Y - mid.Y*prev.X,
	}
	lgIn := math.Sqrt(in.X*in.X + in.Y*in.Y + in.Z*in.Z)
	out := geo.Vec3{
		X: next.Y*mid.Z - next.Z*mid.Y,
		Y: next.Z*mid.X - next.X*mid.Z,
		Z: next.X*mid.Y - next.Y*mid.X,
	}
	lgOut := math.Sqrt(out.X*out.X + out.Y*out.Y + out.Z*out.Z)
	if lgIn < 1e-10 || lgOut < 1e-10 {
		return "NaN"
	}

	prod := (in.X*out.X + in.Y*out.Y + in.Z*out.Z) / lgIn / lgOut
	cw := (mid.X-prev.X)*out.X + (mid.Y-prev.Y)*out.Y + (mid.Z-prev.Z)*out.Z
	if math.Abs(prod) > 1 {
		return "0.000"
	}
	return fixedToString(math.Copysign(math.Acos(prod)/math.Acos(0)*90., cw), 3)
}
