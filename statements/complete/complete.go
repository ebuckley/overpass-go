// Package complete ports Complete_Statement (complete.cc/complete.h): the
// `complete{...}` block statement that re-runs its substatements in a loop,
// feeding each iteration's accumulated result back in as the next
// iteration's input, until a fixed point (no new elements) is reached or a
// loop-count ceiling is hit.
package complete

import (
	"strconv"

	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

// defaultMaxLoopNum is Complete_Statement's max_loop_num(4096) constructor
// initializer.
const defaultMaxLoopNum = 4096

func init() {
	statement.Register("complete", New)
}

// Statement is the Go port of Complete_Statement.
type Statement struct {
	statement.Base
	from, into    string
	maxLoopNum    int
	substatements []statement.Statement
}

// New constructs a complete statement. Bad attributes are recorded as
// static errors on gs.Errors; construction always finishes normally (§1.1).
// Ports complete.cc:30-53: an invalid (unparseable, <=0, or >1048576)
// maxnum is a static error but, matching the C++ constructor exactly,
// leaves maxLoopNum at its default 4096 rather than at some derived-from-the-
// bad-input value — the C++ only ever reassigns max_loop_num inside the
// validated `else` branch.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "maxnum": ""}
	statement.EvalAttributesArray("complete", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"], maxLoopNum: defaultMaxLoopNum}
	s.Init(lineNumber, gs.Errors, s)

	if full["maxnum"] != "" {
		n, err := strconv.ParseInt(full["maxnum"], 10, 64)
		if err != nil || n <= 0 || n > 1048576 {
			gs.Errors.AddStaticError(`Maximum loop number for complete must be an integer between "1" and "1048576".`)
		} else {
			s.maxLoopNum = int(n)
		}
	}

	return s
}

func (s *Statement) Name() string       { return "complete" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement mirrors complete.cc:56-67: a "newer" child is always a
// static error (only "query" may contain it), but unlike union/foreach the
// child is still appended unconditionally afterward — there is no `else`
// in the C++ source.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if child.Name() == "newer" {
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
	}
	s.substatements = append(s.substatements, child)
}

// Execute ports complete.cc:70-93's do-while fixed-point loop exactly,
// including its off-by-one loop-count semantics (`++cnt <= max_loop_num`
// checked only *after* each iteration, so up to maxLoopNum+1 total body
// executions can occur): each iteration refreshes the block's own s.into
// binding from s.from (CopyOutward), runs every substatement, then unions
// s.from into itself in the parent frame (UnionInward with the same name for
// both operands — this only advances when a substatement actually published
// under exactly the name s.from, which in ordinary usage is the substatement
// body's default into="_" matching complete's own from="_") to detect
// whether the loop made progress.
func (s *Statement) Execute(rman *resource.Manager) {
	rman.PushStackFrame()

	cnt := 0
	for {
		rman.CopyOutward(s.from, s.into)

		for _, child := range s.substatements {
			child.Execute(rman)
		}

		newElementsFound := rman.UnionInward(s.from, s.from)
		cnt++
		if !(newElementsFound && cnt <= s.maxLoopNum) {
			break
		}
	}

	rman.CopyOutward(s.from, s.into)
	rman.MoveAllInward()
	rman.PopStackFrame()

	rman.HealthCheck(0, 0)
}
