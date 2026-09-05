// This file pins the second of the writer's two rules: a write fault is
// kept and is reported at Close, and nothing is written after it.
//
// It is an internal test, and it has to be. Every key this package writes is
// 8 to 17 bytes and every value is an encoded element, so no fault of
// bbolt's Put — an empty key, a key over 32 KB, a value over 2 GB — is
// reachable through the exported surface. The faults which are real are the
// faults of a commit: a full disk, a read-only file system, an I/O error.
// None of the three can be made to happen inside a test, so the test reaches
// the same code path from inside the package, by ending the writer's own
// transaction under it.
package boltstore

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

// TestAWriteFaultIsReportedAtClose is the whole of the deferred-fault rule:
// the Put methods say nothing, and Close says it once.
func TestAWriteFaultIsReportedAtClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.db")
	w, err := NewWriter(path, "")
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	w.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 1, Lon: 1})

	// End the transaction under the writer. Every later Put now meets
	// bbolt's ErrTxClosed, which is the same path a commit fault takes.
	if err := w.tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	// The Put methods return nothing, which is the point of them: a reader
	// puts elements and never checks.
	w.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 2, Lon: 2})
	w.PutWay(datatypes.WaySkeleton{ID: 3, NodeRefs: []datatypes.ObjectID{1, 2}})
	w.PutRelation(datatypes.RelationSkeleton{ID: 4})

	if w.err == nil {
		t.Fatal("a failed Put must be kept as the writer's first fault")
	}

	err = w.Close()
	if err == nil {
		t.Fatal("Close must report the write fault")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("the error must name the file it failed to write: %v", err)
	}

	// A second Close reports the same fault, worded the same way, and does
	// nothing else.
	second := w.Close()
	if second == nil {
		t.Error("a second Close must still report the fault")
	} else if second.Error() != err.Error() {
		t.Errorf("the second Close worded the fault differently:\nfirst:  %v\nsecond: %v", err, second)
	}
}

// TestARecordOfTheWrongSizeIsRefused pins the one fault of recBuf which is
// not a fault of bbolt: a buffer of fixed-size records has no delimiters, so
// a short record moves the boundary of every record after it and each one
// then reads as the bytes of two different keys. That is silent corruption
// of a whole index, and the corrupt index answers a query with the wrong
// elements, so it must be loud.
func TestSortedRecordsCompactDuplicates(t *testing.T) {
	buf := newRecBuf(2)
	buf.add([]byte{2, 0})
	buf.add([]byte{1, 0})
	buf.add([]byte{2, 0})
	buf.add([]byte{1, 0})
	buf.sortRecords()
	if got, want := buf.len(), 2; got != want {
		t.Fatalf("record count after compaction = %d, want %d", got, want)
	}
	if got, want := string(buf.at(0)), "\x01\x00"; got != want {
		t.Errorf("first record = %q, want %q", got, want)
	}
	if got, want := string(buf.at(1)), "\x02\x00"; got != want {
		t.Errorf("second record = %q, want %q", got, want)
	}
}

func TestARecordOfTheWrongSizeIsRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a record of the wrong size must panic, not corrupt the buffer")
		}
	}()
	buf := newRecBuf(quadtileKeySize)
	buf.add(make([]byte, quadtileKeySize-1))
}

// TestOnlyTheFirstFaultIsKept pins the sentence "the *first* fault": a
// writer which kept the last one would report whichever failure happened to
// be nearest the end, which is the least informative of them.
func TestOnlyTheFirstFaultIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.db")
	w, err := NewWriter(path, "")
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	if err := w.tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	w.PutNode(datatypes.NodeSkeleton{ID: 1})
	first := w.err
	w.PutNode(datatypes.NodeSkeleton{ID: 2})
	if w.err != first {
		t.Errorf("the second fault replaced the first: got %v, want %v", w.err, first)
	}
	w.Close()
}
