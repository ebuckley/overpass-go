// This file (blocks.go) is Phase 10d-1: the control-flow block grammar,
// ported from map_ql_parser.cc's collect_substatements (lines 71-92),
// collect_substatements_and_probe (94-140), parse_union (467-490),
// parse_foreach (493-513) and parse_complete (557-584). These are the
// statement forms that contain other statements:
//
//	(stmt; stmt;)->.into;    union
//	(stmt; - stmt;)->.into;  difference (the same grammar, probed for "-")
//	foreach.from->.into{...} foreach
//	complete(64){...}        complete
//
// Both block spellings are accepted everywhere the C++ accepts them: a
// braced body ("{...}") and a parenthesized one ("(...)") are interchangeable
// for foreach/complete, and the closer is picked from whichever opener was
// found -- a mismatched pair ("{...)") is therefore a parse error here, unlike
// the bracket handling in tree.go, whose C++ counterpart genuinely doesn't
// check the pairing.
//
// Phase 10d-2 added the two blocks whose head is an evaluator expression,
// ported from parse_if (map_ql_parser.cc:586-621) and parse_retro (624-648):
//
//	if (<expr>) {...} else {...}
//	retro (<expr>) {...}
//
// Their condition goes through ParseValueTree (value.go).
//
// NOT implemented here, and so falling through to type-keyword validation
// with `Unknown type "..."` exactly like every other unimplemented keyword:
// "for" (never ported at all -- see PLAN.md's post-Phase-8 "not ported"
// list; it needs grouping-by-evaluator-value) and "timeline" (likewise never
// ported: it needs per-element version history).
package ql

import (
	"github.com/ebuckley/overpass-go/statement"
)

// parseUnion ports parse_union (map_ql_parser.cc:467-490): "(" has been
// peeked but not consumed. The same grammar produces either a union or a
// difference -- collectSubstatementsAndProbe reports which by whether it saw
// a "-" between the first two substatements.
func parseUnion(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	lineNr := currentLine(lex)

	substatements, isDifference := collectSubstatementsAndProbe(lex, gs, depth+1)
	into := probeInto(lex, gs.Errors)
	expectAfter(lex, gs.Errors, ";")

	name := "union"
	if isDifference {
		name = "difference"
	}

	stmt := statement.Create(name, lineNr, map[string]string{"into": into}, gs)
	addAll(stmt, substatements)
	return stmt
}

// parseForeach ports parse_foreach (map_ql_parser.cc:493-513). Note the
// trailing ";" is optional after a block body (`foreach{...}` and
// `foreach{...};` are both accepted), unlike union's, which is required.
func parseForeach(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "foreach"

	from := probeFrom(lex, gs.Errors)
	into := probeInto(lex, gs.Errors)
	substatements := collectSubstatements(lex, gs, depth+1)
	skipOptionalSemicolon(lex)

	stmt := statement.Create("foreach", lineNr, map[string]string{"from": from, "into": into}, gs)
	addAll(stmt, substatements)
	return stmt
}

// parseComplete ports parse_complete (map_ql_parser.cc:557-584): an optional
// "(maxnum)" loop bound, then the same from/into/block shape as foreach.
// Its collectSubstatements call passes depth unchanged rather than depth+1 --
// an inconsistency with parse_foreach's, reproduced as-is since it is only
// ever observable at the 1024-level nesting limit.
func parseComplete(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "complete"

	maxnum := ""
	if tok, ok := lex.Peek(); ok && tok.Text == "(" {
		lex.Next()
		maxnum = readTextToken(lex, gs.Errors, "maximum loop number")
		expectAfter(lex, gs.Errors, ")")
	}

	from := probeFrom(lex, gs.Errors)
	into := probeInto(lex, gs.Errors)
	substatements := collectSubstatements(lex, gs, depth)
	skipOptionalSemicolon(lex)

	stmt := statement.Create("complete", lineNr, map[string]string{
		"maxnum": maxnum,
		"from":   from,
		"into":   into,
	}, gs)
	addAll(stmt, substatements)
	return stmt
}

// parseFor ports parse_for (map_ql_parser.cc:529-554): from/into, then a
// parenthesized grouping expression, then a block. Structurally it is
// parseForeach plus parseIf's condition.
//
// The condition is attached even when it is nil, which is what the C++ does
// (map_ql_parser.cc:549 calls add_statement unconditionally) and is how an
// empty `for () {...}` produces for's own "must have an Evaluator as first
// sub-statement" error rather than silently grouping everything together.
// statements/forstmt's AddStatement handles the nil case explicitly.
//
// Not ported: For_Stmt_Return_Type_Checker (map_ql_parser.cc:516-525), which
// requires the expression to be string- or container-valued. Every evaluator
// here is string-valued, so the check would always pass.
func parseFor(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "for"

	from := probeFrom(lex, gs.Errors)
	into := probeInto(lex, gs.Errors)

	condition := parseConditionExpression(lex, gs)
	substatements := collectSubstatements(lex, gs, depth+1)
	skipOptionalSemicolon(lex)

	stmt := statement.Create("for", lineNr, map[string]string{"from": from, "into": into}, gs)
	if stmt == nil {
		return nil
	}
	stmt.AddStatement(condition, "")
	addAll(stmt, substatements)
	return stmt
}

// parseIf ports parse_if (map_ql_parser.cc:586-621): a parenthesized
// evaluator condition, a block, and an optional "else" block. The else half
// is attached the way the C++ does it -- a marker "else" statement followed
// by the else block's own statements, all as flat children of the same "if"
// (statements/ifelse's AddStatement switches on seeing that marker) -- rather
// than as a nested structure.
func parseIf(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "if"

	condition := parseConditionExpression(lex, gs)
	substatements := collectSubstatements(lex, gs, depth)

	var elseStatements []statement.Statement
	hasElse := false
	if tok, ok := lex.Peek(); ok && tok.Text == "else" {
		lex.Next()
		hasElse = true
		elseStatements = collectSubstatements(lex, gs, depth)
	}
	skipOptionalSemicolon(lex)

	stmt := statement.Create("if", lineNr, map[string]string{}, gs)
	if stmt == nil {
		return nil
	}
	if condition != nil {
		stmt.AddStatement(condition, "")
	}
	addAll(stmt, substatements)
	// The C++ emits the "else" marker only for a non-empty else block, so
	// `if (...) {...} else {}` is indistinguishable from having no else at
	// all. Preserved: it makes no difference to execution (an empty else
	// block runs nothing either way), but it is what the tree looks like.
	if hasElse && len(elseStatements) > 0 {
		if elseMarker := statement.Create("else", lineNr, map[string]string{}, gs); elseMarker != nil {
			stmt.AddStatement(elseMarker, "")
		}
	}
	addAll(stmt, elseStatements)
	return stmt
}

// parseRetro ports parse_retro (map_ql_parser.cc:624-648): the same shape as
// parseIf minus the else half.
func parseRetro(lex *Lexer, gs *statement.GlobalSettings, depth int) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "retro"

	condition := parseConditionExpression(lex, gs)
	substatements := collectSubstatements(lex, gs, depth)
	skipOptionalSemicolon(lex)

	stmt := statement.Create("retro", lineNr, map[string]string{}, gs)
	if stmt == nil {
		return nil
	}
	if condition != nil {
		stmt.AddStatement(condition, "")
	}
	addAll(stmt, substatements)
	return stmt
}

// parseConditionExpression reads the "(<expr>)" head shared by if and retro.
// ParseValueTree is told a closing parenthesis is expected, so it stops
// without consuming it, and the ")" is then consumed here -- the same
// division of labor the C++'s parse_value_tree/clear_until_after pair has.
func parseConditionExpression(lex *Lexer, gs *statement.GlobalSettings) statement.Statement {
	expectAfter(lex, gs.Errors, "(")
	condition := ParseValueTree(lex, gs, true, ContextEvaluatorExpected)
	expectAfter(lex, gs.Errors, ")")
	return condition
}

// collectSubstatements ports collect_substatements (map_ql_parser.cc:71-92):
// an opener ("(" or "{"), then statements until the matching closer, which is
// consumed. The opener is located without being consumed by the recovery
// scan (clear_until_after's after=false form), so that the closer can be
// chosen from whichever opener actually turned up.
func collectSubstatements(lex *Lexer, gs *statement.GlobalSettings, depth int) []statement.Statement {
	expectOneOf(lex, gs.Errors, []string{"(", "{"}, false)

	opener, ok := lex.Peek()
	if !ok {
		return nil
	}
	closing := "}"
	if opener.Text == "(" {
		closing = ")"
	}
	lex.Next() // consume the opener

	var substatements []statement.Statement
	for {
		tok, ok := lex.Peek()
		if !ok || tok.Text == closing {
			break
		}
		sub, progressed := parseSubstatement(lex, gs, depth+1)
		if sub != nil {
			substatements = append(substatements, sub)
		}
		if !progressed {
			break
		}
	}
	if _, ok := lex.Peek(); ok {
		lex.Next() // consume the closer
	}

	return substatements
}

// collectSubstatementsAndProbe ports collect_substatements_and_probe
// (map_ql_parser.cc:94-140): the union/difference body. It parses the first
// substatement, checks for a "-" separator, parses the second, and then --
// only for a union -- accepts any number of further substatements. A
// difference with a third operand is a static error with the C++'s exact
// message text.
func collectSubstatementsAndProbe(lex *Lexer, gs *statement.GlobalSettings, depth int) (substatements []statement.Statement, isDifference bool) {
	expectAfter(lex, gs.Errors, "(")

	add := func() bool {
		sub, progressed := parseSubstatement(lex, gs, depth+1)
		if sub != nil {
			substatements = append(substatements, sub)
		}
		return progressed
	}

	progressed := true
	if tok, ok := lex.Peek(); ok && tok.Text != ")" {
		progressed = add()
		if tok, ok := lex.Peek(); ok && tok.Text == "-" {
			isDifference = true
			lex.Next()
		}
	}
	if tok, ok := lex.Peek(); ok && progressed && tok.Text != ")" {
		progressed = add()
		if tok, ok := lex.Peek(); ok && isDifference && tok.Text != ")" {
			gs.Errors.AddStaticError("difference always requires two operands")
			expectOneOf(lex, gs.Errors, []string{")"}, false)
		}
	}
	for progressed {
		tok, ok := lex.Peek()
		if !ok || tok.Text == ")" {
			break
		}
		progressed = add()
	}
	if _, ok := lex.Peek(); ok {
		lex.Next() // consume the ")"
	}

	return substatements, isDifference
}

// parseSubstatement wraps parseStatementAt with a progress check: progressed
// is false when the call consumed no input at all, which happens when it
// bailed out without reporting a token (the nesting-depth limit is the one
// reachable case). Both C++ collect_substatements loops re-test only the
// closing token, so there they would spin forever on that input; every loop
// here breaks instead. This is a deliberate divergence -- a hang is not a
// behavior worth reproducing faithfully.
func parseSubstatement(lex *Lexer, gs *statement.GlobalSettings, depth int) (stmt statement.Statement, progressed bool) {
	before := lex.pos
	stmt = parseStatementAt(lex, gs, depth)
	return stmt, lex.pos != before
}

// skipOptionalSemicolon consumes a ";" if one is present, the `if (*token ==
// ";") ++token;` that follows every block body except union's (which requires
// its ";" through clear_until_after).
func skipOptionalSemicolon(lex *Lexer) {
	if tok, ok := lex.Peek(); ok && tok.Text == ";" {
		lex.Next()
	}
}

// currentLine returns the line of the current token, or 0 at end of input.
func currentLine(lex *Lexer) int {
	if tok, ok := lex.Peek(); ok {
		return tok.Line
	}
	return 0
}

// addAll attaches every substatement to stmt, skipping the whole step if the
// container itself failed to be created (statement.Create returns nil for an
// unregistered name).
func addAll(stmt statement.Statement, substatements []statement.Statement) {
	if stmt == nil {
		return
	}
	for _, sub := range substatements {
		stmt.AddStatement(sub, "")
	}
}
