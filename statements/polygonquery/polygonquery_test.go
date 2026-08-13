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

// TestBorderNodesAreInside pins add_border, the reason Phase 15 had to port
// check_area_block: a node exactly on an edge, and a node exactly on a
// corner, are both inside for a standalone polygon-query.
func TestBorderNodesAreInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 5})   // on the southern edge
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 5, Lon: 10})  // on the eastern edge
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 10, Lon: 10}) // on a corner
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 0, Lon: -5})  // outside, on the same latitude

	gs := newGS()
	s := New(1, map[string]string{"bounds": square}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := ids(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(got) != 3 {
		t.Fatalf("expected the three border nodes to survive, got %v", got)
	}
}

func ids(nodes []datatypes.NodeSkeleton) []datatypes.ObjectID {
	out := make([]datatypes.ObjectID, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.ID)
	}
	return out
}

// TestFilterExpensiveKeepsWayCrossingWithNoNodeInside pins the half of
// collect_ways the "any member node is inside" approximation could not do:
// the way runs straight through the polygon and has no node in it.
func TestFilterExpensiveKeepsWayCrossingWithNoNodeInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: -5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 5, Lon: 15})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 50, Lon: -5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 50, Lon: 15})

	gs := newGS()
	s := New(1, map[string]string{"bounds": square}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 100, NodeRefs: []datatypes.ObjectID{1, 2}}, // crosses the polygon
		{ID: 200, NodeRefs: []datatypes.ObjectID{3, 4}}, // passes far to the north
	}
	s.QueryConstraint().FilterExpensive(s, rman, set)

	kept := set.Ways[datatypes.UnindexedBucket]
	if len(kept) != 1 || kept[0].ID != 100 {
		t.Fatalf("expected only the crossing way 100 to survive, got %+v", kept)
	}
}

// TestFilterExpensiveFiltersRelations pins that relations are filtered at
// all, by their member nodes and by their member ways.
func TestFilterExpensiveFiltersRelations(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 51, Lon: 51})
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1, 2}})
	tx.PutWay(datatypes.WaySkeleton{ID: 200, NodeRefs: []datatypes.ObjectID{2, 3}})

	gs := newGS()
	s := New(1, map[string]string{"bounds": square}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 10, Members: []datatypes.RelationMember{{Type: "node", Ref: 1}}},
		{ID: 11, Members: []datatypes.RelationMember{{Type: "node", Ref: 2}}},
		{ID: 12, Members: []datatypes.RelationMember{{Type: "way", Ref: 100}}},
		{ID: 13, Members: []datatypes.RelationMember{{Type: "way", Ref: 200}}},
		{ID: 14, Members: []datatypes.RelationMember{{Type: "relation", Ref: 10}}},
	}
	s.QueryConstraint().FilterExpensive(s, rman, set)

	var kept []datatypes.ObjectID
	for _, r := range set.Relations[datatypes.UnindexedBucket] {
		kept = append(kept, r.ID)
	}
	if len(kept) != 2 || kept[0] != 10 || kept[1] != 12 {
		t.Fatalf("expected the relations with a member inside (10 and 12), got %v", kept)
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
