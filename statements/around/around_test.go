package around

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

func TestSinglePointRadiusMatchesNearbyNode(t *testing.T) {
	tx := store.NewMemTransaction()
	// ~111m north of (0,0): well within a 1000m radius.
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0.001, Lon: 0})
	// ~1111km away: well outside.
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 10, Lon: 0})

	gs := newGS()
	s := New(1, map[string]string{"radius": "1000", "lat": "0", "lon": "0"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 within radius, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestRadiusZeroMatchesOnlyExactCoincidence(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 1, Lon: 2})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 1.0001, Lon: 2})

	gs := newGS()
	s := New(1, map[string]string{"radius": "0", "lat": "1", "lon": "2"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only the exactly-coincident node, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestFromSetSourceUsesItsNodeCoordinates(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 10, Lat: 0.001, Lon: 0}) // near the center
	tx.PutNode(datatypes.NodeSkeleton{ID: 20, Lat: 10, Lon: 0})    // far away

	gs := newGS()
	s := New(1, map[string]string{"radius": "1000", "from": "src", "into": "_"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1, Lat: 0, Lon: 0}}
	rman.SwapSet("src", src)

	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 10 {
		t.Fatalf("expected only node 10 near the from-set's center, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestPolylineSegmentMatchesNodeAlongTheLine(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 5})  // on the segment's great circle, within span
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: 50}) // far past the segment's endpoints

	gs := newGS()
	s := New(1, map[string]string{"radius": "1000", "polyline": "0,0,0,10"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 to match the polyline segment, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestPolylineMutuallyExclusiveWithLatLon(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "10", "polyline": "0,0,0,10", "lat": "0"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected polyline+lat combination to record a static error")
	}
}

func TestMissingRadiusIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "0", "lon": "0"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected missing radius to record a static error")
	}
}

func TestNegativeRadiusIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "-5", "lat": "0", "lon": "0"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected negative radius to record a static error")
	}
}

func TestDeliversDataThresholdAt2000Meters(t *testing.T) {
	gs := newGS()
	small := New(1, map[string]string{"radius": "1999", "lat": "0", "lon": "0"}, gs)
	if got := small.QueryConstraint().DeliversData(nil); got != statement.PreferRanges {
		t.Fatalf("expected radius < 2000 to prefer ranges, got %v", got)
	}

	gs2 := newGS()
	large := New(1, map[string]string{"radius": "2000", "lat": "0", "lon": "0"}, gs2)
	if got := large.QueryConstraint().DeliversData(nil); got != statement.IDsUseful {
		t.Fatalf("expected radius >= 2000 to fall back to ids_useful, got %v", got)
	}
}

func TestQueryConstraintFilterExpensiveKeepsWaysWithNodeInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0.001, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 10, Lon: 0})

	gs := newGS()
	s := New(1, map[string]string{"radius": "1000", "lat": "0", "lon": "0"}, gs)
	qc := s.QueryConstraint()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 100, NodeRefs: []datatypes.ObjectID{1}}, // near
		{ID: 200, NodeRefs: []datatypes.ObjectID{2}}, // far
	}

	qc.FilterExpensive(s, rman, set)

	if len(set.Ways[datatypes.UnindexedBucket]) != 1 || set.Ways[datatypes.UnindexedBucket][0].ID != 100 {
		t.Fatalf("expected only way 100 to survive, got %+v", set.Ways[datatypes.UnindexedBucket])
	}
}
