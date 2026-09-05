// This file's tests are Phase 11b's QL-level coverage of the operator
// evaluators: that each token reaches its maker, that the two shared tokens
// resolve correctly, and that the token tree's precedence produces the
// arithmetic a user would expect. Like value_test.go it lives in package
// ql_test and shares its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/evaluator"
	_ "github.com/ebuckley/overpass-go/statements/convert"
	_ "github.com/ebuckley/overpass-go/statements/ifelse"
	_ "github.com/ebuckley/overpass-go/statements/make"
	_ "github.com/ebuckley/overpass-go/statements/setprop"
)

// evalViaMake parses `make check v=<expr>;`, runs it, and returns the value the
// expression wrote. Going through make is the shortest route from QL text to an
// evaluator's actual valuation, since an `if` only reveals a boolean.
func evalViaMake(t *testing.T, expr string) (string, *statement.GlobalSettings) {
	t.Helper()

	stmt, gs := parseQL(`make check v=` + expr + `;`)
	if stmt == nil {
		return "", gs
	}
	if gs.Errors.HasStaticError() {
		return "", gs
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	stmt.Execute(rman)

	out := rman.GetSet("_")
	if out == nil || len(out.Deriveds[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected one derived element from %q, got %v", expr, out)
	}
	v, _ := out.Deriveds[datatypes.UnindexedBucket][0].Tags.Get("v")
	return v, gs
}

func TestEveryOperatorTokenReachesItsMaker(t *testing.T) {
	cases := []struct {
		expr, want string
	}{
		{`"2" + "3"`, "5"},
		{`"5" - "3"`, "2"},
		{`"4" * "3"`, "12"},
		{`"7" / "2"`, "3.5"},
		{`"1" == "1"`, "1"},
		{`"1" != "1"`, "0"},
		{`"1" < "2"`, "1"},
		{`"1" <= "1"`, "1"},
		{`"2" > "1"`, "1"},
		{`"2" >= "3"`, "0"},
		{`"1" && "1"`, "1"},
		{`"0" || "1"`, "1"},
		{`!"0"`, "1"},
		{`"1" ? "yes" : "no"`, "yes"},
		{`"0" ? "yes" : "no"`, "no"},
	}

	for _, c := range cases {
		got, gs := evalViaMake(t, c.expr)
		if gs.Errors.HasStaticError() {
			t.Errorf("%s: unexpected static errors: %v", c.expr, gs.Errors.StaticErrors())
			continue
		}
		if got != c.want {
			t.Errorf("%s = %q; want %q", c.expr, got, c.want)
		}
	}
}

// "-" is claimed by two makers, told apart by subtree structure alone: binary
// minus needs both operands, unary negate needs a right operand and no left
// one. Both spellings must work, in the same expression.
func TestMinusResolvesToBinaryOrUnaryByStructure(t *testing.T) {
	cases := []struct {
		expr, want, why string
	}{
		{`"5" - "3"`, "2", "two operands: binary minus"},
		{`-"5"`, "-5", "no left operand: unary negate"},
		{`- 5`, "-5", "same, with whitespace"},
		{`5 * -3`, "-15", "no left operand at the attachment point"},
		{`"5" - (-"3")`, "8", "both in one expression, parenthesized"},
		{`5 - -3`, "8", "both in one expression, via the lexer's folded -3"},
	}

	for _, c := range cases {
		got, gs := evalViaMake(t, c.expr)
		if gs.Errors.HasStaticError() {
			t.Errorf("%s: unexpected static errors: %v", c.expr, gs.Errors.StaticErrors())
			continue
		}
		if got != c.want {
			t.Errorf("%s = %q; want %q (%s)", c.expr, got, c.want, c.why)
		}
	}
}

// Two adjacent bare "-" tokens cannot spell double negation, because the token
// tree has no notion of a unary operator: tokenizer_utils.cc:272 always gives
// "-" binary priority, and "unary" only means "this node ended up with no left
// child" (tokenizer_utils.cc:294 takes whatever the current rhs is, which is
// nothing here). So the second "-" claims the first as its left child, and the
// first is left with no right operand. The two spellings that do work are
// pinned above: parenthesize, or let the lexer fold the minus into a numeric
// literal. This is the real grammar, not a gap in the operator makers.
func TestAdjacentBareMinusTokensCannotNest(t *testing.T) {
	_, gs := parseQL(`make check v="5" - -"3";`)
	requireStaticError(t, gs, `"-" needs a right hand side argument`)
	requireStaticError(t, gs, `Operator "-" needs a left-hand-side argument`)
}

// The lexer folds a leading "-" into a number when a digit follows (Phase 10a),
// and the token tree splits it back out when a left operand exists (10b). With
// real arithmetic operators behind those tokens, the split has to land on the
// binary-minus maker for the subtraction to come out right.
func TestNumericLiteralMinusUsesTheSplitLeadingMinus(t *testing.T) {
	for _, expr := range []string{`3-5`, `3 - 5`} {
		got, gs := evalViaMake(t, expr)
		if gs.Errors.HasStaticError() {
			t.Errorf("%s: unexpected static errors: %v", expr, gs.Errors.StaticErrors())
			continue
		}
		if got != "-2" {
			t.Errorf("%s = %q; want %q", expr, got, "-2")
		}
	}
}

// "!" is claimed by both eval-not and set-prop's delete-key property form.
// They are told apart by context, not structure: in an evaluator position "!"
// is logical not, and in a property list it deletes a key.
func TestNotResolvesByContextNotStructure(t *testing.T) {
	// Evaluator position: logical not.
	got, gs := evalViaMake(t, `!"abc"`)
	if gs.Errors.HasStaticError() {
		t.Fatalf(`!"abc": unexpected static errors: %v`, gs.Errors.StaticErrors())
	}
	if got != "0" {
		t.Errorf(`!"abc" = %q; want %q`, got, "0")
	}

	// Property-list position: the delete-key form, which must still parse and
	// must not be mistaken for eval-not. `name` is copied by ::= and then
	// dropped by !name, so the result carries only the other tag.
	stmt, gs2 := parseQL(`convert check ::=::,!name;`)
	requireNoStaticErrors(t, gs2)

	rman := resource.NewManager(resource.Limits{}, gs2.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"name": "Zone", "amenity": "cafe"}},
	}
	rman.SwapSet("_", src)
	stmt.Execute(rman)

	out := rman.GetSet("_")
	if out == nil || len(out.Deriveds[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected one derived element, got %v", out)
	}
	tags := out.Deriveds[datatypes.UnindexedBucket][0].Tags
	if _, present := tags.Get("name"); present {
		t.Errorf("!name should have deleted the key, got tags %v", tags)
	}
	if v, _ := tags.Get("amenity"); v != "cafe" {
		t.Errorf("expected the untouched tag to survive, got tags %v", tags)
	}
}

// The token tree's priority table (Phase 10b) is what orders these; this pins
// that the operators it feeds honour the order the C++ documents in
// unary_operators.h ("weak to strong: || , && , == != , < <= > >= , + - , * / ,
// ! , unary -").
func TestOperatorPrecedence(t *testing.T) {
	cases := []struct {
		expr, want, why string
	}{
		{`"2" + "3" * "4"`, "14", "times binds tighter than plus"},
		{`("2" + "3") * "4"`, "20", "parentheses override"},
		{`"1" + "1" == "2"`, "1", "arithmetic binds tighter than equality"},
		{`"1" == "1" && "2" == "2"`, "1", "equality binds tighter than conjunction"},
		{`"0" && "0" || "1"`, "1", "conjunction binds tighter than disjunction"},
		{`!"0" && "1"`, "1", "negation binds tighter than conjunction"},
	}

	for _, c := range cases {
		got, gs := evalViaMake(t, c.expr)
		if gs.Errors.HasStaticError() {
			t.Errorf("%s: unexpected static errors: %v", c.expr, gs.Errors.StaticErrors())
			continue
		}
		if got != c.want {
			t.Errorf("%s = %q; want %q (%s)", c.expr, got, c.want, c.why)
		}
	}
}

func TestTernaryNeedsAColonRightHandSide(t *testing.T) {
	_, gs := parseQL(`make check v="1" ? "yes";`)
	requireStaticError(t, gs, `Operator "?" must have a ":" operator as right-hand-side argument`)
}

func TestOperatorMissingOperandErrors(t *testing.T) {
	// A binary operator with an unparseable right operand. The bare word `x`
	// is not a literal (it needs quotes), so its maker declines and the
	// operator reports the missing operand.
	_, gs := parseQL(`make check v="1" + x;`)
	requireStaticError(t, gs, `Operator "+" needs a right-hand-side argument`)

	_, gs2 := parseQL(`make check v=!x;`)
	requireStaticError(t, gs2, `Operator "!" needs a right-hand-side argument`)
}

// A tag comparison against a numeric tag goes through the coercion ladder, not
// a string compare — the practical reason the ladder matters.
func TestTagComparisonIsNumericWhenBothSidesAreNumbers(t *testing.T) {
	stmt, gs := parseQL(`convert check big=t["lanes"] > "9";`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"lanes": "10"}},
	}
	rman.SwapSet("_", src)
	stmt.Execute(rman)

	out := rman.GetSet("_")
	if out == nil || len(out.Deriveds[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected one derived element, got %v", out)
	}
	// "10" > "9" is false as text and true as a number.
	if got, _ := out.Deriveds[datatypes.UnindexedBucket][0].Tags.Get("big"); got != "1" {
		t.Errorf(`t["lanes"](=10) > "9" = %q; want "1" (numeric comparison)`, got)
	}
}
