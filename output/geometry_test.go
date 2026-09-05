// These tests cover the geometry-bearing branches of output_xml.cc: the ones
// an OSM element can reach, which Phase 16a added — print_bounds' <bounds>
// and <center>, the per-nd coordinates of a way, and the per-member
// coordinates of a relation with the nested <nd> form a way member takes —
// and, at the end of the file, print_geometry, which Phase 16b added and
// which only a derived element reaches. They live in a file of their own so
// xml_test.go stays what it was.
package output_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/output"
)

// geomMode is what `out geom` sets: GEOMETRY and BOUNDS together
// (print.cc:117-118), on top of the body mode.
const geomMode = bodyMode | output.ModeGeometry | output.ModeBounds

func known(lat, lon float64) geometry.Position {
	return geometry.Position{Lat: lat, Lon: lon, Known: true}
}

var wayOfThree = datatypes.WaySkeleton{ID: 5, NodeRefs: []datatypes.ObjectID{1, 2, 3}}

// TestWayGeomWritesBoundsAndPerNdCoordinates pins the whole shape of
// `out geom` on a way: print_bounds runs first, then print_members writes a
// lat/lon pair on each <nd>.
func TestWayGeomWritesBoundsAndPerNdCoordinates(t *testing.T) {
	geom := geometry.Way([]geometry.Position{known(51, 7), known(50, 8), known(52, 6)})
	got := render(func(x *output.XML) { x.PrintWay(wayOfThree, geom, nil, geomMode) })
	want := "  <way id=\"5\">\n" +
		"    <bounds minlat=\"50.0000000\" minlon=\"6.0000000\"" +
		" maxlat=\"52.0000000\" maxlon=\"8.0000000\"/>\n" +
		"    <nd ref=\"1\" lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"    <nd ref=\"2\" lat=\"50.0000000\" lon=\"8.0000000\"/>\n" +
		"    <nd ref=\"3\" lat=\"52.0000000\" lon=\"6.0000000\"/>\n" +
		"  </way>\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestWayGeomLeavesAMissingCoordinateOff pins the Partial_Way_Geometry case:
// the node reference keeps its <nd> element and loses only its coordinates.
func TestWayGeomLeavesAMissingCoordinateOff(t *testing.T) {
	geom := geometry.Way([]geometry.Position{known(51, 7), {}, known(52, 6)})
	got := render(func(x *output.XML) { x.PrintWay(wayOfThree, geom, nil, geomMode) })
	if !strings.Contains(got, "<nd ref=\"2\"/>\n") {
		t.Errorf("expected a bare <nd> for the missing node, got:\n%s", got)
	}
	if !strings.Contains(got, "<nd ref=\"1\" lat=\"51.0000000\" lon=\"7.0000000\"/>") {
		t.Errorf("expected the known neighbours to keep their coordinates, got:\n%s", got)
	}
}

// TestWayBbWritesBoundsAndNoCoordinates pins `out bb`: the geometry is a
// Bbox_Geometry, which has no per-position data at all, so the <nd> elements
// stay bare.
func TestWayBbWritesBoundsAndNoCoordinates(t *testing.T) {
	geom := geometry.Box(geometry.Bbox{South: 50, West: 6, North: 52, East: 8})
	got := render(func(x *output.XML) {
		x.PrintWay(wayOfThree, geom, nil, bodyMode|output.ModeBounds)
	})
	want := "  <way id=\"5\">\n" +
		"    <bounds minlat=\"50.0000000\" minlon=\"6.0000000\"" +
		" maxlat=\"52.0000000\" maxlon=\"8.0000000\"/>\n" +
		"    <nd ref=\"1\"/>\n    <nd ref=\"2\"/>\n    <nd ref=\"3\"/>\n" +
		"  </way>\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestWayCenterWritesACenter pins `out center`, whose geometry is a
// Point_Geometry: print_bounds falls through to its second branch.
func TestWayCenterWritesACenter(t *testing.T) {
	got := render(func(x *output.XML) {
		x.PrintWay(wayOfThree, geometry.Point(51, 7), nil, bodyMode|output.ModeCenter)
	})
	if !strings.Contains(got, "    <center lat=\"51.0000000\" lon=\"7.0000000\"/>\n") {
		t.Errorf("expected a <center>, got:\n%s", got)
	}
	if strings.Contains(got, "<bounds") {
		t.Errorf("the CENTER bit alone must not write <bounds>: %s", got)
	}
}

// TestBoundsWinsOverCenter pins that print_bounds' two branches are
// exclusive and in that order. Both bits set gives <bounds> alone.
func TestBoundsWinsOverCenter(t *testing.T) {
	geom := geometry.Box(geometry.Bbox{South: 50, West: 6, North: 52, East: 8})
	got := render(func(x *output.XML) {
		x.PrintWay(wayOfThree, geom, nil, bodyMode|output.ModeBounds|output.ModeCenter)
	})
	if strings.Contains(got, "<center") {
		t.Errorf("BOUNDS should have won: %s", got)
	}
}

// TestCenterIsReachedWhenThereIsNoBbox pins the other half of that order: the
// C++ tests `BOUNDS && has_bbox()` and only then `CENTER && has_center()`, so
// a geometry with no box still reaches the second branch.
func TestCenterIsReachedWhenThereIsNoBbox(t *testing.T) {
	got := render(func(x *output.XML) {
		x.PrintWay(wayOfThree, geometry.Null(), nil, bodyMode|output.ModeBounds|output.ModeCenter)
	})
	if strings.Contains(got, "<bounds") || strings.Contains(got, "<center") {
		t.Errorf("a null geometry writes neither element: %s", got)
	}
}

// TestPerNdCoordinatesHaveNoModeGateOfTheirOwn pins something easy to get
// wrong by symmetry with <bounds> and <center>: print_members tests only
// has_faithful_way_geometry() and way_pos_is_valid(i), and never looks at the
// GEOMETRY bit (output_xml.cc:300). The bit is honored one layer earlier —
// make_way_geom builds a faithful geometry only when it is set, so `out body`
// hands this printer a Null_Geometry. TestBodyModeAsksForNoGeometry in
// statements/print is the other half of the pair.
func TestPerNdCoordinatesHaveNoModeGateOfTheirOwn(t *testing.T) {
	geom := geometry.Way([]geometry.Position{known(51, 7), known(50, 8), known(52, 6)})
	got := render(func(x *output.XML) { x.PrintWay(wayOfThree, geom, nil, bodyMode) })
	if !strings.Contains(got, "<nd ref=\"1\" lat=\"51.0000000\" lon=\"7.0000000\"/>") {
		t.Errorf("expected the coordinates the caller supplied, got:\n%s", got)
	}
	// The bounds bit is not set, so print_bounds still writes nothing.
	if strings.Contains(got, "<bounds") {
		t.Errorf("BOUNDS was not asked for: %s", got)
	}
	// And with the geometry the mode really implies, nothing changes at all.
	bare := render(func(x *output.XML) { x.PrintWay(wayOfThree, geometry.Null(), nil, bodyMode) })
	want := "  <way id=\"5\">\n    <nd ref=\"1\"/>\n    <nd ref=\"2\"/>\n    <nd ref=\"3\"/>\n  </way>\n"
	if bare != want {
		t.Errorf("got:\n%s\nwant:\n%s", bare, want)
	}
}

// TestWayGeomSelfClosesWhenThereIsNothingInside pins that <bounds> is one of
// the things that can open a way's inner element, and that a way with no node
// references and no box still self-closes.
func TestWayGeomSelfClosesWhenThereIsNothingInside(t *testing.T) {
	bare := datatypes.WaySkeleton{ID: 5}
	got := render(func(x *output.XML) { x.PrintWay(bare, geometry.Way(nil), nil, geomMode) })
	if got != "  <way id=\"5\"/>\n" {
		t.Errorf("got %q", got)
	}
}

var relOfThree = datatypes.RelationSkeleton{ID: 2, Members: []datatypes.RelationMember{
	{Type: "node", Ref: 1, Role: "one"},
	{Type: "way", Ref: 9, Role: "outer"},
	{Type: "relation", Ref: 4, Role: "sub"},
}}

// TestRelationGeomWritesEachMemberForm pins all three member forms of
// print_members' relation overload at once: a node member carries lat/lon
// attributes, a way member opens and holds one <nd> per position, and a
// relation member closes at once whatever the geometry says.
func TestRelationGeomWritesEachMemberForm(t *testing.T) {
	geom := geometry.Relation([]geometry.Geometry{
		geometry.Point(51, 7),
		geometry.Way([]geometry.Position{known(50, 8), known(52, 6)}),
		geometry.Null(),
	})
	got := render(func(x *output.XML) { x.PrintRelation(relOfThree, geom, nil, geomMode) })
	want := "  <relation id=\"2\">\n" +
		"    <bounds minlat=\"50.0000000\" minlon=\"6.0000000\"" +
		" maxlat=\"52.0000000\" maxlon=\"8.0000000\"/>\n" +
		"    <member type=\"node\" ref=\"1\" role=\"one\" lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"    <member type=\"way\" ref=\"9\" role=\"outer\">\n" +
		"      <nd lat=\"50.0000000\" lon=\"8.0000000\"/>\n" +
		"      <nd lat=\"52.0000000\" lon=\"6.0000000\"/>\n" +
		"    </member>\n" +
		"    <member type=\"relation\" ref=\"4\" role=\"sub\"/>\n" +
		"  </relation>\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestRelationWayMemberWithSomeCoordinatesWritesBareNds pins
// output_xml.cc:354-355: a way member that has any known position opens, and
// the positions it does not know become bare <nd/> elements — the only place
// in the format where an <nd> has neither ref nor coordinates.
func TestRelationWayMemberWithSomeCoordinatesWritesBareNds(t *testing.T) {
	rel := datatypes.RelationSkeleton{ID: 2, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 9},
	}}
	geom := geometry.Relation([]geometry.Geometry{
		geometry.Way([]geometry.Position{known(50, 8), {}, known(52, 6)}),
	})
	got := render(func(x *output.XML) { x.PrintRelation(rel, geom, nil, geomMode) })
	if !strings.Contains(got, "      <nd/>\n") {
		t.Errorf("expected a bare <nd/>, got:\n%s", got)
	}
}

// TestRelationWayMemberWithNoCoordinatesSelfCloses pins the has_some_geometry
// test: a way member none of whose positions are known writes a plain
// <member/> rather than opening an element full of bare <nd/>s.
func TestRelationWayMemberWithNoCoordinatesSelfCloses(t *testing.T) {
	rel := datatypes.RelationSkeleton{ID: 2, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 9},
	}}
	geom := geometry.Relation([]geometry.Geometry{
		geometry.Way([]geometry.Position{{}, {}}),
	})
	got := render(func(x *output.XML) { x.PrintRelation(rel, geom, nil, geomMode) })
	if !strings.Contains(got, "    <member type=\"way\" ref=\"9\" role=\"\"/>\n") {
		t.Errorf("expected a self-closing member, got:\n%s", got)
	}
}

// TestRelationWithoutFaithfulGeometryWritesPlainMembers pins the
// has_faithful_relation_geometry() gate: under `out bb` the geometry is a
// Bbox_Geometry, which has no components, so every member closes at once.
func TestRelationWithoutFaithfulGeometryWritesPlainMembers(t *testing.T) {
	geom := geometry.Box(geometry.Bbox{South: 50, West: 6, North: 52, East: 8})
	got := render(func(x *output.XML) {
		x.PrintRelation(relOfThree, geom, nil, bodyMode|output.ModeBounds)
	})
	want := "  <relation id=\"2\">\n" +
		"    <bounds minlat=\"50.0000000\" minlon=\"6.0000000\"" +
		" maxlat=\"52.0000000\" maxlon=\"8.0000000\"/>\n" +
		"    <member type=\"node\" ref=\"1\" role=\"one\"/>\n" +
		"    <member type=\"way\" ref=\"9\" role=\"outer\"/>\n" +
		"    <member type=\"relation\" ref=\"4\" role=\"sub\"/>\n" +
		"  </relation>\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestRelationNodeMemberWithNoKnownCoordinate pins the node half of the same
// gate: a component that has no center leaves the member without lat/lon.
func TestRelationNodeMemberWithNoKnownCoordinate(t *testing.T) {
	rel := datatypes.RelationSkeleton{ID: 2, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 1},
	}}
	geom := geometry.Relation([]geometry.Geometry{geometry.Null()})
	got := render(func(x *output.XML) { x.PrintRelation(rel, geom, nil, geomMode) })
	if got != "  <relation id=\"2\">\n    <member type=\"node\" ref=\"1\" role=\"\"/>\n  </relation>\n" {
		t.Errorf("got %q", got)
	}
}

// TestBoundsCrossingTheDateLine pins that the east-smaller-than-west
// convention survives serialization untouched: the format has no repair step,
// so what the value type computed is what the document says.
func TestBoundsCrossingTheDateLine(t *testing.T) {
	geom := geometry.Way([]geometry.Position{known(50, 179), known(51, -179)})
	got := render(func(x *output.XML) {
		x.PrintWay(wayOfThree, geom, nil, bodyMode|output.ModeBounds)
	})
	if !strings.Contains(got, "minlon=\"179.0000000\" maxlat=\"51.0000000\" maxlon=\"-179.0000000\"") {
		t.Errorf("expected east smaller than west, got:\n%s", got)
	}
}

// ---------------------------------------------------------------------
// print_geometry (Phase 16b)
// ---------------------------------------------------------------------

// The tests below cover print_geometry (output_xml.cc:191-284), which only a
// derived element reaches. It is a different function from print_bounds, with
// its own element names and its own indent.

func p(lat, lon float64) geo.Point { return geo.Point{Lat: lat, Lon: lon} }

func line(pts ...geo.Point) geometry.Geometry { return geometry.Linestring(pts) }

// derived renders one derived element carrying geom.
func derived(geom geometry.Geometry, tags []output.Tag, mode output.Mode) string {
	return render(func(x *output.XML) { x.PrintDerived("thing", 3, geom, tags, mode) })
}

// TestDerivedWithNoGeometrySelfCloses pins the answer for every derived
// element this repository could make before Phase 16b, and for an area, which
// print.cc hands a Null_Geometry outright.
func TestDerivedWithNoGeometrySelfCloses(t *testing.T) {
	if got := derived(geometry.Null(), nil, geomMode); got != "  <thing id=\"3\"/>\n" {
		t.Errorf("got %q", got)
	}
}

// TestDerivedPointWritesAPoint pins the fourth branch, which is reached by
// has_center() and not by any of the shape predicates.
func TestDerivedPointWritesAPoint(t *testing.T) {
	want := "  <thing id=\"3\">\n" +
		"    <point lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"  </thing>\n"
	if got := derived(geometry.Point(51, 7), nil, geomMode); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestDerivedLineWritesBareVertices pins the second branch. A <vertex> carries
// no ref, which is what tells it apart from a way's <nd>.
func TestDerivedLineWritesBareVertices(t *testing.T) {
	want := "  <thing id=\"3\">\n" +
		"    <vertex lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"    <vertex lat=\"52.0000000\" lon=\"8.0000000\"/>\n" +
		"  </thing>\n"
	if got := derived(line(p(51, 7), p(52, 8)), nil, geomMode); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestDerivedPolygonWrapsEachRingInALinestring pins the third branch, and
// that its vertices are indented one level further than the <linestring> that
// holds them.
func TestDerivedPolygonWrapsEachRingInALinestring(t *testing.T) {
	geom := geometry.FreePolygon([][]geo.Point{{p(51, 7), p(52, 8), p(51, 9)}})
	want := "  <thing id=\"3\">\n" +
		"    <linestring>\n" +
		"      <vertex lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"      <vertex lat=\"52.0000000\" lon=\"8.0000000\"/>\n" +
		"      <vertex lat=\"51.0000000\" lon=\"9.0000000\"/>\n" +
		"      <vertex lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"    </linestring>\n" +
		"  </thing>\n"
	if got := derived(geom, nil, geomMode); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestDerivedCompoundNestsAGroupPerComponent pins the first branch and its
// growing indent: a compound inside a compound is two levels deep.
func TestDerivedCompoundNestsAGroupPerComponent(t *testing.T) {
	geom := geometry.Compound([]geometry.Geometry{
		geometry.Point(51, 7),
		geometry.Compound([]geometry.Geometry{line(p(52, 8), p(53, 9))}),
	})
	want := "  <thing id=\"3\">\n" +
		"    <group>\n" +
		"      <point lat=\"51.0000000\" lon=\"7.0000000\"/>\n" +
		"    </group>\n" +
		"    <group>\n" +
		"      <group>\n" +
		"        <vertex lat=\"52.0000000\" lon=\"8.0000000\"/>\n" +
		"        <vertex lat=\"53.0000000\" lon=\"9.0000000\"/>\n" +
		"      </group>\n" +
		"    </group>\n" +
		"  </thing>\n"
	if got := derived(geom, nil, geomMode); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestDerivedEmptyCompoundOpensAndCloses pins the case that tells "a compound
// with nothing in it" from "no geometry at all": the first branch fires on the
// predicate alone, so the element gets a body and writes nothing into it. The
// C++'s own convert corpus prints exactly this for `trace(geom())` of an
// element that has no geometry.
func TestDerivedEmptyCompoundOpensAndCloses(t *testing.T) {
	want := "  <thing id=\"3\">\n  </thing>\n"
	if got := derived(geometry.Compound(nil), nil, geomMode); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestDerivedGeometryComesBeforeTags pins the order print_item writes the two
// in, which is the same order print_way writes <bounds> and <tag> in.
func TestDerivedGeometryComesBeforeTags(t *testing.T) {
	got := derived(geometry.Point(51, 7), []output.Tag{{K: "k", V: "v"}}, geomMode)
	if strings.Index(got, "<point") > strings.Index(got, "<tag") {
		t.Errorf("expected the geometry before the tags, got:\n%s", got)
	}
}

// TestDerivedGeometryNeedsTheGeometryBit pins that the first four branches are
// all gated on GEOMETRY: `out` and `out bb` reach neither the <point> nor the
// <vertex> form.
func TestDerivedGeometryNeedsTheGeometryBit(t *testing.T) {
	if got := derived(line(p(51, 7), p(52, 8)), nil, bodyMode); got != "  <thing id=\"3\"/>\n" {
		t.Errorf("got %q, want a self-closing element", got)
	}
}

// TestDerivedBoundsBranchIsReachedWithoutGeometry pins the fifth branch, which
// only `out bb` reaches, and its fixed four-space indent — the C++ reuses
// print_bounds' literal there rather than the indent argument.
func TestDerivedBoundsBranchIsReachedWithoutGeometry(t *testing.T) {
	mode := bodyMode | output.ModeBounds
	want := "  <thing id=\"3\">\n" +
		"    <bounds minlat=\"51.0000000\" minlon=\"7.0000000\"" +
		" maxlat=\"52.0000000\" maxlon=\"8.0000000\"/>\n" +
		"  </thing>\n"
	if got := derived(line(p(51, 7), p(52, 8)), nil, mode); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestDerivedCenterBranchIsReachedWithoutGeometryOrBounds pins the last one,
// which `out center` reaches.
func TestDerivedCenterBranchIsReachedWithoutGeometryOrBounds(t *testing.T) {
	mode := bodyMode | output.ModeCenter
	want := "  <thing id=\"3\">\n" +
		"    <center lat=\"51.5000000\" lon=\"7.5000000\"/>\n" +
		"  </thing>\n"
	if got := derived(line(p(51, 7), p(52, 8)), nil, mode); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
