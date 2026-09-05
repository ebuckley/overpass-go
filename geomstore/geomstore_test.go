package geomstore_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/store"
)

// fixture is four nodes, a way through the first three, and a relation with
// one member of each type.
func fixture() *store.MemTransaction {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 51, Lon: 7})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 8})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 52, Lon: 6})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Lat: 49, Lon: 9})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}})
	// Way 11 refers to a node the store does not hold.
	tx.PutWay(datatypes.WaySkeleton{ID: 11, NodeRefs: []datatypes.ObjectID{1, 99, 2}})
	// Way 12 has exactly one node reference.
	tx.PutWay(datatypes.WaySkeleton{ID: 12, NodeRefs: []datatypes.ObjectID{4}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 4},
		{Type: "way", Ref: 10},
		{Type: "relation", Ref: 21},
	}})
	return tx
}

func wayOf(t *testing.T, tx *store.MemTransaction, id datatypes.ObjectID) datatypes.WaySkeleton {
	t.Helper()
	w, ok := tx.WayByID(id)
	if !ok {
		t.Fatalf("way %d is not in the fixture", id)
	}
	return w
}

func relationOf(t *testing.T, tx *store.MemTransaction, id datatypes.ObjectID) datatypes.RelationSkeleton {
	t.Helper()
	r, ok := tx.RelationByID(id)
	if !ok {
		t.Fatalf("relation %d is not in the fixture", id)
	}
	return r
}

// known, wantBbox and wantNoBbox are the same three helpers the geometry
// package's own tests use. They are repeated here rather than exported,
// because a test helper is not part of what geometry offers.
func known(lat, lon float64) geometry.Position {
	return geometry.Position{Lat: lat, Lon: lon, Known: true}
}

func wantBbox(t *testing.T, g geometry.Geometry, want geometry.Bbox) {
	t.Helper()
	got, ok := g.Bbox()
	if !ok {
		t.Fatalf("Bbox() reported no box, want %+v", want)
	}
	if got != want {
		t.Errorf("Bbox() = %+v, want %+v", got, want)
	}
}

func wantNoBbox(t *testing.T, g geometry.Geometry) {
	t.Helper()
	if got, ok := g.Bbox(); ok {
		t.Errorf("Bbox() = %+v, want none", got)
	}
	if got, ok := g.Center(); ok {
		t.Errorf("Center() = %+v, want none", got)
	}
}

// TestForWayDetailNoneBuildsNothing pins the gate print.cc:220 puts on the
// whole geometry subsystem: with none of the three mode bits set, no store is
// built and every element gets a Null_Geometry.
func TestForWayDetailNoneBuildsNothing(t *testing.T) {
	tx := fixture()
	g := geomstore.ForWay(wayOf(t, tx, 10), tx, nil, geomstore.DetailNone)
	if g.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", g.Kind())
	}
}

func TestForWayWithNoTransactionBuildsNothing(t *testing.T) {
	tx := fixture()
	g := geomstore.ForWay(wayOf(t, tx, 10), nil, nil, geomstore.DetailFull)
	if g.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", g.Kind())
	}
}

func TestForWayFull(t *testing.T) {
	tx := fixture()
	g := geomstore.ForWay(wayOf(t, tx, 10), tx, nil, geomstore.DetailFull)
	if g.Kind() != geometry.KindWay {
		t.Fatalf("Kind() = %v, want KindWay", g.Kind())
	}
	want := []geometry.Position{geometry.Position{Lat: 51, Lon: 7, Known: true},
		geometry.Position{Lat: 50, Lon: 8, Known: true},
		geometry.Position{Lat: 52, Lon: 6, Known: true}}
	got := g.Positions()
	if len(got) != len(want) {
		t.Fatalf("Positions() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("position %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestForWayFullKeepsAMissingNodesPlace pins the Partial_Way_Geometry state:
// the node reference the store cannot resolve still has a position, so the
// serializer writes <nd ref="99"/> with no coordinates rather than dropping
// the reference.
func TestForWayFullKeepsAMissingNodesPlace(t *testing.T) {
	tx := fixture()
	got := geomstore.ForWay(wayOf(t, tx, 11), tx, nil, geomstore.DetailFull).Positions()
	if len(got) != 3 {
		t.Fatalf("Positions() = %v, want three", got)
	}
	if got[1].Known {
		t.Error("the missing node's position should not be known")
	}
	if !got[0].Known || !got[2].Known {
		t.Error("its neighbours should still be known")
	}
}

func TestForWayBoundsAndCenter(t *testing.T) {
	tx := fixture()
	w := wayOf(t, tx, 10)

	bounds := geomstore.ForWay(w, tx, nil, geomstore.DetailBounds)
	if bounds.Kind() != geometry.KindBbox {
		t.Fatalf("Kind() = %v, want KindBbox", bounds.Kind())
	}
	wantBbox(t, bounds, geometry.Bbox{South: 50, West: 6, North: 52, East: 8})

	center := geomstore.ForWay(w, tx, nil, geomstore.DetailCenter)
	if center.Kind() != geometry.KindPoint {
		t.Fatalf("Kind() = %v, want KindPoint", center.Kind())
	}
	if c, _ := center.Center(); c.Lat != 51 || c.Lon != 7 {
		t.Errorf("Center() = %+v, want 51/7", c)
	}
}

// TestForWayBoundsHasNoAntimeridianRule pins a C++ inconsistency, not a
// simplification made here: the min/max fold make_way_geom runs for `out bb`
// has no date-line handling at all, so a way that crosses the date line gets
// a box spanning the globe the wrong way — while `out geom` gives the same
// way a correctly wrapped one through calc_bounds.
func TestForWayBoundsHasNoAntimeridianRule(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50, Lon: 179})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51, Lon: -179})
	w := datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2}}

	wantBbox(t, geomstore.ForWay(w, tx, nil, geomstore.DetailBounds),
		geometry.Bbox{South: 50, West: -179, North: 51, East: 179})
	wantBbox(t, geomstore.ForWay(w, tx, nil, geomstore.DetailFull),
		geometry.Bbox{South: 50, West: 179, North: 51, East: -179})
}

func TestForWayBoundsOfAWayWithNoKnownNodeIsNull(t *testing.T) {
	tx := store.NewMemTransaction()
	w := datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{99}}
	if g := geomstore.ForWay(w, tx, nil, geomstore.DetailBounds); g.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", g.Kind())
	}
}

func TestForRelationBuildsNothingWithoutAModeOrATransaction(t *testing.T) {
	tx := fixture()
	r := relationOf(t, tx, 20)
	if g := geomstore.ForRelation(r, tx, nil, geomstore.DetailNone); g.Kind() != geometry.KindNull {
		t.Errorf("DetailNone gave %v, want KindNull", g.Kind())
	}
	if g := geomstore.ForRelation(r, nil, nil, geomstore.DetailFull); g.Kind() != geometry.KindNull {
		t.Errorf("a nil transaction gave %v, want KindNull", g.Kind())
	}
}

func TestForNodeIsAlwaysItsOwnPoint(t *testing.T) {
	g := geomstore.ForNode(datatypes.NodeSkeleton{ID: 1, Lat: 51, Lon: 7})
	if c, ok := g.Center(); !ok || c.Lat != 51 || c.Lon != 7 {
		t.Errorf("Center() = %+v, %v", c, ok)
	}
}

// TestForRelationFullComponents pins the per-member mapping: a node member
// becomes a point, a way member a way, and a relation member nothing at all.
func TestForRelationFullComponents(t *testing.T) {
	tx := fixture()
	g := geomstore.ForRelation(relationOf(t, tx, 20), tx, nil, geomstore.DetailFull)
	if g.Kind() != geometry.KindRelation {
		t.Fatalf("Kind() = %v, want KindRelation", g.Kind())
	}
	comps := g.Components()
	if len(comps) != 3 {
		t.Fatalf("Components() = %v, want three", comps)
	}
	if c, ok := comps[0].Center(); !ok || c.Lat != 49 || c.Lon != 9 {
		t.Errorf("the node member's component = %+v, %v", c, ok)
	}
	if len(comps[1].Positions()) != 3 {
		t.Errorf("the way member's component = %v, want three positions", comps[1].Positions())
	}
	if comps[2].Kind() != geometry.KindNull {
		t.Errorf("the relation member's component = %v, want KindNull", comps[2].Kind())
	}
}

// TestForRelationReadsAOneNodeWayMemberAsAPoint pins a C++ quirk born of its
// representation. make_verbatim_rel_geom is handed a
// vector< vector< Quad_Coord > >, in which a node member and a one-node way
// member are both a one-element inner vector, so the way is read as a node
// and becomes a Point_Geometry. A point answers way_size() with 0, so
// print_members writes a plain <member/> for it rather than a nested <nd>.
func TestForRelationReadsAOneNodeWayMemberAsAPoint(t *testing.T) {
	tx := fixture()
	r := datatypes.RelationSkeleton{ID: 22, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 12},
	}}
	comps := geomstore.ForRelation(r, tx, nil, geomstore.DetailFull).Components()
	if comps[0].Kind() != geometry.KindPoint {
		t.Fatalf("Kind() = %v, want KindPoint", comps[0].Kind())
	}
	if comps[0].Positions() != nil {
		t.Error("a point component has no way positions, so no nested <nd> is written")
	}
}

// TestForRelationOfADegenerateWayMember covers the two remaining shapes a way
// member can take: no node references at all, and one reference the store
// cannot resolve. Both are a component with no geometry, so both print a
// plain <member/>.
func TestForRelationOfADegenerateWayMember(t *testing.T) {
	tx := fixture()
	tx.PutWay(datatypes.WaySkeleton{ID: 13})
	tx.PutWay(datatypes.WaySkeleton{ID: 14, NodeRefs: []datatypes.ObjectID{99}})
	r := datatypes.RelationSkeleton{ID: 22, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 13}, {Type: "way", Ref: 14},
	}}
	for i, c := range geomstore.ForRelation(r, tx, nil, geomstore.DetailFull).Components() {
		if c.Kind() != geometry.KindNull {
			t.Errorf("component %d = %v, want KindNull", i, c.Kind())
		}
	}
}

func TestForRelationOfAMissingWayIsANullComponent(t *testing.T) {
	tx := fixture()
	r := datatypes.RelationSkeleton{ID: 22, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 999}, {Type: "node", Ref: 999},
	}}
	for i, c := range geomstore.ForRelation(r, tx, nil, geomstore.DetailFull).Components() {
		if c.Kind() != geometry.KindNull {
			t.Errorf("component %d = %v, want KindNull", i, c.Kind())
		}
	}
}

func TestForRelationBoundsAndCenter(t *testing.T) {
	tx := fixture()
	r := relationOf(t, tx, 20)

	// The node member (49/9) and the way's three nodes together.
	wantBbox(t, geomstore.ForRelation(r, tx, nil, geomstore.DetailBounds),
		geometry.Bbox{South: 49, West: 6, North: 52, East: 9})

	center := geomstore.ForRelation(r, tx, nil, geomstore.DetailCenter)
	if c, _ := center.Center(); c.Lat != 50.5 || c.Lon != 7.5 {
		t.Errorf("Center() = %+v, want 50.5/7.5", c)
	}
}

// TestForRelationBoundsHasAnAntimeridianRule pins the other half of the C++
// inconsistency TestForWayBoundsHasNoAntimeridianRule names: the relation
// fold does re-read the longitudes when the span reaches 180 degrees, and its
// trigger is >= 180 where calc_bounds' is > 180.
func TestForRelationBoundsHasAnAntimeridianRule(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50, Lon: 179})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51, Lon: -179})
	r := datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 1}, {Type: "node", Ref: 2},
	}}
	wantBbox(t, geomstore.ForRelation(r, tx, nil, geomstore.DetailBounds),
		geometry.Bbox{South: 50, West: 179, North: 51, East: -179})
}

func TestForRelationOfNoResolvableMemberIsNull(t *testing.T) {
	tx := fixture()
	r := datatypes.RelationSkeleton{ID: 22, Members: []datatypes.RelationMember{
		{Type: "relation", Ref: 21},
	}}
	if g := geomstore.ForRelation(r, tx, nil, geomstore.DetailBounds); g.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v, want KindNull", g.Kind())
	}
}

// --- the s/w/n/e clip -----------------------------------------------------

// clipFixture is a way of five nodes running west to east along one parallel,
// so that a narrow clip box can be put over the middle of it.
func clipFixture() (*store.MemTransaction, datatypes.WaySkeleton) {
	tx := store.NewMemTransaction()
	for i, lon := range []float64{0, 1, 2, 3, 4} {
		tx.PutNode(datatypes.NodeSkeleton{ID: datatypes.ObjectID(i + 1), Lat: 50, Lon: lon})
	}
	return tx, datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3, 4, 5}}
}

func knownLons(pos []geometry.Position) []float64 {
	var lons []float64
	for _, p := range pos {
		if p.Known {
			lons = append(lons, p.Lon)
		}
	}
	return lons
}

// TestClipKeepsThePositionsTheBoxCanSee pins Way_Bbox_Geometry_Store: a
// position outside the box survives when a neighbour is inside it, so the
// segment that crosses the box's edge still has both of its ends.
func TestClipKeepsThePositionsTheBoxCanSee(t *testing.T) {
	tx, w := clipFixture()
	clip := geometry.Bbox{South: 49, West: 1.5, North: 51, East: 2.5}
	got := geomstore.ForWay(w, tx, &clip, geomstore.DetailFull).Positions()
	if len(got) != 5 {
		t.Fatalf("Positions() = %v, want all five kept as positions", got)
	}
	// Longitude 2 is inside; 1 and 3 are its neighbours; 0 and 4 are neither
	// inside nor next to one inside, and their segments miss the box.
	want := []float64{1, 2, 3}
	lons := knownLons(got)
	if len(lons) != len(want) {
		t.Fatalf("known longitudes %v, want %v", lons, want)
	}
	for i := range want {
		if lons[i] != want[i] {
			t.Fatalf("known longitudes %v, want %v", lons, want)
		}
	}
}

// TestClipKeepsASegmentThatCrossesTheBox pins the second half of the same
// rule: neither end of the segment is inside the box, but the segment runs
// through it, so both ends are kept.
func TestClipKeepsASegmentThatCrossesTheBox(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 4})
	w := datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2}}

	clip := geometry.Bbox{South: 49, West: 1.5, North: 51, East: 2.5}
	got := geomstore.ForWay(w, tx, &clip, geomstore.DetailFull).Positions()
	if lons := knownLons(got); len(lons) != 2 {
		t.Errorf("known longitudes %v, want both ends kept", lons)
	}
}

// TestClipOfARelationsWayMemberHasNoSegmentTest pins the C++'s asymmetry:
// Relation_Geometry_Store drops a position only when neither it nor either
// neighbour is inside the box, and never asks whether a segment crosses it.
// The way of TestClipKeepsASegmentThatCrossesTheBox therefore loses both ends
// when it is a relation member.
func TestClipOfARelationsWayMemberHasNoSegmentTest(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 4})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2}})
	r := datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 10},
	}}

	clip := geometry.Bbox{South: 49, West: 1.5, North: 51, East: 2.5}
	comps := geomstore.ForRelation(r, tx, &clip, geomstore.DetailFull).Components()
	if lons := knownLons(comps[0].Positions()); len(lons) != 0 {
		t.Errorf("known longitudes %v, want none", lons)
	}
}

// TestClipDropsANodeMemberOutsideTheBox pins the node half of
// Relation_Geometry_Store::get_geometry.
func TestClipDropsANodeMemberOutsideTheBox(t *testing.T) {
	tx := fixture()
	r := relationOf(t, tx, 20)
	clip := geometry.Bbox{South: 51.5, West: 5, North: 52.5, East: 7}
	comps := geomstore.ForRelation(r, tx, &clip, geomstore.DetailFull).Components()
	// Node 4 is at 49/9, well outside.
	if comps[0].Kind() != geometry.KindNull {
		t.Errorf("the node member's component = %v, want KindNull", comps[0].Kind())
	}
}

// TestClipDropsAWayTheBoxCannotSeeAtAll pins the end of the rule: a way that
// is nowhere near the box keeps every position and no coordinate, so it still
// prints its node references and nothing else.
func TestClipDropsAWayTheBoxCannotSeeAtAll(t *testing.T) {
	tx, w := clipFixture()
	clip := geometry.Bbox{South: 10, West: 10, North: 11, East: 11}
	got := geomstore.ForWay(w, tx, &clip, geomstore.DetailFull).Positions()
	if len(got) != 5 {
		t.Fatalf("Positions() = %v, want all five kept as positions", got)
	}
	if lons := knownLons(got); len(lons) != 0 {
		t.Errorf("known longitudes %v, want none", lons)
	}
}

// TestClipTreatsAnUnknownPositionAsOutside pins that a position with no
// coordinate is outside every box and takes part in no segment, so it neither
// saves a neighbour nor is saved by one.
func TestClipTreatsAnUnknownPositionAsOutside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50, Lon: 0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 50, Lon: 4})
	// Node 2 is not in the store.
	w := datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}}

	clip := geometry.Bbox{South: 49, West: 1.5, North: 51, East: 2.5}
	got := geomstore.ForWay(w, tx, &clip, geomstore.DetailFull).Positions()
	if len(got) != 3 {
		t.Fatalf("Positions() = %v, want three", got)
	}
	// Without the missing node in the middle these two ends would be kept by
	// the segment test (TestClipKeepsASegmentThatCrossesTheBox); with it
	// there is no segment between them to cross the box.
	if lons := knownLons(got); len(lons) != 0 {
		t.Errorf("known longitudes %v, want none", lons)
	}
}

// TestClipOfARelationsWayMemberKeepsANeighbour pins the middle of the
// relation rule: a position outside the box survives when either neighbour is
// inside it.
func TestClipOfARelationsWayMemberKeepsANeighbour(t *testing.T) {
	tx, w := clipFixture()
	tx.PutWay(w)
	r := datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 10},
	}}
	clip := geometry.Bbox{South: 49, West: 1.5, North: 51, East: 2.5}
	comps := geomstore.ForRelation(r, tx, &clip, geomstore.DetailFull).Components()
	want := []float64{1, 2, 3}
	lons := knownLons(comps[0].Positions())
	if len(lons) != len(want) {
		t.Fatalf("known longitudes %v, want %v", lons, want)
	}
	for i := range want {
		if lons[i] != want[i] {
			t.Fatalf("known longitudes %v, want %v", lons, want)
		}
	}
}

// TestClipOfARelationsWayMemberDropsTheMiddle pins the loop between the
// relation rule's two end checks: a position with a neighbour inside the box
// on neither side loses its coordinates.
func TestClipOfARelationsWayMemberDropsTheMiddle(t *testing.T) {
	tx, w := clipFixture()
	tx.PutWay(w)
	r := datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 10},
	}}
	clip := geometry.Bbox{South: 49, West: -0.5, North: 51, East: 0.5}
	comps := geomstore.ForRelation(r, tx, &clip, geomstore.DetailFull).Components()
	want := []float64{0, 1}
	lons := knownLons(comps[0].Positions())
	if len(lons) != len(want) {
		t.Fatalf("known longitudes %v, want %v", lons, want)
	}
	for i := range want {
		if lons[i] != want[i] {
			t.Fatalf("known longitudes %v, want %v", lons, want)
		}
	}
}

// TestClipOffKeepsANodeMember pins that matches_bbox' own "north below south
// means the box is off" guard is reachable, not only its callers'. The node
// half of Relation_Geometry_Store::get_geometry calls it with no guard of its
// own (relation_geometry_store.cc:156-161).
func TestClipOffKeepsANodeMember(t *testing.T) {
	tx := fixture()
	r := relationOf(t, tx, 20)
	clip := geometry.Bbox{South: 1, West: 0, North: 0, East: 0}
	comps := geomstore.ForRelation(r, tx, &clip, geomstore.DetailFull).Components()
	if comps[0].Kind() != geometry.KindPoint {
		t.Errorf("the node member's component = %v, want KindPoint", comps[0].Kind())
	}
}

// TestClipWithABoxCrossingTheDateLine pins matches_bbox' own antimeridian
// branch: a box whose east is smaller than its west holds the longitudes
// outside the [west, east] range rather than inside it.
func TestClipWithABoxCrossingTheDateLine(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50, Lon: 179.5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: -179.5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 50, Lon: 0})
	r := datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 1}, {Type: "node", Ref: 2}, {Type: "node", Ref: 3},
	}}
	clip := geometry.Bbox{South: 49, West: 179, North: 51, East: -179}
	comps := geomstore.ForRelation(r, tx, &clip, geomstore.DetailFull).Components()
	if comps[0].Kind() != geometry.KindPoint || comps[1].Kind() != geometry.KindPoint {
		t.Errorf("the two members next to the date line should be inside the box")
	}
	if comps[2].Kind() != geometry.KindNull {
		t.Errorf("the member at longitude 0 should be outside it")
	}
}

// TestClipWithNorthBelowSouthIsOff pins the C++'s "the box is off"
// convention, which its default attribute values (south=1, north=0) rely on.
func TestClipWithNorthBelowSouthIsOff(t *testing.T) {
	tx, w := clipFixture()
	clip := geometry.Bbox{South: 1, West: 0, North: 0, East: 0}
	got := geomstore.ForWay(w, tx, &clip, geomstore.DetailFull).Positions()
	if lons := knownLons(got); len(lons) != 5 {
		t.Errorf("known longitudes %v, want all five", lons)
	}
}

// --- Polyline -------------------------------------------------------------

// TestPolylineDropsWhatTheStoreDoesNotHold pins the lookup the geo-filtering
// statements want, which is not the printing one: a node the store cannot
// resolve is left out entirely, joining its two neighbours into one segment.
func TestPolylineDropsWhatTheStoreDoesNotHold(t *testing.T) {
	tx := fixture()
	got := geomstore.Polyline(wayOf(t, tx, 11), tx)
	if len(got) != 2 {
		t.Fatalf("Polyline() = %v, want two points", got)
	}
	if got[0].Lon != 7 || got[1].Lon != 8 {
		t.Errorf("Polyline() = %v", got)
	}
	if geomstore.Polyline(wayOf(t, tx, 10), nil) != nil {
		t.Error("no transaction should give no points")
	}
}
