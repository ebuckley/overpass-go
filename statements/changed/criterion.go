// This file (criterion.go) wires changed into Phase 10c's QL criterion-maker
// registry (ql.RegisterCriterion), ported from
// Changed_Statement::Criterion_Maker (changed.h:45-53) and its
// create_criterion (changed.cc:37-80).
package changed

import (
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("changed", criterionMaker{})
}

// criterionMaker is Changed_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (changed.h:47).
func (criterionMaker) CanStandalone(elementType string) bool { return false }

// CreateCriterion ports create_criterion (changed.cc:37-80), which accepts
// three shapes:
//
//	(changed:"<ts>")          -> since == until == that timestamp
//	(changed:"<ts>","<ts2>")  -> since, until
//	(changed)                 -> since == until == "auto"
//
// The bare form's "auto" is passed through verbatim, exactly as the C++ does.
// This package deliberately doesn't implement "auto" (see the package doc
// comment: it resolves against diff-mode/attic timestamps that don't exist in
// this rewrite), so `node(changed);` surfaces changed's own
// invalid-timestamp static error rather than being silently accepted. That's
// the intended report of the already-documented gap, not a parser bug --
// making the maker itself special-case "auto" would just move the same
// limitation to a different message.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	lineNr := node.Get().Line

	var since, until string
	switch {
	case node.Get().Token == ":" && node.Get().Rhs != 0:
		since = ql.DecodeJSON(node.Rhs().Get().Token)
		until = since

	case node.Get().Token == "," && node.Get().Lhs != 0 && node.Lhs().Get().Token == ":" &&
		node.Lhs().Get().Rhs != 0 && node.Get().Rhs != 0:
		since = ql.DecodeJSON(node.Lhs().Rhs().Get().Token)
		until = ql.DecodeJSON(node.Rhs().Get().Token)

	case node.Get().Token == "changed":
		since = "auto"
		until = "auto"

	case node.Get().Token == ":":
		gs.Errors.AddStaticError(`Date required after "changed" with colon`)
		return nil

	default:
		gs.Errors.AddStaticError(`Unexpected token "` + node.Get().Token + `" after "changed"`)
		return nil
	}

	return statement.Create("changed", lineNr, map[string]string{
		"since": since,
		"until": until,
	}, gs)
}
