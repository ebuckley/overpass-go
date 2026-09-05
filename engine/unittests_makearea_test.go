// This file is the make_area driver of the C++'s per-statement corpus
// (src/overpass_api/statements/make_area.test.cc), and it is the one corpus
// where most of the driver cannot be run here at all. The doc comment says
// which of its five cases are left out and why.
//
// # Where the fixtures come from
//
// This driver has a dataset of its own, from a second standalone generator.
// It builds the same way generate_test_file.cc does:
//
//	g++ -O2 -o gentest_areas .../osm-backend/generate_test_file_areas.cc
//	./gentest_areas 40 input  > testdata/make_area/generate_test_file_areas_40.osm
//	./gentest_areas 40 result > testdata/make_area/make_area_4.xml
//
// The first is the dataset (checked in gzipped, 21 KB against 219 KB
// uncompressed, the same choice golden_test.go's dataset made). The second is
// the expected payload of case 4, and it is what
// src/test-bin/run_unittests_areas.sh:120-123 writes into
// expected/make_area_4/stdout.log before it runs the case. It is the
// generator's own answer, computed with no engine involved.
//
// # The four cases that are not here
//
// `make_area create` writes areas into the area database through an
// Area_Updater (make_area.test.cc:112-153) and prints nothing; there is
// nothing to compare, and no area database to write into.
//
// Cases 1, 2 and 3 print a grid of area counts that the driver's own
// evaluate_grid (make_area.test.cc:41-89) formats, interleaved with
// Print_Statement dumps of `<area>` elements. Both halves need the areas that
// `create` prepared: the counts come from coord-query reading AREA_BLOCKS,
// and the dumps are Area_Skeletons out of the AREAS index, with the ids and
// the tags a prepared area carries. Neither exists here (PLAN.md Phase 19),
// and the count grid is the test binary's own output format rather than the
// engine's, so there would be no engine answer to compare even with an area
// database.
//
// # The one case that is here, and what it translates
//
// Case 4 is `<area-query ref="2400000121"/><print/>`
// (make_area.test.cc:195-207). Area 2400000121 is way 121 pivoted
// (2400000000 + 121, pivot.cc:117-118), so the polygon is way 121's own
// geometry. This rewrite cannot reach it by id — that needs the by-id AREAS
// index — but it can reach the same polygon as an implicit area, which is
// what the translation below does. The route differs and the polygon does
// not, and the expected file is the generator's independent answer, so the
// comparison still says whether the tile machinery agrees with the C++ about
// which 381 nodes are inside a twelve-corner staircase.
package engine_test

import (
	"compress/gzip"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
)

// TestUnittestsMakeArea runs case 4 of the make_area driver.
func TestUnittestsMakeArea(t *testing.T) {
	tx := makeAreaStore(t)

	const ql = `way(121); node(area); out;`

	want := payloadOf(readFixture(t, "testdata/make_area/make_area_4.xml"))
	if want == "" {
		t.Fatal("the make_area_4 fixture is empty -- regenerate it, see this file's doc comment")
	}

	var got strings.Builder
	res, err := engine.RunQL(ql, tx, &got, engine.Options{Timestamp: "mock-up-init"})
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	if res.Errors.HasStaticError() {
		t.Fatalf("static errors: %v", res.Errors.StaticErrors())
	}

	if payload := payloadOf(got.String()); payload != want {
		t.Errorf("output differs from the C++ generator's.\nWhat the C++ driver builds:\n"+
			"<area-query ref=\"2400000121\"/><print/>\nTranslation:\n%s\n%s",
			ql, firstDifference(want, payload))
	}
}

// makeAreaStore loads this driver's own dataset once and shares it.
var (
	makeAreaOnce sync.Once
	makeAreaTx   *store.MemTransaction
	makeAreaErr  error
)

func makeAreaStore(t *testing.T) *store.MemTransaction {
	t.Helper()
	makeAreaOnce.Do(func() {
		f, err := os.Open("testdata/make_area/generate_test_file_areas_40.osm.gz")
		if err != nil {
			makeAreaErr = err
			return
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			makeAreaErr = err
			return
		}
		makeAreaTx, makeAreaErr = store.LoadOSMXML(gz)
	})
	if makeAreaErr != nil {
		t.Fatalf("loading the make_area dataset: %v", makeAreaErr)
	}
	return makeAreaTx
}
