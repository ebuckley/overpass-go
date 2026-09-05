// Package around ports Around_Statement (around.cc/.h): a radius (or
// polyline-buffer) geographic filter. See PLAN.md phase 2 for scope: the
// great-circle distance/line-distance math and the point/segment
// "is_inside" tests are ported with the C++ engine's exact formulas and
// constants (see package geo). The C++ family-specific tile expansion
// (radius_lat_lons bucketed by Uint32_Index) is replaced with a conservative
// expanded bbox. Standalone node execution sends this hint to stores that can
// use quadtile postings; way and relation candidates still scan. Way and
// relation membership is the C++
// engine's own test, not the "any member node is inside" approximation that
// bboxquery and polygonquery still use: a way counts when a member node is
// inside or when one of its segments comes within the radius of the source
// geometry (around.cc:935-966), and a relation counts when a member node is
// inside or a member way is (around.cc:265-311). The approximation was here
// until the around corpus caught it — its case 19 has a radius of 0 and a
// polyline that crosses a way between the way's two nodes, so no member node
// is within any distance of it.
package around

import (
	"math"
	"strings"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("around", New)
}

// Statement is the Go port of Around_Statement.
type Statement struct {
	statement.Base
	from, into string
	radius     float64
	// points/segments are the fixed source geometry when lat/lon or
	// polyline was given directly. When empty, the source is the `from` set's
	// own geometry instead, resolved fresh on every use by geometry().
	points   []geo.Point
	segments []geo.Segment
}

// New constructs an around statement. Validation is independent/cumulative
// per attribute, matching the C++ constructor.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "radius": "", "lat": "", "lon": "", "polyline": ""}
	statement.EvalAttributesArray("around", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	radius, _ := statement.Atof(full["radius"])
	if radius < 0 || full["radius"] == "" {
		gs.Errors.AddStaticError(`For the attribute "radius" of the element "around"` +
			` the only allowed values are nonnegative floats.`)
	}
	s.radius = radius

	// lat starts at the sentinel 100, which is what says "no centre was
	// given" at the end of this function.
	lat, lon := 100.0, 0.0
	latStr, lonStr, polylineStr := full["lat"], full["lon"], full["polyline"]
	if latStr != "" {
		lat, _ = statement.Atof(latStr)
		if lat < -90 || lat > 90 {
			gs.Errors.AddStaticError(`For the attribute "lat" of the element "around"` +
				` the only allowed values are floats between -90.0 and 90.0 or an empty value.`)
		}
	}
	if lonStr != "" {
		lon, _ = statement.Atof(lonStr)
		if lon < -180 || lon > 180 {
			// "-1800.0" is the C++'s own typo (around.cc:492), kept.
			gs.Errors.AddStaticError(`For the attribute "lon" of the element "around"` +
				` the only allowed values are floats between -1800.0 and 180.0 or an empty value.`)
		}
	}

	if polylineStr != "" {
		if latStr != "" || lonStr != "" {
			gs.Errors.AddStaticError(`In "around", the attribute "polyline" cannot be used if "lat" or "lon" are used.`)
		}
		s.points = parsePolyline(polylineStr, gs)
		for i := 0; i+1 < len(s.points); i++ {
			s.segments = append(s.segments, geo.Segment{First: s.points[i], Second: s.points[i+1]})
		}
	} else if lat < 100 {
		s.points = []geo.Point{{Lat: lat, Lon: lon}}
	}
	// Neither polyline nor lat/lon given: s.points stays empty, meaning
	// "use the `from` set's own geometry as the source" (see geometry()).

	return s
}

// parsePolyline ports around.cc:501-527. Three things about it are surprising,
// and all three are the C++'s:
//
//   - There is no "even number of values" check. A trailing value with no
//     partner is dropped without a word, so "1,2,3" is the single point (1,2).
//     The C++ reaches the same end by a comma-walking loop that reads its
//     fields with substr(from, to) — where the second argument is a length,
//     not an end — and gets the right numbers anyway, because atof stops at
//     the comma.
//   - Only the *last* point is range-checked. A polyline whose first point is
//     at latitude 500 is accepted in silence.
//   - The message for a bad longitude says "For a latitude entry", and gives
//     the range as "-1800.0 and 180.0". Both are the C++'s own (around.cc:
//     520-524).
//
// One divergence: the C++ reads points.back() without checking that any point
// was found, so a polyline of one value alone reads off the end of an empty
// vector. This guards instead.
func parsePolyline(raw string, gs *statement.GlobalSettings) []geo.Point {
	fields := strings.Split(raw, ",")
	points := make([]geo.Point, 0, len(fields)/2)
	for i := 0; i+1 < len(fields); i += 2 {
		lat, _ := statement.Atof(fields[i])
		lon, _ := statement.Atof(fields[i+1])
		points = append(points, geo.Point{Lat: lat, Lon: lon})
	}
	if len(points) == 0 {
		return points
	}

	last := points[len(points)-1]
	if last.Lat < -90 || last.Lat > 90 {
		gs.Errors.AddStaticError(`For a latitude entry in the attribute "polyline" of the element "around"` +
			` the only allowed values are floats between -90.0 and 90.0 or an empty value.`)
	}
	if last.Lon < -180 || last.Lon > 180 {
		gs.Errors.AddStaticError(`For a latitude entry in the attribute "polyline" of the element "around"` +
			` the only allowed values are floats between -1800.0 and 180.0 or an empty value.`)
	}
	return points
}

func (s *Statement) Name() string       { return "around" }
func (s *Statement) ResultName() string { return s.into }

// source is the geometry the radius is measured from: points to be within
// radius of, and segments to be within radius of. It is around.cc's
// simple_lat_lons and simple_segments (its third member, radius_lat_lons, is
// the tile-bucketed prefilter this rewrite replaces with an expanded-bbox
// test).
type source struct {
	points   []geo.Point
	segments []geo.Segment
}

// empty reports whether there is no source geometry at all, in which case
// nothing is within any distance of it.
func (s source) empty() bool { return len(s.points) == 0 && len(s.segments) == 0 }

// addPolyline is around.cc's add_way (around.cc:730-761): a line contributes
// every vertex as a point and every consecutive pair as a segment.
func (s *source) addPolyline(points []geo.Point) {
	s.points = append(s.points, points...)
	for i := 0; i+1 < len(points); i++ {
		s.segments = append(s.segments, geo.Segment{First: points[i], Second: points[i+1]})
	}
}

// geometry returns the fixed source if lat/lon or polyline was given, and
// otherwise reads it out of the `from` set, porting calc_lat_lons
// (around.cc:826-869): the set's own nodes and ways, plus the node and way
// members of its relations. A relation member of a relation is not followed,
// as in the C++.
func (s *Statement) geometry(rman *resource.Manager) source {
	if len(s.points) > 0 {
		return source{points: s.points, segments: s.segments}
	}
	from := rman.GetSet(s.from)
	if from == nil {
		return source{}
	}
	txn := rman.Transaction()

	var src source
	for _, nodes := range from.Nodes {
		for _, n := range nodes {
			src.points = append(src.points, geo.Point{Lat: n.Lat, Lon: n.Lon})
		}
	}
	for _, ways := range from.Ways {
		for _, w := range ways {
			src.addPolyline(geomstore.Polyline(w, txn))
		}
	}
	for _, rels := range from.Relations {
		for _, r := range rels {
			for _, m := range r.Members {
				switch m.Type {
				case "node":
					if txn == nil {
						continue
					}
					if n, ok := txn.NodeByID(m.Ref); ok {
						src.points = append(src.points, geo.Point{Lat: n.Lat, Lon: n.Lon})
					}
				case "way":
					if txn == nil {
						continue
					}
					if w, ok := txn.WayByID(m.Ref); ok {
						src.addPolyline(geomstore.Polyline(w, txn))
					}
				}
			}
		}
	}
	return src
}

// isInside is around.cc's is_inside: true if point is within s.radius
// (great-circle) of any center point, exactly coincident with one (the
// radius==0 case), or within s.radius of any source segment's great circle
// and within the Pythagorean bound of both its endpoints.
func (s *Statement) isInside(p geo.Point, src source) bool {
	for _, c := range src.points {
		if s.radius > 0 && geo.GreatCircleDist(c, p) <= s.radius {
			return true
		}
		if math.Abs(c.Lat-p.Lat) < 1e-7 && math.Abs(c.Lon-p.Lon) < 1e-7 {
			return true
		}
	}
	for _, seg := range src.segments {
		if geo.GreatCircleLineDist(seg, p) > s.radius {
			continue
		}
		limit := math.Sqrt(math.Pow(geo.GreatCircleDist(seg.First, seg.Second), 2) + s.radius*s.radius)
		if geo.GreatCircleDist(seg.First, p) <= limit && geo.GreatCircleDist(seg.Second, p) <= limit {
			return true
		}
	}
	return false
}

// expandedBBoxContains reports whether p falls within [south,north] x
// [west,east] expanded by radius, using the same degrees-per-meter
// approximation as around.cc's add_coord (quarter-meridian = 10,000km
// convention), with longitude expansion scaled by cos(latitude) and the
// latitude clamped to +-89.9 degrees to avoid blow-up near the poles.
func expandedBBoxContains(p geo.Point, south, north, west, east, radius float64) bool {
	const degPerMeterLat = 90.0 / (10 * 1000 * 1000)
	latDelta := radius * degPerMeterLat
	scaleLat := south
	if math.Abs(north) < math.Abs(scaleLat) {
		scaleLat = north
	}
	if scaleLat > 89.9 {
		scaleLat = 89.9
	} else if scaleLat < -89.9 {
		scaleLat = -89.9
	}
	lonDelta := latDelta
	if lonFactor := math.Cos(scaleLat * math.Pi / 180); lonFactor > 0 {
		lonDelta = latDelta / lonFactor
	}
	return p.Lat >= south-latDelta && p.Lat <= north+latDelta &&
		p.Lon >= west-lonDelta && p.Lon <= east+lonDelta
}

// selection is the store-level hint this statement's source geometry gives:
// the bounding box of every source point and segment end, expanded by the
// radius. It is the Go stand-in for Around_Constraint::get_ranges
// (around.cc:146-155), which turns the same geometry into tile intervals.
//
// The expansion is expandBBox, and it is deliberately not the one
// expandedBBoxContains does: the two scale the longitude at opposite
// latitudes of the box, so the hint is always at least as wide as the
// filter. See the comment in expandBBox for why that direction is the
// necessary one.
//
// It reads more than the C++ does, and PLAN.md names the cost: a union of
// disks is not a rectangle, so a `from` set with two far-apart nodes gives
// one box that spans the gap between them. Reading too much is allowed; the
// two tests below are still what decide.
//
// The expansion runs once over the whole box rather than per point, which
// widens it a little further near a pole, where a single scale latitude for
// the whole span is more generous than each point's own. Wider is safe.
func (s *Statement) selection(src source) store.Selection {
	// A copy, not src.points itself: when the source is the statement's own
	// fixed geometry, src.points *is* s.points, and appending to it would
	// write into the statement.
	points := make([]geo.Point, 0, len(src.points)+2*len(src.segments))
	points = append(points, src.points...)
	for _, seg := range src.segments {
		points = append(points, seg.First, seg.Second)
	}
	south, north, west, east, ok := geo.BoundsOf(points)
	if !ok {
		return store.All()
	}
	south, north, west, east = expandBBox(south, north, west, east, s.radius)
	return store.WithinBbox(south, west, north, east)
}

// expandBBox widens a box by radius meters, with the same
// degrees-per-meter approximation expandedBBoxContains uses.
func expandBBox(south, north, west, east, radius float64) (float64, float64, float64, float64) {
	const degPerMeterLat = 90.0 / (10 * 1000 * 1000)
	latDelta := radius * degPerMeterLat

	// The scale latitude is the one furthest from the equator, where a
	// degree of longitude is shortest and the expansion therefore widest.
	scaleLat := math.Max(math.Abs(south), math.Abs(north))
	if scaleLat > 89.9 {
		scaleLat = 89.9
	}
	lonDelta := latDelta
	if lonFactor := math.Cos(scaleLat * math.Pi / 180); lonFactor > 0 {
		lonDelta = latDelta / lonFactor
	}
	return south - latDelta, north + latDelta, west - lonDelta, east + lonDelta
}

// inExpandedBBox is the cheap prefilter: true if p falls within the
// radius-expanded bbox of any center point, or of any segment's bounding
// box (covering points near the segment's middle, not just its endpoints).
func (s *Statement) inExpandedBBox(p geo.Point, src source) bool {
	for _, c := range src.points {
		if expandedBBoxContains(p, c.Lat, c.Lat, c.Lon, c.Lon, s.radius) {
			return true
		}
	}
	for _, seg := range src.segments {
		south, north := math.Min(seg.First.Lat, seg.Second.Lat), math.Max(seg.First.Lat, seg.Second.Lat)
		west, east := math.Min(seg.First.Lon, seg.Second.Lon), math.Max(seg.First.Lon, seg.Second.Lon)
		if expandedBBoxContains(p, south, north, west, east, s.radius) {
			return true
		}
	}
	return false
}

// segmentInside is around.cc's second is_inside overload (around.cc:906-933):
// true if any source point lies within s.radius of seg's great circle and
// within the Pythagorean bound of both its endpoints (the same shape as
// isInside, with the roles of point and segment exchanged), or if any source
// segment crosses seg.
func (s *Statement) segmentInside(seg geo.Segment, src source) bool {
	for _, c := range src.points {
		if geo.GreatCircleLineDist(seg, c) > s.radius {
			continue
		}
		limit := math.Sqrt(math.Pow(geo.GreatCircleDist(seg.First, seg.Second), 2) + s.radius*s.radius)
		if geo.GreatCircleDist(c, seg.First) <= limit && geo.GreatCircleDist(c, seg.Second) <= limit {
			return true
		}
	}
	for _, other := range src.segments {
		if geo.SegmentsIntersect(other, seg) {
			return true
		}
	}
	return false
}

// wayInside is around.cc's third is_inside overload (around.cc:935-966): the
// member nodes first, then every segment between two consecutive member
// nodes. A member the store does not hold is skipped, which joins its two
// neighbours into one segment; the C++ cannot reach that case, because its
// way geometry store always resolves every member.
func (s *Statement) wayInside(w datatypes.WaySkeleton, txn store.Transaction, src source) bool {
	points := geomstore.Polyline(w, txn)
	for _, p := range points {
		if s.inExpandedBBox(p, src) && s.isInside(p, src) {
			return true
		}
	}
	for i := 0; i+1 < len(points); i++ {
		if s.segmentInside(geo.Segment{First: points[i], Second: points[i+1]}, src) {
			return true
		}
	}
	return false
}

// relationInside is around.cc's filter_relations_expensive (around.cc:265-311):
// a relation counts when one of its member nodes is inside or one of its
// member ways is. A member relation is not looked at, as in the C++.
func (s *Statement) relationInside(r datatypes.RelationSkeleton, txn store.Transaction, src source) bool {
	for _, m := range r.Members {
		switch m.Type {
		case "node":
			n, ok := txn.NodeByID(m.Ref)
			if !ok {
				continue
			}
			p := geo.Point{Lat: n.Lat, Lon: n.Lon}
			if s.inExpandedBBox(p, src) && s.isInside(p, src) {
				return true
			}
		case "way":
			w, ok := txn.WayByID(m.Ref)
			if ok && s.wayInside(w, txn, src) {
				return true
			}
		}
	}
	return false
}

// Execute fetches every node from the current Transaction and keeps those
// within radius of the source geometry. It produces nodes only, like
// around.cc:969-983, which reads Node_Skeleton alone
// (`get_elements_from_db< Uint32_Index, Node_Skeleton >`) and never touches
// ways: a way is reachable only through the query constraint below. Unlike
// bbox-query/polygon-query, the expensive (true-distance) filter runs
// directly inside Execute, matching the C++ engine's around.cc (which calls
// the constraint's expensive filter from within its own execute(), not
// deferred to a caller).
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	src := s.geometry(rman)
	if txn := rman.Transaction(); txn != nil && !src.empty() {
		for n := range txn.Nodes(s.selection(src)) {
			p := geo.Point{Lat: n.Lat, Lon: n.Lon}
			if s.inExpandedBBox(p, src) && s.isInside(p, src) {
				into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
			}
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Nodes[datatypes.UnindexedBucket])))
}

// QueryConstraint exposes around as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

// DeliversData: the <2000m threshold lives directly here, matching
// around.cc's Around_Constraint::delivers_data (no separate named constant).
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	if c.stmt.radius < 2000 {
		return statement.PreferRanges
	}
	return statement.IDsUseful
}

func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	src := c.stmt.geometry(rman)
	keep := func(n datatypes.NodeSkeleton) bool {
		return c.stmt.inExpandedBBox(geo.Point{Lat: n.Lat, Lon: n.Lon}, src)
	}
	set.Nodes = datatypes.FilterMap(set.Nodes, keep)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keep)
}

func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	src := c.stmt.geometry(rman)
	keepNode := func(n datatypes.NodeSkeleton) bool {
		return c.stmt.isInside(geo.Point{Lat: n.Lat, Lon: n.Lon}, src)
	}
	set.Nodes = datatypes.FilterMap(set.Nodes, keepNode)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keepNode)

	if txn := rman.Transaction(); txn != nil {
		keepWay := func(w datatypes.WaySkeleton) bool { return c.stmt.wayInside(w, txn, src) }
		set.Ways = datatypes.FilterMap(set.Ways, keepWay)
		set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)

		keepRel := func(r datatypes.RelationSkeleton) bool { return c.stmt.relationInside(r, txn, src) }
		set.Relations = datatypes.FilterMap(set.Relations, keepRel)
		set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRel)
	}
}
