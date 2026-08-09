// This file (value.go) is Phase 10e-1: the QL evaluator-expression parser --
// `parse_value_tree` (map_ql_parser.cc:146-156) plus the dispatch half of
// `Statement::Factory::create_evaluator` (statement.cc:218-312) and the
// evaluator-maker registry it reads (`Statement::maker_by_token()`).
// Everything that takes an evaluator expression goes through here: `if`'s and
// `retro`'s condition (Phase 10d-2) and `make`/`convert`'s property values
// (10e-2).
//
// **This is a deliberately small port of a deliberately small subsystem.**
// The `evaluator` package it feeds is itself a documented stand-in for the
// C++'s ~20-file expression sub-language (see its package doc and PLAN.md's
// Phase 4b), so this parser reaches exactly the three evaluators that exist:
// a fixed value, a tag lookup, and the two comparison operators. What is NOT
// ported, and why:
//
//   - `Return_Type_Checker`. Every C++ maker is handed a checker for the
//     return type its caller needs (string / container / geometry) and
//     rejects itself when it can't produce it. Every evaluator here is
//     string-valued, so the check would always pass.
//   - `QL_Context`'s element-context half. The C++ has five contexts; three
//     of them (elem_eval_possible / member_eval_possible vs. the rest) exist
//     to reject an evaluator that reads "the current element" where there is
//     no current element -- `assert_element_in_context` (evaluator.cc:31-45).
//     This rewrite's tag lookup reads the first element of a *named set*
//     instead of a per-element context (see evaluator's package doc), so
//     there is no context in which it is meaningless, and nothing to assert.
//     EvalContext below keeps only the distinction that does change behavior
//     here: make's property list vs. convert's vs. everything else, which is
//     what set-prop's own maker gates on.
//   - The maker-*list* per token, and with it `stmt_from_tree_node`'s
//     ambiguity detection ("Function name X has ambiguous resolutions to A
//     and B"). Ambiguity arises when several evaluators claim one token and
//     sort themselves out by context/structure; with one maker per token
//     there is nothing to disambiguate.
//   - `maker_by_func_name` (the `func(args)` call form) and the `.`-rooted
//     member/runtime-value forms. No function-shaped or set-qualified
//     evaluator exists here to register under them.
package ql

import (
	"overpass-go/statement"
)

// EvalContext is the surviving part of Statement::QL_Context (statement.h:132):
// which syntactic position an expression is being parsed in. Only the three
// values that change a maker's behavior here are kept -- see the file doc
// comment for the two the C++ additionally uses to police element context.
type EvalContext int

const (
	// ContextEvaluatorExpected is Statement::evaluator_expected: a plain
	// expression position (if/retro conditions, and every operand nested
	// inside another evaluator).
	ContextEvaluatorExpected EvalContext = iota
	// ContextGeneric is Statement::generic: make's property list.
	ContextGeneric
	// ContextInConvert is Statement::in_convert: convert's property list,
	// which additionally allows the generic-tag-copy property.
	ContextInConvert
)

// EvaluatorMaker builds one evaluator statement from the token-tree node it
// was dispatched on. Ported from Statement::Evaluator_Maker (statement.h),
// minus the eval_type parameter (see the file doc comment).
//
// Returning nil means "not applicable" rather than "error": createEvaluator
// falls back to the ""-keyed maker when a token-keyed one declines, exactly
// as the C++ does. A maker that declines for a reason worth telling the user
// about records a static error first, also as in the C++.
type EvaluatorMaker interface {
	CreateEvaluator(node NodePtr, ctx EvalContext, gs *statement.GlobalSettings) statement.Statement
}

// evaluatorMakers is Statement::maker_by_token(), keyed by the token the
// evaluator's tree node carries ("[", "==", "!=") -- plus the "" key, the
// catch-all every unrecognized token falls back to (the C++ registers its
// fixed-value evaluator there; see tag_value.h:58).
var evaluatorMakers = map[string]EvaluatorMaker{}

// RegisterEvaluator adds maker under token, called from the evaluator
// package's init(). Duplicate registration panics, the same convention
// statement.Register and RegisterCriterion already establish.
func RegisterEvaluator(token string, maker EvaluatorMaker) {
	if _, exists := evaluatorMakers[token]; exists {
		panic("ql: duplicate evaluator registration for " + token)
	}
	evaluatorMakers[token] = maker
}

// ParseValueTree ports parse_value_tree (map_ql_parser.cc:146-156): parse one
// expression off lex with the 10b token-tree parser, then turn it into an
// evaluator statement tree. Returns nil for empty input (and for any
// expression no maker accepts, after recording why).
func ParseValueTree(lex *Lexer, gs *statement.GlobalSettings, parenthesisExpected bool, ctx EvalContext) statement.Statement {
	tree := NewTree(lex, gs.Errors, parenthesisExpected)
	if tree.Root().Get().Rhs == 0 {
		return nil
	}
	return createEvaluator(tree.Root().Rhs(), ctx, gs)
}

// createEvaluator ports create_evaluator's dispatch (statement.cc:218-312),
// restricted as described in the file doc comment. The three trailing
// "cannot be used as ..." diagnostics, and the unary case's recovery by
// descending into the right-hand side anyway, are ported exactly.
func createEvaluator(node NodePtr, ctx EvalContext, gs *statement.GlobalSettings) statement.Statement {
	token := node.Get().Token

	switch {
	case token == "(":
		// The C++ checks the function-call form first (a "(" node with a
		// left-hand function name); with no function evaluators registered
		// here, only the parenthesized-subexpression form remains.
		if node.Get().Rhs != 0 {
			return createEvaluator(node.Rhs(), ctx, gs)
		}
		gs.Errors.AddStaticError("Empty parentheses cannot be evaluated.")
		return nil

	case token == "":
		gs.Errors.AddStaticError("Evaluator expected, but empty token found.")
		return nil
	}

	if maker, ok := evaluatorMakers[token]; ok {
		if stmt := maker.CreateEvaluator(node, ctx, gs); stmt != nil {
			return stmt
		}
	}
	if maker, ok := evaluatorMakers[""]; ok {
		if stmt := maker.CreateEvaluator(node, ctx, gs); stmt != nil {
			return stmt
		}
	}

	switch {
	case node.Get().Lhs != 0 && node.Get().Rhs != 0:
		gs.Errors.AddStaticError(`"` + token + `" cannot be used as binary operator`)
	case node.Get().Lhs != 0:
		gs.Errors.AddStaticError(`"` + token + `" needs a right hand side argument`)
	case node.Get().Rhs != 0:
		gs.Errors.AddStaticError(`"` + token + `" cannot be used as unary operator`)
		return createEvaluator(node.Rhs(), ctx, gs)
	default:
		gs.Errors.AddStaticError(`Token "` + token + `" has not been recognized as statement`)
	}
	return nil
}

// CreateEvaluatorSubtree is createEvaluator exposed to the evaluator package's
// own makers, which need it to build their children (the C++'s makers call
// back into stmt_factory.create_evaluator the same way).
func CreateEvaluatorSubtree(node NodePtr, ctx EvalContext, gs *statement.GlobalSettings) statement.Statement {
	return createEvaluator(node, ctx, gs)
}
