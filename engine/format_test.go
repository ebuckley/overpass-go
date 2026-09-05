package engine_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
)

func TestRunQLHonorsJSONFormat(t *testing.T) {
	var b strings.Builder
	result, err := engine.RunQL(`[out:json];out;`, store.NewMemTransaction(), &b, engine.Options{})
	if err != nil || result.Errors.HasStaticError() {
		t.Fatalf("run failed: %v, %v", err, result.Errors.StaticErrors())
	}
	if !strings.HasPrefix(b.String(), "{\n  \"version\": 0.6") {
		t.Fatalf("JSON query wrote %q", b.String())
	}
}

func TestInvalidJSONPIsAnEncodingDiagnosticBeforeOutput(t *testing.T) {
	var b strings.Builder
	result, err := engine.RunQL(`[out:json];out;`, store.NewMemTransaction(), &b, engine.Options{JSONP: "bad()"})
	if err != nil || len(result.Errors.EncodingErrors()) != 1 || b.Len() != 0 {
		t.Fatalf("invalid JSONP: err=%v encoding=%v output=%q", err, result.Errors.EncodingErrors(), b.String())
	}
}

func TestRunXMLHonorsJSONFormatAndRejectsUnknown(t *testing.T) {
	var b strings.Builder
	result, err := engine.RunXML(`<osm-script output="json"><print/></osm-script>`, store.NewMemTransaction(), &b, engine.Options{})
	if err != nil || result.Errors.HasStaticError() || !strings.HasPrefix(b.String(), "{\n") {
		t.Fatalf("JSON XML run failed: %v %v %q", err, result.Errors.StaticErrors(), b.String())
	}
	b.Reset()
	result, err = engine.RunXML(`<osm-script output="csv"><print/></osm-script>`, store.NewMemTransaction(), &b, engine.Options{})
	if err != nil || !result.Errors.HasStaticError() || len(result.Errors.StaticErrors()) != 1 || result.Errors.StaticErrors()[0] != "Unknown output format: csv" || b.Len() != 0 {
		t.Fatalf("unknown XML format: err=%v errors=%v output=%q", err, result.Errors.StaticErrors(), b.String())
	}
}
