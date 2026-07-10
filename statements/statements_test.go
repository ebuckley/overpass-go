// Package statements_test is a smoke test that all four leaf statements
// register with the shared statement.Factory cleanly when imported
// together — each statement's own package test only imports itself, so
// nothing else exercises the combined registry.
package statements_test

import (
	"testing"

	_ "overpass-go/statements/around"
	_ "overpass-go/statements/bboxquery"
	_ "overpass-go/statements/idquery"
	_ "overpass-go/statements/polygonquery"
	_ "overpass-go/statements/query"

	"overpass-go/diagnostics"
	"overpass-go/statement"
)

func TestAllLeafStatementsRegisterWithoutCollision(t *testing.T) {
	names := []string{"id-query", "bbox-query", "polygon-query", "around", "query", "has-kv"}
	attrsByName := map[string]map[string]string{
		"id-query":      {"type": "node", "ref": "1"},
		"bbox-query":    {"s": "0", "n": "1", "w": "0", "e": "1"},
		"polygon-query": {"bounds": "0 0 0 1 1 1 1 0"},
		"around":        {"radius": "10", "lat": "0", "lon": "0"},
		"query":         {"type": "node"},
		"has-kv":        {"k": "amenity"},
	}
	for _, name := range names {
		gs := &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
		s := statement.Create(name, 1, attrsByName[name], gs)
		if s == nil {
			t.Fatalf("expected %q to be registered and constructible", name)
		}
		if gs.Errors.HasStaticError() {
			t.Fatalf("unexpected static errors constructing %q: %v", name, gs.Errors.StaticErrors())
		}
		if s.Name() != name {
			t.Fatalf("expected constructed statement's Name() to be %q, got %q", name, s.Name())
		}
	}
}
