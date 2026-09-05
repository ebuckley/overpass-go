// This file (criterion.go) wires recurse into Phase 10c's QL criterion-maker
// registry (ql.RegisterCriterion), ported from
// Recurse_Statement::Criterion_Maker_1 (recurse.h:47-64, recurse.cc:61-209)
// and Criterion_Maker_2 (recurse.h:66-80, recurse.cc:212-...). Maker 1 covers
// the seven named forms (`w`/`way_link`/`way_cnt`/`r`/`bn`/`bw`/`br`), which
// map a QL keyword plus the enclosing query's element type onto one of
// recurse's 15 non-transitive `type` values; maker 2 covers the four
// recursion operators written inside a criterion clause (`node(>)`), the same
// four the parser also accepts as a bare statement (ql's parseFullRecurse).
package recurse

import (
	"strings"

	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	maker1 := criterionMaker1{}
	for _, keyword := range []string{"w", "way_link", "way_cnt", "r", "bn", "bw", "br"} {
		ql.RegisterCriterion(keyword, maker1)
	}

	maker2 := criterionMaker2{}
	for _, keyword := range []string{"<", "<<", ">", ">>"} {
		ql.RegisterCriterion(keyword, maker2)
	}
}

// criterionMaker1 is Recurse_Statement::Criterion_Maker_1.
type criterionMaker1 struct{}

// CanStandalone ports Criterion_Maker_1::can_standalone (recurse.h:49): every
// element type except "nwr".
func (criterionMaker1) CanStandalone(elementType string) bool { return elementType != "nwr" }

// CreateCriterion ports Criterion_Maker_1::create_criterion (recurse.cc:
// 61-209). Shapes:
//
//	node(w)              -> type="way-node"
//	node(w:2,3)          -> the same, restricted to member positions
//	node(w.foo)          -> the same, reading set foo instead of "_"
//	rel(r:"role")        -> type="relation-relation", role-restricted
//	node(way_cnt:2-5)    -> type="way-count" with lower/upper bounds
//
// The keyword alone doesn't determine the recurse type -- the enclosing
// query's element type does too (`r` alone spans seven of them), and a
// keyword/element-type pair with no meaning is a static error with the C++'s
// exact message text. An unrecognized keyword yields no statement at all,
// silently, matching the C++'s bare `return 0`.
func (criterionMaker1) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line

	from := "_"
	var roles []string
	var lower, upper string
	roleFound := false

	// Collected right-to-left down the comma spine and deliberately NOT
	// reversed afterwards (unlike id-query's/user's own makers) -- see the
	// "pos" assignment below, which inherits the resulting reversed order.
	for treeIt.Get().Token == "," && treeIt.Get().Rhs != 0 && treeIt.Get().Lhs != 0 {
		roles = append(roles, treeIt.Rhs().Get().Token)
		treeIt = treeIt.Lhs()
	}

	if treeIt.Get().Token == ":" && treeIt.Get().Rhs != 0 {
		roleFound = true
		rhs := treeIt.Rhs()
		switch {
		case rhs.Get().Token == "-":
			// "way_cnt:2-5" parses as a binary minus whose operands are the
			// bounds; either side may be absent ("2-" / "-5").
			if rhs.Get().Lhs != 0 {
				lower = rhs.Lhs().Get().Token
			}
			if rhs.Get().Rhs != 0 {
				upper = rhs.Rhs().Get().Token
			}
		case rhs.Get().Lhs == 0 && rhs.Get().Rhs == 0:
			roles = append(roles, ql.DecodeJSON(rhs.Get().Token))
		default:
			gs.Errors.AddStaticError("Simple role token expected, structured syntax tree found.")
		}
		treeIt = treeIt.Lhs()
	}

	if treeIt.Get().Token == "." && treeIt.Get().Rhs != 0 {
		from = treeIt.Rhs().Get().Token
		treeIt = treeIt.Lhs()
	}

	keyword := treeIt.Get().Token
	attrs := map[string]string{"from": from, "into": into}

	switch keyword {
	case "r":
		switch elementType {
		case "node", "way", "relation", "nwr", "nw", "wr", "nr":
			attrs["type"] = "relation-" + elementType
		default:
			gs.Errors.AddStaticError("A recursion of type 'r' produces nodes, ways, or relations.")
		}
	case "w":
		if elementType == "node" {
			attrs["type"] = "way-node"
		} else {
			gs.Errors.AddStaticError("A recursion of type 'w' produces nodes.")
		}
	case "way_link":
		if elementType == "node" {
			attrs["type"] = "way-link"
		} else {
			gs.Errors.AddStaticError("A recursion of type 'way_link' produces nodes.")
		}
	case "way_cnt":
		if elementType == "node" {
			attrs["type"] = "way-count"
		} else {
			gs.Errors.AddStaticError("A recursion of type 'way_cnt' produces nodes.")
		}
	case "br":
		if elementType == "relation" {
			attrs["type"] = "relation-backwards"
		} else {
			gs.Errors.AddStaticError("A recursion of type 'br' produces relations.")
		}
	case "bw":
		if elementType == "relation" {
			attrs["type"] = "way-relation"
		} else {
			gs.Errors.AddStaticError("A recursion of type 'bw' produces relations.")
		}
	case "bn":
		switch elementType {
		case "way":
			attrs["type"] = "node-way"
		case "relation":
			attrs["type"] = "node-relation"
		case "wr":
			attrs["type"] = "node-wr"
		default:
			gs.Errors.AddStaticError("A recursion of type 'bn' produces ways or relations.")
		}
	default:
		return nil
	}

	if roleFound {
		switch {
		case keyword == "r" || elementType == "relation":
			// roles can legitimately be empty here (`rel(r:2-5)` takes the
			// numeric-range branch above, which pushes no role), a case the
			// C++ reads straight off the back of an empty vector -- undefined
			// behavior rather than intended semantics. Treated as an empty
			// role here, which recurse's constructor then rejects with its own
			// role/role-restricted validation.
			attrs["role"] = lastOr(roles, "")
			attrs["role-restricted"] = "yes"
		case keyword == "w" || elementType == "way":
			// Reversed relative to the written order, because roles was never
			// un-reversed above -- "(w:2,3)" yields pos="3,2". Order carries
			// no meaning downstream (recurse treats pos as a set), so this is
			// preserved as-is rather than tidied.
			attrs["pos"] = strings.Join(roles, ",")
		case keyword == "way_cnt" || keyword == "way_link":
			// The C++ re-tests role_found here, inside a branch only reachable
			// when it's already true, so its "must have a parameter" error is
			// unreachable and has no counterpart here.
			if len(roles) == 0 {
				attrs["lower"] = lower
				attrs["upper"] = upper
			} else {
				attrs["lower"] = lastOr(roles, "")
				attrs["upper"] = lastOr(roles, "")
			}
		default:
			gs.Errors.AddStaticError("A recursion of type '" + keyword + "' cannot have restrictions.")
		}
	}

	return statement.Create("recurse", lineNr, attrs, gs)
}

// lastOr returns the last element of ss, or fallback if ss is empty (the
// bounds-checked stand-in for the C++'s unguarded roles.back()).
func lastOr(ss []string, fallback string) string {
	if len(ss) == 0 {
		return fallback
	}
	return ss[len(ss)-1]
}

// criterionMaker2 is Recurse_Statement::Criterion_Maker_2.
type criterionMaker2 struct{}

// CanStandalone ports Criterion_Maker_2::can_standalone (recurse.h:68).
func (criterionMaker2) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports Criterion_Maker_2::create_criterion (recurse.cc:
// 212-...): the operator forms written inside a criterion clause (`node(>)`).
// Same operator-to-type mapping as ql's parseFullRecurse, which handles the
// bare-statement spelling of the same four operators.
//
// The leading input-set branch below is ported but unreachable through this
// grammar, in the C++ as much as here: a criterion clause opening with an
// operator has no left operand, so the expression parser treats it as unary
// and `(>.foo)` builds ">" with the ".foo" as its *right* child -- never the
// "." root this branch tests for -- while `(.foo>)` dispatches on a leftmost
// "." that is registered under no keyword at all ("Unknown query clause").
// A non-default input set is written with the statement form (".foo >;").
// Kept rather than dropped, since dead-branch removal is exactly the kind of
// silent divergence this port avoids.
func (criterionMaker2) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line

	from := "_"
	if treeIt.Get().Token == "." && treeIt.Get().Rhs != 0 {
		from = treeIt.Rhs().Get().Token
		treeIt = treeIt.Lhs()
	}

	var typ string
	switch treeIt.Get().Token {
	case ">":
		typ = "down"
	case ">>":
		typ = "down-rel"
	case "<":
		typ = "up"
	case "<<":
		typ = "up-rel"
	default:
		return nil
	}

	return statement.Create("recurse", lineNr, map[string]string{
		"from": from,
		"into": into,
		"type": typ,
	}, gs)
}
