// Package boltstore is the file-backed store.Transaction: one bbolt
// database, memory-mapped, written once and then only read.
//
// It is the second implementation of the seam package store opened, and it
// exists for the reason PLAN.md's storage-seam entry gives: MemTransaction
// holds the whole extract in memory and every statement scans all of it, so
// both costs grow with the size of the extract and not with the size of the
// answer. Here a read is a tree descent into a page the kernel already
// holds, and a scan of one element type touches one bucket.
//
// # Why bbolt and not a database
//
// The workload is unusual: the store is written once, by Create, and then
// only read. That removes most of what a general database is for. bbolt is
// a memory-mapped copy-on-write B+tree, so a bulk load is one write
// transaction with ascending keys, a read transaction *is* a consistent
// snapshot (which is Nonsynced_Transaction plus the C++ dispatcher's
// copy-on-write read token in one call), and a cursor Seek over big-endian
// keys is the C++'s range iterator spelled in Go. PLAN.md records the four
// candidates it was weighed against.
//
// # The lifecycle store.Transaction does not have
//
// store.Transaction is six read methods and nothing else: no Open, no
// Begin, no Close. A file-backed store needs all three, so they live on DB
// and on Tx, and only Tx implements the interface:
//
//	db, err := boltstore.Open(path)   // or Create, which writes one
//	defer db.Close()
//	tx, err := db.Read()              // a snapshot
//	defer tx.Close()
//	engine.RunQL(query, tx, w, opts)  // tx is a store.Transaction
//
// One read transaction for the length of one query is the intended shape,
// and it is the right one: every statement of a query then sees the same
// data, which is what the C++ guarantees through its own read token.
//
// A read transaction holds bbolt's mmap open, so a Tx that is never closed
// keeps the database file from being reclaimed. DB.View runs one for the
// length of a function and closes it, which is the shape to prefer.
//
// # The schema
//
// It follows the C++'s own file list, one bucket where it has one file:
//
//	nodes, ways, relations   id(8)                  -> the encoded element
//	nodes_by_cell            cell(4)‖id(8)          -> empty
//	way_by_node              node id(8)‖way id(8)   -> empty
//	rel_by_member            type(1)‖ref(8)‖rel(8)  -> empty
//	meta                     a name                 -> a value
//
// Every id key is 8 bytes big-endian, so that bbolt's byte order over keys
// is numeric order over ids. That equality is what makes a bucket scan
// satisfy the ascending-id contract of package store without sorting.
//
// The last two buckets have no C++ analogue, and they are the reason this
// package is worth more than a faster MemTransaction. recurse's parent
// lookups (`<`, `<<`, `w(bn)`) are a full scan of every way or every
// relation, in both implementations of the interface, because no storage
// *format* fixes reverse membership — only a built index does. These two
// turn that scan into a prefix seek, and package store's ParentIndex is how
// a statement asks for it (WaysByNode, RelationsByMember).
//
// nodes_by_cell is the spatial one, and it is deliberately coarser than the
// C++'s quadtile: a 0.1-degree grid, with the cell number of the two
// coordinates side by side. See nodesInBbox for what that buys and what it
// gives up.
//
// # The rule that matters
//
// A []byte from bbolt is a window into the memory-mapped file, valid only
// while its transaction is open. Every skeleton this package returns
// outlives the call that made it. codec.go holds that rule, and holds it
// structurally rather than by care: read its file comment before changing
// anything there.
package boltstore

import (
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"

	"go.etcd.io/bbolt"

	"overpass-go/datatypes"
	"overpass-go/geometry"
	"overpass-go/store"
)

// The bucket names of the schema above.
var (
	bucketNodes       = []byte("nodes")
	bucketWays        = []byte("ways")
	bucketRelations   = []byte("relations")
	bucketNodesByCell = []byte("nodes_by_cell")
	bucketWayByNode   = []byte("way_by_node")
	bucketRelByMember = []byte("rel_by_member")
	bucketMeta        = []byte("meta")

	metaVersion   = []byte("format_version")
	metaOSMBase   = []byte("osm_base")
	metaNodeCount = []byte("node_count")
)

// formatVersion is written into the meta bucket and checked by Open, so
// that a database written by an older codec fails as itself rather than as
// a corrupt value.
//
// Version 2 added the node_count entry of the meta bucket, which
// nodesInBbox needs in order to know how selective the cell index is. A
// version 1 database does not have that entry, so it fails at Open as
// itself, which is what the version number is for.
const formatVersion = 2

// DB is one open bbolt database. It is not a store.Transaction: a read goes
// through Read or View, which is where the snapshot begins.
type DB struct {
	db      *bbolt.DB
	osmBase string

	// nodeCount is the number of nodes Create wrote, read out of the meta
	// bucket at Open. nodesInBbox measures the selectivity of the cell
	// index against it; see there.
	nodeCount int
}

// Create writes the whole of src to a new database at path, replacing
// whatever was there. osmBase is the extract's own <meta osm_base> stamp,
// which OSMBase gives back; it may be "".
//
// The write is one transaction with ascending keys and FillPercent 1.0,
// which is what a write-once store should pay for: a page is filled before
// the next one is opened, so the tree is as small and as shallow as the
// data allows.
func Create(path string, src store.Transaction, osmBase string) error {
	db, err := bbolt.Open(path, 0o644, nil)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	defer db.Close()

	err = db.Update(func(tx *bbolt.Tx) error {
		// Drop whatever was there, so that Create over an existing file
		// gives the contents of src and not a merge of two extracts.
		for _, name := range [][]byte{
			bucketNodes, bucketWays, bucketRelations,
			bucketNodesByCell, bucketWayByNode, bucketRelByMember, bucketMeta,
		} {
			if err := tx.DeleteBucket(name); err != nil && !errors.Is(err, bbolt.ErrBucketNotFound) {
				return err
			}
		}
		return writeAll(tx, src, osmBase)
	})
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// writeAll is Create's body, inside the one write transaction.
func writeAll(tx *bbolt.Tx, src store.Transaction, osmBase string) error {
	buckets := map[string]*bbolt.Bucket{}
	for _, name := range [][]byte{
		bucketNodes, bucketWays, bucketRelations,
		bucketNodesByCell, bucketWayByNode, bucketRelByMember, bucketMeta,
	} {
		b, err := tx.CreateBucket(name)
		if err != nil {
			return err
		}
		// Ascending keys into a write-once tree: fill each page.
		b.FillPercent = 1.0
		buckets[string(name)] = b
	}

	meta := buckets[string(bucketMeta)]
	if err := meta.Put(metaVersion, []byte{formatVersion}); err != nil {
		return err
	}
	if err := meta.Put(metaOSMBase, []byte(osmBase)); err != nil {
		return err
	}

	// Every key and every value below is freshly allocated, and it must be.
	//
	// This is the write-side half of codec.go's must-copy rule, and it bites
	// the same way: bbolt does not copy what Put is given. The key and the
	// value have to stay valid until the transaction commits, so one scratch
	// buffer reused across elements writes the *last* element's bytes under
	// every key. That is silent corruption of the whole database, and it is
	// what an earlier draft of this function did.

	nodes := buckets[string(bucketNodes)]
	cells := buckets[string(bucketNodesByCell)]
	nodeCount := uint64(0)
	for n := range src.Nodes(store.All()) {
		if err := nodes.Put(idKey(nil, n.ID), encodeNode(nil, n)); err != nil {
			return err
		}
		if err := cells.Put(cellKey(nil, n.Lat, n.Lon, n.ID), nil); err != nil {
			return err
		}
		nodeCount++
	}
	// The node count is written here and read at Open, and it is not
	// counted at read time: Bucket.Stats walks the whole bucket, which is
	// the cost nodesInBbox is trying to keep away from. The store is
	// written once and then only read, so the count cannot go stale.
	var countBuf [8]byte
	binary.BigEndian.PutUint64(countBuf[:], nodeCount)
	if err := meta.Put(metaNodeCount, countBuf[:]); err != nil {
		return err
	}

	ways := buckets[string(bucketWays)]
	byNode := buckets[string(bucketWayByNode)]
	for w := range src.Ways(store.All()) {
		if err := ways.Put(idKey(nil, w.ID), encodeWay(nil, w)); err != nil {
			return err
		}
		// A way that names one node twice would write one key twice,
		// which is a Put of the same key and therefore harmless.
		for _, ref := range w.NodeRefs {
			if err := byNode.Put(pairKey(nil, ref, w.ID), nil); err != nil {
				return err
			}
		}
	}

	relations := buckets[string(bucketRelations)]
	byMember := buckets[string(bucketRelByMember)]
	for r := range src.Relations(store.All()) {
		if err := relations.Put(idKey(nil, r.ID), encodeRelation(nil, r)); err != nil {
			return err
		}
		for _, m := range r.Members {
			k, ok := memberKey(nil, m.Type, m.Ref, r.ID)
			if !ok {
				// A member type this rewrite does not know is not
				// indexed. It is also not reachable: the loaders only
				// ever write the three OSM types.
				continue
			}
			if err := byMember.Put(k, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// Open opens an existing database for reading.
func Open(path string) (*DB, error) {
	db, err := bbolt.Open(path, 0o644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	out := &DB{db: db}
	err = db.View(func(tx *bbolt.Tx) error {
		meta := tx.Bucket(bucketMeta)
		if meta == nil {
			return errors.New("this is not an overpass-go store: it has no meta bucket")
		}
		v := meta.Get(metaVersion)
		if len(v) != 1 || v[0] != formatVersion {
			return fmt.Errorf("format version %v, want %d", v, formatVersion)
		}
		// Only the three element buckets are checked. The three index
		// buckets - nodes_by_cell, way_by_node and rel_by_member - are
		// permitted to be absent, and every reader of them falls back to a
		// full scan when they are: an index is optional by definition, and
		// "read everything" is always a correct answer.
		for _, name := range [][]byte{bucketNodes, bucketWays, bucketRelations} {
			if tx.Bucket(name) == nil {
				return fmt.Errorf("the %s bucket is missing", name)
			}
		}
		count := meta.Get(metaNodeCount)
		if len(count) != 8 {
			return fmt.Errorf("the node count is %d bytes, want 8", len(count))
		}
		out.nodeCount = int(binary.BigEndian.Uint64(count))
		// The string conversion copies, which it must: the value is a
		// window into the mmap and this outlives the transaction.
		out.osmBase = string(meta.Get(metaOSMBase))
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	return out, nil
}

// Close closes the database. Every Tx must be closed first.
func (d *DB) Close() error { return d.db.Close() }

// OSMBase is the <meta osm_base> stamp Create was given.
func (d *DB) OSMBase() string { return d.osmBase }

// Read begins a read transaction: a snapshot of the whole store, and a
// store.Transaction. The caller must Close it.
func (d *DB) Read() (*Tx, error) {
	tx, err := d.db.Begin(false)
	if err != nil {
		return nil, err
	}
	return newTx(tx, d.nodeCount), nil
}

// View runs fn against one read transaction and closes it afterwards, which
// is the shape to prefer: a Tx that is never closed holds the mmap open.
func (d *DB) View(fn func(store.Transaction) error) error {
	return d.db.View(func(tx *bbolt.Tx) error { return fn(newTx(tx, d.nodeCount)) })
}

// Tx is one read transaction, and the store.Transaction of this package.
//
// It is a snapshot: two scans of it agree, and a scan may be live while
// another runs, which package storetest pins because `query` runs one scan
// per element type and `recurse` nests one inside another.
//
// One goroutine at a time. A bbolt read transaction is itself safe for
// several goroutines, but this type is not: a decoding failure writes the
// err field with no synchronization, and Err reads it with none either. One
// read transaction for the length of one query, used by the goroutine that
// began it, is the intended shape, and it is what every caller in this
// repository does.
type Tx struct {
	tx        *bbolt.Tx
	nodes     *bbolt.Bucket
	ways      *bbolt.Bucket
	relations *bbolt.Bucket
	cells     *bbolt.Bucket
	wayByNode *bbolt.Bucket
	relByMbr  *bbolt.Bucket

	// nodeCount is DB.nodeCount, carried here for nodesInBbox.
	nodeCount int

	// err holds the first decoding failure of this transaction. A corrupt
	// value cannot be reported through the interface, which has no error
	// anywhere in it, so the element is skipped and the fault is kept for
	// Err. See the doc comment on Err.
	err error
}

var (
	_ store.Transaction = (*Tx)(nil)
	_ store.ParentIndex = (*Tx)(nil)
)

func newTx(tx *bbolt.Tx, nodeCount int) *Tx {
	return &Tx{
		tx:        tx,
		nodeCount: nodeCount,
		nodes:     tx.Bucket(bucketNodes),
		ways:      tx.Bucket(bucketWays),
		relations: tx.Bucket(bucketRelations),
		cells:     tx.Bucket(bucketNodesByCell),
		wayByNode: tx.Bucket(bucketWayByNode),
		relByMbr:  tx.Bucket(bucketRelByMember),
	}
}

// Close ends the read transaction and releases its hold on the mmap.
func (t *Tx) Close() error { return t.tx.Rollback() }

// Err reports the first value this transaction failed to decode, if any.
//
// store.Transaction has no error in it anywhere: a by-id miss is ok=false
// and a scan is an iter.Seq of skeletons, because every caller in this
// repository treats a missing element as ordinary. A *corrupt* element is
// not ordinary, and there is nowhere to say so — so it is dropped, as a
// deleted one would be, and recorded here. A caller that cares (cmd/overpass
// does) checks Err after a run and reports it.
func (t *Tx) Err() error { return t.err }

func (t *Tx) fail(err error) {
	if t.err == nil {
		t.err = err
	}
}

func (t *Tx) NodeByID(id datatypes.ObjectID) (datatypes.NodeSkeleton, bool) {
	var key [8]byte
	value := t.nodes.Get(idKey(key[:0], id))
	if value == nil {
		return datatypes.NodeSkeleton{}, false
	}
	n, err := decodeNode(id, value)
	if err != nil {
		t.fail(err)
		return datatypes.NodeSkeleton{}, false
	}
	return n, true
}

func (t *Tx) WayByID(id datatypes.ObjectID) (datatypes.WaySkeleton, bool) {
	var key [8]byte
	value := t.ways.Get(idKey(key[:0], id))
	if value == nil {
		return datatypes.WaySkeleton{}, false
	}
	w, err := decodeWay(id, value)
	if err != nil {
		t.fail(err)
		return datatypes.WaySkeleton{}, false
	}
	return w, true
}

func (t *Tx) RelationByID(id datatypes.ObjectID) (datatypes.RelationSkeleton, bool) {
	var key [8]byte
	value := t.relations.Get(idKey(key[:0], id))
	if value == nil {
		return datatypes.RelationSkeleton{}, false
	}
	r, err := decodeRelation(id, value)
	if err != nil {
		t.fail(err)
		return datatypes.RelationSkeleton{}, false
	}
	return r, true
}

func (t *Tx) Nodes(sel store.Selection) iter.Seq[datatypes.NodeSkeleton] {
	if sel.IDs != nil {
		return byIDs(t, t.nodes, sel.IDs, decodeNode)
	}
	if sel.Bbox != nil {
		if ids, ok := t.nodesInBbox(*sel.Bbox); ok {
			return byIDs(t, t.nodes, ids, decodeNode)
		}
	}
	return scan(t, t.nodes, decodeNode)
}

func (t *Tx) Ways(sel store.Selection) iter.Seq[datatypes.WaySkeleton] {
	if sel.IDs != nil {
		return byIDs(t, t.ways, sel.IDs, decodeWay)
	}
	// Selection.Bbox is not answered for a way: a way's own coordinates
	// are its nodes', so a way index would be the C++'s parent-tile
	// computation, which this rewrite does not have. Returning everything
	// is what the "may return more, never less" rule allows.
	return scan(t, t.ways, decodeWay)
}

func (t *Tx) Relations(sel store.Selection) iter.Seq[datatypes.RelationSkeleton] {
	if sel.IDs != nil {
		return byIDs(t, t.relations, sel.IDs, decodeRelation)
	}
	return scan(t, t.relations, decodeRelation)
}

// decoder is the shape of the three decode functions of codec.go.
type decoder[T any] func(datatypes.ObjectID, []byte) (T, error)

// scan walks a whole bucket, which is ascending id order because a key is
// big-endian. A value that does not decode is skipped and recorded, for the
// reason Err documents.
func scan[T any](t *Tx, b *bbolt.Bucket, decode decoder[T]) iter.Seq[T] {
	return func(yield func(T) bool) {
		if b == nil {
			return
		}
		c := b.Cursor()
		for key, value := c.First(); key != nil; key, value = c.Next() {
			e, ok := decodeAt(t, key, value, decode)
			if !ok {
				continue
			}
			if !yield(e) {
				return
			}
		}
	}
}

// byIDs walks the named ids in ascending order, one Seek each, which is the
// C++'s discrete iterator: a tree descent per id rather than a walk of the
// whole bucket. An absent id is skipped and a repeated one yields once,
// which package storetest pins.
func byIDs[T any](t *Tx, b *bbolt.Bucket, ids []datatypes.ObjectID, decode decoder[T]) iter.Seq[T] {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	return func(yield func(T) bool) {
		if b == nil {
			return
		}
		var scratch [8]byte
		for _, id := range sorted {
			key := idKey(scratch[:0], id)
			value := b.Get(key)
			if value == nil {
				continue
			}
			e, ok := decodeAt(t, key, value, decode)
			if !ok {
				continue
			}
			if !yield(e) {
				return
			}
		}
	}
}

// decodeAt turns one key/value pair into an element, recording a corrupt
// key or value rather than returning it.
func decodeAt[T any](t *Tx, key, value []byte, decode decoder[T]) (T, bool) {
	var zero T
	id, err := idOf(key)
	if err != nil {
		t.fail(err)
		return zero, false
	}
	e, err := decode(id, value)
	if err != nil {
		t.fail(err)
		return zero, false
	}
	return e, true
}

// WaysByNode is the reverse of a way's node list, out of the way_by_node
// bucket: one prefix seek per node id instead of the full scan
// recurse.parentWays does against a backend with no such index.
//
// The result is ascending by way id, as every scan of this package is, and
// a way that holds two of the named nodes arrives once.
func (t *Tx) WaysByNode(nodeIDs []datatypes.ObjectID) iter.Seq[datatypes.WaySkeleton] {
	return func(yield func(datatypes.WaySkeleton) bool) {
		if t.wayByNode == nil {
			return
		}
		for _, id := range collectSeconds(t.wayByNode, nodeIDs) {
			w, ok := t.WayByID(id)
			if !ok {
				continue
			}
			if !yield(w) {
				return
			}
		}
	}
}

// RelationsByMember is the same for a relation's member list, out of
// rel_by_member. memberType is "node", "way" or "relation"; anything else
// names nothing.
func (t *Tx) RelationsByMember(memberType string, refs []datatypes.ObjectID) iter.Seq[datatypes.RelationSkeleton] {
	return func(yield func(datatypes.RelationSkeleton) bool) {
		code, ok := memberTypeCode(memberType)
		if !ok || t.relByMbr == nil {
			return
		}
		for _, id := range collectSecondsPrefixed(t.relByMbr, code, refs) {
			r, ok := t.RelationByID(id)
			if !ok {
				continue
			}
			if !yield(r) {
				return
			}
		}
	}
}

// collectSeconds walks the pair keys under each of firsts and returns the
// second halves, sorted and deduplicated.
func collectSeconds(b *bbolt.Bucket, firsts []datatypes.ObjectID) []datatypes.ObjectID {
	var out []datatypes.ObjectID
	var scratch [16]byte
	c := b.Cursor()
	for _, first := range firsts {
		prefix := idKey(scratch[:0], first)
		for key, _ := c.Seek(prefix); key != nil && hasPrefix(key, prefix); key, _ = c.Next() {
			if second, err := idOf(key[8:]); err == nil {
				out = append(out, second)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// collectSecondsPrefixed is collectSeconds for the member keys, which carry
// a one-byte type in front of the ref.
func collectSecondsPrefixed(b *bbolt.Bucket, code byte, refs []datatypes.ObjectID) []datatypes.ObjectID {
	var out []datatypes.ObjectID
	var scratch [17]byte
	c := b.Cursor()
	for _, ref := range refs {
		prefix := idKey(append(scratch[:0], code), ref)
		for key, _ := c.Seek(prefix); key != nil && hasPrefix(key, prefix); key, _ = c.Next() {
			if second, err := idOf(key[9:]); err == nil {
				out = append(out, second)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func hasPrefix(key, prefix []byte) bool {
	return len(key) >= len(prefix) && string(key[:len(prefix)]) == string(prefix)
}

// nodesInBbox answers a Selection.Bbox from the nodes_by_cell bucket: the
// ids of every node in a cell the box touches. ok=false means "read
// everything instead", which is always allowed.
//
// The grid is 0.1 degrees, and the answer is deliberately wider than the
// box: a cell that the border merely touches is read whole. That is the
// safe direction — the caller filters again, and every caller of a bbox
// Selection in this repository does — and it is the reason this is a grid
// and not the C++'s quadtile index. The quadtile machinery is in package
// geo already (areablock.go), but it encodes a *polygon's* tiles, and using
// it here would put the border arithmetic of the answer in two places. A
// hint that is wrong loses elements silently, which is the failure this
// whole seam is arranged against.
//
// The cost of the coarse grid is read amplification near the border, which
// is bounded: 0.1 degrees is about 11 km of latitude.
//
// # The bail-out for a box that selects almost everything
//
// An index that names most of the nodes is slower than no index at all.
// byIDs pays a root-to-leaf tree descent for each id, where a scan is one
// cursor walk that takes every element of a leaf page from the leaf it is
// already on. Measured over 200 000 nodes in one file, walked to
// exhaustion:
//
//	All()                    200 000 elements    18 ms
//	bbox, the whole world    200 000 elements    120-172 ms
//	bbox, half the world      58 601 elements    33 ms
//	bbox, 20 by 20 degrees          0 elements    0.17 ms
//
// The index wins by orders of magnitude while it is selective, and loses by
// about 7 to 10 times while it is not. The crossover is near 30 percent of
// the store. So this function gives up when the id list is more than a
// quarter of the node count: one quarter is on the safe side of the
// crossover, and the answer stays correct because ok=false means "read
// everything", which is always permitted.
//
// The three benchmarks of selectivity_test.go are that measurement kept:
// with the bail-out the whole-world box costs 12 ms against 7.6 ms for
// All(), where without it the same box costs 58 ms. What is left is the
// walk of the cell index that the bail-out then throws away.
//
// A better fix is possible and is more work: let the wide case walk the
// nodes bucket with a cursor and skip the ids it does not want, instead of
// one seek per id. PLAN.md records why this rewrite did not take it.
func (t *Tx) nodesInBbox(box geometry.Bbox) ([]datatypes.ObjectID, bool) {
	if t.cells == nil {
		return nil, false
	}
	latLo, lonLo := cellOf(box.South, box.West)
	latHi, lonHi := cellOf(box.North, box.East)
	if latHi < latLo || lonHi < lonLo {
		// store.WithinBbox refuses such a box, so this is unreachable
		// through the sanctioned path. Reading everything is the answer
		// that cannot be wrong.
		return nil, false
	}

	var ids []datatypes.ObjectID
	var scratch [12]byte
	c := t.cells.Cursor()
	for lat := latLo; lat <= latHi; lat++ {
		// One seek per row of cells, then a walk to the end of the row's
		// longitude span. The key order is lat-major, so a row is
		// contiguous and the walk stops at the first cell past lonHi.
		start := cellPrefix(scratch[:0], lat, lonLo)
		for key, _ := c.Seek(start); key != nil && len(key) == 12; key, _ = c.Next() {
			keyLat, keyLon := cellOfKey(key)
			if keyLat != lat {
				break
			}
			if keyLon > lonHi {
				break
			}
			if id, err := idOf(key[4:]); err == nil {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids)*4 > t.nodeCount {
		// An index this unselective is slower than the scan. See above.
		return nil, false
	}
	return ids, true
}

// cellOf is the grid cell of one coordinate. A coordinate outside the valid
// range is clamped into the border cell rather than refused: a node there is
// data this rewrite does not validate, and dropping it would be the silent
// failure.
func cellOf(lat, lon float64) (uint16, uint16) {
	return quantize(lat, -90, 180), quantize(lon, -180, 360)
}

func quantize(v, origin, span float64) uint16 {
	if math.IsNaN(v) {
		return 0
	}
	cells := span * 10
	c := math.Floor((v - origin) * 10)
	if c < 0 {
		c = 0
	}
	if c > cells-1 {
		c = cells - 1
	}
	return uint16(c)
}
