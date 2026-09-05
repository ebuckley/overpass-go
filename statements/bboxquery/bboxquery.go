// Package bboxquery ports Bbox_Query_Statement (bbox_query.cc/.h): a
// rectangular bbox filter over nodes, ways and relations. The way and
// relation halves are Bbox_Filter's (data/bbox_filter.cc:106-198): a way
// meets the box when one of its segments crosses it — not merely when a
// member node lies inside — and a relation meets it when a member node lies
// inside or a member way meets it. Both were the "any member node is inside"
// approximation until the query corpus caught them; its case 28 wants the
// diagonal ways that cross a box between two nodes, and its cases 30 and 31
// want relations filtered at all.
//
// Bolt can use C++-compatible node quadtile postings for the bbox candidate
// hint. The way and relation parent-index half of Bbox_Filter (get_ranges_31,
// filter_ways_by_ranges) is still absent. It is a prefilter, not a rule.
package bboxquery

import (
	"fmt"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("bbox-query", New)
}

// Statement is the Go port of Bbox_Query_Statement.
type Statement struct {
	statement.Base
	into                     string
	south, north, west, east float64
	valid                    bool
}

// New constructs a bbox-query statement. Every one of s/n/w/e's validity
// checks is independent (none is short-circuited by another failing),
// matching the C++ constructor (bbox_query.cc:156-194).
//
// The reading rule is atof's, not this rewrite's: a value that is not a number
// at all reads as 0.0 and raises nothing, so `s="abc"` is the equator. Only an
// empty value or a number outside the range is an error. Each attribute has
// one message for both faults, which is why "must be set" is not said
// anywhere.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "s": "", "n": "", "w": "", "e": ""}
	statement.EvalAttributesArray("bbox-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	south, southOK := parseRange("s", full["s"], -90, 90, gs)
	north, northOK := parseRange("n", full["n"], -90, 90, gs)
	west, westOK := parseRange("w", full["w"], -180, 180, gs)
	east, eastOK := parseRange("e", full["e"], -180, 180, gs)

	// The C++ compares the two read values whatever the range checks said.
	if north < south {
		gs.Errors.AddStaticError(`The value of attribute "n" of the element "bbox-query"` +
			` must always be greater or equal than the value of attribute "s".`)
	}

	s.south, s.north, s.west, s.east = south, north, west, east
	s.valid = southOK && northOK && westOK && eastOK && north >= south
	return s
}

// parseRange ports one of the four range checks. min and max appear in the
// message with one decimal place, which is how the C++ writes them.
func parseRange(attrName, value string, min, max float64, gs *statement.GlobalSettings) (float64, bool) {
	// atof: a string that is not a number is 0.0, and a numeric prefix is
	// enough ("10abc" is 10).
	v, _ := statement.Atof(value)
	if v < min || v > max || value == "" {
		gs.Errors.AddStaticError(fmt.Sprintf(
			`For the attribute %q of the element "bbox-query" the only allowed values are floats between %.1f and %.1f.`,
			attrName, min, max))
		return v, false
	}
	return v, true
}

func (s *Statement) Name() string       { return "bbox-query" }
func (s *Statement) ResultName() string { return s.into }

func (s *Statement) matches(lat, lon float64) bool {
	return geo.BboxMatches(lat, lon, s.south, s.north, s.west, s.east)
}

// selection is the store-level hint this statement's own box gives. It is
// the Go stand-in for get_ranges_32 (bbox_query.cc:211-217), which turns the
// same four numbers into the tile intervals Block_Backend range-scans. Bolt
// honors the conservative bbox hint with node quadtile postings, while
// store.MemTransaction ignores it. Under the "may return more, never less"
// rule of package store it cannot move an answer either way. matches below
// is still what decides.
func (s *Statement) selection() store.Selection {
	if !s.valid {
		return store.All()
	}
	return store.WithinBbox(s.south, s.west, s.north, s.east)
}

// Execute fetches every node from the current Transaction and keeps only
// those inside the bbox. Only nodes are touched here — way/relation
// filtering is exposed solely through QueryConstraint, matching the C++
// engine's own standalone-vs-inside-query split (§2's bbox-query row).
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		for n := range txn.Nodes(s.selection()) {
			if s.matches(n.Lat, n.Lon) {
				into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
			}
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Nodes[datatypes.UnindexedBucket])))
}

// QueryConstraint exposes bbox-query as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	if !c.stmt.valid {
		return statement.IDsRequired
	}
	area := (c.stmt.north - c.stmt.south) * absf(c.stmt.east-c.stmt.west)
	if area < 1.0 {
		return statement.PreferRanges
	}
	return statement.IDsUseful
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	keep := func(n datatypes.NodeSkeleton) bool { return c.stmt.matches(n.Lat, n.Lon) }
	set.Nodes = datatypes.FilterMap(set.Nodes, keep)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keep)
}

// wayMatches ports Bbox_Filter::matches (bbox_filter.cc:106-125): a way with
// one node counts when that node is inside, and a way with more counts when
// one of its segments crosses the box. A member the store does not hold is
// skipped, which joins its two neighbours into one segment; the C++ cannot
// reach that case, because its way geometry store always resolves every
// member.
func (s *Statement) wayMatches(w datatypes.WaySkeleton, txn store.Transaction) bool {
	points := make([]geo.Point, 0, len(w.NodeRefs))
	for _, ref := range w.NodeRefs {
		if n, ok := txn.NodeByID(ref); ok {
			points = append(points, geo.Point{Lat: n.Lat, Lon: n.Lon})
		}
	}
	if len(points) == 0 {
		return false
	}
	if len(points) == 1 {
		return s.matches(points[0].Lat, points[0].Lon)
	}
	for i := 0; i+1 < len(points); i++ {
		if geo.BboxIntersectsSegment(points[i], points[i+1], s.south, s.north, s.west, s.east) {
			return true
		}
	}
	return false
}

// relationMatches ports filter_relations_expensive (bbox_filter.cc:150-198):
// a member node inside the box, or a member way that meets it. A member
// relation is not looked at, as in the C++.
func (s *Statement) relationMatches(r datatypes.RelationSkeleton, txn store.Transaction) bool {
	for _, m := range r.Members {
		switch m.Type {
		case "node":
			if n, ok := txn.NodeByID(m.Ref); ok && s.matches(n.Lat, n.Lon) {
				return true
			}
		case "way":
			if w, ok := txn.WayByID(m.Ref); ok && s.wayMatches(w, txn) {
				return true
			}
		}
	}
	return false
}

// FilterExpensive is Bbox_Filter::filter's expensive half
// (bbox_filter.cc:201-227): the ways by their geometry, then the relations by
// their members. The nodes are already gone, filtered by FilterCheap.
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	txn := rman.Transaction()
	if txn == nil {
		return
	}
	keepWay := func(w datatypes.WaySkeleton) bool { return c.stmt.wayMatches(w, txn) }
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)

	keepRel := func(r datatypes.RelationSkeleton) bool { return c.stmt.relationMatches(r, txn) }
	set.Relations = datatypes.FilterMap(set.Relations, keepRel)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRel)
}
