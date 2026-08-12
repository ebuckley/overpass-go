// The complete and print corpora: the C++ suite's complete.test.cc (7 cases)
// and print.test.cc (5), translated to QL. See unittests_test.go for how this
// corpus works and what it compares.
package engine_test

import (
	"strconv"
	"strings"
	"testing"
)

// completeInput is the driver's fill_set_with_all_types: a union of node 1,
// way 2 and relation 3, so that every element type is in the loop.
const completeInput = `(node(1); way(2); rel(3);)`

// The C++ writes cases 3 and 4's inner id-query with ref = the node-id
// offset, which is 0 here. Its constructor refuses id 0 and the driver
// executes anyway, which yields the empty result the two cases want; this
// rewrite refuses to execute after a static error, so the empty result is
// made with an absent id instead. differenceCases' comment says the same
// thing at length.
var completeCases = []unitCase{
	{
		n:  1,
		cc: `complete from a into b with no substatements; print from b -- an empty loop must copy its input`,
		ql: completeInput + `->.a; complete.a->.b{} .b out;`,
	}, {
		n:  2,
		cc: `complete with the default set as input and output, no substatements; print`,
		ql: completeInput + `; complete{} out;`,
	}, {
		n:  3,
		cc: `complete from a into b, whose body is an id-query of node 0 into a (empty)`,
		ql: completeInput + `->.a; complete.a->.b{ ` + absentNodeID + `->.a; } .b out;`,
	}, {
		n:  4,
		cc: `the same, with the default set as input and output`,
		ql: completeInput + `; complete{ ` + absentNodeID + `; } out;`,
	}, {
		n:  5,
		cc: `complete into b, whose body is a union that rebuilds the input set; print from b`,
		ql: completeInput + `; complete->.b{ ` + completeInput + `; } .b out;`,
	}, {
		n:  6,
		cc: `complete over the default set, whose body prints and then reads id-query node 4; print after the loop`,
		ql: completeInput + `; complete{ out; node(4); } out;`,
	}, {
		// The loop grows: way-node, then the ways of those nodes that are in
		// the box, then their nodes again, until nothing new arrives. north
		// and east are 51 + 10/size and 7 + 10/size.
		n:  7,
		cc: `complete whose body prints, recurses way-node, then queries the ways of those nodes inside s=51 w=7 n=51.25 e=7.25`,
		ql: completeInput + `; complete{ out; node(w); way(bn)(51.0,7.0,51.25,7.25); } out;`,
	},
}

// The print driver walks three id ranges: nodes 10000, 20000 … up to
// 5*size*size, ways 1000, 2000 … up to the same bound, and relations 4, 8 …
// up to 1000. With size 40 the node bound is 8000, so the node loop runs no
// step at all, and only ways 1000 and 2000 and relations 4 to 32 are in the
// data. Cases 1 to 3 print each element with its own print statement and
// case 4 prints them as one set; both give the same document, because the
// loops walk ways before relations and each range ascends.
var printInput = `(way(id:` + idStep(1000, 8000, 1000) + `); rel(id:` + idStep(4, 1000, 4) + `);)`

var printCases = []unitCase{
	{
		n:  1,
		cc: `id-query and print, one element at a time, over the three id ranges`,
		ql: printInput + `; out;`,
	}, {
		n:  2,
		cc: `the same with mode="skeleton"`,
		ql: printInput + `; out skel;`,
	}, {
		n:  3,
		cc: `the same with mode="ids_only"`,
		ql: printInput + `; out ids;`,
	}, {
		n:  4,
		cc: `all three ranges in one set, printed with order="id"`,
		ql: printInput + `; out;`,
	}, {
		// The C++ suite compares this case's output sorted (its own
		// print_test_5 pipes the run through `grep "^  <" | sort`), because
		// quadtile order is a storage order rather than a defined one. The
		// expected file here is generated the same way, and sorted says to
		// compare it that way. This rewrite has no tile index, so its
		// order="qt" is order="id" (PLAN.md, Phase 12b); the sorted compare
		// is what makes the case meaningful anyway.
		n:      5,
		cc:     `all three ranges in one set, printed with order="quadtile"`,
		ql:     printInput + `; out qt;`,
		sorted: true,
	},
}

func TestCompleteUnitCases(t *testing.T) {
	runUnitCases(t, "complete", completeCases)
}

func TestPrintUnitCases(t *testing.T) {
	runUnitCases(t, "print", printCases)
}

// idStep writes the ids from lo to hi, stepping by step, as a QL id list.
// This is the C++ driver's `for (i = lo; i <= hi; i += step)`.
func idStep(lo, hi, step int) string {
	var ids []string
	for i := lo; i <= hi; i += step {
		ids = append(ids, strconv.Itoa(i))
	}
	return strings.Join(ids, ",")
}
