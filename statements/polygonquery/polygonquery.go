// Package polygonquery ports Polygon_Query_Statement (polygon_query.cc/.h):
// a point-in-polygon filter against an arbitrary lat/lon polygon.
//
// Since Phase 15 this is the real thing, not the ray cast over the raw edge
// list that Phase 2 wrote. The C++ cuts the polygon into tile-aligned pieces
// (Area::calc_aligned_segments), closes each tile row to the north
// (add_segment_blocks), and tests a point against the pieces of its own tile
// (check_area_block). That is not only an acceleration structure: the tile
// walk is where the answer comes from. Two things depend on it and on nothing
// else — a point exactly on the border reports HIT and counts as inside, and
// an edge that crosses the date line is cut at +-180 degrees by arithmetic
// that overflows an int32 and therefore covers an area no correct formula
// would give. The polygon_query corpus wants both. `geo/areablock.go` holds
// the whole port; read its doc comment for the two integer quirks.
//
// The way half is collect_ways with its ways_inside map
// (polygon_query.cc:410-541): a way counts when one of its own points is
// strictly inside the polygon, or when one of its segments crosses a polygon
// segment away from the shared end points, or when the middle of one of its
// segments is inside. This replaces the "any member node is inside"
// approximation that Phase 2 wrote and that Phases 13b and 13c already lifted
// from `around` and `bbox-query`.
//
// The relation half is the constraint's own (polygon_query.cc:104-127): the
// member nodes and the member ways are filtered with add_border off, and a
// relation stays when one of them survives (filter_relations_expensive,
// collect_members.h:692-730). A member relation is not looked at, as in the
// C++.
//
// # What is still absent
//
//   - C++ family-specific polygon tile ranges and way/relation parent
//     postings. Standalone node execution sends a conservative polygon bbox
//     to stores that can use it. Way and relation candidate collection still
//     scans before the exact test.
//   - Areas. The C++ marks its own area filtering "TODO" in both halves of
//     the constraint, so there is nothing to port.
//   - Attic data, as everywhere in this rewrite.
//
// # One divergence with a reason
//
// A way whose member node the store does not hold has no geometry at all and
// is dropped, which is make_geometry's own rule (collect_members.cc:838-855:
// it clears the result and returns it). `bbox-query` instead skips the
// missing member and joins its two neighbours; the C++ cannot reach either
// case, because its way geometry store always resolves every member.
package polygonquery

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("polygon-query", New)
}

// Statement is the Go port of Polygon_Query_Statement.
type Statement struct {
	statement.Base
	into            string
	edges           []geo.Point
	coversLargeArea bool
	// blocks is the polygon's Aligned_Segment list, grouped by tile index and
	// turned into the two-point Area_Blocks that collect_nodes and
	// collect_ways build for each tile.
	blocks map[uint32][]geo.AreaBlock
}

// New constructs a polygon-query statement. Every validation below is
// independent and cumulative (a malformed pair doesn't stop later pairs
// from also being checked), matching the C++ constructor.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "bounds": ""}
	statement.EvalAttributesArray("polygon-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	edges := parseBounds(full["bounds"], gs)
	if len(edges) < 3 {
		gs.Errors.AddStaticError(`For the attribute "bounds" of the element "polygon-query"` +
			` at least 3 lat/lon float value pairs must be provided.`)
	}
	for _, e := range edges {
		if e.Lat < -90 || e.Lat > 90 {
			gs.Errors.AddStaticError(`For the attribute "bounds" of the element "polygon-query"` +
				` the only allowed values for latitude are floats between -90.0 and 90.0.`)
		}
		if e.Lon < -180 || e.Lon > 180 {
			gs.Errors.AddStaticError(`For the attribute "bounds" of the element "polygon-query"` +
				` the only allowed values for longitude are floats between -180.0 and 180.0.`)
		}
	}

	s.edges = edges
	s.coversLargeArea = geo.CoversLargeArea(edges)
	s.blocks = buildBlocks(edges)
	return s
}

// buildBlocks is the tail of the C++ constructor (polygon_query.cc:314-321):
// each edge, and the closing one from the last point back to the first, is cut
// into tile-aligned pieces, and each tile row is then closed to the north. The
// sort the C++ does before add_segment_blocks only puts equal tile indices
// beside each other, which the grouping inside AddSegmentBlocks does anyway.
//
// The result is the same Area_Block list collect_nodes and collect_ways build
// per tile, computed once here instead of on every walk.
func buildBlocks(edges []geo.Point) map[uint32][]geo.AreaBlock {
	var segments []geo.AlignedSegment
	for i := 1; i < len(edges); i++ {
		geo.CalcAlignedSegmentsDeg(&segments, edges[i-1].Lat, edges[i-1].Lon, edges[i].Lat, edges[i].Lon)
	}
	if len(edges) > 0 {
		last := edges[len(edges)-1]
		geo.CalcAlignedSegmentsDeg(&segments, last.Lat, last.Lon, edges[0].Lat, edges[0].Lon)
	}
	segments = geo.AddSegmentBlocks(segments)

	blocks := map[uint32][]geo.AreaBlock{}
	for _, s := range segments {
		blocks[s.Upper] = append(blocks[s.Upper], geo.AreaBlock{Coors: []uint64{s.LowerA, s.LowerB}})
	}
	return blocks
}

// parseBounds ports the istringstream loop of the C++ constructor
// (polygon_query.cc:281-295), which is stricter and stranger than a split on
// whitespace:
//
//	while (in.good()) {
//	  in >> lat;
//	  if (!in.good()) { error; break; }
//	  in >> lon;
//	  edges.push_back(...);
//	}
//
// Three consequences, all of them the C++'s and all pinned by tests. Anything
// after the last complete pair that is not another number gives the
// even-number error, **a trailing space included** — that is why the corpus
// translations in engine/unittests_geo_test.go write no trailing space where
// the C++ driver does. A value that is not a number at all stops the read
// where it stands, so "1 2 x 4" is the one pair (1,2) plus the error. And a
// lone number gives the error too, because reading it reaches the end of the
// input and clears the stream's good state.
//
// One divergence: the C++ leaves lon unread when the second extraction of a
// pair fails, which in C++11 stores 0. This reads the same 0 explicitly.
func parseBounds(raw string, gs *statement.GlobalSettings) []geo.Point {
	evenNumber := func() {
		gs.Errors.AddStaticError(`For the attribute "bounds" of the element "polygon-query"` +
			` an even number of float values must be provided.`)
	}

	var edges []geo.Point
	pos := 0
	for {
		lat, n, ok := statement.ScanFloat(raw[pos:])
		pos += n
		// Either the read failed, or it consumed the rest of the input, which
		// is the eofbit the C++ tests for.
		if !ok || pos >= len(raw) {
			evenNumber()
			return edges
		}

		lon, n, _ := statement.ScanFloat(raw[pos:])
		pos += n
		edges = append(edges, geo.Point{Lat: lat, Lon: lon})
		if pos >= len(raw) {
			return edges
		}
	}
}

func (s *Statement) Name() string       { return "polygon-query" }
func (s *Statement) ResultName() string { return s.into }

// nodeInside is collect_nodes for one node (polygon_query.cc:342-407). The
// node is tested only against the polygon pieces of its own tile; a node in a
// tile the polygon does not reach is outside by construction. addBorder is
// the C++'s own flag: with it on, a node exactly on the border counts as
// inside; with it off, a HIT toggles the low bit like any other state and the
// node is inside only if the crossing count says so.
func (s *Statement) nodeInside(lat, lon float64, addBorder bool) bool {
	ilat := geo.ILat(lat)
	ilon := geo.ILon(lon)
	idx := geo.LLUpper(ilat, ilon) & 0xffffff00

	inside := 0
	for _, block := range s.blocks[idx] {
		check := geo.CheckAreaBlock(idx, block, ilat, ilon)
		if check == geo.HIT && addBorder {
			inside = 1
			break
		} else if check != 0 {
			inside ^= check
		}
	}
	return inside != 0
}

// wayGeometry is Way_Geometry_Store::get_geometry over make_geometry
// (collect_members.cc:838-855): the way's node references as index/offset
// pairs, or nothing at all if the store does not hold one of them.
func wayGeometry(w datatypes.WaySkeleton, txn store.Transaction) []geo.QuadCoord {
	coords := make([]geo.QuadCoord, 0, len(w.NodeRefs))
	for _, ref := range w.NodeRefs {
		n, ok := txn.NodeByID(ref)
		if !ok {
			return nil
		}
		ilat := geo.ILat(n.Lat)
		ilon := geo.ILon(n.Lon)
		coords = append(coords, geo.QuadCoord{Upper: geo.LLUpper(ilat, ilon), Lower: geo.LLLower(ilat, ilon)})
	}
	return coords
}

// collectWays is collect_ways (polygon_query.cc:410-541). It returns the
// ways_inside map: the ids of the ways that meet the polygon.
//
// A way gets in through one of two tests, both run tile by tile. The first is
// the point test, which counts only when the crossing state has a toggle bit
// — a way point exactly on the border is a HIT and is deliberately NOT
// enough, whatever addBorder says. The second is the segment test: a crossing
// away from the shared end points (INTERSECT) always counts, a segment lying
// on the border (HIT) counts only with addBorder on, and otherwise the middle
// of each way segment is tested against the polygon like a point.
func (s *Statement) collectWays(ways []datatypes.WaySkeleton, txn store.Transaction, addBorder bool) map[datatypes.ObjectID]bool {
	type coordRef struct {
		lower uint32
		id    datatypes.ObjectID
	}

	wayCoordsToID := map[uint32][]coordRef{}
	waySegments := map[uint32][]geo.AreaBlock{}
	for _, w := range ways {
		coords := wayGeometry(w, txn)
		for _, c := range coords {
			wayCoordsToID[c.Upper] = append(wayCoordsToID[c.Upper], coordRef{lower: c.Lower, id: w.ID})
		}
		geo.AddWayToAreaBlocks(coords, uint64(w.ID), waySegments)
	}

	inside := map[datatypes.ObjectID]bool{}

	// check nodes
	for coordIdx, refs := range wayCoordsToID {
		areas := s.blocks[coordIdx&0xffffff00]
		if len(areas) == 0 {
			continue
		}
		for _, ref := range refs {
			ilat := geo.ILatOf(coordIdx, ref.lower)
			ilon := geo.ILonOf(coordIdx, ref.lower)

			state := 0
			for _, block := range areas {
				check := geo.CheckAreaBlock(coordIdx&0xffffff00, block, ilat, ilon)
				if check == geo.HIT {
					state = geo.HIT
					break
				}
				state ^= check
			}
			if state&(geo.ToggleEast|geo.ToggleWest) != 0 {
				inside[ref.id] = true
			}
		}
	}

	// check segments
	for tileIdx, areas := range s.blocks {
		for _, seg := range waySegments[tileIdx] {
			id := datatypes.ObjectID(seg.ID)
			state := 0
			for _, block := range areas {
				intersect := geo.IntersectsInner(seg, block)
				if intersect == geo.Intersect {
					inside[id] = true
					break
				} else if intersect == geo.HIT {
					if addBorder {
						inside[id] = true
					} else {
						state = 0
					}
					break
				}
				geo.HasInnerPoints(seg, block, &state)
			}
			if (state != 0 && state&geo.HIT == 0) || (state != 0 && addBorder) {
				inside[id] = true
			}
		}
	}

	return inside
}

// relationFilter is the relation half of Polygon_Constraint::filter
// (polygon_query.cc:104-127) followed by filter_relations_expensive
// (collect_members.h:692-730): the member nodes and the member ways of every
// relation of the set are filtered with the border counted as OUTSIDE, and a
// relation stays when one of them survives. A member relation is not looked
// at, as in the C++.
func (s *Statement) relationFilter(set *datatypes.Set, txn store.Transaction) func(datatypes.RelationSkeleton) bool {
	var memberWays []datatypes.WaySkeleton
	seenWay := map[datatypes.ObjectID]bool{}
	nodeInside := map[datatypes.ObjectID]bool{}

	collect := func(relations map[datatypes.Index][]datatypes.RelationSkeleton) {
		for _, list := range relations {
			for _, r := range list {
				for _, m := range r.Members {
					switch m.Type {
					case "node":
						if _, done := nodeInside[m.Ref]; done {
							continue
						}
						n, ok := txn.NodeByID(m.Ref)
						nodeInside[m.Ref] = ok && s.nodeInside(n.Lat, n.Lon, false)
					case "way":
						if seenWay[m.Ref] {
							continue
						}
						seenWay[m.Ref] = true
						if w, ok := txn.WayByID(m.Ref); ok {
							memberWays = append(memberWays, w)
						}
					}
				}
			}
		}
	}
	collect(set.Relations)
	collect(set.AtticRelations)

	wayInside := s.collectWays(memberWays, txn, false)

	return func(r datatypes.RelationSkeleton) bool {
		for _, m := range r.Members {
			switch m.Type {
			case "node":
				if nodeInside[m.Ref] {
					return true
				}
			case "way":
				if wayInside[m.Ref] {
					return true
				}
			}
		}
		return false
	}
}

// selection is the store-level hint the polygon's own outline gives: the
// bounding box of its edge points. It is the Go stand-in for
// Polygon_Constraint::get_ranges (polygon_query.cc:61-66), which asks the
// statement for the tiles its blocks occupy.
//
// A polygon is not a rectangle, so this reads more than the tile list does —
// which is allowed, and which the tile-by-tile test in nodeInside still
// narrows to the right answer. store.WithinBbox declines the box of a
// polygon that crosses the antimeridian, so such a query reads everything,
// which is the same conservative choice around makes.
func (s *Statement) selection() store.Selection {
	south, north, west, east, ok := geo.BoundsOf(s.edges)
	if !ok {
		return store.All()
	}
	return store.WithinBbox(south, west, north, east)
}

// Execute fetches every node from the current Transaction and keeps only
// those inside the polygon, with the border counted as inside. Only nodes are
// touched here, which is what the C++'s own execute does too
// (polygon_query.cc:544-558: it reads Node_Skeleton alone); way and relation
// filtering is exposed solely through QueryConstraint.
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		for n := range txn.Nodes(s.selection()) {
			if s.nodeInside(n.Lat, n.Lon, true) {
				into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
			}
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Nodes[datatypes.UnindexedBucket])))
}

// QueryConstraint exposes polygon-query as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	if c.stmt.coversLargeArea {
		return statement.IDsUseful
	}
	return statement.PreferRanges
}

// FilterCheap is the cheap half of Polygon_Constraint::filter
// (polygon_query.cc:76-96): the nodes, with the border counted as inside. Its
// way and relation halves are range prefilters, which this rewrite has no
// index for.
func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	keep := func(n datatypes.NodeSkeleton) bool { return c.stmt.nodeInside(n.Lat, n.Lon, true) }
	set.Nodes = datatypes.FilterMap(set.Nodes, keep)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keep)
}

// FilterExpensive is the expensive half of Polygon_Constraint::filter
// (polygon_query.cc:99-156): the ways of the set by their own geometry with
// the border counted as inside, then the relations by their members with the
// border counted as outside.
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	txn := rman.Transaction()
	if txn == nil {
		return
	}

	var ways []datatypes.WaySkeleton
	for _, list := range set.Ways {
		ways = append(ways, list...)
	}
	for _, list := range set.AtticWays {
		ways = append(ways, list...)
	}
	waysInside := c.stmt.collectWays(ways, txn, true)
	keepWay := func(w datatypes.WaySkeleton) bool { return waysInside[w.ID] }
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)

	keepRelation := c.stmt.relationFilter(set, txn)
	set.Relations = datatypes.FilterMap(set.Relations, keepRelation)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRelation)
}
