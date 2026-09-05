// This file's tests are Phase 11d's end-to-end coverage of the `(if: ...)`
// query filter: QL text through the criterion registry, the evaluator-
// expression parser, filter's own constraint, and query's filter pipeline,
// executed against a fixture store. Like criterion_makers_test.go it lives in
// package ql_test and shares its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/evaluator"
	_ "github.com/ebuckley/overpass-go/statements/filter"
)

func TestIfFilterSelectsByTagComparison(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe", "name": "Alpha"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe", "name": "Beta"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "pub", "name": "Alpha"}})

	ids := execQL(t, tx, `node[amenity=cafe](if: t["name"] == "Alpha");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (cafe named Alpha), got %+v", ids)
	}
}

// The filter is evaluated per element, so a comparison between two of the same
// element's own tags works — something no has-kv clause can express.
func TestIfFilterComparesTwoTagsOfTheSameElement(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "X", "alt_name": "X"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": "X", "alt_name": "Y"}})

	ids := execQL(t, tx, `node(if: t["name"] == t["alt_name"]);`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (matching names), got %+v", ids)
	}
}

// The numeric coercion ladder is the reason this filter is worth having: a
// lanes>2 test has to compare numbers, and "10" is not lexically greater
// than "2".
func TestIfFilterComparesNumericTagsNumerically(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"lanes": "10"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"lanes": "2"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"lanes": "3"}})

	ids := execQL(t, tx, `node(if: t["lanes"] > "2");`, nil)
	if len(ids) != 2 || !ids[1] || !ids[3] {
		t.Fatalf("expected nodes 1 and 3 (lanes 10 and 3), got %+v", ids)
	}
}

// A bare expression with no comparison keeps whatever is truthy, which is how
// "has a non-empty tag" is written.
func TestIfFilterWithABareTagValueTestsPresence(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "Somewhere"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": ""}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3})

	ids := execQL(t, tx, `node(if: t["name"]);`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (non-empty name), got %+v", ids)
	}
}

func TestIfFilterCombinesWithBooleanOperators(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe", "wifi": "yes"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe", "wifi": "no"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar", "wifi": "yes"}})

	ids := execQL(t, tx, `node(if: t["amenity"] == "cafe" && t["wifi"] == "yes");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1, got %+v", ids)
	}

	ids = execQL(t, tx, `node(if: t["amenity"] == "bar" || t["wifi"] == "no");`, nil)
	if len(ids) != 2 || !ids[2] || !ids[3] {
		t.Fatalf("expected nodes 2 and 3, got %+v", ids)
	}
}

func TestIfFilterWithNegation(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "pub"}})

	ids := execQL(t, tx, `node(if: !(t["amenity"] == "cafe"));`, nil)
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2, got %+v", ids)
	}
}

// The maker's second shape: an expression whose root operator binds looser than
// ":" (here "?", priority 3) makes the subtree root the operator rather than the
// ":", so the criterion has to come from the spliced-copy branch.
func TestIfFilterWithATernaryTakesTheSplicedBranch(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe", "wifi": "yes"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe", "wifi": "no"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "pub"}})

	// "a cafe must have wifi; anything else passes".
	ids := execQL(t, tx, `node(if: t["amenity"] == "cafe" ? t["wifi"] == "yes" : "1");`, nil)
	if len(ids) != 2 || !ids[1] || !ids[3] {
		t.Fatalf("expected nodes 1 and 3, got %+v", ids)
	}
}

func TestIfFilterAppliesToWaysAndRelations(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1, Tags: map[string]string{"highway": "primary"}})
	tx.PutWay(datatypes.WaySkeleton{ID: 2, Tags: map[string]string{"highway": "service"}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 3, Tags: map[string]string{"highway": "primary"}})

	stmt, gs := parseQL(`way(if: t["highway"] == "primary");`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	ways := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 1 {
		t.Fatalf("expected only way 1, got %+v", ways)
	}
}

// A filter cannot stand alone (filter.h:69's can_standalone), so even for a
// single clause the parser must wrap it in a query rather than emitting the
// filter as the whole statement.
func TestIfFilterIsAlwaysWrappedInAQuery(t *testing.T) {
	stmt, gs := parseQL(`node(if: t["name"] == "X");`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected the filter to be wrapped in a query, got %v", stmt)
	}
}

func TestIfFilterWithAnUnparseableExpressionReportsIt(t *testing.T) {
	// A bare word is not a literal in an evaluator position.
	_, gs := parseQL(`node(if: t["name"] == X);`)
	requireStaticError(t, gs, `Put quotation marks around "X" if it should be a constant and not a tag evaluation.`)
}

// Two filters in one query are legal, and AND together — the C++ doc comment in
// filter.h notes it is pointless but possible.
func TestTwoIfFiltersAndTogether(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"a": "1", "b": "1"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"a": "1", "b": "2"}})

	ids := execQL(t, tx, `node(if: t["a"] == "1")(if: t["b"] == "1");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1, got %+v", ids)
	}
}

// The filter runs alongside the other constraint kinds rather than instead of
// them, which is what makes it useful in a real query.
func TestIfFilterCombinesWithABboxAndATagClause(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.5, Lon: 7.5,
		Tags: map[string]string{"amenity": "cafe", "lanes": "3"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50.5, Lon: 7.5,
		Tags: map[string]string{"amenity": "cafe", "lanes": "1"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 10.0, Lon: 10.0,
		Tags: map[string]string{"amenity": "cafe", "lanes": "3"}})

	ids := execQL(t, tx, `node[amenity=cafe](50,7,51,8)(if: t["lanes"] > "2");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (in bbox, cafe, lanes>2), got %+v", ids)
	}
}
