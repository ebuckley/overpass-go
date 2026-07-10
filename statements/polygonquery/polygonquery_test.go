package polygonquery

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

const square = "0 0 0 10 10 10 10 0"

func TestExecuteKeepsOnlyNodesInsidePolygon(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})   // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50}) // outside

	gs := newGS()
	s := New(1, map[string]string{"bounds": square}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 to survive, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestOddTokenCountIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"bounds": "0 0 0 10 10"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an odd number of float values to record a static error")
	}
}

func TestFewerThanThreePairsIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"bounds": "0 0 0 10"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected fewer than 3 pairs to record a static error")
	}
}

func TestOutOfRangeLatLonIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"bounds": "100 0 0 10 10 10"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an out-of-range latitude to record a static error")
	}
}

func TestCoversLargeAreaDrivesDeliversData(t *testing.T) {
	gs := newGS()
	small := New(1, map[string]string{"bounds": "0 0 0 0.5 0.5 0.5 0.5 0"}, gs)
	if got := small.QueryConstraint().DeliversData(nil); got != statement.PreferRanges {
		t.Fatalf("expected a small polygon to prefer ranges, got %v", got)
	}

	gs2 := newGS()
	large := New(1, map[string]string{"bounds": square}, gs2)
	if got := large.QueryConstraint().DeliversData(nil); got != statement.IDsUseful {
		t.Fatalf("expected a 100 sq-degree polygon to fall back to ids_useful, got %v", got)
	}
}

func TestQueryConstraintFilterExpensiveKeepsWaysWithNodeInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50})

	gs := newGS()
	s := New(1, map[string]string{"bounds": square}, gs)
	qc := s.QueryConstraint()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 100, NodeRefs: []datatypes.ObjectID{1}}, // inside
		{ID: 200, NodeRefs: []datatypes.ObjectID{2}}, // outside
	}

	qc.FilterExpensive(s, rman, set)

	if len(set.Ways[datatypes.UnindexedBucket]) != 1 || set.Ways[datatypes.UnindexedBucket][0].ID != 100 {
		t.Fatalf("expected only way 100 to survive, got %+v", set.Ways[datatypes.UnindexedBucket])
	}
}
