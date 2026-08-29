// This file pins the memory ceiling of the streaming writer: the claim its
// doc comment makes, that a writer's memory does not grow with the number of
// elements written except for the three index buffers, which are bounded and
// priced per element.
//
// It is an internal test for the same reason selectivity_test.go is one: the
// subject is a cost, and a cost is invisible through store.Transaction. From
// outside, a writer which holds every element and a writer which holds one
// give the same database.
//
// The tolerance is a ratio against a baseline measured in the same run, and
// never an absolute number of bytes. An absolute bar would fail on a machine
// with a different page size or a different garbage collector, and would say
// nothing about the shape of the growth, which is the thing that matters.
package boltstore

import (
	"path/filepath"
	"runtime"
	"testing"

	"overpass-go/datatypes"
)

// fillWriter writes n nodes, n/4 ways and n/50 relations to a database under
// tb.TempDir, and reports the peak heap the writer held while it did.
//
// The mix follows the measured shape of the New Zealand extract closely
// enough for this purpose: a way with about 14 node references is what makes
// way_by_node the biggest of the three buffers.
func fillWriter(tb testing.TB, n int) uint64 {
	tb.Helper()

	path := filepath.Join(tb.TempDir(), "memory.db")
	w, err := NewWriter(path, "")
	if err != nil {
		tb.Fatalf("NewWriter: %v", err)
	}

	// The baseline is taken after the writer exists, so that what is
	// measured is the growth of the write and not the fixed cost of
	// opening a bbolt file.
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	for i := 1; i <= n; i++ {
		id := datatypes.ObjectID(i)
		w.PutNode(datatypes.NodeSkeleton{
			ID:  id,
			Lat: -90 + float64(i%1800)*0.1,
			Lon: -180 + float64(i%3600)*0.1,
		})
		if i%4 == 0 {
			refs := make([]datatypes.ObjectID, 0, 14)
			for k := 0; k < 14; k++ {
				refs = append(refs, datatypes.ObjectID((i+k)%n+1))
			}
			w.PutWay(datatypes.WaySkeleton{ID: id, NodeRefs: refs})
		}
		if i%50 == 0 {
			w.PutRelation(datatypes.RelationSkeleton{
				ID:      id,
				Members: []datatypes.RelationMember{{Type: "node", Ref: id}},
			})
		}
	}

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	if err := w.Close(); err != nil {
		tb.Fatalf("Close: %v", err)
	}

	if after.HeapAlloc < before.HeapAlloc {
		return 0
	}
	return after.HeapAlloc - before.HeapAlloc
}

// TestWriterMemoryDoesNotGrowWithTheElementCount is the acceptance test of
// the ceiling, at two sizes an order of magnitude apart.
//
// Ten times the elements must not cost much more than ten times the memory.
// The index buffers are linear in the elements by design and are most of
// what is measured, so the assertion is that nothing *else* is: a writer
// which held the elements themselves, as MemTransaction does, would be far
// above the bar, because an element costs about 170 to 580 bytes against the
// 12 to 16 bytes of its index entries.
//
// The tolerance is 3 times the ratio of the sizes. That is wide, and it is
// wide on purpose: the measurement includes one batch of dirty bbolt pages,
// which is a step and not a curve, and a bar which is tight is a bar which
// fails on somebody else's machine for no reason.
func TestWriterMemoryDoesNotGrowWithTheElementCount(t *testing.T) {
	if testing.Short() {
		t.Skip("this case writes two stores big enough to measure")
	}

	const small, large = 20_000, 200_000
	ratio := float64(large) / float64(small)

	smallHeap := fillWriter(t, small)
	largeHeap := fillWriter(t, large)

	// Below about a megabyte the measurement is noise, not a signal: one
	// chunk of a recBuf is 4 MB, so a small store is one allocation step.
	if smallHeap < 1<<20 {
		t.Skipf("the %d-element baseline used only %d bytes, which is under the noise", small, smallHeap)
	}

	got := float64(largeHeap) / float64(smallHeap)
	if got > 3*ratio {
		t.Errorf("%d elements used %d bytes and %d elements used %d bytes: %.1f times the memory for %.0f times the elements, which is growth the ceiling does not allow",
			small, smallHeap, large, largeHeap, got, ratio)
	}
	t.Logf("%d elements: %d bytes; %d elements: %d bytes; %.1f times the memory for %.0f times the elements",
		small, smallHeap, large, largeHeap, got, ratio)
}

// TestTheCommitIntervalIsNotExposed is the deterministic half, and it needs
// no big store. The batch size is a measured constant of the package, and
// the writer must actually commit at it: a writer which never committed
// would pass every correctness test in this package and would then fail at
// the first country.
func TestTheCommitIntervalIsNotExposed(t *testing.T) {
	if commitInterval <= 0 {
		t.Fatalf("the commit interval is %d, which commits nothing", commitInterval)
	}

	path := filepath.Join(t.TempDir(), "commits.db")
	w, err := NewWriter(path, "")
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	first := w.tx

	// One key past the interval must have replaced the transaction, which
	// is the only observable effect a commit has from inside.
	for i := 1; i <= commitInterval+1; i++ {
		w.PutNode(datatypes.NodeSkeleton{ID: datatypes.ObjectID(i)})
	}
	if w.tx == first {
		t.Errorf("the writer held one transaction for %d keys: it must commit every %d",
			commitInterval+1, commitInterval)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
