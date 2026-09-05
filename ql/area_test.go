// This file's tests are Phase 10f's coverage of the area-subsystem QL forms:
// the is_in/map_to_area statements (area.go) and the area/pivot criterion
// makers. Like parser_test.go it lives in package ql_test and shares its
// helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/statements/areaquery"
	_ "github.com/ebuckley/overpass-go/statements/coordquery"
	_ "github.com/ebuckley/overpass-go/statements/maptoarea"
	_ "github.com/ebuckley/overpass-go/statements/pivot"
)

// squareArea is a 1x1-degree area with its lower-left corner at (lat, lon).
func squareArea(id datatypes.ObjectID, lat, lon float64) datatypes.Area {
	return datatypes.Area{
		ID: id,
		Rings: [][]geo.Point{{
			{Lat: lat, Lon: lon},
			{Lat: lat, Lon: lon + 1},
			{Lat: lat + 1, Lon: lon + 1},
			{Lat: lat + 1, Lon: lon},
		}},
	}
}

// --- is_in ----------------------------------------------------------------

// putSquareWay writes a closed square way of id `id`, with its lower-left
// corner at (lat, lon) and a side of one ten-thousandth of a degree, into tx.
// A closed way is what `is_in` answers with since Phase 19 — it is an
// implicit area, and it needs no area database.
func putSquareWay(tx *store.MemTransaction, id datatypes.ObjectID, lat, lon float64) {
	const side = 0.0001
	corners := [][2]float64{{lat, lon}, {lat, lon + side}, {lat + side, lon + side}, {lat + side, lon}}
	refs := make([]datatypes.ObjectID, 0, 5)
	for i, c := range corners {
		nodeID := id*100 + datatypes.ObjectID(i)
		tx.PutNode(datatypes.NodeSkeleton{ID: nodeID, Lat: c[0], Lon: c[1]})
		refs = append(refs, nodeID)
	}
	refs = append(refs, refs[0])
	tx.PutWay(datatypes.WaySkeleton{ID: id, NodeRefs: refs})
}

func TestIsInWithCoordinates(t *testing.T) {
	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 7.5)
	putSquareWay(tx, 2, 60.5, 7.5)

	stmt, gs := parseQL(`is_in(50.50005,7.50005);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "coord-query" {
		t.Fatalf("expected a coord-query statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	got := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("expected only the way containing (50.50005, 7.50005), got %+v", got)
	}
}

func TestIsInWithoutCoordinatesReadsItsInputSet(t *testing.T) {
	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 7.5)
	putSquareWay(tx, 2, 60.5, 7.5)

	stmt, gs := parseQL(`.pts is_in->.result;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "coord-query" {
		t.Fatalf("expected a coord-query statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	pts := datatypes.NewSet()
	pts.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1, Lat: 50.50005, Lon: 7.50005}}
	rman.SwapSet("pts", pts)

	stmt.Execute(rman)

	got := rman.GetSet("result").Ways[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("expected the way containing the input node, got %+v", got)
	}
}

// --- map_to_area ----------------------------------------------------------

func TestMapToArea(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`.src map_to_area->.areas;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "map-to-area" {
		t.Fatalf("expected a map-to-area statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Areas[datatypes.UnindexedBucket] = []datatypes.Area{squareArea(7, 50, 7)}
	rman.SwapSet("src", src)

	stmt.Execute(rman)

	if got := rman.GetSet("areas"); got == nil {
		t.Fatalf("expected a set published under \"areas\"")
	}
}

// --- the area criterion ---------------------------------------------------

func TestAreaCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.5, Lon: 7.5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 60.5, Lon: 7.5})

	stmt, gs := parseQL(`node(area.zone);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected area wrapped in a query (it never stands alone), got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	zone := datatypes.NewSet()
	zone.Areas[datatypes.UnindexedBucket] = []datatypes.Area{squareArea(1, 50, 7)}
	rman.SwapSet("zone", zone)

	stmt.Execute(rman)

	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only the node inside the area, got %+v", ids)
	}
}

// TestAreaCriterionByIDFindsNothing pins the documented Phase 19 gap: the
// "ref" form is accepted and validated exactly as area_query.cc:446-455
// validates it, and then finds nothing, because an area id needs the by-id
// AREAS index that only a prepared area database has. A "ref" also turns the
// implicit-area path off (areas_from_input, area_query.h:82), so the node
// inside the input way is not found either.
func TestAreaCriterionByIDFindsNothing(t *testing.T) {
	tx := store.NewMemTransaction()
	putSquareWay(tx, 1, 50.5, 7.5)
	tx.PutNode(datatypes.NodeSkeleton{ID: 9, Lat: 50.50005, Lon: 7.50005})

	stmt, gs := parseQL(`node(area:3600000001);`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	zone := datatypes.NewSet()
	if w, ok := tx.WayByID(1); ok {
		zone.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{w}
	}
	rman.SwapSet("_", zone)
	stmt.Execute(rman)

	if got := rman.GetSet("_").Nodes[datatypes.UnindexedBucket]; len(got) != 0 {
		t.Fatalf("expected no node from an area id, got %+v", got)
	}
}

// TestAreaCriterionRefMustBeAPositiveInteger pins area_query.cc:447-453's own
// message.
func TestAreaCriterionRefMustBeAPositiveInteger(t *testing.T) {
	_, gs := parseQL(`node(area:0);`)
	requireStaticError(t, gs,
		`For the attribute "ref" of the element "area-query" the only allowed values are positive integers.`)
}

// --- the pivot criterion --------------------------------------------------

// TestPivotCriterion pins Pivot_Constraint's own implicit-area line
// (pivot.cc:229): a query filtered by `pivot` answers with the input set's own
// ways, even with no area in it at all.
func TestPivotCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{1, 2, 1}})
	tx.PutWay(datatypes.WaySkeleton{ID: 2, NodeRefs: []datatypes.ObjectID{3, 4, 3}})

	stmt, gs := parseQL(`way(pivot.zone);`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	zone := datatypes.NewSet()
	if w, ok := tx.WayByID(1); ok {
		zone.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{w}
	}
	rman.SwapSet("zone", zone)
	stmt.Execute(rman)

	got := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("expected the input set's own way back, got %+v", got)
	}
}
