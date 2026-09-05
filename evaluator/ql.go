// This file (ql.go) wires this package's three evaluators into Phase 10e-1's
// QL evaluator-maker registry (ql.RegisterEvaluator), porting
// Evaluator_Fixed::Evaluator_Maker (tag_value.h:55-60, tag_value.cc:28-50),
// Evaluator_Value::Evaluator_Maker (tag_value.h:277-283, tag_value.cc:137-172)
// and Operator_Eval_Maker (evaluator.h:400-420) for the "=="/"!=" instances
// of the C++'s binary-operator template family.
//
// The dependency direction matches the criterion registry's (see ql/
// criterion.go): this package imports ql to register itself; ql must never
// import this package.
package evaluator

import (
	"strconv"
	"strings"

	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterEvaluator("", fixedMaker{})
	ql.RegisterEvaluator("[", valueMaker{})
	ql.RegisterEvaluator("::", genericMaker{})

	// One Operator_Eval_Maker< Evaluator_ > per operator, keyed by its token.
	// "-" gets two makers, since binary minus and unary negate share the
	// token and are told apart by subtree structure alone.
	for name, def := range pairOperatorDefs {
		ql.RegisterEvaluator(def.token, pairOperatorMaker{name: name, token: def.token})
	}
	for name, def := range prefixOperatorDefs {
		ql.RegisterEvaluator(def.token, prefixOperatorMaker{name: name, token: def.token})
	}
	ql.RegisterEvaluator("?", ternaryMaker{})

	// One Element_Function_Maker< Evaluator_ > per zero-argument property.
	for name, def := range propertyDefs {
		ql.RegisterEvaluatorFunction(def.funcName, elementFunctionMaker{name: name})
	}
	// The string endomorphisms are function-shaped like the properties, but
	// take exactly one evaluator argument. String_Endom_Evaluator_Maker
	// (string_endomorphisms.h:60-90) is Element_Function_Maker's one-argument
	// sibling.
	for name, def := range endomorphismDefs {
		ql.RegisterEvaluatorFunction(def.token, endomorphismMaker{name: name, funcName: def.token})
	}
	ql.RegisterEvaluatorFunction("is_tag", isTagMaker{})
	for _, funcName := range []string{"count_tags", "count_members",
		"count_distinct_members", "count_by_role", "count_distinct_by_role"} {
		ql.RegisterEvaluatorFunction(funcName, propCountMaker{funcName: funcName})
	}

	// One Aggregator_Evaluator_Maker< Evaluator_ > per aggregator
	// (aggregators.h:93-125). These are the only functions that may carry an
	// input set, and the only reason ql/value.go has a "." branch at all.
	for name, def := range aggregatorDefs {
		ql.RegisterEvaluatorFunction(def.funcName, aggregatorMaker{name: name, funcName: def.funcName})
	}
	ql.RegisterEvaluatorFunction("count", setCountMaker{})
}

// fixedMaker is Evaluator_Fixed::Evaluator_Maker, registered under the ""
// catch-all key: it is offered every token no other maker claimed.
type fixedMaker struct{}

// CreateEvaluator ports tag_value.cc:28-50. A node with children isn't a
// literal (declined silently, so the caller's own diagnostics run); a
// childless node that is neither quoted nor numeric gets the C++'s
// distinctive "Put quotation marks around ..." hint, which is what an
// unquoted bare word in an evaluator position actually means.
func (fixedMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if node.Get().Lhs != 0 || node.Get().Rhs != 0 {
		return nil
	}

	token := node.Get().Token
	if !isQuoted(token) && !isNumeric(token) {
		gs.Errors.AddStaticError(`Put quotation marks around "` + token +
			`" if it should be a constant and not a tag evaluation.`)
		return nil
	}

	// The C++'s eval-fixed carries its constant in a "v" attribute; this
	// rewrite's stand-in (Literal, registered as "eval-literal") calls the
	// same thing "value" -- see this package's doc comment on why the two
	// aren't the same statement.
	return statement.Create("eval-literal", node.Get().Line, map[string]string{
		"value": ql.DecodeJSON(token),
	}, gs)
}

// genericMaker is Evaluator_Generic::Evaluator_Maker (tag_value.h:414-419,
// tag_value.cc:432-440): the bare "::" that reads the value of the tag key a
// generic set-prop is iterating.
//
// It is registered on the "::" token, which set-prop also reads — but only on
// the *left* of the equal sign, where set-prop's own maker takes the node
// apart itself and never dispatches it here. This maker therefore only ever
// sees a right-hand "::", and declines a node with children exactly as the
// C++ does, which leaves `x::y` to the "" catch-all and to createEvaluator's
// trailing diagnostics.
type genericMaker struct{}

func (genericMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if node.Get().Lhs != 0 || node.Get().Rhs != 0 {
		return nil
	}
	return statement.Create(genericName, node.Get().Line, nil, gs)
}

// valueMaker is Evaluator_Value::Evaluator_Maker: the `t["key"]` tag lookup,
// dispatched on the "[" node whose left child is the function name "t".
type valueMaker struct{}

// CreateEvaluator ports tag_value.cc:137-172, with one documented
// divergence. The C++ builds the key as a *child evaluator*, so the key can
// itself be any string-valued expression (`t[t["ref"]]`). This rewrite's
// TagValue takes the key as a plain "k" attribute, so only a literal key can
// be represented; a computed key is a static error here rather than a
// working query.
func (valueMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	lineNr := node.Get().Line

	if node.Get().Lhs == 0 || node.Lhs().Get().Lhs != 0 || node.Lhs().Get().Rhs != 0 ||
		node.Lhs().Get().Token != "t" {
		gs.Errors.AddStaticError(`Tag evaulation needs function name "t" before the left bracket`)
		return nil
	}
	if node.Get().Rhs == 0 {
		gs.Errors.AddStaticError(`Operator "[" needs a tag key as argument`)
		return nil
	}

	key := node.Rhs()
	if key.Get().Lhs != 0 || key.Get().Rhs != 0 || !isQuoted(key.Get().Token) {
		gs.Errors.AddStaticError("tag-value: the tag key must be a quoted literal " +
			"(this rewrite's tag-value takes its key as an attribute, not as a child evaluator).")
		return nil
	}

	return statement.Create("tag-value", lineNr, map[string]string{
		"k": ql.DecodeJSON(key.Get().Token),
	}, gs)
}

// evaluatorPositionAllowed ports the context guard every
// Operator_Eval_Maker::create_evaluator opens with (evaluator.h:404-406): an
// operator is only an evaluator where an evaluator is expected. This is what
// keeps "!" out of a make/convert property list, where set-prop's own maker
// claims the same token for the delete-key form.
//
// The C++ tests three contexts (evaluator_expected, elem_eval_possible,
// member_eval_possible); the latter two do not exist here, since this rewrite
// does not police element context (see ql/value.go's doc comment).
func evaluatorPositionAllowed(ctx ql.EvalContext) bool {
	return ctx == ql.ContextEvaluatorExpected
}

// pairOperatorMaker is Operator_Eval_Maker< Evaluator_ > for one infix
// operator.
type pairOperatorMaker struct{ name, token string }

// CreateEvaluator ports Operator_Eval_Maker::create_evaluator (evaluator.h:
// 400-414) together with Evaluator_Pair_Operator::add_substatements
// (binary_operators.cc:41-63): the context guard, the
// applicable_by_subtree_structure check (binary_operators.h:88 — both children
// present, which is what distinguishes binary minus from unary negate), then
// both operands built with ctx passed down unchanged, each with the exact
// wording of its missing-operand error.
func (m pairOperatorMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !evaluatorPositionAllowed(ctx) {
		return nil
	}
	if node.Get().Lhs == 0 || node.Get().Rhs == 0 {
		return nil
	}

	stmt := statement.Create(m.name, node.Get().Line, nil, gs)
	if stmt == nil {
		return nil
	}

	if lhs := ql.CreateEvaluatorSubtree(node.Lhs(), ctx, gs); lhs != nil {
		stmt.AddStatement(lhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator "` + m.token + `" needs a left-hand-side argument`)
	}
	if rhs := ql.CreateEvaluatorSubtree(node.Rhs(), ctx, gs); rhs != nil {
		stmt.AddStatement(rhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator "` + m.token + `" needs a right-hand-side argument`)
	}

	return stmt
}

// prefixOperatorMaker is Operator_Eval_Maker< Evaluator_ > for one prefix
// operator.
type prefixOperatorMaker struct{ name, token string }

// CreateEvaluator ports the same maker together with
// Evaluator_Prefix_Operator::add_substatements (unary_operators.cc:32-45). The
// structure check is unary_operators.h:68's — a right child and *no* left
// child, the exact complement of the infix check.
func (m prefixOperatorMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !evaluatorPositionAllowed(ctx) {
		return nil
	}
	if node.Get().Lhs != 0 || node.Get().Rhs == 0 {
		return nil
	}

	stmt := statement.Create(m.name, node.Get().Line, nil, gs)
	if stmt == nil {
		return nil
	}

	if rhs := ql.CreateEvaluatorSubtree(node.Rhs(), ctx, gs); rhs != nil {
		stmt.AddStatement(rhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator "` + m.token + `" needs a right-hand-side argument`)
	}

	return stmt
}

// ternaryMaker is Operator_Eval_Maker< Ternary_Evaluator >.
type ternaryMaker struct{}

// CreateEvaluator ports Ternary_Evaluator::add_substatements
// (ternary_operator.cc:53-99). The grammar is `cond ? lhs : rhs`, which the
// token tree shapes as a "?" node whose right child is a ":" node — so the
// three operands are node.Lhs, node.Rhs.Lhs and node.Rhs.Rhs, and a "?" whose
// right child is not a ":" is an error rather than a decline.
//
// Not ported: the return-type threading around the two branches (the C++ takes
// lhs's return type as what it requires of rhs, and reports a mismatch). Every
// evaluator here is string-valued, so the requirement is vacuous — which is
// also why the third operand's error message, which names that requirement, is
// kept verbatim even though nothing here can violate it.
func (ternaryMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !evaluatorPositionAllowed(ctx) {
		return nil
	}
	if node.Get().Lhs == 0 || node.Get().Rhs == 0 {
		return nil
	}

	if node.Rhs().Get().Token != ":" {
		gs.Errors.AddStaticError(`Operator "?" must have a ":" operator as right-hand-side argument`)
		return nil
	}

	stmt := statement.Create("eval-ternary", node.Get().Line, nil, gs)
	if stmt == nil {
		return nil
	}

	if cond := ql.CreateEvaluatorSubtree(node.Lhs(), ctx, gs); cond != nil {
		stmt.AddStatement(cond, "")
	} else {
		gs.Errors.AddStaticError(`Operator "?" needs a left-hand-side argument`)
	}
	if lhs := ql.CreateEvaluatorSubtree(node.Rhs().Lhs(), ctx, gs); lhs != nil {
		stmt.AddStatement(lhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator ":" of operator "?" needs a left-hand-side argument`)
	}
	if rhs := ql.CreateEvaluatorSubtree(node.Rhs().Rhs(), ctx, gs); rhs != nil {
		stmt.AddStatement(rhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator ":" of operator "?" needs a right-hand-side argument` +
			` with the same return type as the left-hand-side argument`)
	}

	return stmt
}

func isQuoted(token string) bool {
	return token != "" && (token[0] == '"' || token[0] == '\'')
}

// isNumeric reports whether token parses as an integer or a float, the pair
// of try_int64/try_double checks tag_value.cc:39 makes.
func isNumeric(token string) bool {
	if _, err := strconv.ParseInt(token, 10, 64); err == nil {
		return true
	}
	_, err := strconv.ParseFloat(token, 64)
	return err == nil
}

// ---------------------------------------------------------------------
// Element-property makers (Phase 11c)
// ---------------------------------------------------------------------

// elementFunctionMaker is Element_Function_Maker< Evaluator_ >
// (evaluator.h:361-372) for one zero-argument property function.
//
// Its three structural assertions are ported exactly: the node must be a
// function call, must not carry an input set (`.foo.id()` is rejected), and
// must have no arguments (`id(1)` is rejected). The fourth,
// assert_element_in_context, is not ported — see ql/value.go's doc comment.
type elementFunctionMaker struct{ name string }

func (m elementFunctionMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasInputSet(gs.Errors, false) ||
		!node.AssertHasArguments(gs.Errors, false) {
		return nil
	}
	return statement.Create(m.name, node.Get().Line, nil, gs)
}

// isTagMaker ports Evaluator_Is_Tag::Evaluator_Maker::create_evaluator
// (tag_value.cc:287-305): one required argument, which must be a bare token
// (no subtree), decoded as a JSON string.
type isTagMaker struct{}

func (isTagMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasInputSet(gs.Errors, false) ||
		!node.AssertHasArguments(gs.Errors, true) {
		return nil
	}

	arg := node.Rhs()
	if arg.Get().Lhs != 0 || arg.Get().Rhs != 0 {
		gs.Errors.AddStaticError("is_tag(key) needs a simple string as argument")
		return nil
	}

	return statement.Create(isTagName, node.Get().Line, map[string]string{
		"k": ql.DecodeJSON(arg.Get().Token),
	}, gs)
}

// propCountMaker ports Evaluator_Properties_Count::Evaluator_Maker::
// create_evaluator (tag_value.cc:458-542). One maker serves all five count_*
// names, and the "type" attribute is the function name with its "count_" prefix
// removed — literally func_name.substr(6), which is why the five names and the
// five allowed type values line up exactly.
//
// The argument rules differ per name, and are ported as they are:
//
//   - count_by_role / count_distinct_by_role require a role argument, and
//     optionally take a members_type as a second argument after a comma.
//   - count_members / count_distinct_members take an optional members_type as
//     their only argument.
//   - count_tags takes none at all.
type propCountMaker struct{ funcName string }

func (m propCountMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasInputSet(gs.Errors, false) {
		return nil
	}

	attrs := map[string]string{"type": strings.TrimPrefix(m.funcName, "count_")}
	// The C++ takes substr(6) unconditionally when the name is longer than six
	// characters, which for every registered name is exactly this.
	name := node.Lhs().Get().Token

	switch m.funcName {
	case "count_by_role", "count_distinct_by_role":
		if node.Get().Rhs == 0 {
			gs.Errors.AddStaticError(name + "() must have the name of the wanted role as argument")
			return nil
		}
		arg := node.Rhs()
		if arg.Get().Token == "," && arg.Get().Lhs != 0 && arg.Get().Rhs != 0 {
			role := arg.Lhs()
			if role.Get().Lhs != 0 || role.Get().Rhs != 0 {
				gs.Errors.AddStaticError(name + "() needs a single literal expression as argument for the wanted role")
				return nil
			}
			attrs["role"] = ql.DecodeJSON(role.Get().Token)

			membersType := arg.Rhs()
			if !isMembersTypeWord(membersType) {
				gs.Errors.AddStaticError(name +
					"(...) can only have one of the words nodes, ways, or relations as second argument")
				return nil
			}
			attrs["members_type"] = membersType.Get().Token
		} else if arg.Get().Lhs == 0 && arg.Get().Rhs == 0 {
			attrs["role"] = ql.DecodeJSON(arg.Get().Token)
		} else {
			gs.Errors.AddStaticError(name + "() needs a single literal expression as argument for the wanted role")
			return nil
		}

	case "count_members", "count_distinct_members":
		if node.Get().Rhs != 0 {
			arg := node.Rhs()
			if !isMembersTypeWord(arg) {
				gs.Errors.AddStaticError(name +
					"(...) can only have one of the words nodes, ways, or relations as an argument")
				return nil
			}
			attrs["members_type"] = arg.Get().Token
		}

	default:
		if !node.AssertHasArguments(gs.Errors, false) {
			return nil
		}
	}

	return statement.Create(propCountName, node.Get().Line, attrs, gs)
}

// isMembersTypeWord reports whether p is a bare token naming a member type.
// "rels" is accepted alongside "relations", as in tag_value.cc:489.
func isMembersTypeWord(p ql.NodePtr) bool {
	if p.Get().Lhs != 0 || p.Get().Rhs != 0 {
		return false
	}
	switch p.Get().Token {
	case "nodes", "ways", "relations", "rels":
		return true
	}
	return false
}

// endomorphismMaker is String_Endom_Evaluator_Maker< Evaluator_ >
// (string_endomorphisms.h:60-90): a function taking exactly one evaluator
// argument, which becomes the single child.
type endomorphismMaker struct{ name, funcName string }

func (m endomorphismMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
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
		gs.Errors.AddStaticError(`Function "` + m.funcName + `" needs an argument`)
	}
	return stmt
}

// ---------------------------------------------------------------------
// Aggregator makers (Phase 14)
// ---------------------------------------------------------------------

// tryParseInputSet ports try_parse_input_set (aggregators.cc:151-189): read the
// optional `setname.` prefix off a function-call node and say which of the two
// shapes it is. ok is false for "this node is not an aggregator call at all",
// which is a silent decline, and also for the two shapes that are malformed,
// which record a message first.
func tryParseInputSet(node ql.NodePtr, message string, gs *statement.GlobalSettings) (inputSet string, explicit, ok bool) {
	if node.Get().Token == "(" {
		// The bare `func(...)` form. No left child means no function name, so
		// this is not a call and no other maker's business either.
		if node.Get().Lhs == 0 {
			return "", false, false
		}
		if node.Get().Rhs == 0 {
			gs.Errors.AddStaticError(message)
			return "", false, false
		}
		return "_", false, true
	}

	// The `setname.func(...)` form, where node is the ".".
	if node.Get().Lhs == 0 {
		return "", false, false
	}
	if node.Get().Rhs == 0 || node.Rhs().Get().Rhs == 0 {
		gs.Errors.AddStaticError(message)
		return "", false, false
	}
	if node.Rhs().Get().Lhs == 0 {
		gs.Errors.AddStaticError("Input set required if dot is present")
		return "", false, false
	}
	return node.Lhs().Get().Token, true, true
}

// aggregatorMaker is Aggregator_Evaluator_Maker< Evaluator_ >
// (aggregators.h:93-125): an optional input set, then exactly one evaluator
// argument, which becomes the single child.
type aggregatorMaker struct{ name, funcName string }

func (m aggregatorMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	message := m.funcName + "(...) needs an argument"
	input, explicit, ok := tryParseInputSet(node, message, gs)
	if !ok {
		return nil
	}

	stmt := statement.Create(m.name, node.Get().Line, map[string]string{"from": input}, gs)
	if stmt == nil {
		return nil
	}

	// The argument hangs off the "(" node, which is the node itself in the
	// bare form and its right child in the `setname.` one.
	arg := node.Rhs()
	if explicit {
		arg = node.Rhs().Rhs()
	}
	if child := ql.CreateEvaluatorSubtree(arg, ctx, gs); child != nil {
		stmt.AddStatement(child, "")
	} else {
		gs.Errors.AddStaticError(message)
	}
	return stmt
}

// setCountMaker ports Evaluator_Set_Count::Evaluator_Maker::create_evaluator
// (aggregators.cc:402-433). count() takes a bare type word rather than an
// evaluator, so it reads that word straight off the tree instead of recursing.
type setCountMaker struct{}

func (setCountMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasArguments(gs.Errors, true) {
		return nil
	}

	attrs := map[string]string{}
	if node.Get().Token == "(" {
		attrs["from"] = "_"
		attrs["type"] = node.Rhs().Get().Token
	} else {
		attrs["from"] = node.Lhs().Get().Token
		attrs["type"] = node.Rhs().Rhs().Get().Token
	}

	if !countableTypes[attrs["type"]] {
		gs.Errors.AddStaticError(`"count" accepts only one of "nodes", "ways", "relations", "deriveds",` +
			` "nwr", "nw", "wr", or "nr" as type argument.`)
		return nil
	}
	return statement.Create(setCountName, node.Get().Line, attrs, gs)
}
