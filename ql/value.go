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
//     rejects itself when it can't produce it. Until Phase 16b every
//     evaluator here was string-valued, so the check would always have
//     passed. It no longer would: a geometry-valued evaluator is one that
//     implements evaluator.GeometryEvaluator, and an expression can now put
//     the wrong kind where a caller needs the other. That is a run-time
//     silence here rather than a parse error — see evaluator/geometry.go's
//     doc comment, which states the cost. The one place the C++ tests a
//     return type outside the checker, lstr's and poly's argument list, *is*
//     ported (evaluator/ql_geometry.go).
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
//   - The runtime-value evaluators, which have no implementation here to
//     dispatch to.
//
// Phase 11c added `maker_by_func_name` — the `func(args)` call form — which was
// previously in that not-ported list, because the element-property evaluators
// (`id()`, `type()`, `is_tag("k")`, `count_tags()`, …) are all spelled that
// way. Phase 14 added the "." branch, the `setname.func(...)` form, for the
// same reason: the aggregators are all spelled that way.
//
// Phase 11 retired one earlier simplification here: the registry held a single
// maker per token, on the grounds that with one maker there was nothing to
// disambiguate. That stopped being true once the operator evaluators landed,
// because two of their tokens are genuinely claimed twice — "-" by both binary
// minus and unary negate, and "!" by both logical not and set-prop's
// delete-key property form. So the registry is now a maker list per token and
// stmtFromTreeNode ports the real selection rule.
package ql

import (
	"github.com/ebuckley/overpass-go/statement"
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
// evaluator's tree node carries ("[", "==", "+") -- plus the "" key, the
// catch-all every unrecognized token falls back to (the C++ registers its
// fixed-value evaluator there; see tag_value.h:58).
//
// The value is a list because a token can have several makers, which sort
// themselves out by subtree structure or by context: see the file doc comment
// on "-" and "!". Unlike statement.Register and RegisterCriterion, a second
// registration for the same token is therefore legal, not a panic.
var evaluatorMakers = map[string][]EvaluatorMaker{}

// RegisterEvaluator appends maker to token's maker list, called from the
// evaluator package's (and statements/setprop's) init().
func RegisterEvaluator(token string, maker EvaluatorMaker) {
	evaluatorMakers[token] = append(evaluatorMakers[token], maker)
}

// evaluatorFunctionMakers is Statement::maker_by_func_name(), keyed by the
// function name of a `name(args)` expression — "id", "type", "is_tag",
// "count_tags" and friends. Same list-valued shape as evaluatorMakers, and for
// the same reason: the C++ registers one maker under five different count_*
// names, and nothing stops two makers sharing a name.
var evaluatorFunctionMakers = map[string][]EvaluatorMaker{}

// RegisterEvaluatorFunction appends maker to the maker list for the function
// name, called from the evaluator package's init().
func RegisterEvaluatorFunction(name string, maker EvaluatorMaker) {
	evaluatorFunctionMakers[name] = append(evaluatorFunctionMakers[name], maker)
}

// stmtFromTreeNode ports stmt_from_tree_node (statement.cc:163-190): offer the
// node to each maker in turn, take the first that accepts, and then keep
// offering it to the rest — if a second maker also accepts, that is an
// ambiguity, and *both* results are discarded in favor of an error.
//
// Two C++ details preserved. The ambiguity message names node's *left child's*
// token rather than the node's own, which reads correctly for the function-call
// form it was written for (`count(...)`, where the left child is the name) and
// oddly for anything else; and a node with no left child resolves to the tree's
// sentinel, so the message says `Function name ""` rather than crashing. This
// path is unreachable for the operators registered here, whose structure checks
// are mutually exclusive, but it is ported rather than dropped.
//
// Not ported: the eval_type/Return_Type_Checker half of the same function (see
// the file doc comment).
func stmtFromTreeNode(node NodePtr, makers []EvaluatorMaker, ctx EvalContext, gs *statement.GlobalSettings) statement.Statement {
	var result statement.Statement
	i := 0
	for ; i < len(makers) && result == nil; i++ {
		result = makers[i].CreateEvaluator(node, ctx, gs)
	}
	for ; i < len(makers); i++ {
		if other := makers[i].CreateEvaluator(node, ctx, gs); other != nil {
			gs.Errors.AddStaticError(`Function name "` + node.Lhs().Get().Token +
				`" has ambiguous resolutions to "` + result.Name() + `" and "` + other.Name() + `".`)
			return nil
		}
	}
	return result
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

	switch token {
	case "(":
		// A "(" node with a left child is the function-call form, and the left
		// child is the name: `id()`, `is_tag("ref")`. Without one it is a
		// parenthesized subexpression, and with neither it is `()`.
		if node.Get().Lhs != 0 {
			name := node.Lhs().Get().Token
			if makers, ok := evaluatorFunctionMakers[name]; ok {
				return stmtFromTreeNode(node, makers, ctx, gs)
			}
			gs.Errors.AddStaticError(`Function "` + name + `" not known`)
			return nil
		}
		if node.Get().Rhs != 0 {
			return createEvaluator(node.Rhs(), ctx, gs)
		}
		gs.Errors.AddStaticError("Empty parentheses cannot be evaluated.")
		return nil

	case ".":
		// The `input.func(...)` form: the "." node's right child is the "("
		// node, and *its* left child is the function name. Only the
		// aggregators are spelled this way (Phase 14).
		if node.Get().Lhs != 0 && node.Get().Rhs != 0 &&
			node.Rhs().Get().Token == "(" && node.Rhs().Get().Lhs != 0 {
			name := node.Rhs().Lhs().Get().Token
			if makers, ok := evaluatorFunctionMakers[name]; ok {
				return stmtFromTreeNode(node, makers, ctx, gs)
			}
			gs.Errors.AddStaticError(`Function "` + name + `" not known`)
			return nil
		}
		// Any other "." node falls to the token registry, and nothing is
		// registered there. The C++ says nothing at all in that case — no
		// maker, no message — and this reproduces the silence.
		if makers, ok := evaluatorMakers["."]; ok {
			return stmtFromTreeNode(node, makers, ctx, gs)
		}
		return nil

	case "":
		gs.Errors.AddStaticError("Evaluator expected, but empty token found.")
		return nil
	}

	if makers, ok := evaluatorMakers[token]; ok {
		if stmt := stmtFromTreeNode(node, makers, ctx, gs); stmt != nil {
			return stmt
		}
	}
	if makers, ok := evaluatorMakers[""]; ok {
		if stmt := stmtFromTreeNode(node, makers, ctx, gs); stmt != nil {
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
