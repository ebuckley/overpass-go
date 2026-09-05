// This file ports the operator half of the C++ expression sub-language:
// binary_operators.h/.cc (the twelve infix operators), unary_operators.h/.cc
// (the two prefix operators) and ternary_operator.h/.cc.
//
// Shape difference, deliberate: C++ gives every operator its own class, all
// generated from one template family (Evaluator_Pair_Operator_Syntax<
// Evaluator_ >, Evaluator_Prefix_Operator_Syntax< Evaluator_ >), each supplying
// a stmt_name, a stmt_operator and a process() implementation. Go has no such
// template, so each family is one struct here, holding the name, token and
// process function it was built with, and every C++ class name is registered
// against it. The observable contract — one distinct statement name per
// operator, each with its own process semantics — is unchanged.
//
// Not ported from these files: dump_xml/dump_compact_ql (there is no
// serialization layer), get_operator_priority (used only by those dump methods
// — the QL parser has its own priority table, ported in ql/tree.go), and
// return_type, which this rewrite reads off the Go type instead (see
// geometry.go). Of the fifteen operators only the ternary one has a geometry
// valuation, in the C++ as here; Phase 17's corpus is what asked for it.

package evaluator

import (
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	for name, def := range pairOperatorDefs {
		statement.Register(name, newPairOperator(name, def))
	}
	for name, def := range prefixOperatorDefs {
		statement.Register(name, newPrefixOperator(name, def))
	}
	statement.Register(ternaryName, NewTernary)
}

// ---------------------------------------------------------------------
// Binary (infix) operators — binary_operators.h/.cc
// ---------------------------------------------------------------------

// operatorDef is one entry of the C++ template family: the QL token that
// spells the operator, and its process() implementation.
type operatorDef struct {
	token   string
	process func(lhs, rhs string) string
}

// pairOperatorDefs maps each C++ statement name (Evaluator_::stmt_name()) to
// its token and semantics. The names, tokens and pairings are exactly
// binary_operators.h's.
var pairOperatorDefs = map[string]operatorDef{
	"eval-and":           {"&&", processAnd},
	"eval-or":            {"||", processOr},
	"eval-equal":         {"==", processEqual},
	"eval-not-equal":     {"!=", processNotEqual},
	"eval-less":          {"<", processLess},
	"eval-less-equal":    {"<=", processLessEqual},
	"eval-greater":       {">", processGreater},
	"eval-greater-equal": {">=", processGreaterEqual},
	"eval-plus":          {"+", processPlus},
	"eval-minus":         {"-", processMinus},
	"eval-times":         {"*", processTimes},
	"eval-divided-by":    {"/", processDivided},
}

// PairOperator ports Evaluator_Pair_Operator (binary_operators.cc:24-38) and
// its syntax template: an evaluator with exactly two evaluator children,
// combining their valuations through process.
type PairOperator struct {
	statement.Base
	name     string
	token    string
	process  func(lhs, rhs string) string
	lhs, rhs Evaluator
}

func newPairOperator(name string, def operatorDef) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)

		op := &PairOperator{name: name, token: def.token, process: def.process}
		op.Init(lineNumber, gs.Errors, op)
		return op
	}
}

func (o *PairOperator) Name() string                   { return o.name }
func (o *PairOperator) ResultName() string             { return "" }
func (o *PairOperator) Execute(rman *resource.Manager) {}

// AddStatement ports Evaluator_Pair_Operator::add_statement
// (binary_operators.cc:27-38): a non-evaluator child is a substatement_error,
// the first two evaluator children become lhs and rhs, and a third is
// "<name> must have exactly two evaluator substatements."
func (o *PairOperator) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		o.Errors.AddStaticError(statement.SubstatementError(o.name, child.Name()))
		return
	}
	switch {
	case o.lhs == nil:
		o.lhs = ev
	case o.rhs == nil:
		o.rhs = ev
	default:
		o.Errors.AddStaticError(o.name + " must have exactly two evaluator substatements.")
	}
}

// EvalString ports Binary_Eval_Task::eval (binary_operators.cc:74-77 and its
// per-type overloads, which are all the same line): evaluate both children
// against the same context and combine them. A missing child contributes the
// empty string rather than short-circuiting — the C++ passes "" for a null
// task too, and its own doc comments note that both arguments are always
// evaluated even for && and ||.
func (o *PairOperator) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	var lhs, rhs string
	if o.lhs != nil {
		lhs = o.lhs.EvalString(rman, ctx)
	}
	if o.rhs != nil {
		rhs = o.rhs.EvalString(rman, ctx)
	}
	return o.process(lhs, rhs)
}

// EvalMember is the same combination made at one member position, and is
// Binary_Eval_Task's four eval(pos, data, key) overloads (binary_operators.h:
// 119-122). See permember.go's doc comment for which evaluators pass a member
// position down and what it costs to forget one.
func (o *PairOperator) EvalMember(rman *resource.Manager, ctx *EvalContext, pos int) string {
	var lhs, rhs string
	if o.lhs != nil {
		lhs = EvalAt(rman, ctx, pos, o.lhs)
	}
	if o.rhs != nil {
		rhs = EvalAt(rman, ctx, pos, o.rhs)
	}
	return o.process(lhs, rhs)
}

// boolResult is the C++ operators' "1"/"0" convention. Note that it is *not*
// the same as the empty-string-for-false convention: every comparison here
// yields the string "0" when false, which is itself falsy under
// StringRepresentsBooleanTrue, so composing them still works.
func boolResult(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func processAnd(lhs, rhs string) string {
	return boolResult(StringRepresentsBooleanTrue(lhs) && StringRepresentsBooleanTrue(rhs))
}

func processOr(lhs, rhs string) string {
	return boolResult(StringRepresentsBooleanTrue(lhs) || StringRepresentsBooleanTrue(rhs))
}

// compareOperands is the coercion ladder every comparison operator in
// binary_operators.cc walks: try both operands as int64 first, then as
// double, and only then compare as strings. Which rung is used matters — it is
// why "1" == "1.0" is true (both are int64? no: "1.0" is not an int64, so the
// double rung compares 1.0 == 1.0) and why "10" < "9" is false (int64 rung)
// while "10a" < "9a" is true (string rung).
//
// cmp receives -1, 0 or +1 in the usual ordering sense.
func compareOperands(lhs, rhs string, cmp func(int) bool) string {
	if l, ok := tryInt64(lhs); ok {
		if r, ok := tryInt64(rhs); ok {
			switch {
			case l < r:
				return boolResult(cmp(-1))
			case l > r:
				return boolResult(cmp(1))
			default:
				return boolResult(cmp(0))
			}
		}
	}
	if l, ok := tryDouble(lhs); ok {
		if r, ok := tryDouble(rhs); ok {
			// A NaN operand compares false under every C++ relational
			// operator, so it must not fall through to the string rung; the
			// three-way branch below reports "unordered" as none of <, > or ==,
			// which reproduces that.
			switch {
			case l < r:
				return boolResult(cmp(-1))
			case l > r:
				return boolResult(cmp(1))
			case l == r:
				return boolResult(cmp(0))
			default:
				return boolResult(false)
			}
		}
	}
	switch {
	case lhs < rhs:
		return boolResult(cmp(-1))
	case lhs > rhs:
		return boolResult(cmp(1))
	default:
		return boolResult(cmp(0))
	}
}

func processEqual(lhs, rhs string) string {
	return compareOperands(lhs, rhs, func(c int) bool { return c == 0 })
}

func processNotEqual(lhs, rhs string) string {
	// binary_operators.cc:225-239 inverts the *equality* result rather than
	// testing inequality directly, which matters only for a NaN operand: "nan"
	// != "nan" is 1 there, where a naive "not ordered-equal" would also say 1.
	// Both agree, so this is written as the plain inversion of processEqual.
	return boolResult(processEqual(lhs, rhs) == "0")
}

func processLess(lhs, rhs string) string {
	return compareOperands(lhs, rhs, func(c int) bool { return c < 0 })
}

func processLessEqual(lhs, rhs string) string {
	return compareOperands(lhs, rhs, func(c int) bool { return c <= 0 })
}

func processGreater(lhs, rhs string) string {
	return compareOperands(lhs, rhs, func(c int) bool { return c > 0 })
}

func processGreaterEqual(lhs, rhs string) string {
	return compareOperands(lhs, rhs, func(c int) bool { return c >= 0 })
}

// processPlus ports Evaluator_Plus::process (binary_operators.cc:339-353):
// integer addition, else floating-point addition, else string concatenation.
// Plus is the only arithmetic operator with a string fallback.
func processPlus(lhs, rhs string) string {
	if l, ok := tryInt64(lhs); ok {
		if r, ok := tryInt64(rhs); ok {
			return int64ToString(l + r)
		}
	}
	if l, ok := tryDouble(lhs); ok {
		if r, ok := tryDouble(rhs); ok {
			return toString(l + r)
		}
	}
	return lhs + rhs
}

// processMinus ports Evaluator_Minus::process (binary_operators.cc:360-374):
// like plus, but non-numeric operands give "NaN" rather than concatenating.
func processMinus(lhs, rhs string) string {
	if l, ok := tryInt64(lhs); ok {
		if r, ok := tryInt64(rhs); ok {
			return int64ToString(l - r)
		}
	}
	if l, ok := tryDouble(lhs); ok {
		if r, ok := tryDouble(rhs); ok {
			return toString(l - r)
		}
	}
	return "NaN"
}

// processTimes ports Evaluator_Times::process (binary_operators.cc:381-395).
func processTimes(lhs, rhs string) string {
	if l, ok := tryInt64(lhs); ok {
		if r, ok := tryInt64(rhs); ok {
			return int64ToString(l * r)
		}
	}
	if l, ok := tryDouble(lhs); ok {
		if r, ok := tryDouble(rhs); ok {
			return toString(l * r)
		}
	}
	return "NaN"
}

// processDivided ports Evaluator_Divided::process (binary_operators.cc:402-419),
// which carries the comment "On purpose no int64 detection" — so 7/2 is 3.5,
// not 3, and division by zero is "inf" rather than a trap.
func processDivided(lhs, rhs string) string {
	if l, ok := tryDouble(lhs); ok {
		if r, ok := tryDouble(rhs); ok {
			return toString(l / r)
		}
	}
	return "NaN"
}

// ---------------------------------------------------------------------
// Unary (prefix) operators — unary_operators.h/.cc
// ---------------------------------------------------------------------

// prefixOperatorDefs maps each C++ statement name to its token and semantics.
// The process functions ignore their lhs, so operatorDef is reused with a
// two-argument shape.
var prefixOperatorDefs = map[string]operatorDef{
	"eval-not":    {"!", func(_, rhs string) string { return processNot(rhs) }},
	"eval-negate": {"-", func(_, rhs string) string { return processNegate(rhs) }},
}

// PrefixOperator ports Evaluator_Prefix_Operator and its syntax template: an
// evaluator with exactly one evaluator child, written in prefix notation.
type PrefixOperator struct {
	statement.Base
	name    string
	token   string
	process func(lhs, rhs string) string
	rhs     Evaluator
}

func newPrefixOperator(name string, def operatorDef) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		statement.EvalAttributesArray(name, map[string]string{}, attributes, gs.Errors)

		op := &PrefixOperator{name: name, token: def.token, process: def.process}
		op.Init(lineNumber, gs.Errors, op)
		return op
	}
}

func (o *PrefixOperator) Name() string                   { return o.name }
func (o *PrefixOperator) ResultName() string             { return "" }
func (o *PrefixOperator) Execute(rman *resource.Manager) {}

// AddStatement ports Evaluator_Unary_Function::add_statement
// (unary_functions.cc:26-33): one evaluator child, a substatement_error for a
// non-evaluator, and "<name> must have exactly one evaluator substatement."
// for a second.
func (o *PrefixOperator) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		o.Errors.AddStaticError(statement.SubstatementError(o.name, child.Name()))
		return
	}
	if o.rhs != nil {
		o.Errors.AddStaticError(o.name + " must have exactly one evaluator substatement.")
		return
	}
	o.rhs = ev
}

// EvalString evaluates the single child against ctx and applies process. A
// missing child contributes the empty string, as in the binary case.
func (o *PrefixOperator) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	var rhs string
	if o.rhs != nil {
		rhs = o.rhs.EvalString(rman, ctx)
	}
	return o.process("", rhs)
}

// EvalMember is the same at one member position, and is Unary_Eval_Task's four
// eval(pos, data, key) overloads (unary_functions.h:64-67,
// unary_functions.cc:106-127). It covers more than the two prefix operators:
// the string endomorphisms of endomorphisms.go and the two one-argument
// members of the lrs_* family in setlist.go are all PrefixOperator, and the
// C++ classes they port (Evaluator_String_Endom_Syntax,
// Evaluator_Unary_Set_List_Operator_Syntax) all derive from
// Evaluator_Unary_Function and inherit exactly this.
func (o *PrefixOperator) EvalMember(rman *resource.Manager, ctx *EvalContext, pos int) string {
	var rhs string
	if o.rhs != nil {
		rhs = EvalAt(rman, ctx, pos, o.rhs)
	}
	return o.process("", rhs)
}

// processNot ports Evaluator_Not::process (unary_operators.cc:52-55).
func processNot(rhs string) string {
	return boolResult(!StringRepresentsBooleanTrue(rhs))
}

// processNegate ports Evaluator_Negate::process (unary_operators.cc:65-76):
// integer negation, else floating-point negation, else "NaN".
func processNegate(rhs string) string {
	if v, ok := tryInt64(rhs); ok {
		return int64ToString(-v)
	}
	if v, ok := tryDouble(rhs); ok {
		return toString(-v)
	}
	return "NaN"
}

// ---------------------------------------------------------------------
// The ternary operator — ternary_operator.h/.cc
// ---------------------------------------------------------------------

const ternaryName = "eval-ternary"

// Ternary ports Ternary_Evaluator (ternary_operator.h:113-181): three
// evaluator children, of which the first selects between the other two.
type Ternary struct {
	statement.Base
	condition, lhs, rhs Evaluator
}

// NewTernary constructs an eval-ternary evaluator. It takes no attributes.
func NewTernary(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	statement.EvalAttributesArray(ternaryName, map[string]string{}, attributes, gs.Errors)

	t := &Ternary{}
	t.Init(lineNumber, gs.Errors, t)
	return t
}

func (t *Ternary) Name() string                   { return ternaryName }
func (t *Ternary) ResultName() string             { return "" }
func (t *Ternary) Execute(rman *resource.Manager) {}

// AddStatement ports Ternary_Evaluator::add_statement (ternary_operator.cc:
// 24-40): children fill condition, then lhs, then rhs; a fourth is
// "eval-ternary must have exactly three evaluator substatements."
//
// The C++ additionally records lhs's return_type here, so that its own
// return_type() reports the branches' type rather than always "string". Every
// evaluator in this rewrite is string-valued, so there is nothing to record.
func (t *Ternary) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if !ok {
		t.Errors.AddStaticError(statement.SubstatementError(ternaryName, child.Name()))
		return
	}
	switch {
	case t.condition == nil:
		t.condition = ev
	case t.lhs == nil:
		t.lhs = ev
	case t.rhs == nil:
		t.rhs = ev
	default:
		t.Errors.AddStaticError(ternaryName + " must have exactly three evaluator substatements.")
	}
}

// EvalString ports Ternary_Eval_Task::eval (ternary_operator.cc:110-117): no
// condition at all evaluates to "0", and a missing selected branch evaluates
// to "". Unlike the binary operators, only the selected branch is evaluated.
func (t *Ternary) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if t.condition == nil {
		return "0"
	}
	if StringRepresentsBooleanTrue(t.condition.EvalString(rman, ctx)) {
		if t.lhs == nil {
			return ""
		}
		return t.lhs.EvalString(rman, ctx)
	}
	if t.rhs == nil {
		return ""
	}
	return t.rhs.EvalString(rman, ctx)
}

// EvalMember is the same choice made at one member position, and is
// Ternary_Eval_Task's four eval(pos, data, key) overloads (ternary_operator.h:
// 75-78). The condition is evaluated at the position too, which those
// overloads do (ternary_operator.cc:170-215).
func (t *Ternary) EvalMember(rman *resource.Manager, ctx *EvalContext, pos int) string {
	if t.condition == nil {
		return "0"
	}
	if StringRepresentsBooleanTrue(EvalAt(rman, ctx, pos, t.condition)) {
		if t.lhs == nil {
			return ""
		}
		return EvalAt(rman, ctx, pos, t.lhs)
	}
	if t.rhs == nil {
		return ""
	}
	return EvalAt(rman, ctx, pos, t.rhs)
}

// EvalGeometry ports Ternary_Eval_Geometry_Task::eval (ternary_operator.cc:
// 248-320): the same choice as EvalString, made over the two branches'
// geometry valuations instead of their string ones. The condition keeps its
// string valuation — get_geometry_task builds a *string* task for it
// (ternary_operator.cc:240-246).
//
// This is the one evaluator in this rewrite whose kind depends on its
// children: `?:` is geometry-valued when its branches are, and string-valued
// otherwise, which the C++ records in return_type_ when it attaches the lhs
// (ternary_operator.cc:32-35). A Go type assertion cannot ask that, so
// Ternary implements GeometryEvaluator always and answers ok=false when the
// selected branch has no geometry valuation — which is the same "no answer"
// the C++'s null Eval_Geometry_Task gives, and which set-prop reads as
// "leave the field alone". See geometry.go's file doc comment.
func (t *Ternary) EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool) {
	branch := t.rhs
	if t.condition == nil {
		return geometry.Null(), false
	}
	if StringRepresentsBooleanTrue(t.condition.EvalString(rman, ctx)) {
		branch = t.lhs
	}
	ge, ok := branch.(GeometryEvaluator)
	if !ok {
		return geometry.Null(), false
	}
	return ge.EvalGeometry(rman, ctx)
}
