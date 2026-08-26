package geo

import (
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestGreatCircleDistSamePoint(t *testing.T) {
	p := Point{Lat: 10, Lon: 20}
	if d := GreatCircleDist(p, p); d != 0 {
		t.Fatalf("expected 0 distance for identical points, got %v", d)
	}
}

func TestGreatCircleDistOneDegreeAtEquator(t *testing.T) {
	// One degree of longitude at the equator: quarter-meridian convention
	// means 90 degrees = 10,000,000m, so 1 degree = 111,111.11m.
	d := GreatCircleDist(Point{Lat: 0, Lon: 0}, Point{Lat: 0, Lon: 1})
	want := 20000000.0 / 180.0
	if !almostEqual(d, want, 1e-6) {
		t.Fatalf("expected %v meters, got %v", want, d)
	}
}

func TestGreatCircleLineDistPointOnLine(t *testing.T) {
	seg := Segment{First: Point{Lat: 0, Lon: 0}, Second: Point{Lat: 0, Lon: 10}}
	d := GreatCircleLineDist(seg, Point{Lat: 0, Lon: 5})
	if !almostEqual(d, 0, 1e-6) {
		t.Fatalf("expected ~0 distance for a point on the great circle, got %v", d)
	}
}

func TestGreatCircleLineDistOffLine(t *testing.T) {
	seg := Segment{First: Point{Lat: 0, Lon: 0}, Second: Point{Lat: 0, Lon: 10}}
	d := GreatCircleLineDist(seg, Point{Lat: 1, Lon: 5})
	want := 20000000.0 / 180.0 // ~1 degree of latitude away from the equatorial great circle
	if !almostEqual(d, want, 100) {
		t.Fatalf("expected roughly %v meters, got %v", want, d)
	}
}

func TestBboxMatchesNormalBox(t *testing.T) {
	if !BboxMatches(10, 10, 0, 20, 0, 20) {
		t.Fatalf("expected point inside normal bbox to match")
	}
	if BboxMatches(30, 10, 0, 20, 0, 20) {
		t.Fatalf("expected point outside latitude range to not match")
	}
}

func TestBboxMatchesAntimeridian(t *testing.T) {
	// west=170, east=-170 wraps across the antimeridian; valid lon range is
	// [170,180] U [-180,-170].
	if !BboxMatches(0, 175, -10, 10, 170, -170) {
		t.Fatalf("expected lon=175 to match an antimeridian-crossing bbox")
	}
	if !BboxMatches(0, -175, -10, 10, 170, -170) {
		t.Fatalf("expected lon=-175 to match an antimeridian-crossing bbox")
	}
	if BboxMatches(0, 0, -10, 10, 170, -170) {
		t.Fatalf("expected lon=0 to NOT match an antimeridian-crossing bbox")
	}
}

func TestPointInPolygonSquare(t *testing.T) {
	square := []Point{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 10}, {Lat: 10, Lon: 10}, {Lat: 10, Lon: 0}}
	if !PointInPolygon(Point{Lat: 5, Lon: 5}, square) {
		t.Fatalf("expected center point to be inside the square")
	}
	if PointInPolygon(Point{Lat: 20, Lon: 20}, square) {
		t.Fatalf("expected far-away point to be outside the square")
	}
}

func TestCoversLargeArea(t *testing.T) {
	small := []Point{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 0.5}, {Lat: 0.5, Lon: 0.5}, {Lat: 0.5, Lon: 0}}
	if CoversLargeArea(small) {
		t.Fatalf("expected a 0.25 sq-degree polygon to not count as large")
	}
	large := []Point{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 10}, {Lat: 10, Lon: 10}, {Lat: 10, Lon: 0}}
	if !CoversLargeArea(large) {
		t.Fatalf("expected a 100 sq-degree polygon to count as large")
	}
}

func TestBoundsOfEmpty(t *testing.T) {
	if _, _, _, _, ok := BoundsOf(nil); ok {
		t.Fatalf("expected ok=false for an empty point list")
	}
}

func TestSegmentsIntersectCrossing(t *testing.T) {
	ns := Segment{First: Point{Lat: -1, Lon: 0}, Second: Point{Lat: 1, Lon: 0}}
	we := Segment{First: Point{Lat: 0, Lon: -1}, Second: Point{Lat: 0, Lon: 1}}
	if !SegmentsIntersect(ns, we) {
		t.Fatal("expected two arcs crossing at (0,0) to intersect")
	}
}

func TestSegmentsIntersectDisjoint(t *testing.T) {
	ns := Segment{First: Point{Lat: -1, Lon: 0}, Second: Point{Lat: 1, Lon: 0}}
	// Parallel to the first and 2 degrees east: the great circles meet at the
	// poles, far outside both arcs.
	east := Segment{First: Point{Lat: -1, Lon: 2}, Second: Point{Lat: 1, Lon: 2}}
	if SegmentsIntersect(ns, east) {
		t.Fatal("expected two arcs that do not cross to report no intersection")
	}
}

// Two arcs on one great circle give a zero cross product, hence a NaN after
// the rescale, and the comparisons report "no intersection" -- the C++ does
// the same, and this pins it.
func TestSegmentsIntersectCollinear(t *testing.T) {
	a := Segment{First: Point{Lat: 0, Lon: 0}, Second: Point{Lat: 0, Lon: 2}}
	b := Segment{First: Point{Lat: 0, Lon: 1}, Second: Point{Lat: 0, Lon: 3}}
	if SegmentsIntersect(a, b) {
		t.Fatal("expected collinear arcs to report no intersection")
	}
}

func TestBboxIntersectsSegmentCrossingCorner(t *testing.T) {
	// A diagonal that passes through the box without an endpoint inside it.
	from, to := Point{Lat: -5, Lon: -5}, Point{Lat: 15, Lon: 15}
	if !BboxIntersectsSegment(from, to, 0, 10, 0, 10) {
		t.Fatal("expected a diagonal through the box to intersect")
	}
}

func TestBboxIntersectsSegmentPassingBy(t *testing.T) {
	from, to := Point{Lat: -5, Lon: 50}, Point{Lat: 15, Lon: 50}
	if BboxIntersectsSegment(from, to, 0, 10, 0, 10) {
		t.Fatal("expected a segment east of the box not to intersect")
	}
}

func TestBboxIntersectsSegmentBothEndpointsBelow(t *testing.T) {
	from, to := Point{Lat: -5, Lon: 0}, Point{Lat: -1, Lon: 10}
	if BboxIntersectsSegment(from, to, 0, 10, 0, 10) {
		t.Fatal("expected a segment wholly south of the box not to intersect")
	}
}

// An antimeridian-crossing box (east < west) takes the "or" branch.
func TestBboxIntersectsSegmentAntimeridianBox(t *testing.T) {
	from, to := Point{Lat: 5, Lon: 179}, Point{Lat: 5, Lon: 179.5}
	if !BboxIntersectsSegment(from, to, 0, 10, 170, -170) {
		t.Fatal("expected a segment inside an antimeridian box to intersect")
	}
	away, awayTo := Point{Lat: 5, Lon: 0}, Point{Lat: 5, Lon: 10}
	if BboxIntersectsSegment(away, awayTo, 0, 10, 170, -170) {
		t.Fatal("expected a segment far from an antimeridian box not to intersect")
	}
}

// A segment that crosses the antimeridian has one longitude pushed past 180,
// which is the case the three-way comparisons at the end of the port exist
// for.
func TestBboxIntersectsSegmentCrossingTheAntimeridian(t *testing.T) {
	from, to := Point{Lat: 5, Lon: 179}, Point{Lat: 5, Lon: -179}
	if !BboxIntersectsSegment(from, to, 0, 10, 170, -170) {
		t.Fatal("expected a segment across the antimeridian to meet a box that spans it")
	}
	if BboxIntersectsSegment(from, to, 0, 10, 0, 10) {
		t.Fatal("expected a segment across the antimeridian not to meet a box near zero")
	}
}
