// Package foreach ports Foreach_Statement (foreach.cc/foreach.h): the
// `foreach{...}` block statement that runs its substatements once per
// element of its input set, with the current single element bound under
// `into` for the duration of each iteration.
package foreach

import (
	"slices"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("foreach", New)
}

// Statement is the Go port of Foreach_Statement.
type Statement struct {
	statement.Base
	from, into    string
	substatements []statement.Statement
}

// New constructs a foreach statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_"}
	statement.EvalAttributesArray("foreach", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "foreach" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement mirrors foreach.cc:50-61: a "newer" child is always a static
// error (only "query" may contain it); every other child is appended
// unconditionally — unlike union/difference, foreach's body may contain
// non-data statements (if, print, ...).
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if child.Name() != "newer" {
		s.substatements = append(s.substatements, child)
	} else {
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
	}
}

// Execute ports foreach.cc:64-129: swap the current s.into binding out into
// a local base_result_set, push a frame, pick the base set to iterate
// (s.from, falling back to base_result_set both when s.from==s.into and when
// s.from names nothing bound), then for every element of that base set (in a
// fixed container order, each container's elements visited in Index-sorted
// order for reproducibility — Go map iteration order is randomized) publish
// a fresh single-element set under s.into and run every substatement.
func (s *Statement) Execute(rman *resource.Manager) {
	baseResultSet := datatypes.NewSet()
	rman.SwapSet(s.into, baseResultSet)

	rman.PushStackFrame()

	var base *datatypes.Set
	if s.from == s.into {
		base = baseResultSet
	} else {
		base = rman.GetSet(s.from)
		if base == nil {
			base = baseResultSet
		}
	}

	loopOverElements(rman, s.substatements, s.into, base.Nodes, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.NodeSkeleton) {
		set.Nodes[idx] = append(set.Nodes[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.AtticNodes, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.NodeSkeleton) {
		set.AtticNodes[idx] = append(set.AtticNodes[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.Ways, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.WaySkeleton) {
		set.Ways[idx] = append(set.Ways[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.AtticWays, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.WaySkeleton) {
		set.AtticWays[idx] = append(set.AtticWays[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.Relations, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.RelationSkeleton) {
		set.Relations[idx] = append(set.Relations[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.AtticRelations, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.RelationSkeleton) {
		set.AtticRelations[idx] = append(set.AtticRelations[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.Areas, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.Area) {
		set.Areas[idx] = append(set.Areas[idx], elem)
	})
	loopOverElements(rman, s.substatements, s.into, base.Deriveds, func(set *datatypes.Set, idx datatypes.Index, elem datatypes.Derived) {
		set.Deriveds[idx] = append(set.Deriveds[idx], elem)
	})

	rman.MoveAllInward(s.into)
	rman.PopStackFrame()

	rman.HealthCheck(0, 0)
}

// loopOverElements ports foreach.cc's loop_over_elements template: for every
// element of one container of the base set, in Index-sorted order, publish
// a fresh single-element Set (containing just that element under its
// original index, via addTo) as into, then run every substatement once.
func loopOverElements[T any](rman *resource.Manager, substatements []statement.Statement, into string, source map[datatypes.Index][]T, addTo func(set *datatypes.Set, idx datatypes.Index, elem T)) {
	indices := make([]datatypes.Index, 0, len(source))
	for idx := range source {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		for _, elem := range source[idx] {
			rman.HealthCheck(0, 1)

			single := datatypes.NewSet()
			addTo(single, idx, elem)
			rman.SwapSet(into, single)

			for _, child := range substatements {
				child.Execute(rman)
			}
		}
	}
}
