// This file's tests are Phase 10e-1's coverage of the evaluator-expression
// parser (value.go) and Phase 10d-2's of the two blocks that consume it
// (if/retro, in blocks.go). Like parser_test.go it lives in package ql_test
// (see that file's header for why) and shares its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/evaluator"
	_ "github.com/ebuckley/overpass-go/statements/ifelse"
	_ "github.com/ebuckley/overpass-go/statements/retro"
)

// --- if -------------------------------------------------------------------

// TestIfBranchesOnATagComparison is the end-to-end check of the whole chain:
// the token tree, createEvaluator's dispatch, the "==" operator maker, its
// two child makers (t[...] and a quoted literal), and if's own execution.
func TestIfBranchesOnATagComparison(t *testing.T) {
	tx := store.NewMemTransaction()

	for _, c := range []struct {
		tag       string
		wantTaken bool
	}{
		{"cafe", true},
		{"bar", false},
	} {
		stmt, gs := parseQL(`if (t["amenity"] == "cafe") {.src->.taken;}`)
		requireNoStaticErrors(t, gs)
		if stmt == nil || stmt.Name() != "if" {
			t.Fatalf("expected an if statement, got %v", stmt)
		}

		rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
		src := datatypes.NewSet()
		src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
			{ID: 1, Tags: map[string]string{"amenity": c.tag}},
		}
		rman.SwapSet("_", src)
		rman.SwapSet("src", datatypes.Union(src, datatypes.NewSet()))

		stmt.Execute(rman)

		taken := rman.GetSet("taken")
		got := taken != nil && len(taken.Nodes[datatypes.UnindexedBucket]) > 0
		if got != c.wantTaken {
			t.Fatalf("amenity=%s: expected branch taken=%v, got %v", c.tag, c.wantTaken, got)
		}
	}
}

func TestIfElseBranch(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`if (t["amenity"] == "cafe") {.src->.then;} else {.src->.otherwise;}`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "bar"}},
	}
	rman.SwapSet("_", src)
	rman.SwapSet("src", datatypes.Union(src, datatypes.NewSet()))

	stmt.Execute(rman)

	if then := rman.GetSet("then"); then != nil && len(then.Nodes[datatypes.UnindexedBucket]) > 0 {
		t.Fatalf("expected the then-branch not to run, got %+v", then)
	}
	otherwise := rman.GetSet("otherwise")
	if otherwise == nil || len(otherwise.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the else-branch to run, got %+v", otherwise)
	}
}

func TestIfWithNotEqualsOperator(t *testing.T) {
	stmt, gs := parseQL(`if (t["amenity"] != "cafe") {.a;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "if" {
		t.Fatalf("expected an if statement, got %v", stmt)
	}
}

// TestIfWithParenthesizedCondition covers createEvaluator's "(" branch,
// which unwraps a parenthesized subexpression.
func TestIfWithParenthesizedCondition(t *testing.T) {
	stmt, gs := parseQL(`if ((t["amenity"] == "cafe")) {.a;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "if" {
		t.Fatalf("expected an if statement, got %v", stmt)
	}
}

// --- retro ----------------------------------------------------------------

func TestRetroParsesConditionAndBlock(t *testing.T) {
	stmt, gs := parseQL(`retro ("2013-06-01T00:00:00Z") {.a->.b;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "retro" {
		t.Fatalf("expected a retro statement, got %v", stmt)
	}

	tx := store.NewMemTransaction()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}}
	rman.SwapSet("a", src)

	stmt.Execute(rman)
	// retro runs its block in a frame that is not propagated back out (see
	// statements/retro's package doc), so the block's own result set is not
	// visible here -- executing without a panic and with no static error is
	// what this pins.
	requireNoStaticErrors(t, gs)
}

// --- evaluator-expression errors ------------------------------------------

func TestUnquotedConstantIsStaticError(t *testing.T) {
	_, gs := parseQL(`if (t["amenity"] == cafe) {.a;}`)
	requireStaticError(t, gs, `Put quotation marks around "cafe" if it should be a constant and not a tag evaluation.`)
}

func TestTagEvaluationNeedsTBeforeBracket(t *testing.T) {
	_, gs := parseQL(`if (x["amenity"] == "cafe") {.a;}`)
	requireStaticError(t, gs, `Tag evaulation needs function name "t" before the left bracket`)
}

func TestEmptyParenthesesCannotBeEvaluated(t *testing.T) {
	_, gs := parseQL(`if (()) {.a;}`)
	requireStaticError(t, gs, "Empty parentheses cannot be evaluated.")
}

// TestComputedTagKeyIsStaticError pins this rewrite's one divergence from
// the C++'s tag-value maker: the key must be a literal, because TagValue
// takes it as an attribute rather than as a child evaluator.
func TestComputedTagKeyIsStaticError(t *testing.T) {
	_, gs := parseQL(`if (t[t["ref"]] == "x") {.a;}`)
	requireStaticError(t, gs, "tag-value: the tag key must be a quoted literal "+
		"(this rewrite's tag-value takes its key as an attribute, not as a child evaluator).")
}

// TestUnknownBinaryOperatorIsStaticError covers createEvaluator's trailing
// diagnostics. Every operator the C++ registers now has a maker (Phase 11b),
// so reaching this branch takes a token that is in the token tree's priority
// table and whose maker declines the node it is offered. "::" is that token:
// Phase 18 gave it one (Evaluator_Generic), and that maker accepts only a
// childless node, exactly as the C++'s does.
func TestUnknownBinaryOperatorIsStaticError(t *testing.T) {
	_, gs := parseQL(`if (t["a"] :: "b") {.a;}`)
	requireStaticError(t, gs, `"::" cannot be used as binary operator`)
}

func TestUnaryOperatorFallbackDescendsIntoItsOperand(t *testing.T) {
	stmt, gs := parseQL(`if (::"1") {.a;}`)
	requireStaticError(t, gs, `"::" cannot be used as unary operator`)
	// Recovery still yields the operand's own evaluator, so the if statement
	// itself is built (with the "1" literal as its criterion).
	if stmt == nil || stmt.Name() != "if" {
		t.Fatalf("expected the if statement to survive the recovery, got %v", stmt)
	}
}

func TestNumericLiteralCondition(t *testing.T) {
	stmt, gs := parseQL(`if (1) {.a;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "if" {
		t.Fatalf("expected an if statement, got %v", stmt)
	}
}

// TestIfWithNoConditionAtAll covers ParseValueTree's empty-expression path,
// and the consequence the C++ shares: parse_if attaches the condition only if
// one was built, so with an empty "()" the block's first statement lands in
// the criterion slot instead and if reports it.
func TestIfWithNoConditionAtAll(t *testing.T) {
	_, gs := parseQL(`if () {.a;}`)
	requireStaticError(t, gs, "An If statement must have an Evaluator as first sub-statement.")
}

// TestUnrecognizedTokenAsCondition covers createEvaluator's last fallback,
// for a childless token no maker claims and that isn't literal-shaped.
func TestUnrecognizedTokenAsCondition(t *testing.T) {
	_, gs := parseQL(`if (@) {.a;}`)
	requireStaticError(t, gs, `Put quotation marks around "@" if it should be a constant and not a tag evaluation.`)
}

func TestTagLookupWithoutAKeyIsStaticError(t *testing.T) {
	_, gs := parseQL(`if (t[] == "x") {.a;}`)
	requireStaticError(t, gs, `Operator "[" needs a tag key as argument`)
}

// TestOperatorWithAnUnbuildableOperand covers add_substatements' two
// missing-argument diagnostics: the operand is syntactically present but no
// maker can build it, so the operator reports the side that failed.
func TestOperatorWithAnUnbuildableOperand(t *testing.T) {
	_, gs := parseQL(`if ("a" == @) {.x;}`)
	requireStaticError(t, gs, `Operator "==" needs a right-hand-side argument`)

	_, gs2 := parseQL(`if (@ == "a") {.x;}`)
	requireStaticError(t, gs2, `Operator "==" needs a left-hand-side argument`)
}
