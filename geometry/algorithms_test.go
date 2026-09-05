// These tests cover what geometry gained in Phase 16b: the length, trace and
// hull algorithms, the right-hand-rule polygon construction and the great
// circle interpolation it opens with.
//
// They assert on values — point lists and kinds — never on serialized text,
// which is CLAUDE.md's rule. The byte-level check of the same code is in
// engine, against the C++'s own make corpus.
package geometry_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
)

func pt(lat, lon float64) geo.Point { return geo.Point{Lat: lat, Lon: lon} }

// linesOf renders a geometry's lines as text, only so that a failing test can
// print them. Nothing is compared against a serialization format here.
func linesOf(lines [][]geo.Point) string {
	out := ""
	for _, line := range lines {
		out += "["
		for _, p := range line {
			out += fmt.Sprintf("(%.7f %.7f)", p.Lat, p.Lon)
		}
		out += "]"
	}
	return out
}

func wantLines(t *testing.T, g geometry.Geometry, want [][]geo.Point) {
	t.Helper()
	got := g.MultilineGeometry()
	if linesOf(got) != linesOf(want) {
		t.Errorf("lines = %s, want %s", linesOf(got), linesOf(want))
	}
}

// ---------------------------------------------------------------------
// The line and multiline predicates
// ---------------------------------------------------------------------

// TestCompleteWayIsALine pins the Linestring_Geometry side of the pair: every
// position known means one unbroken line and no multiline at all.
func TestCompleteWayIsALine(t *testing.T) {
	g := geometry.Linestring([]geo.Point{pt(51, 7), pt(52, 8)})
	if !g.HasLineGeometry() || g.HasMultilineGeometry() {
		t.Fatalf("HasLineGeometry=%v HasMultilineGeometry=%v, want true/false",
			g.HasLineGeometry(), g.HasMultilineGeometry())
	}
	if len(g.LineGeometry()) != 2 {
		t.Errorf("LineGeometry() = %v, want two points", g.LineGeometry())
	}
}

// TestPartialWayIsAMultiline pins Partial_Way_Geometry's: a gap breaks the
// points into runs, and a way with a gap always answers the multiline
// predicate whatever the runs look like.
func TestPartialWayIsAMultiline(t *testing.T) {
	g := geometry.Way([]geometry.Position{known(51, 7), {}, known(52, 8), known(53, 9)})
	if g.HasLineGeometry() {
		t.Error("a way with two runs must not answer HasLineGeometry")
	}
	if !g.HasMultilineGeometry() {
		t.Error("a partial way must answer HasMultilineGeometry")
	}
	wantLines(t, g, [][]geo.Point{{pt(51, 7)}, {pt(52, 8), pt(53, 9)}})
}

// TestPartialWayWithOneRunIsBothALineAndAMultiline pins the overlap, which is
// the C++'s and which the caller's test order resolves: Partial_Way_Geometry
// hard-codes has_multiline_geometry() to true, and has_line_geometry() asks
// whether there is exactly one run.
func TestPartialWayWithOneRunIsBothALineAndAMultiline(t *testing.T) {
	g := geometry.Way([]geometry.Position{known(51, 7), known(52, 8), {}})
	if !g.HasLineGeometry() || !g.HasMultilineGeometry() {
		t.Fatalf("HasLineGeometry=%v HasMultilineGeometry=%v, want both true",
			g.HasLineGeometry(), g.HasMultilineGeometry())
	}
}

// TestPartialWayLeadingGapKeepsAnEmptyRun pins the constructor detail that
// makes a way whose first position is missing answer the line predicate
// false, even when everything after it is one unbroken run: the C++ opens the
// run list with an empty run whenever there is any coordinate at all.
func TestPartialWayLeadingGapKeepsAnEmptyRun(t *testing.T) {
	g := geometry.Way([]geometry.Position{{}, known(51, 7), known(52, 8)})
	if g.HasLineGeometry() {
		t.Error("a leading gap must leave two runs, the first empty")
	}
	wantLines(t, g, [][]geo.Point{{}, {pt(51, 7), pt(52, 8)}})
}

// TestEmptyCompoundIsStillACompound pins the distinction the serializer needs:
// gcat over a set with no geometry in it gives a compound of no components,
// which is not the same as no compound.
func TestEmptyCompoundIsStillACompound(t *testing.T) {
	g := geometry.Compound(nil)
	if !g.HasComponents() {
		t.Error("an empty compound must answer HasComponents")
	}
	if geometry.Null().HasComponents() {
		t.Error("a null geometry must not answer HasComponents")
	}
}

// ---------------------------------------------------------------------
// length()
// ---------------------------------------------------------------------

// TestLengthOfALine measures one degree of latitude, which the engine's own
// Earth model puts at a tenth of the pole-to-equator distance.
func TestLengthCheckedStopsEvery256Segments(t *testing.T) {
	points := make([]geo.Point, 1025)
	for i := range points {
		points[i] = geo.Point{Lat: float64(i) / 100000, Lon: 0}
	}
	checks := 0
	defer func() {
		if recover() == nil {
			t.Fatal("length did not stop at a bounded checkpoint")
		}
		if checks != 3 {
			t.Fatalf("health checks = %d, want 3", checks)
		}
	}()
	geometry.LengthChecked(geometry.Linestring(points), func() {
		checks++
		if checks == 3 {
			panic("stop")
		}
	})
}

func TestLengthOfALine(t *testing.T) {
	got := geometry.Length(geometry.Linestring([]geo.Point{pt(51, 7), pt(52, 7)}))
	if math.Abs(got-10000000.0/90) > 1e-3 {
		t.Errorf("Length() = %f, want %f", got, 10000000.0/90)
	}
}

// TestLengthSkipsAGap pins length's third branch: a pair of positions whose
// two ends are not both known contributes nothing, rather than a jump across
// the gap.
func TestLengthSkipsAGap(t *testing.T) {
	whole := geometry.Length(geometry.Linestring([]geo.Point{pt(51, 7), pt(52, 7), pt(53, 7)}))
	gapped := geometry.Length(geometry.Way([]geometry.Position{known(51, 7), {}, known(53, 7)}))
	if gapped != 0 {
		t.Errorf("Length() over a gap = %f, want 0", gapped)
	}
	if whole <= 0 {
		t.Errorf("the ungapped line should have a length, got %f", whole)
	}
}

// TestLengthOfACompoundSumsItsComponents pins the first branch, which is what
// a relation of ways takes.
func TestLengthOfACompoundSumsItsComponents(t *testing.T) {
	one := geometry.Linestring([]geo.Point{pt(51, 7), pt(52, 7)})
	got := geometry.Length(geometry.Compound([]geometry.Geometry{one, one, geometry.Point(0, 0)}))
	if math.Abs(got-2*geometry.Length(one)) > 1e-6 {
		t.Errorf("Length() = %f, want twice one line's %f", got, geometry.Length(one))
	}
}

// ---------------------------------------------------------------------
// trace()
// ---------------------------------------------------------------------

// TestTraceKeepsOnePointOfEachCoordinate pins the deduplication: two
// components holding the same point give one component out.
func TestTraceKeepsOnePointOfEachCoordinate(t *testing.T) {
	g := geometry.Trace(geometry.Compound([]geometry.Geometry{
		geometry.Point(51.5, 7), geometry.Point(51.5, 7), geometry.Point(51.5, 7.003)}))
	comps := g.Components()
	if len(comps) != 2 {
		t.Fatalf("Components() = %d, want 2", len(comps))
	}
	for i, want := range []geo.Point{pt(51.5, 7), pt(51.5, 7.003)} {
		if p, ok := comps[i].Center(); !ok || p != want {
			t.Errorf("component %d = %+v, want %+v", i, p, want)
		}
	}
}

// TestTraceTreatsAReversedLineAsTheSameLine pins
// Linestring_Geometry_Ptr::operator<'s normalization: each list is turned
// around when its last point sorts before its first, so a line and its
// reverse compare equal and only one survives.
func TestTraceTreatsAReversedLineAsTheSameLine(t *testing.T) {
	forward := geometry.Linestring([]geo.Point{pt(52.004, 7.0025), pt(52.005, 7.0025)})
	backward := geometry.Linestring([]geo.Point{pt(52.005, 7.0025), pt(52.004, 7.0025)})
	g := geometry.Trace(geometry.Compound([]geometry.Geometry{forward, backward}))
	if len(g.Components()) != 1 {
		t.Fatalf("Components() = %d, want 1", len(g.Components()))
	}
}

// TestTraceCutsALineWhereAPointTouchesIt pins the counting rule: a standalone
// point that lies on a line's interior raises that coordinate's count above
// one, and the line is cut there into two pieces.
func TestTraceCutsALineWhereAPointTouchesIt(t *testing.T) {
	line := geometry.Linestring([]geo.Point{pt(51, 7), pt(52, 7), pt(53, 7)})
	g := geometry.Trace(geometry.Compound([]geometry.Geometry{line, geometry.Point(52, 7)}))

	comps := g.Components()
	if len(comps) != 3 {
		t.Fatalf("Components() = %d, want 3 (one point and two pieces)", len(comps))
	}
	if p, ok := comps[0].Center(); !ok || p != pt(52, 7) {
		t.Errorf("the point should come first, got %+v", p)
	}
	for i, want := range [][]geo.Point{{pt(51, 7), pt(52, 7)}, {pt(52, 7), pt(53, 7)}} {
		if got := comps[i+1].LineGeometry(); linesOf([][]geo.Point{got}) != linesOf([][]geo.Point{want}) {
			t.Errorf("piece %d = %s, want %s", i, linesOf([][]geo.Point{got}), linesOf([][]geo.Point{want}))
		}
	}
}

// TestTraceOfNothingIsAnEmptyCompound pins what `trace(geom())` gives for an
// element with no geometry, which the C++'s own convert corpus prints as an
// element with a body and nothing in it.
func TestTraceOfNothingIsAnEmptyCompound(t *testing.T) {
	g := geometry.Trace(geometry.Null())
	if !g.HasComponents() || len(g.Components()) != 0 {
		t.Errorf("Trace(Null()) = %v components, want an empty compound", len(g.Components()))
	}
}

// ---------------------------------------------------------------------
// hull()
// ---------------------------------------------------------------------

// TestHullOfNothingIsNull and the two after it pin make_hull's three short
// answers, which come before any hull is computed.
func TestHullOfNothingIsNull(t *testing.T) {
	if k := geometry.Hull(geometry.Null()).Kind(); k != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", k)
	}
}

func TestHullOfOnePointIsThatPoint(t *testing.T) {
	g := geometry.Hull(geometry.Point(51, 7))
	if k := geometry.Hull(geometry.Point(51, 7)).Kind(); k != geometry.KindPoint {
		t.Fatalf("Kind() = %v, want KindPoint", k)
	}
	if p, _ := g.Center(); p != pt(51, 7) {
		t.Errorf("Center() = %+v, want 51/7", p)
	}
}

// TestHullOfTwoPointsIsAThreePointLine pins the there-and-back answer, which
// is a Linestring_Geometry and not a polygon.
func TestHullOfTwoPointsIsAThreePointLine(t *testing.T) {
	g := geometry.Hull(geometry.Compound([]geometry.Geometry{
		geometry.Point(51, 6.999), geometry.Point(50.999, 7)}))
	want := []geo.Point{pt(51, 6.999), pt(50.999, 7), pt(51, 6.999)}
	if got := g.LineGeometry(); linesOf([][]geo.Point{got}) != linesOf([][]geo.Point{want}) {
		t.Errorf("LineGeometry() = %s, want %s", linesOf([][]geo.Point{got}), linesOf([][]geo.Point{want}))
	}
}

// TestHullOfASquareIsThatSquare pins the whole pipeline on the smallest real
// input: four corners in, a closed and oriented ring out. The ring starts at
// the northernmost corner and runs north, west, south, east, which is the
// direction the right-hand-rule test chooses.
func TestHullOfASquareIsThatSquare(t *testing.T) {
	g := geometry.Hull(geometry.Linestring([]geo.Point{
		pt(51, 6.999), pt(50.999, 7), pt(51, 7.001), pt(51.001, 7)}))
	if g.Kind() != geometry.KindRHRPolygon {
		t.Fatalf("Kind() = %v, want KindRHRPolygon", g.Kind())
	}
	wantLines(t, g, [][]geo.Point{{
		pt(51.001, 7), pt(51, 6.999), pt(50.999, 7), pt(51, 7.001), pt(51.001, 7)}})
}

// TestHullIgnoresAnInteriorPoint pins that the hull is a hull: a point inside
// the square does not become a corner of it.
func TestHullIgnoresAnInteriorPoint(t *testing.T) {
	square := []geo.Point{pt(51, 6.999), pt(50.999, 7), pt(51, 7.001), pt(51.001, 7)}
	with := geometry.Hull(geometry.Compound([]geometry.Geometry{
		geometry.Linestring(square), geometry.Point(51.0002, 7.0001)}))
	without := geometry.Hull(geometry.Linestring(square))
	if linesOf(with.MultilineGeometry()) != linesOf(without.MultilineGeometry()) {
		t.Errorf("an interior point changed the hull: %s vs %s",
			linesOf(with.MultilineGeometry()), linesOf(without.MultilineGeometry()))
	}
}

// TestHullAcrossTheDateLine pins two things at once: the widest-gap seed,
// which is what lets a hull cross the date line at all, and the interpolation
// that puts a vertex at longitude 180 on the one edge long enough to need
// one. The C++'s own make_129 is this input.
func TestHullAcrossTheDateLine(t *testing.T) {
	g := geometry.Hull(geometry.Linestring([]geo.Point{
		pt(51.002, -179.999), pt(51, 179.998), pt(50.998, 179.999)}))
	wantLines(t, g, [][]geo.Point{{
		pt(51, 179.998), pt(50.998, 179.999), pt(51, 180), pt(51.002, -179.999), pt(51, 179.998)}})
}

// ---------------------------------------------------------------------
// The right-hand-rule construction on its own
// ---------------------------------------------------------------------

// TestRHRPolygonClosesAndOrientsARing pins the two things the construction
// does to a ring that needs nothing else: the ring comes back closed, and it
// comes back in the one direction the right-hand rule allows, whichever
// direction it went in.
func TestRHRPolygonClosesAndOrientsARing(t *testing.T) {
	clockwise := [][]geo.Point{{pt(51.001, 7), pt(51, 6.999), pt(50.999, 7), pt(51, 7.001)}}
	anticlockwise := [][]geo.Point{{pt(51.001, 7), pt(51, 7.001), pt(50.999, 7), pt(51, 6.999)}}

	one := geometry.RHRPolygon(geometry.FreePolygon(clockwise))
	other := geometry.RHRPolygon(geometry.FreePolygon(anticlockwise))
	if linesOf(one.MultilineGeometry()) != linesOf(other.MultilineGeometry()) {
		t.Errorf("the two directions gave different rings:\n%s\n%s",
			linesOf(one.MultilineGeometry()), linesOf(other.MultilineGeometry()))
	}
	ring := one.MultilineGeometry()[0]
	if ring[0] != ring[len(ring)-1] {
		t.Errorf("the ring is not closed: %s", linesOf(one.MultilineGeometry()))
	}
}

// TestRHRPolygonSplitsASelfIntersection is the one test of split_segments and
// try_intersect, which nothing else here reaches: a bow tie is two rings, cut
// at the crossing.
//
// The crossing point is computed, not given, which is why the two rings meet
// at a coordinate that was in neither input ring.
func TestRHRPolygonSplitsASelfIntersection(t *testing.T) {
	bowTie := [][]geo.Point{{pt(51, 7), pt(51.002, 7.002), pt(51, 7.002), pt(51.002, 7)}}
	g := geometry.RHRPolygon(geometry.FreePolygon(bowTie))

	rings := g.MultilineGeometry()
	if len(rings) != 2 {
		t.Fatalf("a bow tie should split into 2 rings, got %d: %s", len(rings), linesOf(rings))
	}
	for i, ring := range rings {
		if len(ring) != 4 {
			t.Errorf("ring %d has %d points, want 4 (a triangle, closed)", i, len(ring))
		}
		if ring[0] != ring[len(ring)-1] {
			t.Errorf("ring %d is not closed: %s", i, linesOf([][]geo.Point{ring}))
		}
	}
}

// TestFreePolygonClosesEachRing pins the constructor step that happens before
// any of the above: a ring whose last point is not its first gets one added.
func TestFreePolygonClosesEachRing(t *testing.T) {
	g := geometry.FreePolygon([][]geo.Point{{pt(51, 7), pt(52, 7), pt(52, 8)}})
	wantLines(t, g, [][]geo.Point{{pt(51, 7), pt(52, 7), pt(52, 8), pt(51, 7)}})
	if g.Kind() != geometry.KindFreePolygon {
		t.Errorf("Kind() = %v, want KindFreePolygon", g.Kind())
	}
}

// TestPolygonBboxFoldsEveryRing pins that a polygon's bbox comes from the
// point-list rule over all of its rings, and that both polygon classes report
// having one whatever they hold.
func TestPolygonBboxFoldsEveryRing(t *testing.T) {
	g := geometry.FreePolygon([][]geo.Point{
		{pt(51, 7), pt(52, 7), pt(52, 8)}, {pt(49, 6), pt(50, 6), pt(50, 6.5)}})
	wantBbox(t, g, geometry.Bbox{South: 49, West: 6, North: 52, East: 8})
}

// TestRHRPolygonOfSomethingElseIsNull pins the guard that stands in for the
// C++ constructor's argument type.
func TestRHRPolygonOfSomethingElseIsNull(t *testing.T) {
	if k := geometry.RHRPolygon(geometry.Point(51, 7)).Kind(); k != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", k)
	}
}
