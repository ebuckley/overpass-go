// Package statement defines the Statement construction/execution contract
// (§1.1-1.3), the self-registering Factory, and the attribute-evaluation
// helper every concrete statement's constructor uses.
package statement

import (
	"fmt"

	"overpass-go/diagnostics"
	"overpass-go/resource"
)

// GlobalSettings is the per-query context threaded through every statement
// constructor (Parsed_Query in the C++ engine): today just the shared
// ErrorOutput. Later phases (bbox, timestamp/diff config) extend this.
type GlobalSettings struct {
	Errors *diagnostics.ErrorOutput
}

// Statement is the required virtual surface from statement.h. Execute is the
// sole uniform entrypoint; the root driver does nothing but call it over the
// top-level statements (§1.2). A constructor must never fail loudly — bad
// input is recorded via GlobalSettings.Errors and checked once after the
// whole tree is parsed, before Execute is ever called.
type Statement interface {
	Name() string
	// ResultName returns "" if the statement produces no set (e.g. print, if).
	ResultName() string
	Execute(rman *resource.Manager)
	// QueryConstraint returns nil unless this statement is usable as a filter
	// inside `query` (opt-in, §1.4).
	QueryConstraint() QueryConstraint
	AddStatement(child Statement, text string)
	AddFinalText(text string)
	DumpXML(indent string) string
	DumpCompactQL(indent string) string
	DumpPrettyQL(indent string) string
}

// Base provides the default (non-pure-virtual) behavior every concrete
// statement gets by embedding it: no query-constraint, reject all children,
// reject non-whitespace final text, empty dumps. Name, ResultName, and
// Execute have no default — they are the mandatory ("pure virtual") members
// every concrete statement must implement itself.
type Base struct {
	LineNumber int
	Errors     *diagnostics.ErrorOutput
	self       Statement // set via Init so default error messages can name the child
}

// Init records the line number, error sink, and the embedding statement
// itself (needed so AddStatement's default error message can name it).
func (b *Base) Init(lineNumber int, errs *diagnostics.ErrorOutput, self Statement) {
	b.LineNumber = lineNumber
	b.Errors = errs
	b.self = self
}

func (b *Base) QueryConstraint() QueryConstraint { return nil }

func (b *Base) AddStatement(child Statement, text string) {
	b.Errors.AddStaticError(SubstatementError(b.self.Name(), child.Name()))
}

// SubstatementError is the message text of Statement::substatement_error
// (statement.cc:88-93), which is what every C++ statement that rejects a child
// records: union, difference, query, make, convert, set-prop, filter, and each
// operator evaluator all route through it.
//
// It is a function rather than a Base method because several statements build
// the message from inside their own AddStatement override, where Base's default
// never runs.
func SubstatementError(parent, child string) string {
	return fmt.Sprintf("Element %q cannot be subelement of element %q.", child, parent)
}

func (b *Base) AddFinalText(text string) {
	for _, r := range text {
		if r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			b.Errors.AddStaticError(fmt.Sprintf("Text %q not allowed as sub-element of <%s>.", text, b.self.Name()))
			return
		}
	}
}

func (b *Base) DumpXML(indent string) string       { return "" }
func (b *Base) DumpCompactQL(indent string) string { return "" }
func (b *Base) DumpPrettyQL(indent string) string  { return "" }

// EvalAttributesArray overlays input onto attributes in place: every key in
// input must already exist in attributes (its default value), or it is an
// unknown attribute and gets recorded as a static error rather than rejected
// via panic/error return (§1.1 step 2). There is no generic "required
// attribute" mechanism — each statement constructor hand-checks required
// combinations after calling this.
func EvalAttributesArray(name string, attributes map[string]string, input map[string]string, errs *diagnostics.ErrorOutput) {
	for k, v := range input {
		if _, ok := attributes[k]; !ok {
			errs.AddStaticError(fmt.Sprintf("Unknown attribute %q for element %q.", k, name))
			continue
		}
		attributes[k] = v
	}
}
