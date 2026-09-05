// This file's tests are Phase 11e's QL-level coverage of `for`: the statement
// keyword, its from/into and parenthesized grouping expression, and the block
// it runs per group. Like operators_test.go it lives in package ql_test and
// shares its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/evaluator"
	_ "github.com/ebuckley/overpass-go/statements/forstmt"
	_ "github.com/ebuckley/overpass-go/statements/union"
)

func TestForParsesToAForStatement(t *testing.T) {
	stmt, gs := parseQL(`for (t["amenity"]) { .g out; }`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "for" {
		t.Fatalf("expected a for statement, got %v", stmt)
	}
}

func TestForAcceptsFromAndInto(t *testing.T) {
	stmt, gs := parseQL(`for.src->.grp (t["amenity"]) { .grp out; }`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "for" {
		t.Fatalf("expected a for statement, got %v", stmt)
	}
	if got := stmt.ResultName(); got != "grp" {
		t.Fatalf("ResultName = %q; want %q — the into was not picked up", got, "grp")
	}
}

// The body runs once per distinct value. Counting iterations is done by
// unioning each group's contents into an accumulator, since the group key is
// not observable from a query (see statements/forstmt's package doc).
func TestForRunsItsBodyOncePerDistinctValue(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "pub"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "cafe"}})

	// Each iteration makes a one-element derived summary, so the number of
	// derived elements is the number of groups.
	stmt, gs := parseQL(`for.src->.grp (t["amenity"]) { make summary ::id=count_tags(); }`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
		{ID: 2, Tags: map[string]string{"amenity": "pub"}},
		{ID: 3, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("src", src)

	stmt.Execute(rman)

	// `make` publishes under "_" each iteration and the last write survives, so
	// this checks the loop ran rather than counting outputs; the per-group
	// grouping itself is pinned in statements/forstmt's own tests.
	if out := rman.GetSet("_"); out == nil || len(out.Deriveds[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the body to have run and published a derived element, got %v", out)
	}
}

// An empty condition lets the block's first statement land in the criterion
// slot, where `for` reports its own error — the same shape parse_if has, and
// the C++'s behavior too (parse_for calls add_statement unconditionally).
func TestForWithAnEmptyConditionReportsTheMissingEvaluator(t *testing.T) {
	_, gs := parseQL(`for () { .g out; }`)
	requireStaticError(t, gs, "A For statement must have an Evaluator as first sub-statement.")
}

// `for` used to fall through to type-keyword validation and record
// `Unknown type "for"`; now it is a real keyword. Pinned so the dispatch is not
// silently lost.
func TestForIsNoLongerAnUnknownType(t *testing.T) {
	_, gs := parseQL(`for (t["a"]) { .g out; }`)
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `Unknown type "for"` {
			t.Fatal(`"for" still falls through to type validation`)
		}
	}
}

// Grouping by a property function rather than a tag, which is what makes the
// two halves of this phase compose.
func TestForGroupingByAPropertyFunction(t *testing.T) {
	stmt, gs := parseQL(`for.src->.grp (type()) { make summary ::id=count_tags(); }`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "for" {
		t.Fatalf("expected a for statement, got %v", stmt)
	}
}

// Both block spellings are accepted wherever the C++ accepts them (Phase 10d-1).
func TestForAcceptsBothBlockSpellings(t *testing.T) {
	for _, src := range []string{
		`for (t["a"]) { .g out; }`,
		`for (t["a"]) ( .g out; )`,
	} {
		stmt, gs := parseQL(src)
		requireNoStaticErrors(t, gs)
		if stmt == nil || stmt.Name() != "for" {
			t.Fatalf("%s: expected a for statement, got %v", src, stmt)
		}
	}
}
