// This file pins the bail-out of nodesInBbox: a cell index that names most
// of the store is slower than no index at all, so it must give up.
//
// It is an internal test, and it is the only one in this package, because
// the thing it pins is not visible through store.Transaction. The interface
// says a backend may return more than a Selection asks for, so "the index
// gave up and we read everything" and "the index answered" are the same
// answer from outside. Only the cost is different, and the cost is what
// this file is about.
package boltstore

import (
	"path/filepath"
	"testing"
	"time"

	"overpass-go/datatypes"
	"overpass-go/store"
)

// worldStore writes n nodes spread over the whole world and gives back one
// read transaction on them.
func worldStore(tb testing.TB, n int) *Tx {
	tb.Helper()

	src := store.NewMemTransaction()
	// A deterministic spiral over the world: no random numbers, so that
	// two runs of this file read the same file.
	lat, lon := -89.0, -179.0
	for i := 1; i <= n; i++ {
		src.PutNode(datatypes.NodeSkeleton{ID: datatypes.ObjectID(i), Lat: lat, Lon: lon})
		lon += 0.37
		if lon > 179 {
			lon -= 358
			lat += 0.11
			if lat > 89 {
				lat -= 178
			}
		}
	}

	path := filepath.Join(tb.TempDir(), "world.db")
	if err := Create(path, src, ""); err != nil {
		tb.Fatalf("Create: %v", err)
	}
	db, err := Open(path)
	if err != nil {
		tb.Fatalf("Open: %v", err)
	}
	tb.Cleanup(func() { db.Close() })
	tx, err := db.Read()
	if err != nil {
		tb.Fatalf("Read: %v", err)
	}
	tb.Cleanup(func() { tx.Close() })
	return tx
}

// TestUnselectiveBboxGivesUpOnTheIndex is the deterministic half: a box over
// the whole world must refuse the index, and a small box must use it.
func TestUnselectiveBboxGivesUpOnTheIndex(t *testing.T) {
	tx := worldStore(t, 20000)

	if _, ok := tx.nodesInBbox(*store.WithinBbox(-90, -180, 90, 180).Bbox); ok {
		t.Error("a box over the whole world must give up on the index: every id is slower than the scan")
	}
	ids, ok := tx.nodesInBbox(*store.WithinBbox(10, 10, 12, 12).Bbox)
	if !ok {
		t.Fatal("a two-degree box must still use the index")
	}
	if len(ids)*4 > tx.nodeCount {
		t.Errorf("a two-degree box named %d of %d nodes, which is not selective", len(ids), tx.nodeCount)
	}
}

// TestABroadBboxIsNotSlowerThanAFullScan is the half that fails if a later
// change puts the cliff back. Before the bail-out, a whole-world box took 7
// to 10 times as long as All() over the same data; the tolerance here is 3,
// which is far under that and far over the noise of an equal run.
func TestABroadBboxIsNotSlowerThanAFullScan(t *testing.T) {
	if testing.Short() {
		t.Skip("this case builds a store big enough to time")
	}
	tx := worldStore(t, 200000)

	walk := func(sel store.Selection) (int, time.Duration) {
		start := time.Now()
		count := 0
		for range tx.Nodes(sel) {
			count++
		}
		return count, time.Since(start)
	}

	// One warm-up walk, so that the first walk does not pay for faulting
	// the mmap in on behalf of the second.
	walk(store.All())

	full, fullTime := walk(store.All())
	broad, broadTime := walk(store.WithinBbox(-90, -180, 90, 180))
	if full != 200000 {
		t.Fatalf("the full scan gave %d nodes, want 200000", full)
	}
	if broad != full {
		t.Errorf("a box over the whole world gave %d nodes, want all %d", broad, full)
	}
	if broadTime > 3*fullTime {
		t.Errorf("a box over the whole world took %v against %v for a full scan: the index is being used where it loses", broadTime, fullTime)
	}
}

// The three benchmarks are the measurement the doc comment of nodesInBbox
// quotes. Run them with -benchtime=1x: each one walks the whole selection
// to exhaustion, so the work per operation is the cost of one query.
func BenchmarkNodesAll(b *testing.B) { benchWalk(b, store.All()) }
func BenchmarkNodesWholeWorld(b *testing.B) {
	benchWalk(b, store.WithinBbox(-90, -180, 90, 180))
}
func BenchmarkNodesSmallBox(b *testing.B) { benchWalk(b, store.WithinBbox(10, 10, 12, 12)) }

func benchWalk(b *testing.B, sel store.Selection) {
	tx := worldStore(b, 200000)
	b.ResetTimer()
	for range b.N {
		count := 0
		for range tx.Nodes(sel) {
			count++
		}
	}
}
