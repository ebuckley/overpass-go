package makearea

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func newRman(gs *statement.GlobalSettings, tx store.Transaction) *resource.Manager {
	return resource.NewManager(resource.Limits{}, gs.Errors, tx)
}

func TestSingleWayAlreadyClosedProducesOneRing(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 1, Lon: 1})

	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3, 1}},
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 {
		t.Fatalf("expected exactly one area, got %d", len(areas))
	}
	want := []geo.Point{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 1}, {Lat: 1, Lon: 1}}
	if len(areas[0].Rings) != 1 || len(areas[0].Rings[0]) != len(want) {
		t.Fatalf("expected a single ring of %d points, got %+v", len(want), areas[0].Rings)
	}
	for i, p := range want {
		if areas[0].Rings[0][i] != p {
			t.Fatalf("point %d: got %+v, want %+v", i, areas[0].Rings[0][i], p)
		}
	}
	if len(gs.Errors.RuntimeRemarks()) != 0 {
		t.Fatalf("expected no runtime remarks, got %v", gs.Errors.RuntimeRemarks())
	}
}

func TestTwoWaysSharingBothEndpointsProduceOneRing(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 1, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 1, Lon: 0})

	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}},
		{ID: 11, NodeRefs: []datatypes.ObjectID{3, 4, 1}},
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || len(areas[0].Rings) != 1 || len(areas[0].Rings[0]) != 4 {
		t.Fatalf("expected one area with one 4-point ring, got %+v", areas)
	}
}

// TestClosedRingPlusDisconnectedLeftoverWayIsFailureNotSuccess pins a fix:
// a valid closed ring plus an extra, unrelated way in `from` must be treated
// as a chaining failure (remark + zero rings), not silently accepted as a
// success with the leftover way dropped on the floor — buildRing used to
// stop checking as soon as the chain closed, ignoring any still-unused ways.
func TestClosedRingPlusDisconnectedLeftoverWayIsFailureNotSuccess(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 1, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 1, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 5, Lat: 5, Lon: 5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 6, Lat: 6, Lon: 6})

	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}},
		{ID: 11, NodeRefs: []datatypes.ObjectID{3, 4, 1}}, // closes the ring with way 10
		{ID: 12, NodeRefs: []datatypes.ObjectID{5, 6}},    // disconnected, never attaches
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || len(areas[0].Rings) != 0 {
		t.Fatalf("expected one area with zero rings (leftover way makes this a failure), got %+v", areas)
	}
	if len(gs.Errors.RuntimeRemarks()) == 0 {
		t.Fatalf("expected a runtime remark for the leftover unattached way")
	}
}

func TestUnchainableWaysProduceZeroRingAreaAndRemark(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 1, Lon: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 5, Lon: 5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 5, Lat: 6, Lon: 6})

	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}}, // open, dangling
		{ID: 11, NodeRefs: []datatypes.ObjectID{4, 5}},    // unrelated, can't attach
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || areas[0].Rings != nil {
		t.Fatalf("expected a single zero-ring area, got %+v", areas)
	}
	if len(gs.Errors.RuntimeRemarks()) != 1 {
		t.Fatalf("expected exactly one runtime remark, got %v", gs.Errors.RuntimeRemarks())
	}
}

func TestWayReferencingMissingNodeProducesZeroRingAreaAndRemark(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 0})
	// Node 2 deliberately missing.
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 1, Lon: 1})

	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3, 1}},
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || areas[0].Rings != nil {
		t.Fatalf("expected a single zero-ring area, got %+v", areas)
	}
	if len(gs.Errors.RuntimeRemarks()) != 1 {
		t.Fatalf("expected exactly one runtime remark, got %v", gs.Errors.RuntimeRemarks())
	}
}

func TestPivotWayComputesOffsetIDAndCopiesTags(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	rman := newRman(gs, tx)

	base := datatypes.NewSet() // no ways, zero-ring area, that's fine for this test
	rman.SwapSet("_", base)

	pivotSet := datatypes.NewSet()
	pivotSet.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 42, Tags: map[string]string{"landuse": "forest"}},
	}
	rman.SwapSet("mypivot", pivotSet)

	s := New(1, map[string]string{"pivot": "mypivot"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 {
		t.Fatalf("expected one area, got %d", len(areas))
	}
	wantID := datatypes.ObjectID(42) + 2_400_000_000
	if areas[0].ID != wantID {
		t.Fatalf("expected id %d, got %d", wantID, areas[0].ID)
	}
	if areas[0].Tags["landuse"] != "forest" {
		t.Fatalf("expected pivot tags to be copied, got %+v", areas[0].Tags)
	}
}

func TestPivotRelationComputesOffsetID(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	rman := newRman(gs, tx)

	base := datatypes.NewSet()
	rman.SwapSet("_", base)

	pivotSet := datatypes.NewSet()
	pivotSet.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 7, Tags: map[string]string{"type": "multipolygon"}},
	}
	rman.SwapSet("mypivot", pivotSet)

	s := New(1, map[string]string{"pivot": "mypivot"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	wantID := datatypes.ObjectID(7) + 3_600_000_000
	if len(areas) != 1 || areas[0].ID != wantID {
		t.Fatalf("expected one area with id %d, got %+v", wantID, areas)
	}
}

func TestNoPivotDispensesDerivedIDWithEmptyTags(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 {
		t.Fatalf("expected one area, got %d", len(areas))
	}
	if areas[0].ID == 0 {
		t.Fatalf("expected a dispensed non-zero id, got 0")
	}
	if len(areas[0].Tags) != 0 {
		t.Fatalf("expected no tags, got %+v", areas[0].Tags)
	}
}

func TestReturnAreaNoPublishesEmptySet(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	rman := newRman(gs, tx)
	base := datatypes.NewSet()
	rman.SwapSet("_", base)

	s := New(1, map[string]string{"return-area": "no"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	got := rman.GetSet("_")
	if !got.Empty() {
		t.Fatalf("expected an empty set when return-area=no, got %+v", got)
	}
}

func TestInvalidReturnAreaIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"return-area": "maybe"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an invalid return-area value to record a static error")
	}
	want := `For the attribute "return-area" of the element "make-area" the only allowed values are "yes" or "no", default is "yes".`
	if gs.Errors.StaticErrors()[0] != want {
		t.Fatalf("got error %q, want %q", gs.Errors.StaticErrors()[0], want)
	}
}

func TestNilFromSetProducesZeroRingAreaNoRemark(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	rman := newRman(gs, tx)
	// Deliberately don't bind "_" at all.

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || areas[0].Rings != nil {
		t.Fatalf("expected a single zero-ring area, got %+v", areas)
	}
	if len(gs.Errors.RuntimeRemarks()) != 0 {
		t.Fatalf("expected no runtime remark for a vacuous nil-from case, got %v", gs.Errors.RuntimeRemarks())
	}
}
