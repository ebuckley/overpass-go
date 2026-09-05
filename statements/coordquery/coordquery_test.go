package coordquery

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func squareRing(minLat, maxLat, minLon, maxLon float64) []geo.Point {
	return []geo.Point{
		{Lat: minLat, Lon: minLon},
		{Lat: minLat, Lon: maxLon},
		{Lat: maxLat, Lon: maxLon},
		{Lat: maxLat, Lon: minLon},
	}
}

// putSquareWay writes a closed square way of id `id` into tx: an implicit
// area, which is what coord-query answers with since Phase 19.
func putSquareWay(tx *store.MemTransaction, id datatypes.ObjectID, minLat, maxLat, minLon, maxLon float64) {
	corners := [][2]float64{{minLat, minLon}, {minLat, maxLon}, {maxLat, maxLon}, {maxLat, minLon}}
	refs := make([]datatypes.ObjectID, 0, 5)
	for i, c := range corners {
		nodeID := id*100 + datatypes.ObjectID(i)
		tx.PutNode(datatypes.NodeSkeleton{ID: nodeID, Lat: c[0], Lon: c[1]})
		refs = append(refs, nodeID)
	}
	refs = append(refs, refs[0])
	tx.PutWay(datatypes.WaySkeleton{ID: id, NodeRefs: refs})
}

func wayIDs(set *datatypes.Set) map[datatypes.ObjectID]bool {
	ids := map[datatypes.ObjectID]bool{}
	for _, ws := range set.Ways {
		for _, w := range ws {
			ids[w.ID] = true
		}
	}
	return ids
}

// --- the implicit-area path -----------------------------------------------

func TestSingleCoordFindsTheClosedWayAroundIt(t *testing.T) {
	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 50.5001, 7.5, 7.5001)
	putSquareWay(tx, 2, 60.5, 60.5001, 7.5, 7.5001)
	// An open way over the same corners is never an area
	// (coord_query.cc:197-204's Closedness_Predicate).
	tx.PutWay(datatypes.WaySkeleton{ID: 3, NodeRefs: []datatypes.ObjectID{100, 101, 102, 103}})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	s := New(1, map[string]string{"lat": "50.50005", "lon": "7.50005"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	ids := wayIDs(rman.GetSet("_"))
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only way 1, got %+v", ids)
	}
}

func TestFromModeUnionsTheWaysHitDeduplicated(t *testing.T) {
	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 50.5001, 7.5, 7.5001)
	putSquareWay(tx, 2, 60.5, 60.5001, 7.5, 7.5001)
	putSquareWay(tx, 3, 20.5, 20.5001, 7.5, 7.5001) // hit by nothing

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	fromSet := datatypes.NewSet()
	fromSet.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Lat: 50.50005, Lon: 7.50005}, // inside way 1
		{ID: 2, Lat: 60.50005, Lon: 7.50005}, // inside way 2
		{ID: 3, Lat: 50.50005, Lon: 7.50005}, // inside way 1 again (dedup check)
		{ID: 4, Lat: 5, Lon: 5},              // inside nothing
	}
	rman.SwapSet("nodeset", fromSet)

	s := New(1, map[string]string{"from": "nodeset"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	ids := wayIDs(rman.GetSet("_"))
	if len(ids) != 2 || !ids[1] || !ids[2] {
		t.Fatalf("expected exactly ways 1 and 2, got %+v", ids)
	}
}

// TestBorderCountsAsCovered pins move_covering_ways' own test
// (tilewise_geometry.h:1046-1047): status != outside, so a point exactly on
// the border is covered.
func TestBorderCountsAsCovered(t *testing.T) {
	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 50.5001, 7.5, 7.5001)

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	s := New(1, map[string]string{"lat": "50.5", "lon": "7.50005"}, gs)
	s.Execute(rman)

	if ids := wayIDs(rman.GetSet("_")); !ids[1] {
		t.Fatalf("expected a point on the border to be covered, got %+v", ids)
	}
}

// --- the invented named-set half ------------------------------------------

// TestAreasAttributeStillTestsRings pins the attribute this rewrite invented
// in Phase 6 and kept in Phase 19: a named set of datatypes.Area, tested with
// geo.PointInRings. It is empty by default, so QL's `is_in` never uses it.
func TestAreasAttributeStillTestsRings(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{
		{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}},
		{ID: 2, Rings: [][]geo.Point{squareRing(20, 30, 20, 30)}},
	}
	rman.SwapSet("candidates", areaSet)

	s := New(1, map[string]string{"lat": "5", "lon": "5", "areas": "candidates"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	areas := rman.GetSet("_").Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || areas[0].ID != 1 {
		t.Fatalf("expected only area 1, got %+v", areas)
	}
}

// --- the constructor ------------------------------------------------------

// TestNoAttributeAtAllIsFromMode pins coord_query.cc:42-83: neither lat nor
// lon given is not an error, it is "read the input set", and `from` defaults
// to "_".
func TestNoAttributeAtAllIsFromMode(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("expected no static error, got %v", gs.Errors.StaticErrors())
	}

	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 50.5001, 7.5, 7.5001)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	pts := datatypes.NewSet()
	pts.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1, Lat: 50.50005, Lon: 7.50005}}
	rman.SwapSet("_", pts)

	s.Execute(rman)
	if ids := wayIDs(rman.GetSet("_")); !ids[1] {
		t.Fatalf("expected the default input set to be read, got %+v", ids)
	}
}

// TestLatWithoutLonIsAStaticError pins coord_query.cc:73-80: once either of
// the two is given, an empty one of the pair is rejected.
func TestLatWithoutLonIsAStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "5"}, gs)

	want := `For the attribute "lon" of the element "coord-query"` +
		` the only allowed values are floats between -180.0 and 180.0.`
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			return
		}
	}
	t.Fatalf("expected %q, got %v", want, gs.Errors.StaticErrors())
}

func TestOutOfRangeLatIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "500", "lon": "5"}, gs)

	want := `For the attribute "lat" of the element "coord-query"` +
		` the only allowed values are floats between -90.0 and 90.0.`
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			return
		}
	}
	t.Fatalf("expected %q, got %v", want, gs.Errors.StaticErrors())
}

func TestOutOfRangeLonIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "5", "lon": "500"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an out-of-range lon to record a static error")
	}
}
