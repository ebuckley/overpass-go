// Package statements_test is a smoke test that every statement package
// registers with the shared statement.Factory cleanly when imported
// together — each statement's own package test only imports itself, so
// nothing else exercises the combined registry.
package statements_test

import (
	"testing"

	_ "overpass-go/evaluator"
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

	"overpass-go/diagnostics"
	"overpass-go/statement"
)

func TestAllLeafStatementsRegisterWithoutCollision(t *testing.T) {
	names := []string{
		"id-query", "bbox-query", "polygon-query", "around", "query", "has-kv",
		"union", "foreach", "for", "complete", "difference",
		"recurse", "item", "filter",
		"if", "else", "retro",
		"eval-literal", "eval-fixed", "tag-value",
		"eval-and", "eval-or", "eval-equal", "eval-not-equal",
		"eval-less", "eval-less-equal", "eval-greater", "eval-greater-equal",
		"eval-plus", "eval-minus", "eval-times", "eval-divided-by",
		"eval-not", "eval-negate", "eval-ternary",
		"eval-id", "eval-type", "eval-version", "eval-timestamp",
		"eval-changeset", "eval-uid", "eval-user", "eval-is-closed",
		"eval-lat", "eval-lon", "eval-is-tag", "eval-prop-count",
		"eval-number", "eval-is-number", "eval-suffix", "eval-abs",
		"eval-date", "eval-is-date",
		"eval-union", "eval-set", "eval-min", "eval-umax", "eval-sum",
		"eval-set-count", "eval-geom-concat",
		"eval-lrs-in", "eval-lrs-isect", "eval-lrs-union",
		"eval-lrs-max", "eval-lrs-min",
		"eval-geometry", "eval-length", "eval-point", "eval-linestring",
		"eval-polygon", "eval-center", "eval-trace", "eval-hull",
		"eval-generic", "eval-per-member", "eval-per-vertex", "eval-pos",
		"eval-membertype", "eval-ref", "eval-role", "eval-angle",
		"set-prop", "make", "convert",
		"make-area", "pivot", "map-to-area", "area-query", "coord-query",
		"newer", "changed", "user",
		"osm-script", "print",
	}
	attrsByName := map[string]map[string]string{
		"id-query":      {"type": "node", "ref": "1"},
		"bbox-query":    {"s": "0", "n": "1", "w": "0", "e": "1"},
		"polygon-query": {"bounds": "0 0 0 1 1 1 1 0"},
		"around":        {"radius": "10", "lat": "0", "lon": "0"},
		"query":         {"type": "node"},
		"has-kv":        {"k": "amenity"},
		"union":         {},
		"foreach":       {},
		"for":           {},
		"complete":      {},
		"difference":    {},
		"recurse":       {"type": "way-node"},
		"item":          {},
		"filter":        {},
		"if":            {},
		"else":          {},
		"retro":         {},
		"eval-literal":  {},
		"eval-fixed":    {},
		"tag-value":     {"k": "amenity"},
		// The operator evaluators all take no attributes.
		"eval-and":           {},
		"eval-or":            {},
		"eval-equal":         {},
		"eval-not-equal":     {},
		"eval-less":          {},
		"eval-less-equal":    {},
		"eval-greater":       {},
		"eval-greater-equal": {},
		"eval-plus":          {},
		"eval-minus":         {},
		"eval-times":         {},
		"eval-divided-by":    {},
		"eval-not":           {},
		"eval-negate":        {},
		"eval-ternary":       {},
		"eval-id":            {},
		"eval-type":          {},
		"eval-version":       {},
		"eval-timestamp":     {},
		"eval-changeset":     {},
		"eval-uid":           {},
		"eval-user":          {},
		"eval-is-closed":     {},
		"eval-lat":           {},
		"eval-lon":           {},
		"eval-is-tag":        {"k": "amenity"},
		"eval-prop-count":    {"type": "tags"},
		"eval-number":        {},
		"eval-is-number":     {},
		"eval-suffix":        {},
		"eval-abs":           {},
		"eval-date":          {},
		"eval-is-date":       {},
		// The aggregators take an optional "from"; count additionally takes
		// the type word it counts.
		"eval-union":       {},
		"eval-set":         {},
		"eval-min":         {},
		"eval-umax":        {},
		"eval-sum":         {},
		"eval-set-count":   {"type": "nodes"},
		"eval-geom-concat": {},
		"eval-lrs-in":      {},
		"eval-lrs-isect":   {},
		"eval-lrs-union":   {},
		"eval-lrs-max":     {},
		"eval-lrs-min":     {},
		// The geometry evaluators (Phase 16b). None of them takes an
		// attribute except gcat, whose "from" is optional.
		"eval-geometry":   {},
		"eval-length":     {},
		"eval-point":      {},
		"eval-linestring": {},
		"eval-polygon":    {},
		"eval-center":     {},
		"eval-trace":      {},
		"eval-hull":       {},
		// eval-generic (the "::" of a generic set-prop) and the per-member
		// evaluators (Phase 18). None of them takes an attribute.
		"eval-generic":    {},
		"eval-per-member": {},
		"eval-per-vertex": {},
		"eval-pos":        {},
		"eval-membertype": {},
		"eval-ref":        {},
		"eval-role":       {},
		"eval-angle":      {},
		"set-prop":        {"keytype": "id"},
		"make":            {"type": "sample"},
		"convert":         {"type": "sample"},
		"make-area":       {},
		"pivot":           {},
		"map-to-area":     {},
		"area-query":      {},
		"coord-query":     {"lat": "0", "lon": "0"},
		"newer":           {"than": "2020-01-01T00:00:00Z"},
		"changed":         {},
		"user":            {"type": "node", "uid": "1"},
		"osm-script":      {},
		"print":           {},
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
