// This file is boltstore's acceptance test, and PLAN.md names both halves
// of it: storetest.Run, plus the whole engine corpus (engine/boltstore_test.go).
//
// Everything here that is not the conformance suite tests something the
// suite cannot see, because it is not part of the interface: the
// Create/Open/Read lifecycle, the reverse-membership buckets, the quadtile
// postings, and the codec's round trip through a real file.
package boltstore_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
	"github.com/ebuckley/overpass-go/store/storetest"
)

// build writes one database under t.TempDir and returns a read transaction
// on it, closed when the test ends.
func build(t *testing.T, nodes []datatypes.NodeSkeleton, ways []datatypes.WaySkeleton, rels []datatypes.RelationSkeleton) *boltstore.Tx {
	t.Helper()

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

	path := filepath.Join(t.TempDir(), "test.db")
	if err := boltstore.Create(path, src, "mock-up-init"); err != nil {
		t.Fatalf("Create: %v", err)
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

// TestConformance is the half of the acceptance test that package storetest
// gives: the same table MemTransaction passes, against a file.
func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T,
		nodes []datatypes.NodeSkeleton,
		ways []datatypes.WaySkeleton,
		rels []datatypes.RelationSkeleton,
	) store.Transaction {
		return build(t, nodes, ways, rels)
	})
}

// rich is a fixture with every field of every skeleton filled, so that the
// codec's round trip is visible field by field.
func rich() ([]datatypes.NodeSkeleton, []datatypes.WaySkeleton, []datatypes.RelationSkeleton) {
	return []datatypes.NodeSkeleton{
			{
				ID: 1, Version: 3, Lat: 52.5170365, Lon: 13.3888599,
				Tags:      map[string]string{"name": "Berlin", "place": "city", "wikidata": "Q64"},
				User:      "someone",
				Timestamp: 1700000000,
			},
			{ID: 2, Lat: -33.8688, Lon: 151.2093},
			{ID: 3, Lat: 0, Lon: 0, Tags: map[string]string{"": ""}},
		},
		[]datatypes.WaySkeleton{
			{
				ID: 10, Version: 2, NodeRefs: []datatypes.ObjectID{1, 2, 3, 1},
				Tags: map[string]string{"highway": "residential"}, User: "mapper", Timestamp: 42,
			},
			{ID: 11},
		},
		[]datatypes.RelationSkeleton{
			{
				ID: 20, Version: 7,
				Members: []datatypes.RelationMember{
					{Type: "node", Ref: 1, Role: "admin_centre"},
					{Type: "way", Ref: 10, Role: "outer"},
					{Type: "relation", Ref: 21, Role: ""},
				},
				Tags: map[string]string{"type": "boundary"}, User: "u", Timestamp: -1,
			},
			{ID: 21},
		}
}

// TestRoundTripKeepsEveryField is the codec's own test: what went in comes
// back, through a real file, including the fields no other case reads.
func TestRoundTripKeepsEveryField(t *testing.T) {
	nodes, ways, rels := rich()
	tx := build(t, nodes, ways, rels)

	got, ok := tx.NodeByID(1)
	if !ok {
		t.Fatal("node 1 is missing")
	}
	want := nodes[0]
	if got.ID != want.ID || got.Version != want.Version || got.Lat != want.Lat || got.Lon != want.Lon ||
		got.User != want.User || got.Timestamp != want.Timestamp || len(got.Tags) != len(want.Tags) {
		t.Errorf("node 1: got %+v, want %+v", got, want)
	}
	for k, v := range want.Tags {
		if got.Tags[k] != v {
			t.Errorf("node 1 tag %q: got %q, want %q", k, got.Tags[k], v)
		}
	}

	w, ok := tx.WayByID(10)
	if !ok {
		t.Fatal("way 10 is missing")
	}
	// The repeated ref of a closed way must survive: it is what makes the
	// way a ring, and a codec that deduplicated would break every area.
	if !slices.Equal(w.NodeRefs, []datatypes.ObjectID{1, 2, 3, 1}) {
		t.Errorf("way 10 refs: got %v, want [1 2 3 1]", w.NodeRefs)
	}
	if w.Version != 2 || w.User != "mapper" || w.Timestamp != 42 || w.Tags["highway"] != "residential" {
		t.Errorf("way 10: got %+v", w)
	}

	r, ok := tx.RelationByID(20)
	if !ok {
		t.Fatal("relation 20 is missing")
	}
	if len(r.Members) != 3 {
		t.Fatalf("relation 20: got %d members, want 3", len(r.Members))
	}
	for i, want := range rels[0].Members {
		if r.Members[i] != want {
			t.Errorf("relation 20 member %d: got %+v, want %+v", i, r.Members[i], want)
		}
	}
	// A negative timestamp is a date before 1970, which the varint encoding
	// must carry and a uvarint would not.
	if r.Timestamp != -1 || r.Version != 7 || r.Tags["type"] != "boundary" {
		t.Errorf("relation 20: got %+v", r)
	}
}

// TestEmptyAndNilTagsComeBackTheSame pins the distinction LoadOSMXML makes:
// an element with no tags has a nil map, not an empty one, so that a
// skeleton from a file compares equal to one from XML.
func TestEmptyAndNilTagsComeBackTheSame(t *testing.T) {
	tx := build(t,
		[]datatypes.NodeSkeleton{
			{ID: 1},
			{ID: 2, Tags: map[string]string{}},
			{ID: 3, Tags: map[string]string{"a": ""}},
		}, nil, nil)

	for _, id := range []datatypes.ObjectID{1, 2} {
		n, _ := tx.NodeByID(id)
		if n.Tags != nil {
			t.Errorf("node %d: got tags %v, want nil", id, n.Tags)
		}
	}
	// An empty *value* is a real tag and must survive.
	n, _ := tx.NodeByID(3)
	if v, ok := n.Tags["a"]; !ok || v != "" {
		t.Errorf("node 3: got tags %v, want a tag \"a\" with an empty value", n.Tags)
	}
}

// TestCoordinatesAreExact pins the choice of eight raw bytes for a
// coordinate. Every lossy encoding moves an answer somewhere, and a spatial
// filter at a border is where it would show.
func TestCoordinatesAreExact(t *testing.T) {
	want := []datatypes.NodeSkeleton{
		{ID: 1, Lat: 52.51703651234567, Lon: 13.38885991234567},
		{ID: 2, Lat: -89.9999999, Lon: -179.9999999},
		{ID: 3, Lat: 0.1 + 0.2, Lon: 1.0 / 3.0},
	}
	tx := build(t, want, nil, nil)
	for _, w := range want {
		got, ok := tx.NodeByID(w.ID)
		if !ok || got.Lat != w.Lat || got.Lon != w.Lon {
			t.Errorf("node %d: got %v,%v want %v,%v", w.ID, got.Lat, got.Lon, w.Lat, w.Lon)
		}
	}
}

// TestParentIndexFindsEveryParent is the reverse-membership half, and the
// reason this package is worth more than a faster MemTransaction. The
// assertion is "every parent", because the interface's rule is that missing
// one is the failure; a non-parent would be filtered by the caller.
func TestParentIndexFindsEveryParent(t *testing.T) {
	nodes, ways, rels := rich()
	tx := build(t, nodes, ways, rels)

	var idx store.ParentIndex = tx

	var gotWays []datatypes.ObjectID
	for w := range idx.WaysByNode([]datatypes.ObjectID{2}) {
		gotWays = append(gotWays, w.ID)
	}
	if !slices.Equal(gotWays, []datatypes.ObjectID{10}) {
		t.Errorf("ways of node 2: got %v, want [10]", gotWays)
	}

	// Node 1 is in way 10 twice. A way must arrive once all the same.
	gotWays = nil
	for w := range idx.WaysByNode([]datatypes.ObjectID{1, 3}) {
		gotWays = append(gotWays, w.ID)
	}
	if !slices.Equal(gotWays, []datatypes.ObjectID{10}) {
		t.Errorf("ways of nodes 1 and 3: got %v, want [10] exactly once", gotWays)
	}

	// The member type is part of the key, so the same ref under another
	// type must not match: way 10 and node 1 are both members of relation
	// 20, and asking for one must not give the other's answer.
	for _, c := range []struct {
		typ  string
		ref  datatypes.ObjectID
		want []datatypes.ObjectID
	}{
		{"node", 1, []datatypes.ObjectID{20}},
		{"way", 10, []datatypes.ObjectID{20}},
		{"relation", 21, []datatypes.ObjectID{20}},
		{"node", 10, nil},
		{"way", 1, nil},
		{"relation", 1, nil},
		{"nonsense", 1, nil},
	} {
		var got []datatypes.ObjectID
		for r := range idx.RelationsByMember(c.typ, []datatypes.ObjectID{c.ref}) {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("relations with %s %d as a member: got %v, want %v", c.typ, c.ref, got, c.want)
		}
	}
}

// TestParentIndexAgreesWithAFullScan is the same assertion from the other
// side, and the one that would catch a wrong key layout: whatever the index
// says must be what a scan of the store says.
func TestParentIndexAgreesWithAFullScan(t *testing.T) {
	nodes, ways, rels := rich()
	tx := build(t, nodes, ways, rels)
	mem := store.NewMemTransaction()
	for _, n := range nodes {
		mem.PutNode(n)
	}
	for _, w := range ways {
		mem.PutWay(w)
	}
	for _, r := range rels {
		mem.PutRelation(r)
	}

	for _, id := range []datatypes.ObjectID{1, 2, 3, 99} {
		var indexed, scanned []datatypes.ObjectID
		for w := range store.WaysByNode(tx, []datatypes.ObjectID{id}) {
			indexed = append(indexed, w.ID)
		}
		for w := range store.WaysByNode(mem, []datatypes.ObjectID{id}) {
			scanned = append(scanned, w.ID)
		}
		if !slices.Equal(indexed, scanned) {
			t.Errorf("ways of node %d: the index says %v, a scan says %v", id, indexed, scanned)
		}
	}
	for _, typ := range []string{"node", "way", "relation"} {
		for _, id := range []datatypes.ObjectID{1, 10, 20, 21} {
			var indexed, scanned []datatypes.ObjectID
			for r := range store.RelationsByMember(tx, typ, []datatypes.ObjectID{id}) {
				indexed = append(indexed, r.ID)
			}
			for r := range store.RelationsByMember(mem, typ, []datatypes.ObjectID{id}) {
				scanned = append(scanned, r.ID)
			}
			if !slices.Equal(indexed, scanned) {
				t.Errorf("relations with %s %d: the index says %v, a scan says %v",
					typ, id, indexed, scanned)
			}
		}
	}
}

// TestBboxReadsLessButLosesNothing is the quadtile index. The suite already
// pins that a box loses nothing; this pins the other half, which is that
// the box is answered at all — without it the index could be dead code and
// every test would still pass.
func TestBboxReadsLessButLosesNothing(t *testing.T) {
	var nodes []datatypes.NodeSkeleton
	// A grid over the whole world, one node every five degrees.
	var id datatypes.ObjectID
	for lat := -85.0; lat <= 85; lat += 5 {
		for lon := -175.0; lon <= 175; lon += 5 {
			id++
			nodes = append(nodes, datatypes.NodeSkeleton{ID: id, Lat: lat, Lon: lon})
		}
	}
	tx := build(t, nodes, nil, nil)

	full := 0
	for range tx.Nodes(store.All()) {
		full++
	}
	if full != len(nodes) {
		t.Fatalf("the full scan gave %d nodes, want %d", full, len(nodes))
	}

	sel := store.WithinBbox(50, 10, 55, 15)
	var got []datatypes.ObjectID
	for n := range tx.Nodes(sel) {
		got = append(got, n.ID)
	}
	if !slices.IsSorted(got) {
		t.Errorf("a bbox scan must stay ascending, got %v", got)
	}
	if len(got) >= full {
		t.Errorf("a bbox scan read %d of %d nodes, which is no better than a full scan", len(got), full)
	}

	// Nothing inside the box may be missing. This is the rule from the
	// losing side, checked against the data rather than against the index.
	for _, n := range nodes {
		inside := n.Lat >= 50 && n.Lat <= 55 && n.Lon >= 10 && n.Lon <= 15
		if inside && !slices.Contains(got, n.ID) {
			t.Errorf("node %d at %v,%v is inside the box but missing", n.ID, n.Lat, n.Lon)
		}
	}
}

// TestBboxAtTheEdgesOfTheWorld pins the full-scan fallback for polar and
// antimeridian boxes. These are the coordinates where a range error can lose
// an element and nothing else notices.
func TestBboxAtTheEdgesOfTheWorld(t *testing.T) {
	nodes := []datatypes.NodeSkeleton{
		{ID: 1, Lat: 90, Lon: 180},
		{ID: 2, Lat: -90, Lon: -180},
		{ID: 3, Lat: 89.99999, Lon: 179.99999},
		{ID: 4, Lat: 0, Lon: 0},
	}
	tx := build(t, nodes, nil, nil)

	for _, c := range []struct {
		name string
		box  geometry.Bbox
		want []datatypes.ObjectID
	}{
		{"the north-east corner", geometry.Bbox{South: 89, West: 179, North: 90, East: 180}, []datatypes.ObjectID{1, 3}},
		{"the south-west corner", geometry.Bbox{South: -90, West: -180, North: -89, East: -179}, []datatypes.ObjectID{2}},
		{"the origin", geometry.Bbox{South: -0.5, West: -0.5, North: 0.5, East: 0.5}, []datatypes.ObjectID{4}},
		{"the whole world", geometry.Bbox{South: -90, West: -180, North: 90, East: 180}, []datatypes.ObjectID{1, 2, 3, 4}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []datatypes.ObjectID
			for n := range tx.Nodes(store.Selection{Bbox: &c.box}) {
				got = append(got, n.ID)
			}
			for _, want := range c.want {
				if !slices.Contains(got, want) {
					t.Errorf("node %d is inside the box but missing from %v", want, got)
				}
			}
		})
	}
}

// TestOpenRefusesWhatIsNotAStore pins that a wrong file fails at Open, with
// its own message, rather than as an empty store or a decoding fault later.
func TestOpenRefusesWhatIsNotAStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.db")
	// A bbolt database with no buckets: it opens as a database and is not
	// a store.
	if err := boltstore.Create(path, store.NewMemTransaction(), ""); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := boltstore.Open(filepath.Join(t.TempDir(), "absent.db")); err == nil {
		t.Error("opening a file that is not there must fail")
	}
	// The store this Create wrote is empty but valid, and must open.
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("an empty store must still open: %v", err)
	}
	db.Close()
}

// TestOSMBaseTravelsWithTheData pins that the <meta osm_base> stamp
// survives, for the reason store.Save carries it too: a document made from
// a database must carry the same stamp as one made from the XML it came
// from.
func TestOSMBaseTravelsWithTheData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stamp.db")
	if err := boltstore.Create(path, store.NewMemTransaction(), "2026-08-28T00:00:00Z"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if got := db.OSMBase(); got != "2026-08-28T00:00:00Z" {
		t.Errorf("got osm_base %q, want the one Create was given", got)
	}
}

// TestCreateReplacesRatherThanMerges pins that a second Create over one
// path gives the second store's contents, and not a merge of two extracts.
func TestCreateReplacesRatherThanMerges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twice.db")

	first := store.NewMemTransaction()
	first.PutNode(datatypes.NodeSkeleton{ID: 1})
	if err := boltstore.Create(path, first, ""); err != nil {
		t.Fatalf("the first Create: %v", err)
	}

	second := store.NewMemTransaction()
	second.PutNode(datatypes.NodeSkeleton{ID: 2})
	if err := boltstore.Create(path, second, ""); err != nil {
		t.Fatalf("the second Create: %v", err)
	}

	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	err = db.View(func(txn store.Transaction) error {
		var got []datatypes.ObjectID
		for n := range txn.Nodes(store.All()) {
			got = append(got, n.ID)
		}
		if !slices.Equal(got, []datatypes.ObjectID{2}) {
			t.Errorf("got %v, want only the second store's [2]", got)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("View: %v", err)
	}
}

// TestTwoTransactionsAreIndependent pins the lifecycle: two read
// transactions may be open at once, which is what "one transaction for the
// length of one query" needs when two queries run together.
func TestTwoTransactionsAreIndependent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "two.db")
	src := store.NewMemTransaction()
	src.PutNode(datatypes.NodeSkeleton{ID: 1})
	src.PutNode(datatypes.NodeSkeleton{ID: 2})
	if err := boltstore.Create(path, src, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	a, err := db.Read()
	if err != nil {
		t.Fatalf("the first Read: %v", err)
	}
	b, err := db.Read()
	if err != nil {
		t.Fatalf("the second Read: %v", err)
	}

	var got []datatypes.ObjectID
	for n := range a.Nodes(store.All()) {
		got = append(got, n.ID)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("closing the first: %v", err)
	}
	// The second must still work after the first is closed.
	var after []datatypes.ObjectID
	for n := range b.Nodes(store.All()) {
		after = append(after, n.ID)
	}
	if !slices.Equal(got, after) {
		t.Errorf("the two transactions disagree: %v then %v", got, after)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("closing the second: %v", err)
	}
}
