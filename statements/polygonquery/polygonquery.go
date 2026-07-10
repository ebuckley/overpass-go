// Package polygonquery ports Polygon_Query_Statement (polygon_query.cc/.h):
// a point-in-polygon filter against an arbitrary lat/lon polygon. See
// PLAN.md phase 2 for scope: the real engine indexes the polygon as
// tile-keyed Aligned_Segment/Area_Block chains (check_area_block) purely
// for performance at production data scale. This port replaces that with a
// direct ray-casting test over the raw edge list (geo.PointInPolygon) —
// mathematically the same crossing-count algorithm, just without the
// tile-index acceleration structure. Way/relation border-crossing detection
// is likewise approximated (see FilterExpensive) rather than porting
// intersects_inner/has_inner_points verbatim.
package polygonquery

import (
	"fmt"
	"strconv"
	"strings"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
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
}

// New constructs a polygon-query statement. Every validation below is
// independent and cumulative (a malformed pair doesn't stop later pairs
// from also being checked), matching the C++ constructor.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "bounds": ""}
	statement.EvalAttributesArray("polygon-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	tokens := strings.Fields(full["bounds"])
	if len(tokens)%2 != 0 {
		gs.Errors.AddStaticError("polygon-query: bounds must contain an even number of float values (lat lon pairs).")
	}
	var edges []geo.Point
	for i := 0; i+1 < len(tokens); i += 2 {
		lat, latErr := strconv.ParseFloat(tokens[i], 64)
		lon, lonErr := strconv.ParseFloat(tokens[i+1], 64)
		if latErr != nil || lat < -90 || lat > 90 {
			gs.Errors.AddStaticError(fmt.Sprintf("polygon-query: latitude %q out of range [-90,90].", tokens[i]))
		}
		if lonErr != nil || lon < -180 || lon > 180 {
			gs.Errors.AddStaticError(fmt.Sprintf("polygon-query: longitude %q out of range [-180,180].", tokens[i+1]))
		}
		edges = append(edges, geo.Point{Lat: lat, Lon: lon})
	}
	if len(edges) < 3 {
		gs.Errors.AddStaticError("polygon-query: bounds must contain at least 3 lat/lon pairs.")
	}

	s.edges = edges
	s.coversLargeArea = geo.CoversLargeArea(edges)
	return s
}

func (s *Statement) Name() string       { return "polygon-query" }
func (s *Statement) ResultName() string { return s.into }

func (s *Statement) contains(p geo.Point) bool {
	return geo.PointInPolygon(p, s.edges)
}

// Execute fetches every node from the current Transaction and keeps only
// those inside the polygon. As with bbox-query, only nodes are touched
// here; way/relation filtering is exposed solely through QueryConstraint's
// expensive filter, which the C++ engine likewise doesn't invoke from
// execute() itself for this statement.
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		for _, n := range txn.AllNodes() {
			if s.contains(geo.Point{Lat: n.Lat, Lon: n.Lon}) {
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

func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	keep := func(n datatypes.NodeSkeleton) bool { return c.stmt.contains(geo.Point{Lat: n.Lat, Lon: n.Lon}) }
	set.Nodes = datatypes.FilterMap(set.Nodes, keep)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keep)
}

// FilterExpensive keeps only ways with at least one member node inside the
// polygon (see package doc for how this differs from the real engine's
// exact border-crossing test).
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	txn := rman.Transaction()
	if txn == nil {
		return
	}
	keepWay := func(w datatypes.WaySkeleton) bool {
		for _, ref := range w.NodeRefs {
			if n, ok := txn.NodeByID(ref); ok && c.stmt.contains(geo.Point{Lat: n.Lat, Lon: n.Lon}) {
				return true
			}
		}
		return false
	}
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)
}
