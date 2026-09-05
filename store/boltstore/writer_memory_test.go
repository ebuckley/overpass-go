// This file pins the memory ceiling of the streaming writer: the claim its
// doc comment makes, that a writer's memory does not grow with the number of
// elements written except for the three index buffers, which are bounded and
// priced per element — 12 bytes per node, 16 per way node reference, 17 per
// relation member.
//
// It is an internal test for the same reason selectivity_test.go is one: the
// subject is a cost, and a cost is invisible through store.Transaction. From
// outside, a writer which holds every element and a writer which holds one
// give the same database.
//
// # Why the bar is not a ratio of two sizes
//
// The obvious case — ten times the elements must not cost much more than ten
// times the memory — proves nothing. That bar is scale invariant, so *any*
// cost which is linear in the element count passes it, including a writer
// which kept every element as MemTransaction does: ten times the elements,
// ten times the heap, ratio ten, pass. The fault the ceiling exists to catch
// is exactly a linear one, so the case must price the line and not its shape.
//
// So the bar is the *marginal* cost: the extra live heap between two sizes,
// over the extra index bytes the ceiling predicts between them. A writer
// which keeps only its index buffers pays about 0.7 bytes per predicted
// byte. A writer which also keeps its nodes pays 6.2, because a node costs
// about 170 bytes against the 12 of its cell-index entry. Both numbers were
// measured, three runs each, and both were stable to two decimal places.
//
// Taking a difference is what makes the number honest. A single size is
// dominated by a transient which is not growth at all: the open write
// transaction holds up to commitInterval keys of dirty pages, which is a
// fixed step, and at a small size that step is most of what is measured.
// Between two sizes it cancels.
//
// # Why the case writes nodes and no ways
//
// The measure separates the two writers by the ratio of an element's own
// size to the size of its index entries. For a node that ratio is about 14
// (170 bytes against 12). For a way with 14 references it is under 3 (575
// against 224), because the way_by_node entries of one way are nearly as big
// as the way. A mix of four nodes to one way — the shape of a real extract —
// is therefore dominated by the way term, and it was measured to let a
// writer which kept every node pass. A node-only fill is the sharpest
// instrument, and the fault it must catch is a writer which keeps elements,
// not a writer which keeps a particular kind of element.
//
// The two sizes each end exactly on a commit boundary, which fillNodes
// asserts. A measurement taken mid-batch carries a random part of the
// transient and is noise.
//
// # The warm-up
//
// The first fill of a process reads high — 31 MB where the same fill repeated
// reads 17 MB — because the heap has not yet reached the size the garbage
// collector settles it at. Charging that to the smaller size alone makes the
// difference between the two sizes negative, and a negative number passes
// this bar for the wrong reason. So the case fills once and throws the
// result away before it measures anything.
package boltstore

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

// fillNodes writes n nodes to a database under tb.TempDir and reports the
// live heap the writer still held at the end of the fill, with the index
// bytes the documented ceiling predicts for it.
//
// It is the *live* heap and not the peak. A peak would need a sampling
// goroutine or a heap profile; the claim under test is about what the writer
// keeps, and what a writer keeps is what survives a garbage collection.
//
// n must be a multiple of commitInterval, and fillNodes fails if the writer
// is left mid-batch: see the file comment.
func fillNodes(tb testing.TB, n int) (live uint64, predicted uint64) {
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
		w.PutNode(datatypes.NodeSkeleton{
			ID:  datatypes.ObjectID(i),
			Lat: -90 + float64(i%1800)*0.1,
			Lon: -180 + float64(i%3600)*0.1,
		})
	}

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	if w.pending != 0 {
		tb.Fatalf("%d nodes left %d keys in the open batch: the size must be a multiple of the commit interval %d, or the transient does not cancel",
			n, w.pending, commitInterval)
	}
	if err := w.Close(); err != nil {
		tb.Fatalf("Close: %v", err)
	}

	// What writer.go's doc comment promises for this fill.
	predicted = uint64(n) * quadtileKeySize
	if after.HeapAlloc < before.HeapAlloc {
		return 0, predicted
	}
	return after.HeapAlloc - before.HeapAlloc, predicted
}

// TestWriterMemoryStaysUnderTheDocumentedCeiling is the acceptance test of
// the ceiling, at two sizes which differ by a factor of two in element count.
//
// The bar is on the marginal cost, for the reason the file comment gives at
// length: a ratio between two sizes admits the very fault this is here to
// catch.
func TestWriterMemoryStaysUnderTheDocumentedCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("this case writes two stores big enough to measure")
	}

	// Both sizes are multiples of commitInterval, so both measurements are
	// taken with an empty batch and the transient cancels between them.
	const small, large = 500_000, 1_000_000

	// The warm-up, whose result is deliberately dropped. See the file
	// comment.
	fillNodes(t, small)

	smallLive, smallPred := fillNodes(t, small)
	largeLive, largePred := fillNodes(t, large)

	// The subtraction is in float64 and not in uint64: a writer which
	// used less memory at the larger size would underflow an unsigned
	// difference into an enormous positive number, which then passes or
	// fails at random. A negative marginal cost is a real result and
	// means the writer keeps nothing which grows.
	marginal := (float64(largeLive) - float64(smallLive)) / float64(largePred-smallPred)

	// allowance is how many bytes of live heap the writer may keep per
	// byte the ceiling predicts, at the margin. A writer which keeps only
	// its index buffers was measured at 0.70; one which also keeps its
	// nodes, at 6.17. Two and a half sits between them with room on both
	// sides: more than three times the honest cost, so it does not fail
	// on a machine with a different allocator, and well under half the
	// cost of the fault, so it cannot pass one.
	const allowance = 2.5

	if marginal > allowance {
		t.Errorf("between %d and %d nodes the writer kept %d more bytes for %d more predicted index bytes: %.2f bytes per predicted byte, over the allowance of %.1f — the writer is keeping something which grows with the element count",
			small, large, largeLive-smallLive, largePred-smallPred, marginal, allowance)
	}
	t.Logf("%d nodes: %d bytes live, %d predicted; %d nodes: %d bytes live, %d predicted; marginal %.2f bytes per predicted byte",
		small, smallLive, smallPred, large, largeLive, largePred, marginal)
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
