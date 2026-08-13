// The around corpus: the 19 cases of the C++ suite's around.test.cc,
// translated to QL. See unittests_test.go for how this corpus works and what
// it compares.
//
// The driver computes its ids and its coordinates from the pattern size, so
// that a centre falls on a known place in the test pattern. The arithmetic is
// repeated here with pattern_size = 40 and node_id_offset = 0:
//
//	2*size*size + 1 = 3201   the centre node of cases 1-6
//	3*size*size     = 4800   the second centre node of case 6
//	47.9 + 0.1/size = 47.9025, -0.2 + 0.2/size = -0.195
//	                         the fixed centre of cases 7-9, which is 3201's
//	                         own position
//	200000./size    = 5000   the radius of every polyline case
//	size*size/2     = 800    the id bound of cases 17-19
//
// Cases 1-16 run Around_Statement on its own. That is the "node(around:...)"
// form: around is the one criterion that stands alone, and only for nodes
// (Criterion_Maker::can_standalone, around.h:73). Cases 17-19 wrap it in a
// query for ways and relations, where it cannot stand alone, and add a filter
// on the id so that the result stays small.
package engine_test

import "testing"

var aroundCases = []unitCase{
	{
		n:  1,
		cc: `id-query node 3201; around radius=20.01; print`,
		ql: `node(3201); node(around:20.01); out;`,
	}, {
		n:  2,
		cc: `id-query node 3201; around radius=200.1; print`,
		ql: `node(3201); node(around:200.1); out;`,
	}, {
		n:  3,
		cc: `id-query node 3201; around radius=2001; print`,
		ql: `node(3201); node(around:2001); out;`,
	}, {
		n:  4,
		cc: `id-query node 3201 into=foo; around radius=200.1 from=foo; print`,
		ql: `node(3201)->.foo; node(around.foo:200.1); out;`,
	}, {
		n:  5,
		cc: `id-query node 3201; around radius=200.1 into=foo; print from=foo`,
		ql: `node(3201); node(around:200.1)->.foo; .foo out;`,
	}, {
		// The C++ union of two one-id queries is an id list here: both build
		// the same two-node set, which is all around reads.
		n:  6,
		cc: `union{ id-query node 3201; id-query node 4800 }; around radius=200.1; print`,
		ql: `node(id:3201,4800); node(around:200.1); out;`,
	}, {
		n:  7,
		cc: `around radius=20.01 lat=47.9025 lon=-0.195 -- no input set; print`,
		ql: `node(around:20.01,47.9025,-0.195); out;`,
	}, {
		n:  8,
		cc: `around radius=200.1 lat=47.9025 lon=-0.195; print`,
		ql: `node(around:200.1,47.9025,-0.195); out;`,
	}, {
		n:  9,
		cc: `around radius=2001 lat=47.9025 lon=-0.195; print`,
		ql: `node(around:2001,47.9025,-0.195); out;`,
	}, {
		n:  10,
		cc: `around radius=5000 polyline=51.1,6.9,50.9,7.1; print`,
		ql: `node(around:5000,51.1,6.9,50.9,7.1); out;`,
	}, {
		n:  11,
		cc: `around radius=5000 polyline=51.,7.,50.9,6.9; print`,
		ql: `node(around:5000,51.0,7.0,50.9,6.9); out;`,
	}, {
		n:  12,
		cc: `around radius=5000 polyline=50.95,6.9,51.,7.,50.9,6.95 -- two segments; print`,
		ql: `node(around:5000,50.95,6.9,51.0,7.0,50.9,6.95); out;`,
	}, {
		n:  13,
		cc: `around radius=5000 polyline=50.9,6.9,51.,7.; print`,
		ql: `node(around:5000,50.9,6.9,51.0,7.0); out;`,
	}, {
		n:  14,
		cc: `around radius=5000 polyline=51.1,6.9,50.9,7.1,50.8,7.1,50.7,7.05; print`,
		ql: `node(around:5000,51.1,6.9,50.9,7.1,50.8,7.1,50.7,7.05); out;`,
	}, {
		n:  15,
		cc: `around radius=5000 polyline=51.1,6.8,51.1,6.9,50.9,7.1,50.8,7.1; print`,
		ql: `node(around:5000,51.1,6.8,51.1,6.9,50.9,7.1,50.8,7.1); out;`,
	}, {
		n:  16,
		cc: `around radius=5000 polyline=51.05,6.7,51.1,6.8,51.1,6.9,50.9,7.1; print`,
		ql: `node(around:5000,51.05,6.7,51.1,6.8,51.1,6.9,50.9,7.1); out;`,
	}, {
		n:  17,
		cc: `query type=way { around radius=5000 polyline=51.1,6.9,50.9,7.1; filter id() < 800 }; print`,
		ql: `way(around:5000,51.1,6.9,50.9,7.1)(if:id()<800); out;`,
	}, {
		n:  18,
		cc: `query type=relation { around radius=5000 polyline=51.1,6.9,50.9,7.1; filter id() < 800 }; print`,
		ql: `rel(around:5000,51.1,6.9,50.9,7.1)(if:id()<800); out;`,
	}, {
		// radius 0: a way counts only if a member node lies exactly on the
		// polyline. The polyline is 51+1/size,7+1/size to 51+2/size,7+1/size,
		// a piece of one row of the pattern.
		n:  19,
		cc: `query type=way { around radius=0 polyline=51.025,7.025,51.05,7.025; filter id() < 800 }; print`,
		ql: `way(around:0,51.025,7.025,51.05,7.025)(if:id()<800); out;`,
	},
}

func TestAroundUnitCases(t *testing.T) {
	runUnitCases(t, "around", aroundCases)
}
