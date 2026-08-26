// Package geo implements the geometry math shared by the geo-filtering
// statements (bbox-query, polygon-query, around, area-query, coord-query):
// great-circle distance, cartesian conversion, bbox matching with
// antimeridian handling, and ray-casting point-in-polygon. Formulas and
// constants are taken verbatim from src/overpass_api/core/geometry.cc and
// statements/{bbox_query,coord_query}.h so distances/areas match the C++
// engine's numbers exactly.
//
// This file holds the math that works on plain lat/lon degrees. areablock.go
// holds the second half, the quadtile machinery (Aligned_Segment, Area_Block,
// check_area_block and friends) that polygon-query needs: Phase 2 read it as
// nothing but an acceleration structure and left it out, and Phase 15 found
// that the answer depends on it. Read that file's doc comment for what it
// decides and for the two integer quirks it keeps.
package geo

import "math"

// Point is a lat/lon coordinate pair in degrees.
type Point struct {
	Lat float64
	Lon float64
}

// degToArc converts degrees to radians: acos(0)/90 in the C++ source, i.e.
// (pi/2)/90 = pi/180.
const degToArc = math.Pi / 180

// arcToMeter converts an angle in radians to a distance in meters, modeling
// Earth so that the quarter-meridian (pole to equator) is exactly
// 10,000,000 meters — the historical definition of the meter, NOT the
// WGS84 mean radius. This must match around.cc's arc_to_meter exactly:
// 10*1000*1000/acos(0) = 10,000,000/(pi/2) = 20,000,000/pi.
const arcToMeter = 20000000.0 / math.Pi

// GreatCircleDist returns the great-circle distance in meters between two
// lat/lon points, using the exact formula and Earth-radius convention from
// around.cc's great_circle_dist.
func GreatCircleDist(a, b Point) float64 {
	scalarProd := math.Cos((b.Lat-a.Lat)*degToArc) +
		math.Cos(a.Lat*degToArc)*math.Cos(b.Lat*degToArc)*(math.Cos((b.Lon-a.Lon)*degToArc)-1)
	if scalarProd > 1 {
		scalarProd = 1
	}
	return math.Acos(scalarProd) * arcToMeter
}

// Vec3 is a 3D vector, used for the unit-sphere cartesian form of a Point.
type Vec3 struct {
	X, Y, Z float64
}

// Cartesian converts a lat/lon point to a unit-sphere vector, matching
// around.cc's cartesian().
func Cartesian(p Point) Vec3 {
	latRad := p.Lat * degToArc
	lonRad := p.Lon * degToArc
	return Vec3{
		X: math.Sin(latRad),
		Y: math.Cos(latRad) * math.Sin(lonRad),
		Z: math.Cos(latRad) * math.Cos(lonRad),
	}
}

func cross(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func dot(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func norm(a Vec3) float64 {
	return math.Sqrt(dot(a, a))
}

// Segment is a great-circle arc between two lat/lon endpoints.
type Segment struct {
	First, Second Point
}

// GreatCircleLineDist returns the perpendicular great-circle distance in
// meters from point to the infinite great circle passing through seg's two
// endpoints (NOT clamped to the segment's arc), matching around.cc's
// great_circle_line_dist.
func GreatCircleLineDist(seg Segment, point Point) float64 {
	a := Cartesian(seg.First)
	b := Cartesian(seg.Second)
	n := cross(a, b)
	nn := norm(n)
	if nn == 0 {
		// Degenerate segment (coincident endpoints): fall back to point distance.
		return GreatCircleDist(seg.First, point)
	}
	ratio := math.Abs(dot(Cartesian(point), n)) / nn
	if ratio > 1 {
		ratio = 1
	}
	return math.Asin(ratio) * arcToMeter
}

// SegmentsIntersect reports whether two great-circle arcs cross, matching
// around.cc's intersect (around.cc:646-661). The test works on the sphere,
// not on a projection: the two arcs lie on two great circles, whose planes
// meet in one line, and that line pierces the sphere at the intersection
// point and its antipode. `cross(normA, normB)`, rescaled to unit length, is
// one of the two. An arc contains a unit point p when
// |(a1+a2)·p| >= (a1+a2)·a1, i.e. when p is no further from the arc's
// midpoint direction than its own endpoints are; the absolute value covers
// the antipodal candidate, so only one of the two points has to be built.
// Both arcs must contain it.
//
// Two arcs on the same great circle give a zero cross product and a NaN
// after the rescale, which fails both comparisons and reports "no
// intersection" — the C++ behaves the same way, for the same reason.
func SegmentsIntersect(a, b Segment) bool {
	a1, a2 := Cartesian(a.First), Cartesian(a.Second)
	b1, b2 := Cartesian(b.First), Cartesian(b.Second)

	point := cross(cross(a1, a2), cross(b1, b2))
	scale := 1.0 / norm(point)
	point = Vec3{X: point.X * scale, Y: point.Y * scale, Z: point.Z * scale}

	aSum := Vec3{X: a1.X + a2.X, Y: a1.Y + a2.Y, Z: a1.Z + a2.Z}
	bSum := Vec3{X: b1.X + b2.X, Y: b1.Y + b2.Y, Z: b1.Z + b2.Z}

	return math.Abs(dot(aSum, point)) >= dot(aSum, a1) &&
		math.Abs(dot(bSum, point)) >= dot(bSum, b1)
}

// BboxMatches reports whether (lat,lon) falls within the bbox
// [south,north] x [west,east], with a 1e-8 degree tolerance and support for
// an antimeridian-crossing bbox (east < west), matching
// Bbox_Query_Statement::matches_bbox exactly.
func BboxMatches(lat, lon, south, north, west, east float64) bool {
	const eps = 1e-8
	return lat >= south-eps && lat <= north+eps &&
		((lon >= west-eps && lon <= east+eps) ||
			(east < west && (lon >= west-eps || lon <= east+eps)))
}

// BboxIntersectsSegment reports whether the segment from -> to meets the bbox
// [south,north] x [west,east], porting Bbox_Double::intersects
// (core/geometry.cc:60-114). The method is to clip the segment to the
// latitude band first: an endpoint outside the band is moved along the
// segment to the band's edge, and if both endpoints are on the same side of
// the band there is nothing to test. What is left is a pure longitude
// overlap, computed on longitudes that the antimeridian handling may have
// pushed above 180 degrees, which is why each comparison has three cases.
//
// Unlike BboxMatches this has no epsilon, as in the C++.
func BboxIntersectsSegment(from, to Point, south, north, west, east float64) bool {
	fromLon, toLon := from.Lon, to.Lon
	if from.Lon < 0 && to.Lon-from.Lon > 180 {
		fromLon += 360
	}
	if to.Lon < 0 && from.Lon-to.Lon > 180 {
		toLon += 360
	}

	deltaFrom := 0.0
	if from.Lat < south {
		if to.Lat < south {
			return false
		}
		deltaFrom = (toLon - fromLon) * (south - from.Lat) / (to.Lat - from.Lat)
	} else if from.Lat > north {
		if to.Lat > north {
			return false
		}
		deltaFrom = (toLon - fromLon) * (north - from.Lat) / (to.Lat - from.Lat)
	}

	if to.Lat < south {
		toLon += (fromLon - toLon) * (south - to.Lat) / (from.Lat - to.Lat)
	} else if to.Lat > north {
		toLon += (fromLon - toLon) * (north - to.Lat) / (from.Lat - to.Lat)
	}
	fromLon += deltaFrom

	minLon, maxLon := math.Min(fromLon, toLon), math.Max(fromLon, toLon)
	if west <= east {
		switch {
		case maxLon < 180:
			return minLon <= east && maxLon >= west
		case minLon > 180:
			return minLon-360 <= east && maxLon-360 >= west
		}
		return minLon <= east && maxLon-360 >= west
	}

	switch {
	case maxLon < 180:
		return minLon <= east || maxLon >= west
	case minLon > 180:
		return minLon-360 <= east || maxLon-360 >= west
	}
	return true
}

// PointInPolygon reports whether point is inside the closed polygon defined
// by edges (the edge from the last point back to the first is implicit). This
// is a standard even-odd ray-casting test.
//
// It is the approximate stand-in for check_area_block that PointInRings, and
// through it statements/areaquery and statements/coordquery, still use: the
// same crossing-count idea, but on raw degrees, with no tile walk, no
// north-closing of a tile row, and no border case. polygon-query used it too
// until Phase 15 and does not any more — a point exactly on the border is
// outside here and inside there, which is precisely what its corpus caught.
// See areablock.go for the real thing.
func PointInPolygon(point Point, edges []Point) bool {
	inside := false
	n := len(edges)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		pi, pj := edges[i], edges[j]
		if (pi.Lon > point.Lon) != (pj.Lon > point.Lon) {
			intersectLat := (pj.Lat-pi.Lat)*(point.Lon-pi.Lon)/(pj.Lon-pi.Lon) + pi.Lat
			if point.Lat < intersectLat {
				inside = !inside
			}
		}
	}
	return inside
}

// PointInRings reports whether point is inside an odd number of the given
// rings — the simplified even-odd multipolygon rule statements/makearea's
// Area.Rings uses (see datatypes.Area's doc comment): no outer/inner ring
// role distinction, just "inside an odd number of rings."
func PointInRings(point Point, rings [][]Point) bool {
	inside := false
	for _, ring := range rings {
		if PointInPolygon(point, ring) {
			inside = !inside
		}
	}
	return inside
}

// BoundsOf returns the [south,north] x [west,east] bbox spanning points, and
// ok=false if points is empty (mirroring covers_large_area's degenerate
// case).
func BoundsOf(points []Point) (south, north, west, east float64, ok bool) {
	if len(points) == 0 {
		return 0, 0, 0, 0, false
	}
	south, north = 100, -100
	west, east = 200, -200
	for _, p := range points {
		if p.Lat < south {
			south = p.Lat
		}
		if p.Lat > north {
			north = p.Lat
		}
		if p.Lon < west {
			west = p.Lon
		}
		if p.Lon > east {
			east = p.Lon
		}
	}
	return south, north, west, east, true
}

// CoversLargeArea reports whether the bbox spanning points exceeds 1.0
// square degree, matching polygon_query.cc's covers_large_area threshold
// (also reused by around/bbox constraints' analogous "prefer_ranges vs
// ids_useful" area heuristic).
func CoversLargeArea(points []Point) bool {
	south, north, west, east, ok := BoundsOf(points)
	if !ok || north < south || east < west {
		return false
	}
	return (north-south)*(east-west) > 1.0
}
