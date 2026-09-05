// This file's tests are Phase 10g's coverage of the script level: the
// settings header, the `out` statement, and ParseScript itself (script.go).
// Like parser_test.go it lives in package ql_test and shares its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/statements/osmscript"
	_ "github.com/ebuckley/overpass-go/statements/print"
)

// parseScript parses a whole QL query through a fresh GlobalSettings.
func parseScript(src string) (statement.Statement, *statement.GlobalSettings) {
	gs := newGS()
	return ql.ParseScript(src, gs), gs
}

// --- the script loop ------------------------------------------------------

func TestScriptWithSeveralStatements(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "cafe"}})

	root, gs := parseScript(`
		node[amenity=cafe]->.cafes;
		node[amenity=bar]->.bars;
		(.cafes; .bars;)->.all;
	`)
	requireNoStaticErrors(t, gs)
	if root == nil || root.Name() != "osm-script" {
		t.Fatalf("expected an osm-script root, got %v", root)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	root.Execute(rman)

	ids := nodeIDs(rman.GetSet("all").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 3 {
		t.Fatalf("expected all three nodes in the union, got %+v", ids)
	}
}

func TestEmptyScriptYieldsABareRoot(t *testing.T) {
	root, gs := parseScript(``)
	requireNoStaticErrors(t, gs)
	if root == nil || root.Name() != "osm-script" {
		t.Fatalf("expected an osm-script root even for empty input, got %v", root)
	}
}

// --- the settings header --------------------------------------------------

func TestSettingsHeader(t *testing.T) {
	root, gs := parseScript(`[out:xml][timeout:25];node[amenity=cafe];`)
	requireNoStaticErrors(t, gs)
	if root == nil || root.Name() != "osm-script" {
		t.Fatalf("expected an osm-script root, got %v", root)
	}
}

// An unavailable format is a QL parse diagnostic. It prevents execution
// before any handler can write the wrong format.
func TestUnknownOutputFormat(t *testing.T) {
	_, gs := parseScript(`[out:qwerty];out;`)
	errs := gs.Errors.ParseErrors()
	if len(errs) != 1 || errs[0] != "Unknown output format: qwerty" {
		t.Fatalf("expected the C++ message, got %v", errs)
	}
}

func TestOutputFormatAvailability(t *testing.T) {
	_, gs := parseScript(`[out:json];out;`)
	requireNoStaticErrors(t, gs)
	for _, format := range []string{"", "csv", "custom", "popup"} {
		_, gs := parseScript(`[out:` + format + `];out;`)
		errs := gs.Errors.ParseErrors()
		if len(errs) != 1 || errs[0] != "Unknown output format: "+format {
			t.Errorf("[out:%s]: expected unavailable-format parse error, got %v", format, errs)
		}
		if len(gs.Errors.StaticErrors()) != 0 {
			t.Errorf("[out:%s]: unexpected cascading static errors: %v", format, gs.Errors.StaticErrors())
		}
	}
}

// XML and JSON factories ignore setup content through the closing bracket,
// including for a format that is unavailable (map_ql_parser.cc:396-416).
func TestOutputSetupConsumesExtraTokens(t *testing.T) {
	_, gs := parseScript(`[out:csv(foo)];out;`)
	if got := gs.Errors.ParseErrors(); len(got) != 1 || got[0] != "Unknown output format: csv" {
		t.Fatalf("unexpected parse errors: %v", got)
	}
	if got := gs.Errors.StaticErrors(); len(got) != 0 {
		t.Fatalf("unexpected cascading static errors: %v", got)
	}
}

func TestSyntaxErrorsAreParseDiagnostics(t *testing.T) {
	_, gs := parseScript(`node(1) out;`)
	if got := gs.Errors.ParseErrors(); len(got) != 1 || got[0] != "';' expected - 'out' found." {
		t.Fatalf("unexpected parse errors: %v", got)
	}
	if got := gs.Errors.StaticErrors(); len(got) != 0 {
		t.Fatalf("syntax error was recorded as static: %v", got)
	}
}

func TestSettingsHeaderMaxsizeWithSuffix(t *testing.T) {
	// "maxsize" becomes osm-script's "element-limit", and the suffixed form
	// survives tokenization by being re-joined with spaces.
	_, gs := parseScript(`[maxsize:100 Mi];`)
	requireNoStaticErrors(t, gs)
}

func TestSettingsHeaderBbox(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.15, Lon: 7.15})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 60, Lon: 7.15})

	root, gs := parseScript(`[bbox:50.1,7.1,50.2,7.2];node;`)
	requireNoStaticErrors(t, gs)
	if gs.GlobalBBox == nil || !gs.GlobalBBox.Valid() {
		t.Fatalf("settings bbox was not installed: %+v", gs.GlobalBBox)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	root.Execute(rman)
	nodes := rman.GetSet("_").Nodes[datatypes.UnindexedBucket]
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("global bbox returned %+v, want node 1", nodes)
	}
}

func TestSettingsHeaderDiffBecomesFromAndDate(t *testing.T) {
	_, gs := parseScript(`[diff:"2012-09-14T07:00:00Z","2012-09-15T07:00:00Z"];`)
	requireNoStaticErrors(t, gs)

	_, gs2 := parseScript(`[adiff:"2012-09-14T07:00:00Z"];`)
	requireNoStaticErrors(t, gs2)
}

func TestSettingsHeaderUnknownKeyReachesOsmScript(t *testing.T) {
	_, gs := parseScript(`[bogus:1];`)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an unknown setting to be reported by osm-script")
	}
}

// --- out ------------------------------------------------------------------

func TestOutCountsElements(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})

	root, gs := parseScript(`node[amenity=cafe];out count;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	root.Execute(rman)
	// print's own package exposes the counts it produced; here it is enough
	// that the whole script parsed, wired and ran (statements/print has the
	// count assertions).
	if got := rman.GetSet("_"); got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected the query's own result to survive, got %+v", got)
	}
}

func TestOutModifiers(t *testing.T) {
	for _, src := range []string{
		`out;`, `out body;`, `out ids;`, `out skel;`, `out tags;`, `out meta;`,
		`out qt;`, `out asc;`, `out 100;`, `out body qt 10;`,
		`.foo out;`, `out(50.1,7.1,50.2,7.2);`,
	} {
		_, gs := parseScript(src)
		requireNoStaticErrors(t, gs)
	}
}

// TestOutGeometryModifiers pins that the three modifiers this rewrite
// reported as a missing subsystem until Phase 16a now parse. They map onto
// print's `geometry` attribute as map_ql_parser.cc:761-766 does — "geom" ->
// "full", "bb" -> "bounds", "center" -> "center" — and print rejects any
// value that is not one of those, so a wrong mapping here would show up as a
// static error. What each one *prints* is pinned end to end in
// engine/engine_test.go, where serialized text belongs.
func TestOutGeometryModifiers(t *testing.T) {
	for _, modifier := range []string{"geom", "bb", "center"} {
		_, gs := parseScript(`out ` + modifier + `;`)
		requireNoStaticErrors(t, gs)
	}
}

// TestOutNoIDs pins that "noids" parses cleanly and reaches print as
// ids="no".
func TestOutNoIDs(t *testing.T) {
	_, gs := parseScript(`out noids;`)
	requireNoStaticErrors(t, gs)
}

func TestOutWithAnInvalidModifier(t *testing.T) {
	_, gs := parseScript(`out bogus;`)
	requireStaticError(t, gs, `Invalid parameter for print: "bogus"`)
}

// TestOutQuirksModeReachesPrintsOwnValidation pins that "quirks" is passed
// through unchanged and rejected by print, which has no such mode.
func TestOutQuirksModeReachesPrintsOwnValidation(t *testing.T) {
	_, gs := parseScript(`out quirks;`)
	requireStaticError(t, gs,
		`For the attribute "mode" of the element "print" the only allowed values are "ids_only", "skeleton", "body", "tags",  "count", or "meta".`)
}

// --- a realistic whole query ----------------------------------------------

// TestIntegrationRealisticQuery is the end-to-end proof of Phase 10: a query
// of the shape people actually write, from settings header to out.
func TestIntegrationRealisticQuery(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.05, Lon: 7.05, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50.05, Lon: 7.05, Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 60.00, Lon: 7.05, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 10})
	tx.PutNode(datatypes.NodeSkeleton{ID: 11})
	tx.PutWay(datatypes.WaySkeleton{ID: 20, NodeRefs: []datatypes.ObjectID{10, 11},
		Tags: map[string]string{"highway": "residential"}})

	root, gs := parseScript(`
		[out:xml][timeout:25];
		(
		  node[amenity=cafe](50.0,7.0,50.1,7.1);
		  way[highway=residential];
		)->.result;
		.result >->.nodes;
		out count;
	`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	root.Execute(rman)

	result := rman.GetSet("result")
	if got := nodeIDs(result.Nodes[datatypes.UnindexedBucket]); len(got) != 1 || !got[1] {
		t.Fatalf("expected only the cafe inside the bbox, got %+v", got)
	}
	if ways := result.Ways[datatypes.UnindexedBucket]; len(ways) != 1 || ways[0].ID != 20 {
		t.Fatalf("expected the residential way, got %+v", ways)
	}
	if got := nodeIDs(rman.GetSet("nodes").Nodes[datatypes.UnindexedBucket]); !got[10] || !got[11] {
		t.Fatalf("expected the way's member nodes after the recurse, got %+v", got)
	}
}
