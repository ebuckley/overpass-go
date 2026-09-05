// This file is the second whole-document corpus, and it is the one that
// belongs to the area subsystem.
//
// # Where the fixtures come from
//
// The C++ suite has a driver of its own for the area statements,
// src/test-bin/run_unittests_implicit_areas.sh:95-125. It builds a database
// out of osm-3s_testing/input/area/init.osm, runs each of the 34 query files
// beside it, and diffs each answer against osm-3s_testing/expected/area/.
// testdata/area/ is those three groups of files, verbatim and uncompressed:
// init.osm (64 KB), the 34 .ql inputs, and the 34 .out expected documents.
//
// The interesting part of that driver is what it does NOT do. Lines 99-100
// create the two area-database files empty:
//
//	touch run/area/area_tags_local.bin
//	touch run/area/area_blocks.bin
//
// and nothing ever runs the area updater. So no area is ever prepared, and
// every answer in this corpus comes out of the element database alone. The
// suite's own name for that is "implicit areas": a closed way is usable as an
// area without a row in the area database ever existing. geo/tilewise.go is
// the machinery, and PLAN.md Phase 19 says which statement reaches it how.
//
// The driver also normalizes the generator string out of each document
// (`sed 's/Overpass API [^ ]* [a-f0-9]*/Overpass API/g'`, line 121). This
// rewrite's output.XML already writes the bare name, so the .out files are
// compared here with nothing normalized on either side.
package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
)

// areaSkipped names the cases this rewrite does not answer the way the C++
// does, with the reason. Every other .ql file in testdata/area is run.
var areaSkipped = map[string]string{}

// TestAreaCorpus runs every .ql file of the C++ suite's implicit-area corpus
// and compares the whole serialized document with the .out file the C++
// engine produced for it.
func TestAreaCorpus(t *testing.T) {
	tx := areaStore(t)

	names, err := filepath.Glob("testdata/area/*.ql")
	if err != nil {
		t.Fatalf("listing the corpus: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("no .ql files in testdata/area")
	}

	for _, path := range names {
		name := strings.TrimSuffix(filepath.Base(path), ".ql")
		t.Run(name, func(t *testing.T) {
			if why, ok := areaSkipped[name]; ok {
				t.Skip(why)
			}
			query := readFixture(t, path)
			want := readFixture(t, "testdata/area/"+name+".out")

			var got strings.Builder
			res, err := engine.RunQL(query, tx, &got, engine.Options{})
			if err != nil {
				t.Fatalf("runtime error: %v", err)
			}
			if res.Errors.HasStaticError() {
				t.Fatalf("static errors: %v", res.Errors.StaticErrors())
			}

			if got.String() != want {
				t.Errorf("output differs from the C++ engine's.\nquery:\n%s\n%s",
					query, firstDifference(want, got.String()))
			}
		})
	}
}

// areaStore loads init.osm once and shares it: every case in this file reads
// it without modifying it.
var (
	areaOnce sync.Once
	areaTx   *store.MemTransaction
	areaErr  error
)

func areaStore(t *testing.T) *store.MemTransaction {
	t.Helper()
	areaOnce.Do(func() {
		f, err := os.Open("testdata/area/init.osm")
		if err != nil {
			areaErr = err
			return
		}
		defer f.Close()
		areaTx, areaErr = store.LoadOSMXML(f)
	})
	if areaErr != nil {
		t.Fatalf("loading the area corpus dataset: %v", areaErr)
	}
	return areaTx
}

// TestAreaDatasetShape pins that the checked-in init.osm is the one the
// expected documents were computed against.
func TestAreaDatasetShape(t *testing.T) {
	nodes, ways, relations := areaStore(t).Counts()
	if nodes != 410 || ways != 31 || relations != 10 {
		t.Fatalf("expected init.osm's 410/31/10, got %d/%d/%d", nodes, ways, relations)
	}
}
