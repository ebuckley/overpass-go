// Package idquery ports Id_Query_Statement (id_query.cc/.h): a direct
// id-list lookup, e.g. `node(id:1,2,3)`.
//
// type="area" is accepted and yields no results. The C++ answers it out of
// the AREAS index of the area database, through a transaction of its own
// (id_query.cc's rman.get_area_transaction()), and this rewrite has no such
// index: an area here is a closed way of the element store, which has no area
// id (PLAN.md Phase 19). With no area database prepared the C++ finds nothing
// either, which is the configuration its own implicit-area corpus runs in.
package idquery

import (
	"slices"
	"strconv"
	"strings"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("id-query", New)
}

// Statement is the Go port of Id_Query_Statement.
type Statement struct {
	statement.Base
	into string
	typ  string
	refs []datatypes.ObjectID
}

// New constructs an id-query statement. Bad attributes are recorded as
// static errors and construction always finishes normally (§1.1) — no
// panic on bad input.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "type": "", "ref": "", "lower": "", "upper": ""}
	for k := range attributes {
		if strings.HasPrefix(k, "ref_") {
			full[k] = ""
		}
	}
	statement.EvalAttributesArray("id-query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], typ: full["type"]}
	s.Init(lineNumber, gs.Errors, s)

	switch s.typ {
	case "node", "way", "relation", "area":
	case "":
		// No type of its own, which id_query.cc:64-65 spells `type = 0`.
		// The criterion maker produces this for the four combined element
		// types (nwr/nw/wr/nr): there the enclosing query says what to
		// fetch, and the id-query only contributes its ids. Execute
		// produces nothing for it, as the C++'s own execute() does.
	default:
		gs.Errors.AddStaticError(`For the attribute "type" of the element "id-query"` +
			` the only allowed values are "node", "way", "relation", or "area".`)
	}

	ref, _ := strconv.ParseInt(full["ref"], 10, 64)
	lower, _ := strconv.ParseInt(full["lower"], 10, 64)
	upper, _ := strconv.ParseInt(full["upper"], 10, 64)

	if ref > 0 {
		// A single ref collapses to the equivalent already-exclusive
		// [ref,ref+1) range.
		lower, upper = ref, ref+1
	} else if lower > 0 && upper > 0 {
		// User-facing lower/upper is inclusive; make it exclusive like the
		// ref-derived range above.
		upper++
	}

	var refs []datatypes.ObjectID
	if ref > 0 {
		refs = append(refs, datatypes.ObjectID(ref))
	}
	for k, v := range full {
		if !strings.HasPrefix(k, "ref_") || v == "" {
			continue
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			refs = append(refs, datatypes.ObjectID(n))
		}
	}
	if lower > 0 && upper > lower {
		for i := lower; i < upper; i++ {
			refs = append(refs, datatypes.ObjectID(i))
		}
	}
	if len(refs) == 0 {
		gs.Errors.AddStaticError("id-query: at least one positive integer id must be given via ref, ref_N, or lower/upper.")
	}
	s.refs = dedupSorted(refs)

	return s
}

func dedupSorted(ids []datatypes.ObjectID) []datatypes.ObjectID {
	slices.Sort(ids)
	result := ids[:0:0]
	for i, id := range ids {
		if i == 0 || id != result[len(result)-1] {
			result = append(result, id)
		}
	}
	return result
}

func (s *Statement) Name() string       { return "id-query" }
func (s *Statement) ResultName() string { return s.into }

// Execute fetches every id in s.refs of s.typ from the current Transaction
// and publishes the matches as into.
//
// The read is one id-restricted scan, not one lookup per id, which is what
// the C++ does too: its Id_Query reads a discrete range of the `.bin` file in
// one pass. The order does not move either way — New already sorted and
// deduplicated s.refs, and a scan is ascending.
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		switch s.typ {
		case "node":
			for n := range store.NodesByIDs(txn, s.refs) {
				into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
			}
		case "way":
			for w := range store.WaysByIDs(txn, s.refs) {
				into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], w)
			}
		case "relation":
			for r := range store.RelationsByIDs(txn, s.refs) {
				into.Relations[datatypes.UnindexedBucket] = append(into.Relations[datatypes.UnindexedBucket], r)
			}
		case "area":
			// No area-DB backend yet; see package doc.
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(s.refs)))
}

// QueryConstraint exposes id-query as a filter usable inside `query`
// (§1.4). Per the C++ engine, delivers_data always prefers ranges, and
// get_*_ids returns the same ref list regardless of which element type is
// asked for — id-query's refs aren't type-tagged.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{refs: s.refs}
}

type constraint struct {
	statement.BaseConstraint
	refs []datatypes.ObjectID
}

func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.PreferRanges
}

func (c *constraint) GetNodeIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return c.refs, true
}

func (c *constraint) GetWayIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return c.refs, true
}

func (c *constraint) GetRelationIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return c.refs, true
}

func (c *constraint) GetAreaIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return c.refs, true
}

func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	allowed := make(map[datatypes.ObjectID]bool, len(c.refs))
	for _, id := range c.refs {
		allowed[id] = true
	}
	set.Nodes = datatypes.FilterMap(set.Nodes, func(n datatypes.NodeSkeleton) bool { return allowed[n.ID] })
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, func(n datatypes.NodeSkeleton) bool { return allowed[n.ID] })
	set.Ways = datatypes.FilterMap(set.Ways, func(w datatypes.WaySkeleton) bool { return allowed[w.ID] })
	set.AtticWays = datatypes.FilterMap(set.AtticWays, func(w datatypes.WaySkeleton) bool { return allowed[w.ID] })
	set.Relations = datatypes.FilterMap(set.Relations, func(r datatypes.RelationSkeleton) bool { return allowed[r.ID] })
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, func(r datatypes.RelationSkeleton) bool { return allowed[r.ID] })
	set.Areas = datatypes.FilterMap(set.Areas, func(a datatypes.Area) bool { return allowed[a.ID] })
}
