// This file (criterion.go) wires newer into Phase 10c's QL criterion-maker
// registry (ql.RegisterCriterion), ported from Newer_Statement::Criterion_Maker
// (newer.h:47-55) and its create_criterion (newer.cc:134-148).
package newer

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("newer", criterionMaker{})
}

// criterionMaker is Newer_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (newer.h:49): newer is
// a pure filter, never a statement in its own right.
func (criterionMaker) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports create_criterion (newer.cc:134-148): the single
// quoted argument of `(newer:"2012-09-14T07:00:00Z")` becomes the "than"
// attribute. Note there is no "into" -- newer has no output set of its own
// (newer.cc:157's attribute list has only "than"). Anything but a ":" node
// with a right-hand side yields no statement, silently, matching the C++'s
// own errorless `return 0`.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	if node.Get().Token != ":" || node.Get().Rhs == 0 {
		return nil
	}

	return statement.Create("newer", node.Get().Line, map[string]string{
		"than": ql.DecodeJSON(node.Rhs().Get().Token),
	}, gs)
}
