// The two spatial corpora of the C++ suite: the 8 cases of
// bbox_query.test.cc and the 5 cases of polygon_query.test.cc, translated to
// QL. See unittests_test.go for how this corpus works and what it compares.
//
// Both drivers compute their coordinates from the pattern size, so that a box
// or a polygon cuts the test pattern at a known place. The arithmetic is
// repeated here with pattern_size = 40, in the same form the C++ writes it,
// and formatted the same way (`%.7f` is the C++'s
// `std::fixed << std::setprecision(7)`).
//
// The polygon cases were translated once before, in Phase 13a, and left out
// because they failed: polygon-query was still a ray cast over the raw edge
// list, which puts a node exactly on the border outside and covers a
// different area for a polygon that crosses the date line. Phase 15 ported
// Area::calc_aligned_segments, add_segment_blocks, check_area_block and
// collect_ways, and all five now pass.
//
// One detail of the translation is not cosmetic: the C++ driver ends its
// bounds string with a space, and this rewrite's polygon-query would call
// that an odd number of values and refuse the whole query, where the C++
// records the same static error and runs anyway because its test driver never
// asks. The bounds below have no trailing space. What they describe is the
// same polygon.
package engine_test

import (
	"fmt"
	"strings"
	"testing"
)

// bbox writes a QL bounding box, which orders its corners south, west, north,
// east. The C++ attribute order is s, n, w, e.
func bbox(south, north, west, east float64) string {
	return fmt.Sprintf("(%.7f,%.7f,%.7f,%.7f)", south, west, north, east)
}

// poly writes the quoted argument of a QL `(poly:"...")` criterion: the lat
// and lon of each corner in turn, which is the "bounds" attribute the C++
// driver builds.
func poly(coords ...float64) string {
	parts := make([]string, 0, len(coords))
	for _, c := range coords {
		parts = append(parts, fmt.Sprintf("%.7f", c))
	}
	return `(poly:"` + strings.Join(parts, " ") + `")`
}

var bboxQueryCases = []unitCase{
	{
		n:  1,
		cc: `bbox-query s=-10 n=8 w=-15 e=9`,
		ql: `node` + bbox(-10.0, 8.0, -15.0, 9.0) + `; out;`,
	}, {
		n:  2,
		cc: `bbox-query s=-10 n=-1 w=-15 e=-3 -- negative longitudes`,
		ql: `node` + bbox(-10.0, -1.0, -15.0, -3.0) + `; out;`,
	}, {
		n:  3,
		cc: `bbox-query s=-10 n=-1 w=93 e=105 -- positive longitudes`,
		ql: `node` + bbox(-10.0, -1.0, 93.0, 105.0) + `; out;`,
	}, {
		n:  4,
		cc: `bbox-query s=-10 n=-1 w=93 e=-3 -- across the date line`,
		ql: `node` + bbox(-10.0, -1.0, 93.0, -3.0) + `; out;`,
	}, {
		n:  5,
		cc: `bbox-query s=-10 n=-1 w=e=-15 -- a north-south line`,
		ql: `node` + bbox(-10.0, -1.0, -15.0, -15.0) + `; out;`,
	}, {
		// west = east = -15 + (105-(-15))/size/2 = -13.5, a north-south line
		// that lies on a column of the pattern rather than beside it.
		n:  6,
		cc: `bbox-query s=-10 n=-1 w=e=-15+(105-(-15))/size/2`,
		ql: `node` + bbox(-10.0, -1.0, -13.5, -13.5) + `; out;`,
	}, {
		n:  7,
		cc: `bbox-query s=n=-10 w=-15 e=-3 -- an east-west line`,
		ql: `node` + bbox(-10.0, -10.0, -15.0, -3.0) + `; out;`,
	}, {
		// south = north = -10 + (80-(-10))/size/2 = -8.875.
		n:  8,
		cc: `bbox-query s=n=-10+(80-(-10))/size/2 w=-15 e=-3`,
		ql: `node` + bbox(-8.875, -8.875, -15.0, -3.0) + `; out;`,
	},
}

func TestBboxQueryUnitCases(t *testing.T) {
	runUnitCases(t, "bbox_query", bboxQueryCases)
}

// size is the driver's pattern_size argument, 40 for the shared dataset.
const size = 40.0

// starOfDavid is the eight-corner polygon cases 1 and 3 share: a notched
// shape whose corners fall on the test pattern, so that several of its nodes
// sit exactly on an edge or a corner of it.
var starOfDavid = []float64{
	30.0 + 11*(20.0/2.0/size), -120 + 14.9*(60.0/2.0/size),
	30.0 + 11*(20.0/2.0/size), -120 + 19*(60.0/2.0/size),
	30.0 + 14.9*(20.0/2.0/size), -120 + 23*(60.0/2.0/size),
	30.0 + 19*(20.0/2.0/size), -120 + 23*(60.0/2.0/size),
	30.0 + 23*(20.0/2.0/size), -120 + 19.1*(60.0/2.0/size),
	30.0 + 23*(20.0/2.0/size), -120 + 15*(60.0/2.0/size),
	30.0 + 19.1*(20.0/2.0/size), -120 + 11*(60.0/2.0/size),
	30.0 + 15*(20.0/2.0/size), -120 + 11*(60.0/2.0/size),
}

// wedge is the four-corner polygon cases 4 and 5 share. Its northern edge
// runs east past 75 degrees, so it cuts the ways and relations of the pattern
// between their nodes rather than around them.
var wedge = []float64{
	-10.0, 45.0,
	-10.0, 75.0,
	-10.0 + 90.0/size, 75.0 + 120.0/2.0/size,
	-10.0 + 90.0/size, 45.0,
}

var polygonQueryCases = []unitCase{
	{
		// 37 nodes, six of which lie exactly on an edge or a corner.
		n:  1,
		cc: `polygon-query over the eight-corner pattern polygon`,
		ql: `node` + poly(starOfDavid...) + `; out;`,
	}, {
		// The first edge runs from 49.75N 119.25W to 78.875N 103.5E and is
		// therefore treated as one that crosses the date line.
		n:  2,
		cc: `polygon-query over a triangle that crosses the date line`,
		ql: `node` + poly(
			50.0-(20.0/2.0/size), -120+(60.0/2.0/size),
			80.0-(90.0/2.0/size), 105.0-(120.0/2.0/size),
			80.0, -120.0) + `; out;`,
	}, {
		n:  3,
		cc: `query type=node: the polygon of case 1, and has-kv k=node_key_5`,
		ql: `node` + poly(starOfDavid...) + `["node_key_5"]; out;`,
	}, {
		n:  4,
		cc: `query type=way: the wedge polygon alone`,
		ql: `way` + poly(wedge...) + `; out;`,
	}, {
		n:  5,
		cc: `query type=relation: the wedge polygon alone`,
		ql: `relation` + poly(wedge...) + `; out;`,
	},
}

func TestPolygonQueryUnitCases(t *testing.T) {
	runUnitCases(t, "polygon_query", polygonQueryCases)
}
