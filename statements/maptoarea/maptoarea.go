// Package maptoarea ports Map_To_Area_Statement (map_to_area.cc/
// map_to_area.h): maps every closed way and every relation of a named set
// into the corresponding Area id (statements/makearea's id-offset
// convention: way.ID+2_400_000_000, relation.ID+3_600_000_000), publishing
// both the synthesized Areas and (for ways only) the source ways themselves.
// See PLAN.md Phase 6's top-level design decision — there is no persistent,
// by-id area database in this rewrite, so `from`/`into` are ordinary named
// Sets.
//
// Documented simplification: the synthesized Area entries deliberately have
// empty Tags and nil Rings — map-to-area is an id-space mapping operation,
// not a polygon-building one (that's statements/makearea's job); building
// real ring geometry here would just duplicate make-area's ring-chaining
// logic for no benefit any test in this phase needs.
package maptoarea

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("map-to-area", New)
}

// Statement is the Go port of Map_To_Area_Statement.
type Statement struct {
	statement.Base
	from, into string
}

// New constructs a map-to-area statement. Attributes: from (default "_"),
// into (default "_") — no validation needed, any string is legal.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_"}
	statement.EvalAttributesArray("map-to-area", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "map-to-area" }
func (s *Statement) ResultName() string { return s.into }

// Execute maps every closed way in s.from to an Area (and keeps the way
// itself), and every relation in s.from to an Area (relations aren't
// filtered by closedness). Non-closed ways contribute nothing.
func (s *Statement) Execute(rman *resource.Manager) {
	base := rman.GetSet(s.from)
	into := datatypes.NewSet()

	var total uint64
	if base != nil {
		for _, ways := range base.Ways {
			for _, w := range ways {
				if !isClosedWay(w) {
					continue
				}
				into.Areas[datatypes.UnindexedBucket] = append(into.Areas[datatypes.UnindexedBucket], datatypes.Area{ID: w.ID + 2_400_000_000})
				into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], w)
				total += 2
			}
		}
		for _, rels := range base.Relations {
			for _, r := range rels {
				into.Areas[datatypes.UnindexedBucket] = append(into.Areas[datatypes.UnindexedBucket], datatypes.Area{ID: r.ID + 3_600_000_000})
				total++
			}
		}
	}

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, total)
}

// isClosedWay reports whether w's first and last node refs are equal — this
// rewrite's simplified closed-way check (no such helper exists elsewhere in
// the codebase).
func isClosedWay(w datatypes.WaySkeleton) bool {
	return len(w.NodeRefs) > 0 && w.NodeRefs[0] == w.NodeRefs[len(w.NodeRefs)-1]
}
