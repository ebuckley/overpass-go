package boltstore

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"go.etcd.io/bbolt"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/quadtile"
	"github.com/ebuckley/overpass-go/store"
)

// This file is the write side of the package: a store.Sink which puts one
// element at a time into a database, and Create, which is the convenient
// form of it when the whole source is already in memory.
//
// # Why one element at a time
//
// Create takes a store.Transaction, so it can only write data which a
// Transaction already holds — and the only Transaction which a loader can
// build is MemTransaction, which holds every element in memory. For a
// country-sized extract that is about 12 GB before one byte is written.
// A Writer takes the elements as they arrive from a reader, so the memory
// of an ingest is the memory of one element plus the writer's own ceiling,
// and not the size of the file.
//
// # Ascending order is a hint, not a requirement
//
// A Writer accepts elements in any order and always writes a correct
// database. Only the size of the file and the time of the write depend on
// the order.
//
// This is the rule of store.Selection seen from the other side. With a
// Selection, "read too much" is always correct; here, "insert out of order"
// is always correct. The hint pays because the package sets FillPercent to
// 1.0, which only fills a page when the keys ascend *across* batches; an OSM
// file carries Sort.Type_then_ID in its header and does ascend, while a
// fixture written by hand in a test may not, and must not be an error.
//
// # Faults are deferred
//
// The three Put methods return no error. The first fault is kept and is
// reported by Close. The precedent is in this package already: Tx keeps a
// decode fault and reports it at Err, for the same reason — store.Sink has
// nowhere to put an error, and a caller which checked one per element would
// make three checks per element for a fault which is the same fault every
// time. After the first fault the writer puts nothing more.
//
// # The memory ceiling
//
// A writer's memory does not grow with the number of elements written,
// except for the three index buffers, which are bounded and which the list
// below prices exactly. This matters because a buffer which grows with the
// input is the fault of MemTransaction in a smaller coat.
//
// Two things use memory, and each has a bound:
//
//   - The open write transaction holds dirty pages until it commits. The
//     writer commits every commitInterval keys because a larger transaction
//     costs more time and memory.
//   - The three index buffers share WriterOptions.SortMemoryBytes. Each uses
//     a fixed capacity, sorts it, and spills one run. The buffer capacities,
//     not only their live lengths, are charged to the shared pool. Run paths
//     stay in a temporary directory and are enumerated in mergeFanIn-sized
//     batches, so path bookkeeping and open descriptors do not grow with the
//     input.
//
// Index keys are 12 bytes for nodes_by_quadtile, 16 bytes for way_by_node,
// and 17 bytes for rel_by_member. The encoded node record is copied from the
// primary bucket while the sorted node index is written. The writer does not
// retain variable-size node records for the index.
//
// # The sort bound is not an ingest RSS bound
//
// bbolt mappings, dirty pages, merge reader buffers, Go runtime overhead, and
// input reader allocations can increase heap and RSS. The sort budget limits
// only aggregate in-memory index-key capacity. See docs/ingest-sort-benchmark.md
// for measured costs.

// commitInterval is how many keys one write transaction holds before it
// commits. It is a measured constant and is deliberately not a caller's
// option: the cost of a transaction is superlinear in its size, so a caller
// who raised it could put the cliff back. See the memory ceiling above for
// the measurement.
const commitInterval = 500_000

// Writer builds a database one element at a time. It is the store.Sink of
// this package, and the thing Create is written in terms of.
//
// The shape of a use is:
//
//	w, err := boltstore.NewWriter(path, osmBase)
//	if err != nil { ... }
//	for e := range source { w.PutNode(e) }
//	if err := w.Close(); err != nil { ... }
//
// Close must be called, and its error must be read: it is where a write
// fault, the three indexes, and the last of the data all arrive.
//
// One goroutine at a time, as Tx is.
type Writer struct {
	db   *bbolt.DB
	path string

	// tx is the open write transaction, and the buckets are its own. Both
	// are replaced at every commit, and are nil after Close.
	tx        *bbolt.Tx
	nodes     *bbolt.Bucket
	ways      *bbolt.Bucket
	relations *bbolt.Bucket
	meta      *bbolt.Bucket

	// pending is how many keys the open transaction holds. It drives the
	// commit interval above.
	pending int

	// The three scattered indexes, collected and sorted at Close. See
	// recbuf.go for why they are flat records and not slices of slices.
	quadNodes *externalIndex
	wayByNode *externalIndex
	relByMbr  *externalIndex

	nodeCount         uint64
	nodeIndexComplete bool

	// err is the first write fault. See the file comment.
	err error
}

var _ store.Sink = (*Writer)(nil)

// The record sizes of the three index buffers, which are the key sizes of
// the three index buckets. codec.go builds each key; these must agree with
// it, and recBuf.add panics if a key of another size arrives.
const (
	quadtileKeySize = 12 // quadtile(4) ‖ id(8)
	pairKeySize     = 16 // node id(8) ‖ way id(8)
	memberKeySize   = 17 // type(1) ‖ ref(8) ‖ relation id(8)
)

// NewWriter opens path for writing and drops whatever database was there,
// so that the result is the elements which are put into this writer and not
// a merge of two extracts. osmBase is the extract's own <meta osm_base>
// stamp, which DB.OSMBase gives back; it may be "". A streaming reader which
// learns the stamp from its header after this call uses SetOSMBase.
//
// A failed write leaves the file in whatever state the last commit left it,
// which is *not* the old database: the writer commits as it goes, so an
// interrupted run leaves a partial store. A caller which needs the
// replacement to be all-or-nothing writes to a temporary path and renames
// it, as cmd/overpass does.
func NewWriter(path string, osmBase string) (*Writer, error) {
	return NewWriterWithOptions(path, osmBase, WriterOptions{})
}

// NewWriterWithOptions opens a Writer with bounded external index sorting.
func NewWriterWithOptions(path string, osmBase string, opts WriterOptions) (*Writer, error) {
	pool, err := newSortPool(opts)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w", path, err)
	}
	// A format rebuild must not retain buckets or free pages from the old
	// database. Callers that need atomic replacement already use a temporary
	// path and rename it after Close.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("creating %s: %w", path, err)
	}
	db, err := bbolt.Open(path, 0o644, nil)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w", path, err)
	}
	w := &Writer{
		db:                db,
		path:              path,
		quadNodes:         newExternalIndex(quadtileKeySize, pool),
		wayByNode:         newExternalIndex(pairKeySize, pool),
		relByMbr:          newExternalIndex(memberKeySize, pool),
		nodeIndexComplete: true,
	}
	if err := w.begin(true); err != nil {
		db.Close()
		return nil, fmt.Errorf("writing %s: %w", path, err)
	}
	if err := w.meta.Put(metaVersion, []byte{formatVersion}); err != nil {
		w.abort()
		return nil, fmt.Errorf("writing %s: %w", path, err)
	}
	// The stamp is copied, because bbolt does not copy what Put is given
	// and the caller's string must not have to outlive the commit.
	if err := w.meta.Put(metaOSMBase, []byte(osmBase)); err != nil {
		w.abort()
		return nil, fmt.Errorf("writing %s: %w", path, err)
	}
	return w, nil
}

// SetOSMBase replaces the database stamp before Close. A streaming reader
// can learn the stamp from its header only after the writer exists. Like a
// Put method, this method defers a write fault to Close.
func (w *Writer) SetOSMBase(osmBase string) {
	w.setMetadata(metaOSMBase, osmBase)
}

// SetAttribution records the source notice before Close.
func (w *Writer) SetAttribution(notice string) {
	w.setMetadata(metaAttribution, notice)
}

func (w *Writer) setMetadata(key []byte, value string) {
	if w.err != nil || w.meta == nil {
		return
	}
	if err := w.meta.Put(key, []byte(value)); err != nil {
		w.fail(err)
	}
}

// bucketNames is the whole schema, in the order Open checks it.
var bucketNames = [][]byte{
	bucketNodes, bucketWays, bucketRelations,
	bucketNodesByQuadtile, bucketWayByNode, bucketRelByMember, bucketMeta,
}

// begin opens a write transaction and finds its buckets. With fresh=true it
// drops the seven buckets of an older database first.
func (w *Writer) begin(fresh bool) error {
	tx, err := w.db.Begin(true)
	if err != nil {
		return err
	}
	if fresh {
		for _, name := range bucketNames {
			if err := tx.DeleteBucket(name); err != nil && !errors.Is(err, bbolt.ErrBucketNotFound) {
				tx.Rollback()
				return err
			}
		}
	}
	buckets := make(map[string]*bbolt.Bucket, len(bucketNames))
	for _, name := range bucketNames {
		b, err := tx.CreateBucketIfNotExists(name)
		if err != nil {
			tx.Rollback()
			return err
		}
		// Ascending keys into a write-once tree: fill each page.
		b.FillPercent = 1.0
		buckets[string(name)] = b
	}
	w.tx = tx
	w.pending = 0
	w.nodes = buckets[string(bucketNodes)]
	w.ways = buckets[string(bucketWays)]
	w.relations = buckets[string(bucketRelations)]
	w.meta = buckets[string(bucketMeta)]
	return nil
}

// wrote counts n keys against the commit interval and commits when it is
// reached. A commit invalidates every bucket pointer, so a new transaction
// is opened at once and the pointers are replaced.
func (w *Writer) wrote(n int) {
	w.pending += n
	if w.pending < commitInterval {
		return
	}
	if err := w.tx.Commit(); err != nil {
		w.tx = nil
		w.fail(err)
		return
	}
	w.tx = nil
	if err := w.begin(false); err != nil {
		w.fail(err)
	}
}

// abort rolls the open transaction back and closes the database. It is the
// failure path of the constructor; Close is the path of everything else.
func (w *Writer) abort() {
	if w.tx != nil {
		w.tx.Rollback()
		w.tx = nil
	}
	w.quadNodes.cleanup()
	w.wayByNode.cleanup()
	w.relByMbr.cleanup()
	w.db.Close()
}

// fail keeps the first fault and stops the writer. See the file comment.
func (w *Writer) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

// PutNode writes one node, and buffers its quadtile posting.
//
// Every key and every value below is freshly allocated, and it must be:
// bbolt does not copy what Put is given, so one scratch buffer reused
// across elements would write the last element's bytes under every key.
// That is silent corruption of the whole database.
func (w *Writer) PutNode(n datatypes.NodeSkeleton) {
	if w.err != nil {
		return
	}
	if err := w.nodes.Put(idKey(nil, n.ID), encodeNode(nil, n)); err != nil {
		w.fail(err)
		return
	}
	if validCoordinate(n.Lat, n.Lon) {
		var key [quadtileKeySize]byte
		if err := w.quadNodes.add(quadtileKey(key[:0], uint32(quadtile.NodeIndexAt(n.Lat, n.Lon)), n.ID)); err != nil {
			w.fail(err)
			return
		}
	} else {
		// A missing posting must never hide a stored node. Keep the primary
		// data, but leave the optional index incomplete so readers scan.
		w.nodeIndexComplete = false
	}
	w.nodeCount++
	w.wrote(1)
}

// PutWay writes one way, and buffers one way_by_node entry per node
// reference.
func (w *Writer) PutWay(way datatypes.WaySkeleton) {
	if w.err != nil {
		return
	}
	if err := w.ways.Put(idKey(nil, way.ID), encodeWay(nil, way)); err != nil {
		w.fail(err)
		return
	}
	// A way which names one node twice buffers one key twice. Both become
	// a Put of the same key, which is harmless.
	var key [pairKeySize]byte
	for _, ref := range way.NodeRefs {
		if err := w.wayByNode.add(pairKey(key[:0], ref, way.ID)); err != nil {
			w.fail(err)
			return
		}
	}
	w.wrote(1)
}

// PutRelation writes one relation, and buffers one rel_by_member entry per
// member.
func (w *Writer) PutRelation(r datatypes.RelationSkeleton) {
	if w.err != nil {
		return
	}
	if err := w.relations.Put(idKey(nil, r.ID), encodeRelation(nil, r)); err != nil {
		w.fail(err)
		return
	}
	var key [memberKeySize]byte
	for _, m := range r.Members {
		k, ok := memberKey(key[:0], m.Type, m.Ref, r.ID)
		if !ok {
			// A member type this rewrite does not know is not indexed.
			// It is also not reachable: the readers only ever write the
			// three OSM types.
			continue
		}
		if err := w.relByMbr.add(k); err != nil {
			w.fail(err)
			return
		}
	}
	w.wrote(1)
}

// Abort stops the writer without building indexes or committing its current
// batch. Earlier batches can remain in the file, so callers must use Abort
// only for a temporary database that they will remove.
func (w *Writer) Abort() {
	if w.db == nil {
		return
	}
	w.abort()
	w.db = nil
}

// Close writes the three indexes, finishes the database, and reports the
// first write fault, if any. It closes the file whether or not there was a
// fault, and a second call does nothing but report the same fault again,
// worded the same way: a caller which logs the error of every Close must
// not see two different sentences for one fault.
func (w *Writer) Close() error {
	if w.db == nil {
		if w.err != nil {
			return fmt.Errorf("writing %s: %w", w.path, w.err)
		}
		return nil
	}
	if w.err == nil {
		w.finish()
	}
	if w.err != nil {
		w.abort()
		w.db = nil
		return fmt.Errorf("writing %s: %w", w.path, w.err)
	}
	w.quadNodes.cleanup()
	w.wayByNode.cleanup()
	w.relByMbr.cleanup()
	if err := w.db.Close(); err != nil {
		w.db = nil
		return fmt.Errorf("writing %s: %w", w.path, err)
	}
	w.db = nil
	return nil
}

// finish writes the three indexes and commits their count and completion
// marker together in the final metadata transaction.
func (w *Writer) finish() {
	// Each index is sorted and written, and its buffer is freed at once, so
	// that the memory of one index is back before the next one is sorted.
	for _, index := range []struct {
		name        []byte
		buf         *externalIndex
		nodeRecords bool
	}{
		{bucketNodesByQuadtile, w.quadNodes, true},
		{bucketWayByNode, w.wayByNode, false},
		{bucketRelByMember, w.relByMbr, false},
	} {
		w.writeIndex(index.name, index.buf, index.nodeRecords)
		index.buf.cleanup()
		if w.err != nil {
			return
		}
	}

	// The count and marker are deliberately final. A committed marker means
	// that the complete posting bucket and its count are committed with it.
	var countBuf [8]byte
	binary.BigEndian.PutUint64(countBuf[:], w.nodeCount)
	if err := w.meta.Put(metaNodeCount, append([]byte(nil), countBuf[:]...)); err != nil {
		w.fail(err)
		return
	}
	if w.nodeIndexComplete {
		if err := w.meta.Put(metaNodeIndexComplete, []byte{1}); err != nil {
			w.fail(err)
			return
		}
	}
	if w.tx != nil {
		if err := w.tx.Commit(); err != nil {
			w.tx = nil
			w.fail(err)
			return
		}
		w.tx = nil
	}
}

// writeIndex sorts and compacts one index buffer, then writes it in
// ascending key order, committing at the same interval as everything else.
//
// The keys are sorted first because a scattered insert splits pages and
// stops FillPercent from helping — 3.6 times the time and 3.9 times the file
// in the measurement recbuf.go quotes. Equal posting keys are compacted
// before this loop, so they do not add write work.
func (w *Writer) writeIndex(name []byte, buf *externalIndex, nodeRecords bool) {
	bucket := w.tx.Bucket(name)
	if bucket == nil {
		w.fail(fmt.Errorf("the %s bucket is missing", name))
		return
	}
	bucket.FillPercent = 1.0

	// bbolt retains key bytes until Commit. Merge readers reuse their record
	// buffers, so retain one copy of every key in the current write batch.
	var retained [][]byte
	err := buf.merge(func(key []byte) error {
		var value []byte
		if nodeRecords {
			value = w.nodes.Get(key[4:])
			if value == nil {
				return fmt.Errorf("node %d in the quadtile index has no primary record", binary.BigEndian.Uint64(key[4:]))
			}
		}
		stableKey := append([]byte(nil), key...)
		retained = append(retained, stableKey)
		if err := bucket.Put(stableKey, value); err != nil {
			return err
		}
		w.pending++
		if w.pending < commitInterval {
			return nil
		}
		if err := w.tx.Commit(); err != nil {
			w.tx = nil
			return err
		}
		w.tx = nil
		if err := w.begin(false); err != nil {
			return err
		}
		retained = nil
		bucket = w.tx.Bucket(name)
		if bucket == nil {
			return fmt.Errorf("the %s bucket is missing", name)
		}
		bucket.FillPercent = 1.0
		return nil
	})
	if err != nil {
		w.fail(err)
	}
}

// Create writes the whole of src to a new database at path, replacing
// whatever was there. osmBase is the extract's own <meta osm_base> stamp,
// which DB.OSMBase gives back; it may be "".
//
// It is a Writer filled from a source which is already in memory, which is
// what every test in this repository has. A reader which cannot hold its
// source uses a Writer directly.
func Create(path string, src store.Transaction, osmBase string) error {
	w, err := NewWriter(path, osmBase)
	if err != nil {
		return err
	}
	for n := range src.Nodes(store.All()) {
		w.PutNode(n)
	}
	for way := range src.Ways(store.All()) {
		w.PutWay(way)
	}
	for r := range src.Relations(store.All()) {
		w.PutRelation(r)
	}
	return w.Close()
}
