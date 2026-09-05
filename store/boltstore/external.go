package boltstore

import (
	"bufio"
	"bytes"
	"container/heap"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// WriterOptions limits the memory used to sort secondary index keys. The
// budget is shared by all three indexes. Zero uses DefaultSortMemoryBytes.
// TempDir is the directory for temporary sort runs; an empty value uses the
// system temporary directory.
type WriterOptions struct {
	SortMemoryBytes int64
	TempDir         string
}

// DefaultSortMemoryBytes is the shared in-memory key budget of a Writer.
const DefaultSortMemoryBytes int64 = 512 << 20

const mergeFanIn = 32

type sortPool struct {
	budget int64
	used   int64
	peak   int64
	temp   string
}

type externalIndex struct {
	size     int
	pool     *sortPool
	buf      []byte
	dir      string // One directory contains one generation of runs.
	runCount int
}

func newSortPool(opts WriterOptions) (*sortPool, error) {
	budget := opts.SortMemoryBytes
	if budget == 0 {
		budget = DefaultSortMemoryBytes
	}
	if budget < 1 {
		return nil, fmt.Errorf("sort memory must be positive")
	}
	minimum := int64(quadtileKeySize + pairKeySize + memberKeySize)
	if budget < minimum {
		return nil, fmt.Errorf("sort memory %d is smaller than one record from every index", budget)
	}
	return &sortPool{budget: budget, temp: opts.TempDir}, nil
}

func (p *sortPool) reserve(n int) bool {
	if p.used+int64(n) > p.budget {
		return false
	}
	p.used += int64(n)
	if p.used > p.peak {
		p.peak = p.used
	}
	return true
}

func (p *sortPool) release(n int) { p.used -= int64(n) }

func newExternalIndex(size int, pool *sortPool) *externalIndex {
	return &externalIndex{size: size, pool: pool}
}

func (x *externalIndex) add(rec []byte) error {
	if len(rec) != x.size {
		panic(fmt.Sprintf("a record of %d bytes was added to a buffer of %d-byte records", len(rec), x.size))
	}
	if len(x.buf)+x.size > cap(x.buf) {
		if len(x.buf) != 0 {
			if err := x.spill(); err != nil {
				return err
			}
		}
		// Reserve one third of the shared budget for this index. This gives all
		// three indexes useful runs when their input is interleaved, while the
		// pool makes their aggregate capacity a hard bound. A fixed 4 MiB run
		// would make a larger caller budget an idle reservation.
		capBytes := x.pool.budget / 3
		capBytes -= capBytes % int64(x.size)
		if capBytes < int64(x.size) {
			capBytes = int64(x.size)
		}
		if capBytes > int64(int(^uint(0)>>1)) || !x.pool.reserve(int(capBytes)) {
			return fmt.Errorf("sort memory budget is exhausted")
		}
		x.buf = make([]byte, 0, int(capBytes))
	}
	x.buf = append(x.buf, rec...)
	return nil
}

func (x *externalIndex) ensureDir() error {
	if x.dir != "" {
		return nil
	}
	dir, err := os.MkdirTemp(x.pool.temp, "overpass-sort-")
	if err != nil {
		return err
	}
	x.dir = dir
	return nil
}

func (x *externalIndex) spill() error {
	if len(x.buf) == 0 {
		return nil
	}
	x.sortAndCompact()
	if err := x.ensureDir(); err != nil {
		return err
	}
	f, err := os.CreateTemp(x.dir, "run-")
	if err != nil {
		return err
	}
	name := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := f.Write(x.buf); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	x.runCount++
	x.pool.release(cap(x.buf))
	x.buf = nil
	ok = true
	return nil
}

func (x *externalIndex) sortAndCompact() {
	r := &recBuf{size: x.size, buf: x.buf}
	r.sortRecords()
	x.buf = r.buf
}

func (x *externalIndex) cleanup() {
	if x.buf != nil {
		x.pool.release(cap(x.buf))
		x.buf = nil
	}
	if x.dir != "" {
		_ = os.RemoveAll(x.dir)
		x.dir = ""
	}
	x.runCount = 0
}

type runReader struct {
	f    *os.File
	r    *bufio.Reader
	size int
	key  []byte
}

func openRun(name string, size int) (*runReader, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	return &runReader{f: f, r: bufio.NewReaderSize(f, 64<<10), size: size, key: make([]byte, size)}, nil
}

func (r *runReader) next() (bool, error) {
	_, err := io.ReadFull(r.r, r.key)
	if err == io.EOF {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading sort run: %w", err)
	}
	return true, nil
}

func (r *runReader) close() error { return r.f.Close() }

type runHeap []*runReader

func (h runHeap) Len() int           { return len(h) }
func (h runHeap) Less(i, j int) bool { return bytes.Compare(h[i].key, h[j].key) < 0 }
func (h runHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *runHeap) Push(x any)        { *h = append(*h, x.(*runReader)) }
func (h *runHeap) Pop() any          { old := *h; n := len(old); x := old[n-1]; *h = old[:n-1]; return x }

// mergeRuns reads sorted fixed-record runs and emits each distinct key once.
func mergeRuns(names []string, size int, emit func([]byte) error) error {
	readers := make([]*runReader, 0, len(names))
	defer func() {
		for _, r := range readers {
			_ = r.close()
		}
	}()
	h := make(runHeap, 0, len(names))
	for _, name := range names {
		r, err := openRun(name, size)
		if err != nil {
			return err
		}
		readers = append(readers, r)
		ok, err := r.next()
		if err != nil {
			return err
		}
		if ok {
			h = append(h, r)
		}
	}
	heap.Init(&h)
	previous := make([]byte, size)
	havePrevious := false
	for h.Len() != 0 {
		r := heap.Pop(&h).(*runReader)
		if !havePrevious || !bytes.Equal(previous, r.key) {
			if err := emit(r.key); err != nil {
				return err
			}
			copy(previous, r.key)
			havePrevious = true
		}
		ok, err := r.next()
		if err != nil {
			return err
		}
		if ok {
			heap.Push(&h, r)
		}
	}
	return nil
}

// runBatches reads no more than mergeFanIn names at once. Thus a generation
// can have any number of runs without retaining one path per spill in memory.
func runBatches(dir string, fn func([]string) error) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	for {
		names, err := d.Readdirnames(mergeFanIn)
		if len(names) != 0 {
			paths := make([]string, len(names))
			for i, name := range names {
				paths[i] = filepath.Join(dir, name)
			}
			if err := fn(paths); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (x *externalIndex) mergePass() error {
	next, err := os.MkdirTemp(x.pool.temp, "overpass-sort-")
	if err != nil {
		return err
	}
	count := 0
	err = runBatches(x.dir, func(names []string) error {
		f, err := os.CreateTemp(next, "run-")
		if err != nil {
			return err
		}
		name := f.Name()
		err = mergeRuns(names, x.size, func(key []byte) error {
			_, err := f.Write(key)
			return err
		})
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(name)
			return err
		}
		count++
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(next)
		return err
	}
	if err := os.RemoveAll(x.dir); err != nil {
		_ = os.RemoveAll(next)
		return err
	}
	x.dir, x.runCount = next, count
	return nil
}

func (x *externalIndex) merge(emit func([]byte) error) error {
	if err := x.spill(); err != nil {
		return err
	}
	for x.runCount > mergeFanIn {
		if err := x.mergePass(); err != nil {
			return err
		}
	}
	if x.runCount == 0 {
		return nil
	}
	return runBatches(x.dir, func(names []string) error { return mergeRuns(names, x.size, emit) })
}

// sortTempPath returns a path suitable for diagnostics in tests.
func sortTempPath(dir string) string { return filepath.Clean(dir) }
