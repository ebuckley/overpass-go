// Package pivot ports Pivot_Statement (pivot.cc/pivot.h): given a named set
// of Areas, resolve each area's id back to the way or relation it was built
// from (statements/makearea's id-offset convention:
// way.ID+2_400_000_000, relation.ID+3_600_000_000) and publish those
// elements.
//
// Since Phase 19 the statement also does the other half of its job, the one
// that needs no area database at all: pivot.cc:317 unions the input set's own
// ways into the result, so a closed way used as an implicit area pivots back
// to itself. That single line is why `way(101); way(pivot); out ids;` answers
// with way 101 in the C++ suite's own implicit-area corpus, where the area
// database files are created empty.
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
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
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
// relation, per the id-offset convention documented above, and then unions
// the input set's own ways in (pivot.cc:315-319).
func (s *Statement) Execute(rman *resource.Manager) {
	base := rman.GetSet(s.from)
	into := datatypes.NewSet()

	collectPivots(base, rman.Transaction(), into)
	if base != nil {
		into.Ways = datatypes.Union(into, base).Ways
		into.AtticWays = datatypes.Union(datatypes.NewSet(), base).AtticWays
	}

	var found uint64
	for _, ways := range into.Ways {
		found += uint64(len(ways))
	}
	for _, rels := range into.Relations {
		found += uint64(len(rels))
	}
	for _, nodes := range into.Nodes {
		found += uint64(len(nodes))
	}

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, found)
}

// collectPivots is the collect_elems trio of pivot.cc:315-319: every area id
// of base, decoded back to the element it names and read out of txn.
//
// The read is one id-restricted scan per element type, so the result is in
// ascending id order and not in the order the ids were collected in. That
// is a change of order and not of answer, and it is an improvement: the old
// order followed the iteration of base.Areas, which is a Go map and is
// therefore a different order on every run. No answer depends on either
// one, because `print` sorts by id.
func collectPivots(base *datatypes.Set, txn store.Transaction, into *datatypes.Set) {
	if base == nil || txn == nil {
		return
	}
	for w := range store.WaysByIDs(txn, wayPivotIDs(base)) {
		into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], w)
	}
	for r := range store.RelationsByIDs(txn, relationPivotIDs(base)) {
		into.Relations[datatypes.UnindexedBucket] = append(into.Relations[datatypes.UnindexedBucket], r)
	}
}

// wayPivotIDs is get_way_pivot_ids (pivot.cc:109-123).
func wayPivotIDs(base *datatypes.Set) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	if base == nil {
		return nil
	}
	for _, areas := range base.Areas {
		for _, area := range areas {
			if area.ID > 2_400_000_000 && area.ID < 3_600_000_000 {
				ids = append(ids, area.ID-2_400_000_000)
			}
		}
	}
	return ids
}

// relationPivotIDs is get_relation_pivot_ids (pivot.cc:126-140). An area id
// of exactly 3_600_000_000, and every id at or below 2_400_000_000, falls
// through both this and wayPivotIDs — see the package doc comment.
func relationPivotIDs(base *datatypes.Set) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	if base == nil {
		return nil
	}
	for _, areas := range base.Areas {
		for _, area := range areas {
			if area.ID > 3_600_000_000 {
				ids = append(ids, area.ID-3_600_000_000)
			}
		}
	}
	return ids
}

// QueryConstraint exposes pivot as a filter usable inside `query`
// (`way(pivot.a)`), which is Pivot_Constraint (pivot.cc:146-288).
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

// DeliversData is Pivot_Constraint::delivers_data (pivot.cc:151).
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.PreferRanges
}

// Collect is Pivot_Constraint::get_data's way/relation overload
// (pivot.cc:199-255). The way half unions the input set's own ways in, which
// is the implicit-area path; the relation half has no such line.
//
// ids is ignored, for the reason statements/item's own Collect documents:
// this interface declares them as spatial-bucket keys, which cannot express
// the element-id restriction the C++ passes here.
func (c *constraint) Collect(rman *resource.Manager, into *datatypes.Set, ids []datatypes.Index, invertIDs bool) bool {
	input := rman.GetSet(c.stmt.from)
	collected := datatypes.NewSet()
	collectPivots(input, rman.Transaction(), collected)

	into.Ways = collected.Ways
	into.Relations = collected.Relations
	if input != nil {
		into.Ways = datatypes.Union(collected, input).Ways
		into.AtticWays = datatypes.Union(datatypes.NewSet(), input).AtticWays
	}
	return true
}

// FilterCheap is Pivot_Constraint::filter (pivot.cc:257-288).
func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	input := rman.GetSet(c.stmt.from)

	if input == nil {
		set.Nodes = map[datatypes.Index][]datatypes.NodeSkeleton{}
		set.Ways = map[datatypes.Index][]datatypes.WaySkeleton{}
		set.Relations = map[datatypes.Index][]datatypes.RelationSkeleton{}
	} else {
		// Node pivots are never produced by this rewrite's make-area (see the
		// package doc comment), so this always empties the node half — which
		// is what filter_elems with an empty id list does in the C++ too.
		set.Nodes = keepIDs(set.Nodes, nil, func(n datatypes.NodeSkeleton) datatypes.ObjectID { return n.ID })

		inputWayIDs := idsOf(input.Ways, func(w datatypes.WaySkeleton) datatypes.ObjectID { return w.ID })
		wayID := func(w datatypes.WaySkeleton) datatypes.ObjectID { return w.ID }
		if pivotWays := wayPivotIDs(input); len(pivotWays) == 0 {
			set.Ways = keepIDs(set.Ways, inputWayIDs, wayID)
		} else {
			fromAreas := keepIDs(set.Ways, pivotWays, wayID)
			set.Ways = keepIDs(set.Ways, inputWayIDs, wayID)
			set.Ways = datatypes.Union(&datatypes.Set{Ways: set.Ways}, &datatypes.Set{Ways: fromAreas}).Ways
		}
		// pivot.cc:274 filters the attic ways and pivot.cc:284 then clears
		// them; both are kept, so that this reads as the C++ does.
		set.AtticWays = keepIDs(set.AtticWays,
			idsOf(input.AtticWays, wayID), wayID)
		set.Relations = keepIDs(set.Relations, relationPivotIDs(input),
			func(r datatypes.RelationSkeleton) datatypes.ObjectID { return r.ID })
	}

	set.AtticNodes = map[datatypes.Index][]datatypes.NodeSkeleton{}
	set.AtticWays = map[datatypes.Index][]datatypes.WaySkeleton{}
	set.AtticRelations = map[datatypes.Index][]datatypes.RelationSkeleton{}
	set.Areas = map[datatypes.Index][]datatypes.Area{}
	set.Deriveds = map[datatypes.Index][]datatypes.Derived{}
}

// keepIDs is filter_elems (pivot.cc:73-89) and item_filter_map at once: keep
// only the elements of m whose id is in ids.
func keepIDs[T any](m map[datatypes.Index][]T, ids []datatypes.ObjectID, idOf func(T) datatypes.ObjectID) map[datatypes.Index][]T {
	want := make(map[datatypes.ObjectID]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	return datatypes.FilterMap(m, func(e T) bool { return want[idOf(e)] })
}

// idsOf collects every id appearing anywhere in m.
func idsOf[T any](m map[datatypes.Index][]T, idOf func(T) datatypes.ObjectID) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for _, elems := range m {
		for _, e := range elems {
			ids = append(ids, idOf(e))
		}
	}
	return ids
}
