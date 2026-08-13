// The make corpus: 24 of the 133 cases of the C++ suite's make.test.cc,
// translated to QL. See unittests_test.go for how this corpus works and what
// it compares.
//
// Phase 13a translated three of them. Phase 16b added the other 21, which are
// every case that builds a geometry: gcat (110), center (111 and 112), trace
// (113 to 118) and hull (119 to 130). They are the first check against C++
// output that any of this repository's geometry code has had.
//
// # Why 109 cases are still missing, and why that is not this rewrite's doing
//
// The same rule that cut the convert corpus down cuts this one down: the type
// name is the element name in the output, and almost every case here uses a
// name Overpass QL cannot spell. The driver names its cases after what they
// test — "with-tags", "test-and", "test-less-equal", "min-value",
// "id-and-type", "count-from-default", "make-polygon" — and the QL tokenizer
// builds an identifier out of a letter or underscore followed by letters,
// digits and underscores (map_ql_input.cc:391-396). A hyphen ends the token,
// and get_identifier_token (tokenizer_utils.cc:72-93) refuses a quoted one, so
// `make test-and` never forms a statement. The expected file holds the element
// name, so renaming the type is not open either.
//
// Exactly 24 of the 133 have a name QL can spell, and all 24 are here.
//
// What is lost is smaller than 109 cases sounds. The bulk of the corpus is the
// operator table — and, three levels down, each of those cases is one
// Evaluator_Fixed pair fed to one operator, which is what ql/operators_test.go
// and the evaluator package's own tests already pin against the same C++
// sources. The corpus would have compared them against the C++'s own output
// rather than against a reading of its source, which is worth something, but
// it is not new coverage of new behavior.
//
// # The one name that had to be changed, and why it is safe
//
// Every geometry case builds its input out of derived elements of type
// "geom-source", which QL cannot spell either. Here they are "geom_source".
// Nothing compares them: they are the *input* to the statement under test and
// are never printed — only the final `make hull`, `make trace`, `make center`
// or `make geometry` reaches the output. What they do decide is the derived
// ids, since each one takes the next id from the same counter, and those ids
// *are* compared. That is why each case builds exactly as many of them as its
// driver does.
package engine_test

import (
	"fmt"
	"strings"
	"testing"
)

// geomSources wraps a list of `::geom=` expressions as the union of one
// `make geom_source` per expression, which is what every geometry driver
// builds its input with.
func geomSources(exprs ...string) string {
	parts := make([]string, 0, len(exprs))
	for _, expr := range exprs {
		parts = append(parts, "make geom_source ::geom="+expr)
	}
	return "(" + strings.Join(parts, "; ") + ";);"
}

// hull1 is hull_test_1 (make.test.cc:1500-1603) at one test level: a growing
// pile of geom_sources, then the hull of all of them.
func hull1(level int) string {
	var exprs []string
	if level > 0 {
		points := []string{"pt(51.0,6.999)"}
		if level > 1 {
			points = append(points, "pt(50.999,7.0)")
		}
		if level > 2 {
			points = append(points, "pt(51.0,7.001)", "pt(51.001,7.0)")
		}
		exprs = append(exprs, "lstr("+strings.Join(points, ",")+")")
	}
	if level > 3 {
		exprs = append(exprs, "pt(50.9993,6.9993)")
	}
	if level > 4 {
		exprs = append(exprs, "pt(50.9994,7.0005)", "pt(50.9995,7.0006)")
	}
	if level > 5 {
		exprs = append(exprs, "pt(50.9991,7.0009)")
	}
	if level > 6 {
		exprs = append(exprs, "pt(51.0,6.9989)")
	}
	if level > 7 {
		exprs = append(exprs, "pt(51.0005,6.9989)")
	}
	if level > 8 {
		exprs = append(exprs, "pt(51.003,6.9988)")
	}

	prefix := ""
	if len(exprs) > 0 {
		prefix = geomSources(exprs...) + " "
	}
	return prefix + `make hull ::geom=hull(gcat(geom())); out geom;`
}

// hull2 is hull_test_2 (make.test.cc:1605-1662): one geom_source whose line
// crosses the date line, at one of two test levels.
func hull2(level int) string {
	points := []string{"pt(51.002,-179.999)", "pt(51.0,179.998)", "pt(50.998,179.999)"}
	if level > 0 {
		points = append(points, "pt(51.0,-179.998)")
	}
	return geomSources("lstr("+strings.Join(points, ",")+")") +
		` make hull ::geom=hull(gcat(geom())); out geom;`
}

// trace1 is trace_test_1 (make.test.cc:1399-1439): one or two geom_sources,
// each a bare point, then the trace of all of them.
func trace1(multiple, same bool) string {
	exprs := []string{"pt(51.501,7.0005)"}
	if multiple {
		second := "pt(51.501,7.0035)"
		if same {
			second = "pt(51.501,7.0005)"
		}
		exprs = append(exprs, second)
	}
	return geomSources(exprs...) + ` make trace ::geom=trace(gcat(geom())); out geom;`
}

// trace2 is trace_test_2 (make.test.cc:1441-1498): two geom_sources, each a
// two-point line, which the three flag combinations make equal, distinct, or
// equal but reversed.
func trace2(multiple, reversed bool) string {
	second := "lstr(pt(52.004,7.0025),pt(52.005,7.0025))"
	switch {
	case multiple:
		second = "lstr(pt(52.004,7.0015),pt(52.005,7.0015))"
	case reversed:
		second = "lstr(pt(52.005,7.0025),pt(52.004,7.0025))"
	}
	return geomSources("lstr(pt(52.004,7.0025),pt(52.005,7.0025))", second) +
		` make trace ::geom=trace(gcat(geom())); out geom;`
}

// center is center_test (make.test.cc:1378-1397): the center of a three-point
// line, with no geom_source at all — the line is written into the `make`
// itself.
func center(baseLat, baseLon1, baseLon2 string) string {
	return fmt.Sprintf(`make center ::geom=center(lstr(pt(%s,%s),pt(%s,%s),pt(%s,%s))); out geom;`,
		plus(baseLat, 0.01), baseLon1, baseLat, baseLon2, plus(baseLat, -0.01), baseLon1)
}

// plus adds a delta to a decimal written as text, the way the driver's
// `to_string(base_lat + 0.01)` does.
func plus(base string, delta float64) string {
	var v float64
	if _, err := fmt.Sscanf(base, "%g", &v); err != nil {
		panic(err)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v+delta), "0"), ".")
}

var makeCases = []unitCase{
	{
		n:  1,
		cc: `make type=one into=_ -- no properties at all; print`,
		ql: `make one; out;`,
	}, {
		// Case 2 differs from case 1 only in the type name: the C++ pins that
		// the element name comes from the attribute and nothing else.
		n:  2,
		cc: `make type=two into=_; print`,
		ql: `make two; out;`,
	}, {
		n:  3,
		cc: `make type=into_target into=target; print from=target`,
		ql: `make into_target->.target; .target out;`,
	}, {
		// gcat over a set holding one node, one way, one relation, a second
		// node and one made line. It is the only case that folds the geometry
		// of real OSM elements, and therefore the only C++ check on what
		// geomstore builds for a way and for a relation.
		n: 110,
		cc: `prepare_value_test(_, 8, 14); union { item; make geom-source ::geom=lstr(...) }; ` +
			`make type=geometry ::geom=gcat(geom()); print geometry=full`,
		ql: `( node(8); way(8); rel(8); node(14); );
		     ( ._; make geom_source ::geom=lstr(pt(51.004,7.0025),pt(51.005,7.0025),pt(51.005,7.0015)); );
		     make geometry ::geom=gcat(geom()); out geom;`,
	}, {
		n:  111,
		cc: `center_test(type=center, base_lat=48, base_lon_1=11.01, base_lon_2=10.99)`,
		ql: center("48", "11.01", "10.99"),
	}, {
		// The same shape across the date line: the three longitudes span
		// nearly the whole globe the wrong way round, so calc_bounds takes its
		// wrapped pass and center_lon its correcting branch. The answer is
		// lon 180 exactly.
		n:  112,
		cc: `center_test(type=center, base_lat=42, base_lon_1=179.99, base_lon_2=-179.99)`,
		ql: center("42", "179.99", "-179.99"),
	}, {
		n:  113,
		cc: `trace_test_1(type=trace, multiple=false, same=false)`,
		ql: trace1(false, false),
	}, {
		n:  114,
		cc: `trace_test_1(type=trace, multiple=true, same=false)`,
		ql: trace1(true, false),
	}, {
		// Two geom_sources holding the *same* point: the trace keeps one,
		// which is what makes it a trace rather than a concatenation.
		n:  115,
		cc: `trace_test_1(type=trace, multiple=true, same=true)`,
		ql: trace1(true, true),
	}, {
		n:  116,
		cc: `trace_test_2(type=trace, multiple=false, reversed=false)`,
		ql: trace2(false, false),
	}, {
		n:  117,
		cc: `trace_test_2(type=trace, multiple=true, reversed=false)`,
		ql: trace2(true, false),
	}, {
		// The two lines are the same line drawn backwards. The trace keeps
		// one, which is what Linestring_Geometry_Ptr::operator<'s "turn each
		// list around before comparing" rule is for.
		n:  118,
		cc: `trace_test_2(type=trace, multiple=false, reversed=true)`,
		ql: trace2(false, true),
	}, {
		// Level 0 builds no geom_source at all, so gcat folds an empty set
		// and the hull has nothing to work on. The element still prints, with
		// no geometry inside it.
		n:  119,
		cc: `hull_test_1(type=hull, test_level=0)`,
		ql: hull1(0),
	}, {
		n:  120,
		cc: `hull_test_1(type=hull, test_level=1)`,
		ql: hull1(1),
	}, {
		// Two points: make_hull answers with a Linestring_Geometry of three,
		// the two points and the first again, rather than with a polygon.
		n:  121,
		cc: `hull_test_1(type=hull, test_level=2)`,
		ql: hull1(2),
	}, {
		n:  122,
		cc: `hull_test_1(type=hull, test_level=3)`,
		ql: hull1(3),
	}, {
		n:  123,
		cc: `hull_test_1(type=hull, test_level=4)`,
		ql: hull1(4),
	}, {
		n:  124,
		cc: `hull_test_1(type=hull, test_level=5)`,
		ql: hull1(5),
	}, {
		n:  125,
		cc: `hull_test_1(type=hull, test_level=6)`,
		ql: hull1(6),
	}, {
		n:  126,
		cc: `hull_test_1(type=hull, test_level=7)`,
		ql: hull1(7),
	}, {
		n:  127,
		cc: `hull_test_1(type=hull, test_level=8)`,
		ql: hull1(8),
	}, {
		n:  128,
		cc: `hull_test_1(type=hull, test_level=9)`,
		ql: hull1(9),
	}, {
		// The two date-line hulls. 129 gains a vertex at longitude 180 that
		// no input had: interpolate_segment cuts the one edge long enough to
		// need it, and 130's edges are all short enough that it cuts none.
		n:  129,
		cc: `hull_test_2(type=hull, test_level=0)`,
		ql: hull2(0),
	}, {
		n:  130,
		cc: `hull_test_2(type=hull, test_level=1)`,
		ql: hull2(1),
	},
}

func TestMakeUnitCases(t *testing.T) {
	runUnitCases(t, "make", makeCases)
}
