// Package areaquery ports Area_Query_Statement (area_query.cc/
// area_query.h): a geo filter usable standalone or as a Query_Constraint —
// the same shape as statements/bboxquery, but tested against Area rings
// (geo.PointInRings) rather than a rectangle. See PLAN.md Phase 6's
// top-level design decision: there is no persistent, by-id area database in
// this rewrite, so `areas` here is an ordinary named Set of candidate
// Areas — this attribute (and its whole "test membership against a named
// set of candidate areas" framing) is INVENTED for this rewrite and has no
// direct analogue in area_query.h, which instead reads implicitly from a
// persistent area-DB (optionally narrowed by the real, NOT ported here,
// `ref` attribute — an explicit single area id lookup that would need a
// by-id area index this rewrite doesn't have; deferred).
//
// Documented simplifications (deliberate, not accidental, matching the
// precedent already established by statements/bboxquery):
//
//   - Standalone Execute only touches nodes, mirroring bbox-query's own
//     standalone-vs-inside-query split; way/relation geo-filtering is
//     exposed solely through QueryConstraint.
//   - Way membership (FilterExpensive) is approximated as "any member node
//     is inside any candidate area" rather than true polygon/segment
//     intersection (area_query.cc's Area_Block-based
//     intersects_inner/check_area_block machinery, none of which is ported
//     — geo.PointInRings, an even-odd ray cast, is the only geometry
//     primitive used here). Relations aren't geometry-filtered at all.
//   - Multiple candidate areas act as alternatives (a node/way is kept if
//     it's inside ANY one of them), matching the real engine's framing of
//     several named/id-referenced areas as OR'd alternatives, not an
//     intersection requirement.
package areaquery

import (
	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("area-query", New)
}

// Statement is the Go port of Area_Query_Statement.
type Statement struct {
	statement.Base
	into, areas string
}

// New constructs an area-query statement. Attributes: into (default "_"),
// areas (default "_", invented for this rewrite — see package doc comment).
// No validation needed, any string is legal.
//
// There is deliberately no "from" attribute: the real C++ "input" attribute
// plays the same role this package's "areas" attribute already does (naming
// which set of areas to test membership against — see area_query.h's
// areas_from_input()/get_input()), so adding a second, separate "from" would
// have been a redundant, unused duplicate rather than a real port of a
// distinct C++ concept.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "areas": "_"}
	statement.EvalAttributesArray("area-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], areas: full["areas"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "area-query" }
func (s *Statement) ResultName() string { return s.into }

// Execute full-scans every node in the current Transaction and keeps only
// those inside at least one candidate area (see package doc comment for the
// standalone-nodes-only scope).
func (s *Statement) Execute(rman *resource.Manager) {
	candidateAreas := flattenAreas(rman.GetSet(s.areas))
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		for _, n := range txn.AllNodes() {
			if nodeInsideAny(n, candidateAreas) {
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

// DeliversData always falls back to ids_useful — there's no cheap
// range-based shortcut available without a real spatial index, matching
// bbox-query's non-tiny-bbox fallback.
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.IDsUseful
}

func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	areas := flattenAreas(rman.GetSet(c.stmt.areas))
	keep := func(n datatypes.NodeSkeleton) bool { return nodeInsideAny(n, areas) }
	set.Nodes = datatypes.FilterMap(set.Nodes, keep)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keep)
}

// FilterExpensive keeps only ways with at least one member node inside any
// candidate area (see package doc for how this differs from the real
// engine's exact segment/polygon intersection).
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	txn := rman.Transaction()
	if txn == nil {
		return
	}
	areas := flattenAreas(rman.GetSet(c.stmt.areas))
	keepWay := func(w datatypes.WaySkeleton) bool {
		for _, ref := range w.NodeRefs {
			if n, ok := txn.NodeByID(ref); ok && nodeInsideAny(n, areas) {
				return true
			}
		}
		return false
	}
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)
}

// flattenAreas collects every Area across every index of set (nil-safe).
func flattenAreas(set *datatypes.Set) []datatypes.Area {
	if set == nil {
		return nil
	}
	var result []datatypes.Area
	for _, areas := range set.Areas {
		result = append(result, areas...)
	}
	return result
}

// nodeInsideAny reports whether n falls inside at least one of areas (OR
// semantics across candidate areas — see package doc comment).
func nodeInsideAny(n datatypes.NodeSkeleton, areas []datatypes.Area) bool {
	p := geo.Point{Lat: n.Lat, Lon: n.Lon}
	for _, a := range areas {
		if geo.PointInRings(p, a.Rings) {
			return true
		}
	}
	return false
}
