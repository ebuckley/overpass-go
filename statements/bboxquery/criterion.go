// This file (criterion.go) wires bbox-query into Phase 10c's QL
// criterion-maker registry (ql.RegisterCriterion), ported from
// Bbox_Query_Statement::Criterion_Maker (bbox_query.h:45-53) and its
// create_criterion (bbox_query.cc:99-139).
package bboxquery

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("bbox", criterionMaker{})
}

// criterionMaker is Bbox_Query_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (bbox_query.h:47).
func (criterionMaker) CanStandalone(elementType string) bool { return elementType == "node" }

// CreateCriterion ports create_criterion (bbox_query.cc:99-139): the
// four-number list "(s,w,n,e)" walked right-to-left down its comma spine, so
// the rightmost argument is east and the leftmost (the last comma node's own
// left child, not a further comma) is south.
//
// The "bbox" keyword is normally never written out: this maker is reached
// through ql's numeric-override rule, which infers "bbox" for a bare
// comma-rooted number list (see ql/criterion.go's createCriterion).
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line
	attrs := map[string]string{}

	for _, key := range []string{"e", "n", "w"} {
		if treeIt.Get().Token != "," || treeIt.Get().Rhs == 0 || treeIt.Get().Lhs == 0 {
			gs.Errors.AddStaticError("bbox requires four arguments")
			return nil
		}
		attrs[key] = treeIt.Rhs().Get().Token
		treeIt = treeIt.Lhs()
	}

	attrs["s"] = treeIt.Get().Token
	attrs["into"] = into
	return statement.Create("bbox-query", lineNr, attrs, gs)
}
