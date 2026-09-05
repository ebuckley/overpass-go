// This file (criterion.go) wires polygon-query into Phase 10c's QL
// criterion-maker registry (ql.RegisterCriterion), ported from
// Polygon_Query_Statement::Criterion_Maker (polygon_query.h:47-55) and its
// create_criterion (polygon_query.cc:228-243).
package polygonquery

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("poly", criterionMaker{})
}

// criterionMaker is Polygon_Query_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (polygon_query.h:49).
func (criterionMaker) CanStandalone(elementType string) bool { return elementType == "node" }

// CreateCriterion ports create_criterion (polygon_query.cc:228-243): the
// single quoted argument of `(poly:"lat lon lat lon ...")` becomes the
// "bounds" attribute verbatim (polygon-query itself splits it on whitespace).
// Anything else -- a bare `(poly)` with no colon, or a colon with nothing
// after it -- yields no statement at all, silently, exactly as the C++'s own
// `return 0` with no error_output call does.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	if node.Get().Token != ":" || node.Get().Rhs == 0 {
		return nil
	}

	return statement.Create("polygon-query", node.Get().Line, map[string]string{
		"bounds": ql.DecodeJSON(node.Rhs().Get().Token),
		"into":   into,
	}, gs)
}
