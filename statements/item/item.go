// Package item ports Item_Statement (item.h/item.cc): copies one named set
// to another. It's a small, self-contained prerequisite for Phase 10c's QL
// parser — a bare ".setname;" QL reference and a "type.from[...]" query's
// implicit ".from" chaining both resolve to an item statement (see
// map_ql_parser.cc's create_item_statement/parse_query).
package item

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("item", New)
}

// Statement is the Go port of Item_Statement.
type Statement struct {
	statement.Base
	input string // the "from" set to copy
	into  string // the result set name (Output_Statement's "output")
}

// New constructs an item statement. Bad attributes are recorded as static
// errors and construction always finishes normally (§1.1) — no panic on bad
// input.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "set": "_"}
	statement.EvalAttributesArray("item", full, attributes, gs.Errors)

	// Output_Statement's own constructor defaults "output" to "_"; matched
	// here so the error branch below (which never assigns into) leaves the
	// same "_" default the C++ would.
	s := &Statement{into: "_"}
	s.Init(lineNumber, gs.Errors, s)

	if full["set"] == "_" {
		s.input = full["from"]
		s.into = full["into"]
	} else if full["from"] == "_" && full["into"] == "_" {
		// "set" is shorthand for "from == into == set" -- only valid if
		// from/into weren't separately specified.
		s.input = full["set"]
		s.into = full["set"]
	} else {
		gs.Errors.AddStaticError("The attribute \"set\" of the element \"item\" can only be set " +
			"if the attributes \"from\" and \"into\" are both empty.")
	}

	return s
}

func (s *Statement) Name() string       { return "item" }
func (s *Statement) ResultName() string { return s.into }

// Execute copies s.input's set into s.into, publishing an empty Set if
// s.input doesn't exist. A no-op if input == into (already named right; the
// C++'s own execute() skips the swap-into-self entirely) -- matches
// transfer_output's own skip-if-same-name behavior via Output_Statement's
// callers, all of which guard the same way item.cc's execute() does.
func (s *Statement) Execute(rman *resource.Manager) {
	if s.input == s.into {
		return
	}
	into := datatypes.NewSet()
	if input := rman.GetSet(s.input); input != nil {
		// Union with an empty set is this codebase's established idiom for
		// "deep copy a Set" (see resource.Manager.CopyInward/CopyOutward) --
		// matches C++'s "into = *input_set;" value-copy semantics rather
		// than aliasing input's underlying maps.
		into = datatypes.Union(input, datatypes.NewSet())
	}
	rman.SwapSet(s.into, into)
}

// QueryConstraint exposes item as a filter usable inside `query` (§1.4): a
// pure passthrough proxy onto the s.input-named set, mirroring
// Item_Constraint exactly -- every method just reads the input-named set via
// rman.GetSet and copies/filters `into` against it, always handled (true)
// when the input set exists, and clearing into's corresponding fields when
// it doesn't.
//
// Documented divergence (data source for tags): this is the first constraint
// in the rewrite that delivers `query`'s candidate elements straight out of a
// named set rather than out of the store, which makes one long-standing
// design difference observable. The C++'s Sets hold tagless skeletons and
// query.cc re-reads each candidate's tags from the DB (Tag_Store) at filter
// time; here tags live in the skeleton itself (see PLAN.md's Phase 3 note)
// and therefore travel with the set. Every set built by an actual statement
// in this rewrite holds store-fetched skeletons, so the two agree in any real
// pipeline; they would only differ for a set whose skeletons never came from
// the store (a hand-built test fixture) or one built before a tag changed
// underneath it -- neither reachable from QL today.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{from: s.input}
}

type constraint struct {
	statement.BaseConstraint
	from string
}

func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.PreferRanges
}

// CollectNodes ports Item_Constraint::collect_nodes: copies input's
// nodes/attic_nodes into into, restricted to ids (or unrestricted if ids is
// empty), inverted if invertIDs. Always returns true, clearing into's node
// fields if the input set doesn't exist -- matches the C++'s node overload,
// which has no final "not handled" case.
func (c *constraint) CollectNodes(rman *resource.Manager, into *datatypes.Set, ids []datatypes.ObjectID, invertIDs bool) bool {
	input := rman.GetSet(c.from)
	if input == nil {
		into.Nodes = map[datatypes.Index][]datatypes.NodeSkeleton{}
		into.AtticNodes = map[datatypes.Index][]datatypes.NodeSkeleton{}
		return true
	}
	nodeID := func(n datatypes.NodeSkeleton) datatypes.ObjectID { return n.ID }
	into.Nodes = collectFiltered(input.Nodes, ids, invertIDs, nodeID)
	into.AtticNodes = collectFiltered(input.AtticNodes, ids, invertIDs, nodeID)
	return true
}

// Collect ports Item_Constraint::collect(type, ids, invert_ids) for the
// way+relation half of the QueryConstraint interface this repo actually
// exposes (there is no separate area hook -- see the package doc comment on
// statements/recurse for the matching, pre-existing precedent: no current
// caller ever collects areas via QueryConstraint.Collect, so item's area
// copying half of Item_Constraint::collect is presently unreachable here
// too, same as recurse's).
//
// ids is ignored: per statements/recurse's package doc comment, this
// interface's Collect declares ids as []datatypes.Index (a spatial-bucket
// key), which can't express the element-id restriction the C++ actually
// passes here (Uint32_Index in the C++ signature notwithstanding, item.cc's
// own collect_elements call sites always compare against the object's own
// Id_Type, not a bucket index) -- and no current caller passes ids for
// way/relation collection anyway.
func (c *constraint) Collect(rman *resource.Manager, into *datatypes.Set, ids []datatypes.Index, invertIDs bool) bool {
	input := rman.GetSet(c.from)
	if input == nil {
		into.Ways = map[datatypes.Index][]datatypes.WaySkeleton{}
		into.AtticWays = map[datatypes.Index][]datatypes.WaySkeleton{}
		into.Relations = map[datatypes.Index][]datatypes.RelationSkeleton{}
		into.AtticRelations = map[datatypes.Index][]datatypes.RelationSkeleton{}
		return true
	}
	into.Ways = copyMap(input.Ways)
	into.AtticWays = copyMap(input.AtticWays)
	into.Relations = copyMap(input.Relations)
	into.AtticRelations = copyMap(input.AtticRelations)
	return true
}

// CollectAll ports Item_Constraint::collect(Resource_Manager&, Set&) (the
// deriveds-only overload, no ids parameter).
func (c *constraint) CollectAll(rman *resource.Manager, into *datatypes.Set) bool {
	input := rman.GetSet(c.from)
	if input == nil {
		into.Deriveds = map[datatypes.Index][]datatypes.Derived{}
		return true
	}
	into.Deriveds = copyMap(input.Deriveds)
	return true
}

// FilterCheap ports Item_Constraint::filter (item.cc's item_filter_map
// applied across every container): keeps only into's elements whose id is
// also present in the corresponding container of the input-named set,
// clearing everything if the input set doesn't exist. The C++ splits
// nothing between a cheap and expensive phase here -- id-query's own
// FilterCheap-only precedent (statements/idquery) is the matching shape in
// this repo, so FilterExpensive stays BaseConstraint's no-op default.
func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	input := rman.GetSet(c.from)
	if input == nil {
		set.Nodes = map[datatypes.Index][]datatypes.NodeSkeleton{}
		set.AtticNodes = map[datatypes.Index][]datatypes.NodeSkeleton{}
		set.Ways = map[datatypes.Index][]datatypes.WaySkeleton{}
		set.AtticWays = map[datatypes.Index][]datatypes.WaySkeleton{}
		set.Relations = map[datatypes.Index][]datatypes.RelationSkeleton{}
		set.AtticRelations = map[datatypes.Index][]datatypes.RelationSkeleton{}
		set.Areas = map[datatypes.Index][]datatypes.Area{}
		set.Deriveds = map[datatypes.Index][]datatypes.Derived{}
		return
	}

	nodeID := func(n datatypes.NodeSkeleton) datatypes.ObjectID { return n.ID }
	wayID := func(w datatypes.WaySkeleton) datatypes.ObjectID { return w.ID }
	relID := func(r datatypes.RelationSkeleton) datatypes.ObjectID { return r.ID }
	areaID := func(a datatypes.Area) datatypes.ObjectID { return a.ID }
	derivedID := func(d datatypes.Derived) datatypes.ObjectID { return d.ID }

	nodeIDs := idSetFrom(input.Nodes, nodeID)
	set.Nodes = datatypes.FilterMap(set.Nodes, func(n datatypes.NodeSkeleton) bool { return nodeIDs[n.ID] })
	atticNodeIDs := idSetFrom(input.AtticNodes, nodeID)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, func(n datatypes.NodeSkeleton) bool { return atticNodeIDs[n.ID] })

	wayIDs := idSetFrom(input.Ways, wayID)
	set.Ways = datatypes.FilterMap(set.Ways, func(w datatypes.WaySkeleton) bool { return wayIDs[w.ID] })
	atticWayIDs := idSetFrom(input.AtticWays, wayID)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, func(w datatypes.WaySkeleton) bool { return atticWayIDs[w.ID] })

	relIDs := idSetFrom(input.Relations, relID)
	set.Relations = datatypes.FilterMap(set.Relations, func(r datatypes.RelationSkeleton) bool { return relIDs[r.ID] })
	atticRelIDs := idSetFrom(input.AtticRelations, relID)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, func(r datatypes.RelationSkeleton) bool { return atticRelIDs[r.ID] })

	areaIDs := idSetFrom(input.Areas, areaID)
	set.Areas = datatypes.FilterMap(set.Areas, func(a datatypes.Area) bool { return areaIDs[a.ID] })

	derivedIDs := idSetFrom(input.Deriveds, derivedID)
	set.Deriveds = datatypes.FilterMap(set.Deriveds, func(d datatypes.Derived) bool { return derivedIDs[d.ID] })
}

// collectFiltered returns a fresh copy of from restricted to ids (every
// element if ids is empty, matching collect_elements' "ids.empty()" case),
// inverted if invertIDs.
func collectFiltered[T any](from map[datatypes.Index][]T, ids []datatypes.ObjectID, invertIDs bool, idOf func(T) datatypes.ObjectID) map[datatypes.Index][]T {
	if len(ids) == 0 {
		return copyMap(from)
	}
	want := make(map[datatypes.ObjectID]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	return datatypes.FilterMap(from, func(e T) bool { return want[idOf(e)] != invertIDs })
}

// copyMap returns a fresh copy of m (a bucket-keyed slice map), reusing
// datatypes.FilterMap with an always-true predicate rather than duplicating
// the same map-of-slices walk.
func copyMap[T any](m map[datatypes.Index][]T) map[datatypes.Index][]T {
	return datatypes.FilterMap(m, func(T) bool { return true })
}

// idSetFrom collects every id (via idOf) appearing anywhere in m.
func idSetFrom[T any](m map[datatypes.Index][]T, idOf func(T) datatypes.ObjectID) map[datatypes.ObjectID]bool {
	ids := make(map[datatypes.ObjectID]bool)
	for _, elems := range m {
		for _, e := range elems {
			ids[idOf(e)] = true
		}
	}
	return ids
}
