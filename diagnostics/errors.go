// Package diagnostics implements the three error/diagnostics channels
// described in the rewrite spec (§1.8): static errors (parse/construction
// time, non-throwing), runtime soft errors (non-throwing, logged), and
// runtime hard errors (panic values, recovered only at the top-level
// driver). Errors never travel through a Set.
package diagnostics

// ErrorOutput accumulates static and runtime diagnostics for one parsed
// query. It never panics or returns an error itself — every method here is
// the non-throwing kind described in §1.8.1/§1.8.2.
type ErrorOutput struct {
	staticErrors   []string
	staticRemarks  []string
	runtimeErrors  []string
	runtimeRemarks []string
	sink           Sink
}

// Sink is the part of the output layer that a runtime diagnostic travels
// through. It is declared here, rather than imported from package output, so
// that diagnostics keeps its zero dependencies.
type Sink interface {
	DisplayRemark(text string)
	DisplayError(text string)
}

// SetSink installs s as the live destination for runtime remarks and soft
// runtime errors. The C++ Error_Output routes each one to the output
// handler's display_remark/display_error at the moment it is raised, so that
// it lands in the document at the point where it happened; a nil sink (the
// default, and what every unit test leaves it as) only accumulates.
func (e *ErrorOutput) SetSink(s Sink) { e.sink = s }

// NewErrorOutput returns an empty ErrorOutput.
func NewErrorOutput() *ErrorOutput {
	return &ErrorOutput{}
}

// AddStaticError records a construction-time error. Per §1.1/§1.8.1, a
// statement whose constructor calls this must still finish constructing
// normally (never panic) — the presence of any static error is checked once
// after the whole tree is parsed, and no statement's Execute runs if so.
func (e *ErrorOutput) AddStaticError(msg string) {
	e.staticErrors = append(e.staticErrors, msg)
}

// AddStaticRemark records a construction-time remark (non-fatal advisory).
func (e *ErrorOutput) AddStaticRemark(msg string) {
	e.staticRemarks = append(e.staticRemarks, msg)
}

// RuntimeError records a soft runtime error; execution continues. It also
// writes the error to the installed Sink, if there is one.
func (e *ErrorOutput) RuntimeError(msg string) {
	e.runtimeErrors = append(e.runtimeErrors, msg)
	if e.sink != nil {
		e.sink.DisplayError(msg)
	}
}

// RuntimeRemark records a soft runtime remark; execution continues. It also
// writes the remark to the installed Sink, if there is one.
func (e *ErrorOutput) RuntimeRemark(msg string) {
	e.runtimeRemarks = append(e.runtimeRemarks, msg)
	if e.sink != nil {
		e.sink.DisplayRemark(msg)
	}
}

// HasStaticError reports whether any static error was recorded. The root
// driver must check this after parsing and before calling Execute on any
// top-level statement.
func (e *ErrorOutput) HasStaticError() bool {
	return len(e.staticErrors) > 0
}

func (e *ErrorOutput) StaticErrors() []string   { return e.staticErrors }
func (e *ErrorOutput) StaticRemarks() []string  { return e.staticRemarks }
func (e *ErrorOutput) RuntimeErrors() []string  { return e.runtimeErrors }
func (e *ErrorOutput) RuntimeRemarks() []string { return e.runtimeRemarks }

// ResourceError is a hard runtime error raised by Resource_Manager quota
// enforcement (timeout or element-limit exceeded). It is raised via panic
// and must be recovered only at the top-level driver (§1.5, §1.8.3) — never
// caught inside statement code.
type ResourceError struct {
	Message string
}

func (e ResourceError) Error() string { return e.Message }

// FileError is a hard runtime error for I/O failures reachable only from the
// top-level driver's recover site.
type FileError struct {
	Filename string
	Message  string
}

func (e FileError) Error() string { return e.Filename + ": " + e.Message }

// ContextError is a hard runtime error for invalid execution context
// (e.g. a diff/attic operation requested with no timestamp context set up).
type ContextError struct {
	Message string
}

func (e ContextError) Error() string { return e.Message }

// ExitError is a hard runtime signal requesting immediate termination with a
// specific exit code (e.g. an explicit `<exit>`-style statement).
type ExitError struct {
	Code int
}

func (e ExitError) Error() string { return "exit requested" }
