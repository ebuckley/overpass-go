// This file (algorithms.go) ports the three functions of core/geometry.cc
// that make a number or a new geometry out of a geometry: length
// (2118-2143), make_trace (2221-2285) and make_hull (2482-2533), with the
// two collect_components helpers and the Proto_Hull they are built on.
//
// They are what the `length`, `trace` and `hull` evaluators are. Everything
// here reads a Geometry through the same predicates output_xml.cc reads one
// through, because that is how the C++ writes them: has_components() first,
// then has_line_geometry(), then has_multiline_geometry(), then has_center().
// The order matters — a partial way answers true to both line predicates.
package geometry

import (
	"math"
	"sort"

	"github.com/ebuckley/overpass-go/geo"
)

// Length ports length (core/geometry.cc:2118-2143): the sum of the
// great-circle distances between consecutive points.
//
// Its three branches are not the same rule written three ways. A compound
// sums its components; a line sums its own points; and a *faithful way*
// geometry — the third branch — sums only the pairs whose two ends are both
// known, so a gap in a partial way contributes nothing rather than a jump
// across it. The second and the third branch overlap for a complete way, and
// the second wins, which gives the same answer.
func Length(g Geometry) float64 { return LengthChecked(g, nil) }

// LengthChecked is Length with a bounded cooperative checkpoint. It calls
// check at the first primitive iteration and at least every 256 iterations.
func LengthChecked(g Geometry, check func()) float64 {
	var iteration uint64
	var length func(Geometry) float64
	checkpoint := func() {
		if iteration%256 == 0 && check != nil {
			check()
		}
		iteration++
	}
	length = func(g Geometry) float64 {
		result := 0.0
		switch {
		case g.HasComponents():
			for _, c := range g.Components() {
				checkpoint()
				result += length(c)
			}
		case g.HasLineGeometry():
			line := g.LineGeometry()
			for i := 1; i < len(line); i++ {
				checkpoint()
				result += geo.GreatCircleDist(line[i-1], line[i])
			}
		case g.kind == KindWay:
			// has_faithful_way_geometry(): only the two way classes answer true.
			pts := g.pts
			for i := 1; i < len(pts); i++ {
				checkpoint()
				if pts[i-1].Known && pts[i].Known {
					result += geo.GreatCircleDist(pts[i-1].Point(), pts[i].Point())
				}
			}
		}
		return result
	}
	return length(g)
}

// collectNodesAndLines ports the first collect_components
// (core/geometry.cc:2147-2170): the points that stand alone and the lines,
// kept apart. make_trace needs the distinction, because a standalone point
// is a place a line must be cut at.
func collectNodesAndLines(g Geometry, nodes *[]geo.Point, lines *[][]geo.Point) {
	switch {
	case g.HasComponents():
		for _, c := range g.Components() {
			collectNodesAndLines(c, nodes, lines)
		}
	case g.HasLineGeometry():
		*lines = append(*lines, g.LineGeometry())
	case g.HasMultilineGeometry():
		*lines = append(*lines, g.MultilineGeometry()...)
	default:
		if p, ok := g.Center(); ok {
			*nodes = append(*nodes, p)
		}
	}
}

// collectAllPoints ports the second collect_components
// (core/geometry.cc:2287-2315), which make_hull uses: every point of
// everything, with no distinction between a standalone point and a line's
// vertex.
func collectAllPoints(g Geometry, nodes *[]geo.Point) {
	switch {
	case g.HasComponents():
		for _, c := range g.Components() {
			collectAllPoints(c, nodes)
		}
	case g.HasLineGeometry():
		*nodes = append(*nodes, g.LineGeometry()...)
	case g.HasMultilineGeometry():
		for _, line := range g.MultilineGeometry() {
			*nodes = append(*nodes, line...)
		}
	default:
		if p, ok := g.Center(); ok {
			*nodes = append(*nodes, p)
		}
	}
}

// pointLess is Point_Double::operator< (core/geometry.h:37-38): by latitude,
// then by longitude.
func pointLess(a, b geo.Point) bool {
	if a.Lat != b.Lat {
		return a.Lat < b.Lat
	}
	return a.Lon < b.Lon
}

// Trace ports make_trace (core/geometry.cc:2221-2285): a compound holding
// every distinct standalone point, then every distinct piece of line.
//
// A line is cut at each of its inner points that anything else also touches —
// a standalone point of the input, or another line's end or inner point. The
// counting that decides this is coord_count: a standalone point counts one, a
// line's two ends count two each, and a line's inner point counts one, so an
// inner point reaches a count above one only when something else is there
// too.
//
// Distinctness of a piece is Linestring_Geometry_Ptr::operator<
// (2183-2219), which compares two point lists after turning each around when
// its last point sorts before its first — so a piece and its reverse are the
// same piece.
func Trace(g Geometry) Geometry { return TraceChecked(g, nil) }

// TraceChecked is Trace with a bounded cooperative checkpoint. It checks at
// the first primitive iteration and at least every 256 iterations, including
// trace's piece comparison and sorting work.
func TraceChecked(g Geometry, check func()) Geometry {
	var iteration uint64
	checkpoint := func() {
		if iteration%256 == 0 && check != nil {
			check()
		}
		iteration++
	}
	var nodes []geo.Point
	var lines [][]geo.Point
	collectNodesAndLinesChecked(g, &nodes, &lines, checkpoint)

	sort.SliceStable(nodes, func(i, j int) bool { checkpoint(); return pointLess(nodes[i], nodes[j]) })
	nodes = uniquePointsChecked(nodes, checkpoint)

	coordCount := map[geo.Point]int{}
	for _, p := range nodes {
		checkpoint()
		coordCount[p]++
	}
	for _, line := range lines {
		checkpoint()
		if len(line) == 0 {
			continue
		}
		coordCount[line[0]] += 2
		coordCount[line[len(line)-1]] += 2
		for i := 1; i+1 < len(line); i++ {
			checkpoint()
			coordCount[line[i]]++
		}
	}

	comps := make([]Geometry, 0, len(nodes)+len(lines))
	for _, p := range nodes {
		checkpoint()
		comps = append(comps, Point(p.Lat, p.Lon))
	}

	var seen []([]geo.Point)
	addPiece := func(points []geo.Point) {
		for _, other := range seen {
			checkpoint()
			if samePieceChecked(points, other, checkpoint) {
				return
			}
		}
		seen = append(seen, points)
		comps = append(comps, Linestring(points))
	}

	for _, line := range lines {
		checkpoint()
		if len(line) == 0 {
			continue
		}
		points := []geo.Point{line[0]}
		for i := 1; i+1 < len(line); i++ {
			checkpoint()
			if coordCount[line[i]] > 1 {
				points = append(points, line[i])
				addPiece(points)
				points = nil
			}
			points = append(points, line[i])
		}
		points = append(points, line[len(line)-1])
		addPiece(points)
	}

	return Compound(comps)
}

func collectNodesAndLinesChecked(g Geometry, nodes *[]geo.Point, lines *[][]geo.Point, checkpoint func()) {
	switch {
	case g.HasComponents():
		for _, c := range g.Components() {
			checkpoint()
			collectNodesAndLinesChecked(c, nodes, lines, checkpoint)
		}
	case g.HasLineGeometry():
		*lines = append(*lines, g.LineGeometry())
	case g.HasMultilineGeometry():
		for _, line := range g.MultilineGeometry() {
			checkpoint()
			*lines = append(*lines, line)
		}
	default:
		if p, ok := g.Center(); ok {
			*nodes = append(*nodes, p)
		}
	}
}

func uniquePointsChecked(pts []geo.Point, checkpoint func()) []geo.Point {
	out := pts[:0]
	for i, p := range pts {
		checkpoint()
		if i == 0 || p != pts[i-1] {
			out = append(out, p)
		}
	}
	return out
}

// uniquePoints is std::unique on an already sorted list: it drops a point
// that equals the one before it.
func uniquePoints(pts []geo.Point) []geo.Point {
	out := pts[:0]
	for i, p := range pts {
		if i == 0 || p != pts[i-1] {
			out = append(out, p)
		}
	}
	return out
}

// samePiece is Linestring_Geometry_Ptr::operator< read as an equality:
// two pieces are the same when they have the same points in the same order
// after each has been turned around, if its last point sorts before its
// first. The C++ keeps its pieces in a std::set and asks for strict order;
// equality is "neither is less than the other", which is this.
func samePiece(lhs, rhs []geo.Point) bool { return samePieceChecked(lhs, rhs, nil) }

func samePieceChecked(lhs, rhs []geo.Point, checkpoint func()) bool {
	if len(lhs) != len(rhs) {
		return false
	}
	lStart, lStep := 0, 1
	if len(lhs) > 0 && pointLess(lhs[len(lhs)-1], lhs[0]) {
		lStart, lStep = len(lhs)-1, -1
	}
	rStart, rStep := 0, 1
	if len(rhs) > 0 && pointLess(rhs[len(rhs)-1], rhs[0]) {
		rStart, rStep = len(rhs)-1, -1
	}
	for i := range lhs {
		if checkpoint != nil {
			checkpoint()
		}
		if lhs[lStart+lStep*i] != rhs[rStart+rStep*i] {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------
// The convex hull
// ---------------------------------------------------------------------

// Hull ports make_hull (core/geometry.cc:2482-2533): the convex hull of every
// point of the input, on the sphere.
//
// The four short answers first: no point gives a Null_Geometry, one point a
// Point_Geometry, two points a Linestring_Geometry of three points (the two
// and the first again), and a hull that comes out with fewer than three
// corners a Linestring_Geometry of what there is. Otherwise the ring becomes
// a polygon, through the right-hand-rule construction.
//
// The seed of the real hull is four points: the southernmost, the
// northernmost, and the two ends of the widest gap in longitude — where the
// gap that wraps round the back of the globe (front.lon + 360 - back.lon)
// takes part in the comparison, which is what lets the hull cross the date
// line.
func Hull(g Geometry) Geometry {
	var nodes []geo.Point
	collectAllPoints(g, &nodes)

	// Point_Double_By_Lon (2318-2326): longitude first, then latitude.
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Lon != nodes[j].Lon {
			return nodes[i].Lon < nodes[j].Lon
		}
		return nodes[i].Lat < nodes[j].Lat
	})
	nodes = uniquePoints(nodes)

	switch len(nodes) {
	case 0:
		return Null()
	case 1:
		return Point(nodes[0].Lat, nodes[0].Lon)
	case 2:
		return Linestring([]geo.Point{nodes[0], nodes[1], nodes[0]})
	}

	minLat := geo.Point{Lat: 100, Lon: 0}
	maxLat := geo.Point{Lat: -100, Lon: 0}
	for _, p := range nodes {
		if p.Lat < minLat.Lat {
			minLat = p
		}
		if p.Lat > maxLat.Lat {
			maxLat = p
		}
	}

	maxLonDelta := nodes[0].Lon + 360 - nodes[len(nodes)-1].Lon
	westEnd, eastEnd := nodes[0], nodes[len(nodes)-1]
	for i := 1; i < len(nodes); i++ {
		if maxLonDelta < nodes[i].Lon-nodes[i-1].Lon {
			maxLonDelta = nodes[i].Lon - nodes[i-1].Lon
			westEnd, eastEnd = nodes[i], nodes[i-1]
		}
	}

	hull := newProtoHull(minLat, westEnd, maxLat, eastEnd)
	for _, p := range nodes {
		hull.enhance(p)
	}

	ring := hull.lineGeometry()
	if len(ring) < 3 {
		return Linestring(ring)
	}
	return RHRPolygon(FreePolygon([][]geo.Point{ring}))
}

// sphericalVector is Spherical_Vector (core/geometry.cc:2329-2361): a point on
// the unit sphere, and the normalized cross product of two of them, which is
// the pole of the great circle through both.
type sphericalVector struct{ x, y, z float64 }

func vectorOf(p geo.Point) sphericalVector {
	const degToArc = math.Pi / 180
	cosLat := math.Cos(p.Lat * degToArc)
	return sphericalVector{
		x: math.Sin(p.Lat * degToArc),
		y: cosLat * math.Sin(p.Lon*degToArc),
		z: cosLat * math.Cos(p.Lon*degToArc),
	}
}

func crossVector(lhs, rhs sphericalVector) sphericalVector {
	v := sphericalVector{
		x: lhs.y*rhs.z - lhs.z*rhs.y,
		y: lhs.z*rhs.x - lhs.x*rhs.z,
		z: lhs.x*rhs.y - lhs.y*rhs.x,
	}
	length := math.Sqrt(v.x*v.x + v.y*v.y + v.z*v.z)
	return sphericalVector{x: v.x / length, y: v.y / length, z: v.z / length}
}

func (v sphericalVector) dot(rhs sphericalVector) float64 {
	return v.x*rhs.x + v.y*rhs.y + v.z*rhs.z
}

// hullSegment is Proto_Hull::Hull_Segment: a corner of the hull, with the
// great-circle pole of the edge that *arrives* at it. A point is outside the
// hull exactly when it lies on the positive side of one of those poles.
type hullSegment struct {
	pt   geo.Point
	vec  sphericalVector
	edge sphericalVector
}

// protoHull is Proto_Hull (core/geometry.cc:2363-2480): the hull under
// construction, as a ring of corners in order.
type protoHull struct{ segments []hullSegment }

// newProtoHull ports Proto_Hull's constructor (2385-2404). It seeds the ring
// with the two ends of the widest longitude gap, or with the southernmost and
// the northernmost point when those two ends share a longitude, and with
// nothing at all when both pairs coincide.
func newProtoHull(s, w, n, e geo.Point) *protoHull {
	h := &protoHull{}
	switch {
	case w.Lon != e.Lon:
		h.segments = []hullSegment{{pt: w, vec: vectorOf(w)}, {pt: e, vec: vectorOf(e)}}
	case n.Lat != s.Lat:
		h.segments = []hullSegment{{pt: s, vec: vectorOf(s)}, {pt: n, vec: vectorOf(n)}}
	}
	if len(h.segments) > 0 {
		h.segments[1].edge = crossVector(h.segments[0].vec, h.segments[1].vec)
		h.segments[0].edge = crossVector(h.segments[1].vec, h.segments[0].vec)
	}
	return h
}

// enhance ports Proto_Hull::enhance (2406-2470): take one more point in, and
// do nothing when it is already inside.
//
// The index arithmetic is the C++'s iterator arithmetic written out. The two
// branches differ only in where the search for the run of edges the point is
// outside of begins: the first is for a run that wraps round the end of the
// ring, and it rebuilds the ring so that the run does not wrap any more.
func (h *protoHull) enhance(rhs geo.Point) {
	vec := vectorOf(rhs)

	from := 0
	for from < len(h.segments) && h.segments[from].edge.dot(vec) < 1e-8 {
		from++
	}
	if from >= len(h.segments) {
		return
	}

	var to int
	if h.segments[0].edge.dot(vec) >= 0 {
		// The run of outside edges wraps: cut the tail off the ring first,
		// then look for the run's end from the front.
		from = len(h.segments) - 1
		for from > 0 && h.segments[from].edge.dot(vec) >= 0 {
			from--
		}
		from++
		h.segments = h.segments[:from]

		to = 0
		for to < len(h.segments) && h.segments[to].edge.dot(vec) >= 0 {
			to++
		}
		to--
		from = 0
	} else {
		to = from
		for to < len(h.segments) && h.segments[to].edge.dot(vec) >= 0 {
			to++
		}
		to--
		for from > 0 && h.segments[from].edge.dot(vec) >= 0 {
			from--
		}
		from++
	}

	h.segments[to].edge = crossVector(vec, h.segments[to].vec)
	if from == to {
		h.segments = append(h.segments, hullSegment{})
		copy(h.segments[from+1:], h.segments[from:])
		h.segments[from] = hullSegment{pt: rhs, vec: vec}
	} else {
		// Erase (from+1, to) and write the new corner over what is left at
		// from+1 — which is where the C++'s erase/--/assign sequence ends up.
		h.segments = append(h.segments[:from+1], h.segments[to:]...)
		h.segments[from] = hullSegment{pt: rhs, vec: vec}
	}

	if from == 0 {
		h.segments[0].edge = crossVector(h.segments[len(h.segments)-1].vec, vec)
	} else {
		h.segments[from].edge = crossVector(h.segments[from-1].vec, vec)
	}
}

// lineGeometry is Proto_Hull::get_line_geometry (2472-2480): the corners in
// ring order, not closed.
func (h *protoHull) lineGeometry() []geo.Point {
	result := make([]geo.Point, 0, len(h.segments))
	for _, s := range h.segments {
		result = append(result, s.pt)
	}
	return result
}
