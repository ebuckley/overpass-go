// This file registers filter's QL criterion form, `(if: <Evaluator>)`, ported
// from Filter_Statement::Criterion_Maker (filter.h:66-75, filter.cc:104-131).
// The file layout matches every other criterion in this rewrite (see
// statements/idquery/criterion.go, where the pattern started).

package filter

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("if", criterionMaker{})
}

type criterionMaker struct{}

// CanStandalone is always false (filter.h:69): unlike `id` or `bbox`, an `if`
// clause can never be the whole statement — there is nothing for it to filter.
// The C++ doc comment in filter.h notes it cannot even be a query's *only*
// condition, "due to implementation reasons"; that restriction lives in
// query.cc's own validation rather than here, and this rewrite does not have
// it (see the note in query's package doc on the absent "Filters too weak"
// error, which is the same restriction's other half).
func (criterionMaker) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports Filter_Statement::Criterion_Maker::create_criterion
// (filter.cc:104-131). The expression is taken from one of two shapes:
//
//   - the ordinary one, where the subtree root is the ":" of `if:` with "if"
//     as its left child, so the expression is simply its right child; or
//   - anything else, where a spliced copy of the subtree with its
//     leftmost-but-one node removed is used instead. That second shape is
//     reachable when the expression contains an operator binding *looser* than
//     ":" (priority 4) — only "," (1), "=" (2) and "?" (3) — so that the root
//     is that operator rather than the ":". `(if: a ? b : c)` is the realistic
//     case.
//
// The evaluator is built in the element-context-possible context. This rewrite
// collapses the C++'s five QL_Contexts to three and does not police element
// context at all (see ql/value.go's doc comment), so that maps to
// ContextEvaluatorExpected — which is also what lets the operator makers accept
// the expression at all.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	lineNr := node.Get().Line

	var criterion statement.Statement
	if node.Get().Token == ":" && node.Get().Rhs != 0 && node.Get().Lhs != 0 &&
		node.Lhs().Get().Token == "if" {
		criterion = ql.CreateEvaluatorSubtree(node.Rhs(), ql.ContextEvaluatorExpected, gs)
	} else {
		pruned := ql.NewSplicedTree(node, ql.FindLeftmostButOne(node))
		criterion = ql.CreateEvaluatorSubtree(pruned.Root().Rhs(), ql.ContextEvaluatorExpected, gs)
	}

	// A criterion that could not be built yields no filter statement at all,
	// and no diagnostic of its own — whatever failed already recorded one.
	if criterion == nil {
		return nil
	}

	stmt := statement.Create("filter", lineNr, nil, gs)
	if stmt == nil {
		return nil
	}
	stmt.AddStatement(criterion, "")
	return stmt
}
