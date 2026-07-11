// Package union ports Union_Statement (union.cc/union.h): the `(...)` block
// statement that executes each substatement in turn and merges their
// results into the union statement's own output set, plus whatever else a
// substatement published under some other named set along the way (via
// MoveAllInward — see Execute).
package union

import (
	"fmt"

	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("union", New)
}

// Statement is the Go port of Union_Statement.
type Statement struct {
	statement.Base
	into          string
	substatements []statement.Statement
}

// New constructs a union statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_"}
	statement.EvalAttributesArray("union", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "union" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement mirrors union.cc:49-63: a "newer" child is always a static
// error (only "query" may contain it); a child with no result name (e.g.
// print, if) cannot appear as a sub-element of union; everything else is
// appended.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if child.Name() == "newer" {
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
	} else if child.ResultName() == "" {
		s.Errors.AddStaticError(fmt.Sprintf("Element <%s> cannot appear as sub-element of <%s>.", child.Name(), s.Name()))
	} else {
		s.substatements = append(s.substatements, child)
	}
}

// Execute ports union.cc:66-82: seed the block's own accumulator by moving
// whatever was already bound to s.into in the enclosing scope inward, run
// every substatement and union its result into the accumulator, then move
// everything the substatements published under any other name back out to
// the enclosing scope (their own s.into copy is excluded since it's already
// correctly merged).
func (s *Statement) Execute(rman *resource.Manager) {
	rman.PushStackFrame()
	rman.MoveOutward(s.into, s.into)

	for _, child := range s.substatements {
		child.Execute(rman)
		rman.UnionInward(child.ResultName(), s.into)
	}

	rman.MoveAllInward(s.into)
	rman.PopStackFrame()

	rman.HealthCheck(0, 0)
}
