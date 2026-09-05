package around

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

// requireError checks the exact message text, which is the C++'s own
// (around.cc:469-527), typos included.
func requireError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	if errs := gs.Errors.StaticErrors(); len(errs) != 1 || errs[0] != want {
		t.Fatalf("static errors = %v; want exactly %q", errs, want)
	}
}

const radiusError = `For the attribute "radius" of the element "around"` +
	` the only allowed values are nonnegative floats.`

func TestMissingRadiusIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "0", "lon": "0"}, gs)
	requireError(t, gs, radiusError)
}

func TestNegativeRadiusIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "-5", "lat": "0", "lon": "0"}, gs)
	requireError(t, gs, radiusError)
}

// TestNonNumericRadiusIsAccepted pins the atof rule: a radius that is not a
// number at all is 0.0, which is nonnegative, so nothing is reported.
func TestNonNumericRadiusIsAccepted(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"radius": "wide", "lat": "0", "lon": "0"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("expected atof to accept a non-numeric radius, got %v", gs.Errors.StaticErrors())
	}
	if s.radius != 0 {
		t.Errorf("radius = %v; want 0", s.radius)
	}
}

func TestOutOfRangeLatIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "10", "lat": "95", "lon": "0"}, gs)
	requireError(t, gs, `For the attribute "lat" of the element "around"`+
		` the only allowed values are floats between -90.0 and 90.0 or an empty value.`)
}

// TestOutOfRangeLonMessageKeepsTheCppTypo pins "-1800.0", which is the C++'s
// own (around.cc:492) and not a slip here.
func TestOutOfRangeLonMessageKeepsTheCppTypo(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "10", "lat": "0", "lon": "200"}, gs)
	requireError(t, gs, `For the attribute "lon" of the element "around"`+
		` the only allowed values are floats between -1800.0 and 180.0 or an empty value.`)
}

func TestPolylineWithLatIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "10", "lat": "0", "polyline": "1,2,3,4"}, gs)
	requireError(t, gs, `In "around", the attribute "polyline" cannot be used if "lat" or "lon" are used.`)
}

// TestPolylineDropsAnUnpairedValue pins that there is no "even number of
// values" check at all: the third value has no partner and goes silently.
func TestPolylineDropsAnUnpairedValue(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"radius": "10", "polyline": "1,2,3"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("expected no error for an odd number of values, got %v", gs.Errors.StaticErrors())
	}
	if len(s.points) != 1 || s.points[0].Lat != 1 || s.points[0].Lon != 2 {
		t.Errorf("points = %+v; want the single point (1,2)", s.points)
	}
}

// TestPolylineChecksOnlyTheLastPoint pins the second surprise: a first point
// far out of range is accepted, and the same value in last place is not.
func TestPolylineChecksOnlyTheLastPoint(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "10", "polyline": "500,2,3,4"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("expected a bad first point to pass unchecked, got %v", gs.Errors.StaticErrors())
	}

	gs = newGS()
	New(1, map[string]string{"radius": "10", "polyline": "3,4,500,2"}, gs)
	requireError(t, gs, `For a latitude entry in the attribute "polyline" of the element "around"`+
		` the only allowed values are floats between -90.0 and 90.0 or an empty value.`)
}

// TestPolylineLongitudeMessageSaysLatitude pins the third surprise: the
// longitude check reports "For a latitude entry", the C++'s own copy-paste
// (around.cc:522-524).
func TestPolylineLongitudeMessageSaysLatitude(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"radius": "10", "polyline": "1,2,3,400"}, gs)
	requireError(t, gs, `For a latitude entry in the attribute "polyline" of the element "around"`+
		` the only allowed values are floats between -1800.0 and 180.0 or an empty value.`)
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

// Execute produces nodes only (around.cc:969-983 reads Node_Skeleton alone).
// A way whose node is inside is reachable through the query constraint, not
// through around on its own.
func TestExecuteProducesNodesOnly(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0.001, Lon: 0})
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}})

	gs := newGS()
	s := New(1, map[string]string{"radius": "1000", "lat": "0", "lon": "0"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected node 1, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
	if len(got.Ways[datatypes.UnindexedBucket]) != 0 {
		t.Fatalf("expected no ways, got %+v", got.Ways[datatypes.UnindexedBucket])
	}
}

// A way counts when a segment of it crosses the source polyline, even though
// neither of its nodes is anywhere near it. This is around.cc:935-966, and
// the corpus case around_19 is exactly this shape.
func TestFilterExpensiveKeepsWayCrossedBetweenItsNodes(t *testing.T) {
	tx := store.NewMemTransaction()
	// A west-east way one degree long, with nothing at its middle.
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0, Lon: -0.5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0, Lon: 0.5})

	gs := newGS()
	// A north-south polyline through (0,0), radius 0: it touches no node.
	s := New(1, map[string]string{"radius": "0", "polyline": "-0.5,0,0.5,0"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 100, NodeRefs: []datatypes.ObjectID{1, 2}},
	}
	s.QueryConstraint().FilterExpensive(s, rman, set)

	if len(set.Ways[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the crossed way to survive, got %+v", set.Ways[datatypes.UnindexedBucket])
	}
}

// A relation counts when a member node is inside or a member way is; a
// relation with neither does not (around.cc:265-311).
func TestFilterExpensiveFiltersRelationsByMembers(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0.001, Lon: 0}) // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 10, Lon: 0})    // outside
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}})
	tx.PutWay(datatypes.WaySkeleton{ID: 200, NodeRefs: []datatypes.ObjectID{2}})

	gs := newGS()
	s := New(1, map[string]string{"radius": "1000", "lat": "0", "lon": "0"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	set := datatypes.NewSet()
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 1, Members: []datatypes.RelationMember{{Type: "node", Ref: 1}}},
		{ID: 2, Members: []datatypes.RelationMember{{Type: "way", Ref: 100}}},
		{ID: 3, Members: []datatypes.RelationMember{{Type: "node", Ref: 2}, {Type: "way", Ref: 200}}},
		// A member relation is never looked at, as in the C++.
		{ID: 4, Members: []datatypes.RelationMember{{Type: "relation", Ref: 1}}},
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
