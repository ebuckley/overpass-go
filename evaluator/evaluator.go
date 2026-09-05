// Package evaluator implements the part of the C++ engine's expression
// sub-language (evaluator.h/.cc, tag_value.h/.cc, binary_operators.h/.cc,
// unary_operators.h/.cc, ternary_operator.h/.cc, aggregators.h, and friends —
// an ~20-file, ~3700-line subsystem) that this rewrite has grown to need.
//
// What is here, and where:
//
//   - evaluator.go — the Evaluator interface, plus Literal and TagValue.
//   - context.go — EvalContext, the per-element evaluation context, ported
//     from Element_With_Context.
//   - number.go — the string/number/boolean coercion rules every operator is
//     built on, ported from data/utils.h.
//   - operators.go — the twelve infix operators, the two prefix operators and
//     the ternary operator.
//   - aggregators.go — the evaluators that read a whole named set instead of
//     the current element: min, max, sum, set, u, count and (in geometry.go)
//     gcat.
//   - setlist.go — the lrs_* family, which reads a tag value as a
//     semicolon-separated set.
//   - geometry.go — the evaluators whose value is a geometry rather than a
//     string: geom, pt, lstr, poly, center, trace, hull and gcat, plus
//     length, which reads a geometry and answers with a number.
//   - permember.go — the seven evaluators that read one member of a way or a
//     relation: per_member, per_vertex, pos, mtype, ref, role and angle.
//   - ql.go, ql_geometry.go and ql_permember.go — the QL makers that build all
//     of the above from parsed text.
//
// The structural simplification that runs through all of it: the C++ splits
// evaluation into Prepare_Task_Context (fetch a whole set's tags/metadata/
// geometry once) and Eval_Task (evaluate one element, repeatedly), which
// exists to hoist data fetching out of the per-element loop. Here element data
// travels with the set already, so Evaluator.EvalString does both jobs in one
// call. See PLAN.md's Phase 4b section for how this started and its Phase 11
// section for what changed.
//
// Every evaluator of the C++'s expression sub-language that this rewrite's
// data model can reach is now here. Phase 16b added the geometry evaluators
// and the lrs_* family; Phase 18 added the per-member family and eval-generic,
// which were the last two.
//
// Two capabilities live in optional interfaces beside Evaluator rather than in
// Evaluator itself, and both are ports of a C++ shape rather than inventions.
// A geometry-valued evaluator implements GeometryEvaluator (geometry.go),
// which stands in for the C++'s second return type and its Return_Type_Checker.
// An evaluator that reads the position of the member it is being evaluated on
// implements MemberEvaluator (permember.go), which stands in for the four
// eval(pos, data, key) overloads — and, importantly, for their default of
// dropping the position. Read each file's doc comment for the choice and for
// what it costs.
//
// This package must not import overpass-go/statements/... — the statements
// import this package, not the reverse.
package evaluator

import (
	"slices"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("eval-literal", NewLiteral)
	statement.Register("eval-fixed", NewFixed)
	statement.Register("tag-value", NewTagValue)
	statement.Register(genericName, NewGeneric)
}

// Evaluator is the subset of the C++ expression sub-language this rewrite
// implements — see the package doc for what's deliberately NOT here.
type Evaluator interface {
	statement.Statement
	// EvalString returns this evaluator's string valuation given rman's
	// state and ctx, the element currently being evaluated against (nil for
	// "no current element" — see EvalContext).
	//
	// The C++ contract (evaluator.h:344-351's get_string_task, plus
	// Eval_Task) is a two-phase design: an evaluator first builds an
	// Eval_Task from a Prepare_Task_Context, and the task is then evaluated
	// once per element. This collapses that to a single direct call, since
	// the split exists there to hoist per-set data fetching (Tag_Store,
	// Meta_Collector) out of the per-element loop, and in this rewrite the
	// element data is already in hand — it travels with the set.
	EvalString(rman *resource.Manager, ctx *EvalContext) string
}

// ---------------------------------------------------------------------
// Literal
// ---------------------------------------------------------------------

// Literal is a fixed-string evaluator, registered twice: as "eval-literal"
// with an attribute named "value", and as "eval-fixed" with one named "v".
//
// "eval-literal" came first (Phase 4b) and has no single corresponding C++
// class name — it collapses several literal-producing C++ evaluators (e.g.
// runtime_value's constant form) into one deliberately trivial evaluator,
// sufficient for testing and composing If/Retro/BinaryOp without needing a
// real tag lookup. "eval-fixed" is Evaluator_Fixed (tag_value.h:45-70,
// tag_value.cc:53-64), and it is this one exactly: a constructor that reads a
// single string attribute and an eval that answers with it, whatever the
// element. Phase 17 registered the C++ name beside this rewrite's own,
// because the XML front-end lets a query name a statement directly and there
// is no honest reason to make a C++ query text spell a name the C++ does not
// know.
type Literal struct {
	statement.Base
	name  string
	value string
}

// NewLiteral constructs a Literal evaluator under this rewrite's own name.
// Attribute: value (default "", no validation needed — any string is legal).
func NewLiteral(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	return constructLiteral("eval-literal", "value", lineNumber, attributes, gs)
}

// NewFixed constructs the same evaluator under the C++'s name for it.
// Attribute: v, Evaluator_Fixed's own (tag_value.cc:53-64).
func NewFixed(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	return constructLiteral("eval-fixed", "v", lineNumber, attributes, gs)
}

func constructLiteral(name, attribute string, lineNumber int, attributes map[string]string,
	gs *statement.GlobalSettings) statement.Statement {

	full := map[string]string{attribute: ""}
	statement.EvalAttributesArray(name, full, attributes, gs.Errors)

	l := &Literal{name: name, value: full[attribute]}
	l.Init(lineNumber, gs.Errors, l)
	return l
}

func (l *Literal) Name() string                   { return l.name }
func (l *Literal) ResultName() string             { return "" }
func (l *Literal) Execute(rman *resource.Manager) {}

// EvalString ignores ctx: a literal is a const evaluator, and delivers the
// same value in and out of an element context (evaluator.h:260-268's
// Const_Eval_Task).
func (l *Literal) EvalString(rman *resource.Manager, ctx *EvalContext) string { return l.value }

// ---------------------------------------------------------------------
// TagValue
// ---------------------------------------------------------------------

// TagValue is registered as "tag-value", which is this rewrite's own name.
// The closest C++ analogue is Evaluator_Value (tag_value.h:268-300), whose
// name is "eval-value" and which takes the key it reads as a *child
// evaluator* rather than as an attribute, so that `t[a + b]` is a legal
// expression there. This one takes a key attribute and cannot represent that,
// which is why Phase 17 did not register "eval-value" as a second name for it
// the way it did register "eval-fixed" for Literal: the two literals are the
// same evaluator, and these two are not.
//
// It reads one tag of "the current element", and resolves what that means in
// two ways:
//
//   - Given an EvalContext, it reads that element's tags. This is the C++
//     behavior exactly, and is the path `filter` and `for` (Phase 11) drive.
//   - Given no EvalContext, it falls back to reading the first element of the
//     named set in its "from" attribute, visiting nodes, then ways, then
//     relations (Index-sorted within each, for reproducibility — matching
//     the pattern statements/foreach uses).
//
// The fallback is a stand-in this rewrite added in Phase 4b, when there was
// no element context to speak of, and it is kept because `if`, `retro` and
// `convert` still depend on it: those evaluate with no current element, and a
// `foreach` body publishes exactly one single-element set per iteration under
// its own result name, so "the first (only) element of the set" is "the
// current element" there. The real Evaluator_Tag_Value has no "from"
// attribute at all — an evaluator that reads the current element where there
// is none is a static error in C++ (evaluator.cc:31-45's
// assert_element_in_context), which this rewrite deliberately does not port
// for exactly this reason (see ql/value.go's doc comment).
type TagValue struct {
	statement.Base
	from, k string
}

// NewTagValue constructs a TagValue evaluator. Attributes: from (default
// "_"), k (default "", static error if empty).
func NewTagValue(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "k": ""}
	statement.EvalAttributesArray("tag-value", full, attributes, gs.Errors)

	t := &TagValue{from: full["from"], k: full["k"]}
	t.Init(lineNumber, gs.Errors, t)

	if full["k"] == "" {
		gs.Errors.AddStaticError(`tag-value: attribute "k" must be set.`)
	}

	return t
}

func (t *TagValue) Name() string                   { return "tag-value" }
func (t *TagValue) ResultName() string             { return "" }
func (t *TagValue) Execute(rman *resource.Manager) {}

// EvalString reads ctx's tags when there is a current element, and otherwise
// falls back to the named set — see the type doc comment for why both paths
// exist. A missing key, an element with no tags, or a missing set all give ""
// (tag_value.cc's task returns the empty string for an absent tag rather than
// distinguishing it from an empty value).
//
// In the fallback path, the key is looked up in each of nodes, then ways, then
// relations, and the first container that *has the key* wins — not simply the
// first element found. That is the Phase 4b behavior, kept as-is.
func (t *TagValue) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if ctx.HasElement() {
		return ctx.Tags()[t.k]
	}

	set := rman.GetSet(t.from)
	if set == nil {
		return ""
	}

	if tags, ok := firstElementTags(set.Nodes, func(n datatypes.NodeSkeleton) map[string]string { return n.Tags }); ok {
		if v, ok := tags[t.k]; ok {
			return v
		}
	}
	if tags, ok := firstElementTags(set.Ways, func(w datatypes.WaySkeleton) map[string]string { return w.Tags }); ok {
		if v, ok := tags[t.k]; ok {
			return v
		}
	}
	if tags, ok := firstElementTags(set.Relations, func(r datatypes.RelationSkeleton) map[string]string { return r.Tags }); ok {
		if v, ok := tags[t.k]; ok {
			return v
		}
	}
	return ""
}

// firstElementTags returns the Tags map of the first element of m, visiting
// m's indices in sorted order and taking the first element of the first
// non-empty index's slice. ok is false only when m has no elements at all;
// a found element with a nil Tags map still reports ok=true with a nil map
// (the caller's key lookup on a nil map simply misses).
func firstElementTags[T any](m map[datatypes.Index][]T, tagsOf func(T) map[string]string) (map[string]string, bool) {
	indices := make([]datatypes.Index, 0, len(m))
	for idx := range m {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		if elems := m[idx]; len(elems) > 0 {
			return tagsOf(elems[0]), true
		}
	}
	return nil, false
}

// ---------------------------------------------------------------------
// Generic
// ---------------------------------------------------------------------

// genericName is the C++ statement name of the generic-key evaluator.
const genericName = "eval-generic"

// Generic ports Evaluator_Generic (tag_value.h:403-440, tag_value.cc:426-450),
// spelled "::" in Overpass QL. It is the one evaluator that reads the
// EvalContext's Key: it answers with the current element's value for the tag
// key a generic set-prop is at that moment iterating.
//
// It is only meaningful inside a generic set-prop, which is the only thing
// that puts a key in scope. Outside one, and for a context that has a key but
// no element — which is what `make`'s generic set-prop evaluates in — it
// answers "". Both are Generic_Eval_Task's own answers, the second being its
// eval(key) overload, which ignores the key because it has no tags to look it
// up in.
type Generic struct {
	statement.Base
}

// NewGeneric constructs an eval-generic evaluator. It takes no attributes.
func NewGeneric(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	statement.EvalAttributesArray(genericName, map[string]string{}, attributes, gs.Errors)

	g := &Generic{}
	g.Init(lineNumber, gs.Errors, g)
	return g
}

func (g *Generic) Name() string                   { return genericName }
func (g *Generic) ResultName() string             { return "" }
func (g *Generic) Execute(rman *resource.Manager) {}

// EvalString ports Generic_Eval_Task (tag_value.h:403-423): find_value of the
// iterated key in the current element's tags. A nil key gives "", which is the
// C++'s own `key ? find_value(data.tags, *key) : ""`; a key the element does
// not carry gives "" as well, since find_value does not tell an absent tag
// from an empty one.
func (g *Generic) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if ctx == nil || ctx.Key == nil {
		return ""
	}
	return ctx.Tags()[*ctx.Key]
}
