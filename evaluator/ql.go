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

	"overpass-go/ql"
	"overpass-go/statement"
)

func init() {
	ql.RegisterEvaluator("", fixedMaker{})
	ql.RegisterEvaluator("[", valueMaker{})
	ql.RegisterEvaluator("==", operatorMaker{op: "=="})
	ql.RegisterEvaluator("!=", operatorMaker{op: "!="})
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

// operatorMaker is one instance of Operator_Eval_Maker<Evaluator_> for the
// two comparison operators this rewrite's BinaryOp implements.
type operatorMaker struct{ op string }

// CreateEvaluator ports Operator_Eval_Maker::create_evaluator (evaluator.h:
// 400-414) together with Evaluator_Pair_Operator::add_substatements
// (binary_operators.cc:41-63). ctx is passed down to both operands
// unchanged, as add_substatements does. Includes its
// applicable_by_subtree_structure check (both children present) and the
// exact wording of its two missing-operand errors.
func (m operatorMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if node.Get().Lhs == 0 || node.Get().Rhs == 0 {
		return nil
	}

	stmt := statement.Create("eval-binary-op", node.Get().Line, map[string]string{"op": m.op}, gs)
	if stmt == nil {
		return nil
	}

	if lhs := ql.CreateEvaluatorSubtree(node.Lhs(), ctx, gs); lhs != nil {
		stmt.AddStatement(lhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator "` + m.op + `" needs a left-hand-side argument`)
	}
	if rhs := ql.CreateEvaluatorSubtree(node.Rhs(), ctx, gs); rhs != nil {
		stmt.AddStatement(rhs, "")
	} else {
		gs.Errors.AddStaticError(`Operator "` + m.op + `" needs a right-hand-side argument`)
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
