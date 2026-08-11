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
	"overpass-go/statement"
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
	for {
		tok, ok := lex.Peek()
		if !ok || tok.Text != "[" {
			break
		}
		parseSetup(lex, gs, attrs)
	}

	root := statement.Create("osm-script", currentLine(lex), attrs, gs)
	if len(attrs) > 0 {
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
// Documented divergence: the C++ resolves `[out:<format>]` through
// Output_Handler_Parser::get_format_parser (map_ql_parser.cc:396-404) and
// then stores the handler's own dump_config() as an "output-config"
// attribute. This rewrite has one format, XML (package output), and no
// dump_config, so no output-config attribute is produced. The format name
// itself is validated here, in two steps: a name the C++ does not know
// either gets its exact "Unknown output format: X" text, and one the C++
// knows but this rewrite has not implemented is reported as the gap it is.
// Accepting the name silently would be worse than either, because the run
// would then write XML while the query asked for JSON.
// cppOutputFormats are the `[out:<format>]` names the C++ registers a
// format parser for (output_formats/output_*_factory.cc). Only "xml" has an
// implementation in this rewrite.
var cppOutputFormats = map[string]bool{
	"xml": true, "json": true, "csv": true, "custom": true, "popup": true,
}

func parseSetup(lex *Lexer, gs *statement.GlobalSettings, attrs map[string]string) {
	lex.Next() // consume "["

	key := readIdentifierToken(lex, gs.Errors, "Keyword")
	expectOneOf(lex, gs.Errors, []string{":", "]"}, true)
	value := readTextToken(lex, gs.Errors, "Value")

	switch key {
	case "out":
		expectAfter(lex, gs.Errors, "]")
		if !cppOutputFormats[value] {
			gs.Errors.AddStaticError("Unknown output format: " + value)
		} else if value != "xml" {
			gs.Errors.AddStaticError(`The output format "` + value +
				`" is not implemented in this rewrite; only "xml" is.`)
		}
		attrs["output"] = value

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
// The C++ maps each modifier onto Print_Statement's XML attribute spelling
// ("ids" -> mode="ids_only", "skel" -> mode="skeleton"); this rewrite's print
// takes the QL spellings themselves as its mode values (see statements/print),
// so the mapping is the identity for the six modes it has. "quirks" is passed
// through unchanged and rejected by print's own mode validation -- this
// rewrite has no quirks mode.
//
// "noids" maps onto print's ids="no" attribute, which clears the ID bit of
// the output mode.
//
// The geometry modifiers ("geom"/"bb"/"center") still have no attribute to
// map onto. They ask for geometry to be written out, and this rewrite has no
// geometry subsystem to write (statements/print's and output's package
// docs) -- unlike the serialization layer, which the output package closed.
// They are reported here, once each, rather than silently accepted.
func parseOutput(lex *Lexer, gs *statement.GlobalSettings, from string) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "out"

	mode, order, limit, ids := "body", "asc", "", "yes"
	south, west, north, east := "", "", "", ""

	for {
		tok, ok := lex.Peek()
		if !ok || tok.Text == ";" {
			break
		}

		switch tok.Text {
		case "ids", "tags", "skel", "body", "meta", "quirks", "count":
			mode = tok.Text
		case "qt":
			order = "qt"
		case "asc":
			order = "asc"
		case "noids":
			// ids="no" is a plain Print_Statement attribute (print.cc:127-129),
			// and clearing the ID bit needs nothing this rewrite lacks.
			ids = "no"
		case "geom", "bb", "center":
			gs.Errors.AddStaticError(`The output modifier "` + tok.Text +
				`" needs a geometry subsystem, which this rewrite does not have.`)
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
		"from":  defaultSet(from),
		"ids":   ids,
		"mode":  mode,
		"order": order,
		"limit": limit,
	}
	if south != "" || west != "" || north != "" || east != "" {
		attrs["s"], attrs["w"], attrs["n"], attrs["e"] = south, west, north, east
	}
	return statement.Create("print", lineNr, attrs, gs)
}
