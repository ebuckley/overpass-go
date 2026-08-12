// The union, difference and foreach corpora: the C++ suite's union.test.cc
// (6 cases), difference.test.cc (6) and foreach.test.cc (4), translated to QL.
// See unittests_test.go for how this corpus works and what it compares.
//
// These three drivers test the set bookkeeping rather than the data: which
// set each substatement writes to, and whether a block leaves the other sets
// alone. Many cases therefore differ from each other only in which set the
// print reads.
package engine_test

import "testing"

var unionCases = []unitCase{
	{
		n:  1,
		cc: `union of: id-query node 2; recurse type="node-relation"; query type="way" with has-kv way_key_11=way_value_2`,
		ql: `(node(2); rel(bn); way[way_key_11=way_value_2];); out;`,
	}, {
		n:  2,
		cc: `union of id-query node 2 and id-query node 1 -- unsorted, non-unique input`,
		ql: `(node(2); node(1);); out;`,
	}, {
		n:  3,
		cc: `the same three substatements as case 1, each with its own into (B, C, D), union into A; print from A`,
		ql: `(node(2)->.B; rel(bn.B)->.C; way[way_key_11=way_value_2]->.D;)->.A; .A out;`,
	}, {
		// Cases 4, 5 and 6 are one query with three different prints: the
		// union must leave A, B and C as its substatements left them.
		n:  4,
		cc: `id-query way 1 into A; union of: item from A, id-query node 2 into B, recurse node-relation from B into C; print from A`,
		ql: `way(1)->.A; (.A; node(2)->.B; rel(bn.B)->.C;); .A out;`,
	}, {
		n:  5,
		cc: `the same union as case 4; print from B`,
		ql: `way(1)->.A; (.A; node(2)->.B; rel(bn.B)->.C;); .B out;`,
	}, {
		n:  6,
		cc: `the same union as case 4; print from C`,
		ql: `way(1)->.A; (.A; node(2)->.B; rel(bn.B)->.C;); .C out;`,
	},
}

// The difference driver reads its pattern size out of argv[2], which the
// suite fills with the database directory, so `size` is atoll("../../input/…")
// = 0 and `size*size` is the id 0. That is how cases 1 and 2 get the empty
// set that each one needs.
//
// Id 0 cannot be translated directly. The C++ constructor refuses it too
// (id_query.cc:302-310 raises "For the attribute "ref" of the element
// "id-query" ..."), but the driver calls execute anyway and gets an empty
// result, because a C++ test driver checks no static errors. This rewrite
// executes nothing after a static error, which is the contract CLAUDE.md
// states and engine.RunQL enforces. The empty set is therefore made with
// node 999999, an id that the dataset's 6400 nodes do not reach. What the
// two cases test -- a difference with an empty base set, and with an empty
// set to subtract -- is unchanged.
const absentNodeID = `node(999999)`

var differenceCases = []unitCase{
	{
		n:  1,
		cc: `difference of id-query node 0 (empty) minus id-query node 2`,
		ql: `(` + absentNodeID + `; - node(2);); out;`,
	}, {
		n:  2,
		cc: `difference of id-query node 2 minus id-query node 0 (empty)`,
		ql: `(node(2); - ` + absentNodeID + `;); out;`,
	}, {
		n:  3,
		cc: `difference of id-query node 2 minus itself`,
		ql: `(node(2); - node(2);); out;`,
	}, {
		// The C++ writes each of these as one id-query with lower/upper.
		// QL has no id-range form, so the ids are written out; the results
		// are the same, which is what this corpus compares.
		n:  4,
		cc: `ways 1-4 minus ways 2-3, printed; then relations 1-4 minus relations 2-3, printed`,
		ql: `(way(id:1,2,3,4); - way(id:2,3);); out;
		     (rel(id:1,2,3,4); - rel(id:2,3);); out;`,
	}, {
		n:  5,
		cc: `ways 1-4 into B minus ways 2-3 into C, difference into A; print from A`,
		ql: `(way(id:1,2,3,4)->.B; - way(id:2,3)->.C;)->.A; .A out;`,
	}, {
		n:  6,
		cc: `id-query way 1; then difference of the default set minus id-query way 2`,
		ql: `way(1); (._; - way(2);); out;`,
	},
}

// The foreach driver fills its input set by hand with nodes 1, 2 and 3, ways
// 819 and 1637, and relations 21 and 32. 819 is way_id_offset+1 and 1637 is
// 2*way_id_offset+1, where way_id_offset is
// 2*(size/2+1)*(size/2-1) + size/2 = 818 for size 40. The union below builds
// the same set.
const foreachInput = `(node(id:1,2,3); way(id:819,1637); rel(id:21,32);)`

var foreachCases = []unitCase{
	{
		n:  1,
		cc: `foreach over the input set, with a print inside the loop`,
		ql: foreachInput + `; foreach{ out; }`,
	}, {
		// An empty loop body leaves the default set empty, so the print
		// after it writes nothing. That is the case's point.
		n:  2,
		cc: `foreach over the input set with no substatements, then a print after the loop`,
		ql: foreachInput + `; foreach{} out;`,
	}, {
		n:  3,
		cc: `foreach from A into B, with a print of B inside the loop`,
		ql: foreachInput + `->.A; foreach.A->.B{ .B out; }`,
	}, {
		n:  4,
		cc: `foreach from A into B with no substatements, then a print of A after the loop`,
		ql: foreachInput + `->.A; foreach.A->.B{} .A out;`,
	},
}

func TestUnionUnitCases(t *testing.T) {
	runUnitCases(t, "union", unionCases)
}

func TestDifferenceUnitCases(t *testing.T) {
	runUnitCases(t, "difference", differenceCases)
}

func TestForeachUnitCases(t *testing.T) {
	runUnitCases(t, "foreach", foreachCases)
}
