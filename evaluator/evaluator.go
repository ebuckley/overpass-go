// Package evaluator is a deliberately minimal, NOT-a-faithful-port stand-in
// for the C++ engine's expression sub-language (evaluator.h/.cc,
// tag_value.h/.cc, binary_operators.h/.cc, aggregators.h, and friends — an
// ~20-file, ~3700+ line subsystem built around Prepare_Task_Context/
// Eval_Task/Requested_Context query-planning machinery this rewrite has no
// equivalent of, and porting in full is out of scope for Phase 4b).
//
// This package exists only to give `if`/`else` (statements/ifelse) and
// `retro` (statements/retro) a real, testable Evaluator child to depend on.
// It does NOT implement `for`'s grouping-by-evaluator-value, aggregators,
// string operators, geometry evaluators, or anything beyond the three
// evaluators below. See PLAN.md's Phase 4b section for the scoping
// rationale.
//
// This package must not import overpass-go/statements/... — if/retro import
// this package, not the reverse.
package evaluator

import (
	"fmt"
	"slices"

	"overpass-go/datatypes"
	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("eval-literal", NewLiteral)
	statement.Register("tag-value", NewTagValue)
	statement.Register("eval-binary-op", NewBinaryOp)
}

// Evaluator is the minimal subset of the C++ expression sub-language this
// rewrite implements — see the package doc for what's deliberately NOT here.
type Evaluator interface {
	statement.Statement
	// EvalString returns this evaluator's current string valuation given
	// rman's state. The C++ contract (evaluator.h's get_string_task/Eval_Task)
	// is a two-phase prepare-then-eval design driven by a per-element
	// Prepare_Task_Context; this collapses that to a single direct call,
	// since nothing in this rewrite yet needs the query-planning benefits
	// that split exists for.
	EvalString(rman *resource.Manager) string
}

// ---------------------------------------------------------------------
// Literal
// ---------------------------------------------------------------------

// Literal is a fixed-string evaluator, registered as "eval-literal". There
// is no single corresponding C++ class name — this collapses several
// literal-producing C++ evaluators (e.g. runtime_value's constant form) into
// one deliberately trivial evaluator, sufficient for testing and composing
// If/Retro/BinaryOp without needing a real tag lookup.
type Literal struct {
	statement.Base
	value string
}

// NewLiteral constructs a Literal evaluator. Attribute: value (default "",
// no validation needed — any string is legal).
func NewLiteral(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"value": ""}
	statement.EvalAttributesArray("eval-literal", full, attributes, gs.Errors)

	l := &Literal{value: full["value"]}
	l.Init(lineNumber, gs.Errors, l)
	return l
}

func (l *Literal) Name() string                             { return "eval-literal" }
func (l *Literal) ResultName() string                       { return "" }
func (l *Literal) Execute(rman *resource.Manager)           {}
func (l *Literal) EvalString(rman *resource.Manager) string { return l.value }

// ---------------------------------------------------------------------
// TagValue
// ---------------------------------------------------------------------

// TagValue is registered as "tag-value", the real C++ name for the closest
// analogue, but this is a deliberate simplification of the real tag_value
// evaluator (tag_value.h/.cc), which resolves against the current element of
// a Requested_Context inside a per-element Prepare_Task_Context. Here,
// EvalString instead reads the first element of the named set, in this fixed
// order: nodes, then ways, then relations (Index-sorted within each, for
// reproducibility — matching the pattern already used in
// statements/foreach). This is exactly right for the common and
// currently-only-supported use: a `foreach` body publishes exactly one
// single-element set per iteration under its own result name, so "the first
// (only) element of the set" is "the current element".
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

// EvalString looks up rman.GetSet(from); if nil, returns "". Otherwise scans
// for the first element found, nodes-then-ways-then-relations (see the type
// doc comment), and returns Tags[k] if that element's Tags map is non-nil
// and has that key. If no element in any container has the key, returns "".
func (t *TagValue) EvalString(rman *resource.Manager) string {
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
// BinaryOp
// ---------------------------------------------------------------------

// BinaryOp is registered as "eval-binary-op" — no single C++ analogue name.
// It collapses binary_operators.h's full comparison-operator family down to
// just "==" and "!=", the deliberately-minimal subset needed to test/compose
// If/Retro criteria.
type BinaryOp struct {
	statement.Base
	op          string
	left, right Evaluator
}

// NewBinaryOp constructs a BinaryOp evaluator. Attribute: op (must be "=="
// or "!=", static error otherwise).
func NewBinaryOp(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"op": ""}
	statement.EvalAttributesArray("eval-binary-op", full, attributes, gs.Errors)

	b := &BinaryOp{op: full["op"]}
	b.Init(lineNumber, gs.Errors, b)

	if full["op"] != "==" && full["op"] != "!=" {
		gs.Errors.AddStaticError(`eval-binary-op: attribute "op" must be "==" or "!=".`)
	}

	return b
}

func (b *BinaryOp) Name() string                   { return "eval-binary-op" }
func (b *BinaryOp) ResultName() string             { return "" }
func (b *BinaryOp) Execute(rman *resource.Manager) {}

// AddStatement requires the first two children to each satisfy Evaluator; a
// third or later child is rejected regardless of type, using the standard
// "cannot appear as sub-element" wording statement.Base's default
// AddStatement already establishes elsewhere in this codebase.
func (b *BinaryOp) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(Evaluator)
	if ok {
		switch {
		case b.left == nil:
			b.left = ev
			return
		case b.right == nil:
			b.right = ev
			return
		}
	}
	b.Errors.AddStaticError(fmt.Sprintf("Element <%s> cannot appear as sub-element of <%s>.", child.Name(), b.Name()))
}

// EvalString evaluates both children's EvalString and compares them as
// strings per op, returning "1" if true, "" if false — matching the
// truthy/falsy string convention `if`'s evals_to_true expects, so an
// unadorned BinaryOp used directly as `if`'s criterion correctly branches.
// Returns "" (false) if either child is missing (a static-error case that
// should never reach Execute in a valid tree).
func (b *BinaryOp) EvalString(rman *resource.Manager) string {
	if b.left == nil || b.right == nil {
		return ""
	}
	l := b.left.EvalString(rman)
	r := b.right.EvalString(rman)

	var result bool
	switch b.op {
	case "==":
		result = l == r
	case "!=":
		result = l != r
	}

	if result {
		return "1"
	}
	return ""
}
