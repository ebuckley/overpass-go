// Package pivot ports Pivot_Statement (pivot.cc/pivot.h): given a named set
// of Areas, resolve each area's id back to the way or relation it was built
// from (statements/makearea's id-offset convention:
// way.ID+2_400_000_000, relation.ID+3_600_000_000) and publish those
// elements. See PLAN.md Phase 6's top-level design decision — there is no
// persistent, by-id area database in this rewrite, so `from` here is an
// ordinary named Set of candidate Areas rather than the real engine's
// implicit area-DB lookup.
//
// Documented simplification: the real engine also supports a third,
// node-pivot id convention (area ids <= 2_400_000_000, produced when
// make-area's pivot element is a node) which this rewrite does NOT decode —
// consistent with statements/makearea never producing an id in that range in
// the first place (a node pivot there falls back to
// rman.DispenseDerivedID()). Any Area with ID <= 2_400_000_000 is silently
// skipped here, as is (matching a genuine gap in the real engine's own
// get_way_pivot_ids/get_relation_pivot_ids, whose range checks are
// respectively "> 2_400_000_000 && < 3_600_000_000" and "> 3_600_000_000")
// an Area with ID exactly equal to 3_600_000_000.
package pivot

import (
	"overpass-go/datatypes"
	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("pivot", New)
}

// Statement is the Go port of Pivot_Statement.
type Statement struct {
	statement.Base
	from, into string
}

// New constructs a pivot statement. Attributes: from (default "_"), into
// (default "_") — no validation needed, any string is legal.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_"}
	statement.EvalAttributesArray("pivot", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "pivot" }
func (s *Statement) ResultName() string { return s.into }

// Execute resolves every Area in s.from (any index) back to its way or
// relation, per the id-offset convention documented above.
func (s *Statement) Execute(rman *resource.Manager) {
	base := rman.GetSet(s.from)
	into := datatypes.NewSet()
	txn := rman.Transaction()

	var found uint64
	if base != nil && txn != nil {
		for _, areas := range base.Areas {
			for _, area := range areas {
				switch {
				case area.ID > 2_400_000_000 && area.ID < 3_600_000_000:
					if w, ok := txn.WayByID(area.ID - 2_400_000_000); ok {
						into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], w)
						found++
					}
				case area.ID > 3_600_000_000:
					if r, ok := txn.RelationByID(area.ID - 3_600_000_000); ok {
						into.Relations[datatypes.UnindexedBucket] = append(into.Relations[datatypes.UnindexedBucket], r)
						found++
					}
				default:
					// area.ID <= 2_400_000_000 (node-pivot range, not
					// decoded) or area.ID == 3_600_000_000 exactly (a gap
					// shared with the real engine); see package doc comment.
				}
			}
		}
	}

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, found)
}
