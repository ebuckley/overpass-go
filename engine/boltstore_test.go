// This file is the other half of boltstore's acceptance test, and PLAN.md's
// storage-seam entry names it: `storetest.Run` plus the whole engine corpus,
// unchanged.
//
// store/boltstore/boltstore_test.go runs the conformance suite, which pins
// the six methods of the interface one at a time. This file runs every case
// of all three corpora a second time, against the same fixtures, with the
// data in a bbolt file instead of a Go map. Nothing is translated and no
// expected file is different: the documents must be the same bytes, because
// the backend is not supposed to be visible from here at all.
//
// It is the check the conformance suite cannot give. The suite asserts what
// the interface promises; this asserts that the promise was enough — that no
// statement quietly depended on something MemTransaction does and bbolt does
// not, such as the identity of a returned map or the order of a scan under a
// Selection.
//
// # Why this is the only place package engine sees bbolt
//
// The import is in a _test.go file, so `go build ./...` of the engine proper
// is still dependency-free, which is the dependency rule PLAN.md sets for
// this step. A program that wants the backend imports store/boltstore
// itself.
package engine_test

import (
	"iter"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

// boltFixture is the C++ generator's dataset written to a bbolt database
// once, and one read transaction on it shared by every case below. A read
// transaction is a snapshot, so sharing it is safe and is also the intended
// shape: one transaction for the length of one query, and these are all
// reads of one unchanging store.
//
// Sharing it also depends on the one promise boltstore.Tx does not make:
// the type is for one goroutine at a time, because a decoding failure
// writes its err field with no synchronization. No case here calls
// t.Parallel, and none may while they share this transaction.
var (
	boltOnce sync.Once
	boltDir  string
	boltDB   *boltstore.DB
	boltTx   *boltstore.Tx
	boltErr  error
)

func boltFixture(t *testing.T) store.Transaction {
	t.Helper()
	boltOnce.Do(func() {
		// Not t.TempDir: that belongs to whichever test arrived first and
		// is removed when *it* ends, while this transaction stays open for
		// every later one. TestMain removes this directory instead, after
		// the whole run.
		var dir string
		if dir, boltErr = os.MkdirTemp("", "overpass-bolt-"); boltErr != nil {
			return
		}
		boltDir = dir
		if boltErr = boltstore.Create(filepath.Join(dir, "fixture.db"), fixtureStore(t), "mock-up-init"); boltErr != nil {
			return
		}
		if boltDB, boltErr = boltstore.Open(filepath.Join(dir, "fixture.db")); boltErr != nil {
			return
		}
		boltTx, boltErr = boltDB.Read()
	})
	if boltErr != nil {
		t.Fatalf("building the bbolt fixture: %v", boltErr)
	}
	return boltTx
}

// TestMain closes the shared file-backed fixtures and removes their
// directories. It exists only for that: a read transaction holds bbolt's
// mmap open, so leaving one behind would keep the file from being reclaimed
// for the length of the run.
//
// There are two such fixtures now: this file's, built by boltstore.Create,
// and writer_test.go's, built by the streaming writer.
func TestMain(m *testing.M) {
	code := m.Run()
	if boltTx != nil {
		boltTx.Close()
	}
	if boltDB != nil {
		boltDB.Close()
	}
	if boltDir != "" {
		os.RemoveAll(boltDir)
	}
	closeStreamedFixture()
	os.Exit(code)
}

// TestBoltGoldenAgainstCppFixtures is TestGoldenAgainstCppFixtures with the
// data in a file. Both front doors run, as they do there, because the parser
// and the backend are independent and a case that only ran one would leave
// half the pipeline unchecked.
func TestBoltGoldenAgainstCppFixtures(t *testing.T) {
	tx := boltFixture(t)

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
						t.Errorf("the bbolt backend answers differently from the C++ engine.\nquery:\n%s\n%s",
							form.src, firstDifference(want, got.String()))
					}
				})
			}
		})
	}
}

// boltRunQL and boltRunXML give the two front doors one signature, so that
// the loop above can hold both. strings.Builder rather than io.Writer only
// because that is what every case here writes into.
func boltRunQL(src string, tx store.Transaction, w *strings.Builder, opts engine.Options) (*engine.Result, error) {
	return engine.RunQL(src, tx, w, opts)
}

func boltRunXML(src string, tx store.Transaction, w *strings.Builder, opts engine.Options) (*engine.Result, error) {
	return engine.RunXML(src, tx, w, opts)
}

// bboxProbe records the node candidate hints that spatial statements send to
// the store. In forced mode it removes the hint, which makes the same Bolt
// transaction use its primary-bucket full scan.
type bboxProbe struct {
	store.Transaction
	forceFull bool
	nodeHints int
}

func (p *bboxProbe) Nodes(sel store.Selection) iter.Seq[datatypes.NodeSkeleton] {
	if sel.Bbox != nil {
		p.nodeHints++
		if p.forceFull {
			sel.Bbox = nil
		}
	}
	return p.Transaction.Nodes(sel)
}

// TestBoltSpatialStatementsMatchForcedFullScan verifies the four statement
// families that send conservative node bboxes to the store. The fixture has
// enough remote nodes to keep each local hint below the index work budget.
func TestBoltSpatialStatementsMatchForcedFullScan(t *testing.T) {
	src := store.NewMemTransaction()
	for _, node := range []datatypes.NodeSkeleton{
		{ID: 1, Lat: 0, Lon: 0}, {ID: 2, Lat: 0, Lon: 2},
		{ID: 3, Lat: 2, Lon: 2}, {ID: 4, Lat: 2, Lon: 0},
		{ID: 5, Lat: 1, Lon: 1}, {ID: 6, Lat: 1, Lon: 3},
	} {
		src.PutNode(node)
	}
	src.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1, 2, 3, 4, 1}})
	for id := datatypes.ObjectID(1000); id < 1200; id++ {
		src.PutNode(datatypes.NodeSkeleton{ID: id, Lat: -60 + float64(id%20), Lon: 80 + float64(id%30)})
	}

	path := filepath.Join(t.TempDir(), "spatial.db")
	if err := boltstore.Create(path, src, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	defer tx.Close()

	for _, tc := range []struct {
		name  string
		query string
		xml   bool
	}{
		{"bbox", `node(0,0,2,2); out ids;`, false},
		{"around", `node(around:160000,1,1); out ids;`, false},
		{"polygon", `node(poly:"0 0 0 2 2 2 2 0"); out ids;`, false},
		{"area", `<osm-script><id-query type="way" ref="100"/><area-query/><print mode="ids_only"/></osm-script>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := engine.RunQL
			if tc.xml {
				run = engine.RunXML
			}
			indexed := &bboxProbe{Transaction: tx}
			var indexedOut strings.Builder
			indexedResult, err := run(tc.query, indexed, &indexedOut, engine.Options{})
			if err != nil {
				t.Fatalf("indexed run: %v", err)
			}
			if indexedResult.Errors.HasStaticError() {
				t.Fatalf("indexed static errors: %v", indexedResult.Errors.StaticErrors())
			}
			forced := &bboxProbe{Transaction: tx, forceFull: true}
			var fullOut strings.Builder
			fullResult, err := run(tc.query, forced, &fullOut, engine.Options{})
			if err != nil {
				t.Fatalf("forced full scan: %v", err)
			}
			if fullResult.Errors.HasStaticError() {
				t.Fatalf("forced static errors: %v", fullResult.Errors.StaticErrors())
			}
			if indexed.nodeHints == 0 || forced.nodeHints == 0 {
				t.Fatalf("statement did not send a node bbox: indexed=%d forced=%d", indexed.nodeHints, forced.nodeHints)
			}
			if indexedOut.String() != fullOut.String() {
				t.Errorf("indexed output differs from forced full scan\nindexed:\n%s\nfull:\n%s", indexedOut.String(), fullOut.String())
			}
		})
	}
}

// TestBoltUnitCases is the per-statement corpus, every driver of it, against
// the same database. These are the cases that reach the statements this
// change touched most — recurse's parent lookups now go through
// store.WaysByNode, which is a prefix seek here and a full scan for
// MemTransaction, and the two must agree.
func TestBoltUnitCases(t *testing.T) {
	tx := boltFixture(t)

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
						t.Errorf("the bbolt backend answers differently from the C++ engine.\nquery:\n%s\n%s",
							src, firstDifference(want, payload))
					}
				})
			}
		})
	}
}

// TestBoltAreaCorpus is the implicit-area corpus, which needs its own
// database because it has its own dataset (init.osm, not the generator's).
//
// It is the corpus most likely to catch a backend fault that the others miss:
// every case of it is a geometry read, so every case makes one NodeByID call
// per node reference of every way it touches. That is the hot path the whole
// choice of bbolt was made for.
func TestBoltAreaCorpus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "area.db")
	if err := boltstore.Create(path, areaStore(t), ""); err != nil {
		t.Fatalf("building the area database: %v", err)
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
				t.Errorf("the bbolt backend answers differently from the C++ engine.\nquery:\n%s\n%s",
					query, firstDifference(want, got.String()))
			}
		})
	}

	if err := tx.Err(); err != nil {
		t.Errorf("the transaction recorded a decoding failure: %v", err)
	}
}

// TestBoltTransactionDecodedEverything is the assertion the other tests
// cannot make from inside a subtest: a corrupt value is dropped rather than
// reported, by the design store.Transaction forces (see boltstore's Err), so
// a codec fault could otherwise show up as nothing but a missing element in
// a document that happens to expect none.
func TestBoltTransactionDecodedEverything(t *testing.T) {
	tx := boltFixture(t)
	bolt, ok := tx.(*boltstore.Tx)
	if !ok {
		t.Fatalf("the fixture is a %T, not a bbolt transaction", tx)
	}
	// Read the whole store, so that every value has been through the codec
	// by the time Err is checked.
	for range bolt.Nodes(store.All()) {
	}
	for range bolt.Ways(store.All()) {
	}
	for range bolt.Relations(store.All()) {
	}
	if err := bolt.Err(); err != nil {
		t.Fatalf("a value of the fixture database did not decode: %v", err)
	}
}
