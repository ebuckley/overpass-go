// This file ports set_list_operators.h/.cc: the five functions that read a
// tag value as a semicolon-separated *set* of values — lrs_in, lrs_isect,
// lrs_union, lrs_max and lrs_min. They are not geometry, despite arriving
// with it in Phase 16b; they are here because 16a's handoff listed them
// beside `length` as the last of the unported evaluator files.
//
// The order of the entries does not matter to any of them: every function
// either sorts its input or asks a question that does not depend on order.
//
// The shape is operators.go's again — the binary three reuse PairOperator and
// the unary two reuse PrefixOperator, since a set-list operator is a
// two-string or one-string function with nothing else to it.
//
// One C++ quirk is preserved and is worth knowing, because it changes
// answers. `trim` (set_list_operators.cc:23-38) removes the leading
// whitespace correctly, then takes `to+1` characters from there — where
// `to-from+1` is the count it means. When there is no leading whitespace the
// two agree; when there is, it takes too many characters, and std::string
// clamps the count at the end of the string, so the trailing whitespace
// survives. " a " therefore trims to "a " and not to "a".

package evaluator

import (
	"math"
	"sort"
	"strings"

	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	for name, def := range binarySetListDefs {
		statement.Register(name, newPairOperator(name, def))
	}
	for name, def := range unarySetListDefs {
		statement.Register(name, newPrefixOperator(name, def))
	}
}

// binarySetListDefs maps each C++ statement name to its function name and
// semantics, for the three that take two arguments.
var binarySetListDefs = map[string]operatorDef{
	"eval-lrs-in":    {"lrs_in", processLrsIn},
	"eval-lrs-isect": {"lrs_isect", processLrsIsect},
	"eval-lrs-union": {"lrs_union", processLrsUnion},
}

// unarySetListDefs maps the two that take one argument. The signature is
// PrefixOperator's, so the left operand is unused.
var unarySetListDefs = map[string]operatorDef{
	"eval-lrs-max": {"lrs_max", func(_, rhs string) string { return processLrsExtremum(rhs, true) }},
	"eval-lrs-min": {"lrs_min", func(_, rhs string) string { return processLrsExtremum(rhs, false) }},
}

// lrsTrim ports trim (set_list_operators.cc:23-38), the off-by-one included —
// see the file doc comment. A string of nothing but whitespace, and the empty
// string, both trim to a single space.
func lrsTrim(input string) string {
	from := 0
	for from < len(input) && isASCIISpace(input[from]) {
		from++
	}
	if from == len(input) {
		return " "
	}

	to := len(input) - 1
	for isASCIISpace(input[to]) {
		to--
	}

	end := from + to + 1
	if end > len(input) {
		end = len(input)
	}
	return input[from:end]
}

// isASCIISpace is what the C++ isspace() answers for the default locale.
func isASCIISpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// lrsFields splits a list at its semicolons and trims each entry. It is the
// loop that lrs_in and lrs_max/lrs_min spell inline; the empty string gives
// one entry, " ", not zero, because the loop always trims the tail.
func lrsFields(lrs string) []string {
	var result []string
	from := 0
	for from < len(lrs) {
		to := strings.IndexByte(lrs[from:], ';')
		if to < 0 {
			break
		}
		result = append(result, lrsTrim(lrs[from:from+to]))
		from += to + 1
	}
	return append(result, lrsTrim(lrs[from:]))
}

// lrsMembers ports members (set_list_operators.cc:41-64): the trimmed entries,
// sorted, without repetitions. The empty string gives no entries at all,
// which is the one place the C++ tests for it separately.
func lrsMembers(lrs string) []string {
	if lrs == "" {
		return nil
	}
	result := lrsFields(lrs)
	sort.Strings(result)

	out := result[:0]
	for i, v := range result {
		if i == 0 || v != result[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// processLrsIn ports Evaluator_Lrs_In::process (set_list_operators.cc:73-99).
// An empty second argument is "0" before anything is compared, which is why
// lrs_in("", "") is "0" and not "1".
func processLrsIn(first, second string) string {
	if second == "" {
		return "0"
	}
	trimmed := lrsTrim(first)
	for _, member := range lrsFields(second) {
		if member == trimmed {
			return "1"
		}
	}
	return "0"
}

// processLrsIsect ports Evaluator_Lrs_Isect::process (108-127): the entries
// both lists have, joined again with ";".
func processLrsIsect(first, second string) string {
	lhs, rhs := lrsMembers(first), lrsMembers(second)
	var result []string
	i, j := 0, 0
	for i < len(lhs) && j < len(rhs) {
		switch {
		case lhs[i] < rhs[j]:
			i++
		case rhs[j] < lhs[i]:
			j++
		default:
			result = append(result, lhs[i])
			i++
			j++
		}
	}
	return strings.Join(result, ";")
}

// processLrsUnion ports Evaluator_Lrs_Union::process (136-155).
func processLrsUnion(first, second string) string {
	merged := append(lrsMembers(first), lrsMembers(second)...)
	sort.Strings(merged)

	var result []string
	for i, v := range merged {
		if i == 0 || v != merged[i-1] {
			result = append(result, v)
		}
	}
	return strings.Join(result, ";")
}

// processLrsExtremum ports Evaluator_Lrs_Max::process (196-223) and
// Evaluator_Lrs_Min::process (259-286), which are one function with std::max
// and std::min exchanged.
//
// The three folds run in parallel, the same way aggregators.go's min and max
// do, so a value that is not a number demotes the type and still leaves a
// complete answer of the lower kind. Unlike the aggregator, the type ladder
// starts on the integer rung rather than at void, so a list of one non-number
// still reaches the string rung and answers with it.
func processLrsExtremum(rhs string, max bool) string {
	if rhs == "" {
		return ""
	}

	relevantType := typeInt64
	resultL := int64(math.MaxInt64)
	resultD := math.MaxFloat64
	if max {
		resultL, resultD = math.MinInt64, -math.MaxFloat64
	}
	resultS := ""

	for _, elem := range lrsFields(rhs) {
		if relevantType <= typeInt64 {
			if v, ok := tryInt64(elem); ok {
				if replaces(max, resultL, v) {
					resultL = v
				}
			} else {
				relevantType = typeDouble
			}
		}
		if relevantType <= typeDouble {
			if v, ok := tryDouble(elem); ok {
				if replaces(max, resultD, v) {
					resultD = v
				}
			} else {
				relevantType = typeString
			}
		}
		if elem != "" {
			if resultS == "" || replaces(max, resultS, elem) {
				resultS = elem
			}
		}
	}

	switch relevantType {
	case typeInt64:
		return int64ToString(resultL)
	case typeDouble:
		return toString(resultD)
	}
	return resultS
}
