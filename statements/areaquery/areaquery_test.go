package areaquery

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
	"overpass-go/statements/query"
	"overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// squareRing returns a closed square ring spanning [minLat,maxLat] x
// [minLon,maxLon].
func squareRing(minLat, maxLat, minLon, maxLon float64) []geo.Point {
	return []geo.Point{
		{Lat: minLat, Lon: minLon},
		{Lat: minLat, Lon: maxLon},
		{Lat: maxLat, Lon: maxLon},
		{Lat: maxLat, Lon: minLon},
	}
}

func TestExecuteKeepsOnlyNodesInsideArea(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})   // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50}) // outside

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}}}
	rman.SwapSet("_", areaSet)

	s := New(1, map[string]string{"areas": "_"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	nodes := got.Nodes[datatypes.UnindexedBucket]
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("expected only node 1 to survive, got %+v", nodes)
	}
}

func TestExecuteORSemanticsAcrossMultipleAreas(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 25, Lon: 25}) // inside area B only

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{
		{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}},   // area A
		{ID: 2, Rings: [][]geo.Point{squareRing(20, 30, 20, 30)}}, // area B
	}
	rman.SwapSet("candidates", areaSet)

	s := New(1, map[string]string{"areas": "candidates"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	nodes := got.Nodes[datatypes.UnindexedBucket]
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("expected node 1 to be matched via area B (OR semantics), got %+v", nodes)
	}
}

func TestStandaloneExecuteOnlyTouchesNodes(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}}}
	rman.SwapSet("_", areaSet)

	s := New(1, map[string]string{"areas": "_"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Ways) != 0 {
		t.Fatalf("expected area-query's own Execute to leave ways untouched, got %+v", got.Ways)
	}
}

func TestQueryConstraintFilterExpensiveKeepsWaysWithNodeInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})                    // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50})                  // outside
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}}) // has a member node inside
	tx.PutWay(datatypes.WaySkeleton{ID: 200, NodeRefs: []datatypes.ObjectID{2}}) // has no member node inside

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}}}
	rman.SwapSet("candidates", areaSet)

	qs := query.New(1, map[string]string{"type": "way"}, gs)
	aq := New(1, map[string]string{"areas": "candidates"}, gs)
	qs.AddStatement(aq, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	qs.Execute(rman)
	got := rman.GetSet("_")
	ways := got.Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 100 {
		t.Fatalf("expected only way 100 to survive, got %+v", ways)
	}
}
