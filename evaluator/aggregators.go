// This file ports aggregators.h/.cc: the evaluators that read a *named set*
// instead of the current element. Each of them runs its one child evaluator
// once for every element of that set and combines the results into a single
// string — `min(id())` is the smallest id in the set, `u(t["ref"])` is the one
// value of "ref" if all elements agree on it.
//
// Six of the seven are here: u(), set(), min(), max(), sum() and count().
// The seventh, gcat() (Evaluator_Geom_Concat_Value, "eval-geom-concat"),
// is in geometry.go, because it folds geometries rather than strings and
// therefore has a Geometry_Aggregator where these have a Value_Aggregator.
// Phase 14 left it out for want of a geometry subsystem; Phase 16b added it.
//
// Shape difference, deliberate, and the same one operators.go makes: C++ gives
// each aggregator its own class through the Evaluator_Aggregator_Syntax<
// Evaluator_ > template, each supplying a stmt_name, a stmt_func_name and a
// Value_Aggregator. Go has no such template, so Aggregator is one struct
// holding the name, the function name and the combiner factory it was built
// with. count() is separate in the C++ too (Evaluator_Set_Count is not an
// Evaluator_Aggregator — it has no child evaluator, only a type word), and it
// is separate here.
//
// **The one behavior difference, and it is a cost difference only.** The C++
// computes the aggregate exactly once: get_string_task walks the whole set,
// combines the values and returns a Const_Eval_Task holding the answer, which
// the enclosing expression then reads once per element. This rewrite has no
// task-building phase (see the package doc comment), so EvalString walks the
// set again on each call. The answer is the same, because evaluating an
// expression never writes a set, but an aggregator inside a filter costs
// O(elements in the filtered set x elements in the aggregated set) rather than
// the sum of the two.

package evaluator

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	for name, def := range aggregatorDefs {
		statement.Register(name, newAggregator(name, def))
	}
	statement.Register(setCountName, NewSetCount)
}

// aggregatorDef is one entry of the C++ template family: the QL function name
// that spells the aggregator, and the combiner its get_aggregator() returns.
type aggregatorDef struct {
	funcName string
	combiner func() combiner
}

// aggregatorDefs maps each C++ statement name (Evaluator_::stmt_name()) to its
// function name and semantics. The names are exactly aggregators.h's, which is
// why max is "eval-umax" and not "eval-max" — a C++ quirk, preserved.
var aggregatorDefs = map[string]aggregatorDef{
	"eval-union": {"u", func() combiner { return &unionCombiner{} }},
	"eval-set":   {"set", func() combiner { return &setCombiner{} }},
	"eval-min":   {"min", func() combiner { return newExtremumCombiner(false) }},
	"eval-umax":  {"max", func() combiner { return newExtremumCombiner(true) }},
	"eval-sum":   {"sum", func() combiner { return &sumCombiner{relevantType: typeInt64} }},
}

// combiner is Value_Aggregator (aggregators.h:33-41): fold one more value in,
// then say what the fold amounts to.
type combiner interface {
	update(value string)
	value() string
}

// Aggregator ports Evaluator_Aggregator (aggregators.cc:24-148) and its syntax
// template: an evaluator with one evaluator child and a named input set.
type Aggregator struct {
	statement.Base
	name        string
	funcName    string
	input       string
	newCombiner func() combiner
	rhs         Evaluator
}

func newAggregator(name string, def aggregatorDef) statement.Maker {
	return func(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
		full := map[string]string{"from": "_"}
		statement.EvalAttributesArray(name, full, attributes, gs.Errors)

		a := &Aggregator{name: name, funcName: def.funcName, input: full["from"], newCombiner: def.combiner}
		a.Init(lineNumber, gs.Errors, a)
		return a
	}
}

func (a *Aggregator) Name() string                   { return a.name }
func (a *Aggregator) ResultName() string             { return "" }
func (a *Aggregator) Execute(rman *resource.Manager) {}

// AddStatement ports Evaluator_Aggregator::add_statement (aggregators.cc:
// 37-46). The message for a second evaluator child says "exactly one evaluator
// substatements", which is the C++'s own wording.
func (a *Aggregator) AddStatement(child statement.Statement, text string) {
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

// EvalString ports Evaluator_Aggregator::get_string_task (aggregators.cc:
// 78-105) together with the Const_Eval_Task it returns. ctx's *element* is
// ignored on purpose: an aggregator replaces the current element with each
// element of its own input set in turn.
//
// ctx's Key is not ignored, and must not be: the C++ passes the key both to
// the child's get_string_task and to every eval_elems call, so a `set(::)`
// under a generic set-prop reads each element's value for the iterated key.
// That is the whole of make's generic-key mode (PLAN.md Phase 18).
//
// A missing child and a missing input set both give "" — there the C++ returns
// a null task, and a null task reads as "" in every parent that holds one.
func (a *Aggregator) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	if a.rhs == nil {
		return ""
	}
	set := rman.GetSet(a.input)
	if set == nil {
		return ""
	}

	var key *string
	if ctx != nil {
		key = ctx.Key
	}

	agg := a.newCombiner()
	eval := func(elemCtx *EvalContext) { agg.update(a.rhs.EvalString(rman, elemCtx.WithKey(key))) }

	// The container order is the C++'s own, and the attic containers are in it
	// even though this rewrite's store never fills them (PLAN.md phase 7).
	var iteration uint64
	evalOver(rman, &iteration, set.Nodes, eval, func(i datatypes.Index, n *datatypes.NodeSkeleton) *EvalContext { return NodeContext(i, n) })
	evalOver(rman, &iteration, set.AtticNodes, eval, func(i datatypes.Index, n *datatypes.NodeSkeleton) *EvalContext { return NodeContext(i, n) })
	evalOver(rman, &iteration, set.Ways, eval, func(i datatypes.Index, w *datatypes.WaySkeleton) *EvalContext { return WayContext(i, w) })
	evalOver(rman, &iteration, set.AtticWays, eval, func(i datatypes.Index, w *datatypes.WaySkeleton) *EvalContext { return WayContext(i, w) })
	evalOver(rman, &iteration, set.Relations, eval, func(i datatypes.Index, r *datatypes.RelationSkeleton) *EvalContext { return RelationContext(i, r) })
	evalOver(rman, &iteration, set.AtticRelations, eval, func(i datatypes.Index, r *datatypes.RelationSkeleton) *EvalContext { return RelationContext(i, r) })
	evalOver(rman, &iteration, set.Areas, eval, func(i datatypes.Index, a *datatypes.Area) *EvalContext { return AreaContext(i, a) })
	evalOver(rman, &iteration, set.Deriveds, eval, func(i datatypes.Index, d *datatypes.Derived) *EvalContext { return DerivedContext(i, d) })

	return agg.value()
}

// evalOver ports the eval_elems template (aggregators.cc:49-61): visit every
// element of one container and hand each to eval under its own context. The
// C++ walks a std::map and is therefore in Index order; a Go map has no order,
// so the indices are sorted first, the same way foreach does it.
func evalOver[T any](rman *resource.Manager, iteration *uint64, elems map[datatypes.Index][]T, eval func(*EvalContext),
	contextOf func(datatypes.Index, *T) *EvalContext) {
	check := func() {
		rman.HealthCheckEvery(*iteration)
		*iteration++
	}
	indices := make([]datatypes.Index, 0, len(elems))
	for idx := range elems {
		check()
		indices = append(indices, idx)
	}
	sort.Slice(indices, func(i, j int) bool { check(); return indices[i] < indices[j] })

	for _, idx := range indices {
		bucket := elems[idx]
		for i := range bucket {
			check()
			eval(contextOf(idx, &bucket[i]))
		}
	}
}

// ---------------------------------------------------------------------
// The combiners
// ---------------------------------------------------------------------

// The type ladder of Value_Aggregator (aggregators.h:36). min and max rely on
// the relative order to degrade the type gracefully: a value that is not an
// integer moves the fold from int64 to double, and one that is not a number at
// all moves it to string. The ladder only ever climbs.
const (
	typeVoid = iota
	typeInt64
	typeDouble
	typeString
)

// unionCombiner ports Evaluator_Union_Value::Aggregator (aggregators.cc:
// 199-203): the one value found, "" if there is none, and a fixed complaint if
// there is more than one. The empty string is not a value here — it is skipped
// entirely, so a set where half the elements lack the tag still gives the one
// value the other half agree on.
type unionCombiner struct{ agg string }

func (c *unionCombiner) update(value string) {
	if value != "" && value != c.agg {
		if c.agg == "" {
			c.agg = value
		} else {
			c.agg = "< multiple values found >"
		}
	}
}

func (c *unionCombiner) value() string { return c.agg }

// setCombiner ports Evaluator_Set_Value::Aggregator (aggregators.cc:349-368):
// every distinct non-empty value, sorted, joined with ";". The C++ collects
// into a std::set<std::string>, whose order is bytewise, which is Go's string
// order too.
type setCombiner struct{ values map[string]bool }

func (c *setCombiner) update(value string) {
	if value == "" {
		return
	}
	if c.values == nil {
		c.values = map[string]bool{}
	}
	c.values[value] = true
}

func (c *setCombiner) value() string {
	distinct := make([]string, 0, len(c.values))
	for v := range c.values {
		distinct = append(distinct, v)
	}
	slices.Sort(distinct)

	result := ""
	for i, v := range distinct {
		if i > 0 {
			result += ";"
		}
		result += v
	}
	return result
}

// extremumCombiner ports Evaluator_Min_Value::Aggregator and
// Evaluator_Max_Value::Aggregator (aggregators.cc:213-299), which are the same
// code with std::min and std::max exchanged.
//
// The three folds run in parallel, not in sequence: while the type is still
// int64 every value updates the integer, the double *and* the string fold, so
// that a later non-numeric value can demote the type and still have a complete
// answer of the lower kind waiting. That is why the string fold is outside the
// ladder altogether and skips only "".
type extremumCombiner struct {
	max          bool
	relevantType int
	resultL      int64
	resultD      float64
	resultS      string
}

func newExtremumCombiner(max bool) *extremumCombiner {
	c := &extremumCombiner{max: max, relevantType: typeVoid}
	if max {
		c.resultL, c.resultD = math.MinInt64, -math.MaxFloat64
	} else {
		c.resultL, c.resultD = math.MaxInt64, math.MaxFloat64
	}
	return c
}

func (c *extremumCombiner) update(value string) {
	if c.relevantType == typeVoid {
		c.relevantType = typeInt64
	}

	if c.relevantType <= typeInt64 {
		if v, ok := tryInt64(value); ok {
			if replaces(c.max, c.resultL, v) {
				c.resultL = v
			}
		} else {
			c.relevantType = typeDouble
		}
	}

	if c.relevantType <= typeDouble {
		if v, ok := tryDouble(value); ok {
			if replaces(c.max, c.resultD, v) {
				c.resultD = v
			}
		} else {
			c.relevantType = typeString
		}
	}

	if value != "" {
		if c.resultS == "" || replaces(c.max, c.resultS, value) {
			c.resultS = value
		}
	}
}

// replaces reports whether v takes the place of the running result. It is
// std::min's own test (`v < running`) for a minimum and std::max's own
// (`running < v`) for a maximum, and the two are written out separately rather
// than as one negated comparison because they differ where neither holds: a
// NaN running result answers false to both, and therefore stands.
func replaces[T cmp.Ordered](max bool, running, v T) bool {
	if max {
		return running < v
	}
	return v < running
}

func (c *extremumCombiner) value() string {
	switch c.relevantType {
	case typeVoid:
		return ""
	case typeInt64:
		return int64ToString(c.resultL)
	case typeDouble:
		return toString(c.resultD)
	}
	return c.resultS
}

// sumCombiner ports Evaluator_Sum_Value::Aggregator (aggregators.cc:309-339).
// Two differences from min/max are worth knowing. It starts at int64 rather
// than void, so the sum of an empty set is "0" where the minimum of one is "";
// and it has no string rung at all, so one non-numeric value makes the whole
// sum "NaN".
type sumCombiner struct {
	relevantType int
	resultL      int64
	resultD      float64
}

func (c *sumCombiner) update(value string) {
	if c.relevantType == typeInt64 {
		if v, ok := tryInt64(value); ok {
			// Signed overflow wraps here and is undefined in the C++, which
			// wraps in practice on every platform it runs on.
			c.resultL += v
		} else {
			c.relevantType = typeDouble
		}
	}

	if c.relevantType == typeInt64 || c.relevantType == typeDouble {
		if v, ok := tryDouble(value); ok {
			c.resultD += v
		} else {
			c.relevantType = typeString
		}
	}
}

func (c *sumCombiner) value() string {
	switch c.relevantType {
	case typeInt64:
		return int64ToString(c.resultL)
	case typeDouble:
		return toString(c.resultD)
	}
	return "NaN"
}

// ---------------------------------------------------------------------
// count(...) — Evaluator_Set_Count
// ---------------------------------------------------------------------

// setCountName is the C++ statement name of the count aggregator.
const setCountName = "eval-set-count"

// countableTypes is Evaluator_Set_Count::Objects (aggregators.h:387) as the
// set of type words try_parse_object_type accepts (aggregators.cc:378-399).
var countableTypes = map[string]bool{
	"nodes": true, "ways": true, "relations": true, "deriveds": true,
	"nwr": true, "nw": true, "wr": true, "nr": true,
}

// SetCount ports Evaluator_Set_Count (aggregators.cc:458-509): how many
// elements of one kind a named set holds. It is not an Aggregator — it has no
// child evaluator, and its argument is a bare type word.
type SetCount struct {
	statement.Base
	input   string
	toCount string
}

// NewSetCount constructs an eval-set-count. An unknown type word is a static
// error with the C++'s own message, whose tail ("... or \"nr\" strings.") is
// its wording, not this rewrite's.
func NewSetCount(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "type": ""}
	statement.EvalAttributesArray(setCountName, full, attributes, gs.Errors)

	s := &SetCount{input: full["from"], toCount: full["type"]}
	s.Init(lineNumber, gs.Errors, s)

	if !countableTypes[s.toCount] {
		gs.Errors.AddStaticError(`For the attribute "type" of the element "eval-set-count"` +
			` the only allowed values are "nodes", "ways", "relations", "deriveds",` +
			` "nwr", "nw", "wr", or "nr" strings.`)
	}
	return s
}

func (s *SetCount) Name() string                   { return setCountName }
func (s *SetCount) ResultName() string             { return "" }
func (s *SetCount) Execute(rman *resource.Manager) {}

// EvalString ports Evaluator_Set_Count::get_string_task (aggregators.cc:
// 491-509). "deriveds" counts the areas as well as the derived elements, which
// is the C++'s own grouping.
func (s *SetCount) EvalString(rman *resource.Manager, ctx *EvalContext) string {
	set := rman.GetSet(s.input)
	if set == nil {
		return "0"
	}

	counter := 0
	switch s.toCount {
	case "nodes", "nwr", "nw", "nr":
		counter += countElements(set.Nodes) + countElements(set.AtticNodes)
	}
	switch s.toCount {
	case "ways", "nwr", "nw", "wr":
		counter += countElements(set.Ways) + countElements(set.AtticWays)
	}
	switch s.toCount {
	case "relations", "nwr", "wr", "nr":
		counter += countElements(set.Relations) + countElements(set.AtticRelations)
	}
	if s.toCount == "deriveds" {
		counter += countElements(set.Areas) + countElements(set.Deriveds)
	}

	return int64ToString(int64(counter))
}

func countElements[T any](elems map[datatypes.Index][]T) int {
	total := 0
	for _, bucket := range elems {
		total += len(bucket)
	}
	return total
}
