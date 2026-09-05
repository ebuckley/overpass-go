// Package ifelse ports If_Statement and Else_Statement (if.cc/if.h): the
// `if (<Evaluator>) { ... } else { ... }` block statement that branches on
// an evaluator's truthiness. Named ifelse, not if, since `if` is a Go
// keyword and can't name a package or a type.
//
// Both statement types live in this one file, matching if.cc's bundling of
// both classes together.
package ifelse

import (
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("if", NewIf)
	statement.Register("else", NewElse)
}

// ---------------------------------------------------------------------
// If
// ---------------------------------------------------------------------

// If is the Go port of If_Statement.
type If struct {
	statement.Base
	criterion      evaluator.Evaluator
	elseReached    bool
	substatements  []statement.Statement
	elseStatements []statement.Statement
}

// NewIf constructs an if statement. Mirrors if.cc:27-34: eval_attributes_array
// is called with an empty attributes map, so ANY input attribute is an
// "unknown attribute" static error via the shared EvalAttributesArray
// machinery — if takes no attributes at all.
func NewIf(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{}
	statement.EvalAttributesArray("if", full, attributes, gs.Errors)

	s := &If{}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *If) Name() string       { return "if" }
func (s *If) ResultName() string { return "" }

// AddStatement ports if.cc:37-60 exactly: the first child must be an
// Evaluator (else a static error, criterion stays unset); after that, an
// "else"-named child sets else_reached without being appended anywhere (it's
// a no-op marker statement, see Else below), a "newer"-named child is always
// a static error, and every other child is appended to substatements or
// elseStatements depending on whether else has been reached yet.
func (s *If) AddStatement(child statement.Statement, text string) {
	if s.criterion == nil {
		if ev, ok := child.(evaluator.Evaluator); ok {
			s.criterion = ev
		} else {
			s.Errors.AddStaticError("An If statement must have an Evaluator as first sub-statement.")
		}
		return
	}

	switch {
	case child.Name() == "else":
		s.elseReached = true
	case child.Name() == "newer":
		s.Errors.AddStaticError(`"newer" can appear only inside "query" statements.`)
	case !s.elseReached:
		s.substatements = append(s.substatements, child)
	default:
		s.elseStatements = append(s.elseStatements, child)
	}
}

// evalsToTrue ports if.cc:63-69's evals_to_true: a non-empty non-numeric
// string (e.g. "abc") is truthy; "" and "0" are falsy; any other numeric value
// is truthy. `if` has no current element to evaluate against, so the criterion
// is evaluated with a nil EvalContext — matching if.cc:67's Eval_Task::eval(0).
//
// The rule is spelled out inline in C++ but is the same truth table as
// utils.h's string_represents_boolean_true, so this delegates to the port of
// that (evaluator.StringRepresentsBooleanTrue). Doing so also fixes a narrow
// divergence this function had while it used strconv.ParseFloat directly: C's
// strtod skips leading whitespace, so " 0" is a numeric zero and therefore
// falsy in the real engine, where ParseFloat rejects it and made it truthy.
func evalsToTrue(criterion evaluator.Evaluator, rman *resource.Manager) bool {
	return evaluator.StringRepresentsBooleanTrue(criterion.EvalString(rman, nil))
}

// Execute ports if.cc:63-87.
func (s *If) Execute(rman *resource.Manager) {
	if s.criterion != nil && evalsToTrue(s.criterion, rman) {
		for _, child := range s.substatements {
			child.Execute(rman)
		}
	} else {
		for _, child := range s.elseStatements {
			child.Execute(rman)
		}
	}

	rman.HealthCheck(0, 0)
}

// ---------------------------------------------------------------------
// Else
// ---------------------------------------------------------------------

// Else is the Go port of Else_Statement: a trivial marker statement. It
// never has children in real usage — Else_Statement doesn't override
// add_statement either, so it inherits Statement's reject-everything
// default, exactly like statement.Base's default AddStatement here.
type Else struct {
	statement.Base
}

// NewElse constructs an else statement. Same empty-attributes-map pattern as
// If: any input attribute is an "unknown attribute" static error.
func NewElse(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{}
	statement.EvalAttributesArray("else", full, attributes, gs.Errors)

	s := &Else{}
	s.Init(lineNumber, gs.Errors, s)
	return s
}

func (s *Else) Name() string                   { return "else" }
func (s *Else) ResultName() string             { return "" }
func (s *Else) Execute(rman *resource.Manager) {}
