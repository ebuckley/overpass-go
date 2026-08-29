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
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"overpass-go/engine"
	"overpass-go/store"
	"overpass-go/store/boltstore"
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

// TestMain closes the shared fixture and removes its directory. It exists
// only for that: a read transaction holds bbolt's mmap open, so leaving one
// behind would keep the file from being reclaimed for the length of the run.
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

// TestBoltUnitCases is the per-statement corpus, every driver of it, against
// the same database. These are the cases that reach the statements this
// change touched most — recurse's parent lookups now go through
// store.WaysByNode, which is a prefix seek here and a full scan for
// MemTransaction, and the two must agree.
func TestBoltUnitCases(t *testing.T) {
	tx := boltFixture(t)

	var queryCases []unitCase
	queryCases = append(queryCases, queryTagCases...)
	queryCases = append(queryCases, queryBboxCases...)
	queryCases = append(queryCases, queryRegexCases...)
	queryCases = append(queryCases, queryMultiBboxCases...)
	queryCases = append(queryCases, queryFilterCases...)
	queryCases = append(queryCases, queryPreviousElementCases...)
	queryCases = append(queryCases, queryRecurseCases...)
	queryCases = append(queryCases, queryRoleRecurseCases...)
	queryCases = append(queryCases, queryIDCases...)
	queryCases = append(queryCases, queryCntLinkCases...)
	queryCases = append(queryCases, queryAroundCases...)

	for _, driver := range []struct {
		name  string
		cases []unitCase
	}{
		{"around", aroundCases},
		{"bbox_query", bboxQueryCases},
		{"complete", completeCases},
		{"convert", convertCases},
		{"difference", differenceCases},
		{"foreach", foreachCases},
		{"if", ifCases},
		{"make", makeCases},
		{"polygon_query", polygonQueryCases},
		{"print", printCases},
		{"query", queryCases},
		{"recurse", recurseCases},
		{"union", unionCases},
	} {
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
