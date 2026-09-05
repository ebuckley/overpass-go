package evaluator

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func newRman(gs *statement.GlobalSettings) *resource.Manager {
	return resource.NewManager(resource.Limits{}, gs.Errors, nil)
}

// newOp builds one operator statement by name and attaches children in order,
// which is how both the QL makers and an XML front-end would build it.
func newOp(t *testing.T, gs *statement.GlobalSettings, name string, children ...statement.Statement) Evaluator {
	t.Helper()
	s := statement.Create(name, 1, nil, gs)
	if s == nil {
		t.Fatalf("statement.Create(%q) returned nil", name)
	}
	for _, c := range children {
		s.AddStatement(c, "")
	}
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors building %s: %v", name, gs.Errors.StaticErrors())
	}
	ev, ok := s.(Evaluator)
	if !ok {
		t.Fatalf("%s does not implement Evaluator", name)
	}
	return ev
}

// evalOp is the common shape of every case below: two literal operands.
func evalOp(t *testing.T, name, lhs, rhs string) string {
	t.Helper()
	gs := newGS()
	op := newOp(t, gs, name, newLiteral(t, gs, lhs), newLiteral(t, gs, rhs))
	return op.EvalString(newRman(gs), nil)
}

func TestComparisonOperatorsWalkTheIntThenDoubleThenStringLadder(t *testing.T) {
	cases := []struct {
		name, lhs, rhs, want, why string
	}{
		// int64 rung: both operands parse as integers, so they compare as
		// numbers and not as text.
		{"eval-less", "10", "9", "0", "10 < 9 is false numerically, true textually"},
		{"eval-greater", "10", "9", "1", "int rung"},
		{"eval-equal", "007", "7", "1", "int rung, leading zeros are octal-ish but equal here"},

		// double rung: reached when at least one operand is not an integer.
		{"eval-equal", "1", "1.0", "1", "double rung makes 1 and 1.0 equal"},
		{"eval-not-equal", "1", "1.0", "0", "same, inverted"},
		{"eval-less", "1.5", "2", "1", "double rung"},
		{"eval-greater", "2.5", "2", "1", "double rung, other direction"},

		// string rung: reached only when an operand is not a number at all.
		{"eval-less", "10a", "9a", "1", "string rung compares lexically"},
		{"eval-greater", "9a", "10a", "1", "string rung, other direction"},
		{"eval-equal", "abc", "abc", "1", "string rung"},
		{"eval-equal", "abc", "abd", "0", "string rung"},

		{"eval-less-equal", "5", "5", "1", ""},
		{"eval-less-equal", "6", "5", "0", ""},
		{"eval-greater-equal", "5", "5", "1", ""},
		{"eval-greater-equal", "4", "5", "0", ""},
		{"eval-not-equal", "a", "b", "1", ""},
	}

	for _, c := range cases {
		if got := evalOp(t, c.name, c.lhs, c.rhs); got != c.want {
			t.Errorf("%s(%q, %q) = %q; want %q (%s)", c.name, c.lhs, c.rhs, got, c.want, c.why)
		}
	}
}

// A NaN operand compares false under every relational operator, and must not
// fall through to the string rung — where "nan" < "nan" would be answerable.
func TestNaNOperandComparesFalseEverywhereExceptNotEqual(t *testing.T) {
	cases := []struct {
		name, want string
	}{
		{"eval-equal", "0"},
		{"eval-less", "0"},
		{"eval-less-equal", "0"},
		{"eval-greater", "0"},
		{"eval-greater-equal", "0"},
		{"eval-not-equal", "1"},
	}
	for _, c := range cases {
		if got := evalOp(t, c.name, "nan", "nan"); got != c.want {
			t.Errorf(`%s("nan", "nan") = %q; want %q`, c.name, got, c.want)
		}
	}
}

func TestBooleanOperatorsUseTheBooleanTrueRule(t *testing.T) {
	cases := []struct {
		name, lhs, rhs, want string
	}{
		{"eval-and", "1", "1", "1"},
		{"eval-and", "1", "0", "0"},
		{"eval-and", "abc", "1", "1"}, // a non-numeric string is truthy
		{"eval-and", "", "1", "0"},
		{"eval-or", "0", "0", "0"},
		{"eval-or", "0", "abc", "1"},
		{"eval-or", "", "", "0"},
	}
	for _, c := range cases {
		if got := evalOp(t, c.name, c.lhs, c.rhs); got != c.want {
			t.Errorf("%s(%q, %q) = %q; want %q", c.name, c.lhs, c.rhs, got, c.want)
		}
	}
}

// Every false comparison is the string "0", not the empty string. This
// rewrite's earlier minimal operator returned "" instead; both are falsy, so an
// `if` branched the same either way, but the valuation itself is observable —
// `t["x"] == "y"` used as a make property writes "0".
func TestFalseIsZeroNotEmptyString(t *testing.T) {
	if got := evalOp(t, "eval-equal", "a", "b"); got != "0" {
		t.Errorf("eval-equal false = %q; want %q", got, "0")
	}
	if got := evalOp(t, "eval-not-equal", "a", "a"); got != "0" {
		t.Errorf("eval-not-equal false = %q; want %q", got, "0")
	}
}

func TestArithmeticOperators(t *testing.T) {
	cases := []struct {
		name, lhs, rhs, want, why string
	}{
		{"eval-plus", "2", "3", "5", "int rung"},
		{"eval-plus", "2.5", "3", "5.5", "double rung"},
		{"eval-plus", "a", "b", "ab", "plus is the only arithmetic op with a string fallback"},
		{"eval-plus", "1", "a", "1a", "one non-number is enough to concatenate"},

		{"eval-minus", "5", "3", "2", "int rung"},
		{"eval-minus", "5.5", "3", "2.5", "double rung"},
		{"eval-minus", "a", "b", "NaN", "minus has no string fallback"},

		{"eval-times", "4", "3", "12", "int rung"},
		{"eval-times", "1.5", "2", "3", "double rung"},
		{"eval-times", "a", "2", "NaN", ""},

		// "On purpose no int64 detection" (binary_operators.cc:405), so
		// integer division still yields a fraction.
		{"eval-divided-by", "7", "2", "3.5", "no int rung at all"},
		{"eval-divided-by", "1", "0", "inf", "division by zero is an infinity, not an error"},
		{"eval-divided-by", "-1", "0", "-inf", ""},
		{"eval-divided-by", "a", "2", "NaN", ""},

		// Base 0 parsing reaches into the arithmetic: these are the hex and
		// octal values, not 10 and 10.
		{"eval-plus", "0x10", "0", "16", "base 0 hex"},
		{"eval-plus", "010", "0", "8", "base 0 octal"},
	}

	for _, c := range cases {
		if got := evalOp(t, c.name, c.lhs, c.rhs); got != c.want {
			t.Errorf("%s(%q, %q) = %q; want %q (%s)", c.name, c.lhs, c.rhs, got, c.want, c.why)
		}
	}
}

func TestDividedByZeroOverZeroIsNaN(t *testing.T) {
	// 0.0/0.0 produces a NaN whose sign bit is set on this hardware, which is
	// what glibc prints as "-nan" — see toString.
	if got := evalOp(t, "eval-divided-by", "0", "0"); got != "-nan" && got != "nan" {
		t.Errorf(`eval-divided-by("0","0") = %q; want a NaN spelling`, got)
	}
}

func TestPrefixOperators(t *testing.T) {
	cases := []struct {
		name, rhs, want string
	}{
		{"eval-not", "1", "0"},
		{"eval-not", "0", "1"},
		{"eval-not", "", "1"},
		{"eval-not", "abc", "0"}, // non-numeric is truthy, so its negation is 0

		{"eval-negate", "5", "-5"},
		{"eval-negate", "-5", "5"},
		{"eval-negate", "2.5", "-2.5"},
		{"eval-negate", "abc", "NaN"},
	}

	for _, c := range cases {
		gs := newGS()
		op := newOp(t, gs, c.name, newLiteral(t, gs, c.rhs))
		if got := op.EvalString(newRman(gs), nil); got != c.want {
			t.Errorf("%s(%q) = %q; want %q", c.name, c.rhs, got, c.want)
		}
	}
}

func TestTernarySelectsOneBranchOnly(t *testing.T) {
	gs := newGS()
	op := newOp(t, gs, "eval-ternary",
		newLiteral(t, gs, "1"), newLiteral(t, gs, "yes"), newLiteral(t, gs, "no"))
	if got := op.EvalString(newRman(gs), nil); got != "yes" {
		t.Errorf("truthy condition selected %q; want %q", got, "yes")
	}

	gs2 := newGS()
	op2 := newOp(t, gs2, "eval-ternary",
		newLiteral(t, gs2, "0"), newLiteral(t, gs2, "yes"), newLiteral(t, gs2, "no"))
	if got := op2.EvalString(newRman(gs2), nil); got != "no" {
		t.Errorf("falsy condition selected %q; want %q", got, "no")
	}
}

func TestTernaryWithMissingChildren(t *testing.T) {
	// No condition at all is "0", not "" — ternary_operator.cc:112-113.
	gs := newGS()
	bare := newOp(t, gs, "eval-ternary")
	if got := bare.EvalString(newRman(gs), nil); got != "0" {
		t.Errorf("ternary with no children = %q; want %q", got, "0")
	}

	// A condition but no branches: the selected branch is missing, which is "".
	gs2 := newGS()
	truthy := newOp(t, gs2, "eval-ternary", newLiteral(t, gs2, "1"))
	if got := truthy.EvalString(newRman(gs2), nil); got != "" {
		t.Errorf("truthy ternary with no branches = %q; want empty", got)
	}

	gs3 := newGS()
	falsy := newOp(t, gs3, "eval-ternary", newLiteral(t, gs3, "0"), newLiteral(t, gs3, "yes"))
	if got := falsy.EvalString(newRman(gs3), nil); got != "" {
		t.Errorf("falsy ternary with no else branch = %q; want empty", got)
	}
}

func TestOperatorsEvaluateChildrenAgainstTheSameContext(t *testing.T) {
	// The realistic filter shape: t["amenity"] == "cafe", evaluated per element.
	gs := newGS()
	tv := statement.Create("tag-value", 1, map[string]string{"k": "amenity"}, gs)
	op := newOp(t, gs, "eval-equal", tv, newLiteral(t, gs, "cafe"))
	rman := newRman(gs)

	cafe := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}}
	if got := op.EvalString(rman, NodeContext(datatypes.UnindexedBucket, &cafe)); got != "1" {
		t.Errorf("matching element = %q; want %q", got, "1")
	}

	pub := datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "pub"}}
	if got := op.EvalString(rman, NodeContext(datatypes.UnindexedBucket, &pub)); got != "0" {
		t.Errorf("non-matching element = %q; want %q", got, "0")
	}
}

func TestPairOperatorStaticErrorOnThirdChild(t *testing.T) {
	gs := newGS()
	op := newOp(t, gs, "eval-plus", newLiteral(t, gs, "a"), newLiteral(t, gs, "b"))

	op.AddStatement(newLiteral(t, gs, "c"), "")
	requireError(t, gs, "eval-plus must have exactly two evaluator substatements.")
}

func TestPrefixOperatorStaticErrorOnSecondChild(t *testing.T) {
	gs := newGS()
	op := newOp(t, gs, "eval-not", newLiteral(t, gs, "a"))

	op.AddStatement(newLiteral(t, gs, "b"), "")
	requireError(t, gs, "eval-not must have exactly one evaluator substatement.")
}

func TestTernaryStaticErrorOnFourthChild(t *testing.T) {
	gs := newGS()
	op := newOp(t, gs, "eval-ternary",
		newLiteral(t, gs, "1"), newLiteral(t, gs, "a"), newLiteral(t, gs, "b"))

	op.AddStatement(newLiteral(t, gs, "c"), "")
	requireError(t, gs, "eval-ternary must have exactly three evaluator substatements.")
}

func TestOperatorStaticErrorOnNonEvaluatorChild(t *testing.T) {
	for _, name := range []string{"eval-plus", "eval-not", "eval-ternary"} {
		gs := newGS()
		op := statement.Create(name, 1, nil, gs)

		n := &fakeNonEvaluator{}
		n.Init(1, gs.Errors, n)
		op.AddStatement(n, "")

		requireError(t, gs, `Element "fake-non-evaluator" cannot be subelement of element "`+name+`".`)
	}
}

func TestOperatorsRejectUnknownAttributes(t *testing.T) {
	gs := newGS()
	statement.Create("eval-plus", 1, map[string]string{"op": "=="}, gs)
	requireError(t, gs, `Unknown attribute "op" for element "eval-plus".`)
}

// requireError fails unless want is among the recorded static errors.
func requireError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			return
		}
	}
	t.Fatalf("expected static error %q, got %v", want, gs.Errors.StaticErrors())
}

// fakeNonEvaluator is a statement.Statement that does not implement Evaluator,
// used to exercise the operators' AddStatement type rejection.
type fakeNonEvaluator struct {
	statement.Base
}

func (f *fakeNonEvaluator) Name() string                   { return "fake-non-evaluator" }
func (f *fakeNonEvaluator) ResultName() string             { return "_" }
func (f *fakeNonEvaluator) Execute(rman *resource.Manager) {}
