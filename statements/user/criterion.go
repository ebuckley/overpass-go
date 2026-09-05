// This file (criterion.go) wires user into Phase 10c's QL criterion-maker
// registry (ql.RegisterCriterion), ported from User_Statement::Criterion_Maker
// (user.h:49-63) and its create_criterion (user.cc:269-319). One maker serves
// all four QL keywords, which differ only in which attribute family the
// arguments land in and whether "criterion" becomes "touched".
package user

import (
	"strconv"

	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	maker := criterionMaker{}
	for _, keyword := range []string{"uid", "uid_touched", "user", "user_touched"} {
		ql.RegisterCriterion(keyword, maker)
	}
}

// criterionMaker is User_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (user.h:51).
func (criterionMaker) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports create_criterion (user.cc:269-319):
//
//	(user:"Alice")           -> name="Alice"
//	(user:"Alice","Bob")     -> name/name_1/name_2 (see the quirk below)
//	(uid:1234)               -> uid=1234
//	(user_touched:"Alice")   -> name="Alice", criterion="touched"
//
// Only the two "user*" keywords run their arguments through decode_json; the
// "uid*" ones take the raw token, since a uid is always a bare number.
//
// Quirk preserved: the C++'s emit loop never advances past the first user
// before starting to number them, so users[0] lands in BOTH the unnumbered
// attribute and the _1 one (name="Alice", name_1="Alice", name_2="Bob", ...).
// Harmless in either implementation -- the C++ collects user ids into a
// std::set and this port collects into a Go map (user.go's `match`), so the
// duplicate collapses -- but reproduced rather than tidied, since the
// attribute map is observable.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line

	var users []string
	for treeIt.Get().Token == "," && treeIt.Get().Rhs != 0 && treeIt.Get().Lhs != 0 {
		users = append(users, treeIt.Rhs().Get().Token)
		treeIt = treeIt.Lhs()
	}
	if treeIt.Get().Token == ":" && treeIt.Get().Rhs != 0 {
		users = append(users, treeIt.Rhs().Get().Token)
	}
	for i, j := 0, len(users)-1; i < j; i, j = i+1, j-1 {
		users[i], users[j] = users[j], users[i]
	}

	attrs := map[string]string{"into": into, "type": elementType}

	prefix := ""
	if treeIt.Get().Lhs != 0 {
		keyword := treeIt.Lhs().Get().Token
		if keyword == "uid_touched" || keyword == "user_touched" {
			attrs["criterion"] = "touched"
		}
		if keyword == "user" || keyword == "user_touched" {
			for i := range users {
				users[i] = ql.DecodeJSON(users[i])
			}
			prefix = "name"
		} else {
			prefix = "uid"
		}
	}

	if len(users) > 0 {
		attrs[prefix] = users[0]
	}
	for i, u := range users {
		attrs[prefix+"_"+strconv.Itoa(i+1)] = u
	}

	return statement.Create("user", lineNr, attrs, gs)
}
