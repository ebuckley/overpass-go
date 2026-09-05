// This file (script.go) is Phase 10g: the top level of a QL script --
// the `[key:value]` settings header, the `out` statement, and the loop that
// turns a whole query text into one `osm-script` statement with every
// top-level statement attached. Ported from generic_parse_and_validate_map_ql
// (map_ql_parser.cc:1362-1404), parse_setup (388-463) and parse_output
// (725-809).
//
// ParseScript is the entry point an actual caller wants: ParseStatement (and
// everything else in this package) parses exactly one statement, which is
// only useful for tests and for the parser's own recursion.
package ql

import (
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/statement"
)

// ParseScript parses a complete QL query: an optional settings header, then
// any number of statements, all attached to one "osm-script" root. Ports
// generic_parse_and_validate_map_ql (map_ql_parser.cc:1362-1404).
//
// The caller checks gs.Errors.HasStaticError() once afterwards and executes
// the returned root only if there is none -- the contract every statement
// constructor in this rewrite already follows (§1.1).
func ParseScript(src string, gs *statement.GlobalSettings) statement.Statement {
	lex := New(src)

	attrs := map[string]string{}
	hasSetup := false
	for {
		tok, ok := lex.Peek()
		if !ok || tok.Text != "[" {
			break
		}
		hasSetup = true
		parseSetup(lex, gs, attrs)
	}

	root := statement.Create("osm-script", currentLine(lex), attrs, gs)
	if hasSetup {
		expectAfter(lex, gs.Errors, ";")
	}

	for {
		if _, ok := lex.Peek(); !ok {
			break
		}
		stmt, progressed := parseSubstatement(lex, gs, 0)
		if stmt != nil && root != nil {
			root.AddStatement(stmt, "")
		}
		if !progressed {
			break
		}
	}

	return root
}

// parseSetup ports parse_setup (map_ql_parser.cc:388-463) together with the
// key rewriting generic_parse_and_validate_map_ql does on its result
// (maxsize -> element-limit, out -> output, diff/adiff -> from plus date and,
// for adiff, augmented=deletions). It writes what it parsed into attrs.
//
// Output format lookup ports Output_Handler_Parser::get_format_parser
// (map_ql_parser.cc:396-404). XML and JSON factories consume no setup tokens,
// so parseSetup consumes the rest of this clause through its closing bracket.

func parseSetup(lex *Lexer, gs *statement.GlobalSettings, attrs map[string]string) {
	lex.Next() // consume "["

	key := readIdentifierToken(lex, gs.Errors, "Keyword")
	expectOneOf(lex, gs.Errors, []string{":", "]"}, true)
	value := ""
	// An empty out value is an unavailable format, not a missing grammar
	// token. The C++ format lookup reports its one format error and clears
	// this setup through its closing bracket (map_ql_parser.cc:396-416).
	if key != "out" {
		value = readTextToken(lex, gs.Errors, "Value")
	} else if tok, ok := lex.Peek(); !ok || tok.Text != "]" {
		value = readTextToken(lex, gs.Errors, "Value")
	}

	switch key {
	case "out":
		// Factories for XML and JSON ignore setup tokens. Do the same for an
		// unavailable name so a following token cannot cause a second error.
		for {
			tok, ok := lex.Peek()
			if !ok || tok.Text == "]" {
				break
			}
			lex.Next()
		}
		expectAfter(lex, gs.Errors, "]")
		format, ok := output.Lookup(value)
		if !ok {
			gs.Errors.AddParseError("Unknown output format: " + value)
			// Do not pass an unavailable name to osm-script: QL owns this parse
			// diagnostic. ParseScript tracks the settings header separately so
			// it still consumes the required semicolon.
		} else {
			gs.OutputFormat = format
			attrs["output"] = value
		}

	case "diff", "adiff":
		if key == "adiff" {
			attrs["augmented"] = "deletions"
		}
		expectOneOf(lex, gs.Errors, []string{",", "]"}, false)
		if tok, ok := lex.Peek(); ok && tok.Text == "," {
			lex.Next()
			attrs["date"] = readTextToken(lex, gs.Errors, "Value")
			expectAfter(lex, gs.Errors, "]")
		} else if _, ok := lex.Peek(); ok {
			lex.Next() // consume the "]"
		}
		attrs["from"] = value

	case "bbox":
		// Up to three further comma-separated numbers, joined back into one
		// "s,w,n,e" string.
		for i := 0; i < 3; i++ {
			expectOneOf(lex, gs.Errors, []string{",", "]"}, false)
			tok, ok := lex.Peek()
			if !ok || tok.Text != "," {
				break
			}
			lex.Next()
			value += "," + readTextToken(lex, gs.Errors, "Value")
		}
		expectAfter(lex, gs.Errors, "]")
		attrs["bbox"] = value

	case "maxsize", "timeout":
		// Everything up to the "]" is appended space-separated, which is how
		// a suffixed size ("100 Mi") survives tokenization.
		for {
			tok, ok := lex.Peek()
			if !ok || tok.Text == "]" {
				break
			}
			value += " " + tok.Text
			lex.Next()
		}
		expectAfter(lex, gs.Errors, "]")
		if key == "maxsize" {
			attrs["element-limit"] = value
		} else {
			attrs["timeout"] = value
		}

	default:
		expectAfter(lex, gs.Errors, "]")
		attrs[key] = value
	}
}

// parseOutput ports parse_output (map_ql_parser.cc:725-809): the `out`
// statement and its space-separated modifier words.
//
// Each modifier word maps onto Print_Statement's attribute spelling exactly as
// map_ql_parser.cc:742-755 maps it: "ids" -> mode="ids_only", "skel" ->
// mode="skeleton", "asc" -> order="id", "qt" -> order="quadtile", and the
// other four mode words onto themselves. "quirks" is passed through unchanged
// and rejected by print's own mode validation -- this rewrite has no quirks
// mode, and neither does the C++ statement.
//
// Until Phase 17 this rewrite skipped the translation and gave print the QL
// words themselves. Nothing could tell the difference while QL was the only
// front-end; the XML one can, because there the attribute value is written by
// hand.
//
// "noids" maps onto print's ids="no" attribute, which clears the ID bit of
// the output mode.
//
// The geometry modifiers map onto print's `geometry` attribute exactly as
// they do in the C++ (map_ql_parser.cc:761-766): "geom" -> "full",
// "bb" -> "bounds", "center" -> "center". They were reported as a missing
// subsystem until Phase 16a built one.
func parseOutput(lex *Lexer, gs *statement.GlobalSettings, from string) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "out"

	mode, order, limit, ids := "body", "id", "", "yes"
	geom := "skeleton"
	south, west, north, east := "", "", "", ""

	for {
		tok, ok := lex.Peek()
		if !ok || tok.Text == ";" {
			break
		}

		switch tok.Text {
		case "ids":
			mode = "ids_only"
		case "skel":
			mode = "skeleton"
		case "tags", "body", "meta", "quirks", "count":
			mode = tok.Text
		case "qt":
			order = "quadtile"
		case "asc":
			order = "id"
		case "noids":
			// ids="no" is a plain Print_Statement attribute (print.cc:127-129),
			// and clearing the ID bit needs nothing this rewrite lacks.
			ids = "no"
		case "geom":
			geom = "full"
		case "bb":
			geom = "bounds"
		case "center":
			geom = "center"
		case "(":
			lex.Next()
			south = readTextToken(lex, gs.Errors, "Number")
			expectAfter(lex, gs.Errors, ",")
			west = readTextToken(lex, gs.Errors, "Number")
			expectAfter(lex, gs.Errors, ",")
			north = readTextToken(lex, gs.Errors, "Number")
			expectAfter(lex, gs.Errors, ",")
			east = readTextToken(lex, gs.Errors, "Number")
			expectOneOf(lex, gs.Errors, []string{")"}, false)
		default:
			if isDigitByte(tok.Text[0]) {
				limit = tok.Text
			} else {
				gs.Errors.AddStaticError(`Invalid parameter for print: "` + tok.Text + `"`)
			}
		}

		if _, ok := lex.Peek(); !ok {
			break
		}
		lex.Next()
	}

	expectAfter(lex, gs.Errors, ";")

	attrs := map[string]string{
		"from":     defaultSet(from),
		"ids":      ids,
		"mode":     mode,
		"geometry": geom,
		"order":    order,
		"limit":    limit,
	}
	if south != "" || west != "" || north != "" || east != "" {
		attrs["s"], attrs["w"], attrs["n"], attrs["e"] = south, west, north, east
	}
	return statement.Create("print", lineNr, attrs, gs)
}
