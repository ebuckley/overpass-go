// This file's tests are Phase 10f's coverage of the area-subsystem QL forms:
// the is_in/map_to_area statements (area.go) and the area/pivot criterion
// makers. Like parser_test.go it lives in package ql_test and shares its
// helpers.
package ql_test

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
	"overpass-go/store"

	_ "overpass-go/statements/areaquery"
	_ "overpass-go/statements/coordquery"
	_ "overpass-go/statements/maptoarea"
	_ "overpass-go/statements/pivot"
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

func TestIsInWithCoordinates(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`is_in(50.5,7.5);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "coord-query" {
		t.Fatalf("expected a coord-query statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areas := datatypes.NewSet()
	areas.Areas[datatypes.UnindexedBucket] = []datatypes.Area{
		squareArea(1, 50, 7),
		squareArea(2, 60, 7),
	}
	rman.SwapSet("_", areas)

	stmt.Execute(rman)

	got := rman.GetSet("_").Areas[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("expected only the area containing (50.5, 7.5), got %+v", got)
	}
}

func TestIsInWithoutCoordinatesReadsItsInputSet(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`.pts is_in->.result;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "coord-query" {
		t.Fatalf("expected a coord-query statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	pts := datatypes.NewSet()
	pts.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1, Lat: 50.5, Lon: 7.5}}
	rman.SwapSet("pts", pts)
	areas := datatypes.NewSet()
	areas.Areas[datatypes.UnindexedBucket] = []datatypes.Area{squareArea(1, 50, 7), squareArea(2, 60, 7)}
	rman.SwapSet("_", areas)

	stmt.Execute(rman)

	got := rman.GetSet("result").Areas[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("expected the area containing the input node, got %+v", got)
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

// TestAreaCriterionByIDSurfacesTheMissingAreaDatabase pins the documented
// Phase 6 gap: the "ref" form needs a by-id area database this rewrite has no
// equivalent of, so the attribute reaches area-query and is rejected there.
func TestAreaCriterionByIDSurfacesTheMissingAreaDatabase(t *testing.T) {
	_, gs := parseQL(`node(area:3600000001);`)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected the unsupported \"ref\" attribute to be reported")
	}
}

// --- the pivot criterion --------------------------------------------------

// TestPivotCriterionSurfacesTheMissingConstraint pins that the criterion
// itself resolves (it is not an "Unknown query clause") while the statement it
// builds is rejected by query -- statements/pivot doesn't port
// Pivot_Constraint, so pivot can't yet be used as a filter. See that
// package's criterion.go for why the criterion is registered regardless.
func TestPivotCriterionSurfacesTheMissingConstraint(t *testing.T) {
	_, gs := parseQL(`way(pivot.zone);`)
	requireStaticError(t, gs, "Element \"pivot\" cannot be subelement of element \"query\".")
}
