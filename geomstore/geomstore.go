// Package geomstore holds the store-backed geometry builders: the Go analogue
// of Way_Geometry_Store and Way_Bbox_Geometry_Store (data/way_geometry_store.cc),
// of Relation_Geometry_Store (data/relation_geometry_store.cc), and of
// Geometry_From_Quad_Coords, the broker in data/geometry_from_quad_coords.cc
// that turns those stores' coordinate lists into an Opaque_Geometry for the
// output mode at hand.
//
// # Why this is a package of its own
//
// It was part of `geometry` in Phase 16a. Phase 16b had to divide the two,
// because a derived element carries its own geometry (Derived_Structure::
// get_geometry, which `make` writes and `print` reads), so datatypes.Derived
// must hold a geometry.Geometry — and these builders read a datatypes
// skeleton through a store.Transaction. One package holding both the value
// type and the builders would make datatypes and geometry import each other.
// The value type went down below datatypes, where it needs nothing but `geo`,
// and the builders stayed up here, above `store`.
//
// Cost divergence, and it is only cost: the C++ builds one store for a whole
// Set before it prints anything, so every node a way needs is read in one
// indexed range scan. There is no tile index here (PLAN.md, Phase 1), so
// ForWay and ForRelation look each node up by id through store.Transaction as
// they meet it. Both give the same coordinates.
package geomstore

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/store"
)

// Detail is how much geometry a caller wants. It is the same three-way
// choice that Print_Statement's `geometry` attribute makes (print.cc:115-122)
// and that Geometry_From_Quad_Coords::make_way_geom then reads off the output
// mode (geometry_from_quad_coords.cc:52-58).
//
// It is a type of this package rather than output.Mode because `output`
// imports this package; the mapping from mode bits onto a Detail lives in
// statements/print, which is where the C++ makes it too.
type Detail int

// The four detail levels. Their order is the order make_way_geom tests the
// mode bits in: GEOMETRY wins over BOUNDS, which wins over CENTER.
const (
	// DetailNone builds nothing — `out`, `out skel`, `out meta`.
	DetailNone Detail = iota
	// DetailFull builds the full per-position geometry — `out geom`.
	DetailFull
	// DetailBounds builds a bounding box only — `out bb`.
	DetailBounds
	// DetailCenter builds the bbox's center point only — `out center`.
	DetailCenter
)

// ForNode returns a node's geometry, which is always its own coordinate.
// print.cc:264-268 builds a Point_Geometry for a node whatever the mode is,
// so this takes no Detail.
func ForNode(n datatypes.NodeSkeleton) geometry.Geometry { return geometry.Point(n.Lat, n.Lon) }

// ForWay returns the geometry `detail` asks for, reading the way's nodes out
// of txn. It ports Geometry_From_Quad_Coords::make_way_geom
// (geometry_from_quad_coords.cc:51-91).
//
// clip is `print`'s s/w/n/e restriction, or nil for none; see clipWay for
// what it does. A nil txn gives a null geometry, as does DetailNone — the
// C++ reaches the same answer by leaving way_geometry_store a null pointer
// unless one of the three mode bits is set (print.cc:220-222).
func ForWay(w datatypes.WaySkeleton, txn store.Transaction, clip *geometry.Bbox, detail Detail) geometry.Geometry {
	if txn == nil || detail == DetailNone {
		return geometry.Null()
	}
	pts := wayPositions(w, txn)
	if clip != nil {
		clipWay(pts, *clip)
	}

	if detail == DetailFull {
		return geometry.Way(pts)
	}

	b, ok := plainBounds(pts)
	if !ok {
		return geometry.Null()
	}
	if detail == DetailBounds {
		return geometry.Box(b)
	}
	// make_way_geom builds the center as the plain mean of the extremes
	// rather than through Bbox_Double::center_lon, so it has no
	// antimeridian correction. It needs none: plainBounds never returns a
	// box whose east is smaller than its west.
	return geometry.Point((b.South+b.North)/2, (b.West+b.East)/2)
}

// ForRelation returns the geometry `detail` asks for, reading the relation's
// node and way members out of txn. It ports
// Geometry_From_Quad_Coords::make_relation_geom
// (geometry_from_quad_coords.cc:186-262).
func ForRelation(r datatypes.RelationSkeleton, txn store.Transaction, clip *geometry.Bbox, detail Detail) geometry.Geometry {
	if txn == nil || detail == DetailNone {
		return geometry.Null()
	}
	comps := relationComponents(r, txn, clip)

	if detail == DetailFull {
		return geometry.Relation(comps)
	}

	b, ok := relationPlainBounds(comps)
	if !ok {
		return geometry.Null()
	}
	if detail == DetailBounds {
		return geometry.Box(b)
	}
	return geometry.Point((b.South+b.North)/2, (b.West+b.East)/2)
}

// Polyline returns a way's known member coordinates in order — the
// Way_Geometry_Store::get_geometry lookup that geo-filtering statements want,
// with the positions the store does not hold left out rather than marked.
//
// This started as a private helper in statements/around (Phase 13c), which
// still uses it: dropping a missing node joins its two neighbours into one
// segment, which the C++ cannot reach because its store always yields one
// entry per node reference.
func Polyline(w datatypes.WaySkeleton, txn store.Transaction) []geo.Point {
	if txn == nil {
		return nil
	}
	pts := make([]geo.Point, 0, len(w.NodeRefs))
	for _, ref := range w.NodeRefs {
		if n, ok := txn.NodeByID(ref); ok {
			pts = append(pts, geo.Point{Lat: n.Lat, Lon: n.Lon})
		}
	}
	return pts
}

// wayPositions is Way_Geometry_Store::get_geometry: one entry for each node
// reference, in order, marked not-known when the store does not hold the
// node. The C++ writes Quad_Coord(0, 0) for that case.
func wayPositions(w datatypes.WaySkeleton, txn store.Transaction) []geometry.Position {
	pts := make([]geometry.Position, 0, len(w.NodeRefs))
	for _, ref := range w.NodeRefs {
		if n, ok := txn.NodeByID(ref); ok {
			pts = append(pts, geometry.Position{Lat: n.Lat, Lon: n.Lon, Known: true})
		} else {
			pts = append(pts, geometry.Position{})
		}
	}
	return pts
}

// relationComponents is Relation_Geometry_Store::get_geometry
// (relation_geometry_store.cc:151-206) followed by make_verbatim_rel_geom's
// per-member choice (geometry_from_quad_coords.cc:117-184): one component for
// each member, in member order.
//
//   - a node member the store holds becomes a KindPoint component;
//   - a node member it does not hold, or one the clip box rejects, becomes a
//     KindNull component. The C++ carries it as a one-entry vector holding
//     the missing-node sentinel, which make_verbatim_rel_geom then turns into
//     a Partial_Way_Geometry of one invalid point. Nothing can tell the two
//     apart: for a node member the serializer asks only has_center(), and a
//     way of no valid points answers false, as KindNull does;
//   - a way member becomes a KindWay component, or KindNull when the store
//     does not hold the way or the way has no node references;
//   - a way member of exactly *one* node reference becomes a KindPoint
//     component, or KindNull when that one position is not known. This looks
//     wrong and is deliberate: the C++ hands make_verbatim_rel_geom a
//     vector< vector< Quad_Coord > >, in which a node member and a one-node
//     way member are both a one-element inner vector, so the branch at
//     geometry_from_quad_coords.cc:145-148 (and 172-176) reads the way as a
//     node and builds a Point_Geometry. A point answers way_size() with 0, so
//     print_members finds no geometry for that member and writes a plain
//     self-closing <member/>. Keeping the member type here would print a
//     nested <nd> the C++ never prints;
//   - a relation member becomes a KindNull component. The C++ never resolves
//     one either.
func relationComponents(r datatypes.RelationSkeleton, txn store.Transaction, clip *geometry.Bbox) []geometry.Geometry {
	comps := make([]geometry.Geometry, 0, len(r.Members))
	for _, m := range r.Members {
		switch m.Type {
		case "node":
			n, ok := txn.NodeByID(m.Ref)
			if !ok || (clip != nil && !clip.Matches(n.Lat, n.Lon)) {
				comps = append(comps, geometry.Null())
				continue
			}
			comps = append(comps, geometry.Point(n.Lat, n.Lon))
		case "way":
			w, ok := txn.WayByID(m.Ref)
			if !ok {
				comps = append(comps, geometry.Null())
				continue
			}
			pts := wayPositions(w, txn)
			if clip != nil {
				clipRelationWay(pts, *clip)
			}
			switch {
			case len(pts) == 0:
				comps = append(comps, geometry.Null())
			case len(pts) == 1 && pts[0].Known:
				comps = append(comps, geometry.Point(pts[0].Lat, pts[0].Lon))
			case len(pts) == 1:
				comps = append(comps, geometry.Null())
			default:
				comps = append(comps, geometry.Way(pts))
			}
		default:
			comps = append(comps, geometry.Null())
		}
	}
	return comps
}

// plainBounds ports the min/max fold make_way_geom runs for the BOUNDS and
// CENTER modes (geometry_from_quad_coords.cc:60-84). It is deliberately not
// calcBoundsPositions: this fold has no antimeridian rule at all, so a way
// that crosses the date line gets a box that spans the globe the wrong way
// under `out bb`, while `out geom` gives it a correctly wrapped one. That
// disagreement is the C++'s, and is preserved.
//
// ok is false when no position was known, which the C++ spells as
// min_lat > max_lat and answers with a Null_Geometry.
func plainBounds(pts []geometry.Position) (geometry.Bbox, bool) {
	minLat, maxLat, minLon, maxLon := 100.0, -100.0, 200.0, -200.0
	for _, p := range pts {
		if !p.Known {
			continue
		}
		minLat, maxLat = min(minLat, p.Lat), max(maxLat, p.Lat)
		minLon, maxLon = min(minLon, p.Lon), max(maxLon, p.Lon)
	}
	if minLat > maxLat {
		return geometry.Bbox{}, false
	}
	return geometry.Bbox{South: minLat, West: minLon, North: maxLat, East: maxLon}, true
}

// relationPlainBounds ports the min/max fold make_relation_geom runs for the
// BOUNDS and CENTER modes (geometry_from_quad_coords.cc:190-256). Unlike the
// way fold it does have an antimeridian rule, and unlike calcBoundsPositions
// that rule triggers at a span of 180 degrees rather than over 180.
func relationPlainBounds(comps []geometry.Geometry) (geometry.Bbox, bool) {
	minLat, maxLat, minLon, maxLon := 100.0, -100.0, 200.0, -200.0
	forEachKnown(comps, func(p geometry.Position) {
		minLat, maxLat = min(minLat, p.Lat), max(maxLat, p.Lat)
		minLon, maxLon = min(minLon, p.Lon), max(maxLon, p.Lon)
	})
	if minLat > maxLat {
		return geometry.Bbox{}, false
	}

	if maxLon-minLon >= 180 {
		minLon, maxLon = 200, -200
		forEachKnown(comps, func(p geometry.Position) {
			if p.Lon < 0 {
				maxLon = max(maxLon, p.Lon)
			} else {
				minLon = min(minLon, p.Lon)
			}
		})
	}
	return geometry.Bbox{South: minLat, West: minLon, North: maxLat, East: maxLon}, true
}

// forEachKnown visits every known position of every component. A KindPoint
// component contributes its one point and a KindWay component every point it
// has, which is the two-branch loop of make_relation_geom.
func forEachKnown(comps []geometry.Geometry, visit func(geometry.Position)) {
	for _, c := range comps {
		for _, p := range c.PointList() {
			if p.Known {
				visit(p)
			}
		}
	}
}

// clipWay ports Way_Bbox_Geometry_Store::get_geometry
// (way_geometry_store.cc:155-213), the `out geom (s,w,n,e)` restriction. It
// forgets the coordinate of a position that is of no interest to the box,
// leaving `<nd ref="..."/>` with no lat/lon, and it keeps a position that is
// outside the box but next to one inside it so that the crossing segment
// still has both ends.
//
// A position is kept when: it is inside the box; or a neighbour is; or the
// segment to a neighbour crosses the box. last_dropped stops the backward
// half of each of those tests from reading a position that was just
// forgotten. The i += 2 and ++i steps are the C++'s own skips: they are safe
// because a position next to one that is inside the box is kept by the same
// rule.
//
// A position whose coordinate is not known is treated as outside the box and
// takes part in no segment. The C++ runs the same tests on the decoded
// missing-node sentinel, which lies at lat -91 and is outside every valid
// box; its segment tests then run on that nonsense coordinate, and this one
// does not.
func clipWay(pts []geometry.Position, b geometry.Bbox) {
	if len(pts) == 0 || b.North < b.South {
		return
	}
	lastDropped := false
	for i := 0; i < len(pts); i++ {
		if i < len(pts)-1 && b.MatchesPos(pts[i+1]) {
			i += 2 // The next and the following position are inside.
			lastDropped = false
			continue
		}
		if !lastDropped {
			if b.MatchesPos(pts[i]) {
				i++ // The next position is next to one inside.
				lastDropped = false
				continue
			}
			if i > 0 && b.MatchesPos(pts[i-1]) {
				lastDropped = false
				continue
			}
		}
		if i < len(pts)-1 && crosses(pts[i], pts[i+1], b) {
			i++
			lastDropped = false
			continue
		}
		if !lastDropped && i > 0 && crosses(pts[i-1], pts[i], b) {
			lastDropped = false
			continue
		}
		pts[i] = geometry.Position{}
		lastDropped = true
	}
}

// clipRelationWay ports the way-member half of
// Relation_Geometry_Store::get_geometry (relation_geometry_store.cc:170-201).
// It is a weaker rule than clipWay's: a position survives only when it or one
// of its two neighbours is inside the box, with no segment test at all. That
// is the C++'s asymmetry, not a simplification made here.
func clipRelationWay(pts []geometry.Position, b geometry.Bbox) {
	if len(pts) == 0 || b.North < b.South {
		return
	}
	if len(pts) == 1 {
		if !b.MatchesPos(pts[0]) {
			pts[0] = geometry.Position{}
		}
		return
	}

	this, next := b.MatchesPos(pts[0]), b.MatchesPos(pts[1])
	if !this && !next {
		pts[0] = geometry.Position{}
	}
	for i := 1; i < len(pts)-1; i++ {
		last := this
		this, next = next, b.MatchesPos(pts[i+1])
		if !last && !this && !next {
			pts[i] = geometry.Position{}
		}
	}
	if !this && !next {
		pts[len(pts)-1] = geometry.Position{}
	}
}

// crosses reports whether the segment between two known positions meets the
// box. An unknown endpoint means no segment.
func crosses(from, to geometry.Position, b geometry.Bbox) bool {
	if !from.Known || !to.Known {
		return false
	}
	return geo.BboxIntersectsSegment(from.Point(), to.Point(), b.South, b.North, b.West, b.East)
}
