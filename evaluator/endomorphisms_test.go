package evaluator

import (
	"math"
	"testing"
)

// evalEndom builds `name(arg)` and evaluates it.
func evalEndom(t *testing.T, name, arg string) string {
	t.Helper()
	gs := newGS()
	op := newOp(t, gs, name, newLiteral(t, gs, arg))
	return op.EvalString(newRman(gs), nil)
}

// The C++ helpers these are built on were checked against a compiled C program,
// as in number_test.go; the prefix rule is where they differ from tryDouble.
func TestTryStartsWithDoubleTakesALeadingPrefix(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"5 apples", 5, true},
		{"-3.5km", -3.5, true},
		{"1e5x", 100000, true},
		{"0x10z", 16, true},
		{".5", 0.5, true},
		{"5.", 5, true},
		{"  7  m", 7, true},

		// An exponent marker with no digits is not consumed: strtod backs off
		// and reads just the 1.
		{"1e", 1, true},
		{"5e+", 5, true},
		// "0x" is not a hex number, so strtod reads the leading 0 instead.
		{"0x", 0, true},

		// Unlike tryDouble, a range error is a failure here.
		{"1e999", 0, false},

		{".", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}

	for _, c := range cases {
		got, ok := tryStartsWithDouble(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("tryStartsWithDouble(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}

	if got, ok := tryStartsWithDouble("inf!"); !ok || !math.IsInf(got, 1) {
		t.Errorf(`tryStartsWithDouble("inf!") = %v, %v; want +Inf, true`, got, ok)
	}
	if got, ok := tryStartsWithDouble("nanq"); !ok || !math.IsNaN(got) {
		t.Errorf(`tryStartsWithDouble("nanq") = %v, %v; want NaN, true`, got, ok)
	}
}

func TestDoubleSuffix(t *testing.T) {
	cases := []struct{ in, want string }{
		{"5 apples", "apples"},
		{"-3.5km", "km"},
		{"  7  m", "m"},
		{"1e5x", "x"},
		{"0x10z", "z"},
		{"1e", "e"},   // the unconsumed exponent marker becomes the suffix
		{"5e+", "e+"}, // and so does its sign
		{"0x", "x"},
		{"5.", ""},
		{"5", ""},
		// No leading number at all means no suffix, not the whole string.
		{"abc", ""},
		{"", ""},
		// An out-of-range number has no suffix either, since the C++ checks
		// errno before looking for one.
		{"1e999km", ""},
	}

	for _, c := range cases {
		if got := doubleSuffix(c.in); got != c.want {
			t.Errorf("doubleSuffix(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

func TestNumberAndIsNumber(t *testing.T) {
	cases := []struct {
		in, wantNumber, wantIsNumber string
	}{
		{"5", "5", "1"},
		{"-5", "-5", "1"},
		{"2.5", "2.5", "1"},
		// The prefix rule: "5km" is a number to both, unlike to tryDouble.
		{"5km", "5", "1"},
		{"-3.5km", "-3.5", "1"},
		{"abc", "NaN", "0"},
		{"", "NaN", "0"},
		// Base 0 again: the integer rung reads hex and octal.
		{"0x10", "16", "1"},
		{"010", "8", "1"},
	}

	for _, c := range cases {
		if got := evalEndom(t, "eval-number", c.in); got != c.wantNumber {
			t.Errorf("number(%q) = %q; want %q", c.in, got, c.wantNumber)
		}
		if got := evalEndom(t, "eval-is-number", c.in); got != c.wantIsNumber {
			t.Errorf("is_number(%q) = %q; want %q", c.in, got, c.wantIsNumber)
		}
	}
}

func TestSuffix(t *testing.T) {
	cases := []struct{ in, want string }{
		{"30 mph", "mph"},
		{"3.5km", "km"},
		{"5", ""},
		{"abc", ""},
	}
	for _, c := range cases {
		if got := evalEndom(t, "eval-suffix", c.in); got != c.want {
			t.Errorf("suffix(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

func TestAbs(t *testing.T) {
	cases := []struct{ in, want string }{
		{"5", "5"},
		{"-5", "5"},
		{"-2.5", "2.5"},
		{"-3.5km", "3.5"},
		{"abc", "NaN"},
	}
	for _, c := range cases {
		if got := evalEndom(t, "eval-abs", c.in); got != c.want {
			t.Errorf("abs(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

// date() returns the C++'s own packed fraction, not a timestamp. The exact
// numbers are pinned because they are what the comparison operators see.
func TestDate(t *testing.T) {
	// The expected values come from running the C++ formula at its own
	// setprecision(14), not from re-deriving them here.
	cases := []struct{ in, want, why string }{
		{"2020", "2020", "a bare year is valid, with every other field 0"},
		{"2020-01-01", "2020.064453125", "month 1, day 1"},
		{"2020-01-02T03:04:05Z", "2020.0665932447", "the full form"},
		// The scan skips any run of non-digits between fields, so the
		// separators do not matter.
		{"2020/01/02 03:04:05", "2020.0665932447", "different separators, same value"},
		{"2020-06-15", "2020.404296875", ""},

		{"999", "NaD", "a year under 1000 is invalid"},
		{"2020-13", "NaD", "month 13"},
		{"2020-01-32", "NaD", "day 32"},
		{"2020-01-01T24", "NaD", "hour 24"},
		{"abc", "NaD", "no digits at all, so year 0"},
	}

	for _, c := range cases {
		if got := evalEndom(t, "eval-date", c.in); got != c.want {
			t.Errorf("date(%q) = %q; want %q (%s)", c.in, got, c.want, c.why)
		}
	}

	// Ordering is the property date() exists for.
	earlier := evalEndom(t, "eval-date", "2020-01-01")
	later := evalEndom(t, "eval-date", "2020-06-15")
	if processLess(earlier, later) != "1" {
		t.Errorf("date(2020-01-01)=%q must sort before date(2020-06-15)=%q", earlier, later)
	}

	// "NaD" is truthy, exactly like is_closed()'s "NaW".
	if !StringRepresentsBooleanTrue("NaD") {
		t.Error(`"NaD" must be truthy`)
	}
}

func TestIsDate(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2020", "1"},
		{"2020-01-02T03:04:05Z", "1"},
		{"2020-01-01T23:59:60", "1"}, // second 60 is a leap second, and valid
		{"999", "0"},
		{"2020-13", "0"},
		{"2020-01-01T23:59:61", "0"},
		{"abc", "0"},
	}
	for _, c := range cases {
		if got := evalEndom(t, "eval-is-date", c.in); got != c.want {
			t.Errorf("is_date(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}
