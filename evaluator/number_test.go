package evaluator

import (
	"math"
	"testing"
)

// Every expectation in this file was taken from running the equivalent C
// program (strtoll/strtod at base 0, and an ostringstream at
// setprecision(14)) rather than from reading the standard, since the cases
// that matter here are exactly the ones where Go's strconv and C's library
// disagree.

func TestTryInt64MatchesCppStrtollBase0(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"5", 5, true},
		{"+5", 5, true},
		{"-5", -5, true},
		{"0", 0, true},
		{"-0", 0, true},

		// Base 0 picks the base from the prefix, which is why "0x10" and
		// "010" do not compare as themselves. Preserved, not tidied.
		{"0x10", 16, true},
		{"0X1F", 31, true},
		{"010", 8, true},
		// glibc's strtoll takes "0b" as a GNU extension, and so does Go.
		{"0b101", 5, true},
		{"0B101", 5, true},
		// "0o" is a Go-only prefix; C parses the 0 and stops at the 'o'.
		{"0o17", 0, false},
		// C has no digit separators.
		{"1_000", 0, false},

		// strtoll skips leading whitespace but must have consumed the whole
		// string, so trailing whitespace fails.
		{" 5", 5, true},
		{"\t\n 7", 7, true},
		{"5 ", 0, false},

		{"", 0, false},
		{".5", 0, false},
		{"5.", 0, false},
		{"1e2", 0, false},
		{"abc", 0, false},
		{"1,5", 0, false},
		{"08", 0, false}, // 8 is not an octal digit
		{"0b", 0, false},
		{"--5", 0, false},

		// try_int64 never looks at errno, so an out-of-range literal is a
		// success carrying strtoll's clamped value.
		{"99999999999999999999", math.MaxInt64, true},
		{"-99999999999999999999", math.MinInt64, true},
	}

	for _, c := range cases {
		got, ok := tryInt64(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("tryInt64(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestTryDoubleMatchesCppStrtod(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"5", 5, true},
		{".5", 0.5, true},
		{"5.", 5, true},
		{"1e2", 100, true},
		{"010", 10, true}, // decimal here: strtod has no octal
		{"08", 8, true},
		{"-0", math.Copysign(0, -1), true},

		// C99 strtod reads a hex significand with no binary exponent; Go's
		// ParseFloat needs the 'p', which tryDouble supplies.
		{"0x10", 16, true},
		{"0X1F", 31, true},
		{"0x1F.8", 31.5, true},
		{"0x1p-2", 0.25, true},
		{"0x", 0, false},

		{" 5", 5, true},
		{"5 ", 0, false},
		{"1_000", 0, false},
		{"", 0, false},
		{"abc", 0, false},
		{"1,5", 0, false},
		{"1e", 0, false},
		// strtod has no binary prefix, unlike strtoll.
		{"0b101", 0, false},

		{"inf", math.Inf(1), true},
		{"-inf", math.Inf(-1), true},
		{"infinity", math.Inf(1), true},
		// Out of range is a success too: C++ ignores errno here as well.
		{"1e999", math.Inf(1), true},
	}

	for _, c := range cases {
		got, ok := tryDouble(c.in)
		switch {
		case ok != c.ok:
			t.Errorf("tryDouble(%q) ok = %v; want %v", c.in, ok, c.ok)
		case ok && got != c.want:
			t.Errorf("tryDouble(%q) = %v; want %v", c.in, got, c.want)
		case ok && c.want == 0 && math.Signbit(got) != math.Signbit(c.want):
			t.Errorf("tryDouble(%q) = %v; want %v (sign differs)", c.in, got, c.want)
		}
	}

	if got, ok := tryDouble("nan"); !ok || !math.IsNaN(got) {
		t.Errorf(`tryDouble("nan") = %v, %v; want NaN, true`, got, ok)
	}
}

func TestStringRepresentsBooleanTrue(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"0", false},
		{"0.0", false},
		{"-0", false},
		{"0x0", false},
		// Falsy because strtod skips leading whitespace and reads a zero —
		// the divergence statements/ifelse had while it used ParseFloat.
		{" 0", false},

		{"1", true},
		{"-1", true},
		{"0.1", true},
		// A non-numeric string is truthy, which is why "abc" branches an
		// `if` the same way "1" does.
		{"abc", true},
		{"0 ", true}, // not fully consumed, so not a number, so non-empty wins
		{"nan", true},
	}

	for _, c := range cases {
		if got := StringRepresentsBooleanTrue(c.in); got != c.want {
			t.Errorf("StringRepresentsBooleanTrue(%q) = %v; want %v", c.in, got, c.want)
		}
	}
}

func TestToStringMatchesCppSetPrecision14(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0.5, "0.5"},
		{1, "1"},
		{3, "3"},
		{100, "100"},
		{0.1, "0.1"},
		{1234.5678, "1234.5678"},
		{1.0 / 3.0, "0.33333333333333"},
		{99999999999999.0, "99999999999999"},
		{1e14, "1e+14"},
		{123456789012345.0, "1.2345678901234e+14"},
		{1e15, "1e+15"},
		{1e20, "1e+20"},
		{1e-5, "1e-05"},
		{2.5e-7, "2.5e-07"},
		{math.Copysign(0, -1), "-0"},

		// C spellings, not Go's "+Inf"/"NaN". Reachable: 1e999+0 is +Inf and
		// 0/0 is NaN, and both go through to_string.
		{math.Inf(1), "inf"},
		{math.Inf(-1), "-inf"},
	}

	for _, c := range cases {
		if got := toString(c.in); got != c.want {
			t.Errorf("toString(%v) = %q; want %q", c.in, got, c.want)
		}
	}

	if got := toString(math.NaN()); got != "nan" {
		t.Errorf("toString(NaN) = %q; want %q", got, "nan")
	}
	// glibc prints the sign bit of the NaN the hardware produced, so a
	// negative NaN is "-nan" there and here.
	if got := toString(math.Copysign(math.NaN(), -1)); got != "-nan" {
		t.Errorf("toString(-NaN) = %q; want %q", got, "-nan")
	}
}

func TestInt64ToString(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0"},
		{-1, "-1"},
		{math.MaxInt64, "9223372036854775807"},
		{math.MinInt64, "-9223372036854775808"},
	}
	for _, c := range cases {
		if got := int64ToString(c.in); got != c.want {
			t.Errorf("int64ToString(%d) = %q; want %q", c.in, got, c.want)
		}
	}
}
