// These tests cover what print gained when the output layer landed: it now
// serializes rather than only counting. They live in a file of their own so
// print_test.go stays what it was — attribute validation and LastCounts.
package print

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
)

// run executes a print statement built from attrs against a Manager holding
// set under the name "_", and returns what was serialized.
func run(t *testing.T, attrs map[string]string, set *datatypes.Set) string {
	t.Helper()
	gs := newGS()
	stmt := New(1, attrs, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	var b strings.Builder
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SetOutputHandler(output.NewXML(&b))
	if set != nil {
		rman.SwapSet("_", set)
	}
	stmt.Execute(rman)
	return b.String()
}

// setWith builds a Set holding the given nodes under one index bucket.
func setWith(nodes ...datatypes.NodeSkeleton) *datatypes.Set {
	s := datatypes.NewSet()
	s.Nodes[datatypes.UnindexedBucket] = nodes
	return s
}

func TestExecuteSerializesTheInputSet(t *testing.T) {
	got := run(t, map[string]string{"mode": "ids_only"},
		setWith(datatypes.NodeSkeleton{ID: 1}, datatypes.NodeSkeleton{ID: 2}))
	want := "  <node id=\"1\"/>\n  <node id=\"2\"/>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestOrderIsByIDAcrossIndexBuckets pins collect_items_by_id: elements are
// gathered from every bucket and then sorted by id alone. Without the sort
// this test would be flaky rather than wrong, because Go randomizes map
// iteration order — which is exactly why it matters here and not in the C++.
func TestOrderIsByIDAcrossIndexBuckets(t *testing.T) {
	set := datatypes.NewSet()
	set.Nodes[datatypes.Index(7)] = []datatypes.NodeSkeleton{{ID: 30}, {ID: 10}}
	set.Nodes[datatypes.Index(2)] = []datatypes.NodeSkeleton{{ID: 20}}
	set.Nodes[datatypes.Index(9)] = []datatypes.NodeSkeleton{{ID: 5}}

	// Repeat, so a run that happened to hash favorably cannot pass by luck.
	for i := 0; i < 20; i++ {
		got := run(t, map[string]string{"mode": "ids_only"}, set)
		want := "  <node id=\"5\"/>\n  <node id=\"10\"/>\n  <node id=\"20\"/>\n  <node id=\"30\"/>\n"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

// TestContainerOrder pins nodes, then ways, then relations, then areas, then
// deriveds — the order print.cc's execute calls its per-container helpers in,
// independent of the ids involved.
func TestContainerOrder(t *testing.T) {
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 90}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 50}}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 10}}
	set.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 5}}
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{Type: "thing", ID: 1}}

	got := run(t, map[string]string{"mode": "ids_only"}, set)
	want := "  <node id=\"90\"/>\n  <way id=\"50\"/>\n  <relation id=\"10\"/>\n" +
		"  <area id=\"5\"/>\n  <thing id=\"1\"/>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestAreasArePrintedAsDerivedStructures pins print.cc:318-323, where an
// area goes through the Derived_Skeleton printer under the fixed type name
// "area" rather than having a printer of its own.
func TestAreasArePrintedAsDerivedStructures(t *testing.T) {
	set := datatypes.NewSet()
	set.Areas[datatypes.UnindexedBucket] = []datatypes.Area{
		{ID: 2400000001, Tags: map[string]string{"name": "Zone"}},
	}
	got := run(t, map[string]string{"mode": "body"}, set)
	want := "  <area id=\"2400000001\">\n    <tag k=\"name\" v=\"Zone\"/>\n  </area>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// --- limit ----------------------------------------------------------------

func TestLimitCapsTheOutput(t *testing.T) {
	set := setWith(datatypes.NodeSkeleton{ID: 1}, datatypes.NodeSkeleton{ID: 2},
		datatypes.NodeSkeleton{ID: 3})
	got := run(t, map[string]string{"mode": "ids_only", "limit": "2"}, set)
	if got != "  <node id=\"1\"/>\n  <node id=\"2\"/>\n" {
		t.Errorf("got %q", got)
	}
}

// TestLimitIsSharedAcrossContainers pins that one counter runs through every
// container, so a limit reached among the nodes stops the ways too — the
// consequence of print.cc passing element_count by reference to each
// per-container call.
func TestLimitIsSharedAcrossContainers(t *testing.T) {
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 3}}

	got := run(t, map[string]string{"mode": "ids_only", "limit": "2"}, set)
	if strings.Contains(got, "<way") {
		t.Errorf("the shared limit should have stopped before the ways: %q", got)
	}
}

// TestLimitZeroPrintsNothingButNoLimitPrintsEverything pins that an explicit
// limit of 0 stays distinguishable from an absent limit, which the C++ gets
// for free by defaulting the field to uint32's maximum.
func TestLimitZeroPrintsNothingButNoLimitPrintsEverything(t *testing.T) {
	set := setWith(datatypes.NodeSkeleton{ID: 1})

	if got := run(t, map[string]string{"mode": "ids_only", "limit": "0"}, set); got != "" {
		t.Errorf("limit=0 should print nothing, got %q", got)
	}
	if got := run(t, map[string]string{"mode": "ids_only"}, set); got == "" {
		t.Error("no limit at all should print everything")
	}
}

// --- modes ----------------------------------------------------------------

func TestModeBitmasks(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Lat: 1.5, Lon: 2.5,
		Tags: map[string]string{"k": "v"}, Version: 2, Timestamp: 1500000000, User: "u"}

	for _, tc := range []struct{ mode, want string }{
		{"ids_only", "  <node id=\"1\"/>\n"},
		{"skeleton", "  <node id=\"1\" lat=\"1.5000000\" lon=\"2.5000000\"/>\n"},
		{"tags", "  <node id=\"1\">\n    <tag k=\"k\" v=\"v\"/>\n  </node>\n"},
		{"body", "  <node id=\"1\" lat=\"1.5000000\" lon=\"2.5000000\">\n" +
			"    <tag k=\"k\" v=\"v\"/>\n  </node>\n"},
		{"meta", "  <node id=\"1\" lat=\"1.5000000\" lon=\"2.5000000\"" +
			" version=\"2\" timestamp=\"2017-07-14T02:40:00Z\" user=\"u\">\n" +
			"    <tag k=\"k\" v=\"v\"/>\n  </node>\n"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if got := run(t, map[string]string{"mode": tc.mode}, setWith(node)); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestIDsNoClearsTheIDBit pins that ids="no" subtracts from whatever mode
// was chosen rather than selecting a mode of its own.
func TestIDsNoClearsTheIDBit(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Lat: 1, Lon: 2}
	got := run(t, map[string]string{"mode": "skeleton", "ids": "no"}, setWith(node))
	if got != "  <node lat=\"1.0000000\" lon=\"2.0000000\"/>\n" {
		t.Errorf("got %q", got)
	}
}

func TestIDsValidation(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"ids": "maybe"}, gs)
	want := `For the attribute "ids" of the element "print" the only allowed values are "yes" or "no".`
	if !hasError(gs, want) {
		t.Fatalf("expected %q, got %v", want, gs.Errors.StaticErrors())
	}
}

// --- count ----------------------------------------------------------------

func TestModeCountSerializesTheTotals(t *testing.T) {
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 3}}
	set.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 4}}

	got := run(t, map[string]string{"mode": "count"}, set)
	want := "  <count id=\"0\">\n" +
		"    <tag k=\"nodes\" v=\"2\"/>\n" +
		"    <tag k=\"ways\" v=\"1\"/>\n" +
		"    <tag k=\"relations\" v=\"0\"/>\n" +
		"    <tag k=\"areas\" v=\"1\"/>\n" +
		"    <tag k=\"total\" v=\"4\"/>\n" +
		"  </count>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestModeCountOnAMissingSetStillPrintsZeroes pins print.cc:800, where an
// absent input set is counted as an empty one instead of skipping the output.
func TestModeCountOnAMissingSetStillPrintsZeroes(t *testing.T) {
	got := run(t, map[string]string{"mode": "count", "from": "nonexistent"}, nil)
	if !strings.Contains(got, `<tag k="total" v="0"/>`) {
		t.Errorf("expected a zero count, got %q", got)
	}
}

// TestModeCountDoesNotCountDeriveds pins the C++ quirk preserved here:
// make_count_tags never looks at the deriveds container, so a set of derived
// elements counts as empty.
func TestModeCountDoesNotCountDeriveds(t *testing.T) {
	set := datatypes.NewSet()
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{Type: "x", ID: 1}}
	got := run(t, map[string]string{"mode": "count"}, set)
	if !strings.Contains(got, `<tag k="total" v="0"/>`) {
		t.Errorf("deriveds should not be counted, got %q", got)
	}
}

// TestModeCountObeysTheLimit pins that `limit` reaches the count element too.
// The C++ puts it into count_set.deriveds and prints it through the ordinary
// limited walk (print.cc:794-803), so limit="0" suppresses it like any other
// element. LastCounts is this rewrite's own accessor and is recorded either
// way.
func TestModeCountObeysTheLimit(t *testing.T) {
	gs := newGS()
	stmt := New(1, map[string]string{"mode": "count", "limit": "0"}, gs).(*Statement)

	var b strings.Builder
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SetOutputHandler(output.NewXML(&b))
	rman.SwapSet("_", setWith(datatypes.NodeSkeleton{ID: 1}))
	stmt.Execute(rman)

	if b.String() != "" {
		t.Errorf("limit=0 should suppress the count element, got %q", b.String())
	}
	if stmt.LastCounts.Nodes != 1 {
		t.Errorf("the count itself should still be recorded, got %+v", stmt.LastCounts)
	}

	// limit="1" is the first value that admits it.
	if got := run(t, map[string]string{"mode": "count", "limit": "1"},
		setWith(datatypes.NodeSkeleton{ID: 1})); !strings.Contains(got, "<count") {
		t.Errorf("limit=1 should print the count element, got %q", got)
	}
}

// --- no handler installed -------------------------------------------------

// TestWithoutAHandlerNothingIsWrittenButCountingStillHappens pins the
// backwards compatibility every pre-output-layer test relies on: a Manager
// with no output handler makes print a no-op that still fills LastCounts.
func TestWithoutAHandlerNothingIsWrittenButCountingStillHappens(t *testing.T) {
	gs := newGS()
	stmt := New(1, map[string]string{"mode": "count"}, gs).(*Statement)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("_", setWith(datatypes.NodeSkeleton{ID: 1}))
	stmt.Execute(rman) // must not panic on the nil handler

	if stmt.LastCounts.Nodes != 1 {
		t.Errorf("expected the count to be recorded anyway, got %+v", stmt.LastCounts)
	}
}

// TestMissingSetInANonCountModePrintsNothing pins print.cc:808-812's early
// return.
func TestMissingSetInANonCountModePrintsNothing(t *testing.T) {
	if got := run(t, map[string]string{"mode": "ids_only", "from": "nonexistent"}, nil); got != "" {
		t.Errorf("expected no output at all, got %q", got)
	}
}
