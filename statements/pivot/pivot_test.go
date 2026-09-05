package pivot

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

// --- the implicit-area half (Phase 19) ------------------------------------

// TestInputWaysAreUnionedIn pins pivot.cc:317: the input set's own ways come
// back whatever its areas say, so a closed way used as an implicit area
// pivots to itself.
func TestInputWaysAreUnionedIn(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 101})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 101}}
	rman.SwapSet("_", base)

	s := New(1, map[string]string{}, gs)
	s.Execute(rman)

	ways := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 101 {
		t.Fatalf("expected the input set's own way back, got %+v", ways)
	}
}

// TestConstraintCollectsInputWays pins Pivot_Constraint::get_data's way half
// (pivot.cc:208-232), the path `way(pivot.a)` takes.
func TestConstraintCollectsInputWays(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 42})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 101}}
	base.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 42 + 2_400_000_000}}
	rman.SwapSet("a", base)

	s := New(1, map[string]string{"from": "a"}, gs)
	into := datatypes.NewSet()
	if !s.QueryConstraint().Collect(rman, into, nil, false) {
		t.Fatal("expected pivot's Collect to report that it delivered data")
	}

	ids := map[datatypes.ObjectID]bool{}
	for _, ws := range into.Ways {
		for _, w := range ws {
			ids[w.ID] = true
		}
	}
	if len(ids) != 2 || !ids[42] || !ids[101] {
		t.Fatalf("expected the pivoted way 42 and the input way 101, got %+v", ids)
	}
}

// TestConstraintFilterKeepsOnlyInputWays pins Pivot_Constraint::filter's
// pivot_ways-empty branch (pivot.cc:265-266), the path `way._(pivot.a)`
// takes.
func TestConstraintFilterKeepsOnlyInputWays(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	base := datatypes.NewSet()
	base.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 101}}
	rman.SwapSet("a", base)

	s := New(1, map[string]string{"from": "a"}, gs)
	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 101}, {ID: 102}}
	s.QueryConstraint().FilterCheap(rman, set)

	ways := set.Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 101 {
		t.Fatalf("expected only way 101 to survive, got %+v", ways)
	}
}
