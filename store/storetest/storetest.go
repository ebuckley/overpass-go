// Package storetest is the conformance suite of store.Transaction: one
// table of assertions that every implementation of the interface must
// satisfy, run by that implementation's own test file.
//
// It exists because store.Transaction is the seam a second backend arrives
// through (PLAN.md records bbolt as the intended one), and without a shared
// suite the only check on a new backend would be the 503 cases of package
// engine — which say "the document differs" and never say which of the six
// methods is wrong. The suite is the localization the engine corpus cannot
// give.
//
// It is a package of its own, and not a _test.go file of package store,
// because a backend lives in its own package and must be able to import it.
// It imports testing, which is why nothing but a test may import it.
//
// # What it pins
//
// Four things, in the order they are likely to break in a new backend:
//
//   - A by-id read of a present element returns it; of an absent one returns
//     ok=false and not an error. A missing element is the deleted-member
//     case, and every caller in this repository treats it as ordinary.
//   - A scan yields ascending id order. This is the contract package store
//     states, and it is what the C++'s (index, id) block order gives for
//     free. A map-backed implementation has to sort for it.
//   - Selection.IDs is honored at most: an implementation may return more
//     than it names (the "may return more, never less" rule), so the suite
//     asserts that every *named and present* id arrives, not that nothing
//     else does.
//   - Selection.Bbox never removes an element that a full scan returns.
//     This is the same rule from the other side, and it is the assertion
//     that catches a backend whose tile arithmetic is too aggressive — the
//     failure mode that would silently lose elements at a tile border.
//
// # What it does not pin
//
// Nothing about tags, geometry or metadata: those travel in the skeleton and
// are the loader's business, not the backend's. And nothing about writes:
// the interface is read-only, and each implementation is loaded by its own
// means, which is what the Loader function argument is for.
package storetest

import (
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/store"
)

// Loader builds a Transaction that holds exactly the given elements. Each
// implementation supplies its own; store.MemTransaction's is a few Put
// calls, and a file-backed one writes a temporary database under t.TempDir.
type Loader func(t *testing.T, nodes []datatypes.NodeSkeleton, ways []datatypes.WaySkeleton, rels []datatypes.RelationSkeleton) store.Transaction

// Run executes the whole conformance suite against one implementation.
func Run(t *testing.T, load Loader) {
	t.Helper()
	t.Run("ByIDFindsWhatWasStored", func(t *testing.T) { testByIDFinds(t, load) })
	t.Run("ByIDMissesAreNotErrors", func(t *testing.T) { testByIDMisses(t, load) })
	t.Run("EmptyStoreScansEmpty", func(t *testing.T) { testEmpty(t, load) })
	t.Run("ScanIsAscendingByID", func(t *testing.T) { testScanOrder(t, load) })
	t.Run("ScanStopsWhenTheCallerStops", func(t *testing.T) { testEarlyExit(t, load) })
	t.Run("SelectionIDsYieldsEveryNamedElement", func(t *testing.T) { testSelectionIDs(t, load) })
	t.Run("SelectionIDsIgnoresAbsentAndRepeated", func(t *testing.T) { testSelectionIDsOdd(t, load) })
	t.Run("SelectionBboxLosesNothing", func(t *testing.T) { testSelectionBbox(t, load) })
	t.Run("ScansRepeat", func(t *testing.T) { testRepeat(t, load) })
}

// sample is the fixture every case loads: ids deliberately out of order, so
// that an implementation which yields insertion order fails the order case.
func sample(t *testing.T, load Loader) store.Transaction {
	t.Helper()
	return load(t,
		[]datatypes.NodeSkeleton{
			{ID: 7, Lat: 51.5, Lon: -0.1},
			{ID: 2, Lat: 48.8, Lon: 2.3},
			{ID: 5, Lat: 52.5, Lon: 13.4},
			{ID: 1, Lat: -33.9, Lon: 151.2},
		},
		[]datatypes.WaySkeleton{
			{ID: 4, NodeRefs: []datatypes.ObjectID{1, 2}},
			{ID: 3, NodeRefs: []datatypes.ObjectID{5, 7}},
		},
		[]datatypes.RelationSkeleton{
			{ID: 9, Members: []datatypes.RelationMember{{Type: "way", Ref: 3, Role: "outer"}}},
			{ID: 6},
		},
	)
}

func nodeIDs(seq func(func(datatypes.NodeSkeleton) bool)) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for n := range seq {
		ids = append(ids, n.ID)
	}
	return ids
}

func testByIDFinds(t *testing.T, load Loader) {
	txn := sample(t, load)
	if n, ok := txn.NodeByID(5); !ok || n.Lat != 52.5 || n.Lon != 13.4 {
		t.Fatalf("node 5: got %+v ok=%v, want lat 52.5 lon 13.4", n, ok)
	}
	if w, ok := txn.WayByID(3); !ok || !slices.Equal(w.NodeRefs, []datatypes.ObjectID{5, 7}) {
		t.Fatalf("way 3: got %+v ok=%v, want refs [5 7]", w, ok)
	}
	if r, ok := txn.RelationByID(9); !ok || len(r.Members) != 1 || r.Members[0].Role != "outer" {
		t.Fatalf("relation 9: got %+v ok=%v, want one member with role outer", r, ok)
	}
}

func testByIDMisses(t *testing.T, load Loader) {
	txn := sample(t, load)
	// Note the ids that exist for *another* type: a backend that keys one
	// bucket by id alone, and forgets the type, passes every other case and
	// fails this one.
	if _, ok := txn.NodeByID(999); ok {
		t.Errorf("node 999 must miss")
	}
	if _, ok := txn.NodeByID(3); ok {
		t.Errorf("node 3 must miss: 3 is a way")
	}
	if _, ok := txn.WayByID(5); ok {
		t.Errorf("way 5 must miss: 5 is a node")
	}
	if _, ok := txn.RelationByID(4); ok {
		t.Errorf("relation 4 must miss: 4 is a way")
	}
}

func testEmpty(t *testing.T, load Loader) {
	txn := load(t, nil, nil, nil)
	for range txn.Nodes(store.All()) {
		t.Fatalf("an empty store must yield no node")
	}
	for range txn.Ways(store.All()) {
		t.Fatalf("an empty store must yield no way")
	}
	for range txn.Relations(store.All()) {
		t.Fatalf("an empty store must yield no relation")
	}
	if _, ok := txn.NodeByID(1); ok {
		t.Fatalf("an empty store must find no node by id")
	}
}

func testScanOrder(t *testing.T, load Loader) {
	txn := sample(t, load)
	if got := nodeIDs(txn.Nodes(store.All())); !slices.Equal(got, []datatypes.ObjectID{1, 2, 5, 7}) {
		t.Errorf("node scan: got %v, want [1 2 5 7]", got)
	}
	var wayIDs []datatypes.ObjectID
	for w := range txn.Ways(store.All()) {
		wayIDs = append(wayIDs, w.ID)
	}
	if !slices.Equal(wayIDs, []datatypes.ObjectID{3, 4}) {
		t.Errorf("way scan: got %v, want [3 4]", wayIDs)
	}
	var relIDs []datatypes.ObjectID
	for r := range txn.Relations(store.All()) {
		relIDs = append(relIDs, r.ID)
	}
	if !slices.Equal(relIDs, []datatypes.ObjectID{6, 9}) {
		t.Errorf("relation scan: got %v, want [6 9]", relIDs)
	}
}

func testEarlyExit(t *testing.T, load Loader) {
	txn := sample(t, load)
	var seen []datatypes.ObjectID
	for n := range txn.Nodes(store.All()) {
		seen = append(seen, n.ID)
		if len(seen) == 2 {
			break
		}
	}
	if !slices.Equal(seen, []datatypes.ObjectID{1, 2}) {
		t.Fatalf("early exit: got %v, want [1 2]", seen)
	}
	// The scan must be usable again after a caller abandoned one.
	if got := nodeIDs(txn.Nodes(store.All())); !slices.Equal(got, []datatypes.ObjectID{1, 2, 5, 7}) {
		t.Fatalf("scan after an abandoned scan: got %v, want [1 2 5 7]", got)
	}
}

func testSelectionIDs(t *testing.T, load Loader) {
	txn := sample(t, load)
	got := nodeIDs(txn.Nodes(store.ByIDs([]datatypes.ObjectID{7, 2})))
	for _, want := range []datatypes.ObjectID{2, 7} {
		if !slices.Contains(got, want) {
			t.Errorf("Selection.IDs [7 2]: node %d is missing from %v", want, got)
		}
	}
	if !slices.IsSorted(got) {
		t.Errorf("Selection.IDs [7 2]: got %v, which is not ascending", got)
	}
}

func testSelectionIDsOdd(t *testing.T, load Loader) {
	txn := sample(t, load)
	// An absent id, a repeated one, and an unsorted list: none of the three
	// may make a scan fail or double-yield.
	got := nodeIDs(txn.Nodes(store.ByIDs([]datatypes.ObjectID{5, 999, 5, 1})))
	for _, want := range []datatypes.ObjectID{1, 5} {
		if !slices.Contains(got, want) {
			t.Errorf("node %d is missing from %v", want, got)
		}
	}
	if slices.Contains(got, 999) {
		t.Errorf("absent id 999 must not appear in %v", got)
	}
	var fives int
	for _, id := range got {
		if id == 5 {
			fives++
		}
	}
	if fives != 1 {
		t.Errorf("a repeated id must yield once, got %d times in %v", fives, got)
	}
	// An empty (but non-nil) id list names nothing, which is not the same as
	// naming everything.
	if ids := nodeIDs(txn.Nodes(store.ByIDs([]datatypes.ObjectID{}))); len(ids) != 0 {
		t.Errorf("an empty id list must yield nothing, got %v", ids)
	}
}

// testSelectionBbox builds its boxes with store.Selection{Bbox: ...} and
// not with store.WithinBbox, which is the constructor every caller of the
// seam uses. That is deliberate, and store.WithinBbox's own doc comment
// says so: this suite tests what a *backend* does with a box, so it must be
// able to hand one over that the constructor would have refused or widened.
func testSelectionBbox(t *testing.T, load Loader) {
	txn := sample(t, load)
	full := nodeIDs(txn.Nodes(store.All()))

	// A box over Berlin. Node 5 is inside it. Under the "may return more,
	// never less" rule an implementation may return the other three too, so
	// the assertion is only that nothing inside was lost.
	berlin := geometry.Bbox{South: 52.0, West: 13.0, North: 53.0, East: 14.0}
	got := nodeIDs(txn.Nodes(store.Selection{Bbox: &berlin}))
	if !slices.Contains(got, 5) {
		t.Errorf("Bbox over Berlin: node 5 is inside it but missing from %v", got)
	}
	if !slices.IsSorted(got) {
		t.Errorf("Bbox scan: got %v, which is not ascending", got)
	}
	for _, id := range got {
		if !slices.Contains(full, id) {
			t.Errorf("Bbox scan invented element %d, absent from the full scan %v", id, full)
		}
	}

	// A box that touches the whole world may lose nothing at all.
	world := geometry.Bbox{South: -90, West: -180, North: 90, East: 180}
	if got := nodeIDs(txn.Nodes(store.Selection{Bbox: &world})); !slices.Equal(got, full) {
		t.Errorf("Bbox over the world: got %v, want the full scan %v", got, full)
	}
}

func testRepeat(t *testing.T, load Loader) {
	txn := sample(t, load)
	first := nodeIDs(txn.Nodes(store.All()))
	second := nodeIDs(txn.Nodes(store.All()))
	if !slices.Equal(first, second) {
		t.Fatalf("two scans of one store disagree: %v then %v", first, second)
	}
	// Two scans that run at the same time must not interfere. `query` runs
	// one per element type, and `recurse` nests one inside another.
	outer := txn.Nodes(store.All())
	inner := txn.Nodes(store.All())
	var pairs int
	for range outer {
		for range inner {
			pairs++
		}
	}
	if want := len(first) * len(first); pairs != want {
		t.Fatalf("nested scans yielded %d pairs, want %d", pairs, want)
	}
}
