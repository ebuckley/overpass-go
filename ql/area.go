// This file (area.go) is Phase 10f: the two area-subsystem statement forms,
// ported from parse_coord_query (map_ql_parser.cc:989-1014) and
// parse_map_to_area (1016-1028):
//
//	is_in;             the areas containing the elements of the input set
//	is_in(50.1,7.1);   ... containing that coordinate
//	map_to_area;       the area corresponding to the input set's elements
//
// The area subsystem's third QL surface, the `(area)` / `(pivot)` criterion
// clauses, needs no code here: both are ordinary criterion makers, registered
// by their own statement packages (statements/areaquery/criterion.go and
// statements/pivot/criterion.go) against Phase 10c's registry.
package ql

import (
	"github.com/ebuckley/overpass-go/statement"
)

// parseCoordQuery ports parse_coord_query (map_ql_parser.cc:989-1014). The
// coordinate pair is optional; without it, coord-query reads its input set
// instead.
func parseCoordQuery(lex *Lexer, gs *statement.GlobalSettings, from string) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "is_in"

	lat, lon := "", ""
	if tok, ok := lex.Peek(); ok && tok.Text == "(" {
		lex.Next()
		lat = readTextToken(lex, gs.Errors, "Number")
		// Recovery to either separator without consuming it, so that a
		// missing longitude ("is_in(50.1)") is not itself an error -- the
		// C++'s own two-target clear_until_after call.
		expectOneOf(lex, gs.Errors, []string{",", ")"}, false)
		if tok, ok := lex.Peek(); ok && tok.Text == "," {
			lex.Next()
			lon = readTextToken(lex, gs.Errors, "Number")
			expectOneOf(lex, gs.Errors, []string{")"}, false)
		}
		if _, ok := lex.Peek(); ok {
			lex.Next() // consume the ")"
		}
	}

	into := probeInto(lex, gs.Errors)
	expectAfter(lex, gs.Errors, ";")

	return statement.Create("coord-query", lineNr, map[string]string{
		"from": defaultSet(from),
		"into": into,
		"lat":  lat,
		"lon":  lon,
	}, gs)
}

// parseMapToArea ports parse_map_to_area (map_ql_parser.cc:1016-1028).
func parseMapToArea(lex *Lexer, gs *statement.GlobalSettings, from string) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "map_to_area"

	into := probeInto(lex, gs.Errors)
	expectAfter(lex, gs.Errors, ";")

	return statement.Create("map-to-area", lineNr, map[string]string{
		"from": defaultSet(from),
		"into": into,
	}, gs)
}

// defaultSet is create_coord_query_statement's/create_map_to_area_statement's
// `from == "" ? "_" : from`.
func defaultSet(from string) string {
	if from == "" {
		return "_"
	}
	return from
}
