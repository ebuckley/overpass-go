// This file (synthesis.go) is Phase 10e-2: the `make`/`convert` grammar,
// ported from parse_make (map_ql_parser.cc:823-872):
//
//	make <type> <prop>, <prop>, ... ->.into;
//	.from convert <type> <prop>, ... ->.into;
//
// The property list is not a grammar construct of its own: it is one
// comma-rooted expression, walked down its comma spine, with each element
// handed to the evaluator dispatch in value.go -- where set-prop's own maker
// (statements/setprop/ql.go) claims the "=" and "!" tokens. That indirection
// is the C++'s design, not an invention here, and it is why `make` needs no
// knowledge of property syntax at all.
package ql

import (
	"github.com/ebuckley/overpass-go/statement"
)

// parseMake ports parse_make (map_ql_parser.cc:823-872). strategy is "make"
// or "convert"; from is the input set already consumed by parseStatementAt's
// leading ".from" probe (empty for a plain `make`).
func parseMake(lex *Lexer, gs *statement.GlobalSettings, from, strategy string) statement.Statement {
	lineNr := currentLine(lex)
	lex.Next() // consume "make"/"convert"

	typ := ""
	if tok, ok := lex.Peek(); ok && tok.Text != ";" {
		typ = readIdentifierToken(lex, gs.Errors, "Element class name")
	}

	ctx := ContextGeneric
	if strategy == "convert" {
		ctx = ContextInConvert
	}

	var evaluators []statement.Statement
	tree := NewTree(lex, gs.Errors, false)
	if tree.Root().Get().Rhs != 0 {
		treeIt := tree.Root().Rhs()
		for treeIt.Get().Token == "," {
			if treeIt.Get().Rhs != 0 {
				if stmt := createEvaluator(treeIt.Rhs(), ctx, gs); stmt != nil {
					evaluators = append(evaluators, stmt)
				}
			}
			treeIt = treeIt.Lhs()
		}
		if stmt := createEvaluator(treeIt, ctx, gs); stmt != nil {
			evaluators = append(evaluators, stmt)
		}
		// Collected right-to-left down the comma spine, then reversed into
		// written order -- properties are order-sensitive downstream (a
		// generic tag copy must not overwrite an explicitly named tag).
		for i, j := 0, len(evaluators)-1; i < j; i, j = i+1, j-1 {
			evaluators[i], evaluators[j] = evaluators[j], evaluators[i]
		}
	}

	into := probeInto(lex, gs.Errors)

	// create_make_statement omits "from" entirely when it is empty, rather
	// than passing "_" -- make has no "from" attribute at all, so passing one
	// would be an unknown-attribute static error.
	attrs := map[string]string{"into": into, "type": typ}
	if from != "" {
		attrs["from"] = from
	}
	stmt := statement.Create(strategy, lineNr, attrs, gs)
	addAll(stmt, evaluators)

	expectAfter(lex, gs.Errors, ";")
	return stmt
}
