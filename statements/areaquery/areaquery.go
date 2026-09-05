// Package areaquery ports Area_Query_Statement (area_query.cc/area_query.h):
// the `(area)` filter, and the same statement standing alone.
//
// Since Phase 19 the areas it tests against are the C++'s own implicit areas:
// the *closed ways of its input set*. Area_Constraint::filter
// (area_query.cc:262-392) hands that set to nodes_contained_in and
// ways_contained_in (:123-259), which build a Tilewise_Const_Area_Iterator
// out of `input->ways` and ask it where each candidate sits. Nothing about
// that path reads the area database, which is why `way(101); node(area);`
// answers with the nodes inside way 101 in the C++'s own area corpus, where
// the area database files are created empty. geo/tilewise.go is the machinery
// and geomstore.Areas is the bridge.
//
// # The three inputs, and which of them this rewrite has
//
// area_query.cc's filter answers from three sources at once:
//
//  1. the closed ways of the input set — implicit areas, ported here;
//  2. the AREA_BLOCKS rows of the areas of the input set, looked up by the
//     ids that get_ranges (:503-535) collects from `input->areas`;
//  3. the same rows for the single area named by `ref`, when one is given,
//     in which case areas_from_input() (area_query.h:82) turns source 1 off.
//
// Source 2 is served here by datatypes.Area's own Rings, tested with
// geo.PointInRings — this rewrite's stand-in for the AREA_BLOCKS lookup
// (PLAN.md Phase 6), and the reason `make-area` composes with `(area.x)`.
// Source 3 is absent: an area id needs the by-id AREAS index that only a
// prepared area database has, so `ref` is accepted and validated exactly as
// the C++ validates it and then finds nothing — which is also what the C++
// finds with no area database prepared. A `ref` still turns source 1 off, as
// in the C++.
//
// # What the tile machinery decides, and what it costs
//
// A node counts when it is inside or on the border of a closed way of the
// input (accept_border true at area_query.cc:277). A way counts when
// Tilewise_Const_Area_Iterator::rel_position says one of its pieces is not
// outside (:209 and :249) — an end point strictly inside, or a proper
// crossing with the polygon, or a midpoint between two touch points inside. A
// relation counts when one of its member nodes or member ways survives the
// same test with the border counted as outside (:294-329), through
// filter_relations_expensive (collect_members.h:692-730); a member relation
// is not looked at, as in the C++.
//
// The "any member node is inside" approximation Phase 6 wrote for ways, and
// the "relations are never filtered" gap beside it, are both gone with this.
//
// # What is still absent
//
//   - C++ family-specific area tile ranges. Standalone execution sends the
//     source geometry's conservative bounding box to stores that can use it.
//     The constraint path still has no cheap range prefilter; both paths keep
//     the exact area test as the authority.
//   - Areas as filter *output*: both halves of the C++ constraint mark that
//     "//TODO: filter areas", so there is nothing to port.
//   - Attic data, as everywhere in this rewrite.
package areaquery

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("area-query", New)
}

// Statement is the Go port of Area_Query_Statement.
type Statement struct {
	statement.Base
	into, from  string
	submittedID int64
}

// New constructs an area-query statement, following the constructor at
// area_query.cc:430-456: from (default "_"), into (default "_"), ref
// (default empty, and a positive integer when given).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "ref": ""}
	statement.EvalAttributesArray("area-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], from: full["from"]}
	s.Init(lineNumber, gs.Errors, s)

	s.submittedID = atollLike(full["ref"])
	if s.submittedID <= 0 && full["ref"] != "" {
		gs.Errors.AddStaticError(`For the attribute "ref" of the element "area-query"` +
			` the only allowed values are positive integers.`)
	}

	return s
}

func (s *Statement) Name() string       { return "area-query" }
func (s *Statement) ResultName() string { return s.into }

// areasFromInput is Area_Query_Statement::areas_from_input
// (area_query.h:82): a given `ref` turns the implicit-area path off.
func (s *Statement) areasFromInput() bool { return s.submittedID == 0 }

// atollLike mimics C's atoll, which area_query.cc:446 reads `ref` with: skip
// leading whitespace, an optional sign, then a run of digits, and 0 when
// there is no digit at all. strconv.ParseInt would instead reject "12abc",
// which atoll reads as 12. The same helper is in statements/recurse, kept
// local there and here for the reason statements/setprop's own doc gives:
// this codebase prefers a small local reimplementation to cross-package
// plumbing.
func atollLike(s string) int64 {
	i := 0
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\v', '\f', '\r':
			i++
			continue
		}
		break
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var val int64
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		val = val*10 + int64(s[i]-'0')
		i++
	}
	if i == start {
		return 0
	}
	if neg {
		return -val
	}
	return val
}

// Execute is the standalone statement (area_query.cc:982-997): every node of
// the store, filtered by the constraint's expensive half. Only nodes are
// read, which is what the C++'s own execute does too.
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		tester := s.testerFor(rman)
		for n := range txn.Nodes(tester.selection()) {
			if tester.nodeInside(n.Lat, n.Lon, true) {
				into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
			}
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Nodes[datatypes.UnindexedBucket])))
}

// QueryConstraint exposes area-query as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

// DeliversData always falls back to ids_useful. Area_Constraint's own
// delivers_data (area_query.cc:538-560) counts the used_indices of the input
// areas and prefers ranges under twelve of them; there is no index to read a
// range from here.
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.IDsUseful
}

// FilterExpensive is Area_Constraint::filter's expensive half
// (area_query.cc:262-392): nodes with the border counted as inside, ways by
// their own pieces, relations by their members with the border counted as
// outside. Area_Constraint's cheap half is range prefiltering only, so
// BaseConstraint's no-op FilterCheap stands for it.
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	txn := rman.Transaction()
	if txn == nil {
		return
	}
	tester := c.stmt.testerFor(rman)

	keepNode := func(n datatypes.NodeSkeleton) bool { return tester.nodeInside(n.Lat, n.Lon, true) }
	set.Nodes = datatypes.FilterMap(set.Nodes, keepNode)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keepNode)

	var ways []datatypes.WaySkeleton
	for _, list := range set.Ways {
		ways = append(ways, list...)
	}
	for _, list := range set.AtticWays {
		ways = append(ways, list...)
	}
	waysInside := tester.waysInside(ways, txn)
	keepWay := func(w datatypes.WaySkeleton) bool { return waysInside[w.ID] }
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)

	keepRelation := tester.relationFilter(set, txn)
	set.Relations = datatypes.FilterMap(set.Relations, keepRelation)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRelation)
}

// ---------------------------------------------------------------------
// The membership test
// ---------------------------------------------------------------------

// tester holds the two sources of areas this rewrite has: the tiles of the
// input set's closed ways, and the rings of its datatypes.Areas.
type tester struct {
	tiles *geo.TileIndex
	rings []datatypes.Area

	// ways and txn are what selection() reads the hint box out of, kept
	// here rather than turned into a box at once; see selection().
	ways []datatypes.WaySkeleton
	txn  store.Transaction
}

// selection is the store-level hint the areas of this run give: the bounding
// box of every coordinate they are built from. It is the Go stand-in for
// Area_Query_Statement::get_ranges (area_query.cc:503-535), which turns the
// same areas into the tile set a scan is restricted to.
//
// An area is not a rectangle, so this reads more than that tile set does.
// nodeInside is still what decides.
//
// Only Execute builds it, and it is a method and not a field for that
// reason: the constraint path (FilterExpensive) reads the tiles and the
// rings and never asks for a hint, because it filters a set it was given
// and does not scan the store. Building it there would read every
// coordinate of every source way a second time — one NodeByID per node
// reference, which is one tree descent per node against a file-backed
// store — for a value that is then dropped.
func (t *tester) selection() store.Selection {
	var points []geo.Point
	for _, w := range t.ways {
		points = append(points, geomstore.Polyline(w, t.txn)...)
	}
	for _, area := range t.rings {
		for _, ring := range area.Rings {
			points = append(points, ring...)
		}
	}
	south, north, west, east, ok := geo.BoundsOf(points)
	if !ok {
		return store.All()
	}
	return store.WithinBbox(south, west, north, east)
}

// testerFor builds the tester for one run, which is get_ranges
// (area_query.cc:503-535) plus the Tilewise_Const_Area_Iterator each of
// nodes_contained_in and ways_contained_in constructs from the same input.
func (s *Statement) testerFor(rman *resource.Manager) *tester {
	t := &tester{tiles: geo.NewTileIndex()}
	if !s.areasFromInput() {
		// A `ref` selects one area of the area database this rewrite does not
		// have, and turns the implicit-area path off; see the package doc.
		return t
	}

	input := rman.GetSet(s.from)
	if input == nil {
		return t
	}
	t.txn = rman.Transaction()
	for _, list := range input.Ways {
		t.ways = append(t.ways, list...)
	}
	t.tiles = geomstore.Areas(t.ways, t.txn)
	for _, areas := range input.Areas {
		t.rings = append(t.rings, areas...)
	}
	return t
}

// nodeInside is nodes_contained_in's per-node test (area_query.cc:146-150)
// widened by the rings of the input areas.
func (t *tester) nodeInside(lat, lon float64, acceptBorder bool) bool {
	idx, lower := geomstore.PointIndex(lat, lon)
	if t.tiles.PointRelPos(idx, lower, acceptBorder) != geo.Outside {
		return true
	}
	p := geo.Point{Lat: lat, Lon: lon}
	for _, area := range t.rings {
		if geo.PointInRings(p, area.Rings) {
			return true
		}
	}
	return false
}

// waysInside is ways_contained_in (area_query.cc:182-219): each way is cut
// into the same tiles, and the first tile whose pieces are not outside
// settles it. The rings half keeps Phase 6's "any member node is inside"
// approximation, which is all datatypes.Area's ring list can answer.
func (t *tester) waysInside(ways []datatypes.WaySkeleton, txn store.Transaction) map[datatypes.ObjectID]bool {
	inside := map[datatypes.ObjectID]bool{}

	wayTiles := geomstore.Ways(ways, txn)
	found := make([]bool, len(ways))
	for _, idx := range wayTiles.Indexes() {
		for _, ref := range wayTiles.Refs(idx) {
			if found[ref] {
				continue
			}
			if t.tiles.SegmentsRelPos(idx, wayTiles.Segments(idx, ref)) != geo.Outside {
				found[ref] = true
			}
		}
	}
	for i, w := range ways {
		if found[i] {
			inside[w.ID] = true
		}
	}

	if len(t.rings) > 0 {
		for _, w := range ways {
			if inside[w.ID] {
				continue
			}
			for _, ref := range w.NodeRefs {
				if n, ok := txn.NodeByID(ref); ok && t.nodeInside(n.Lat, n.Lon, true) {
					inside[w.ID] = true
					break
				}
			}
		}
	}
	return inside
}

// relationFilter is the relation half of Area_Constraint::filter
// (area_query.cc:294-329): the member nodes and the member ways are tested
// with the border counted as outside, and a relation stays when one of them
// survives. A member relation is not looked at, as in the C++.
func (t *tester) relationFilter(set *datatypes.Set, txn store.Transaction) func(datatypes.RelationSkeleton) bool {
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
						nodeInside[m.Ref] = ok && t.nodeInside(n.Lat, n.Lon, false)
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

	wayInside := t.waysInside(memberWays, txn)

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
