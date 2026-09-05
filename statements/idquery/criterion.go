// This file (criterion.go) wires id-query into Phase 10c's QL
// criterion-maker registry (ql.RegisterCriterion), ported from
// Id_Query_Statement::Criterion_Maker (id_query.h:44-52) and its
// create_criterion (id_query.cc:36-73). This is the one concrete
// CriterionMaker Phase 10c-1 wires end-to-end, as a proof the registry
// mechanism works; around/bbox-query/polygon-query/user/newer/changed are
// Phase 10c-2.
package idquery

import (
	"fmt"

	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("id", criterionMaker{})
}

// criterionMaker is Id_Query_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (id_query.h:46-47):
// true only for the three element types id-query natively distinguishes.
func (criterionMaker) CanStandalone(elementType string) bool {
	return elementType == "node" || elementType == "way" || elementType == "relation"
}

// CreateCriterion ports Criterion_Maker::create_criterion (id_query.cc:
// 36-73). Its own tree-walk is separate from (and runs after) ql's
// numeric-override dispatch walk: it walks down the left spine of comma
// nodes off node, collecting each comma's right child's token (in source
// order, via prepend), stopping at the first non-comma node -- which is
// either a ":" node (the "id:1,2,3" shape, whose own Rhs supplies the first
// ref) or a bare numeric leaf (the "(1234567)" shape reached via ql's
// numeric-override rule, whose own token supplies the first and only ref).
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	lineNr := node.Get().Line

	treeIt := node
	var ref []string
	for treeIt.Get().Token == "," && treeIt.Get().Rhs != 0 && treeIt.Get().Lhs != 0 {
		ref = append([]string{treeIt.Rhs().Get().Token}, ref...)
		treeIt = treeIt.Lhs()
	}

	if treeIt.Get().Token == ":" && treeIt.Get().Rhs != 0 {
		ref = append([]string{treeIt.Rhs().Get().Token}, ref...)
	} else {
		ref = append([]string{treeIt.Get().Token}, ref...)
	}

	attrs := map[string]string{"into": into}
	switch elementType {
	case "nwr", "nw", "wr", "nr":
		// type left unset -- matches id_query.cc's own exclusion list.
	default:
		attrs["type"] = elementType
	}
	for i, v := range ref {
		if i == 0 {
			attrs["ref"] = v
		} else {
			attrs[fmt.Sprintf("ref_%d", i)] = v
		}
	}

	return statement.Create("id-query", lineNr, attrs, gs)
}
