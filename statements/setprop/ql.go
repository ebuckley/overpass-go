// This file (ql.go) wires set-prop into Phase 10e-1's QL evaluator-maker
// registry (ql.RegisterEvaluator), ported from
// Set_Prop_Statement::Evaluator_Maker (set_prop.h:168-175) and its
// create_evaluator (set_prop.cc:28-113). A property assignment is an
// *evaluator* in the C++ grammar, not a statement form of its own -- which is
// why `make`/`convert`'s property list is parsed as one comma expression and
// each element handed to create_evaluator, and why this maker lives here
// rather than in ql's own make/convert parser.
//
// The four spellings, all dispatched from the "=" or "!" token at the root of
// the element's subtree:
//
//	k=<expr>       a tag property        (keytype="tag")
//	!k             delete a tag          (keytype="tag", no value)
//	::id=<expr>    the element id        (keytype="id")
//	::geom=<expr>  the geometry          (keytype="geometry")
//	::=<expr>      copy remaining tags   (keytype="generic", convert only)
//	::x=<expr>     copy from set x       (keytype="generic", from="x")
package setprop

import (
	"overpass-go/ql"
	"overpass-go/statement"
)

func init() {
	ql.RegisterEvaluator("=", evaluatorMaker{})
	ql.RegisterEvaluator("!", evaluatorMaker{})
}

// evaluatorMaker is Set_Prop_Statement::Evaluator_Maker.
type evaluatorMaker struct{}

// CreateEvaluator ports set_prop.cc:28-113. It declines (returns nil without
// a diagnostic) outside make's and convert's property lists, so that "!" and
// "=" keep whatever other meaning they have elsewhere -- the same guard the
// C++ makes with its tree_context check.
func (evaluatorMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	inPropertyList := ctx == ql.ContextGeneric || ctx == ql.ContextInConvert
	lineNr := node.Get().Line

	// "!k": delete a tag. Checked before the context guard below, exactly as
	// the C++ does (both are gated on the same two contexts anyway).
	if inPropertyList && node.Get().Token == "!" && node.Get().Rhs != 0 {
		return statement.Create("set-prop", lineNr, map[string]string{
			"k":       ql.DecodeJSON(node.Rhs().Get().Token),
			"keytype": "tag",
		}, gs)
	}

	if !inPropertyList {
		return nil
	}

	if node.Get().Lhs == 0 {
		gs.Errors.AddStaticError("To set a property it must have a name to the left of the equal sign")
		return nil
	}
	if node.Get().Rhs == 0 {
		gs.Errors.AddStaticError("To set a property it must have a value to the right of the equal sign")
		return nil
	}

	attrs := map[string]string{}
	lhs := node.Lhs()
	if lhs.Get().Token == "::" {
		switch {
		case lhs.Get().Rhs != 0:
			switch lhs.Rhs().Get().Token {
			case "id":
				attrs["keytype"] = "id"
			case "geom":
				attrs["keytype"] = "geometry"
			default:
				gs.Errors.AddStaticError(`The only allowed special properties are "id" and "geometry"`)
			}
		case lhs.Get().Lhs != 0:
			attrs["keytype"] = "generic"
			attrs["from"] = lhs.Lhs().Get().Token
		case ctx == ql.ContextInConvert:
			attrs["keytype"] = "generic"
		default:
			gs.Errors.AddStaticError("The generic tag set property can only be called from convert")
		}
	} else {
		if lhs.Get().Lhs != 0 || lhs.Get().Rhs != 0 {
			gs.Errors.AddStaticError(`if special character "` + lhs.Get().Token +
				`" is present in property name then the property name must be in quotes`)
			return nil
		}
		attrs["k"] = ql.DecodeJSON(lhs.Get().Token)
		attrs["keytype"] = "tag"
	}

	stmt := statement.Create("set-prop", lineNr, attrs, gs)
	if stmt == nil {
		return nil
	}

	// `::=::` (and `::x=::`): the right-hand "::" is the C++'s Evaluator_Generic
	// ("the element's whole tag set", tag_value.h:419). This rewrite has no
	// such evaluator -- generic mode reads its source set directly inside
	// set-prop's own Apply (see the package doc) -- so the token is accepted
	// and consumed here rather than sent to a maker that would reject it.
	// Every other value goes through the normal evaluator dispatch below.
	if attrs["keytype"] == "generic" && isBareGenericToken(node.Rhs()) {
		return stmt
	}

	// The value expression is parsed in a plain evaluator context: the C++
	// distinguishes evaluator_expected (make) from elem_eval_possible
	// (convert) here, but that distinction only drives the element-context
	// assertions this rewrite doesn't reproduce (see ql/value.go's doc).
	if value := ql.CreateEvaluatorSubtree(node.Rhs(), ql.ContextEvaluatorExpected, gs); value != nil {
		stmt.AddStatement(value, "")
	} else {
		gs.Errors.AddStaticError("Property assignment needs a right-hand-side value")
	}

	return stmt
}

// isBareGenericToken reports whether node is a childless "::" -- the
// right-hand side of a generic tag copy.
func isBareGenericToken(node ql.NodePtr) bool {
	return node.Get().Token == "::" && node.Get().Lhs == 0 && node.Get().Rhs == 0
}
