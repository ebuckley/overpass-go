// Package difference ports Difference_Statement (difference.cc/
// difference.h): the `(A; - B;)` block statement that publishes the
// elements of its first substatement's result minus its second
// substatement's result.
package difference

import (
	"fmt"

	"overpass-go/resource"
	"overpass-go/statement"
)

func init() {
	statement.Register("difference", New)
}

// Statement is the Go port of Difference_Statement.
type Statement struct {
	statement.Base
	into          string
	substatements []statement.Statement
}

// New constructs a difference statement. Bad attributes are recorded as
// static errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_"}
	statement.EvalAttributesArray("difference", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "difference" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement mirrors difference.cc:48-65: a third (or later) substatement
// is always a static error — the C++ doesn't `return` after recording it,
// so this falls through to the ordinary result-name check below, meaning a
// well-formed third-plus child is still appended to the internal slice (it
// is simply never consulted by Execute, which only ever looks at index 0
// and 1) — and a child with no result name is rejected outright ("cannot
// appear as sub-element"), same wording as union's/foreach's.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if len(s.substatements) >= 2 {
		s.Errors.AddStaticError("A set difference always requires exactly two substatements: " +
			"the set of elements to copy to the result minus " +
			"the set of elements to leave out in the result.")
	}

	if child.ResultName() != "" {
		s.substatements = append(s.substatements, child)
	} else {
		s.Errors.AddStaticError(fmt.Sprintf("Element <%s> cannot appear as sub-element of <%s>.", child.Name(), s.Name()))
	}
}

// Execute ports difference.cc:68-91. Zero substatements is a documented
// quirk: it returns immediately without pushing a frame or touching s.into
// at all, unlike every other statement in this package which always
// publishes a (possibly empty) set.
func (s *Statement) Execute(rman *resource.Manager) {
	if len(s.substatements) == 0 {
		return
	}

	rman.PushStackFrame()

	first := s.substatements[0]
	first.Execute(rman)
	rman.CopyInward(first.ResultName(), s.into)

	if len(s.substatements) > 1 {
		second := s.substatements[1]
		second.Execute(rman)
		rman.SubtractFromInward(second.ResultName(), s.into)
	}

	rman.MoveAllInward(s.into)
	rman.PopStackFrame()

	rman.HealthCheck(0, 0)
}
