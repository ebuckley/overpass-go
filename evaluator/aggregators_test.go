package evaluator

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

// setOf publishes one named set of nodes, each carrying a "k" tag with the
// given value, and returns the Manager it lives in. A node with an empty value
// carries no tag at all, which is how a tag lookup returns "" for it.
func setOf(gs *statement.GlobalSettings, name string, values ...string) *resource.Manager {
	rman := newRman(gs)
	set := datatypes.NewSet()
	for i, v := range values {
		n := datatypes.NodeSkeleton{ID: datatypes.ObjectID(i + 1)}
		if v != "" {
			n.Tags = map[string]string{"k": v}
		}
		set.Nodes[datatypes.UnindexedBucket] = append(set.Nodes[datatypes.UnindexedBucket], n)
	}
	rman.SwapSet(name, set)
	return rman
}

// aggregate builds one aggregator over the named set with a tag lookup of "k"
// as its child, and evaluates it.
func aggregate(t *testing.T, name, from string, values ...string) string {
	t.Helper()
	gs := newGS()
	rman := setOf(gs, "_", values...)

	attrs := map[string]string{}
	if from != "" {
		attrs["from"] = from
	}
	s := statement.Create(name, 1, attrs, gs)
	if s == nil {
		t.Fatalf("statement.Create(%q) returned nil", name)
	}
	s.AddStatement(statement.Create("tag-value", 1, map[string]string{"k": "k"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors building %s: %v", name, gs.Errors.StaticErrors())
	}
	return s.(Evaluator).EvalString(rman, nil)
}

func TestUnionAggregator(t *testing.T) {
	cases := []struct {
		values []string
		want   string
	}{
		{nil, ""},
		{[]string{"a"}, "a"},
		{[]string{"a", "a", "a"}, "a"},
		{[]string{"a", "b"}, "< multiple values found >"},
		// "" is not a value: an element without the tag does not disagree
		// with the elements that have it.
		{[]string{"", "a", ""}, "a"},
	}
	for _, c := range cases {
		if got := aggregate(t, "eval-union", "", c.values...); got != c.want {
			t.Errorf("u() over %q = %q; want %q", c.values, got, c.want)
		}
	}
}

func TestSetAggregator(t *testing.T) {
	cases := []struct {
		values []string
		want   string
	}{
		{nil, ""},
		{[]string{"a"}, "a"},
		// Distinct, sorted, and semicolon-joined -- the C++ collects into a
		// std::set, so neither the input order nor the repetition survives.
		{[]string{"b", "a", "b"}, "a;b"},
		{[]string{"", "b", ""}, "b"},
	}
	for _, c := range cases {
		if got := aggregate(t, "eval-set", "", c.values...); got != c.want {
			t.Errorf("set() over %q = %q; want %q", c.values, got, c.want)
		}
	}
}

// TestMinMaxTypeLadder pins the graceful degradation of aggregators.h:36. The
// three folds run in parallel, so a value that breaks the integer fold still
// leaves a complete double fold behind it, and a value that breaks that leaves
// a complete string fold.
func TestMinMaxTypeLadder(t *testing.T) {
	cases := []struct {
		values           []string
		wantMin, wantMax string
		what             string
	}{
		{nil, "", "", "an empty set has no value of any type"},
		{[]string{"3", "1", "2"}, "1", "3", "all integers"},
		{[]string{"1", "3.5"}, "1", "3.5", "one non-integer demotes the fold to double"},
		{[]string{"3.5", "1"}, "1", "3.5", "and the demotion does not depend on the order"},
		{[]string{"b", "a"}, "a", "b", "no numbers at all leaves the string fold"},
		// The string fold compares "10" and "a" as text, which is why the
		// minimum of a number and a word can be the number.
		{[]string{"10", "a"}, "10", "a", "one non-number demotes the whole fold to string"},
		{[]string{"", "5", ""}, "5", "5", "an element without the tag is skipped"},
		// "NaN" parses as a double, and loses both comparisons, so the
		// running result stands rather than being replaced by it.
		{[]string{"1", "NaN", "2"}, "1", "2", "a NaN neither wins nor poisons the fold"},
	}
	for _, c := range cases {
		if got := aggregate(t, "eval-min", "", c.values...); got != c.wantMin {
			t.Errorf("min() over %q = %q; want %q (%s)", c.values, got, c.wantMin, c.what)
		}
		if got := aggregate(t, "eval-umax", "", c.values...); got != c.wantMax {
			t.Errorf("max() over %q = %q; want %q (%s)", c.values, got, c.wantMax, c.what)
		}
	}
}

// TestSumAggregator pins the two ways sum differs from min and max: it starts
// on the integer rung rather than on "no type yet", so an empty set sums to 0
// rather than to ""; and it has no string rung, so one non-number makes the
// whole sum NaN.
func TestSumAggregator(t *testing.T) {
	cases := []struct {
		values []string
		want   string
	}{
		{nil, "0"},
		{[]string{"1", "2"}, "3"},
		{[]string{"1", "2.5"}, "3.5"},
		{[]string{"1", "x"}, "NaN"},
		// An element without the tag contributes "" here, which is not a
		// number either.
		{[]string{"1", ""}, "NaN"},
	}
	for _, c := range cases {
		if got := aggregate(t, "eval-sum", "", c.values...); got != c.want {
			t.Errorf("sum() over %q = %q; want %q", c.values, got, c.want)
		}
	}
}

// TestAggregatorReadsItsOwnSet checks the "from" attribute, and with it the
// fact that an aggregator ignores the element it was evaluated against: the
// context passed in below names an element that is in no set at all.
func TestAggregatorReadsItsOwnSet(t *testing.T) {
	gs := newGS()
	rman := setOf(gs, "a", "5", "9")

	s := statement.Create("eval-min", 1, map[string]string{"from": "a"}, gs)
	s.AddStatement(statement.Create("tag-value", 1, map[string]string{"k": "k"}, gs), "")

	stranger := datatypes.NodeSkeleton{ID: 99, Tags: map[string]string{"k": "1"}}
	if got := s.(Evaluator).EvalString(rman, NodeContext(0, &stranger)); got != "5" {
		t.Errorf("a.min(t[k]) = %q; want %q", got, "5")
	}
}

// A set that was never published is not an error: the C++ returns a null task,
// which reads as "" wherever it is held.
func TestAggregatorOverAMissingSetIsEmpty(t *testing.T) {
	if got := aggregate(t, "eval-min", "nowhere", "5"); got != "" {
		t.Errorf("nowhere.min(t[k]) = %q; want empty", got)
	}
}

// An aggregator with no child evaluator is the same nothing.
func TestAggregatorWithoutAChildIsEmpty(t *testing.T) {
	gs := newGS()
	rman := setOf(gs, "_", "5")
	s := statement.Create("eval-min", 1, nil, gs)
	if got := s.(Evaluator).EvalString(rman, nil); got != "" {
		t.Errorf("min() with no argument = %q; want empty", got)
	}
}

func TestAggregatorRefusesASecondChild(t *testing.T) {
	gs := newGS()
	s := statement.Create("eval-min", 1, nil, gs)
	s.AddStatement(statement.Create("eval-id", 1, nil, gs), "")
	s.AddStatement(statement.Create("eval-id", 1, nil, gs), "")

	// The C++'s own wording, ungrammatical singular/plural and all.
	want := "eval-min must have exactly one evaluator substatements."
	if errs := gs.Errors.StaticErrors(); len(errs) != 1 || errs[0] != want {
		t.Errorf("static errors = %v; want exactly %q", errs, want)
	}
}

func TestAggregatorRefusesANonEvaluatorChild(t *testing.T) {
	gs := newGS()
	s := statement.Create("eval-min", 1, nil, gs)
	s.AddStatement(&fakeNonEvaluator{}, "")

	want := `Element "fake-non-evaluator" cannot be subelement of element "eval-min".`
	if errs := gs.Errors.StaticErrors(); len(errs) != 1 || errs[0] != want {
		t.Errorf("static errors = %v; want exactly %q", errs, want)
	}
}

// ---------------------------------------------------------------------
// count(...)
// ---------------------------------------------------------------------

// countingSet is one element of every kind, so that each type word can be told
// apart from every other.
func countingSet(gs *statement.GlobalSettings) *resource.Manager {
	rman := newRman(gs)
	set := datatypes.NewSet()
	b := datatypes.UnindexedBucket
	set.Nodes[b] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	set.Ways[b] = []datatypes.WaySkeleton{{ID: 3}}
	set.Relations[b] = []datatypes.RelationSkeleton{{ID: 4}, {ID: 5}, {ID: 6}}
	set.Areas[b] = []datatypes.Area{{ID: 7}}
	set.Deriveds[b] = []datatypes.Derived{{Type: "stat", ID: 8}}
	rman.SwapSet("_", set)
	return rman
}

func TestSetCount(t *testing.T) {
	gs := newGS()
	rman := countingSet(gs)

	cases := []struct {
		typ, want string
	}{
		{"nodes", "2"},
		{"ways", "1"},
		{"relations", "3"},
		// "deriveds" counts the areas too, which is the C++'s own grouping.
		{"deriveds", "2"},
		{"nwr", "6"},
		{"nw", "3"},
		{"wr", "4"},
		{"nr", "5"},
	}
	for _, c := range cases {
		s := statement.Create("eval-set-count", 1, map[string]string{"type": c.typ}, gs)
		if gs.Errors.HasStaticError() {
			t.Fatalf("unexpected static errors for count(%s): %v", c.typ, gs.Errors.StaticErrors())
		}
		if got := s.(Evaluator).EvalString(rman, nil); got != c.want {
			t.Errorf("count(%s) = %q; want %q", c.typ, got, c.want)
		}
	}
}

func TestSetCountOverAMissingSetIsZero(t *testing.T) {
	gs := newGS()
	rman := countingSet(gs)
	s := statement.Create("eval-set-count", 1, map[string]string{"from": "nowhere", "type": "nodes"}, gs)
	if got := s.(Evaluator).EvalString(rman, nil); got != "0" {
		t.Errorf("nowhere.count(nodes) = %q; want %q", got, "0")
	}
}

func TestSetCountRejectsAnUnknownType(t *testing.T) {
	gs := newGS()
	statement.Create("eval-set-count", 1, map[string]string{"type": "node"}, gs)

	want := `For the attribute "type" of the element "eval-set-count" the only allowed values are ` +
		`"nodes", "ways", "relations", "deriveds", "nwr", "nw", "wr", or "nr" strings.`
	if errs := gs.Errors.StaticErrors(); len(errs) != 1 || errs[0] != want {
		t.Errorf("static errors = %v; want exactly %q", errs, want)
	}
}

// TestAggregatorVisitsEveryContainer pins the container list of
// aggregators.cc:95-102. The attic containers are in it, and are filled here by
// hand: no statement in this rewrite writes one (there is no version history),
// but an aggregator that skipped them would be wrong the day one does.
func TestAggregatorVisitsEveryContainer(t *testing.T) {
	gs := newGS()
	rman := newRman(gs)
	set := datatypes.NewSet()
	b := datatypes.UnindexedBucket
	set.Nodes[b] = []datatypes.NodeSkeleton{{ID: 1}}
	set.AtticNodes[b] = []datatypes.NodeSkeleton{{ID: 2}}
	set.Ways[b] = []datatypes.WaySkeleton{{ID: 3}}
	set.AtticWays[b] = []datatypes.WaySkeleton{{ID: 4}}
	set.Relations[b] = []datatypes.RelationSkeleton{{ID: 5}}
	set.AtticRelations[b] = []datatypes.RelationSkeleton{{ID: 6}}
	set.Areas[b] = []datatypes.Area{{ID: 7}}
	set.Deriveds[b] = []datatypes.Derived{{Type: "stat", ID: 8}}
	rman.SwapSet("_", set)

	s := statement.Create("eval-sum", 1, nil, gs)
	s.AddStatement(statement.Create("eval-id", 1, nil, gs), "")
	if got := s.(Evaluator).EvalString(rman, nil); got != "36" {
		t.Errorf("sum(id()) over one element of every kind = %q; want %q", got, "36")
	}
}
