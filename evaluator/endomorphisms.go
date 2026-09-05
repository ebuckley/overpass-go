// This file ports string_endomorphisms.h/.cc: the six single-argument function
// evaluators that transform one string into another — number(), is_number(),
// suffix(), abs(), date() and is_date(). They are "endomorphisms" in the C++'s
// own terminology because they map the string type to itself.
//
// Same shape as operators.go and properties.go: one struct driven by a table,
// with every C++ statement name registered against it. The C++ base class
// (Evaluator_Unary_Function, unary_functions.h/.cc) supplies their shared
// one-evaluator-child structure, which is the same structure PrefixOperator
// already has — so this reuses PrefixOperator rather than duplicating it, and
// the only thing per function is its process().
//
// The neighbouring files are ported too, since Phase 16b: the geometry
// endomorphisms (geometry_endomorphisms.h — center(), trace() and hull()) are
// in geometry.go, together with geom() and length(), and the lrs_* family of
// set_list_operators.h is in setlist.go. Those three files share this one's
// shape and its maker, and differ only in what a "process" is.

package evaluator

import (
	"math"

	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	for name, def := range endomorphismDefs {
		statement.Register(name, newPrefixOperator(name, def))
	}
}

// endomorphismDefs maps each C++ statement name to its QL function name and
// semantics. Unlike the prefix operators these are spelled `name(arg)` rather
// than as an operator token, so the "token" field holds the function name — the
// two are used for different registries and never collide.
var endomorphismDefs = map[string]operatorDef{
	"eval-number":    {"number", func(_, rhs string) string { return processNumber(rhs) }},
	"eval-is-number": {"is_number", func(_, rhs string) string { return processIsNumber(rhs) }},
	"eval-suffix":    {"suffix", func(_, rhs string) string { return doubleSuffix(rhs) }},
	"eval-abs":       {"abs", func(_, rhs string) string { return processAbs(rhs) }},
	"eval-date":      {"date", func(_, rhs string) string { return processDate(rhs, false) }},
	"eval-is-date":   {"is_date", func(_, rhs string) string { return processDate(rhs, true) }},
}

// processNumber ports Evaluator_Number::process (string_endomorphisms.cc:28-39):
// the integer value if the whole string is one, else the value of its leading
// numeric prefix, else "NaN". Note the asymmetry, which is the C++'s: the
// integer rung requires the *whole* string, the floating rung only a prefix, so
// "5km" is 5 while "5" is 5 by the first rung.
func processNumber(rhs string) string {
	if v, ok := tryInt64(rhs); ok {
		return int64ToString(v)
	}
	if v, ok := tryStartsWithDouble(rhs); ok {
		return toString(v)
	}
	return "NaN"
}

// processIsNumber ports Evaluator_Is_Num::process (string_endomorphisms.cc:
// 49-60). Because it uses the same prefix rule, "5km" *is* a number to this
// function — worth knowing, since it is not the same question tryDouble asks.
func processIsNumber(rhs string) string {
	if _, ok := tryInt64(rhs); ok {
		return "1"
	}
	if _, ok := tryStartsWithDouble(rhs); ok {
		return "1"
	}
	return "0"
}

// processAbs ports Evaluator_Abs::process (string_endomorphisms.cc:83-94).
func processAbs(rhs string) string {
	if v, ok := tryInt64(rhs); ok {
		// std::abs of the most negative int64 is undefined in C++ and wraps to
		// itself in practice; Go's negation does the same, so no special case.
		if v < 0 {
			v = -v
		}
		return int64ToString(v)
	}
	if v, ok := tryStartsWithDouble(rhs); ok {
		return toString(math.Abs(v))
	}
	return "NaN"
}

// processDate ports Evaluator_Date::process (string_endomorphisms.cc:104-167)
// and, with isCheck, Evaluator_Is_Date::process (178-241) — the two walk exactly
// the same scan and differ only in what they return.
//
// The scan is deliberately lenient: it reads up to six unsigned integers,
// skipping any run of non-digits between them, so "2020-01-02T03:04:05Z",
// "2020/01/02 03:04:05" and "2020 1 2" all parse. A field left unreached stays
// 0, which is why a bare "2020" is a valid date.
//
// The value date() returns is not a timestamp but the C++'s own packed
// fraction — year + month/16 + day/512 + hour/16384 + minute/1048576 +
// second/67108864 — preserved verbatim, oddities and all. It is monotonic in the
// date, which is all the comparison operators need of it.
//
// "NaD" ("not a date") is the invalid answer, and like is_closed()'s "NaW" it is
// a non-empty non-numeric string and therefore truthy.
func processDate(rhs string, isCheck bool) string {
	pos := 0
	readField := func() uint64 {
		for pos < len(rhs) && !isDecimalDigit(rhs[pos]) {
			pos++
		}
		var v uint64
		for pos < len(rhs) && isDecimalDigit(rhs[pos]) {
			v = 10*v + uint64(rhs[pos]-'0')
			pos++
		}
		return v
	}

	year := readField()
	month := readField()
	day := readField()
	hour := readField()
	minute := readField()
	second := readField()

	// Note the bounds: a year under 1000 is invalid, and second may be 60 (a
	// leap second) but not 61.
	if year < 1000 || month > 12 || day > 31 || hour > 23 || minute > 59 || second > 60 {
		if isCheck {
			return "0"
		}
		return "NaD"
	}
	if isCheck {
		return "1"
	}

	packed := float64(year) +
		float64(month)/16 +
		float64(day)/(16*32) +
		float64(hour)/(16*32*32) +
		float64(minute)/(16*32*32*64) +
		float64(second)/(16*32*32*64*64)
	return toString(packed)
}

// Compile-time guard that the endomorphism and operator tables never register
// the same statement name, since both go through newPrefixOperator.
var _ = func() struct{} {
	for name := range endomorphismDefs {
		if _, clash := prefixOperatorDefs[name]; clash {
			panic("evaluator: " + name + " registered as both an operator and an endomorphism")
		}
		if _, clash := pairOperatorDefs[name]; clash {
			panic("evaluator: " + name + " registered as both an operator and an endomorphism")
		}
	}
	return struct{}{}
}()
