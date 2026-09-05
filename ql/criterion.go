// This file (criterion.go) is part of Phase 10c: the criterion-maker
// registry, ported from Statement::Criterion_Maker (statement.h) and
// Statement::Factory::create_criterion (statement.cc:315-337). It's a
// separate registry from statement.Register's tag-name-keyed one (statement/
// factory.go) because it's keyed by QL keyword ("id", "around", "user", ...)
// rather than element/tag name, and because it must live in package ql, not
// package statement: concrete leaf-statement packages (statements/idquery
// and, in a later sub-phase, statements/around/bboxquery/user/newer/changed)
// import ql to register their own QL criterion parser here, the same
// self-registering-init() pattern statement.Register already establishes for
// a different registry -- and statement/statements-under-statements/ must
// never import ql (the reverse dependency direction), so this can't live
// there.
package ql

import (
	"fmt"

	"github.com/ebuckley/overpass-go/statement"
)

// CriterionMaker builds a criterion Statement from a parsed "(...)"
// argument-list subtree, e.g. "(id:1,2,3)" or "(around:100)". Ported from
// Statement::Criterion_Maker (statement.h:182-188).
type CriterionMaker interface {
	// CanStandalone reports whether a criterion built for elementType can
	// stand as the top-level statement on its own (e.g. id-query given
	// type=node/way/relation), rather than needing to be wrapped inside a
	// `query`. Ported from Criterion_Maker::can_standalone.
	CanStandalone(elementType string) bool

	// CreateCriterion builds the criterion statement from the parsed
	// argument-list subtree rooted at node (the full subtree handed to
	// createCriterion, not just its leftmost token -- each maker does its
	// own tree-walk from this root). Ported from
	// Criterion_Maker::create_criterion.
	CreateCriterion(node NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement
}

// criterionMakers is Statement::maker_by_ql_criterion(), keyed by QL
// keyword ("id", "around", "bbox", "user", ...).
var criterionMakers = map[string]CriterionMaker{}

// RegisterCriterion adds maker under keyword, called from each leaf
// statement package's init() (e.g. statements/idquery registers "id" in
// this phase; statements/around, statements/bboxquery, statements/user,
// statements/newer, statements/changed register their own in a later
// sub-phase). Registering the same keyword twice is a programmer error, so
// it panics at init time rather than recording a static error -- the same
// convention statement.Register already establishes.
func RegisterCriterion(keyword string, maker CriterionMaker) {
	if _, exists := criterionMakers[keyword]; exists {
		panic(fmt.Sprintf("ql: duplicate criterion registration for %q", keyword))
	}
	criterionMakers[keyword] = maker
}

// createCriterion dispatches a parsed criterion subtree (the argument list
// of a "(...)" clause -- e.g. the parsed "id:1,2,3" of "(id:1,2,3)", or a
// bare "1234567" of "(1234567)") to the registered CriterionMaker for its
// leading keyword. Ported from Statement::Factory::create_criterion
// (statement.cc:315-337).
//
// The numeric-override rule: if the criterion's leftmost token is itself
// numeric (i.e. no leading keyword like "id"/"around" was written at all),
// the keyword is inferred as "bbox" when treeIt itself (the whole subtree's
// root, not the leftmost token) is a comma-node -- the shape of a bare
// 4-number list like "(50.1,7.1,50.2,7.2)" -- or "id" otherwise -- a single
// bare number like "(1234567)", or a comma-chain that isn't itself rooted at
// a top-level comma (can't actually arise for a plain numeric list, since
// any 2+-element comma chain's root is always a comma node -- so in
// practice this second case is exactly the single-bare-number shape).
func createCriterion(treeIt NodePtr, elementType string, gs *statement.GlobalSettings, into string) (stmt statement.Statement, canStandalone bool) {
	criterion := FindLeftmostToken(treeIt)
	criterionText := criterion.Get().Token

	if criterionText != "" && (isDigitByte(criterionText[0]) ||
		(criterionText[0] == '-' && len(criterionText) > 1 && isDigitByte(criterionText[1]))) {
		if treeIt.Get().Token == "," {
			criterionText = "bbox"
		} else {
			criterionText = "id"
		}
	}

	maker, ok := criterionMakers[criterionText]
	if !ok {
		gs.Errors.AddStaticError("Unknown query clause")
		return nil, false
	}

	canStandalone = maker.CanStandalone(elementType)
	return maker.CreateCriterion(treeIt, elementType, into, gs), canStandalone
}

func isDigitByte(b byte) bool { return b >= '0' && b <= '9' }
