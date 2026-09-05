package boltstore

import (
	"bytes"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"

	"go.etcd.io/bbolt"

	"github.com/ebuckley/overpass-go/datatypes"
)

// TestExternalSortMatchesUnspilledBuckets compares the physical primary and
// secondary bucket contents. It covers shuffled records, duplicates, empty
// indexes, records on tiny-run boundaries, and more than one merge pass.
func TestExternalSortMatchesUnspilledBuckets(t *testing.T) {
	var nodes []datatypes.NodeSkeleton
	var ways []datatypes.WaySkeleton
	var rels []datatypes.RelationSkeleton
	for i := 1; i <= 140; i++ {
		id := datatypes.ObjectID(i)
		nodes = append(nodes, datatypes.NodeSkeleton{ID: id, Lat: float64(i % 3), Lon: float64(i % 5)})
		ways = append(ways, datatypes.WaySkeleton{ID: id, NodeRefs: []datatypes.ObjectID{id, 1, id, 140}})
		rels = append(rels, datatypes.RelationSkeleton{ID: id, Members: []datatypes.RelationMember{
			{Type: "node", Ref: id}, {Type: "node", Ref: id}, {Type: "way", Ref: 140},
		}})
	}
	rng := rand.New(rand.NewSource(1))
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	rng.Shuffle(len(ways), func(i, j int) { ways[i], ways[j] = ways[j], ways[i] })
	rng.Shuffle(len(rels), func(i, j int) { rels[i], rels[j] = rels[j], rels[i] })

	write := func(name string, opts WriterOptions) map[string][][]byte {
		path := filepath.Join(t.TempDir(), name)
		w, err := NewWriterWithOptions(path, "", opts)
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
		return rawBuckets(t, path)
	}

	large := write("large.db", WriterOptions{SortMemoryBytes: 1 << 20, TempDir: t.TempDir()})
	small := write("small.db", WriterOptions{SortMemoryBytes: 64, TempDir: t.TempDir()})
	for _, name := range [][]byte{bucketNodes, bucketWays, bucketRelations, bucketNodesByQuadtile, bucketWayByNode, bucketRelByMember} {
		key := string(name)
		if !slices.EqualFunc(small[key], large[key], bytes.Equal) {
			t.Errorf("bucket %s differs between spilled and unspilled writes", name)
		}
	}

	emptyPath := filepath.Join(t.TempDir(), "empty.db")
	emptyWriter, err := NewWriterWithOptions(emptyPath, "", WriterOptions{SortMemoryBytes: 64, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := emptyWriter.Close(); err != nil {
		t.Fatal(err)
	}
	empty := rawBuckets(t, emptyPath)
	for _, name := range [][]byte{bucketNodesByQuadtile, bucketWayByNode, bucketRelByMember} {
		if len(empty[string(name)]) != 0 {
			t.Errorf("empty index bucket %s has %d entries", name, len(empty[string(name)]))
		}
	}
}

func rawBuckets(t *testing.T, path string) map[string][][]byte {
	t.Helper()
	db, err := bbolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got := make(map[string][][]byte)
	err = db.View(func(tx *bbolt.Tx) error {
		for _, name := range [][]byte{bucketNodes, bucketWays, bucketRelations, bucketNodesByQuadtile, bucketWayByNode, bucketRelByMember} {
			b := tx.Bucket(name)
			if b == nil {
				t.Fatalf("bucket %s is missing", name)
			}
			if err := b.ForEach(func(k, v []byte) error {
				got[string(name)] = append(got[string(name)], append(append([]byte(nil), k...), v...))
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}
