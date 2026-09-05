// This file (criterion.go) wires area-query into Phase 10c's QL
// criterion-maker registry (ql.RegisterCriterion), ported from
// Area_Query_Statement::Criterion_Maker (area_query.h:47-55) and its
// create_criterion (area_query.cc:404-427).
package areaquery

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("area", criterionMaker{})
}

// criterionMaker is Area_Query_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (area_query.h:49):
// area is always a filter inside a query, never a statement of its own.
func (criterionMaker) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports create_criterion (area_query.cc:404-427):
//
//	node(area)      -> test membership against the default set
//	node(area.foo)  -> ... against set foo
//	node(area:1234) -> ... against the single area with that id
//
// The three attributes are the C++'s own, "from", "into" and "ref". See the
// package doc comment for what a "ref" can and cannot reach here.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line

	from := "_"
	ref := ""

	if treeIt.Get().Token == ":" && treeIt.Get().Rhs != 0 {
		ref = treeIt.Rhs().Get().Token
		treeIt = treeIt.Lhs()
	}
	if treeIt.Get().Token == "." && treeIt.Get().Rhs != 0 {
		from = treeIt.Rhs().Get().Token
	}

	return statement.Create("area-query", lineNr,
		map[string]string{"from": from, "into": into, "ref": ref}, gs)
}
