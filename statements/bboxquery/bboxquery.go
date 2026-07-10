// Package bboxquery ports Bbox_Query_Statement (bbox_query.cc/.h): a
// rectangular bbox filter over nodes. See PLAN.md phase 2 for scope: the
// exact segment/bbox intersection used by the real engine to decide whether
// a way/relation crosses the box (core/geometry.cc's Bbox_Double::intersects)
// isn't ported — the expensive way filter here approximates "any member
// node falls inside the bbox" instead of true segment/rectangle
// intersection, and relations aren't filtered by geometry at all yet. Both
// are documented simplifications to reconcile once real segment math and
// relation-member resolution exist.
package bboxquery

import (
	"fmt"
	"strconv"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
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
// matching the C++ constructor.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "s": "", "n": "", "w": "", "e": ""}
	statement.EvalAttributesArray("bbox-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	south, southOK := parseRange("s", full["s"], -90, 90, gs)
	north, northOK := parseRange("n", full["n"], -90, 90, gs)
	west, westOK := parseRange("w", full["w"], -180, 180, gs)
	east, eastOK := parseRange("e", full["e"], -180, 180, gs)

	if northOK && southOK && north < south {
		gs.Errors.AddStaticError("bbox-query: n must be >= s.")
	}

	s.south, s.north, s.west, s.east = south, north, west, east
	s.valid = southOK && northOK && westOK && eastOK && north >= south
	return s
}

func parseRange(attrName, value string, min, max float64, gs *statement.GlobalSettings) (float64, bool) {
	if value == "" {
		gs.Errors.AddStaticError(fmt.Sprintf("bbox-query: attribute %q must be set.", attrName))
		return 0, false
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil || v < min || v > max {
		gs.Errors.AddStaticError(fmt.Sprintf("bbox-query: attribute %q must be a number in [%v,%v].", attrName, min, max))
		return 0, false
	}
	return v, true
}

func (s *Statement) Name() string       { return "bbox-query" }
func (s *Statement) ResultName() string { return s.into }

func (s *Statement) matches(lat, lon float64) bool {
	return geo.BboxMatches(lat, lon, s.south, s.north, s.west, s.east)
}

// Execute fetches every node from the current Transaction and keeps only
// those inside the bbox. Only nodes are touched here — way/relation
// filtering is exposed solely through QueryConstraint, matching the C++
// engine's own standalone-vs-inside-query split (§2's bbox-query row).
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		for _, n := range txn.AllNodes() {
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

// FilterExpensive keeps only ways with at least one member node inside the
// bbox (see package doc for how this differs from the real engine's exact
// segment/rectangle intersection).
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	txn := rman.Transaction()
	if txn == nil {
		return
	}
	keepWay := func(w datatypes.WaySkeleton) bool {
		for _, ref := range w.NodeRefs {
			if n, ok := txn.NodeByID(ref); ok && c.stmt.matches(n.Lat, n.Lon) {
				return true
			}
		}
		return false
	}
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)
}
