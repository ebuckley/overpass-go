// This file's tests are Phase 14's QL-level coverage: the aggregator call
// forms and the "." branch of createEvaluator that the `setname.func(...)`
// form needs. Like properties_test.go it lives in package ql_test and shares
// its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/evaluator"
	_ "github.com/ebuckley/overpass-go/statements/filter"
)

// twoNodes is two nodes with different "ref" tags, which is enough to tell
// each aggregator apart from the others.
func twoNodes() *store.MemTransaction {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"ref": "7"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"ref": "9"}})
	return tx
}

// aggregated is the set the tests below aggregate over, published as "a"
// (and, where the input set is left out, as "_").
func aggregated() *datatypes.Set {
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"ref": "7"}},
		{ID: 2, Tags: map[string]string{"ref": "9"}},
	}
	return set
}

// TestAggregatorsFromQL runs each aggregator inside a filter, where the
// aggregate is a constant and the comparison decides which nodes survive. The
// aggregated set is "a", published before the query runs.
func TestAggregatorsFromQL(t *testing.T) {
	cases := []struct {
		expr string
		want int
		why  string
	}{
		{`a.min(t["ref"]) == "7"`, 2, "min over the set"},
		{`a.max(t["ref"]) == "9"`, 2, "max over the set"},
		{`a.sum(t["ref"]) == "16"`, 2, "sum over the set"},
		{`a.set(t["ref"]) == "7;9"`, 2, "set() joins the distinct values"},
		{`a.u(t["ref"]) == "< multiple values found >"`, 2, "u() disagrees with itself"},
		{`a.count(nodes) == "2"`, 2, "count() of a type word"},
		// The aggregate is the same for every element, so a comparison that
		// fails keeps nothing at all.
		{`a.min(t["ref"]) == "9"`, 0, "an aggregate is a constant, not a per-element value"},
	}

	for _, c := range cases {
		tx := twoNodes()
		ids := execQL(t, tx, `node(if: `+c.expr+`);`, map[string]*datatypes.Set{"a": aggregated()})
		if len(ids) != c.want {
			t.Errorf("%s: got %d nodes, want %d (%s)", c.expr, len(ids), c.want, c.why)
		}
	}
}

// The input set may be left out, and is then "_".
func TestAggregatorWithoutAnInputSet(t *testing.T) {
	tx := twoNodes()
	ids := execQL(t, tx, `node(if: count(nodes) == "2");`, map[string]*datatypes.Set{"_": aggregated()})
	if len(ids) != 2 {
		t.Errorf("count(nodes) over the default set kept %d nodes, want 2", len(ids))
	}
}

// An aggregator over a set that no statement published is not an error. It
// gives "", which no comparison against a value matches.
func TestAggregatorOverAnUnpublishedSetFromQL(t *testing.T) {
	tx := twoNodes()
	stmt, gs := parseQL(`node(if: nowhere.min(t["ref"]) == "");`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	if got := len(rman.GetSet("_").Nodes[datatypes.UnindexedBucket]); got != 2 {
		t.Errorf("nowhere.min(...) == \"\" kept %d nodes, want 2", got)
	}
}

func TestAggregatorParseErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{`node(if: min());`, "min(...) needs an argument"},
		{`node(if: a.min());`, "min(...) needs an argument"},
		{`node(if: count());`, "count(...) must have one or more arguments"},
		{`node(if: count(bogus));`, `"count" accepts only one of "nodes", "ways", "relations",` +
			` "deriveds", "nwr", "nw", "wr", or "nr" as type argument.`},
		{`node(if: a.count(bogus));`, `"count" accepts only one of "nodes", "ways", "relations",` +
			` "deriveds", "nwr", "nw", "wr", or "nr" as type argument.`},
		// The "." branch reports an unknown function name the same way the
		// bare call form does.
		{`node(if: a.nope(1));`, `Function "nope" not known`},
	}

	for _, c := range cases {
		_, gs := parseQL(c.src)
		requireStaticError(t, gs, c.want)
	}
}
