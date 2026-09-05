// Package coordquery ports Coord_Query_Statement (coord_query.cc/
// coord_query.h): given a coordinate, or every node of a named set, return
// the areas that contain it.
//
// Since Phase 19 the answer comes the way the C++'s own area corpus gets it:
// from the closed ways of the element database, cut into tiles at query time
// (geo/tilewise.go, through geomstore.Areas). coord_query.cc:339-354 is that
// path — collect_items_discrete with a Closedness_Predicate, then
// Tilewise_Area_Iterator::move_covering_ways, which counts a point exactly on
// the border as covered. The result is ways, not areas, which is why
// `is_in(51.2501,7.1501); out geom;` prints `<way id="101">`.
//
// # The two things this does not do
//
// The C++ also reads the AREA_BLOCKS index of its area database
// (coord_query.cc:256-302) and turns the ids it hits into Area_Skeletons out
// of the AREAS index (:328-336). This rewrite has no area database (PLAN.md
// Phase 19), so that half is absent — and with the area files unprepared it
// is absent in the C++ too, which is the configuration its own corpus runs
// in.
//
// In its place stands `areas`, an attribute INVENTED for this rewrite and
// with no analogue in coord_query.h: a named set of datatypes.Area, tested
// with geo.PointInRings, so that an area `make-area` built stays reachable.
// It defaults to empty, which means "no such set" — QL's `is_in` never sets
// it, so the implicit path above is the only one a QL query takes.
//
// The C++ restricts the closed ways it reads to the index parents of the
// points being asked about (calc_parents at coord_query.cc:339). There is no
// tile index in this rewrite's store (PLAN.md Phase 1), so every closed way
// is read and the tile machinery discards the ones whose tiles do not hold a
// point. Same answer, more work.
package coordquery

import (
	"slices"
	"sort"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("coord-query", New)
}

// Statement is the Go port of Coord_Query_Statement.
type Statement struct {
	statement.Base
	into, areas, from string
	lat, lon          float64
}

// New constructs a coord-query statement, following the constructor at
// coord_query.cc:42-83 exactly: from (default "_"), into (default "_"),
// lat/lon (default empty), plus this rewrite's own `areas` (default empty,
// see the package doc comment).
//
// lat and lon are read with atof, so a value that is not a number is 0.0, and
// they are validated only when at least one of the two was given. The C++
// keeps a lat of 100.0 to mean "no coordinate was given"; so does this.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "lat": "", "lon": "", "areas": ""}
	statement.EvalAttributesArray("coord-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], areas: full["areas"], from: full["from"], lat: 100.0, lon: 200.0}
	s.Init(lineNumber, gs.Errors, s)

	if full["lat"] != "" || full["lon"] != "" {
		s.lat, _ = statement.Atof(full["lat"])
		if s.lat < -90.0 || s.lat > 90.0 || full["lat"] == "" {
			gs.Errors.AddStaticError(`For the attribute "lat" of the element "coord-query"` +
				` the only allowed values are floats between -90.0 and 90.0.`)
		}

		s.lon, _ = statement.Atof(full["lon"])
		if s.lon < -180.0 || s.lon > 180.0 || full["lon"] == "" {
			gs.Errors.AddStaticError(`For the attribute "lon" of the element "coord-query"` +
				` the only allowed values are floats between -180.0 and 180.0.`)
		}
	}

	return s
}

func (s *Statement) Name() string       { return "coord-query" }
func (s *Statement) ResultName() string { return s.into }

// Execute publishes every closed way of the store that covers at least one of
// the test points, plus every Area of the `areas` set that contains one.
func (s *Statement) Execute(rman *resource.Manager) {
	points := s.testPoints(rman)
	into := datatypes.NewSet()

	txn := rman.Transaction()
	if txn != nil && len(points) > 0 {
		candidates := slices.Collect(txn.Ways(store.All()))
		tiles := geomstore.Areas(candidates, txn)

		covering := map[int]bool{}
		for pointIndex, p := range points {
			rman.HealthCheckEvery(uint64(pointIndex))
			idx, lower := geomstore.PointIndex(p.Lat, p.Lon)
			for refIndex, ref := range tiles.CoveringRefs(idx, lower) {
				rman.HealthCheckEvery(uint64(refIndex))
				covering[ref] = true
			}
		}

		refs := make([]int, 0, len(covering))
		for ref := range covering {
			refs = append(refs, ref)
		}
		sort.Ints(refs)
		for i, ref := range refs {
			rman.HealthCheckEvery(uint64(i))
			into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], candidates[ref])
		}
	}

	// The invented named-set half; see the package doc comment.
	seen := map[datatypes.ObjectID]bool{}
	for areaIndex, area := range flattenAreas(rman.GetSet(s.areas)) {
		rman.HealthCheckEvery(uint64(areaIndex))
		if seen[area.ID] {
			continue
		}
		for pointIndex, p := range points {
			rman.HealthCheckEvery(uint64(pointIndex))
			if geo.PointInRings(p, area.Rings) {
				into.Areas[datatypes.UnindexedBucket] = append(into.Areas[datatypes.UnindexedBucket], area)
				seen[area.ID] = true
				break
			}
		}
	}

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Ways[datatypes.UnindexedBucket])+len(into.Areas[datatypes.UnindexedBucket])))
}

// testPoints is coord_query.cc:216-248: the one given coordinate, or every
// node of the input set. A lat still equal to 100.0 is the C++'s own "no
// coordinate was given" marker.
func (s *Statement) testPoints(rman *resource.Manager) []geo.Point {
	if s.lat != 100.0 {
		return []geo.Point{{Lat: s.lat, Lon: s.lon}}
	}
	fromSet := rman.GetSet(s.from)
	if fromSet == nil {
		return nil
	}
	var points []geo.Point
	for _, nodes := range fromSet.Nodes {
		for _, n := range nodes {
			points = append(points, geo.Point{Lat: n.Lat, Lon: n.Lon})
		}
	}
	return points
}

// flattenAreas collects every Area across every index of set (nil-safe).
// Reimplemented locally rather than shared with statements/areaquery's
// identical helper, matching this codebase's established practice of small
// local reimplementations over cross-package plumbing (see e.g.
// statements/setprop's firstElementTags).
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
