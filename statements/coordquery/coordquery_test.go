package coordquery

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/diagnostics"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/statement"
	"overpass-go/store"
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

func TestSingleCoordInsideOneOfTwoAreasReturnsJustThatArea(t *testing.T) {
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

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 1 || areas[0].ID != 1 {
		t.Fatalf("expected only area 1, got %+v", areas)
	}
}

func TestFromModeUnionsAreasHitDeduplicated(t *testing.T) {
	tx := store.NewMemTransaction()
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)

	fromSet := datatypes.NewSet()
	fromSet.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Lat: 5, Lon: 5},   // inside area A
		{ID: 2, Lat: 25, Lon: 25}, // inside area B
		{ID: 3, Lat: 5, Lon: 5},   // inside area A again (dedup check)
		{ID: 4, Lat: 99, Lon: 99}, // inside nothing
	}
	rman.SwapSet("nodeset", fromSet)

	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{
		{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}},
		{ID: 2, Rings: [][]geo.Point{squareRing(20, 30, 20, 30)}},
		{ID: 3, Rings: [][]geo.Point{squareRing(40, 50, 40, 50)}}, // hit by nothing
	}
	rman.SwapSet("candidates", areaSet)

	s := New(1, map[string]string{"from": "nodeset", "areas": "candidates"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	got := rman.GetSet("_")
	areas := got.Areas[datatypes.UnindexedBucket]
	if len(areas) != 2 {
		t.Fatalf("expected exactly 2 areas (deduplicated union), got %+v", areas)
	}
	ids := map[datatypes.ObjectID]bool{}
	for _, a := range areas {
		ids[a.ID] = true
	}
	if !ids[1] || !ids[2] {
		t.Fatalf("expected areas 1 and 2 to both be present, got %+v", areas)
	}
}

func TestNeitherLatLonNorFromIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error when neither lat/lon nor from is set")
	}
	want := `coord-query: exactly one of "lat"/"lon" or "from" must be set.`
	found := false
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected error %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestLatWithoutLonIsTreatedAsUnset(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "5"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error when lat is given without lon and no from is set")
	}
}

func TestOutOfRangeLatIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "500", "lon": "5"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an out-of-range lat to record a static error")
	}
}

func TestOutOfRangeLonIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"lat": "5", "lon": "500"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an out-of-range lon to record a static error")
	}
}
