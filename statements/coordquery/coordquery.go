// Package coordquery ports Coord_Query_Statement (coord_query.cc/
// coord_query.h): given a coordinate (or every node of a named set), return
// which of a named set of candidate Areas it falls inside. See PLAN.md Phase
// 6's top-level design decision: there is no persistent, by-id area database
// in this rewrite, so `areas` here is an ordinary named Set of candidate
// Areas — this attribute is INVENTED for this rewrite (same rationale as
// statements/areaquery's own `areas` attribute) and has no direct analogue
// in coord_query.h, which instead reads implicitly from a persistent area-DB
// via tile-indexed Area_Block lookups.
//
// Documented simplification: `lat`/`lon` vs. `from` mode selection has no
// real C++ equivalent error string to match, since the real engine's
// attribute validation is entangled with QL-parser-only machinery this
// rewrite doesn't have. The exact wording of the "neither set" static error
// below is invented for this rewrite. A partially-given coordinate (only one
// of `lat`/`lon` set, the other empty) is deliberately treated the same as
// neither being set (falls through to `from`, or to the static error if
// `from` is also empty) — the sensible, documented choice, not a port of any
// specific C++ behavior.
//
// Ray-casting (the real engine's HIT/TOGGLE_EAST/TOGGLE_WEST/INTERSECT
// bitmask machinery over tile-indexed Area_Block segments) is not ported —
// geo.PointInRings, an even-odd ray cast over the same rings
// statements/makearea/statements/areaquery already use, implements the
// equivalent rule directly.
package coordquery

import (
	"strconv"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("coord-query", New)
}

// Statement is the Go port of Coord_Query_Statement.
type Statement struct {
	statement.Base
	into, areas, from string
	lat, lon          float64
	hasCoord          bool
}

// New constructs a coord-query statement. Attributes: lat/lon (default "",
// each validated as a latitude/longitude in range when non-empty), from
// (default ""), into (default "_"), areas (default "_", invented for this
// rewrite — see package doc comment). Exactly one of {lat and lon both set}
// or {from set} must hold, else a static error (see package doc comment).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"lat": "", "lon": "", "from": "", "into": "_", "areas": "_"}
	statement.EvalAttributesArray("coord-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], areas: full["areas"], from: full["from"]}
	s.Init(lineNumber, gs.Errors, s)

	var lat, lon float64
	if full["lat"] != "" {
		v, err := strconv.ParseFloat(full["lat"], 64)
		if err != nil || v < -90 || v > 90 {
			gs.Errors.AddStaticError(`For the attribute "lat" of the element "coord-query" the value must be a valid latitude.`)
		} else {
			lat = v
		}
	}
	if full["lon"] != "" {
		v, err := strconv.ParseFloat(full["lon"], 64)
		if err != nil || v < -180 || v > 180 {
			gs.Errors.AddStaticError(`For the attribute "lon" of the element "coord-query" the value must be a valid longitude.`)
		} else {
			lon = v
		}
	}

	switch {
	case full["lat"] != "" && full["lon"] != "":
		s.hasCoord = true
		s.lat, s.lon = lat, lon
	case full["from"] != "":
		// from-mode; nothing more to do here.
	default:
		gs.Errors.AddStaticError(`coord-query: exactly one of "lat"/"lon" or "from" must be set.`)
	}

	return s
}

func (s *Statement) Name() string       { return "coord-query" }
func (s *Statement) ResultName() string { return s.into }

// Execute tests every point (the single lat/lon coordinate, or every node's
// coordinate from s.from) against every candidate area in s.areas, and
// publishes the deduplicated set of areas hit by at least one test point.
func (s *Statement) Execute(rman *resource.Manager) {
	testPoints := s.testPoints(rman)
	candidateAreas := flattenAreas(rman.GetSet(s.areas))

	into := datatypes.NewSet()
	seen := make(map[datatypes.ObjectID]bool, len(candidateAreas))
	for _, area := range candidateAreas {
		if seen[area.ID] {
			continue
		}
		for _, p := range testPoints {
			if geo.PointInRings(p, area.Rings) {
				into.Areas[datatypes.UnindexedBucket] = append(into.Areas[datatypes.UnindexedBucket], area)
				seen[area.ID] = true
				break
			}
		}
	}

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Areas[datatypes.UnindexedBucket])))
}

func (s *Statement) testPoints(rman *resource.Manager) []geo.Point {
	if s.hasCoord {
		return []geo.Point{{Lat: s.lat, Lon: s.lon}}
	}
	if s.from == "" {
		return nil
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
