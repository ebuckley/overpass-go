// Package geometry is the geometry value type and the algorithms that make a
// geometry out of other geometries: the Go analogue of core/geometry.h's
// Opaque_Geometry hierarchy, and of core/geometry.cc's length, make_trace and
// make_hull together with the right-hand-rule polygon construction they end
// in.
//
// The store-backed builders — the ones that read a way's or a relation's
// coordinates out of a store.Transaction — are in `geomstore`. They were part
// of this package in Phase 16a; Phase 16b had to divide the two, because
// datatypes.Derived now carries a geometry.Geometry of its own, and a package
// that imports `datatypes` cannot be imported by it. See geomstore's package
// doc.
//
// # Why this is beside `geo` and not inside it
//
// `geo` is pure math on plain numbers: it takes coordinates and gives
// coordinates, and it imports nothing but `math`. This package is a value
// type with a taxonomy, which is a different subject; the math it needs stays
// in `geo` and it calls it (geo.GreatCircleDist, geo.ILat and geo.ILon).
//
// # Geometry is computed on demand, and never stored on a skeleton
//
// A way's geometry is its nodes' coordinates, which is derived data. If it
// were a field of datatypes.WaySkeleton then every statement that makes or
// changes a set would have to keep it correct — some twenty-five statement
// packages, for a field that only `print` and a few evaluators read. The C++
// does the same thing: Way_Geometry_Store is built per use out of the ways
// plus the resource manager, and nothing is cached on Way_Skeleton.
//
// A *derived* element is the exception, in both engines. Its geometry is not
// derived from anything — it is data that `make` or `convert` wrote with
// `::geom=`, so Derived_Structure owns one and datatypes.Derived owns one.
//
// # One struct with a kind, not ten classes
//
// Opaque_Geometry has twenty-five pure virtual methods and ten subclasses.
// Most of the methods are has_line_geometry()/has_multiline_geometry()/
// has_components() predicates paired with per-position accessors, so
// output_xml.cc reads a geometry by asking which subclass it really is — the
// taxonomy leaks into the serializer. This rewrite has already collapsed
// three C++ template families the same way (the operator classes into one
// struct in evaluator/operators.go, the eight eval() overloads into one
// EvalContext, the two-phase Eval_Task into one call), and does it again
// here: one Geometry struct with a Kind, its positions or components, and a
// Bbox/Center accessor pair.
//
// The map from the C++ classes onto Kind:
//
//   - Null_Geometry            -> KindNull
//   - Point_Geometry           -> KindPoint
//   - Bbox_Geometry            -> KindBbox
//   - Linestring_Geometry      -> KindWay, every Position known
//   - Partial_Way_Geometry     -> KindWay, some Position not known
//   - Compound_Geometry        -> KindRelation, every component complete
//   - Partial_Relation_Geometry-> KindRelation, some component not complete
//   - Free_Polygon_Geometry    -> KindFreePolygon
//   - RHR_Polygon_Geometry     -> KindRHRPolygon
//
// The one distinction that had to survive the collapse is
// Partial_Way_Geometry's: a way whose nodes are not all in the store prints
// `<nd ref="..."/>` with no coordinates for the missing ones. "Position
// present, coordinate not known" is a real state, and Position.Known is it.
// The C++ spells that state as the out-of-range sentinel Point_Double(100.,
// 200.) and tests it with `lat < 100.`; an explicit flag says the same thing
// without a magic number, and without letting the sentinel escape into
// arithmetic.
//
// The two polygon kinds and the *nested* compound (a KindRelation whose
// components are themselves KindRelation) are what only an evaluator builds:
// `poly` and `hull` make the polygons, `gcat` and `trace` make the nested
// compounds. No OSM element reaches them.
//
// # Divergences from the C++, each deliberate
//
//   - An empty way (no node references at all) has no bbox and no center
//     here. The C++ disagrees with itself about this one: standing alone
//     such a way becomes a Linestring_Geometry, whose has_bbox() is a
//     hard-coded true, so `out geom` prints
//     `<bounds minlat="100.0000000" minlon="200.0000000" .../>` — the
//     invalid-bbox sentinel, printed as if it were data. As a member of a
//     relation the same way becomes a Null_Geometry (Compound) or an empty
//     Partial_Way_Geometry (Partial_Relation), and both answer has_bbox()
//     false. This package gives the second answer in both places.
//   - A position whose coordinate is not known takes no part in a bbox. In
//     the C++'s `out bb`/`out center` path (geometry_from_quad_coords.cc:60-91
//     and 190-262) it does: that path folds the raw Quad_Coord list without
//     testing for the missing-node sentinel Quad_Coord(0, 0), and that
//     sentinel decodes to lat -91.0000000 and lon -214.7483648, which then
//     win every min and every max. This rewrite has no coordinate encoding
//     and therefore no sentinel that decodes to a coordinate, so there is
//     nothing to fold in. (The `out geom` path skips missing positions in
//     both engines — calc_bounds tests `lat < 100.`.)
//   - Bbox clipping compares degrees, where the C++ compares the 1e-7-degree
//     integers it stores coordinates in. The two answers can differ only for
//     a point that sits within half a unit in the last place of a bbox edge.
package geometry

import "github.com/ebuckley/overpass-go/geo"

// Kind says what shape a Geometry has. It replaces the
// has_line_geometry()/has_multiline_geometry()/has_components()/
// has_faithful_way_geometry()/has_faithful_relation_geometry() predicate set
// of Opaque_Geometry — see the package doc for the map onto the C++ classes.
type Kind int

// The five kinds an OSM element can produce, and the two an evaluator can.
const (
	// KindNull is "no geometry", the answer for every element when the
	// output mode asks for none.
	KindNull Kind = iota
	// KindPoint is one coordinate: a node always, and a way or a relation
	// under `out center`.
	KindPoint
	// KindBbox is a bounding box alone: a way or a relation under `out bb`.
	KindBbox
	// KindWay is one position for each of a way's node references, in order.
	// It is the has_faithful_way_geometry() case of print_members.
	KindWay
	// KindRelation is one component for each of a relation's members, in
	// order. It is the has_faithful_relation_geometry() case. It is also
	// Compound_Geometry in its other use, as the result of `gcat` and of
	// `trace`, where the components can themselves be compounds.
	KindRelation
	// KindFreePolygon is a list of rings that `poly` built and nothing has
	// normalized — Free_Polygon_Geometry.
	KindFreePolygon
	// KindRHRPolygon is a list of rings that the right-hand-rule
	// construction has split at every self-intersection and oriented —
	// RHR_Polygon_Geometry, which `hull` and `poly` both end in.
	KindRHRPolygon
)

// Position is one point of a way's geometry. Known reports whether the
// coordinate is in the store; see the package doc for why this is a flag
// rather than the C++'s lat=100/lon=200 sentinel.
type Position struct {
	Lat, Lon float64
	Known    bool
}

// Point returns the position as a plain coordinate pair. The result is
// meaningless when Known is false.
func (p Position) Point() geo.Point { return geo.Point{Lat: p.Lat, Lon: p.Lon} }

// Bbox is a bounding box in degrees — the port of Bbox_Double
// (core/geometry.h:44-65).
//
// The antimeridian convention is the one core/geometry.h:80-84 states for
// has_bbox(), and it must survive end to end: west is usually smaller than
// east; an object that passes through every line of longitude has west -180
// and east 180; an object that crosses the date line without doing that has
// east *smaller* than west; and a single point has south == north and
// west == east.
type Bbox struct {
	South, West, North, East float64
}

// InvalidBbox is Bbox_Double::invalid (core/geometry.cc:28) — the value
// calc_bounds returns when it found no coordinate at all. It fails Valid.
var InvalidBbox = Bbox{South: 100, West: 200, North: 100, East: 200}

// Valid ports Bbox_Double::valid (core/geometry.h:51-56).
func (b Bbox) Valid() bool {
	return b.South >= -90 && b.South <= b.North && b.North <= 90 &&
		b.East >= -180 && b.East <= 180 && b.West >= -180 && b.West <= 180
}

// CenterLat ports Bbox_Double::center_lat (core/geometry.cc:31-34).
func (b Bbox) CenterLat() float64 { return (b.South + b.North) / 2 }

// CenterLon ports Bbox_Double::center_lon (core/geometry.cc:37-44). The two
// correcting branches are the antimeridian convention: when east is smaller
// than west the plain mean falls on the far side of the globe, so it is
// moved by half a turn.
func (b Bbox) CenterLon() float64 {
	if b.West <= b.East {
		return (b.West + b.East) / 2
	}
	if (b.West+b.East)/2 <= 0 {
		return (b.West+b.East)/2 + 180
	}
	return (b.West+b.East)/2 - 180
}

// Center is CenterLat and CenterLon together.
func (b Bbox) Center() geo.Point { return geo.Point{Lat: b.CenterLat(), Lon: b.CenterLon()} }

// Matches ports the matches_bbox method that Way_Bbox_Geometry_Store
// (way_geometry_store.cc:143-152) and Relation_Geometry_Store
// (relation_geometry_store.cc:139-148) spell identically, including its
// "north < south means the box is off" convention and its support for a box
// that crosses the date line.
func (b Bbox) Matches(lat, lon float64) bool {
	if b.North < b.South {
		return true
	}
	return lat >= b.South && lat <= b.North &&
		((lon >= b.West && lon <= b.East) ||
			(b.East < b.West && (lon >= b.West || lon <= b.East)))
}

// MatchesPos is Matches for a Position. A position whose coordinate is not
// known matches nothing; in the C++ the same test runs on the decoded
// sentinel, which lies at lat -91 and is therefore outside every valid box.
func (b Bbox) MatchesPos(p Position) bool { return p.Known && b.Matches(p.Lat, p.Lon) }

// Geometry is the geometry of one element. The zero value is a KindNull
// geometry, which is what every element gets when the output mode asks for
// no geometry at all.
type Geometry struct {
	kind  Kind
	pts   []Position
	comps []Geometry
	lines [][]geo.Point
	box   Bbox
}

// Null returns the geometry of an element that has none — Null_Geometry.
func Null() Geometry { return Geometry{} }

// Point returns a one-coordinate geometry — Point_Geometry.
func Point(lat, lon float64) Geometry {
	return Geometry{kind: KindPoint, pts: []Position{{Lat: lat, Lon: lon, Known: true}}}
}

// Box returns a bounding-box-only geometry — Bbox_Geometry.
func Box(b Bbox) Geometry { return Geometry{kind: KindBbox, box: b} }

// Way returns a way's geometry: one Position for each node reference, in
// order. It is Linestring_Geometry when every position is known and
// Partial_Way_Geometry when one is not.
func Way(pts []Position) Geometry { return Geometry{kind: KindWay, pts: pts} }

// Relation returns a relation's geometry: one component for each member, in
// order. It is Compound_Geometry when every component is complete and
// Partial_Relation_Geometry when one is not.
func Relation(comps []Geometry) Geometry { return Geometry{kind: KindRelation, comps: comps} }

// Compound is Relation under the other name the same C++ class carries: the
// container `gcat` and `trace` build, whose components need not be a
// relation's members and can be compounds themselves.
func Compound(comps []Geometry) Geometry { return Relation(comps) }

// Linestring returns a Linestring_Geometry over a plain point list — the way
// `lstr` and `hull` build one. Every position is known by construction, which
// is what makes it a Linestring_Geometry and not a Partial_Way_Geometry.
func Linestring(pts []geo.Point) Geometry {
	positions := make([]Position, 0, len(pts))
	for _, p := range pts {
		positions = append(positions, Position{Lat: p.Lat, Lon: p.Lon, Known: true})
	}
	return Way(positions)
}

// FreePolygon returns a Free_Polygon_Geometry over the rings `poly` was given,
// with each ring closed the way the C++ constructor closes it
// (core/geometry.cc:427-436): a ring whose last point is not its first gets
// its first point appended.
func FreePolygon(rings [][]geo.Point) Geometry {
	closed := make([][]geo.Point, 0, len(rings))
	for _, ring := range rings {
		if len(ring) > 0 && ring[0] != ring[len(ring)-1] {
			ring = append(append([]geo.Point(nil), ring...), ring[0])
		}
		closed = append(closed, ring)
	}
	return Geometry{kind: KindFreePolygon, lines: closed}
}

// Kind reports which shape this geometry has.
func (g Geometry) Kind() Kind { return g.kind }

// Positions returns a way's positions in node-reference order, and nil for
// every other kind. A non-nil result is the has_faithful_way_geometry() case
// of print_members (output_xml.cc:300); an entry with Known false is the
// way_pos_is_valid() false case.
func (g Geometry) Positions() []Position {
	if g.kind != KindWay {
		return nil
	}
	return g.pts
}

// PointList returns the positions this geometry holds directly: a point's one
// position and a way's whole list. It is nil for every other kind, the
// polygons included — their points are rings, and MultilineGeometry is how to
// read them.
func (g Geometry) PointList() []Position { return g.pts }

// Components returns a relation's per-member geometries in member order, and
// nil for every other kind. A non-nil result is the
// has_faithful_relation_geometry() case (output_xml.cc:329-359). Use
// HasComponents to tell "not a compound" from "a compound with no components",
// which `gcat` over an empty set makes and which print_geometry does treat
// differently.
func (g Geometry) Components() []Geometry {
	if g.kind != KindRelation {
		return nil
	}
	return g.comps
}

// HasComponents is Opaque_Geometry::has_components: true for the two compound
// classes whatever they hold, false for everything else.
func (g Geometry) HasComponents() bool { return g.kind == KindRelation }

// HasLineGeometry is Opaque_Geometry::has_line_geometry: one unbroken line of
// points. Linestring_Geometry always answers true; Partial_Way_Geometry
// answers true only when its points fall into exactly one run of known
// positions (core/geometry.h:311-313), because a gap makes it two lines.
func (g Geometry) HasLineGeometry() bool {
	return g.kind == KindWay && len(g.validSegments()) == 1
}

// LineGeometry is Opaque_Geometry::get_line_geometry, and is nil unless
// HasLineGeometry.
func (g Geometry) LineGeometry() []geo.Point {
	if !g.HasLineGeometry() {
		return nil
	}
	return g.validSegments()[0]
}

// HasMultilineGeometry is Opaque_Geometry::has_multiline_geometry: several
// lines of points. Partial_Way_Geometry answers true unconditionally — even
// when it has exactly one run, so a partial way answers true to both this and
// HasLineGeometry, and the caller's test order decides. The two polygon
// classes answer true as well, and Linestring_Geometry answers false.
func (g Geometry) HasMultilineGeometry() bool {
	switch g.kind {
	case KindFreePolygon, KindRHRPolygon:
		return true
	case KindWay:
		return !g.wayIsComplete()
	}
	return false
}

// MultilineGeometry is Opaque_Geometry::get_multiline_geometry: a polygon's
// rings, or a partial way's runs of known positions. It is nil for every other
// kind.
func (g Geometry) MultilineGeometry() [][]geo.Point {
	switch g.kind {
	case KindFreePolygon, KindRHRPolygon:
		return g.lines
	case KindWay:
		if g.wayIsComplete() {
			return nil
		}
		return g.validSegments()
	}
	return nil
}

// wayIsComplete reports whether every position of a way is known, which is
// exactly the Linestring_Geometry / Partial_Way_Geometry distinction that
// new_opaque_geometry makes (evaluator.cc:254-280). An empty way is complete,
// as it is there: the C++ folds an empty list with &=, which leaves the flag
// true.
func (g Geometry) wayIsComplete() bool {
	for _, p := range g.pts {
		if !p.Known {
			return false
		}
	}
	return true
}

// validSegments ports Partial_Way_Geometry's valid_segments
// (core/geometry.cc:315-336): the runs of known positions, in order. A
// complete way is one run — the whole list — which is Linestring_Geometry's
// own get_line_geometry.
//
// The C++ builds the list once in the constructor and starts it with one empty
// run whenever has_coords, so a way whose *first* position is unknown keeps a
// leading empty run. That empty run is what makes has_line_geometry() false
// for such a way even when the rest of it is one unbroken line, so it is
// reproduced rather than dropped.
func (g Geometry) validSegments() [][]geo.Point {
	if g.kind != KindWay {
		return nil
	}
	if g.wayIsComplete() {
		pts := make([]geo.Point, 0, len(g.pts))
		for _, p := range g.pts {
			pts = append(pts, p.Point())
		}
		return [][]geo.Point{pts}
	}
	if !g.wayHasCoords() {
		return nil
	}

	segments := [][]geo.Point{{}}
	if len(g.pts) > 0 && g.pts[0].Known {
		segments[0] = append(segments[0], g.pts[0].Point())
	}
	for i := 1; i < len(g.pts); i++ {
		if !g.pts[i].Known {
			continue
		}
		if !g.pts[i-1].Known {
			segments = append(segments, nil)
		}
		segments[len(segments)-1] = append(segments[len(segments)-1], g.pts[i].Point())
	}
	return segments
}

// Bbox returns the bounding box, and reports whether there is one — the
// has_bbox()/south()/north()/west()/east() group of Opaque_Geometry in one
// call.
func (g Geometry) Bbox() (Bbox, bool) {
	switch g.kind {
	case KindPoint:
		p := g.pts[0]
		return Bbox{South: p.Lat, West: p.Lon, North: p.Lat, East: p.Lon}, true
	case KindBbox:
		return g.box, true
	case KindWay:
		if !g.wayHasCoords() {
			return Bbox{}, false
		}
		return calcBoundsPositions(g.pts), true
	case KindRelation:
		b := calcBoundsComponents(g.comps)
		return b, b.Valid()
	case KindFreePolygon, KindRHRPolygon:
		// Both polygon classes hard-code has_bbox() to true, so an empty
		// ring list gives the invalid sentinel as data. That is the C++'s
		// answer and there is no second one to weigh it against, unlike the
		// empty way this package does diverge on.
		return calcBoundsLines(g.lines), true
	}
	return Bbox{}, false
}

// Center returns the center coordinate, and reports whether there is one —
// the has_center()/center_lat()/center_lon() group in one call. Every kind
// that has a bbox has a center, and it is the bbox's center; that is true of
// the C++ too, where each class computes both from the same cached
// Bbox_Double.
func (g Geometry) Center() (geo.Point, bool) {
	if g.kind == KindPoint {
		return g.pts[0].Point(), true
	}
	b, ok := g.Bbox()
	if !ok {
		return geo.Point{}, false
	}
	return b.Center(), true
}

// wayHasCoords is Partial_Way_Geometry::has_coords, extended to cover
// Linestring_Geometry as well.
//
// The C++ rule is two rules: a complete way always has a bbox and a center
// (Linestring_Geometry hard-codes both predicates to true), and a partial one
// has them when at least one position is known. "At least one position is
// known" says both at once, because a complete way with one position or more
// has every position known. The one input the two rules answer differently
// for is the way with no positions at all, and that is the documented
// divergence — see the package doc.
func (g Geometry) wayHasCoords() bool {
	for _, p := range g.pts {
		if p.Known {
			return true
		}
	}
	return false
}

// calcBoundsPositions ports calc_bounds for a point list
// (core/geometry.cc:118-160), which is what Linestring_Geometry and
// Partial_Way_Geometry compute their bbox with.
//
// The second pass is the antimeridian rule: a span wider than 180 degrees is
// more likely a box that crosses the date line than one that truly reaches
// halfway round the world, so the box is rebuilt from the smallest positive
// longitude (the west edge) and the largest negative one (the east edge). If
// even that leaves a gap of 180 degrees or less the points really do go
// around the world, and the box becomes the whole range -180..180.
func calcBoundsPositions(pts []Position) Bbox {
	south, west, north, east := 100.0, 200.0, -100.0, -200.0
	for _, p := range pts {
		if !p.Known {
			continue
		}
		south = min(south, p.Lat)
		west = min(west, p.Lon)
		north = max(north, p.Lat)
		east = max(east, p.Lon)
	}

	if north == -100 {
		return InvalidBbox
	}
	if east-west <= 180 {
		return Bbox{South: south, West: west, North: north, East: east}
	}

	wrappedWest, wrappedEast := 180.0, -180.0
	for _, p := range pts {
		if !p.Known {
			continue
		}
		if p.Lon > 0 {
			wrappedWest = min(wrappedWest, p.Lon)
		} else {
			wrappedEast = max(wrappedEast, p.Lon)
		}
	}
	if wrappedWest-wrappedEast > 180 {
		return Bbox{South: south, West: wrappedWest, North: north, East: wrappedEast}
	}
	return Bbox{South: south, West: -180, North: north, East: 180}
}

// calcBoundsLines ports calc_bounds for a list of point lists
// (core/geometry.cc:371-425), which is what Free_Polygon_Geometry,
// RHR_Polygon_Geometry and Partial_Way_Geometry's multiline form use. It is
// the point-list rule of calcBoundsPositions over every point of every line.
func calcBoundsLines(lines [][]geo.Point) Bbox {
	pts := []Position{}
	for _, line := range lines {
		for _, p := range line {
			pts = append(pts, Position{Lat: p.Lat, Lon: p.Lon, Known: true})
		}
	}
	return calcBoundsPositions(pts)
}

// calcBoundsComponents ports calc_bounds for a component list
// (core/geometry.cc:1686-1736), which is what Compound_Geometry and
// Partial_Relation_Geometry compute their bbox with.
//
// It is not the point-list rule applied to more points: it folds each
// component's own box, so a component that already crosses the date line
// (east < west) forces the second pass on its own, without any span test.
func calcBoundsComponents(comps []Geometry) Bbox {
	south, west, north, east := 100.0, 200.0, -100.0, -200.0
	wrapped := false
	for _, c := range comps {
		b, ok := c.Bbox()
		if !ok {
			continue
		}
		south = min(south, b.South)
		north = max(north, b.North)
		west = min(west, b.West)
		east = max(east, b.East)
		wrapped = wrapped || b.East < b.West
	}

	if north == -100 {
		return InvalidBbox
	}
	if !wrapped && east-west <= 180 {
		return Bbox{South: south, West: west, North: north, East: east}
	}

	west, east = 200, -200
	for _, c := range comps {
		b, ok := c.Bbox()
		if !ok {
			continue
		}
		switch {
		case b.East <= 0:
			east = max(east, b.East)
			if b.West >= 0 {
				west = min(west, b.West)
			}
		case b.West >= 0:
			west = min(west, b.West)
		default:
			// The components are too wildly distributed.
			return Bbox{South: south, West: -180, North: north, East: 180}
		}
	}
	if west-east > 180 {
		return Bbox{South: south, West: west, North: north, East: east}
	}
	return Bbox{South: south, West: -180, North: north, East: 180}
}
