package maptoarea

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func TestClosedWayProducesAreaAndWay(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 5, NodeRefs: []datatypes.ObjectID{1, 2, 3, 1}},
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	ways := got.Ways[datatypes.UnindexedBucket]
	if len(areas) != 1 {
		t.Fatalf("expected one area, got %+v", areas)
	}
	wantID := datatypes.ObjectID(5) + 2_400_000_000
	if areas[0].ID != wantID {
		t.Fatalf("expected area id %d, got %d", wantID, areas[0].ID)
	}
	if len(areas[0].Tags) != 0 {
		t.Fatalf("expected empty tags, got %+v", areas[0].Tags)
	}
	if areas[0].Rings != nil {
		t.Fatalf("expected nil rings, got %+v", areas[0].Rings)
	}
	if len(ways) != 1 || ways[0].ID != 5 {
		t.Fatalf("expected the source way to also be present, got %+v", ways)
	}
}

func TestNonClosedWayProducesNeither(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 5, NodeRefs: []datatypes.ObjectID{1, 2, 3}},
	}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if !got.Empty() {
		t.Fatalf("expected an empty result for a non-closed way, got %+v", got)
	}
}

func TestRelationAlwaysProducesArea(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	base := datatypes.NewSet()
	base.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 9}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	wantID := datatypes.ObjectID(9) + 3_600_000_000
	if len(areas) != 1 || areas[0].ID != wantID {
		t.Fatalf("expected one area with id %d, got %+v", wantID, areas)
	}
}

func TestMultipleWaysAndRelationsAllPresent(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 1, NodeRefs: []datatypes.ObjectID{1, 2, 1}}, // closed
		{ID: 2, NodeRefs: []datatypes.ObjectID{3, 4, 5}}, // not closed
		{ID: 3, NodeRefs: []datatypes.ObjectID{6, 7, 6}}, // closed
	}
	base.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 10}, {ID: 11}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Areas[datatypes.UnindexedBucket]) != 4 { // 2 closed ways + 2 relations
		t.Fatalf("expected 4 areas, got %+v", got.Areas[datatypes.UnindexedBucket])
	}
	if len(got.Ways[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected 2 ways (only closed ones), got %+v", got.Ways[datatypes.UnindexedBucket])
	}
}
