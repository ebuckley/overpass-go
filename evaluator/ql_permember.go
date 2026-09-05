// This file (ql_permember.go) wires the Phase 18 per-member evaluators into
// the QL evaluator-maker registry. Two maker shapes, both function-call
// spelled:
//
//   - Member_Function_Maker< Evaluator_ > (evaluator.h:374-388) for the five
//     that take no argument: pos(), mtype(), ref(), role() and angle(). It is
//     Element_Function_Maker with assert_member_in_context in place of
//     assert_element_in_context, and this rewrite ports neither assertion (see
//     ql/value.go's doc comment), so ql.go's elementFunctionMaker already is
//     it.
//   - Per_Member_Aggregator_Maker< Evaluator_ > (per_member.h:67-98) for
//     per_member(...) and per_vertex(...), which take exactly one evaluator
//     argument. It is ql.go's endomorphismMaker with a different missing-
//     argument wording, which is why it is written out here rather than
//     reused.
//
// The C++ builds the argument of per_member/per_vertex in the
// member_eval_possible context, which is the whole point of that context: it
// is what allows pos() and friends inside and refuses them outside. This
// rewrite has no such context, so the argument is built like any other
// expression and a stray pos() is a run-time "" rather than a parse error —
// the same trade ql/value.go already records for the element-context half.

package evaluator

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	for name, def := range memberFunctionDefs {
		ql.RegisterEvaluatorFunction(def.funcName, elementFunctionMaker{name: name})
	}
	ql.RegisterEvaluatorFunction("per_member", perMemberMaker{name: perMemberName, funcName: "per_member"})
	ql.RegisterEvaluatorFunction("per_vertex", perMemberMaker{name: perVertexName, funcName: "per_vertex"})
}

// perMemberMaker is Per_Member_Aggregator_Maker< Evaluator_ >.
type perMemberMaker struct{ name, funcName string }

func (m perMemberMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasInputSet(gs.Errors, false) ||
		!node.AssertHasArguments(gs.Errors, true) {
		return nil
	}

	stmt := statement.Create(m.name, node.Get().Line, nil, gs)
	if stmt == nil {
		return nil
	}

	if arg := ql.CreateEvaluatorSubtree(node.Rhs(), ctx, gs); arg != nil {
		stmt.AddStatement(arg, "")
	} else {
		gs.Errors.AddStaticError(m.funcName + "(...) needs an argument")
	}
	return stmt
}
