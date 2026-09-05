// Package statement defines the Statement construction/execution contract
// (§1.1-1.3), the self-registering Factory, and the attribute-evaluation
// helper every concrete statement's constructor uses.
package statement

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
)

// Bbox is a latitude and longitude bounding box. It is the Go form of
// Bbox_Double in core/geometry.h:45-65.
type Bbox struct {
	South, West, North, East float64
}

// Valid ports Bbox_Double::valid (core/geometry.h:51-55). West may be greater
// than East when the box crosses the date line.
func (b Bbox) Valid() bool {
	return b.South >= -90 && b.South <= b.North && b.North <= 90 &&
		b.West >= -180 && b.West <= 180 && b.East >= -180 && b.East <= 180
}

// GlobalSettings is the per-query context threaded through every statement
// constructor (Parsed_Query in the C++ engine). GlobalBBox is nil when the
// root statement did not set a query-wide bbox.
type GlobalSettings struct {
	Errors       *diagnostics.ErrorOutput
	GlobalBBox   *Bbox
	OutputFormat output.Format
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

// Atof is C's atof (strtod, with every error ignored), which the C++ statement
// constructors read their numeric attributes with. Go's strconv.ParseFloat is
// stricter in two ways that change behavior, so neither one can stand in for
// it:
//
//   - A string that is not a number at all is 0.0, not an error. This is why
//     `bbox-query` with s="abc" is the equator and raises nothing.
//   - A numeric prefix is enough: "10abc" is 10, and "1e" is 1, because the
//     exponent marker is not consumed when no digits follow it.
//
// ok reports whether a numeric prefix was found at all, which no C++ caller
// asks — every one of them wants the value alone. It is here so that a caller
// that needs the distinction does not have to scan the string a second time.
//
// evaluator/number.go has a second, separate port of the same C grammar
// (tryStartsWithDouble). The two are not duplicates: that one treats a range
// error as a failure, because the C++ function it ports (try_starts_with_
// double) checks errno, and this one ignores it as atof does.
func Atof(s string) (value float64, ok bool) {
	v, _, ok := ScanFloat(s)
	return v, ok
}

// ScanFloat is Atof with the length it consumed, which a caller that reads
// several numbers out of one string needs. n is 0 when there is no number, and
// counts the leading whitespace when there is one.
//
// This is what C++'s `istringstream >> double` does, one number at a time, and
// `polygon-query` reads its bounds attribute that way.
func ScanFloat(s string) (value float64, n int, ok bool) {
	end := scanFloatPrefix(s)
	if end == 0 {
		return 0, 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s[:end]), 64)
	if err != nil {
		// Out of range. strconv still gives the infinity or the zero that
		// strtod gives, which is what atof returns.
		return v, end, true
	}
	return v, end, true
}

// scanFloatPrefix returns the length of the longest prefix of s that C's
// strtod would consume, or 0 if there is none. It reproduces strtod's
// back-off: an exponent marker with no digits after it is not consumed.
// Hexadecimal, infinity and NaN forms are deliberately not scanned — no
// attribute of any ported statement is written that way.
func scanFloatPrefix(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' ||
		s[i] == '\v' || s[i] == '\f' || s[i] == '\r') {
		i++
	}
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}

	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}

	end := i
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits > 0 {
			end = i
		}
	}
	return end
}
