// Package engine is the front door: QL text in, a serialized document out.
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

// RunQL parses src, executes it against txn, and writes the resulting XML
// document to w.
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
	handler := output.NewXML(w)
	if opts.Generator != "" {
		handler.Generator = opts.Generator
	}
	return Run(src, txn, handler, opts)
}

// Run is RunQL with the output handler chosen by the caller, for a format
// other than XML or for a test that wants to record the calls rather than
// the bytes.
//
// A nil handler means "execute but write nothing", the same contract
// resource.Manager.SetOutputHandler documents — useful for running a query
// purely for the named sets it leaves behind.
func Run(src string, txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	errs := diagnostics.NewErrorOutput()
	gs := &statement.GlobalSettings{Errors: errs}

	root := ql.ParseScript(src, gs)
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
