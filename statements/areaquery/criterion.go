// This file (criterion.go) wires area-query into Phase 10c's QL
// criterion-maker registry (ql.RegisterCriterion), ported from
// Area_Query_Statement::Criterion_Maker (area_query.h:47-55) and its
// create_criterion (area_query.cc:404-427).
package areaquery

import (
	"overpass-go/ql"
	"overpass-go/statement"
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
//	node(area)      -> test membership against the default area set
//	node(area.foo)  -> ... against set foo
//	node(area:1234) -> ... against the single area with that id
//
// The C++'s "from" attribute is this rewrite's "areas" (see the package doc
// comment for why the two names differ, and why there is no separate "from").
//
// The id form is passed through as a "ref" attribute exactly as the C++ builds
// it, which surfaces area-query's own unknown-attribute error here: `ref`
// needs the by-id area database this rewrite deliberately doesn't have (also
// package doc). Reporting that through the normal attribute channel keeps the
// gap visible without inventing a second diagnostic for it.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line

	areas := "_"
	ref := ""

	if treeIt.Get().Token == ":" && treeIt.Get().Rhs != 0 {
		ref = treeIt.Rhs().Get().Token
		treeIt = treeIt.Lhs()
	}
	if treeIt.Get().Token == "." && treeIt.Get().Rhs != 0 {
		areas = treeIt.Rhs().Get().Token
	}

	attrs := map[string]string{"areas": areas, "into": into}
	if ref != "" {
		attrs["ref"] = ref
	}
	return statement.Create("area-query", lineNr, attrs, gs)
}
