// Package around ports Around_Statement (around.cc/.h): a radius (or
// polyline-buffer) geographic filter. See PLAN.md phase 2 for scope: the
// great-circle distance/line-distance math and the point/segment
// "is_inside" tests are ported with the C++ engine's exact formulas and
// constants (see package geo), but the tile-indexed cheap prefilter
// (radius_lat_lons bucketed by Uint32_Index) is replaced with a direct
// expanded-bbox test per center point — same purpose (cheaply exclude
// far-away candidates before the expensive great-circle check), no real
// tile index to bucket into yet. Way and relation membership is the C++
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
	"fmt"
	"math"
	"strconv"
	"strings"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
	"overpass-go/store"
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
	// polyline was given directly. When empty, the source is `from`'s own
	// node coordinates instead (resolved fresh on every Execute via
	// centers()).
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

	radius, err := strconv.ParseFloat(full["radius"], 64)
	if full["radius"] == "" || err != nil || radius < 0 {
		gs.Errors.AddStaticError("around: attribute \"radius\" must be a nonnegative number.")
	}
	s.radius = radius

	latStr, lonStr, polylineStr := full["lat"], full["lon"], full["polyline"]
	if latStr != "" {
		if lat, err := strconv.ParseFloat(latStr, 64); err != nil || lat < -90 || lat > 90 {
			gs.Errors.AddStaticError("around: attribute \"lat\" must be a number in [-90,90].")
		}
	}
	if lonStr != "" {
		if lon, err := strconv.ParseFloat(lonStr, 64); err != nil || lon < -180 || lon > 180 {
			gs.Errors.AddStaticError("around: attribute \"lon\" must be a number in [-180,180].")
		}
	}
	if polylineStr != "" && (latStr != "" || lonStr != "") {
		gs.Errors.AddStaticError("around: polyline cannot be used together with lat or lon.")
	}

	switch {
	case polylineStr != "":
		s.points = parsePolyline(polylineStr, gs)
		for i := 0; i+1 < len(s.points); i++ {
			s.segments = append(s.segments, geo.Segment{First: s.points[i], Second: s.points[i+1]})
		}
	case latStr != "":
		lat, _ := strconv.ParseFloat(latStr, 64)
		lon, _ := strconv.ParseFloat(lonStr, 64)
		s.points = []geo.Point{{Lat: lat, Lon: lon}}
	}
	// Neither polyline nor lat/lon given: s.points stays empty, meaning
	// "use `from`'s own node coordinates as the source" (see centers()).

	return s
}

func parsePolyline(raw string, gs *statement.GlobalSettings) []geo.Point {
	parts := strings.Split(raw, ",")
	if len(parts)%2 != 0 {
		gs.Errors.AddStaticError("around: polyline must contain an even number of comma-separated float values.")
		return nil
	}
	points := make([]geo.Point, 0, len(parts)/2)
	for i := 0; i+1 < len(parts); i += 2 {
		lat, latErr := strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
		lon, lonErr := strconv.ParseFloat(strings.TrimSpace(parts[i+1]), 64)
		if latErr != nil || lat < -90 || lat > 90 {
			gs.Errors.AddStaticError(fmt.Sprintf("around: polyline latitude %q out of range [-90,90].", parts[i]))
		}
		if lonErr != nil || lon < -180 || lon > 180 {
			gs.Errors.AddStaticError(fmt.Sprintf("around: polyline longitude %q out of range [-180,180].", parts[i+1]))
		}
		points = append(points, geo.Point{Lat: lat, Lon: lon})
	}
	return points
}

func (s *Statement) Name() string       { return "around" }
func (s *Statement) ResultName() string { return s.into }

// centers returns the fixed source points if any were given, else the
// coordinates of every node currently in the `from` set.
func (s *Statement) centers(rman *resource.Manager) []geo.Point {
	if len(s.points) > 0 {
		return s.points
	}
	from := rman.GetSet(s.from)
	if from == nil {
		return nil
	}
	var pts []geo.Point
	for _, nodes := range from.Nodes {
		for _, n := range nodes {
			pts = append(pts, geo.Point{Lat: n.Lat, Lon: n.Lon})
		}
	}
	return pts
}

// isInside is around.cc's is_inside: true if point is within s.radius
// (great-circle) of any center point, exactly coincident with one (the
// radius==0 case), or within s.radius of any source segment's great circle
// and within the Pythagorean bound of both its endpoints.
func (s *Statement) isInside(p geo.Point, centers []geo.Point) bool {
	for _, c := range centers {
		if s.radius > 0 && geo.GreatCircleDist(c, p) <= s.radius {
			return true
		}
		if math.Abs(c.Lat-p.Lat) < 1e-7 && math.Abs(c.Lon-p.Lon) < 1e-7 {
			return true
		}
	}
	for _, seg := range s.segments {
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

// inExpandedBBox is the cheap prefilter: true if p falls within the
// radius-expanded bbox of any center point, or of any segment's bounding
// box (covering points near the segment's middle, not just its endpoints).
func (s *Statement) inExpandedBBox(p geo.Point, centers []geo.Point) bool {
	for _, c := range centers {
		if expandedBBoxContains(p, c.Lat, c.Lat, c.Lon, c.Lon, s.radius) {
			return true
		}
	}
	for _, seg := range s.segments {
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
func (s *Statement) segmentInside(seg geo.Segment, centers []geo.Point) bool {
	for _, c := range centers {
		if geo.GreatCircleLineDist(seg, c) > s.radius {
			continue
		}
		limit := math.Sqrt(math.Pow(geo.GreatCircleDist(seg.First, seg.Second), 2) + s.radius*s.radius)
		if geo.GreatCircleDist(c, seg.First) <= limit && geo.GreatCircleDist(c, seg.Second) <= limit {
			return true
		}
	}
	for _, src := range s.segments {
		if geo.SegmentsIntersect(src, seg) {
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
func (s *Statement) wayInside(w datatypes.WaySkeleton, txn store.Transaction, centers []geo.Point) bool {
	points := make([]geo.Point, 0, len(w.NodeRefs))
	for _, ref := range w.NodeRefs {
		n, ok := txn.NodeByID(ref)
		if !ok {
			continue
		}
		points = append(points, geo.Point{Lat: n.Lat, Lon: n.Lon})
	}
	for _, p := range points {
		if s.inExpandedBBox(p, centers) && s.isInside(p, centers) {
			return true
		}
	}
	for i := 0; i+1 < len(points); i++ {
		if s.segmentInside(geo.Segment{First: points[i], Second: points[i+1]}, centers) {
			return true
		}
	}
	return false
}

// relationInside is around.cc's filter_relations_expensive (around.cc:265-311):
// a relation counts when one of its member nodes is inside or one of its
// member ways is. A member relation is not looked at, as in the C++.
func (s *Statement) relationInside(r datatypes.RelationSkeleton, txn store.Transaction, centers []geo.Point) bool {
	for _, m := range r.Members {
		switch m.Type {
		case "node":
			n, ok := txn.NodeByID(m.Ref)
			if !ok {
				continue
			}
			p := geo.Point{Lat: n.Lat, Lon: n.Lon}
			if s.inExpandedBBox(p, centers) && s.isInside(p, centers) {
				return true
			}
		case "way":
			w, ok := txn.WayByID(m.Ref)
			if ok && s.wayInside(w, txn, centers) {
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
	centers := s.centers(rman)
	if txn := rman.Transaction(); txn != nil && len(centers) > 0 {
		for _, n := range txn.AllNodes() {
			p := geo.Point{Lat: n.Lat, Lon: n.Lon}
			if s.inExpandedBBox(p, centers) && s.isInside(p, centers) {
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
	centers := c.stmt.centers(rman)
	keep := func(n datatypes.NodeSkeleton) bool {
		return c.stmt.inExpandedBBox(geo.Point{Lat: n.Lat, Lon: n.Lon}, centers)
	}
	set.Nodes = datatypes.FilterMap(set.Nodes, keep)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keep)
}

func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	centers := c.stmt.centers(rman)
	keepNode := func(n datatypes.NodeSkeleton) bool {
		return c.stmt.isInside(geo.Point{Lat: n.Lat, Lon: n.Lon}, centers)
	}
	set.Nodes = datatypes.FilterMap(set.Nodes, keepNode)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keepNode)

	if txn := rman.Transaction(); txn != nil {
		keepWay := func(w datatypes.WaySkeleton) bool { return c.stmt.wayInside(w, txn, centers) }
		set.Ways = datatypes.FilterMap(set.Ways, keepWay)
		set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)

		keepRel := func(r datatypes.RelationSkeleton) bool { return c.stmt.relationInside(r, txn, centers) }
		set.Relations = datatypes.FilterMap(set.Relations, keepRel)
		set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRel)
	}
}
