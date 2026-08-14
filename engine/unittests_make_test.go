// The make corpus: 128 of the 133 cases of the C++ suite's make.test.cc. See
// unittests_test.go for how this corpus works and what it compares.
//
// Phase 13a translated 3 cases, Phase 16b another 21 — every one whose type
// name Overpass QL can spell. Phase 17 added the other 104, because the XML
// front-end (package xmlquery) can spell every name: a type name is an
// attribute value there, and the driver names its cases after what they test
// ("with-tags", "test-less-equal", "min-value", "make-polygon"), which the QL
// tokenizer cannot tokenize (map_ql_input.cc:391-396). Those 104 are written
// in XML and the earlier 24 are left in QL, because a translation that already
// agrees with the C++ has nothing to gain from being rewritten.
//
// # The two evaluator names this rewrite spells its own way
//
// `eval-fixed` is the C++'s name for a constant evaluator and takes its value
// in an attribute named "v"; this rewrite had grown its own, `eval-literal`
// with an attribute named "value" (Phase 4b). They are the same evaluator, so
// Phase 17 registered the C++ name beside it and every case below writes
// `<eval-fixed v="..."/>` — the C++'s own XML, not a translation of it.
//
// `eval-value` (Evaluator_Value) is not aliased, and cases 68 to 75 write
// `<tag-value k="..."/>` instead. The C++ evaluator takes the key it reads as
// a *child evaluator*, so `t[a + b]` is expressible there; this rewrite's
// tag-value takes a key attribute and cannot represent that at all (Phase 4b).
// Registering the name would be a claim to something absent. Every use of it
// in this driver has a constant key, which is exactly what tag-value does.
//
// # The five cases that are not here
//
// 87 to 90 (generic-key) are the only ones this rewrite cannot answer.
// keytype="generic" is a documented from-scratch design here, not a port (see
// statements/setprop's package doc): it copies the tags of *one* element — the
// current one, or the first of a named set. The C++ builds the union of every
// key in the set and evaluates the prop's value evaluator once per key, so
// case 87 wants one tag per key of a four-element set with the *set-wide*
// value of that key. That is the aggregating shape of Evaluator_Generic, and
// giving it to setprop is a phase of its own, not a corpus fix.
//
// 76 is translated (valueIDTypeTest, which is kept below and unused for that
// reason) and left out, because its expected file is wrong at a node-id offset
// of 0. It wants set(id()) over node 1, way 1, relation 1 and node 2 to be
// "1;1;2", and the generator writes that as "1;<offset+1>;<offset+2>"
// (generate_test_file.cc:4207-4214). Evaluator_Set_Value aggregates into a
// std::set< std::string > (aggregators.cc:349-368), so those three are
// distinct values only when the offset is not 0. At the offset this corpus
// uses, two of them are the same string and the C++ would print "1;2" — which
// is what this rewrite prints.
//
// 91 to 109 (make-point, make-linestring, make-polygon) are here and pass,
// which is the first check any of them has had against C++ output: every one
// of those cases is named "make-point" or "make-polygon", so Phase 16b's QL
// could reach none of them.
package engine_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------
// The QL helpers of the geometry cases (110 to 130), unchanged since 16b
// ---------------------------------------------------------------------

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

// ---------------------------------------------------------------------
// The XML helpers, one per driver function
// ---------------------------------------------------------------------

// absentID is the id every case that asks for element 0 uses instead. The
// driver asks for ref 0 to get an empty set; the C++ constructor refuses that
// id too (id_query.cc:302-310), and only gets away with executing anyway
// because a C++ test driver never checks has_static_error. This rewrite
// executes nothing after a static error, so the cases use an id no element
// has. The result is the same empty set. Phase 13a made the same substitution
// for the same reason.
const absentID = 999999

// attrList joins the attributes that are not empty.
func attrList(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " ")
}

// idQuery is Id_Query_Statement.
func idQuery(typ string, ref int) string {
	if ref == 0 {
		ref = absentID
	}
	return el("id-query", attrList(attr("type", typ), attr("ref", strconv.Itoa(ref))))
}

// fromAttr is the drivers' `from == "" ? Attr() : Attr()("from", from)`, and
// with alsoDefault false the `from == "_" ? Attr() : ...` variant that some of
// them write instead.
func fromAttr(from string, alsoDefault bool) string {
	if from == "" || (!alsoDefault && from == "_") {
		return ""
	}
	return attr("from", from)
}

// intoAttr is the same rule on the union that prepares a case's input:
// `from == "" ? Attr() : Attr()("into", from)`.
func intoAttr(from string) string {
	if from == "" {
		return ""
	}
	return attr("into", from)
}

// prepareValue is prepare_value_test (make.test.cc:225-241): a union holding
// one node, one way and one relation that share an id, plus a second node when
// its id differs.
func prepareValue(from string, ref1, ref2 int) string {
	parts := []string{idQuery("node", ref1), idQuery("way", ref1), idQuery("relation", ref1)}
	if ref1 != ref2 {
		parts = append(parts, idQuery("node", ref2))
	}
	return el("union", intoAttr(from), parts...)
}

// plainValueTest is plain_value_test (make.test.cc:66-85): one make carrying
// one or two literal tags.
func plainValueTest(typ string, kv ...string) string {
	props := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		props = append(props, prop(kv[i], fixed(kv[i+1])))
	}
	return mk(typ, props...) + out
}

// countTest is count_test (make.test.cc:88-172): a union of one node, one way,
// one relation and one made element, then a make that counts that set eight
// ways with eval-set-count and twice more with sum(count_*()).
func countTest(typ, from string, ref int) string {
	prepare := el("union", intoAttr(from),
		idQuery("node", ref), idQuery("way", ref), idQuery("relation", ref), mk("foo"))

	setCount := func(what string) string {
		return el("eval-set-count", attrList(fromAttr(from, true), attr("type", what)))
	}
	propCount := func(what string) string {
		return el("eval-sum", fromAttr(from, true),
			el("eval-prop-count", attr("type", what)))
	}

	return prepare + mk(typ,
		prop("nodes", setCount("nodes")),
		prop("ways", setCount("ways")),
		prop("relations", setCount("relations")),
		prop("deriveds", setCount("deriveds")),
		prop("nwr", setCount("nwr")),
		prop("nw", setCount("nw")),
		prop("wr", setCount("wr")),
		prop("nr", setCount("nr")),
		prop("tags", propCount("tags")),
		prop("members", propCount("members")),
	) + out
}

// pairTest is pair_test (make.test.cc:175-190): one binary operator over two
// literals.
func pairTest(op, typ, key, v1, v2 string) string {
	return mk(typ, prop(key, ev(op, fixed(v1), fixed(v2)))) + out
}

// prefixTest is prefix_test (make.test.cc:210-224): one unary operator over
// one literal.
func prefixTest(op, typ, key, v string) string {
	return mk(typ, prop(key, ev(op, fixed(v)))) + out
}

// tripleTest is triple_test (make.test.cc:192-208): the ternary operator over
// three literals.
func tripleTest(typ, key, cond, v1, v2 string) string {
	return mk(typ, prop(key, ev("eval-ternary", fixed(cond), fixed(v1), fixed(v2)))) + out
}

// aggregatorTest is union_value_test, min_value_test, max_value_test and
// set_value_test (make.test.cc:244-397), which differ only in the aggregator
// they wrap around a tag lookup and in the keys they look up.
func aggregatorTest(agg, typ, from string, ref1, ref2 int, keys ...string) string {
	props := make([]string, 0, len(keys))
	for _, key := range keys {
		props = append(props, prop(key,
			el(agg, fromAttr(from, false), el("tag-value", attr("k", key)))))
	}
	return prepareValue(from, ref1, ref2) + mk(typ, props...) + out
}

// valueIDTypeTest is value_id_type_test (make.test.cc:432-462): set() over the
// three element properties that answer for every element kind.
//
// It is deliberately unused: case 76 is its only caller and is left out
// because its expected file is offset-dependent (see the file doc comment).
// The translation is kept so that the claim can be checked, and so that the
// case can be turned on if the corpus is ever regenerated at the C++ suite's
// own node-id offset.
func valueIDTypeTest(typ, from string, ref int) string {
	setOf := func(child string) string { return el("eval-set", fromAttr(from, false), child) }
	return prepareValue(from, ref, ref+1) + mk(typ,
		prop("id", setOf(ev("eval-id"))),
		prop("type", setOf(ev("eval-type"))),
		prop("is_closed", setOf(ev("eval-is-closed"))),
	) + out
}

// genericKeyTest is generic_key_test (make.test.cc:402-431): one generic
// set-prop over a named set, which writes one tag per key of that whole set.
//
// setValueConst swaps the value evaluator for a constant, and excludeAKey adds
// a sibling set-prop that claims "way_key" and gives it no value — the delete
// form, whose only effect here is to keep that key out of the generic list.
func genericKeyTest(typ, from string, ref1, ref2 int, setValueConst, excludeAKey bool) string {
	value := fixed("...")
	if !setValueConst {
		value = el("eval-set", fromAttr(from, true), ev("eval-generic"))
	}

	props := []string{genericProp(from, value)}
	if excludeAKey {
		props = append(props, prop("way_key"))
	}
	return prepareValue(from, ref1, ref2) + mk(typ, props...) + out
}

// keyIDTest is key_id_test (make.test.cc:962-988): the id of the made element
// comes from a set-prop in id mode, either from a literal or from the largest
// id in a set.
func keyIDTest(typ, from string, ref int) string {
	if ref == 0 {
		return mk(typ, el("set-prop", `keytype="id"`, fixed("42"))) + out
	}
	return prepareValue(from, ref, ref+1) +
		mk(typ, el("set-prop", `keytype="id"`,
			el("eval-umax", fromAttr(from, false), ev("eval-id")))) + out
}

// endomorphismTest is number_test, date_test, suffix_test and abs_test
// (make.test.cc:466-580 and 622-662): a list of (key, evaluator, argument)
// triples, each one evaluator over one literal.
func endomorphismTest(typ string, triples ...[3]string) string {
	props := make([]string, 0, len(triples))
	for _, t := range triples {
		props = append(props, prop(t[0], ev(t[1], fixed(t[2]))))
	}
	return mk(typ, props...) + out
}

// lrsTest is lrs_test (make.test.cc:665-960): the whole lrs_* family over
// literal semicolon-separated lists. Every entry is (key, evaluator, arguments).
func lrsTest(typ string, entries ...[]string) string {
	props := make([]string, 0, len(entries))
	for _, e := range entries {
		args := make([]string, 0, len(e)-2)
		for _, v := range e[2:] {
			args = append(args, fixed(v))
		}
		props = append(props, prop(e[0], ev(e[1], args...)))
	}
	return mk(typ, props...) + out
}

// dependentPoint is the coordinate the three "dependencies" cases build
// instead of a literal one: `.0000001 * max(length())` over the prepared set,
// which is what makes the point depend on the elements in it.
func dependentPoint(lat string) string {
	return ev("eval-point", fixed(lat),
		ev("eval-times", fixed(".0000001"),
			el("eval-umax", `from="_"`, ev("eval-length"))))
}

// makePointTest is make_point_test (make.test.cc:991-1017).
func makePointTest(typ string, ref int, lat, lon string) string {
	point := pt(lat, lon)
	if lon == "" {
		point = dependentPoint(lat)
	}
	return prepareValue("_", ref, ref) + mk(typ, geomProp(point)) + outGeom
}

// makeLinestringTest is make_linestring_test (make.test.cc:1028-1060).
func makeLinestringTest(typ string, ref, numPoints int) string {
	var points []string
	if numPoints > 0 {
		points = append(points, pt("51.1", "7.1"))
	}
	if numPoints > 1 {
		points = append(points, pt("51.2", "7.2"))
	}
	if numPoints > 2 {
		points = append(points, pt("51.3", "7.3"))
	}
	if numPoints > 3 {
		points = append(points, dependentPoint("51.4"))
	}
	return prepareValue("_", ref, ref) +
		mk(typ, geomProp(ev("eval-linestring", points...))) + outGeom
}

// makePolygonTest is make_polygon_test (make.test.cc:1063-1109): one polygon
// of one line, and at the highest level a second line inside the same polygon.
func makePolygonTest(typ string, ref, numPoints int) string {
	var first []string
	if numPoints > 0 {
		first = append(first, pt("41.01", "0.01"))
	}
	if numPoints > 1 {
		first = append(first, pt("41.04", "0.02"))
	}
	if numPoints > 2 {
		first = append(first, pt("41.03", "0.03"))
	}
	if numPoints > 3 {
		first = append(first, pt("41.0", "0.001"), dependentPoint("41.0"), pt("41.0", "0.0"))
	}
	if numPoints > 4 {
		first = append(first, pt("41.01", "0.01"))
	}

	lines := []string{ev("eval-linestring", first...)}
	if numPoints > 5 {
		lines = append(lines, ev("eval-linestring",
			pt("41.031", "0.02"), pt("41.029", "0.019"), pt("41.029", "0.021")))
	}

	return prepareValue("_", ref, ref) +
		mk(typ, geomProp(ev("eval-polygon", lines...))) + outGeom
}

// makePolygonDateLineTest is make_polygon_date_line_test (make.test.cc:1113-1130).
func makePolygonDateLineTest(typ string) string {
	return mk(typ, geomProp(ev("eval-polygon", ev("eval-linestring",
		pt("45", "179.99"), pt("44.99", "-179.99"), pt("44.98", "179.99"))))) + outGeom
}

// polygonOf is the inner make_polygon_intersection_test_1 (make.test.cc:
// 1133-1159): one polygon of one line through the given points, printed at
// once. The case runs several of these in a row against the same manager, so
// each made element takes the next derived id.
func polygonOf(typ string, latLon ...string) string {
	points := make([]string, 0, len(latLon)/2)
	for i := 0; i+1 < len(latLon); i += 2 {
		points = append(points, pt(latLon[i], latLon[i+1]))
	}
	return mk(typ, geomProp(ev("eval-polygon", ev("eval-linestring", points...)))) + outGeom
}

// twoLinePolygon is the inner make_polygon_intersection_test_2 (make.test.cc:
// 1162-1185): a polygon of two lines that share a latitude, the four longitudes
// being the permutation under test.
func twoLinePolygon(typ, lon1, lon2, lon3, lon4 string) string {
	return mk(typ, geomProp(ev("eval-polygon",
		ev("eval-linestring", pt("51.006", "7.0025"), pt("51.005", lon1), pt("51.005", lon2)),
		ev("eval-linestring", pt("51.004", "7.0025"), pt("51.005", lon3), pt("51.005", lon4)),
	))) + outGeom
}

// makePolygonIntersectionTest1 is make_polygon_intersection_test_1
// (make.test.cc:1188-1268): eleven polygons whose edges touch or cross.
func makePolygonIntersectionTest1(typ string) string {
	return polygonOf(typ, "51.004", "7.004", "51.006", "7.004", "51.004", "7.006", "51.006", "7.006") +
		polygonOf(typ, "51.104", "7.005", "51.106", "7.005", "51.105", "7.006", "51.105", "7.004") +
		polygonOf(typ, "51.203", "7.004", "51.207", "7.006", "51.206", "7.007", "51.204", "7.003") +
		polygonOf(typ, "51.004", "7.004", "51.006", "7.004", "51.005", "7.005",
			"51.004", "7.006", "51.006", "7.006") +
		polygonOf(typ, "51.104", "7.005", "51.106", "7.005", "51.105", "7.006",
			"51.105", "7.005", "51.105", "7.004") +
		polygonOf(typ, "51.203", "7.004", "51.207", "7.006", "51.206", "7.007",
			"51.205", "7.005", "51.204", "7.003") +
		polygonOf(typ, "51.004", "7.004", "51.006", "7.004", "51.005", "7.005",
			"51.004", "7.006", "51.006", "7.006", "51.005", "7.005") +
		polygonOf(typ, "51.104", "7.005", "51.105", "7.005", "51.106", "7.005",
			"51.105", "7.006", "51.105", "7.005", "51.105", "7.004") +
		polygonOf(typ, "51.203", "7.004", "51.205", "7.005", "51.207", "7.006",
			"51.206", "7.007", "51.205", "7.005", "51.204", "7.003") +
		// Both intersections within the same index bucket.
		polygonOf(typ, "51.005", "7.003", "51.006", "7.004", "51.004", "7.005",
			"51.006", "7.006", "51.005", "7.007") +
		// Two intersections in different index buckets.
		polygonOf(typ, "51.005", "7.004", "51.006", "7.005", "51.004", "7.006",
			"51.006", "7.007", "51.005", "7.008")
}

// makePolygonIntersectionTest2 is make_polygon_intersection_test_2
// (make.test.cc:1271-1320): the same two-line polygon under all 24 orderings
// of its four longitudes.
func makePolygonIntersectionTest2(typ string) string {
	lons := []string{"7.001", "7.002", "7.003", "7.004"}
	var b strings.Builder
	for _, p := range permutations(lons) {
		b.WriteString(twoLinePolygon(typ, p[0], p[1], p[2], p[3]))
	}
	return b.String()
}

// permutations lists the permutations of s in lexicographic order, which is
// the order the driver writes its 24 calls in.
func permutations(s []string) [][]string {
	if len(s) <= 1 {
		return [][]string{append([]string(nil), s...)}
	}
	var out [][]string
	for i := range s {
		rest := make([]string, 0, len(s)-1)
		rest = append(rest, s[:i]...)
		rest = append(rest, s[i+1:]...)
		for _, tail := range permutations(rest) {
			out = append(out, append([]string{s[i]}, tail...))
		}
	}
	return out
}

// tripleGeomTest is triple_geom_test (make.test.cc:1643-1660): the ternary
// operator choosing between two geometries rather than two strings.
func tripleGeomTest(typ, cond string) string {
	return mk(typ, geomProp(ev("eval-ternary",
		fixed(cond), pt("51.5", "8.0"), pt("52.5", "10.0")))) + outGeom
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
		n:   4,
		cc:  `plain_value_test(type=with-tags, single=value)`,
		xml: plainValueTest("with-tags", "single", "value"),
	}, {
		// The two tags are declared in the wrong alphabetical order, and come
		// out in the order they were declared.
		n:   5,
		cc:  `plain_value_test(type=with-tags, not=in, alphabetic=order)`,
		xml: plainValueTest("with-tags", "not", "in", "alphabetic", "order"),
	}, {
		n:   6,
		cc:  `count_test(type=count-from-default, from=_, ref=1)`,
		xml: countTest("count-from-default", "_", 1),
	}, {
		// ref 0 finds nothing, so only the made element of the union is
		// counted: every count is 0 except deriveds.
		n:   7,
		cc:  `count_test(type=count-from-default, from=_, ref=0)`,
		xml: countTest("count-from-default", "_", 0),
	}, {
		n:   8,
		cc:  `count_test(type=count-from-foo, from=foo, ref=1)`,
		xml: countTest("count-from-foo", "foo", 1),
	}, {
		n:   9,
		cc:  `pair_test<Evaluator_And>(type=test-and, and, "1", "0")`,
		xml: pairTest("eval-and", "test-and", "and", "1", "0"),
	}, {
		n:   10,
		cc:  `pair_test<Evaluator_And>(type=test-and, and, "0", "1")`,
		xml: pairTest("eval-and", "test-and", "and", "0", "1"),
	}, {
		n:   11,
		cc:  `pair_test<Evaluator_And>(type=test-and, and, "false", "false")`,
		xml: pairTest("eval-and", "test-and", "and", "false", "false"),
	}, {
		n:   12,
		cc:  `pair_test<Evaluator_And>(type=test-and, and, "true", "")`,
		xml: pairTest("eval-and", "test-and", "and", "true", ""),
	}, {
		n:   13,
		cc:  `pair_test<Evaluator_Or>(type=test-or, or, "1", "0")`,
		xml: pairTest("eval-or", "test-or", "or", "1", "0"),
	}, {
		n:   14,
		cc:  `pair_test<Evaluator_Or>(type=test-or, or, "0", "1")`,
		xml: pairTest("eval-or", "test-or", "or", "0", "1"),
	}, {
		n:   15,
		cc:  `pair_test<Evaluator_Or>(type=test-or, or, "true", "true")`,
		xml: pairTest("eval-or", "test-or", "or", "true", "true"),
	}, {
		n:   16,
		cc:  `pair_test<Evaluator_Or>(type=test-or, or, "", "")`,
		xml: pairTest("eval-or", "test-or", "or", "", ""),
	}, {
		n:   17,
		cc:  `prefix_test<Evaluator_Not>(type=test-not, not, "0")`,
		xml: prefixTest("eval-not", "test-not", "not", "0"),
	}, {
		n:   18,
		cc:  `prefix_test<Evaluator_Not>(type=test-not, not, "1")`,
		xml: prefixTest("eval-not", "test-not", "not", "1"),
	}, {
		n:   19,
		cc:  `prefix_test<Evaluator_Not>(type=test-not, not, "false")`,
		xml: prefixTest("eval-not", "test-not", "not", "false"),
	}, {
		n:   20,
		cc:  `prefix_test<Evaluator_Not>(type=test-not, not, "")`,
		xml: prefixTest("eval-not", "test-not", "not", ""),
	}, {
		// 21 to 25 are the equality rule: two numbers are equal when their
		// numeric values are, and a trailing space stops a string from being
		// a number at all.
		n:   21,
		cc:  `pair_test<Evaluator_Equal>(type=test-equal, equal, "9.5", "9.50")`,
		xml: pairTest("eval-equal", "test-equal", "equal", "9.5", "9.50"),
	}, {
		n:   22,
		cc:  `pair_test<Evaluator_Equal>(type=test-equal, equal, "99", "099")`,
		xml: pairTest("eval-equal", "test-equal", "equal", "99", "099"),
	}, {
		n:   23,
		cc:  `pair_test<Evaluator_Equal>(type=test-equal, equal, "nine", "nine")`,
		xml: pairTest("eval-equal", "test-equal", "equal", "nine", "nine"),
	}, {
		n:   24,
		cc:  `pair_test<Evaluator_Equal>(type=test-equal, equal, "nine", "nine ")`,
		xml: pairTest("eval-equal", "test-equal", "equal", "nine", "nine "),
	}, {
		n:   25,
		cc:  `pair_test<Evaluator_Equal>(type=test-equal, equal, "99", "99 ")`,
		xml: pairTest("eval-equal", "test-equal", "equal", "99", "99 "),
	}, {
		n:   26,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "9.5", "10")`,
		xml: pairTest("eval-less", "test-less", "less", "9.5", "10"),
	}, {
		n:   27,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "9", "10.1")`,
		xml: pairTest("eval-less", "test-less", "less", "9", "10.1"),
	}, {
		n:   28,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "9", "10")`,
		xml: pairTest("eval-less", "test-less", "less", "9", "10"),
	}, {
		n:   29,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "10", "9")`,
		xml: pairTest("eval-less", "test-less", "less", "10", "9"),
	}, {
		n:   30,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "a", "b")`,
		xml: pairTest("eval-less", "test-less", "less", "a", "b"),
	}, {
		n:   31,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "b", "a")`,
		xml: pairTest("eval-less", "test-less", "less", "b", "a"),
	}, {
		// A number is less than a string, whatever the two are.
		n:   32,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, "1", "a")`,
		xml: pairTest("eval-less", "test-less", "less", "1", "a"),
	}, {
		n:   33,
		cc:  `pair_test<Evaluator_Less>(type=test-less, less, " ", "1")`,
		xml: pairTest("eval-less", "test-less", "less", " ", "1"),
	}, {
		n:   34,
		cc:  `pair_test<Evaluator_Less_Equal>(type=test-less-equal, less-equal, "a", "a.0")`,
		xml: pairTest("eval-less-equal", "test-less-equal", "less-equal", "a", "a.0"),
	}, {
		n:   35,
		cc:  `pair_test<Evaluator_Less_Equal>(type=test-less-equal, less-equal, "a.0", "a")`,
		xml: pairTest("eval-less-equal", "test-less-equal", "less-equal", "a.0", "a"),
	}, {
		n:   36,
		cc:  `pair_test<Evaluator_Less_Equal>(type=test-less-equal, less-equal, "a", "a")`,
		xml: pairTest("eval-less-equal", "test-less-equal", "less-equal", "a", "a"),
	}, {
		n:   37,
		cc:  `pair_test<Evaluator_Less_Equal>(type=test-less-equal, less-equal, "9.0", "9")`,
		xml: pairTest("eval-less-equal", "test-less-equal", "less-equal", "9.0", "9"),
	}, {
		n:   38,
		cc:  `pair_test<Evaluator_Less_Equal>(type=test-less-equal, less-equal, "9.1", "9")`,
		xml: pairTest("eval-less-equal", "test-less-equal", "less-equal", "9.1", "9"),
	}, {
		n:   39,
		cc:  `pair_test<Evaluator_Less_Equal>(type=test-less-equal, less-equal, "9", "10")`,
		xml: pairTest("eval-less-equal", "test-less-equal", "less-equal", "9", "10"),
	}, {
		n:   40,
		cc:  `pair_test<Evaluator_Greater>(type=test-greater, greater, "a", "a.0")`,
		xml: pairTest("eval-greater", "test-greater", "greater", "a", "a.0"),
	}, {
		n:   41,
		cc:  `pair_test<Evaluator_Greater>(type=test-greater, greater, "a.0", "a")`,
		xml: pairTest("eval-greater", "test-greater", "greater", "a.0", "a"),
	}, {
		n:   42,
		cc:  `pair_test<Evaluator_Greater>(type=test-greater, greater, "a", "a")`,
		xml: pairTest("eval-greater", "test-greater", "greater", "a", "a"),
	}, {
		n:   43,
		cc:  `pair_test<Evaluator_Greater>(type=test-greater, greater, "9", "10")`,
		xml: pairTest("eval-greater", "test-greater", "greater", "9", "10"),
	}, {
		n:   44,
		cc:  `pair_test<Evaluator_Greater>(type=test-greater, greater, "9.0", "9")`,
		xml: pairTest("eval-greater", "test-greater", "greater", "9.0", "9"),
	}, {
		n:   45,
		cc:  `pair_test<Evaluator_Greater>(type=test-greater, greater, "10", "9")`,
		xml: pairTest("eval-greater", "test-greater", "greater", "10", "9"),
	}, {
		n:   46,
		cc:  `pair_test<Evaluator_Greater_Equal>(type=test-gr-equal, greater-equal, "a", "a.0")`,
		xml: pairTest("eval-greater-equal", "test-gr-equal", "greater-equal", "a", "a.0"),
	}, {
		n:   47,
		cc:  `pair_test<Evaluator_Greater_Equal>(type=test-gr-equal, greater-equal, "a.0", "a")`,
		xml: pairTest("eval-greater-equal", "test-gr-equal", "greater-equal", "a.0", "a"),
	}, {
		n:   48,
		cc:  `pair_test<Evaluator_Greater_Equal>(type=test-gr-equal, greater-equal, "a", "a")`,
		xml: pairTest("eval-greater-equal", "test-gr-equal", "greater-equal", "a", "a"),
	}, {
		n:   49,
		cc:  `pair_test<Evaluator_Greater_Equal>(type=test-gr-equal, greater-equal, "9", "10")`,
		xml: pairTest("eval-greater-equal", "test-gr-equal", "greater-equal", "9", "10"),
	}, {
		n:   50,
		cc:  `pair_test<Evaluator_Greater_Equal>(type=test-gr-equal, greater-equal, "9.0", "9")`,
		xml: pairTest("eval-greater-equal", "test-gr-equal", "greater-equal", "9.0", "9"),
	}, {
		n:   51,
		cc:  `pair_test<Evaluator_Greater_Equal>(type=test-gr-equal, greater-equal, "10", "9")`,
		xml: pairTest("eval-greater-equal", "test-gr-equal", "greater-equal", "10", "9"),
	}, {
		n:   52,
		cc:  `pair_test<Evaluator_Plus>(type=test-plus, sum, "5.5", "3.5")`,
		xml: pairTest("eval-plus", "test-plus", "sum", "5.5", "3.5"),
	}, {
		// A trailing space stops "0 " from being a number, so the sum is a
		// string concatenation instead.
		n:   53,
		cc:  `pair_test<Evaluator_Plus>(type=test-plus, sum, "1", "0 ")`,
		xml: pairTest("eval-plus", "test-plus", "sum", "1", "0 "),
	}, {
		n:   54,
		cc:  `pair_test<Evaluator_Plus>(type=test-plus, sum, " 1", "10")`,
		xml: pairTest("eval-plus", "test-plus", "sum", " 1", "10"),
	}, {
		n:   55,
		cc:  `pair_test<Evaluator_Plus>(type=test-plus, sum, " 1", "2_")`,
		xml: pairTest("eval-plus", "test-plus", "sum", " 1", "2_"),
	}, {
		// Both are integers, and the sum stays exact: the C++ adds int64s
		// when it can, and only falls back to double when it cannot.
		n:   56,
		cc:  `pair_test<Evaluator_Plus>(type=test-plus, sum, "100000000000000000", "1")`,
		xml: pairTest("eval-plus", "test-plus", "sum", "100000000000000000", "1"),
	}, {
		n:   57,
		cc:  `pair_test<Evaluator_Times>(type=test-times, product, "2", "6.5")`,
		xml: pairTest("eval-times", "test-times", "product", "2", "6.5"),
	}, {
		n:   58,
		cc:  `pair_test<Evaluator_Times>(type=test-times, product, "_2", "7")`,
		xml: pairTest("eval-times", "test-times", "product", "_2", "7"),
	}, {
		n:   59,
		cc:  `pair_test<Evaluator_Minus>(type=test-minus, difference, "2", "5")`,
		xml: pairTest("eval-minus", "test-minus", "difference", "2", "5"),
	}, {
		n:   60,
		cc:  `pair_test<Evaluator_Minus>(type=test-minus, difference, "_2", "5")`,
		xml: pairTest("eval-minus", "test-minus", "difference", "_2", "5"),
	}, {
		n: 61,
		cc: `pair_test<Evaluator_Minus>(type=test-minus, difference, ` +
			`"100000000000000001", "100000000000000000")`,
		xml: pairTest("eval-minus", "test-minus", "difference",
			"100000000000000001", "100000000000000000"),
	}, {
		n:   62,
		cc:  `prefix_test<Evaluator_Negate>(type=test-minus, negation, "3.14")`,
		xml: prefixTest("eval-negate", "test-minus", "negation", "3.14"),
	}, {
		n:   63,
		cc:  `prefix_test<Evaluator_Negate>(type=test-minus, negation, "-3.")`,
		xml: prefixTest("eval-negate", "test-minus", "negation", "-3."),
	}, {
		n:   64,
		cc:  `prefix_test<Evaluator_Negate>(type=test-minus, negation, "100000000000000000")`,
		xml: prefixTest("eval-negate", "test-minus", "negation", "100000000000000000"),
	}, {
		n:   65,
		cc:  `prefix_test<Evaluator_Negate>(type=test-minus, negation, "one")`,
		xml: prefixTest("eval-negate", "test-minus", "negation", "one"),
	}, {
		n:   66,
		cc:  `pair_test<Evaluator_Divided>(type=test-divided, quotient, "8", "9")`,
		xml: pairTest("eval-divided-by", "test-divided", "quotient", "8", "9"),
	}, {
		n:   67,
		cc:  `pair_test<Evaluator_Divided>(type=test-divided, quotient, "_8", "9")`,
		xml: pairTest("eval-divided-by", "test-divided", "quotient", "_8", "9"),
	}, {
		// u() over a set of four elements: a key that every element agrees on
		// gives its value, a key they disagree on gives "< multiple values
		// found >", and a key no element has gives "".
		n:   68,
		cc:  `union_value_test(type=union-value, from=_, ref=1)`,
		xml: aggregatorTest("eval-union", "union-value", "_", 1, 1, "node_key", "way_key", "relation_key", "unused_key"),
	}, {
		n:   69,
		cc:  `union_value_test(type=union-value, from=foo, ref=1)`,
		xml: aggregatorTest("eval-union", "union-value", "foo", 1, 1, "node_key", "way_key", "relation_key", "unused_key"),
	}, {
		n:  70,
		cc: `min_value_test(type=min-value, from=_, ref1=7, ref2=14)`,
		xml: aggregatorTest("eval-min", "min-value", "_", 7, 14,
			"node_key_7", "way_key_7", "relation_key_7", "unused_key_7"),
	}, {
		// Case 71 is case 70 again — the driver calls the same function with
		// the same arguments twice.
		n:  71,
		cc: `min_value_test(type=min-value, from=_, ref1=7, ref2=14)`,
		xml: aggregatorTest("eval-min", "min-value", "_", 7, 14,
			"node_key_7", "way_key_7", "relation_key_7", "unused_key_7"),
	}, {
		n:  72,
		cc: `max_value_test(type=max-value, from=_, ref1=7, ref2=14)`,
		xml: aggregatorTest("eval-umax", "max-value", "_", 7, 14,
			"node_key_7", "way_key_7", "relation_key_7", "unused_key_7"),
	}, {
		n:  73,
		cc: `max_value_test(type=max-value, from=_, ref1=7, ref2=14)`,
		xml: aggregatorTest("eval-umax", "max-value", "_", 7, 14,
			"node_key_7", "way_key_7", "relation_key_7", "unused_key_7"),
	}, {
		n:  74,
		cc: `set_value_test(type=value-set, from=_, ref1=7, ref2=14)`,
		xml: aggregatorTest("eval-set", "value-set", "_", 7, 14,
			"node_key_7", "way_key_7", "relation_key_7", "unused_key_7"),
	}, {
		n:  75,
		cc: `set_value_test(type=value-set, from=_, ref1=7, ref2=14)`,
		xml: aggregatorTest("eval-set", "value-set", "_", 7, 14,
			"node_key_7", "way_key_7", "relation_key_7", "unused_key_7"),
	}, {
		// Case 76 is translated (valueIDTypeTest) and left out: its expected
		// file is wrong at a node-id offset of 0. See the file doc comment.
		n:   77,
		cc:  `key_id_test(type=key-id, from=_, ref=0) -- id from a literal`,
		xml: keyIDTest("key-id", "_", 0),
	}, {
		n:   78,
		cc:  `key_id_test(type=key-id, from=_, ref=1) -- id from max(id())`,
		xml: keyIDTest("key-id", "_", 1),
	}, {
		n: 79,
		cc: `number_test(type=test-number) -- number() and is_num() over ` +
			`"-.", "3.", "1e12", "-42" and ""`,
		xml: endomorphismTest("test-number",
			[3]string{"nan", "eval-number", "-."},
			[3]string{"three", "eval-number", "3."},
			[3]string{"one_trillion", "eval-number", "1e12"},
			[3]string{"minus_fourty-two", "eval-number", "-42"},
			[3]string{"is_nan", "eval-is-number", "-."},
			[3]string{"is_three", "eval-is-number", "3."},
			[3]string{"is_one_trillion", "eval-is-number", "1e12"},
			[3]string{"is_minus_fourty-two", "eval-is-number", "-42"},
			[3]string{"empty_isnt_num", "eval-is-number", ""},
		),
	}, {
		n:  80,
		cc: `date_test(type=test-date) -- date() and is_date() over four spellings`,
		xml: endomorphismTest("test-date",
			[3]string{"year_only", "eval-date", "2006"},
			[3]string{"year_month_day", "eval-date", "2012-09-13"},
			[3]string{"full_iso", "eval-date", "2013-01-02T12:30:45Z"},
			[3]string{"nonsense", "eval-date", "christmas_day"},
			[3]string{"is_year", "eval-is-date", "2006"},
			[3]string{"is_year_month_day", "eval-is-date", "2012-09-13"},
			[3]string{"is_full_iso", "eval-is-date", "2013-01-02T12:30:45Z"},
			[3]string{"is_nonsense", "eval-is-date", "christmas_day"},
			[3]string{"empty_isnt_date", "eval-is-date", ""},
		),
	}, {
		n:  81,
		cc: `suffix_test(type=test-suffix) -- what suffix() keeps of nine strings`,
		xml: endomorphismTest("test-suffix",
			[3]string{"empty", "eval-suffix", ""},
			[3]string{"pure", "eval-suffix", "1e100"},
			[3]string{"unit", "eval-suffix", "5.5m"},
			[3]string{"whitespace", "eval-suffix", "200 "},
			[3]string{"whitespace_and_unit", "eval-suffix", "40 m/s"},
			[3]string{"second_number", "eval-suffix", "4 2"},
			[3]string{"comma_sep_number", "eval-suffix", "3,14"},
			[3]string{"possible_exp", "eval-suffix", "1e"},
			[3]string{"misc", "eval-suffix", "9 3/4"},
		),
	}, {
		n:   82,
		cc:  `lrs_test(type=test-lrs) -- the whole lrs_* family, 57 properties`,
		xml: lrsCase,
	}, {
		n:   83,
		cc:  `triple_test(type=test-ternary, ternary, "1", "A", "B")`,
		xml: tripleTest("test-ternary", "ternary", "1", "A", "B"),
	}, {
		n:   84,
		cc:  `triple_test(type=test-ternary, ternary, "false", "A", "B")`,
		xml: tripleTest("test-ternary", "ternary", "false", "A", "B"),
	}, {
		n:   85,
		cc:  `triple_test(type=test-ternary, ternary, "0", "A", "B")`,
		xml: tripleTest("test-ternary", "ternary", "0", "A", "B"),
	}, {
		n:   86,
		cc:  `triple_test(type=test-ternary, ternary, "", "A", "B")`,
		xml: tripleTest("test-ternary", "ternary", "", "A", "B"),
	}, {
		// One tag per key of the whole source set, whose value is the
		// set-wide value of that key. The four elements are node 7, way 7,
		// relation 7 and node 14; node_key_7 is the only key two of them
		// carry, and it is the only value with a ";" in it.
		n:   87,
		cc:  `generic_key_test(type=generic-key, from=_, 7, 14, const=false, exclude=false)`,
		xml: genericKeyTest("generic-key", "_", 7, 14, false, false),
	}, {
		// The same over a named set, which the aggregator and the set-prop
		// both point at.
		n:   88,
		cc:  `generic_key_test(type=generic-key, from=foo, 7, 14, const=false, exclude=false)`,
		xml: genericKeyTest("generic-key", "foo", 7, 14, false, false),
	}, {
		// A sibling set-prop claims "way_key", so the generic one skips it —
		// and since that sibling has no evaluator of its own (it is the
		// delete form), the key is missing from the result entirely.
		n:   89,
		cc:  `generic_key_test(type=generic-key, from=_, 7, 14, const=false, exclude=true)`,
		xml: genericKeyTest("generic-key", "_", 7, 14, false, true),
	}, {
		// The value evaluator is a constant, which shows that the key set and
		// the value are computed independently: every key gets "...".
		n:   90,
		cc:  `generic_key_test(type=generic-key, from=_, 7, 14, const=true, exclude=false)`,
		xml: genericKeyTest("generic-key", "_", 7, 14, true, false),
	}, {
		n:   91,
		cc:  `make_point_test(type=make-point, ref=7, lat=51.25, lon=7.15)`,
		xml: makePointTest("make-point", 7, "51.25", "7.15"),
	}, {
		// A latitude outside the range: the point is built anyway and the
		// coordinate comes out as it was given.
		n:   92,
		cc:  `make_point_test(type=make-point-invalid-north, ref=7, lat=91.25, lon=7.15)`,
		xml: makePointTest("make-point-invalid-north", 7, "91.25", "7.15"),
	}, {
		n:   93,
		cc:  `make_point_test(type=make-point-invalid-east, ref=7, lat=51.25, lon=187.15)`,
		xml: makePointTest("make-point-invalid-east", 7, "51.25", "187.15"),
	}, {
		// The longitude is computed from the set: .0000001 * max(length()) of
		// node 34, way 34 and relation 34.
		n:   94,
		cc:  `make_point_test(type=make-point-dependencies, ref=34, lat=51.25, lon=from the set)`,
		xml: makePointTest("make-point-dependencies", 34, "51.25", ""),
	}, {
		// Zero points: the linestring has nothing to build, and the element
		// prints without a geometry.
		n:   95,
		cc:  `make_linestring_test(type=make-linestring, ref=7, num_points=0)`,
		xml: makeLinestringTest("make-linestring", 7, 0),
	}, {
		// One point: a linestring of one point is a point.
		n:   96,
		cc:  `make_linestring_test(type=make-linestring, ref=7, num_points=1)`,
		xml: makeLinestringTest("make-linestring", 7, 1),
	}, {
		n:   97,
		cc:  `make_linestring_test(type=make-linestring, ref=7, num_points=2)`,
		xml: makeLinestringTest("make-linestring", 7, 2),
	}, {
		n:   98,
		cc:  `make_linestring_test(type=make-linestring, ref=7, num_points=3)`,
		xml: makeLinestringTest("make-linestring", 7, 3),
	}, {
		n:   99,
		cc:  `make_linestring_test(type=make-linestring, ref=34, num_points=4)`,
		xml: makeLinestringTest("make-linestring", 34, 4),
	}, {
		n:   100,
		cc:  `make_polygon_test(type=make-polygon, ref=7, num_points=0)`,
		xml: makePolygonTest("make-polygon", 7, 0),
	}, {
		n:   101,
		cc:  `make_polygon_test(type=make-polygon, ref=7, num_points=1)`,
		xml: makePolygonTest("make-polygon", 7, 1),
	}, {
		n:   102,
		cc:  `make_polygon_test(type=make-polygon, ref=7, num_points=2)`,
		xml: makePolygonTest("make-polygon", 7, 2),
	}, {
		// Three points: the first closed polygon, and the first one whose
		// right-hand-rule orientation can be wrong.
		n:   103,
		cc:  `make_polygon_test(type=make-polygon, ref=7, num_points=3)`,
		xml: makePolygonTest("make-polygon", 7, 3),
	}, {
		n:   104,
		cc:  `make_polygon_test(type=make-polygon, ref=34, num_points=4)`,
		xml: makePolygonTest("make-polygon", 34, 4),
	}, {
		n:   105,
		cc:  `make_polygon_test(type=make-polygon, ref=34, num_points=5)`,
		xml: makePolygonTest("make-polygon", 34, 5),
	}, {
		// The sixth level adds a second, smaller line inside the first: one
		// polygon of two rings.
		n:   106,
		cc:  `make_polygon_test(type=make-polygon, ref=34, num_points=6)`,
		xml: makePolygonTest("make-polygon", 34, 6),
	}, {
		n:   107,
		cc:  `make_polygon_date_line_test(type=make-polygon)`,
		xml: makePolygonDateLineTest("make-polygon"),
	}, {
		// Eleven polygons whose edges meet at a point, at a vertex, or twice
		// over. This is the case the right-hand-rule construction is for.
		n:   108,
		cc:  `make_polygon_intersection_test_1(type=make-polygon) -- 11 polygons`,
		xml: makePolygonIntersectionTest1("make-polygon"),
	}, {
		// The same two-line polygon under all 24 orderings of its four
		// longitudes: every one of them must give the same shape.
		n:   109,
		cc:  `make_polygon_intersection_test_2(type=make-polygon) -- 24 polygons`,
		xml: makePolygonIntersectionTest2("make-polygon"),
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
	}, {
		n:   131,
		cc:  `triple_geom_test(type=test-ternary, ternary-geom, "1")`,
		xml: tripleGeomTest("test-ternary", "1"),
	}, {
		n:   132,
		cc:  `triple_geom_test(type=test-ternary, ternary-geom, "0")`,
		xml: tripleGeomTest("test-ternary", "0"),
	}, {
		n:  133,
		cc: `abs_test(type=test-abs) -- abs() over seven numbers`,
		xml: endomorphismTest("test-abs",
			[3]string{"nan", "eval-abs", "-."},
			[3]string{"pi", "eval-abs", "3.14"},
			[3]string{"minus_pi", "eval-abs", "-3.14"},
			[3]string{"one_trillion", "eval-abs", "1e12"},
			[3]string{"minus_one_trillion", "eval-abs", "-1e12"},
			[3]string{"fourty-two", "eval-abs", "42"},
			[3]string{"minus_fourty-two", "eval-abs", "-42"},
		),
	},
}

// lrsCase is case 82 (lrs_test, make.test.cc:665-960), which is one make with
// 57 properties: lrs_in, lrs_isect, lrs_union, lrs_max and lrs_min over
// literal semicolon-separated lists.
var lrsCase = lrsTest("test-lrs",
	[]string{"lrs_in_1_positive", "eval-lrs-in", "a", "a"},
	[]string{"lrs_in_1_negative", "eval-lrs-in", "z", "a"},
	[]string{"lrs_in_2_positive_1", "eval-lrs-in", "a", "a;b"},
	[]string{"lrs_in_2_positive_2", "eval-lrs-in", "b", "a;b"},
	[]string{"lrs_in_2_negative", "eval-lrs-in", "z", "a;b"},
	[]string{"lrs_in_3_positive_1", "eval-lrs-in", "a  ", "a;b;c"},
	[]string{"lrs_in_3_positive_2", "eval-lrs-in", "b", "a;b;c"},
	[]string{"lrs_in_3_positive_3", "eval-lrs-in", "  c", "a;b;c"},
	[]string{"lrs_in_3_negative", "eval-lrs-in", "z", "a;b;c"},
	[]string{"lrs_in_space_1", "eval-lrs-in", "", "a;  ;c"},
	[]string{"lrs_in_space_2", "eval-lrs-in", "  ", "a;;c"},
	[]string{"lrs_in_space_3", "eval-lrs-in", "  ", "\t"},
	[]string{"lrs_in_space_4", "eval-lrs-in", "  ", ""},
	[]string{"lrs_isect_self_11", "eval-lrs-isect", " foo", "foo "},
	[]string{"lrs_isect_self_12", "eval-lrs-isect", "\t", "\n"},
	[]string{"lrs_isect_self_21", "eval-lrs-isect", "a;b", "b;a"},
	[]string{"lrs_isect_self_22", "eval-lrs-isect", "a ; b", "b ; a"},
	[]string{"lrs_isect_self_23", "eval-lrs-isect", " a;b ", " b;a "},
	[]string{"lrs_isect_self_24", "eval-lrs-isect", "a;a", "a;a"},
	[]string{"lrs_isect_self_31", "eval-lrs-isect", "a;b;c", "b;c;a"},
	[]string{"lrs_isect_self_32", "eval-lrs-isect", " a; b;c ", " c;a ;b "},
	[]string{"lrs_isect_self_33", "eval-lrs-isect", "a;b;b", "b;a;a"},
	[]string{"lrs_isect_zero_1", "eval-lrs-isect", "a;b", "c;d"},
	[]string{"lrs_isect_zero_2", "eval-lrs-isect", "a;b", ""},
	[]string{"lrs_isect_one_1", "eval-lrs-isect", "a;b;c", "d;a;e"},
	[]string{"lrs_isect_one_2", "eval-lrs-isect", "a;b;c", "d;b;e"},
	[]string{"lrs_isect_two_1", "eval-lrs-isect", "a;b;c", "c;d;b"},
	[]string{"lrs_isect_two_2", "eval-lrs-isect", "a;;b", "a; "},
	[]string{"lrs_union_self_11", "eval-lrs-union", " foo", "foo "},
	[]string{"lrs_union_self_12", "eval-lrs-union", "\t", "\n"},
	[]string{"lrs_union_self_21", "eval-lrs-union", "a;b", "b;a"},
	[]string{"lrs_union_self_22", "eval-lrs-union", "a ; b", "b ; a"},
	[]string{"lrs_union_self_23", "eval-lrs-union", " a;b ", " b;a "},
	[]string{"lrs_union_self_24", "eval-lrs-union", "a;a", "a;a"},
	[]string{"lrs_union_self_31", "eval-lrs-union", "a;b;c", "b;c;a"},
	[]string{"lrs_union_self_32", "eval-lrs-union", " a; b;c ", " c;a ;b "},
	[]string{"lrs_union_self_33", "eval-lrs-union", "a;b;b", "b;a;a"},
	[]string{"lrs_union_disjoint_1", "eval-lrs-union", "a;b", "c;d"},
	[]string{"lrs_union_zero_1", "eval-lrs-union", "a;b", ""},
	[]string{"lrs_union_one_1", "eval-lrs-union", "a;b;c", "d;a;e"},
	[]string{"lrs_union_one_2", "eval-lrs-union", "a;b;c", "d;b;e"},
	[]string{"lrs_union_two_1", "eval-lrs-union", "a;b;c", "c;d;b"},
	[]string{"lrs_union_two_2", "eval-lrs-union", "a;b", "a; "},
	[]string{"lrs_max_one_1", "eval-lrs-max", "  foo"},
	[]string{"lrs_max_one_2", "eval-lrs-max", "foo  "},
	[]string{"lrs_max_one_3", "eval-lrs-max", "1e3"},
	[]string{"lrs_max_one_4", "eval-lrs-max", "100000000000000001"},
	[]string{"lrs_max_two_1", "eval-lrs-max", "a;b"},
	[]string{"lrs_max_two_2", "eval-lrs-max", "9;10"},
	[]string{"lrs_max_two_3", "eval-lrs-max", "1e-2;1e-1"},
	[]string{"lrs_max_two_4", "eval-lrs-max", "9 bis;10 bis"},
	[]string{"lrs_max_three_1", "eval-lrs-max", "a;b;c"},
	[]string{"lrs_max_three_2", "eval-lrs-max", ".;9;10"},
	[]string{"lrs_min_one_1", "eval-lrs-min", "  foo"},
	[]string{"lrs_min_one_2", "eval-lrs-min", "foo  "},
	[]string{"lrs_min_one_3", "eval-lrs-min", "1e3"},
	[]string{"lrs_min_one_4", "eval-lrs-min", "100000000000000001"},
	[]string{"lrs_min_two_1", "eval-lrs-min", "a;b"},
	[]string{"lrs_min_two_2", "eval-lrs-min", "9;10"},
	[]string{"lrs_min_two_3", "eval-lrs-min", "1e-2;1e-1"},
	[]string{"lrs_min_two_4", "eval-lrs-min", "9 bis;10 bis"},
	[]string{"lrs_min_three_1", "eval-lrs-min", "a;b;c"},
	[]string{"lrs_min_three_2", "eval-lrs-min", "a;9;10"},
)

func TestMakeUnitCases(t *testing.T) {
	runUnitCases(t, "make", makeCases)
}
