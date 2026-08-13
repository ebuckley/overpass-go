// This file ports the string/number/boolean coercion helpers of
// src/overpass_api/data/utils.h (lines 46-127). Every evaluator in the C++
// engine passes strings around and coerces them on demand, so these four
// functions are the whole of its type system — get them wrong and every
// comparison and arithmetic operator built on them is wrong in the same way.
//
// The C++ versions delegate to strtoll/strtod/ostringstream. Go's strconv is
// close but not identical, so each function below is a deliberate port rather
// than a one-line delegation; every divergence handled is named at the spot,
// and each was confirmed against a compiled C program rather than assumed.

package evaluator

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// cSpace is the set of characters C's isspace accepts, which strtoll and
// strtod both skip before the number. Go's strconv parsers reject leading
// whitespace outright, so tryInt64/tryDouble must trim it first: C++'s
// try_double(" 5") succeeds, and code such as if.cc's evals_to_true depends
// on that.
const cSpace = " \t\n\v\f\r"

// tryInt64 ports try_int64 (utils.h:110-119): strtoll with base 0, accepted
// only if it consumed the whole string.
//
// Base 0 means the prefix picks the base, so this is the reason "0x10" and
// "010" compare as 16 and 8 rather than as themselves — preserved, not
// tidied. Three Go/C divergences are corrected here:
//
//   - Go accepts '_' digit separators when base is 0 ("1_000"); C does not.
//   - Go accepts the "0o" octal prefix; C recognizes only a bare leading 0.
//     ("0b" binary is *not* excluded: glibc's strtoll accepts it as a GNU
//     extension, so Go and the real engine already agree there.)
//   - C++ ignores errno, so an out-of-range literal still "succeeds" with
//     strtoll's clamped LLONG_MAX/LLONG_MIN. Go reports ErrRange but returns
//     the same clamped value, so ErrRange is treated as success to match.
func tryInt64(input string) (int64, bool) {
	if input == "" {
		return 0, false
	}
	s := strings.TrimLeft(input, cSpace)
	if strings.ContainsRune(s, '_') {
		return 0, false
	}
	if hasBasePrefix(s, 'o') {
		return 0, false
	}

	v, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return v, true
		}
		return 0, false
	}
	return v, true
}

// tryDouble ports try_double (utils.h:64-75): strtod, accepted only if it
// consumed the whole string. Divergences corrected, as in tryInt64:
//
//   - Go accepts '_' digit separators; C does not.
//   - C99 strtod reads a hex significand with no binary exponent ("0x10" is
//     16.0, "0x1F.8" is 31.5); Go's ParseFloat requires the 'p' exponent, so
//     an implied "p0" is appended.
//   - ErrRange is success: "1e999" is +Inf in both, since C++ ignores errno.
//
// Not handled: C99's nan(n-char-sequence) spelling, which Go rejects. No
// input reaching an evaluator in this rewrite can produce it.
func tryDouble(input string) (float64, bool) {
	if input == "" {
		return 0, false
	}
	s := strings.TrimLeft(input, cSpace)
	if strings.ContainsRune(s, '_') {
		return 0, false
	}
	s = addImpliedHexExponent(s)

	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return v, true
		}
		return 0, false
	}
	return v, true
}

// hasBasePrefix reports whether s, after an optional sign, starts with a
// "0<letter>" base prefix naming letter (compared case-insensitively).
func hasBasePrefix(s string, letter byte) bool {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "+"), "-")
	if len(s) < 2 || s[0] != '0' {
		return false
	}
	return s[1]|0x20 == letter
}

// addImpliedHexExponent appends "p0" to a hex-significand float that has no
// binary exponent, so that Go's ParseFloat accepts what C's strtod already
// does. A string that is not hex-prefixed, or that already carries a p
// exponent, is returned unchanged.
func addImpliedHexExponent(s string) string {
	if !hasBasePrefix(s, 'x') {
		return s
	}
	if strings.ContainsAny(s, "pP") {
		return s
	}
	return s + "p0"
}

// tryStartsWithDouble ports try_starts_with_double (utils.h:77-86): strtod
// again, but accepted when it consumed a nonempty *prefix* rather than the
// whole string — and, unlike try_double, rejected when errno is set. So
// "5 apples" is 5 here and not a number to tryDouble, while "1e999" is a number
// to tryDouble (as +Inf) and not one here (ERANGE).
//
// The prefix has to be found before parsing, which is why this needs
// scanFloatPrefix rather than a loop over shortening candidates: the range
// check applies to what strtod actually consumed, so backing off to a shorter
// prefix that happens to be in range would answer 1e99 for "1e999".
func tryStartsWithDouble(input string) (float64, bool) {
	if input == "" {
		return 0, false
	}
	s := strings.TrimLeft(input, cSpace)

	n := scanFloatPrefix(s)
	if n == 0 {
		return 0, false
	}

	v, err := strconv.ParseFloat(addImpliedHexExponent(s[:n]), 64)
	if err != nil {
		// Includes ErrRange, which this function rejects.
		return 0, false
	}
	return v, true
}

// doubleSuffix ports double_suffix (utils.h:88-106): whatever follows the
// leading number, with any whitespace between the two skipped. A string that
// does not start with a number at all has no suffix, and gives "".
func doubleSuffix(input string) string {
	if input == "" {
		return ""
	}
	s := strings.TrimLeft(input, cSpace)

	n := scanFloatPrefix(s)
	if n == 0 {
		return ""
	}
	// The C++ checks errno here too, so an out-of-range number has no suffix.
	if _, err := strconv.ParseFloat(addImpliedHexExponent(s[:n]), 64); err != nil {
		return ""
	}

	return strings.TrimLeft(s[n:], cSpace)
}

// scanFloatPrefix returns the length of the longest prefix of s that strtod
// would consume as a number, or 0 if there is none. s must already have had its
// leading whitespace trimmed.
//
// This mirrors strtod's grammar rather than Go's: no digit separators (C has
// none), a hex significand needs no binary exponent, and an exponent marker
// with no digits after it is not consumed — strtod backs off, so "1e" is the
// number 1 followed by the suffix "e".
func scanFloatPrefix(s string) int {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}

	// The named forms strtod accepts, case-insensitively.
	for _, word := range []string{"infinity", "inf", "nan"} {
		if len(s) >= i+len(word) && strings.EqualFold(s[i:i+len(word)], word) {
			return i + len(word)
		}
	}

	// A "0x" prefix only starts a hex number when a hex digit actually
	// follows it. Otherwise strtod backs off and reads the leading "0" as a
	// decimal number, leaving the "x" to the suffix — verified against strtod,
	// which answers 0 with suffix "x" for "0x".
	digit := isDecimalDigit
	expMarker := "eE"
	if len(s) > i+1 && s[i] == '0' && (s[i+1]|0x20) == 'x' && hasHexMantissa(s[i+2:]) {
		i += 2
		digit = isHexDigit
		expMarker = "pP"
	}

	mantissaStart := i
	for i < len(s) && digit(s[i]) {
		i++
	}
	sawDigits := i > mantissaStart
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && digit(s[i]) {
			i++
			sawDigits = true
		}
	}
	// A mantissa with no digits at all is not a number — "." and "+" included.
	if !sawDigits {
		return 0
	}

	// An exponent counts only when it has at least one digit; otherwise the
	// marker (and any sign after it) is left to the suffix.
	if i < len(s) && strings.IndexByte(expMarker, s[i]) >= 0 {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDecimalDigit(s[j]) {
			for j < len(s) && isDecimalDigit(s[j]) {
				j++
			}
			i = j
		}
	}

	return i
}

// hasHexMantissa reports whether s starts with a hex significand, i.e. a hex
// digit or a "." followed by one.
func hasHexMantissa(s string) bool {
	if len(s) > 0 && isHexDigit(s[0]) {
		return true
	}
	return len(s) > 1 && s[0] == '.' && isHexDigit(s[1])
}

func isDecimalDigit(b byte) bool { return b >= '0' && b <= '9' }

func isHexDigit(b byte) bool {
	return isDecimalDigit(b) || (b|0x20 >= 'a' && b|0x20 <= 'f')
}

// StringRepresentsBooleanTrue ports string_represents_boolean_true
// (utils.h:124-129): a string that parses fully as a number is true when that
// number is nonzero, and any other string is true when it is non-empty. So
// "", "0", "0.0" and "0x0" are false, and "abc" is true.
//
// if.cc:63-69's evals_to_true spells the same truth table out inline instead
// of calling this; statements/ifelse routes through this function, which is
// how it inherits the strtod-compatible number rule (" 0" is falsy) that a
// bare strconv.ParseFloat would get wrong.
func StringRepresentsBooleanTrue(val string) bool {
	if d, ok := tryDouble(val); ok {
		return d != 0
	}
	return val != ""
}

// toString ports to_string<double> (utils.h:46-51): an ostringstream at
// setprecision(14) in the default float format, which is "%.14g" — matched
// exactly by Go's 'g' format at precision 14 for every finite value.
//
// The non-finite spellings are C's, not Go's: "inf"/"-inf" rather than
// "+Inf"/"-Inf", and "nan"/"-nan" rather than "NaN". These are reachable —
// `1e999 + 0` is +Inf and `0/0` is NaN — and the sign on NaN is glibc
// printing the sign bit of whatever NaN the hardware produced, which Go's
// math.Signbit reports identically for the same operation.
func toString(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	case math.IsNaN(v):
		if math.Signbit(v) {
			return "-nan"
		}
		return "nan"
	}
	return strconv.FormatFloat(v, 'g', 14, 64)
}

// int64ToString ports to_string<int64>, which needs none of toString's
// special cases.
func int64ToString(v int64) string { return strconv.FormatInt(v, 10) }

// fixedToString ports fixed_to_string (data/utils.h:55-61): std::fixed with
// setprecision(precision), which is Go's 'f' format at the same precision.
func fixedToString(v float64, precision int) string {
	return strconv.FormatFloat(v, 'f', precision, 64)
}
