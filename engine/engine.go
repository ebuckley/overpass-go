// Package engine is the front door: query text in, a serialized document out.
//
// Every layer this rewrite built across eleven phases was reachable only by
// assembling it by hand — parse with ql, build a resource.Manager, call
// dispatch.RunTopLevel, then inspect Sets. That is the right shape for unit
// tests and the wrong shape for asking "does this query produce what the C++
// engine produces". This package is the assembly, and it is what makes an
// end-to-end comparison against the C++ golden fixtures possible.
//
// It is the analogue of the C++'s dispatch/osm3s_query.cc main(), minus
// everything that program does about databases, dispatchers, shared memory
// and CGI: parse, refuse to execute if the parse recorded a static error,
// write the payload header, execute, report a hard error as a remark, write
// the footer. A soft runtime error or remark reaches the document too, but
// through resource.Manager, which points the ErrorOutput at the same handler
// so that each one lands where it happened.
//
// Both query languages arrive here: RunQL parses with ql and RunXML with
// xmlquery, and the two share everything after the root statement exists.
//
// Registration lives here too. A statement package registers itself in
// init(), so something has to import all of them; before this package that
// was each test file's job, one blank import at a time. Importing engine
// pulls in the whole statement vocabulary.
package engine

import (
	"io"

	"overpass-go/diagnostics"
	"overpass-go/dispatch"
	"overpass-go/output"
	"overpass-go/ql"
	"overpass-go/resource"
	"overpass-go/statement"
	"overpass-go/store"
	"overpass-go/xmlquery"

	// Every statement package, imported for the init()-time registration
	// that puts its name into statement.Factory and its keyword into ql's
	// criterion and evaluator registries.
	_ "overpass-go/statements/areaquery"
	_ "overpass-go/statements/around"
	_ "overpass-go/statements/bboxquery"
	_ "overpass-go/statements/changed"
	_ "overpass-go/statements/complete"
	_ "overpass-go/statements/convert"
	_ "overpass-go/statements/coordquery"
	_ "overpass-go/statements/difference"
	_ "overpass-go/statements/filter"
	_ "overpass-go/statements/foreach"
	_ "overpass-go/statements/forstmt"
	_ "overpass-go/statements/idquery"
	_ "overpass-go/statements/ifelse"
	_ "overpass-go/statements/item"
	_ "overpass-go/statements/make"
	_ "overpass-go/statements/makearea"
	_ "overpass-go/statements/maptoarea"
	_ "overpass-go/statements/newer"
	_ "overpass-go/statements/osmscript"
	_ "overpass-go/statements/pivot"
	_ "overpass-go/statements/polygonquery"
	_ "overpass-go/statements/print"
	_ "overpass-go/statements/query"
	_ "overpass-go/statements/recurse"
	_ "overpass-go/statements/retro"
	_ "overpass-go/statements/setprop"
	_ "overpass-go/statements/union"
	_ "overpass-go/statements/user"
)

// Options configures one run. The zero value is usable.
type Options struct {
	// Timestamp fills the <meta osm_base="..."/> attribute. The C++ reads
	// it from the database's own state file; there is no such state on a
	// store.Transaction, so the caller supplies it. The C++ test fixtures
	// were produced against a database stamped "mock-up-init".
	Timestamp string

	// AreaTimestamp fills the optional areas="..." attribute of the same
	// element. Empty omits the attribute, as in the C++.
	AreaTimestamp string

	// Generator overrides the <osm generator="..."/> attribute. Empty
	// leaves output.XML's own default.
	Generator string

	// Limits is the resource budget, and it is a ceiling: a query's own
	// settings header ([timeout:..][maxsize:..]) can lower it but not raise
	// it. A zero field leaves that dimension to the query.
	//
	// The C++ has no equivalent, because there the query text is the only
	// source of a budget. Here the caller is a Go program that may be
	// running a query it does not trust, and osm-script's own SetLimits runs
	// at the first instruction of every run — so without the ceiling this
	// field would be overwritten before it ever applied. See
	// resource.Manager.SetLimitCeiling.
	Limits resource.Limits
}

// Result reports everything a run produced other than the bytes written to
// the output handler.
type Result struct {
	// Errors holds the static errors, runtime soft errors and remarks
	// recorded during the run. A run that recorded a static error did not
	// execute anything.
	Errors *diagnostics.ErrorOutput

	// Manager is the resource.Manager the run used, so that a caller can
	// inspect the named sets a query left behind. It is nil when a static
	// error stopped the run before execution.
	Manager *resource.Manager

	// Root is the parsed statement tree, always non-nil for a parse that
	// produced one.
	Root statement.Statement
}

// RunQL parses src as Overpass QL, executes it against txn, and writes the
// resulting XML document to w.
//
// The returned error is a hard runtime error (the panic types
// dispatch.RunTopLevel recovers: a blown quota, a file error, a context
// error, an explicit exit), or else a failure to write to w. A run that
// returns a write error wrote a truncated document.
//
// A static error is not returned as an error — it
// is on Result.Errors, and it means nothing executed, which is the contract
// every statement constructor in this rewrite is written to (§1.1).
func RunQL(src string, txn store.Transaction, w io.Writer, opts Options) (*Result, error) {
	return Run(src, txn, newXMLHandler(w, opts), opts)
}

// RunXML is RunQL for the other query language: src is an Overpass XML query
// (`<osm-script><id-query type="node" ref="1"/><print/></osm-script>`, or the
// same without the root tag, which package xmlquery supplies). Everything
// after the parse is the same run, and the answer is the same document.
//
// The two front doors are separate calls rather than one that reads the first
// character, which is what the C++ does — see xmlquery's package doc comment.
func RunXML(src string, txn store.Transaction, w io.Writer, opts Options) (*Result, error) {
	return RunXMLWith(src, txn, newXMLHandler(w, opts), opts)
}

// Run is RunQL with the output handler chosen by the caller, for a format
// other than XML or for a test that wants to record the calls rather than
// the bytes.
//
// A nil handler means "execute but write nothing", the same contract
// resource.Manager.SetOutputHandler documents — useful for running a query
// purely for the named sets it leaves behind.
func Run(src string, txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	return run(ql.ParseScript, src, txn, handler, opts)
}

// RunXMLWith is RunXML with the output handler chosen by the caller, the same
// way Run is RunQL's.
func RunXMLWith(src string, txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	return run(xmlquery.ParseScript, src, txn, handler, opts)
}

// newXMLHandler is the output.Handler the two writer-taking entry points
// install: the one serialization format this rewrite has.
func newXMLHandler(w io.Writer, opts Options) output.Handler {
	handler := output.NewXML(w)
	if opts.Generator != "" {
		handler.Generator = opts.Generator
	}
	return handler
}

// run is everything both front doors share: parse with the language's own
// parser, then — if the parse recorded no static error — execute the tree and
// serialize what it produced. Only the first line differs between them, which
// is also all that differs between parse_and_validate's two branches
// (scripting_core.cc:143-228).
func run(parse func(string, *statement.GlobalSettings) statement.Statement,
	src string, txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {

	errs := diagnostics.NewErrorOutput()
	gs := &statement.GlobalSettings{Errors: errs}

	root := parse(src, gs)
	result := &Result{Errors: errs, Root: root}
	if errs.HasStaticError() || root == nil {
		return result, nil
	}

	rman := resource.NewManager(opts.Limits, errs, txn)
	rman.SetLimitCeiling(opts.Limits)
	rman.SetOutputHandler(handler)
	result.Manager = rman

	if handler != nil {
		handler.WriteHeader(opts.Timestamp, opts.AreaTimestamp)
	}
	err := dispatch.RunTopLevel([]statement.Statement{root}, rman)
	if handler != nil {
		if err != nil {
			// The C++ frontend routes a caught runtime error through
			// Error_Output::runtime_error, which for the XML output handler
			// is display_error — a <remark> inside the document, before the
			// footer, so that a truncated result is still well formed.
			handler.DisplayError(err.Error())
		}
		handler.WriteFooter()

		// A write failure has to beat a clean return: the handler skips every
		// write after the first failure, so the document the caller received
		// is truncated and has no </osm>. A hard runtime error is the more
		// informative of the two, and keeps precedence.
		if err == nil {
			err = handler.Err()
		}
	}

	return result, err
}
