// This file is the acceptance test of the streaming writer: the same
// conformance suite the bulk load passes, plus the two rules the writer's
// doc comment states in two sentences, tested one at a time.
//
// The third check of the writer is not here and cannot be: the 503 cases of
// package engine, which run over a streaming-written database in
// engine/boltstore_test.go. This file localizes a fault to one of the six
// read methods; that one says the whole pipeline agrees with the C++.
package boltstore_test

import (
	"math/rand"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
	"github.com/ebuckley/overpass-go/store/storetest"
)

// stream writes the three lists through a Writer, in the order given, and
// returns a read transaction on the result.
func stream(t *testing.T, nodes []datatypes.NodeSkeleton, ways []datatypes.WaySkeleton, rels []datatypes.RelationSkeleton) *boltstore.Tx {
	t.Helper()

	path := filepath.Join(t.TempDir(), "stream.db")
	w, err := boltstore.NewWriter(path, "mock-up-init")
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	for _, n := range nodes {
		w.PutNode(n)
	}
	for _, way := range ways {
		w.PutWay(way)
	}
	for _, r := range rels {
		w.PutRelation(r)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	tx, err := db.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	t.Cleanup(func() {
		if err := tx.Err(); err != nil {
			t.Errorf("the transaction recorded a decoding failure: %v", err)
		}
		tx.Close()
	})
	return tx
}

// TestWriterConformance is the localization: every read method of a
// streaming-written database, one assertion at a time.
func TestWriterConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T,
		nodes []datatypes.NodeSkeleton,
		ways []datatypes.WaySkeleton,
		rels []datatypes.RelationSkeleton,
	) store.Transaction {
		return stream(t, nodes, ways, rels)
	})
}

func TestSmallSortBudgetMatchesLargeBudget(t *testing.T) {
	var nodes []datatypes.NodeSkeleton
	var ways []datatypes.WaySkeleton
	var rels []datatypes.RelationSkeleton
	for i := 1; i <= 100; i++ {
		id := datatypes.ObjectID(101 - i) // force non-ascending postings
		nodes = append(nodes, datatypes.NodeSkeleton{ID: id, Lat: float64(i), Lon: float64(i)})
		ways = append(ways, datatypes.WaySkeleton{ID: id, NodeRefs: []datatypes.ObjectID{id, 1, id}})
		rels = append(rels, datatypes.RelationSkeleton{ID: id, Members: []datatypes.RelationMember{{Type: "node", Ref: id}, {Type: "way", Ref: id}}})
	}
	write := func(opts boltstore.WriterOptions) *boltstore.Tx {
		path := filepath.Join(t.TempDir(), "sorted.db")
		w, err := boltstore.NewWriterWithOptions(path, "", opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			w.PutNode(n)
		}
		for _, way := range ways {
			w.PutWay(way)
		}
		for _, rel := range rels {
			w.PutRelation(rel)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		db, err := boltstore.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		tx, err := db.Read()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Close() })
		return tx
	}
	assertSameContents(t, write(boltstore.WriterOptions{SortMemoryBytes: 64, TempDir: t.TempDir()}), write(boltstore.WriterOptions{SortMemoryBytes: 1 << 20, TempDir: t.TempDir()}))
}

func TestWriterSetOSMBaseAfterOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "base.db")
	w, err := boltstore.NewWriter(path, "")
	if err != nil {
		t.Fatal(err)
	}
	w.SetOSMBase("2026-08-27T20:21:06Z")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := db.OSMBase(); got != "2026-08-27T20:21:06Z" {
		t.Fatalf("OSMBase = %q", got)
	}
}

// TestWriterAndCreateAgree pins the sentence "the database it makes is the
// database Create makes": no reader can tell which one wrote it.
func TestWriterAndCreateAgree(t *testing.T) {
	nodes, ways, rels := rich()

	src := store.NewMemTransaction()
	for _, n := range nodes {
		src.PutNode(n)
	}
	for _, w := range ways {
		src.PutWay(w)
	}
	for _, r := range rels {
		src.PutRelation(r)
	}

	bulkPath := filepath.Join(t.TempDir(), "bulk.db")
	if err := boltstore.Create(bulkPath, src, "mock-up-init"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	bulkDB, err := boltstore.Open(bulkPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer bulkDB.Close()
	bulk, err := bulkDB.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	defer bulk.Close()

	assertSameContents(t, bulk, stream(t, nodes, ways, rels))
}

// TestOrderIsAHintAndNotARequirement is the test of the first of the
// writer's two rules, and it is deliberately the only thing it asserts. The
// same elements are written twice, once ascending and once shuffled, and the
// two databases must hold exactly the same elements. The size of the file
// and the time of the write may differ, and this says nothing about either.
func TestOrderIsAHintAndNotARequirement(t *testing.T) {
	var nodes []datatypes.NodeSkeleton
	var ways []datatypes.WaySkeleton
	var rels []datatypes.RelationSkeleton
	for i := 1; i <= 400; i++ {
		id := datatypes.ObjectID(i)
		nodes = append(nodes, datatypes.NodeSkeleton{
			ID:   id,
			Lat:  -41.0 + float64(i)*0.001,
			Lon:  174.0 + float64(i)*0.001,
			Tags: map[string]string{"amenity": "cafe"},
		})
		if i%4 == 0 {
			ways = append(ways, datatypes.WaySkeleton{
				ID:       id,
				NodeRefs: []datatypes.ObjectID{id, id - 1, id},
			})
		}
		if i%50 == 0 {
			rels = append(rels, datatypes.RelationSkeleton{
				ID: id,
				Members: []datatypes.RelationMember{
					{Type: "node", Ref: id, Role: "via"},
					{Type: "way", Ref: id, Role: "outer"},
				},
			})
		}
	}

	sorted := stream(t, nodes, ways, rels)

	// A fixed seed, so that a failure is reproducible.
	rng := rand.New(rand.NewSource(1))
	shuffledNodes := slices.Clone(nodes)
	shuffledWays := slices.Clone(ways)
	shuffledRels := slices.Clone(rels)
	rng.Shuffle(len(shuffledNodes), func(i, j int) {
		shuffledNodes[i], shuffledNodes[j] = shuffledNodes[j], shuffledNodes[i]
	})
	rng.Shuffle(len(shuffledWays), func(i, j int) {
		shuffledWays[i], shuffledWays[j] = shuffledWays[j], shuffledWays[i]
	})
	rng.Shuffle(len(shuffledRels), func(i, j int) {
		shuffledRels[i], shuffledRels[j] = shuffledRels[j], shuffledRels[i]
	})

	assertSameContents(t, sorted, stream(t, shuffledNodes, shuffledWays, shuffledRels))
}

// TestOrderIsAHintForTheIndexesToo is the same rule for the three index
// buckets, which are the ones the order of the source scatters. It goes
// through the reverse-membership methods and the bbox selection, because
// those are what an index answers and a scan does not.
func TestOrderIsAHintForTheIndexesToo(t *testing.T) {
	nodes := []datatypes.NodeSkeleton{
		{ID: 30, Lat: 52.6, Lon: 13.5},
		{ID: 10, Lat: 52.5, Lon: 13.4},
		{ID: 20, Lat: -41.3, Lon: 174.8},
	}
	ways := []datatypes.WaySkeleton{
		{ID: 5, NodeRefs: []datatypes.ObjectID{30, 10}},
		{ID: 2, NodeRefs: []datatypes.ObjectID{10, 20}},
	}
	rels := []datatypes.RelationSkeleton{
		{ID: 9, Members: []datatypes.RelationMember{{Type: "way", Ref: 5}, {Type: "node", Ref: 10}}},
		{ID: 4, Members: []datatypes.RelationMember{{Type: "node", Ref: 20}}},
	}
	tx := stream(t, nodes, ways, rels)

	var wayIDs []datatypes.ObjectID
	for w := range tx.WaysByNode([]datatypes.ObjectID{10}) {
		wayIDs = append(wayIDs, w.ID)
	}
	if !slices.Equal(wayIDs, []datatypes.ObjectID{2, 5}) {
		t.Errorf("the ways of node 10: got %v, want [2 5]", wayIDs)
	}

	var relIDs []datatypes.ObjectID
	for r := range tx.RelationsByMember("node", []datatypes.ObjectID{10, 20}) {
		relIDs = append(relIDs, r.ID)
	}
	if !slices.Equal(relIDs, []datatypes.ObjectID{4, 9}) {
		t.Errorf("the relations of nodes 10 and 20: got %v, want [4 9]", relIDs)
	}

	// A box over Berlin, which the cell index answers. Nodes 10 and 30 are
	// inside it, and node 20 is in New Zealand.
	var inBox []datatypes.ObjectID
	for n := range tx.Nodes(store.WithinBbox(52.0, 13.0, 53.0, 14.0)) {
		inBox = append(inBox, n.ID)
	}
	for _, want := range []datatypes.ObjectID{10, 30} {
		if !slices.Contains(inBox, want) {
			t.Errorf("a box over Berlin lost node %d: got %v", want, inBox)
		}
	}
}

// assertSameContents compares two transactions element by element and tag by
// tag. It is what "no reader can tell which one wrote it" means through the
// interface.
func assertSameContents(t *testing.T, want, got store.Transaction) {
	t.Helper()

	wantNodes := slices.Collect(want.Nodes(store.All()))
	gotNodes := slices.Collect(got.Nodes(store.All()))
	if len(wantNodes) != len(gotNodes) {
		t.Fatalf("node count: got %d, want %d", len(gotNodes), len(wantNodes))
	}
	for i := range wantNodes {
		if !nodeEqual(wantNodes[i], gotNodes[i]) {
			t.Errorf("node %d: got %+v, want %+v", wantNodes[i].ID, gotNodes[i], wantNodes[i])
		}
	}

	wantWays := slices.Collect(want.Ways(store.All()))
	gotWays := slices.Collect(got.Ways(store.All()))
	if len(wantWays) != len(gotWays) {
		t.Fatalf("way count: got %d, want %d", len(gotWays), len(wantWays))
	}
	for i := range wantWays {
		if !wayEqual(wantWays[i], gotWays[i]) {
			t.Errorf("way %d: got %+v, want %+v", wantWays[i].ID, gotWays[i], wantWays[i])
		}
	}

	wantRels := slices.Collect(want.Relations(store.All()))
	gotRels := slices.Collect(got.Relations(store.All()))
	if len(wantRels) != len(gotRels) {
		t.Fatalf("relation count: got %d, want %d", len(gotRels), len(wantRels))
	}
	for i := range wantRels {
		if !relationEqual(wantRels[i], gotRels[i]) {
			t.Errorf("relation %d: got %+v, want %+v", wantRels[i].ID, gotRels[i], wantRels[i])
		}
	}
}

func nodeEqual(a, b datatypes.NodeSkeleton) bool {
	return a.ID == b.ID && a.Version == b.Version && a.Lat == b.Lat && a.Lon == b.Lon &&
		a.User == b.User && a.Timestamp == b.Timestamp && tagsEqual(a.Tags, b.Tags)
}

func wayEqual(a, b datatypes.WaySkeleton) bool {
	return a.ID == b.ID && a.Version == b.Version && a.User == b.User &&
		a.Timestamp == b.Timestamp && slices.Equal(a.NodeRefs, b.NodeRefs) &&
		tagsEqual(a.Tags, b.Tags)
}

func relationEqual(a, b datatypes.RelationSkeleton) bool {
	return a.ID == b.ID && a.Version == b.Version && a.User == b.User &&
		a.Timestamp == b.Timestamp && slices.Equal(a.Members, b.Members) &&
		tagsEqual(a.Tags, b.Tags)
}

func tagsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
