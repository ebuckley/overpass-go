// Package make ports Make_Statement (make.cc/make.h): the `make type(...)`
// statement that builds exactly one derived element from its set-prop
// children and publishes it as the sole member of a fresh result set. See
// statements/convert for the sibling statement that instead produces one
// derived element per source element — the cardinality distinction PLAN.md's
// Phase 5 section calls out as the single most important thing to get right
// in this phase.
package make

import (
	"fmt"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/setprop"
)

func init() {
	statement.Register("make", New)
}

// Statement is the Go port of Make_Statement.
type Statement struct {
	statement.Base
	into string
	typ  string

	evaluators []*setprop.Statement

	idEvaluator       *setprop.Statement
	geometryEvaluator *setprop.Statement
	genericEvaluator  *setprop.Statement
}

// New constructs a make statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "type": ""}
	statement.EvalAttributesArray("make", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], typ: full["type"]}
	s.Init(lineNumber, gs.Errors, s)

	if full["type"] == "" {
		gs.Errors.AddStaticError(`The attribute type must be set to a nonempty string.`)
	}

	return s
}

func (s *Statement) Name() string       { return "make" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement mirrors make.cc:52-87: a non-set-prop child is rejected
// outright (and not appended); a set-prop child is classified by explicit
// key / id-mode / geometry-mode / generic-mode, each with its own
// at-most-one-of-a-kind static error, then appended unconditionally
// regardless of which (if any) error branch fired.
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
			s.Errors.AddStaticError(`A make statement can have at most one set-prop statement of subtype setting the id.`)
		}
	} else if sp.Mode() == setprop.ModeGeometry {
		if s.geometryEvaluator == nil {
			s.geometryEvaluator = sp
		} else {
			s.Errors.AddStaticError(`A make statement can have at most one set-prop statement of subtype setting the geometry.`)
		}
	} else {
		// Only ModeGeneric remains: Tag (has a key), ID, and Geometry are
		// exhausted above.
		if s.genericEvaluator == nil {
			s.genericEvaluator = sp
		} else {
			s.Errors.AddStaticError(`A make statement can have at most one any-key set-prop statement.`)
		}
	}

	s.evaluators = append(s.evaluators, sp)
}

// Execute mirrors make.cc:90-128: build one derived element from every
// set-prop child (in the order they were added — later tag-mode props
// overwrite earlier ones on the same key, though AddStatement's duplicate-key
// check makes that rare in valid queries), then publish it as the sole element
// of a fresh result set.
//
// A generic-mode prop with no explicit `from` writes nothing here, because a
// make has no source element to take keys from. That is the C++'s answer too:
// its Set_Prop_Generic_Task is built from the named set alone, and set-prop's
// own maker refuses `::=` outside convert for exactly this reason.
func (s *Statement) Execute(rman *resource.Manager) {
	declaredKeys := map[string]bool{}
	for _, ev := range s.evaluators {
		if key, ok := ev.Key(); ok {
			declaredKeys[key] = true
		}
	}

	result := datatypes.Derived{Type: s.typ}
	idSet := false
	for _, ev := range s.evaluators {
		// nil EvalContext: a make has no source element, so its props
		// evaluate with no current element (make.cc builds its
		// Prepare_Task_Context from an empty Set_With_Context for the same
		// reason).
		ev.Apply(rman, nil, &result, &idSet, declaredKeys)
	}

	if !idSet {
		result.ID = rman.DispenseDerivedID()
	}

	into := datatypes.NewSet()
	into.Deriveds[datatypes.UnindexedBucket] = append(into.Deriveds[datatypes.UnindexedBucket], result)

	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, 1)
}
