// Package retro ports Retro_Statement (retro.cc/retro.h): the
// `retro (<Evaluator>) { ... }` block statement that (in the real engine)
// runs its substatements against the data as of a given timestamp.
//
// Deliberate simplifications (see also evaluator's package doc for the
// broader context this phase operates under):
//
//   - Timestamp parsing uses Go's time.Parse(time.RFC3339, ...) rather than
//     the real engine's bespoke ISO8601-like Timestamp string grammar
//     (Timestamp's constructor in timestamp.h/.cc), which this rewrite
//     doesn't port. A parse failure is silently falsy (a no-op), exactly
//     like retro.cc:74-75's `if (!retro_timestamp) return;` — this quirk is
//     pinned by this package's tests.
//   - This package does NOT add any desired-timestamp field or method to
//     resource.Manager. Nothing in this rewrite yet reads a desired
//     timestamp — no attic-data-aware statement exists yet — so there is
//     currently no observable difference between "propagate the parsed
//     timestamp somewhere" and "don't". Retro's only currently-observable
//     effect is: silently no-op on a falsy/unparseable timestamp evaluator,
//     else run its substatement block once inside a fresh (pushed-then-
//     popped) frame, whose contents are NOT propagated back out to the
//     enclosing scope (no MoveAllInward call) — matching retro.h's own
//     comment that it's "currently undefined whether the content of
//     variables from outside the block is available within the block and
//     vice versa". Revisit once a later phase (Phase 6/7) lands a statement
//     that actually consults a desired timestamp.
package retro

import (
	"time"

	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("retro", New)
}

// Statement is the Go port of Retro_Statement.
type Statement struct {
	statement.Base
	criterion     evaluator.Evaluator
	substatements []statement.Statement
}

// New constructs a retro statement. Mirrors retro.cc:26-33:
// eval_attributes_array is called with an empty attributes map, so ANY input
// attribute is an "unknown attribute" static error — retro takes no
// attributes at all.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{}
	statement.EvalAttributesArray("retro", full, attributes, gs.Errors)

	s := &Statement{}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Statement) Name() string       { return "retro" }
func (s *Statement) ResultName() string { return "" }

// AddStatement ports retro.cc:36-55: the first child must be an Evaluator
// (else a static error, criterion stays unset); every subsequent child is
// appended to substatements unconditionally — even a "newer"-named child,
// which additionally records a static error (matching retro.cc:48-54, which
// appends even when it recorded the "newer" error, no else branch). The
// C++'s defensive `else if (statement)` null-check is skipped: a Go
// statement.Statement child is never nil in this codebase's call pattern.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if s.criterion == nil {
		if ev, ok := child.(evaluator.Evaluator); ok {
			s.criterion = ev
		} else {
			s.Errors.AddStaticError("A Retro statement must have an Evaluator as first sub-statement.")
		}
		return
	}

	if child.Name() == "newer" {
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
	}
	s.substatements = append(s.substatements, child)
}

// Execute: no-op if there's no timestamp criterion, or if it evaluates to ""
// or fails to parse as an RFC3339 timestamp (see package doc comment for why
// RFC3339 stands in for the real engine's Timestamp grammar). Otherwise runs
// every substatement once inside a freshly pushed-then-popped frame.
func (s *Statement) Execute(rman *resource.Manager) {
	if s.criterion == nil {
		return
	}

	// nil EvalContext: `retro` has no current element, matching retro.cc:62's
	// Eval_Task::eval(0).
	valuation := s.criterion.EvalString(rman, nil)
	if valuation == "" {
		return
	}
	if _, err := time.Parse(time.RFC3339, valuation); err != nil {
		return
	}

	rman.PushStackFrame()
	for _, child := range s.substatements {
		child.Execute(rman)
	}
	rman.PopStackFrame()

	rman.HealthCheck(0, 0)
}
