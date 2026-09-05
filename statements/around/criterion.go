// This file (criterion.go) wires around into Phase 10c's QL criterion-maker
// registry (ql.RegisterCriterion), ported from
// Around_Statement::Criterion_Maker (around.h:71-79) and its create_criterion
// (around.cc:392-448).
package around

import (
	"strings"

	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	ql.RegisterCriterion("around", criterionMaker{})
}

// criterionMaker is Around_Statement::Criterion_Maker.
type criterionMaker struct{}

// CanStandalone ports Criterion_Maker::can_standalone (around.h:73): around
// only stands on its own for type=node.
func (criterionMaker) CanStandalone(elementType string) bool { return elementType == "node" }

// CreateCriterion ports create_criterion (around.cc:392-448). The argument
// list is walked right-to-left down the comma spine, which is why coordinates
// come off it in (lon, lat) order and are reversed before being joined into
// the "polyline" attribute:
//
//	(around:100)                 -> radius only, centred on the "from" set
//	(around.foo:100)             -> same, reading set foo instead of "_"
//	(around:100,50.1,7.1)        -> single lat/lon centre
//	(around:100,50.1,7.1,50.2,7.2) -> polyline of two or more centres
//
// Anything with an even number of arguments (a dangling coordinate) or with
// no leading ":" radius is a static error, with the C++'s exact message text.
func (criterionMaker) CreateCriterion(node ql.NodePtr, elementType, into string, gs *statement.GlobalSettings) statement.Statement {
	treeIt := node
	lineNr := treeIt.Get().Line

	type coord struct{ lat, lon string }
	var coords []coord

	for treeIt.Get().Token == "," && treeIt.Get().Rhs != 0 && treeIt.Get().Lhs != 0 {
		lon := treeIt.Rhs().Get().Token
		treeIt = treeIt.Lhs()

		if treeIt.Get().Token != "," || treeIt.Get().Rhs == 0 || treeIt.Get().Lhs == 0 {
			gs.Errors.AddStaticError("around requires an odd number of arguments")
			return nil
		}

		coords = append(coords, coord{lat: treeIt.Rhs().Get().Token, lon: lon})
		treeIt = treeIt.Lhs()
	}

	if treeIt.Get().Token != ":" || treeIt.Get().Rhs == 0 {
		gs.Errors.AddStaticError("around requires the radius as first argument")
		return nil
	}

	radius := ql.DecodeJSON(treeIt.Rhs().Get().Token)

	treeIt = treeIt.Lhs()
	from := "_"
	if treeIt.Get().Token == "." && treeIt.Get().Rhs != 0 {
		from = treeIt.Rhs().Get().Token
	}

	attrs := map[string]string{"from": from, "into": into, "radius": radius}
	if len(coords) == 1 {
		attrs["lat"] = coords[0].lat
		attrs["lon"] = coords[0].lon
	} else if len(coords) > 1 {
		parts := make([]string, 0, 2*len(coords))
		for i := len(coords) - 1; i >= 0; i-- {
			parts = append(parts, coords[i].lat, coords[i].lon)
		}
		attrs["polyline"] = strings.Join(parts, ",")
	}

	return statement.Create("around", lineNr, attrs, gs)
}
