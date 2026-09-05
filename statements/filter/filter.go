// Package filter ports Filter_Statement (filter.cc/filter.h): the
// `(if: <Evaluator>)` clause inside a `query`, which keeps only those elements
// whose evaluator expression evaluates to boolean true.
//
// This is the statement that makes the evaluator sub-language useful for
// selecting elements rather than only for branching (`if`) and for building
// derived ones (`make`/`convert`). It works because the evaluator interface
// carries a per-element context (evaluator.EvalContext, PLAN.md Phase 11a):
// the C++ builds one Eval_Task and calls it once per element with an
// Element_With_Context, and this calls EvalString once per element with the
// equivalent.
//
// Documented divergences (deliberate):
//
//   - Filter_Statement is an Output_Statement whose output name is always "_"
//     — its constructor accepts no attributes at all and never calls
//     set_output, so there is no `into` to set. That is ported as-is, which is
//     why Execute publishes under "_" regardless of context.
//   - The C++ filter keeps a map entry whose element vector became empty
//     (eval_elems swaps the filtered vector into place, leaving the index key
//     behind); this drops such an index entirely, following
//     datatypes.FilterMap, which every other constraint in this rewrite
//     already uses. The difference is visible only as "does this Set report
//     itself empty", and dropping empties is the more useful answer.
//   - No Requested_Context/Prepare_Task_Context prefetch (the C++ asks the
//     criterion which of tags/geometry/metadata it needs, then fetches exactly
//     that for the whole set before looping). Element data travels with the set
//     here, so there is nothing to prefetch.
package filter

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("filter", New)
}

// Statement is the Go port of Filter_Statement.
type Statement struct {
	statement.Base
	criterion evaluator.Evaluator
}

// New constructs a filter statement. It takes no attributes — filter.cc:133-140
// passes an empty map to eval_attributes_array — so any attribute given is
// recorded as unknown.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	statement.EvalAttributesArray("filter", map[string]string{}, attributes, gs.Errors)

	s := &Statement{}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string { return "filter" }

// ResultName is always "_": see the package doc comment.
func (s *Statement) ResultName() string { return "_" }

// AddStatement ports Filter_Statement::add_statement (filter.cc:152-164): the
// first evaluator child becomes the criterion, a second is "A filter statement
// can have at most one evaluator statement.", and a non-evaluator child is a
// substatement_error.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	ev, ok := child.(evaluator.Evaluator)
	if !ok {
		s.Errors.AddStaticError(statement.SubstatementError(s.Name(), child.Name()))
		return
	}
	if s.criterion != nil {
		s.Errors.AddStaticError("A filter statement can have at most one evaluator statement.")
		return
	}
	s.criterion = ev
}

// Execute ports Filter_Statement::execute (filter.cc:167-176), which is
// deliberately degenerate: it builds an *empty* Set, runs the constraint's
// cheap filter over it (a no-op), and publishes the result. So a standalone
// `filter` always publishes an empty set — the statement is only useful inside
// a `query`, which is what its Criterion_Maker's can_standalone()==false says.
func (s *Statement) Execute(rman *resource.Manager) {
	rman.SwapSet(s.ResultName(), datatypes.NewSet())
	rman.HealthCheck(0, 0)
}

// QueryConstraint exposes filter as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

// DeliversData matches Filter_Constraint::delivers_data (filter.cc:31), which
// always returns ids_required: an evaluator says nothing about *which*
// elements to fetch, so the query must produce candidates by other means
// first.
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.IDsRequired
}

// FilterExpensive ports Filter_Constraint::filter (filter.cc:67-93) together
// with eval_elems (44-64): evaluate the criterion once per element of every
// container, and keep the element when the valuation represents boolean true.
//
// A filter with no criterion is a no-op rather than an empty result, matching
// filter.cc:69-70's early return.
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	criterion := c.stmt.criterion
	if criterion == nil {
		return
	}

	keep := func(ctx *evaluator.EvalContext) bool {
		return evaluator.StringRepresentsBooleanTrue(criterion.EvalString(rman, ctx))
	}

	set.Nodes = filterWithContext(set.Nodes, evaluator.NodeContext, keep)
	set.AtticNodes = filterWithContext(set.AtticNodes, evaluator.NodeContext, keep)
	set.Ways = filterWithContext(set.Ways, evaluator.WayContext, keep)
	set.AtticWays = filterWithContext(set.AtticWays, evaluator.WayContext, keep)
	set.Relations = filterWithContext(set.Relations, evaluator.RelationContext, keep)
	set.AtticRelations = filterWithContext(set.AtticRelations, evaluator.RelationContext, keep)
	set.Areas = filterWithContext(set.Areas, evaluator.AreaContext, keep)
	set.Deriveds = filterWithContext(set.Deriveds, evaluator.DerivedContext, keep)
}

// filterWithContext is datatypes.FilterMap with the element's Index and address
// available, which is what building an evaluator.EvalContext needs. An index
// whose elements are all dropped is dropped too, as in FilterMap.
func filterWithContext[T any](
	m map[datatypes.Index][]T,
	contextOf func(datatypes.Index, *T) *evaluator.EvalContext,
	keep func(*evaluator.EvalContext) bool,
) map[datatypes.Index][]T {
	result := make(map[datatypes.Index][]T, len(m))
	for idx, elems := range m {
		var kept []T
		for i := range elems {
			if keep(contextOf(idx, &elems[i])) {
				kept = append(kept, elems[i])
			}
		}
		if len(kept) > 0 {
			result[idx] = kept
		}
	}
	return result
}
