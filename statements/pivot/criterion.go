// This file (criterion.go) wires pivot into Phase 10c's QL criterion-maker
// registry (ql.RegisterCriterion), ported from
// Pivot_Statement::Criterion_Maker (pivot.h:46-52) and its create_criterion
// (pivot.cc:34-47).
package pivot

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("pivot", criterionMaker{})
}

// criterionMaker is Pivot_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (pivot.h:48).
func (criterionMaker) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports create_criterion (pivot.cc:34-47): `node(pivot)` or
// `node(pivot.areas)`, the element the areas in the named set were built
// from.
//
// The criterion parses, but the statement it builds cannot currently be used
// where the criterion syntax puts it: this package doesn't port
// Pivot_Constraint (pivot.h's get_query_constraint), so `query` rejects it
// with `Element "pivot" cannot be subelement of element "query".` The
// criterion is registered anyway, so that the gap is reported as the engine
// gap it is rather than as an unknown query clause. Porting the constraint is
// an execution-engine change, out of scope for the parser phase that added
// this file.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	from := "_"
	if node.Get().Token == "." && node.Get().Rhs != 0 {
		from = node.Rhs().Get().Token
	}

	return statement.Create("pivot", node.Get().Line, map[string]string{
		"from": from,
		"into": into,
	}, gs)
}
