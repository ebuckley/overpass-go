// This file (ql_geometry.go) wires the Phase 16b evaluators into the QL
// evaluator-maker registry: the geometry evaluators of geometry.go and the
// set-list operators of setlist.go.
//
// Four maker shapes, all function-call spelled:
//
//   - Element_Function_Maker for the two that take no argument, geom() and
//     length(). ql.go's elementFunctionMaker already is it.
//   - Geometry_Endom_Evaluator_Maker (geometry_endomorphisms.h:50-77) and
//     Unary_Set_List_Operator_Evaluator_Maker (set_list_operators.h:58-84)
//     for the one-argument functions. They are the same maker as ql.go's
//     endomorphismMaker, minus the return type each asks of its argument.
//   - Binary_Set_List_Operator_Evaluator_Maker (set_list_operators.h:120-165)
//     and Evaluator_Point::Evaluator_Maker (explicit_geometry.cc:38-77) for
//     the two-argument functions, which read a "," node.
//   - Evaluator_Linestring's and Evaluator_Polygon's makers
//     (explicit_geometry.cc:146-183 and 251-288) for the variadic ones, which
//     walk the "," chain.
//   - Aggregator_Evaluator_Maker for gcat, which ql.go's aggregatorMaker
//     already is.
//
// The Single_Return_Type_Checker each of these hands to create_evaluator is
// not ported. See geometry.go's doc comment for the choice and its cost.

package evaluator

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterEvaluatorFunction("geom", elementFunctionMaker{name: geometryName})
	ql.RegisterEvaluatorFunction("length", elementFunctionMaker{name: lengthName})

	for name, def := range geometryEndomorphismDefs {
		ql.RegisterEvaluatorFunction(def.funcName, endomorphismMaker{name: name, funcName: def.funcName})
	}
	for name, def := range unarySetListDefs {
		ql.RegisterEvaluatorFunction(def.token, endomorphismMaker{name: name, funcName: def.token})
	}
	for name, def := range binarySetListDefs {
		ql.RegisterEvaluatorFunction(def.token, binaryFunctionMaker{name: name, funcName: def.token})
	}

	ql.RegisterEvaluatorFunction("pt", binaryFunctionMaker{name: pointName, funcName: "pt"})
	ql.RegisterEvaluatorFunction("lstr", variadicFunctionMaker{name: linestringName, funcName: "lstr"})
	ql.RegisterEvaluatorFunction("poly", variadicFunctionMaker{name: polygonName, funcName: "poly"})

	ql.RegisterEvaluatorFunction("gcat", aggregatorMaker{name: geomConcatName, funcName: "gcat"})
}

// binaryFunctionMaker is Binary_Set_List_Operator_Evaluator_Maker and
// Evaluator_Point::Evaluator_Maker, which are the same maker with different
// error texts: exactly two arguments, spelled as one "," node.
//
// The two wordings differ in a way worth keeping. The set-list family says
// "must be an evualator", the C++'s own misspelling, and reports the *second*
// argument's error at the token's column rather than its line — a detail this
// rewrite drops, since it records no columns. pt says "must be an evaluator",
// spelled correctly.
type binaryFunctionMaker struct{ name, funcName string }

func (m binaryFunctionMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasInputSet(gs.Errors, false) ||
		!node.AssertHasArguments(gs.Errors, true) {
		return nil
	}

	stmt := statement.Create(m.name, node.Get().Line, nil, gs)
	if stmt == nil {
		return nil
	}

	args := node.Rhs()
	if args.Get().Token != "," || args.Get().Lhs == 0 || args.Get().Rhs == 0 {
		if m.name == pointName {
			gs.Errors.AddStaticError("pt(...) needs two arguments")
		} else {
			gs.Errors.AddStaticError(m.funcName + "(...) needs two arguments")
		}
		return stmt
	}

	evaluator := "evualator"
	if m.name == pointName {
		evaluator = "evaluator"
	}
	if first := ql.CreateEvaluatorSubtree(args.Lhs(), ctx, gs); first != nil {
		stmt.AddStatement(first, "")
	} else {
		gs.Errors.AddStaticError("First argument of " + m.funcName + "(...) must be an " + evaluator)
	}
	if second := ql.CreateEvaluatorSubtree(args.Rhs(), ctx, gs); second != nil {
		stmt.AddStatement(second, "")
	} else {
		gs.Errors.AddStaticError("Second argument of " + m.funcName + "(...) must be an " + evaluator)
	}
	return stmt
}

// variadicFunctionMaker is Evaluator_Linestring's and Evaluator_Polygon's
// maker: any number of arguments, spelled as a left-leaning chain of ","
// nodes, which it walks and then puts back in source order.
type variadicFunctionMaker struct{ name, funcName string }

func (m variadicFunctionMaker) CreateEvaluator(node ql.NodePtr, ctx ql.EvalContext, gs *statement.GlobalSettings) statement.Statement {
	if !node.AssertIsFunction(gs.Errors) || !node.AssertHasInputSet(gs.Errors, false) ||
		!node.AssertHasArguments(gs.Errors, true) {
		return nil
	}

	stmt := statement.Create(m.name, node.Get().Line, nil, gs)
	if stmt == nil {
		return nil
	}

	var args []ql.NodePtr
	tree := node.Rhs()
	for tree.Get().Token == "," {
		args = append(args, tree.Rhs())
		tree = tree.Lhs()
	}
	args = append(args, tree)
	for i, j := 0, len(args)-1; i < j; i, j = i+1, j-1 {
		args[i], args[j] = args[j], args[i]
	}

	for _, arg := range args {
		child := ql.CreateEvaluatorSubtree(arg, ctx, gs)
		if child == nil {
			gs.Errors.AddStaticError("Every argument of " + m.funcName + "(...) must be an evaluator")
			continue
		}
		// These two makers are the one place the C++ checks a return type
		// itself, beside the Single_Return_Type_Checker it also passes, so
		// this check *is* portable — a GeometryEvaluator is exactly an
		// evaluator whose return_type() is Statement::geometry.
		if _, ok := child.(GeometryEvaluator); !ok {
			gs.Errors.AddStaticError("Every argument of " + m.funcName + "(...) must be a geometry evaluator")
			continue
		}
		stmt.AddStatement(child, "")
	}
	return stmt
}
