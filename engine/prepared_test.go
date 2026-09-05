package engine

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

type preparedTestStatement struct {
	statement.Base
	runs *int
}

func (s *preparedTestStatement) Name() string       { return "prepared-test" }
func (s *preparedTestStatement) ResultName() string { return "" }
func (s *preparedTestStatement) Execute(*resource.Manager) {
	*s.runs++
}

func TestPreparedQueryParsesOnceAndKeepsDiagnosticsPrivate(t *testing.T) {
	var parses, runs int
	p := prepare(func(_ string, gs *statement.GlobalSettings) statement.Statement {
		parses++
		s := &preparedTestStatement{runs: &runs}
		s.Init(1, gs.Errors, s)
		return s
	}, "input")
	if parses != 1 {
		t.Fatalf("prepare parsed %d times, want once", parses)
	}
	p.Errors().AddStaticError("caller mutation")
	if p.Errors().HasStaticError() {
		t.Fatal("caller changed prepared diagnostics")
	}
	for range 2 {
		result, err := p.RunWithHandler(store.NewMemTransaction(), nil, Options{})
		if err != nil || result.Errors.HasStaticError() {
			t.Fatalf("run failed: result=%v err=%v", result.Errors.StaticErrors(), err)
		}
	}
	if parses != 1 || runs != 2 {
		t.Fatalf("parses=%d runs=%d, want 1 and 2", parses, runs)
	}
}

func TestPreparedQueryUsesSelectedFormatAndHandlerOverride(t *testing.T) {
	p := PrepareQL(`[out:json];out;`)
	if p.Errors().HasStaticError() || p.OutputFormat() != output.FormatJSON {
		t.Fatalf("preparation failed: %v, format=%v", p.Errors().StaticErrors(), p.OutputFormat())
	}
	var json strings.Builder
	if _, err := p.Run(store.NewMemTransaction(), &json, Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(json.String(), "{\n") {
		t.Fatalf("selected JSON output is %q", json.String())
	}

	var xml strings.Builder
	if _, err := p.RunWithHandler(store.NewMemTransaction(), output.NewXML(&xml), Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(xml.String(), `<?xml version="1.0"`) {
		t.Fatalf("handler override output is %q", xml.String())
	}
}

// TestPreparedQueryDoesNotExposeParsedTree prevents a caller from changing
// the tree that later runs share. In particular, Result must never grow a
// Root field again.
func TestPreparedQueryDoesNotExposeParsedTree(t *testing.T) {
	p := PrepareQL(`out count;`)
	var b strings.Builder
	if _, err := p.Run(store.NewMemTransaction(), &b, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := reflect.TypeFor[Result]().FieldByName("Root"); ok {
		t.Fatal("prepared execution exposes its parsed root")
	}

	b.Reset()
	if _, err := p.Run(store.NewMemTransaction(), &b, Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), `<?xml version="1.0"`) {
		t.Fatalf("post-run prepared query did not execute: %q", b.String())
	}
}

func TestPreparedQueryConcurrentRunsKeepStatementStateLocal(t *testing.T) {
	p := PrepareQL(`[out:json];out count;`)
	if p.Errors().HasStaticError() {
		t.Fatalf("preparation failed: %v", p.Errors().StaticErrors())
	}

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			var b strings.Builder
			result, err := p.Run(store.NewMemTransaction(), &b, Options{})
			if err != nil || result.Errors.HasStaticError() || !strings.HasPrefix(b.String(), "{\n") {
				t.Errorf("concurrent run failed: err=%v errors=%v output=%q", err, result.Errors.StaticErrors(), b.String())
			}
		})
	}
	wg.Wait()
}

func TestPreparedQueryFailuresDoNotExecute(t *testing.T) {
	for _, p := range []*PreparedQuery{
		PrepareQL(`[out:csv];out;`),
		PrepareQL(`[timeout:0];out;`),
		PrepareXML(`<osm-script output="JSON"><print/></osm-script>`),
	} {
		if !p.Errors().HasStaticError() {
			t.Fatal("expected preparation failure")
		}
		var b strings.Builder
		result, err := p.Run(store.NewMemTransaction(), &b, Options{})
		if err != nil || result.Manager != nil || b.Len() != 0 {
			t.Fatalf("failed preparation ran: err=%v manager=%v output=%q", err, result.Manager, b.String())
		}
	}
}

func TestPreparedQueryFormatDefaultsAndExactNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    *PreparedQuery
		want output.Format
		bad  bool
	}{
		{"QL omitted", PrepareQL(`out;`), output.FormatXML, false},
		{"QL XML", PrepareQL(`[out:xml];out;`), output.FormatXML, false},
		{"XML omitted", PrepareXML(`<print/>`), output.FormatXML, false},
		{"XML XML", PrepareXML(`<osm-script output="xml"><print/></osm-script>`), output.FormatXML, false},
		{"QL empty", PrepareQL(`[out:];out;`), output.FormatXML, true},
		{"QL case", PrepareQL(`[out:JSON];out;`), output.FormatXML, true},
		{"XML empty", PrepareXML(`<osm-script output=""><print/></osm-script>`), output.FormatXML, true},
		{"XML case", PrepareXML(`<osm-script output="JSON"><print/></osm-script>`), output.FormatXML, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.p.OutputFormat() != tc.want || tc.p.Errors().HasStaticError() != tc.bad {
				t.Fatalf("format=%v errors=%v", tc.p.OutputFormat(), tc.p.Errors().StaticErrors())
			}
		})
	}
}
