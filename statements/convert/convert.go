// Package convert ports Convert_Statement (convert.cc/convert.h): the
// `convert type(...)` statement that builds one derived element PER SOURCE
// ELEMENT of its `from` set (unlike `make`, statements/make, which always
// builds exactly one derived element total) — the cardinality distinction
// PLAN.md's Phase 5 section calls out as the single most important thing to
// get right in this phase.
//
// Deliberate design choice, not a C++ port: to let a set-prop's evaluator
// (e.g. evaluator.TagValue) see "the current source element" during
// per-element prop evaluation, Execute temporarily shadows convert's own
// `from`-named set with a scratch set containing just the one element being
// converted, for the duration of that element's set-prop evaluation (see
// convertContainer). This means callers who want per-element tag access in a
// convert prop must point their evaluator's `from` attribute at the same
// name as convert's own `from` attribute — there's no other way, in this
// rewrite's minimal evaluator sub-language, to reach "the current element".
package convert

import (
	"fmt"
	"slices"

	"overpass-go/datatypes"
	"overpass-go/resource"
	"overpass-go/statement"
	"overpass-go/statements/setprop"
)

func init() {
	statement.Register("convert", New)
}

// Statement is the Go port of Convert_Statement.
type Statement struct {
	statement.Base
	from, into, typ string

	evaluators []*setprop.Statement

	idEvaluator       *setprop.Statement
	geometryEvaluator *setprop.Statement
	genericEvaluator  *setprop.Statement
}

// New constructs a convert statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "type": ""}
	statement.EvalAttributesArray("convert", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"], typ: full["type"]}
	s.Init(lineNumber, gs.Errors, s)

	if full["type"] == "" {
		gs.Errors.AddStaticError(`The attribute type must be set to a nonempty string.`)
	}

	return s
}

func (s *Statement) Name() string       { return "convert" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement is identical in logic to Make_Statement's (see
// statements/make), with one exact preserved quirk: convert.cc's
// Convert_Statement::add_statement copy-pasted its geometry-uniqueness error
// message from Make_Statement, so it says "make" instead of "convert"
// (convert.cc:80) — an existing bug in the real engine, not a typo
// introduced here. This project's established practice (see PLAN.md's
// has-kv section and this package's sibling `make`) is to preserve
// observable C++ text quirks rather than silently correct them, since a
// rewrite's job is behavioral parity, not code review of the original. The
// id-uniqueness and any-key-uniqueness messages DO correctly say "convert"
// (convert.cc:73, 85) — only the geometry one has the bug.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	sp, ok := child.(*setprop.Statement)
	if !ok {
		s.Errors.AddStaticError(fmt.Sprintf("Element <%s> cannot appear as sub-element of <%s>.", child.Name(), s.Name()))
		return
	}

	if key, hasKey := sp.Key(); hasKey {
		for _, existing := range s.evaluators {
			if existingKey, existingHasKey := existing.Key(); existingHasKey && existingKey == key {
				s.Errors.AddStaticError(fmt.Sprintf("A key cannot be added twice to an element: %q", key))
			}
		}
	} else if sp.Mode() == setprop.ModeID {
		if s.idEvaluator == nil {
			s.idEvaluator = sp
		} else {
			s.Errors.AddStaticError(`A convert statement can have at most one set-prop statement of subtype setting the id.`)
		}
	} else if sp.Mode() == setprop.ModeGeometry {
		if s.geometryEvaluator == nil {
			s.geometryEvaluator = sp
		} else {
			// Preserved verbatim from convert.cc:80 — see the doc comment
			// above. Not a bug in this port.
			s.Errors.AddStaticError(`A make statement can have at most one set-prop statement of subtype setting the geometry.`)
		}
	} else {
		// Only ModeGeneric remains: Tag (has a key), ID, and Geometry are
		// exhausted above.
		if s.genericEvaluator == nil {
			s.genericEvaluator = sp
		} else {
			s.Errors.AddStaticError(`A convert statement can have at most one any-key set-prop statement.`)
		}
	}

	s.evaluators = append(s.evaluators, sp)
}

// Execute builds one derived element per source element of s.from (the
// cardinality-critical method — see package doc comment) and publishes them
// all as s.into.
func (s *Statement) Execute(rman *resource.Manager) {
	declaredKeys := map[string]bool{}
	for _, ev := range s.evaluators {
		if key, ok := ev.Key(); ok {
			declaredKeys[key] = true
		}
	}

	fetched := rman.GetSet(s.from)
	if fetched == nil {
		fetched = datatypes.NewSet()
	}
	// base is a fresh struct holding fetched's original map references, NOT
	// the live pointer registered under s.from. This matters: each
	// per-element iteration below temporarily shadows s.from's binding via
	// SwapSet, which — when s.from is already bound in the current frame —
	// mutates that bound object's contents *in place*. If `base` were that
	// same object, its contents would get clobbered by the very first
	// shadow, corrupting both the remaining iteration (though iteration
	// itself stays safe since Go map fields are captured by value into the
	// convertContainer calls below, before any shadowing happens) and, more
	// importantly, the final restore in step 4, which needs to write back
	// the true pre-loop content rather than whatever the last iteration's
	// shadow happened to leave behind. Using an independent struct here
	// sidesteps that entirely.
	base := &datatypes.Set{
		Nodes:          fetched.Nodes,
		AtticNodes:     fetched.AtticNodes,
		Ways:           fetched.Ways,
		AtticWays:      fetched.AtticWays,
		Relations:      fetched.Relations,
		AtticRelations: fetched.AtticRelations,
		Areas:          fetched.Areas,
		Deriveds:       fetched.Deriveds,
	}

	into := datatypes.NewSet()

	convertContainer(rman, s, base.Nodes, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.NodeSkeleton) {
		scratch.Nodes[idx] = append(scratch.Nodes[idx], elem)
	})
	convertContainer(rman, s, base.AtticNodes, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.NodeSkeleton) {
		scratch.AtticNodes[idx] = append(scratch.AtticNodes[idx], elem)
	})
	convertContainer(rman, s, base.Ways, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.WaySkeleton) {
		scratch.Ways[idx] = append(scratch.Ways[idx], elem)
	})
	convertContainer(rman, s, base.AtticWays, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.WaySkeleton) {
		scratch.AtticWays[idx] = append(scratch.AtticWays[idx], elem)
	})
	convertContainer(rman, s, base.Relations, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.RelationSkeleton) {
		scratch.Relations[idx] = append(scratch.Relations[idx], elem)
	})
	convertContainer(rman, s, base.AtticRelations, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.RelationSkeleton) {
		scratch.AtticRelations[idx] = append(scratch.AtticRelations[idx], elem)
	})
	convertContainer(rman, s, base.Areas, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.Area) {
		scratch.Areas[idx] = append(scratch.Areas[idx], elem)
	})
	convertContainer(rman, s, base.Deriveds, declaredKeys, into, func(scratch *datatypes.Set, idx datatypes.Index, elem datatypes.Derived) {
		scratch.Deriveds[idx] = append(scratch.Deriveds[idx], elem)
	})

	// Restore s.from's original binding, undoing every per-element shadow
	// above. See the comment on `base` above for why this is correct even
	// though it's done once here rather than per-iteration.
	rman.SwapSet(s.from, base)

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Deriveds[datatypes.UnindexedBucket])))
}

// convertContainer walks one container of the pre-loop source set (in
// Index-sorted order, matching statements/foreach's iteration pattern), and
// for every element: shadows s.from with a scratch single-element set (see
// package doc comment), evaluates every set-prop child against it, and
// appends the resulting derived element to into.
func convertContainer[T any](rman *resource.Manager, s *Statement, source map[datatypes.Index][]T, declaredKeys map[string]bool, into *datatypes.Set, addTo func(scratch *datatypes.Set, idx datatypes.Index, elem T)) {
	indices := make([]datatypes.Index, 0, len(source))
	for idx := range source {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		for _, elem := range source[idx] {
			scratch := datatypes.NewSet()
			addTo(scratch, idx, elem)
			rman.SwapSet(s.from, scratch)

			tags := map[string]string{}
			var id datatypes.ObjectID
			idSet := false
			for _, ev := range s.evaluators {
				ev.Apply(rman, s.from, tags, &idSet, &id, declaredKeys)
			}
			if !idSet {
				id = rman.DispenseDerivedID()
			}

			into.Deriveds[datatypes.UnindexedBucket] = append(into.Deriveds[datatypes.UnindexedBucket],
				datatypes.Derived{Type: s.typ, ID: id, Tags: tags})
		}
	}
}
