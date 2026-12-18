// Package engine is the front door: query text in, a serialized document out.
//
// It assembles the parser, statement execution, resource manager, and output
// handler. PrepareQL and PrepareXML parse a query once and keep its immutable
// query data private. Each later run creates its own mutable execution state.
package engine

import (
	"context"
	"io"

	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/dispatch"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/xmlquery"

	_ "github.com/ebuckley/overpass-go/statements/areaquery"
	_ "github.com/ebuckley/overpass-go/statements/around"
	_ "github.com/ebuckley/overpass-go/statements/bboxquery"
	_ "github.com/ebuckley/overpass-go/statements/changed"
	_ "github.com/ebuckley/overpass-go/statements/complete"
	_ "github.com/ebuckley/overpass-go/statements/convert"
	_ "github.com/ebuckley/overpass-go/statements/coordquery"
	_ "github.com/ebuckley/overpass-go/statements/difference"
	_ "github.com/ebuckley/overpass-go/statements/filter"
	_ "github.com/ebuckley/overpass-go/statements/foreach"
	_ "github.com/ebuckley/overpass-go/statements/forstmt"
	_ "github.com/ebuckley/overpass-go/statements/idquery"
	_ "github.com/ebuckley/overpass-go/statements/ifelse"
	_ "github.com/ebuckley/overpass-go/statements/item"
	_ "github.com/ebuckley/overpass-go/statements/make"
	_ "github.com/ebuckley/overpass-go/statements/makearea"
	_ "github.com/ebuckley/overpass-go/statements/maptoarea"
	_ "github.com/ebuckley/overpass-go/statements/newer"
	_ "github.com/ebuckley/overpass-go/statements/osmscript"
	_ "github.com/ebuckley/overpass-go/statements/pivot"
	_ "github.com/ebuckley/overpass-go/statements/polygonquery"
	_ "github.com/ebuckley/overpass-go/statements/print"
	_ "github.com/ebuckley/overpass-go/statements/query"
	_ "github.com/ebuckley/overpass-go/statements/recurse"
	_ "github.com/ebuckley/overpass-go/statements/retro"
	_ "github.com/ebuckley/overpass-go/statements/setprop"
	_ "github.com/ebuckley/overpass-go/statements/union"
	_ "github.com/ebuckley/overpass-go/statements/user"
)

// Options configures one run. The zero value is usable.
type Options struct {
	// Context stops this run at cooperative checkpoints. Nil uses Background.
	Context       context.Context
	Timestamp     string
	AreaTimestamp string
	Generator     string
	JSONP         string
	Attribution   string
	// Limits is a caller ceiling. Query settings can lower it but cannot raise it.
	Limits resource.Limits
}

// Result reports a run's diagnostics and request-local execution state.
//
// It intentionally does not expose the parsed statement tree. A prepared
// query shares that tree between runs, so exposing it would let a caller
// change later executions.
type Result struct {
	Errors  *diagnostics.ErrorOutput
	Manager *resource.Manager
}

// PreparedQuery is one parsed query. It is safe to retain and inspect after
// preparation: its diagnostics are returned as snapshots, and every run has a
// new manager, diagnostics sink, and output handler.
type PreparedQuery struct {
	root   statement.Statement
	errors *diagnostics.ErrorOutput
	format output.Format
}

// PrepareQL parses src as Overpass QL exactly once. The selected output
// format follows map_ql_parser.cc:388-416, where parse_setup installs the
// factory before execution begins.
func PrepareQL(src string) *PreparedQuery { return prepare(ql.ParseScript, src) }

// PrepareXML parses src as an Overpass XML query exactly once. The selected
// output format follows osm_script.cc:67-113, where the root selects its
// output factory during construction.
func PrepareXML(src string) *PreparedQuery { return prepare(xmlquery.ParseScript, src) }

func prepare(parse func(string, *statement.GlobalSettings) statement.Statement, src string) *PreparedQuery {
	errs := diagnostics.NewErrorOutput()
	gs := &statement.GlobalSettings{Errors: errs, OutputFormat: output.FormatXML}
	return &PreparedQuery{root: parse(src, gs), errors: errs.Clone(), format: gs.OutputFormat}
}

// Errors returns an immutable snapshot of preparation diagnostics. Parse,
// encoding, and static errors prevent every run of this prepared query.
func (p *PreparedQuery) Errors() *diagnostics.ErrorOutput {
	if p == nil {
		return diagnostics.NewErrorOutput()
	}
	return p.errors.Clone()
}

// OutputFormat returns the closed output format selected during preparation.
func (p *PreparedQuery) OutputFormat() output.Format {
	if p == nil {
		return output.FormatXML
	}
	return p.format
}

// Run creates a fresh handler for the prepared query's selected format and
// writes its document to w. It never parses src again.
func (p *PreparedQuery) Run(txn store.Transaction, w io.Writer, opts Options) (*Result, error) {
	if p == nil {
		return &Result{Errors: diagnostics.NewErrorOutput()}, nil
	}
	cfg, err := p.format.Configure(output.HandlerOptions{JSONP: opts.JSONP, Attribution: opts.Attribution})
	if err != nil {
		errs := p.errors.Clone()
		errs.AddEncodingError(err.Error())
		return &Result{Errors: errs}, nil
	}
	return p.runWithHandler(txn, newFormatHandler(p.format, w, opts, cfg), opts)
}

// RunWithHandler executes p with handler instead of its selected output
// format. It is the low-level seam for package tests and embedding. A nil
// handler executes without serialization.
func (p *PreparedQuery) RunWithHandler(txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	if p == nil {
		return &Result{Errors: diagnostics.NewErrorOutput()}, nil
	}
	return p.runWithHandler(txn, handler, opts)
}

func (p *PreparedQuery) runWithHandler(txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	errs := p.errors.Clone()
	result := &Result{Errors: errs}
	if errs.HasStaticError() || p.root == nil {
		return result, nil
	}

	rman := resource.NewManagerWithContext(opts.Context, opts.Limits, errs, txn)
	rman.SetLimitCeiling(opts.Limits)
	rman.SetOutputHandler(handler)
	// A prepared tree is shared immutable query data. Statement execution
	// details must stay on this request-local Manager instead.
	rman.SetStatementStateRecording(false)
	result.Manager = rman
	defer rman.Release()
	if handler != nil {
		handler.WriteHeader(opts.Timestamp, opts.AreaTimestamp)
	}
	err := dispatch.RunTopLevel([]statement.Statement{p.root}, rman)
	if err == nil {
		err = transactionError(txn)
	}
	if handler != nil {
		if err != nil {
			handler.DisplayError(runtimeErrorText(err))
		}
		handler.WriteFooter()
		if err == nil {
			err = handler.Err()
		}
	}
	return result, err
}

// transactionError returns a deferred store decoding failure. It runs after
// query work but before the document footer so an incomplete result becomes a
// selected-format runtime error rather than a complete-looking response.
func transactionError(txn store.Transaction) error {
	if txn, ok := txn.(store.ErrorTransaction); ok {
		return txn.Err()
	}
	return nil
}

// runtimeErrorText ports Web_Output::runtime_error
// (frontend/web_output.cc:99-106). Caught errors use this framing because
// their selected output document has already started.
func runtimeErrorText(err error) string { return "runtime error: " + err.Error() }

// RunQL prepares src and runs it with its query-selected XML or JSON format.
func RunQL(src string, txn store.Transaction, w io.Writer, opts Options) (*Result, error) {
	return PrepareQL(src).Run(txn, w, opts)
}

// RunXML prepares src as XML and runs it with its query-selected XML or JSON format.
func RunXML(src string, txn store.Transaction, w io.Writer, opts Options) (*Result, error) {
	return PrepareXML(src).Run(txn, w, opts)
}

// Run is the QL caller-supplied-handler override retained for compatibility.
func Run(src string, txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	return PrepareQL(src).RunWithHandler(txn, handler, opts)
}

// RunXMLWith is Run's XML equivalent.
func RunXMLWith(src string, txn store.Transaction, handler output.Handler, opts Options) (*Result, error) {
	return PrepareXML(src).RunWithHandler(txn, handler, opts)
}

func newFormatHandler(format output.Format, w io.Writer, opts Options, cfg output.Config) output.Handler {
	handler := format.NewHandler(w, cfg)
	if xml, ok := handler.(*output.XML); ok && opts.Generator != "" {
		xml.Generator = opts.Generator
	}
	return handler
}
