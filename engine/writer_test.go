// This file runs the whole corpus a third time, over a database which the
// streaming writer built, and it is the whole-pipeline half of that
// writer's acceptance test. store/boltstore/writer_test.go is the other
// half: it runs the conformance suite, which names which of the six read
// methods is wrong. This file says only "a document differs", and it says
// it against bytes the C++ engine itself produced.
//
// It is engine/boltstore_test.go with one thing changed, and the one thing
// is the point. That file builds its database with boltstore.Create, from a
// MemTransaction which holds the whole extract. This one never builds a
// MemTransaction at all: the fixture goes from the gzipped XML file into
// store.ReadOSMXML, one element at a time, into a boltstore.Writer. That is
// the chain a country-sized ingest uses, and here it is checked against 503
// expected documents.
//
// Not one expected file is different. The reader, the sink and the writer
// are not supposed to be visible from here.
package engine_test

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

// streamedFixture is the C++ generator's dataset, streamed into a database
// and shared by every case below. The sharing rule of boltFixture applies
// here too: boltstore.Tx is for one goroutine at a time, so no case which
// uses this may call t.Parallel.
var (
	streamOnce sync.Once
	streamDir  string
	streamDB   *boltstore.DB
	streamTx   *boltstore.Tx
	streamErr  error
)

func streamedFixture(t *testing.T) store.Transaction {
	t.Helper()
	streamOnce.Do(func() {
		// Not t.TempDir, for the reason boltFixture gives: the directory
		// would belong to whichever test arrived first. TestMain removes
		// it after the whole run.
		var dir string
		if dir, streamErr = os.MkdirTemp("", "overpass-stream-"); streamErr != nil {
			return
		}
		streamDir = dir
		path := filepath.Join(dir, "fixture.db")
		if streamErr = streamOSMFile(t, "testdata/generate_test_file_40.osm.gz", path); streamErr != nil {
			return
		}
		if streamDB, streamErr = boltstore.Open(path); streamErr != nil {
			return
		}
		streamTx, streamErr = streamDB.Read()
	})
	if streamErr != nil {
		t.Fatalf("building the streamed fixture: %v", streamErr)
	}
	return streamTx
}

// closeStreamedFixture releases this file's shared database. TestMain, in
// engine/boltstore_test.go, calls it after the whole run: a read
// transaction holds bbolt's mmap open, and this one outlives every test
// which uses it.
func closeStreamedFixture() {
	if streamTx != nil {
		streamTx.Close()
	}
	if streamDB != nil {
		streamDB.Close()
	}
	if streamDir != "" {
		os.RemoveAll(streamDir)
	}
}

// streamOSMFile is the whole ingest chain in one function: a gzipped OSM XML
// file, a reader which holds one element, and a writer which holds no
// source at all. There is no MemTransaction anywhere in it.
func streamOSMFile(t *testing.T, src, dst string) error {
	t.Helper()
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	w, err := boltstore.NewWriter(dst, "mock-up-init")
	if err != nil {
		return err
	}
	if err := store.ReadOSMXML(gz, w); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// TestStreamedGoldenAgainstCppFixtures is the 21 whole-document cases, run
// through both front doors, over the streamed database.
func TestStreamedGoldenAgainstCppFixtures(t *testing.T) {
	tx := streamedFixture(t)

	for _, tc := range goldenCases {
		t.Run(fixtureName(tc.n), func(t *testing.T) {
			want := readFixture(t, "testdata/expected/"+fixtureName(tc.n)+".xml")

			for _, form := range []struct {
				name string
				src  string
				run  func(string, store.Transaction, *strings.Builder, engine.Options) (*engine.Result, error)
			}{
				{"ql", tc.ql, boltRunQL},
				{"xml", tc.xml, boltRunXML},
			} {
				t.Run(form.name, func(t *testing.T) {
					var got strings.Builder
					res, err := form.run(form.src, tx, &got, engine.Options{Timestamp: "mock-up-init"})
					if err != nil {
						t.Fatalf("runtime error: %v", err)
					}
					if res.Errors.HasStaticError() {
						t.Fatalf("static errors: %v", res.Errors.StaticErrors())
					}
					if got.String() != want {
						t.Errorf("the streaming writer's database answers differently from the C++ engine.\nquery:\n%s\n%s",
							form.src, firstDifference(want, got.String()))
					}
				})
			}
		})
	}
}

// TestStreamedUnitCases is the per-statement corpus over the same database.
func TestStreamedUnitCases(t *testing.T) {
	tx := streamedFixture(t)

	for _, driver := range unitDrivers() {
		t.Run(driver.name, func(t *testing.T) {
			for _, tc := range driver.cases {
				name := driver.name + "_" + strconv.Itoa(tc.n)
				t.Run(name, func(t *testing.T) {
					reduce := payloadOf
					if tc.sorted {
						reduce = sortedElementsOf
					}
					want := reduce(readFixture(t, "testdata/expected_statements/"+name+".xml"))

					src, isXML := tc.source()
					run := engine.RunQL
					if isXML {
						run = engine.RunXML
					}

					var got strings.Builder
					res, err := run(src, tx, &got, engine.Options{Timestamp: "mock-up-init"})
					if err != nil {
						t.Fatalf("runtime error: %v", err)
					}
					if res.Errors.HasStaticError() {
						t.Fatalf("static errors: %v", res.Errors.StaticErrors())
					}
					if payload := reduce(got.String()); payload != want {
						t.Errorf("the streaming writer's database answers differently from the C++ engine.\nquery:\n%s\n%s",
							src, firstDifference(want, payload))
					}
				})
			}
		})
	}
}

// TestStreamedAreaCorpus is the implicit-area corpus, which has its own
// dataset and therefore its own database. It is the corpus most likely to
// catch a writer fault the others miss: every case of it is a geometry read,
// so every case makes one NodeByID call per node reference of every way it
// touches.
func TestStreamedAreaCorpus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "area.db")

	f, err := os.Open("testdata/area/init.osm")
	if err != nil {
		t.Fatalf("opening the area dataset: %v", err)
	}
	defer f.Close()
	w, err := boltstore.NewWriter(path, "")
	if err != nil {
		t.Fatalf("building the area database: %v", err)
	}
	if err := store.ReadOSMXML(f, w); err != nil {
		w.Close()
		t.Fatalf("reading the area dataset: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("writing the area database: %v", err)
	}

	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("opening the area database: %v", err)
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		t.Fatalf("reading the area database: %v", err)
	}
	defer tx.Close()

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
				t.Errorf("the streaming writer's database answers differently from the C++ engine.\nquery:\n%s\n%s",
					query, firstDifference(want, got.String()))
			}
		})
	}

	if err := tx.Err(); err != nil {
		t.Errorf("the transaction recorded a decoding failure: %v", err)
	}
}

// TestStreamedTransactionDecodedEverything is the assertion a subtest cannot
// make: a corrupt value is dropped rather than reported, so a writer fault
// could otherwise be nothing but a missing element in a document which
// expects none.
func TestStreamedTransactionDecodedEverything(t *testing.T) {
	tx := streamedFixture(t)
	bolt, ok := tx.(*boltstore.Tx)
	if !ok {
		t.Fatalf("the fixture is a %T, not a bbolt transaction", tx)
	}
	for range bolt.Nodes(store.All()) {
	}
	for range bolt.Ways(store.All()) {
	}
	for range bolt.Relations(store.All()) {
	}
	if err := bolt.Err(); err != nil {
		t.Fatalf("a value of the streamed database did not decode: %v", err)
	}
}
