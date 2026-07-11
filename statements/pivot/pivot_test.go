package pivot

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/resource"
	"overpass-go/statement"
	"overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func TestAreaResolvesToWay(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 42, Tags: map[string]string{"landuse": "forest"}})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 42 + 2_400_000_000}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	ways := got.Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 42 {
		t.Fatalf("expected way 42 to be resolved, got %+v", ways)
	}
}

func TestAreaResolvesToRelation(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutRelation(datatypes.RelationSkeleton{ID: 7, Tags: map[string]string{"type": "multipolygon"}})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 7 + 3_600_000_000}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	rels := got.Relations[datatypes.UnindexedBucket]
	if len(rels) != 1 || rels[0].ID != 7 {
		t.Fatalf("expected relation 7 to be resolved, got %+v", rels)
	}
}

func TestUnresolvableWayIsSilentlySkipped(t *testing.T) {
	tx := store.NewMemTransaction() // no way 99 present

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 99 + 2_400_000_000}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if !got.Empty() {
		t.Fatalf("expected an empty result for an unresolvable way, got %+v", got)
	}
}

func TestUnresolvableRelationIsSilentlySkipped(t *testing.T) {
	tx := store.NewMemTransaction() // no relation 99 present

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 99 + 3_600_000_000}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if !got.Empty() {
		t.Fatalf("expected an empty result for an unresolvable relation, got %+v", got)
	}
}

func TestLowIDIsSilentlySkipped(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1}} // <= 2_400_000_000
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if !got.Empty() {
		t.Fatalf("expected an empty result for an area id <= 2_400_000_000, got %+v", got)
	}
}

func TestMultipleAreasAcrossMultipleIndexBucketsAllResolve(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1})
	tx.PutWay(datatypes.WaySkeleton{ID: 2})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 3})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Areas[datatypes.Index(1)] = []datatypes.Area{{ID: 1 + 2_400_000_000}}
	base.Areas[datatypes.Index(2)] = []datatypes.Area{{ID: 2 + 2_400_000_000}, {ID: 3 + 3_600_000_000}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Ways[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected 2 ways resolved, got %+v", got.Ways)
	}
	if len(got.Relations[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected 1 relation resolved, got %+v", got.Relations)
	}
}
