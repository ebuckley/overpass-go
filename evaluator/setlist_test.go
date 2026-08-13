package evaluator

import "testing"

// lrs2 evaluates one two-argument set-list operator over two literals.
func lrs2(t *testing.T, name, first, second string) string {
	t.Helper()
	gs := newGS()
	op := newOp(t, gs, name, newLiteral(t, gs, first), newLiteral(t, gs, second))
	return op.EvalString(newRman(gs), nil)
}

// lrs1 evaluates one one-argument set-list operator over a literal.
func lrs1(t *testing.T, name, rhs string) string {
	t.Helper()
	gs := newGS()
	op := newOp(t, gs, name, newLiteral(t, gs, rhs))
	return op.EvalString(newRman(gs), nil)
}

func TestLrsIn(t *testing.T) {
	cases := []struct{ first, second, want string }{
		{"a", "a;b;c", "1"},
		{"c", "a;b;c", "1"},
		{"d", "a;b;c", "0"},
		{"a", "a", "1"},
		// An empty list is "0" before anything is compared, so an empty
		// needle in an empty haystack is not found.
		{"", "", "0"},
		// Trailing space alone is trimmed away, so this matches.
		{"b", "a;b ;c", "1"},
		// Leading space *and* trailing space is not: trim's off-by-one keeps
		// the trailing space, so " b " stays "b " and does not match "b".
		// See TestLrsTrimKeepsTrailingSpaceAfterLeadingSpace.
		{"b", "a; b ;c", "0"},
	}
	for _, c := range cases {
		if got := lrs2(t, "eval-lrs-in", c.first, c.second); got != c.want {
			t.Errorf("lrs_in(%q, %q) = %q, want %q", c.first, c.second, got, c.want)
		}
	}
}

func TestLrsIsect(t *testing.T) {
	cases := []struct{ first, second, want string }{
		{"a;b;c", "b;c;d", "b;c"},
		{"a", "b", ""},
		{"a;a;b", "b;a", "a;b"},
		{"", "a;b", ""},
	}
	for _, c := range cases {
		if got := lrs2(t, "eval-lrs-isect", c.first, c.second); got != c.want {
			t.Errorf("lrs_isect(%q, %q) = %q, want %q", c.first, c.second, got, c.want)
		}
	}
}

func TestLrsUnion(t *testing.T) {
	cases := []struct{ first, second, want string }{
		{"a;b", "b;c", "a;b;c"},
		{"c;a", "b", "a;b;c"},
		{"", "a", "a"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := lrs2(t, "eval-lrs-union", c.first, c.second); got != c.want {
			t.Errorf("lrs_union(%q, %q) = %q, want %q", c.first, c.second, got, c.want)
		}
	}
}

// TestLrsMaxAndMin pins the type ladder, which starts on the integer rung: a
// list of integers gives an integer, one non-integer number moves it to the
// double rung, and one entry that is no number at all moves it to the string
// rung.
func TestLrsMaxAndMin(t *testing.T) {
	cases := []struct{ rhs, max, min string }{
		{"1;2;10", "10", "1"},
		{"1;2.5;10", "10", "1"},
		{"1;two;10", "two", "1"},
		{"", "", ""},
		{"5", "5", "5"},
	}
	for _, c := range cases {
		if got := lrs1(t, "eval-lrs-max", c.rhs); got != c.max {
			t.Errorf("lrs_max(%q) = %q, want %q", c.rhs, got, c.max)
		}
		if got := lrs1(t, "eval-lrs-min", c.rhs); got != c.min {
			t.Errorf("lrs_min(%q) = %q, want %q", c.rhs, got, c.min)
		}
	}
}

// TestLrsTrimKeepsTrailingSpaceAfterLeadingSpace pins the C++'s off-by-one in
// trim (set_list_operators.cc:23-38), which is a real difference in answers
// and not a curiosity: it takes `to+1` characters where it means `to-from+1`,
// so trailing whitespace survives whenever there was leading whitespace to
// skip.
func TestLrsTrimKeepsTrailingSpaceAfterLeadingSpace(t *testing.T) {
	if got := lrsTrim("a  "); got != "a" {
		t.Errorf("lrsTrim(%q) = %q, want %q", "a  ", got, "a")
	}
	if got := lrsTrim("  a  "); got != "a  " {
		t.Errorf("lrsTrim(%q) = %q, want %q — the C++ keeps the trailing space here",
			"  a  ", got, "a  ")
	}
	// An empty or all-whitespace entry trims to a single space, not to "".
	if got := lrsTrim("   "); got != " " {
		t.Errorf("lrsTrim(%q) = %q, want a single space", "   ", got)
	}
	if got := lrsTrim(""); got != " " {
		t.Errorf("lrsTrim(%q) = %q, want a single space", "", got)
	}
}
