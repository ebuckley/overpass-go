// The `if` corpus: all 6 cases of if.test.cc. See unittests_test.go for how
// this corpus works and how to regenerate the expected files
// (`./gentest 40 if_<n> 0`).
//
// This driver was the one Phase 13a could not translate at all. Every case
// builds an Evaluator_Min_Value, and the aggregators arrived in Phase 14, so
// all six are here now.
//
// The six are one shape with three switches. execute_base_test_case
// (if.test.cc:41-61) runs an id-query, then an `if` whose body is a second
// id-query for way 2, and prints the default set:
//
//	<id-query>;                 // way 1, into "_" or into "a"
//	if (<condition>) { way(2); } [else { way(4); }]
//	out;
//
// The condition is `min(id())` (a set of one way, so "1", which is truthy) or
// `min(id()) != "1"` (which is false). The `else` branch exists in cases 5 and
// 6 only. Cases 3 and 4 aggregate over the named set "a" instead of "_", which
// is the `a.min(...)` spelling, and case 4 additionally seeds "_" with way 3
// so that the untaken branch leaves something visible to print.

package engine_test

import "testing"

var ifCases = []unitCase{
	{n: 1, cc: `id-query way 1; if (eval-min(eval-id)) { id-query way 2 }`,
		ql: `way(1); if (min(id())) { way(2); } out;`},
	{n: 2, cc: `id-query way 1; if (eval-min(eval-id) != "1") { id-query way 2 }`,
		ql: `way(1); if (min(id()) != "1") { way(2); } out;`},
	{n: 3, cc: `id-query way 1 into a; if (eval-min from a (eval-id)) { id-query way 2 }`,
		ql: `way(1)->.a; if (a.min(id())) { way(2); } out;`},
	{n: 4, cc: `id-query way 3; id-query way 1 into a; ` +
		`if (eval-min from a (eval-id) != "1") { id-query way 2 }`,
		ql: `way(3); way(1)->.a; if (a.min(id()) != "1") { way(2); } out;`},
	{n: 5, cc: `id-query way 1; if (eval-min(eval-id)) { id-query way 2 } else { id-query way 4 }`,
		ql: `way(1); if (min(id())) { way(2); } else { way(4); } out;`},
	{n: 6, cc: `id-query way 1; if (eval-min(eval-id) != "1") { id-query way 2 } else { id-query way 4 }`,
		ql: `way(1); if (min(id()) != "1") { way(2); } else { way(4); } out;`},
}

func TestIfUnitCases(t *testing.T) {
	runUnitCases(t, "if", ifCases)
}
