// This file's tests are Phase 10d-1's coverage of the control-flow block
// grammar (blocks.go). Like parser_test.go it lives in package ql_test (see
// that file's header for why) and shares its helpers -- parseQL,
// requireNoStaticErrors, requireStaticError, nodeIDs.
package ql_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/statements/complete"
	_ "github.com/ebuckley/overpass-go/statements/difference"
	_ "github.com/ebuckley/overpass-go/statements/foreach"
	_ "github.com/ebuckley/overpass-go/statements/union"
)

// --- union ----------------------------------------------------------------

func TestUnionOfTwoQueries(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "pub"}})

	stmt, gs := parseQL(`(node[amenity=cafe];node[amenity=bar];);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "union" {
		t.Fatalf("expected a union statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 2 || !ids[1] || !ids[2] {
		t.Fatalf("expected nodes 1 and 2, got %+v", ids)
	}
}

// TestUnionAcceptsMoreThanTwoOperands covers collect_substatements_and_probe's
// trailing loop, which runs only for a union (a difference stops at two).
func TestUnionAcceptsMoreThanTwoOperands(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "pub"}})

	stmt, gs := parseQL(`(node[amenity=cafe];node[amenity=bar];node[amenity=pub];);`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 3 {
		t.Fatalf("expected all three nodes, got %+v", ids)
	}
}

func TestUnionWithInto(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})

	stmt, gs := parseQL(`(node[amenity=cafe];)->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	if got := rman.GetSet("result"); got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the union published under \"result\", got %+v", got)
	}
}

func TestEmptyUnion(t *testing.T) {
	stmt, gs := parseQL(`();`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "union" {
		t.Fatalf("expected an empty union to parse, got %v", stmt)
	}
}

// --- difference -----------------------------------------------------------

func TestDifferenceOfTwoQueries(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe", "name": "Foo"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})

	stmt, gs := parseQL(`(node[amenity=cafe]; - node[name=Foo];);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "difference" {
		t.Fatalf("expected the \"-\" probe to build a difference, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2 (cafe, not named Foo), got %+v", ids)
	}
}

func TestDifferenceWithThreeOperandsIsStaticError(t *testing.T) {
	_, gs := parseQL(`(node[amenity=cafe]; - node[name=Foo]; node[name=Bar];);`)
	requireStaticError(t, gs, "difference always requires two operands")
}

// --- foreach --------------------------------------------------------------

// TestForeachBindsOneElementPerIteration pins that the body sees a
// single-element set: ".picked" holds exactly one node after the loop, not
// the whole two-element input.
func TestForeachBindsOneElementPerIteration(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`foreach.a->.e{.e->.picked;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "foreach" {
		t.Fatalf("expected a foreach statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	input := datatypes.NewSet()
	input.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	rman.SwapSet("a", input)

	stmt.Execute(rman)

	picked := rman.GetSet("picked")
	if picked == nil || len(picked.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected exactly one node bound per iteration, got %+v", picked)
	}
}

// TestForeachAcceptsBothBlockSpellings covers collect_substatements' opener
// probe: "{...}" and "(...)" are interchangeable, and the closer is chosen
// from whichever opener was found.
func TestForeachAcceptsBothBlockSpellings(t *testing.T) {
	for _, src := range []string{`foreach.a{.a->.seen;}`, `foreach.a(.a->.seen;)`, `foreach.a{.a->.seen;};`} {
		stmt, gs := parseQL(src)
		requireNoStaticErrors(t, gs)
		if stmt == nil || stmt.Name() != "foreach" {
			t.Fatalf("%s: expected a foreach statement, got %v", src, stmt)
		}
	}
}

func TestBlockWithoutAnOpenerIsParseError(t *testing.T) {
	_, gs := parseQL(`foreach.a;`)
	requireParseError(t, gs, "'(' or '{' expected - ';' found.")
}

// --- complete -------------------------------------------------------------

func TestCompleteBlockRunsItsBody(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`complete.seed->.result{.seed;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "complete" {
		t.Fatalf("expected a complete statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	seed := datatypes.NewSet()
	seed.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 7}}
	rman.SwapSet("seed", seed)

	stmt.Execute(rman)

	if got := rman.GetSet("result"); got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the loop's accumulated result under \"result\", got %+v", got)
	}
}

// TestCompleteMaxnumIsThreadedThrough uses complete's own validation of the
// maxnum attribute as the observable proof that "(N)" reached it.
func TestCompleteMaxnumIsThreadedThrough(t *testing.T) {
	stmt, gs := parseQL(`complete(64){.a;}`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "complete" {
		t.Fatalf("expected a complete statement, got %v", stmt)
	}

	_, gsBad := parseQL(`complete(0){.a;}`)
	requireStaticError(t, gsBad, `Maximum loop number for complete must be an integer between "1" and "1048576".`)
}

// --- nesting --------------------------------------------------------------

func TestNestedBlocks(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`((node[amenity=cafe];);(node[amenity=bar];););`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 2 {
		t.Fatalf("expected both nodes through the nested unions, got %+v", ids)
	}
}

// TestNestingDepthLimit pins parse_statement's 1024-level ceiling -- and,
// just as importantly, that hitting it terminates. The C++'s own
// collect_substatements loops re-test only the closing token, so there they
// would spin forever on this input; every loop here breaks when a
// substatement call consumes nothing (see parseSubstatement).
func TestNestingDepthLimit(t *testing.T) {
	_, gs := parseQL(strings.Repeat("(", 600))
	requireStaticError(t, gs, "Nesting of statements is limited to 1023 levels")
}

// TestBlockAtEndOfInput covers the exhausted-input paths of both collectors:
// the opener probe finding nothing to open, and a body that never closes.
func TestBlockAtEndOfInput(t *testing.T) {
	_, gs := parseQL(`foreach.a`)
	requireParseError(t, gs, "'(' or '{' expected - '' found.")

	stmt, gs2 := parseQL(`(node[amenity=cafe];`)
	requireParseError(t, gs2, "';' expected - '' found.")
	if stmt == nil || stmt.Name() != "union" {
		t.Fatalf("expected an unterminated union to still yield a union statement, got %v", stmt)
	}
}

// TestIntegrationUnionOfFilteredQueries is 10d-1's end-to-end check: a union
// whose operands each combine a type keyword, a bracket filter and a
// criterion clause, published under a named set. (The `around` maker comes
// from criterion_makers_test.go's imports -- same test binary, same
// registry.)
func TestIntegrationUnionOfFilteredQueries(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.0, Lon: 7.0, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.0, Lon: 7.0, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 51.0, Lon: 7.0, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`(node[amenity=cafe](around:1000,50.0,7.0);node[amenity=bar];)->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	ids := nodeIDs(rman.GetSet("result").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 2 || !ids[1] || !ids[3] {
		t.Fatalf("expected the nearby cafe and the bar, got %+v", ids)
	}
}
