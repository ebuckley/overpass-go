// Package convert ports Convert_Statement (convert.cc/convert.h): the
// `convert type(...)` statement that builds one derived element PER SOURCE
// ELEMENT of its `from` set (unlike `make`, statements/make, which always
// builds exactly one derived element total) — the cardinality distinction
// PLAN.md's Phase 5 section calls out as the single most important thing to
// get right in this phase.
//
// A set-prop's evaluator sees "the current source element" through an
// evaluator.EvalContext, which Execute builds fresh per element and hands to
// each prop's Apply — the same thing convert.cc does by way of
// Set_With_Context::get_context (convert.cc's process loop).
//
// Until Phase 11 there was no element context in this rewrite, and this
// package reached the same effect by temporarily shadowing convert's own
// `from`-named set with a single-element scratch set for the duration of each
// element's prop evaluation, which forced callers to point an evaluator's
// `from` attribute at convert's own `from`. The context replaced that; the
// shadowing, and the requirement it imposed, are both gone.
package convert

import (
	"fmt"
	"slices"

	"overpass-go/datatypes"
	"overpass-go/evaluator"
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
		s.Errors.AddStaticError(statement.SubstatementError(s.Name(), child.Name()))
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

	src := rman.GetSet(s.from)
	if src == nil {
		src = datatypes.NewSet()
	}

	into := datatypes.NewSet()

	convertContainer(rman, s, src.Nodes, declaredKeys, into, evaluator.NodeContext)
	convertContainer(rman, s, src.AtticNodes, declaredKeys, into, evaluator.NodeContext)
	convertContainer(rman, s, src.Ways, declaredKeys, into, evaluator.WayContext)
	convertContainer(rman, s, src.AtticWays, declaredKeys, into, evaluator.WayContext)
	convertContainer(rman, s, src.Relations, declaredKeys, into, evaluator.RelationContext)
	convertContainer(rman, s, src.AtticRelations, declaredKeys, into, evaluator.RelationContext)
	convertContainer(rman, s, src.Areas, declaredKeys, into, evaluator.AreaContext)
	convertContainer(rman, s, src.Deriveds, declaredKeys, into, evaluator.DerivedContext)

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, uint64(len(into.Deriveds[datatypes.UnindexedBucket])))
}

// convertContainer walks one container of the source set (in Index-sorted
// order, matching statements/foreach's iteration pattern) and, for every
// element, evaluates every set-prop child against that element's
// evaluator.EvalContext and appends the resulting derived element to into.
// contextOf is the matching evaluator.*Context constructor for T.
func convertContainer[T any](rman *resource.Manager, s *Statement, source map[datatypes.Index][]T, declaredKeys map[string]bool, into *datatypes.Set, contextOf func(datatypes.Index, *T) *evaluator.EvalContext) {
	indices := make([]datatypes.Index, 0, len(source))
	for idx := range source {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		elems := source[idx]
		for i := range elems {
			ctx := contextOf(idx, &elems[i])

			var tags datatypes.TagList
			var id datatypes.ObjectID
			idSet := false
			for _, ev := range s.evaluators {
				// s.from is passed for ModeGeneric's named-set fallback only;
				// ctx supersedes it, and is never nil here.
				ev.Apply(rman, ctx, s.from, &tags, &idSet, &id, declaredKeys)
			}
			if !idSet {
				id = rman.DispenseDerivedID()
			}

			into.Deriveds[datatypes.UnindexedBucket] = append(into.Deriveds[datatypes.UnindexedBucket],
				datatypes.Derived{Type: s.typ, ID: id, Tags: tags})
		}
	}
}
