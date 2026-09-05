// This file (parser.go) is Phase 10c: the core QL-text-to-Statement-tree
// grammar, ported from map_ql_parser.cc's parse_statement/parse_query/
// parse_full_recurse/probe_into/probe_from (and a minimal, deliberately
// partial port of get_text_token/clear_until_after -- see readTextToken's
// and expectAfter's doc comments for what's simplified and why).
//
// Scope: this file covers the "plain filtered query" shape
// (type[filters](criteria).from->.into;) and the bare recurse-operator forms
// (</<</>/>>). parseStatementAt is parse_statement's full dispatch, so it
// also routes the statement forms the rest of the package implements:
// blocks.go (union/difference/foreach/complete/if/retro), synthesis.go
// (make/convert), area.go (is_in/map_to_area) and script.go (out, plus
// ParseScript's settings header and statement loop).
//
// The keywords no phase implements -- "for" and "timeline", neither of which
// is planned (see blocks.go) -- are not special-cased at all, so they fall
// through to type-keyword validation and record `Unknown type "for"`, exactly
// as the real parser does with a keyword it doesn't recognize
// (parse_statement has no dedicated syntax-error catch-all).
package ql

import (
	"slices"
	"strings"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/statement"
)

// ParseStatement parses exactly ONE statement: QL text (positioned at lex's
// current token) to one statement.Statement, with its full substatement tree
// already attached via AddStatement, or nil if lex is already exhausted.
// Ported from parse_statement (map_ql_parser.cc:1276-1358).
//
// Callers with a whole query text want ParseScript (script.go) instead, which
// parses the settings header and every statement in the text into one
// osm-script root. This entry point exists for the parser's own recursion and
// for tests that exercise a single statement.
//
// Of parse_statement's dispatch, only the "local" and "compare" branches are
// missing outright, along with "for"/"timeline": none of the four has a
// statement in this rewrite to build (see blocks.go and PLAN.md's "not
// ported" list).
func ParseStatement(lex *Lexer, gs *statement.GlobalSettings) statement.Statement {
	return parseStatementAt(lex, gs, 0)
}

// parseStatementAt is ParseStatement's recursive form: depth counts the
// statement nesting level, purely so parse_statement's own 1024-level limit
// can be reproduced. Every control-flow parser in blocks.go passes it down
// exactly as the C++ does (which is not uniformly depth+1 -- see
// collectSubstatements' callers).
func parseStatementAt(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	if _, ok := lex.Peek(); !ok {
		return nil
	}

	if depth >= 1024 {
		gs.Errors.AddStaticError("Nesting of statements is limited to 1023 levels")
		return nil
	}

	// The control-flow branches parse_statement dispatches on before anything
	// else. "timeline" is not implemented (it needs per-element version
	// history); like every other unimplemented keyword it simply falls through
	// to type-keyword validation below and records `Unknown type "timeline"`.
	if tok, ok := lex.Peek(); ok {
		switch tok.Text {
		case "(":
			return parseUnion(lex, gs, depth)
		case "foreach":
			return parseForeach(lex, gs, depth)
		case "for":
			return parseFor(lex, gs, depth)
		case "complete":
			return parseComplete(lex, gs, depth)
		case "if":
			return parseIf(lex, gs, depth)
		case "retro":
			return parseRetro(lex, gs, depth)
		}
	}

	// First (of two) ".from" prefix checks, unconditional -- matches
	// parse_statement's own leading `if (*token == ".") { ... }` block,
	// which runs before the out/convert/make/recurse/is_in/map_to_area/
	// local/compare keyword dispatch below (so a from set this way is
	// already visible to that dispatch, e.g. ".foo>;" recurses from "foo").
	from := ""
	if tok, ok := lex.Peek(); ok && tok.Text == "." {
		lex.Next()
		if t, ok := lex.Next(); ok {
			from = t.Text
		}
	}

	// Of the out/convert/make/<recurse-ops>/is_in/map_to_area/local/compare
	// branches parse_statement dispatches on here, only the recurse
	// operators are implemented this phase (see statements/recurse, Phase
	// 9). The rest fall through to type-keyword validation below, exactly
	// as the real parser does for a keyword it doesn't special-case.
	if tok, ok := lex.Peek(); ok && tok.Text == "out" {
		return parseOutput(lex, gs, from)
	}
	if tok, ok := lex.Peek(); ok && (tok.Text == "make" || tok.Text == "convert") {
		return parseMake(lex, gs, from, tok.Text)
	}
	if tok, ok := lex.Peek(); ok && isRecurseOp(tok.Text) {
		return parseFullRecurse(lex, gs, from)
	}
	if tok, ok := lex.Peek(); ok && tok.Text == "is_in" {
		return parseCoordQuery(lex, gs, from)
	}
	if tok, ok := lex.Peek(); ok && tok.Text == "map_to_area" {
		return parseMapToArea(lex, gs, from)
	}

	// Type-keyword parsing: only attempted if the current token isn't "out"
	// (not implemented this phase, but excluded from becoming "type" all
	// the same, matching the C++'s own condition) and from is still empty
	// (word order ".from type[...]" already resolved it above).
	typ := ""
	if cur, ok := lex.Peek(); ok && cur.Text != "out" && from == "" {
		typ = cur.Text
		if typ == "rel" {
			typ = "relation"
		} else {
			switch typ {
			case "node", "way", "relation", "nwr", "nw", "wr", "nr", "derived", "area":
			default:
				gs.Errors.AddStaticError(`Unknown type "` + typ + `"`)
			}
		}
		lex.Next()
	}

	// Second, independent ".from" check -- the "type.from[...]" word order,
	// distinct from the first check above (which handles ".from type[...]").
	if cur, ok := lex.Peek(); ok && cur.Text == "." {
		lex.Next()
		if t, ok := lex.Next(); ok {
			from = t.Text
		}
	}

	return parseQuery(lex, gs, typ, from)
}

func isRecurseOp(tok string) bool {
	return tok == "<" || tok == "<<" || tok == ">" || tok == ">>"
}

// parseFullRecurse ports parse_full_recurse (map_ql_parser.cc:967-985): the
// current token is one of "<"/"<<"/">"/">>", mapped to recurse's "type"
// attribute per statements/recurse's accepted values (Phase 9).
func parseFullRecurse(lex *Lexer, gs *statement.GlobalSettings, from string) statement.Statement {
	opTok, _ := lex.Next()
	lineNr := opTok.Line

	into := probeInto(lex, gs.Errors)
	expectAfter(lex, gs.Errors, ";")

	var typ string
	switch opTok.Text {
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

	fromAttr := from
	if fromAttr == "" {
		fromAttr = "_"
	}
	return statement.Create("recurse", lineNr, map[string]string{
		"from": fromAttr,
		"into": into,
		"type": typ,
	}, gs)
}

// clause is one entry collected by parseQuery's bracket/paren/dot loop:
// either a has-kv-family bracket filter or a bare ".name" item reference.
// The C++'s Statement_Text distinguishes 5 has-kv shapes ("has-kv",
// "has-kv_regex", "has-kv_keyregex", "has-kv_icase", "has-kv_keyregex_icase")
// plus "item"; collapsed to one Go type here (kind "has-kv" covers all 5)
// since every has-kv shape ultimately builds the same "has-kv" Statement via
// buildClauseStatement.
type clause struct {
	lineNr int
	kind   string // "has-kv" or "item"

	// has-kv fields (see buildClauseStatement for how these map onto
	// has-kv's k/regk/v/regv/modv/case attributes).
	k, regk, v, regv, modv, caseVal string

	// item field: the referenced set name.
	from string
}

// parseQuery ports parse_query (map_ql_parser.cc:1032-1272): the
// bracket/paren/dot filter-chain grammar following a resolved type/from,
// producing has-kv/item/criterion substatements wrapped in (or collapsed
// out of) a `query` statement per the 5 shape branches below.
func parseQuery(lex *Lexer, gs *statement.GlobalSettings, typ, from string) statement.Statement {
	lineNr := 0
	if tok, ok := lex.Peek(); ok {
		lineNr = tok.Line
	}

	var clauses []clause
	var subtrees []*Tree

loop:
	for {
		tok, ok := lex.Peek()
		if !ok {
			break
		}
		switch tok.Text {
		case "[":
			if cl, keep := parseBracketClause(lex, gs.Errors); keep {
				clauses = append(clauses, cl)
			}

		case "(":
			lex.Next() // consume "("
			if _, ok := lex.Peek(); !ok {
				gs.Errors.AddStaticError("':' or '.' expected.")
				break loop
			}
			tree := NewTree(lex, gs.Errors, true)
			expectAfter(lex, gs.Errors, ")")
			subtrees = append(subtrees, tree)

		case ".":
			itemFrom := probeFrom(lex, gs.Errors)
			clauses = append(clauses, clause{lineNr: tok.Line, kind: "item", from: itemFrom})

		default:
			break loop
		}
	}

	into := probeInto(lex, gs.Errors)

	var stmt statement.Statement

	switch {
	case len(clauses) == 0 && len(subtrees) == 0:
		if from == "" {
			// A global bbox is itself enough to make this query non-empty
			// (map_ql_parser.cc:1176-1186). The query constructor injects it.
			if gs.GlobalBBox != nil && gs.GlobalBBox.Valid() {
				stmt = statement.Create("query", lineNr, map[string]string{"type": typ, "into": into}, gs)
			} else {
				gs.Errors.AddStaticError("An empty query is not allowed")
			}
		} else if typ == "" {
			stmt = statement.Create("item", lineNr, map[string]string{"from": from, "into": into}, gs)
		} else {
			stmt = statement.Create("query", lineNr, map[string]string{"type": typ, "into": into}, gs)
			if stmt != nil {
				if sub := statement.Create("item", lineNr, map[string]string{"from": from, "into": "_"}, gs); sub != nil {
					stmt.AddStatement(sub, "")
				}
			}
		}

	case len(clauses) == 1 && from == "" && len(subtrees) == 0:
		cl := clauses[0]
		if cl.kind == "has-kv" {
			stmt = statement.Create("query", lineNr, map[string]string{"type": typ, "into": into}, gs)
			if stmt != nil {
				if sub := buildClauseStatement(gs, cl); sub != nil {
					stmt.AddStatement(sub, "")
				}
			}
		} else {
			// create_query_substatement's item branch hard-codes into="_"
			// regardless of the into it's handed -- see buildClauseStatement.
			stmt = buildClauseStatement(gs, cl)
		}

	case len(clauses) == 0 && from == "" && len(subtrees) == 1:
		filter, canStandalone := createCriterion(subtrees[0].Root().Rhs(), typ, gs, into)
		if filter != nil {
			if canStandalone {
				stmt = filter
			} else {
				stmt = statement.Create("query", lineNr, map[string]string{"type": typ, "into": into}, gs)
				if stmt != nil {
					stmt.AddStatement(filter, "")
				}
			}
		}

	default:
		stmt = statement.Create("query", lineNr, map[string]string{"type": typ, "into": into}, gs)
		if stmt == nil {
			expectAfter(lex, gs.Errors, ";")
			return nil
		}
		if from != "" {
			if sub := statement.Create("item", lineNr, map[string]string{"from": from, "into": "_"}, gs); sub != nil {
				stmt.AddStatement(sub, "")
			}
		}
		for _, cl := range clauses {
			if sub := buildClauseStatement(gs, cl); sub != nil {
				stmt.AddStatement(sub, "")
			}
		}
		for _, t := range subtrees {
			filter, _ := createCriterion(t.Root().Rhs(), typ, gs, "_")
			if filter != nil {
				stmt.AddStatement(filter, "")
			}
		}
	}

	expectAfter(lex, gs.Errors, ";")
	return stmt
}

// buildClauseStatement builds the Statement for one collected clause: an
// "item" statement for a ".name" reference (into always "_", matching
// create_query_substatement's item branch, which ignores the into it's
// handed), or a "has-kv" statement for a bracket filter (see statements/
// query's HasKv for the k/regk/v/regv/modv/case attribute contract).
func buildClauseStatement(gs *statement.GlobalSettings, cl clause) statement.Statement {
	if cl.kind == "item" {
		return statement.Create("item", cl.lineNr, map[string]string{"from": cl.from, "into": "_"}, gs)
	}

	attrs := map[string]string{"modv": cl.modv}
	if cl.regk != "" {
		attrs["regk"] = cl.regk
	} else {
		attrs["k"] = cl.k
	}
	if cl.regv != "" {
		attrs["regv"] = cl.regv
		if cl.caseVal != "" {
			attrs["case"] = cl.caseVal
		}
	} else {
		attrs["v"] = cl.v
	}
	return statement.Create("has-kv", cl.lineNr, attrs, gs)
}

// parseBracketClause parses one "[...]" bracket filter, ported from
// parse_query's "[" branch (map_ql_parser.cc:1038-1141). The full grammar:
// "[!key]" (shortcut for "[key!~\".*\"]"), "[key]" (bare presence), "[key=v]"/
// "[key!=v]", "[key~re]"/"[key!~re]" (optionally ",i" for case-insensitive),
// and "[~kre~vre]"/"[~kre!~vre]" (optionally ",i"). keep is false when the
// clause should be dropped entirely -- the "[key=]" (and "[key!=]")
// empty-value quirk, where the C++ silently records no clause at all rather
// than a clause matching an empty string.
func parseBracketClause(lex *Lexer, errs *diagnostics.ErrorOutput) (cl clause, keep bool) {
	openTok, _ := lex.Next() // consume "["
	lineNr := openTok.Line

	keyRegex := false
	if tok, ok := lex.Peek(); ok && tok.Text == "~" {
		keyRegex = true
		lex.Next()
	}

	if tok, ok := lex.Peek(); ok && tok.Text == "!" {
		// "[!key]" shortcut.
		lex.Next()
		key := readTextToken(lex, errs, "Key")
		expectAfter(lex, errs, "]")
		return clause{lineNr: lineNr, kind: "has-kv", k: key, regv: ".*", modv: "not"}, true
	}

	key := readTextToken(lex, errs, "Key")

	straight := true
	if tok, ok := lex.Peek(); ok && tok.Text == "!" {
		straight = false
		lex.Next()
	}

	tok, _ := lex.Peek()
	switch {
	case tok.Text == "]":
		lex.Next()
		if keyRegex {
			errs.AddStaticError("A regular expression for a key can only be combined with a regular expression as value criterion")
		}
		return clause{lineNr: lineNr, kind: "has-kv", k: key, modv: modvOf(straight)}, true

	case tok.Text == "=" || tok.Text == "!=":
		straight = tok.Text == "="
		lex.Next()
		if keyRegex {
			errs.AddStaticError("A regular expression for a key can only be combined with a regular expression as value criterion")
		}
		if t2, ok := lex.Peek(); ok && t2.Text == "]" {
			lex.Next()
			return clause{}, false
		}
		value := readTextToken(lex, errs, "Value")
		expectAfter(lex, errs, "]")
		if value == "" {
			return clause{}, false
		}
		return clause{lineNr: lineNr, kind: "has-kv", k: key, v: value, modv: modvOf(straight)}, true

	default: // "~"
		lex.Next() // consume "~"
		value := readTextToken(lex, errs, "Value")
		caseIgnore := false
		if t2, ok := lex.Peek(); ok && t2.Text == "," {
			lex.Next()
			expectAfter(lex, errs, "i")
			caseIgnore = true
		}
		expectAfter(lex, errs, "]")

		out := clause{lineNr: lineNr, kind: "has-kv", regv: value, modv: modvOf(straight)}
		if keyRegex {
			out.regk = key
		} else {
			out.k = key
		}
		if caseIgnore {
			out.caseVal = "ignore"
		}
		return out, true
	}
}

func modvOf(straight bool) string {
	if straight {
		return ""
	}
	return "not"
}

// probeInto is probe_into (map_ql_parser.cc:46-57): consumes a leading
// "->" then a "." then the following token as the target set name. Returns
// "_" (has-kv/item/query's own default) if the current token isn't "->".
func probeInto(lex *Lexer, errs *diagnostics.ErrorOutput) string {
	if tok, ok := lex.Peek(); !ok || tok.Text != "->" {
		return "_"
	}
	lex.Next()
	expectAfter(lex, errs, ".")
	return readIdentifierToken(lex, errs, "Variable")
}

// probeFrom is probe_from (map_ql_parser.cc:59-69): consumes a leading "."
// then the following token as the referenced set name. Returns "_" if the
// current token isn't ".".
func probeFrom(lex *Lexer, errs *diagnostics.ErrorOutput) string {
	if tok, ok := lex.Peek(); !ok || tok.Text != "." {
		return "_"
	}
	lex.Next()
	return readIdentifierToken(lex, errs, "Variable")
}

// readIdentifierToken ports get_identifier_token (tokenizer_utils.cc:72-93):
// the current token is returned and consumed if it starts with a letter or
// an underscore; otherwise "kind expected - 'X' found." is recorded and
// nothing is consumed, leaving the offending token for the caller's own
// recovery. kind is the caller's name for what it wanted ("Variable" for a
// set name, "Element class name" for make/convert's type).
func readIdentifierToken(lex *Lexer, errs *diagnostics.ErrorOutput, kind string) string {
	tok, ok := lex.Peek()
	if !ok || tok.Text == "" || !isIdentByte(tok.Text[0]) {
		text := ""
		if ok {
			text = tok.Text
		}
		errs.AddStaticError(kind + " expected - '" + text + "' found.")
		return ""
	}
	lex.Next()
	return tok.Text
}

// expectAfter is clear_until_after's single-target, always-consume form
// (tokenizer_utils.cc:109-121): see expectOneOf, which it delegates to.
func expectAfter(lex *Lexer, errs *diagnostics.ErrorOutput, target string) {
	expectOneOf(lex, errs, []string{target}, true)
}

// expectOneOf ports clear_until_after (tokenizer_utils.cc:109-175): if the
// current token is none of targets, records "'a' expected - 'found' found."
// (or "'a' or 'b' expected - ..." for two targets) and skips tokens until one
// of them is seen or input is exhausted; then consumes the matched token if
// consume is true. The C++ spells this as an overload family of arities 1
// through 4; only the 1- and 2-target forms are ported, since those are the
// only ones this grammar reaches (closing ")"/"]"/";"/"."/"i", and the
// "'(' or '{'" block opener).
//
// One deliberate difference: on exhausted input the C++ records BOTH the
// "expected - (empty) found." message and, from process_after, a second
// "Unexpected end of input." This port records only the first. The second
// carries no information the first doesn't, and diagnostics.ErrorOutput has
// no line numbers to distinguish them by (see tree.go's own note on that).
func expectOneOf(lex *Lexer, errs *diagnostics.ErrorOutput, targets []string, consume bool) {
	matches := func(text string) bool {
		return slices.Contains(targets, text)
	}

	tok, ok := lex.Peek()
	if !ok {
		errs.AddParseError(expectationOf(targets) + " expected - '' found.")
		return
	}
	if !matches(tok.Text) {
		errs.AddParseError(expectationOf(targets) + " expected - '" + tok.Text + "' found.")
		lex.Next()
		for {
			tok, ok = lex.Peek()
			if !ok || matches(tok.Text) {
				break
			}
			lex.Next()
		}
		if !ok {
			return
		}
	}
	if consume {
		lex.Next()
	}
}

// expectationOf renders targets the way clear_until_after's own message text
// does: "'x'" for one target, "'x' or 'y'" for two.
func expectationOf(targets []string) string {
	quoted := make([]string, 0, len(targets))
	for _, t := range targets {
		quoted = append(quoted, "'"+t+"'")
	}
	return strings.Join(quoted, " or ")
}

// readTextToken reads one token as get_text_token would (tokenizer_utils.cc:
// 22-67): a quoted string (dequoted, with \n/\t escapes decoded and any
// other backslash escape taken literally -- \uXXXX unicode escapes are
// deliberately not decoded, since nothing in this phase's test scope needs
// them; that's decode_to_utf8's job, left for a later phase if ever needed),
// or a bare identifier/number-like token (alnum/underscore leading, or
// "-"+digit) taken as-is. Records "kind expected - 'X' found." and returns
// "" for anything else.
func readTextToken(lex *Lexer, errs *diagnostics.ErrorOutput, kind string) string {
	tok, ok := lex.Peek()
	if !ok || tok.Text == "" {
		text := ""
		if ok {
			text = tok.Text
		}
		errs.AddStaticError(kind + " expected - '" + text + "' found.")
		return ""
	}

	text := tok.Text
	switch {
	case text[0] == '"' || text[0] == '\'':
		lex.Next()
		return DecodeJSON(text)
	case isIdentByte(text[0]) || isDigitByte(text[0]):
		lex.Next()
		return text
	case text[0] == '-' && len(text) > 1 && isDigitByte(text[1]):
		lex.Next()
		return text
	default:
		errs.AddStaticError(kind + " expected - '" + text + "' found.")
		return ""
	}
}

func isIdentByte(b byte) bool {
	return b == '_' || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// DecodeJSON ports decode_json (frontend/decode_text.cc:65-95) at its default
// frame_size of 1: a token that doesn't start with a quote character is
// returned unchanged, otherwise the surrounding quotes are stripped and
// backslash escapes decoded -- \n and \t become their control characters and
// any other escaped character (including \\, \", \') is taken literally as
// itself. \uXXXX unicode escapes are deliberately not decoded (that's
// decode_to_utf8's job; see readTextToken's doc comment).
//
// Exported because it's needed outside package ql: every CriterionMaker lives
// in its own statements/* package (see criterion.go's doc comment for why)
// and must run it over exactly the raw tokens the C++ runs decode_json over --
// around's radius, poly's bounds, newer's/changed's timestamps, user's names,
// recurse's role.
func DecodeJSON(text string) string {
	if text == "" || (text[0] != '"' && text[0] != '\'') {
		return text
	}
	if len(text) < 2 {
		return ""
	}
	body := text[1 : len(text)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			i++
			switch body[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(body[i])
			}
			continue
		}
		b.WriteByte(body[i])
	}
	return b.String()
}
