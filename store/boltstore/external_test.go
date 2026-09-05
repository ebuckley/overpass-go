package boltstore

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

func TestExternalIndexManyRunsUsesBoundedBookkeepingAndCleans(t *testing.T) {
	pool, err := newSortPool(WriterOptions{SortMemoryBytes: 64, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	x := newExternalIndex(4, pool)
	for i := 250; i >= 0; i-- {
		var key [4]byte
		binary.BigEndian.PutUint32(key[:], uint32(i%41))
		if err := x.add(key[:]); err != nil {
			t.Fatal(err)
		}
	}
	if x.runCount <= mergeFanIn {
		t.Fatalf("runs = %d, want more than fan-in %d", x.runCount, mergeFanIn)
	}
	if x.dir == "" {
		t.Fatal("spilled runs have no manifest directory")
	}
	var got []uint32
	if err := x.merge(func(key []byte) error { got = append(got, binary.BigEndian.Uint32(key)); return nil }); err != nil {
		t.Fatal(err)
	}
	want := make([]uint32, 41)
	for i := range want {
		want[i] = uint32(i)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("merged keys = %v, want %v", got, want)
	}
	dir := x.dir
	x.cleanup()
	if pool.used != 0 {
		t.Fatalf("pool holds %d bytes after cleanup", pool.used)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temporary manifest remains: %v", err)
	}
}

func TestExternalIndexSharedCapacityNeverExceedsBudget(t *testing.T) {
	pool, err := newSortPool(WriterOptions{SortMemoryBytes: 96, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	indexes := []*externalIndex{
		newExternalIndex(quadtileKeySize, pool),
		newExternalIndex(pairKeySize, pool),
		newExternalIndex(memberKeySize, pool),
	}
	for n := 0; n < 500; n++ {
		for _, x := range indexes {
			if err := x.add(make([]byte, x.size)); err != nil {
				t.Fatal(err)
			}
			if pool.used > pool.budget {
				t.Fatalf("sort capacity %d exceeds budget %d", pool.used, pool.budget)
			}
		}
	}
	if pool.peak > pool.budget {
		t.Fatalf("sort peak %d exceeds budget %d", pool.peak, pool.budget)
	}
	if indexes[0].runCount == 0 || indexes[1].runCount == 0 || indexes[2].runCount == 0 {
		t.Fatalf("input did not spill all indexes: %d, %d, %d", indexes[0].runCount, indexes[1].runCount, indexes[2].runCount)
	}
	for _, x := range indexes {
		x.cleanup()
	}
	if pool.used != 0 {
		t.Fatalf("cleanup left %d bytes reserved", pool.used)
	}
}

func TestExternalIndexRejectsTruncatedRunAndCleans(t *testing.T) {
	dir := t.TempDir()
	pool, err := newSortPool(WriterOptions{SortMemoryBytes: 64, TempDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	x := newExternalIndex(4, pool)
	if err := x.ensureDir(); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(x.dir, "bad-run")
	if err := os.WriteFile(bad, []byte{1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	x.runCount = 1
	if err := x.merge(func([]byte) error { return nil }); err == nil {
		t.Fatal("truncated run did not fail")
	}
	x.cleanup()
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("bad run remains: %v", err)
	}
}

func TestWriterOptionsRejectInvalidBudgetAndTempFailure(t *testing.T) {
	for _, budget := range []int64{-1, 1, 16, 17, 44} {
		if _, err := NewWriterWithOptions(filepath.Join(t.TempDir(), "x.db"), "", WriterOptions{SortMemoryBytes: budget}); err == nil {
			t.Errorf("budget %d did not fail", budget)
		}
	}
	w, err := NewWriterWithOptions(filepath.Join(t.TempDir(), "x.db"), "", WriterOptions{SortMemoryBytes: 64, TempDir: "/dev/null"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		w.PutNode(testNode(uint64(i + 1)))
	}
	if err := w.Close(); err == nil {
		t.Fatal("temporary-file failure did not reach Close")
	}
	if err := w.Close(); err == nil {
		t.Fatal("second Close lost first error")
	}
	w.Abort()
	w.Abort()
}

func testNode(id uint64) datatypes.NodeSkeleton {
	return datatypes.NodeSkeleton{ID: datatypes.ObjectID(id), Lat: 1, Lon: float64(id)}
}
