package bboxquery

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

func TestExecuteKeepsOnlyNodesInsideBbox(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})   // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50}) // outside

	gs := newGS()
	s := New(1, map[string]string{"s": "0", "n": "10", "w": "0", "e": "10"}, gs)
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

func TestExecuteDoesNotTouchWays(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1})

	gs := newGS()
	s := New(1, map[string]string{"s": "0", "n": "10", "w": "0", "e": "10"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Ways) != 0 {
		t.Fatalf("expected bbox-query's own Execute to leave ways untouched, got %+v", got.Ways)
	}
}

func TestMissingAttributeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"n": "10", "w": "0", "e": "10"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected missing 's' to record a static error")
	}
}

func TestOutOfRangeAttributeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"s": "-100", "n": "10", "w": "0", "e": "10"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected out-of-range 's' to record a static error")
	}
}

func TestNorthLessThanSouthIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"s": "10", "n": "0", "w": "0", "e": "10"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected n < s to record a static error")
	}
}

func TestEastLessThanWestIsAllowedAntimeridian(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"s": "-10", "n": "10", "w": "170", "e": "-170"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("expected an antimeridian-crossing bbox (e<w) to be valid, got errors: %v", gs.Errors.StaticErrors())
	}
}

func TestAntimeridianBboxMatchesWrappedLongitude(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: 175})  // inside wrapped range
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: -175}) // inside wrapped range
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 0, Lon: 0})    // outside wrapped range

	gs := newGS()
	s := New(1, map[string]string{"s": "-10", "n": "10", "w": "170", "e": "-170"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected 2 nodes matched across the antimeridian, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestQueryConstraintDeliversDataSmallAreaPrefersRanges(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"s": "0", "n": "0.5", "w": "0", "e": "0.5"}, gs)
	qc := s.QueryConstraint()
	if qc.DeliversData(nil) != statement.PreferRanges {
		t.Fatalf("expected a small bbox to prefer ranges")
	}
}

func TestQueryConstraintDeliversDataLargeAreaUsesIDs(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"s": "-80", "n": "80", "w": "-170", "e": "170"}, gs)
	qc := s.QueryConstraint()
	if qc.DeliversData(nil) != statement.IDsUseful {
		t.Fatalf("expected a large bbox to fall back to ids_useful")
	}
}

func TestQueryConstraintFilterExpensiveKeepsWaysWithNodeInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50})

	gs := newGS()
	s := New(1, map[string]string{"s": "0", "n": "10", "w": "0", "e": "10"}, gs)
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

// A way counts when a segment of it crosses the box, even though both of its
// nodes are outside (bbox_filter.cc:106-125). The query corpus's case 28
// wants exactly this: the diagonal ways that cross the box between two of
// their nodes.
func TestFilterExpensiveKeepsWayCrossingTheBoxBetweenItsNodes(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: -5, Lon: 5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 15, Lon: 5})
	// A way that passes the box by, to the east.
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: -5, Lon: 50})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 15, Lon: 50})

	gs := newGS()
	s := New(1, map[string]string{"s": "0", "n": "10", "w": "0", "e": "10"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 100, NodeRefs: []datatypes.ObjectID{1, 2}},
		{ID: 200, NodeRefs: []datatypes.ObjectID{3, 4}},
	}
	s.QueryConstraint().FilterExpensive(s, rman, set)

	ways := set.Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 100 {
		t.Fatalf("expected only the crossing way 100 to survive, got %+v", ways)
	}
}

// A relation counts when a member node is inside or a member way meets the
// box, and one with neither does not (bbox_filter.cc:150-198). Nothing
// filtered relations at all before the query corpus asked for it.
func TestFilterExpensiveFiltersRelationsByMembers(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})   // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50}) // outside
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}})
	tx.PutWay(datatypes.WaySkeleton{ID: 200, NodeRefs: []datatypes.ObjectID{2}})

	gs := newGS()
	s := New(1, map[string]string{"s": "0", "n": "10", "w": "0", "e": "10"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 1, Members: []datatypes.RelationMember{{Type: "node", Ref: 1}}},
		{ID: 2, Members: []datatypes.RelationMember{{Type: "way", Ref: 100}}},
		{ID: 3, Members: []datatypes.RelationMember{{Type: "node", Ref: 2}, {Type: "way", Ref: 200}}},
	}
	s.QueryConstraint().FilterExpensive(s, rman, set)

	var ids []datatypes.ObjectID
	for _, r := range set.Relations[datatypes.UnindexedBucket] {
		ids = append(ids, r.ID)
	}
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("expected relations 1 and 2 to survive, got %v", ids)
	}
}
