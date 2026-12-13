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
//	nodes_by_quadtile        quadtile(4)‖id(8)      -> encoded node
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
// nodes_by_quadtile is one C++ Uint32_Index posting per valid node. Each
// posting holds the encoded node, so a spatial read does not return to the
// ID-keyed bucket. Its completion marker makes an interrupted or
// invalid-coordinate index fall back to a full node scan. Way and relation
// bbox selection still scans; their parent postings are deferred.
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
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"

	"go.etcd.io/bbolt"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/quadtile"
	"github.com/ebuckley/overpass-go/store"
)

// The bucket names of the schema above.
var (
	bucketNodes           = []byte("nodes")
	bucketWays            = []byte("ways")
	bucketRelations       = []byte("relations")
	bucketNodesByQuadtile = []byte("nodes_by_quadtile")
	bucketWayByNode       = []byte("way_by_node")
	bucketRelByMember     = []byte("rel_by_member")
	bucketMeta            = []byte("meta")

	metaVersion           = []byte("format_version")
	metaOSMBase           = []byte("osm_base")
	metaAttribution       = []byte("attribution")
	metaNodeCount         = []byte("node_count")
	metaNodeIndexComplete = []byte("node_quadtile_complete")
)

// formatVersion is written into the meta bucket and checked by Open, so
// that a database written by an older codec fails as itself rather than as
// a corrupt value.
//
// Version 4 stores the encoded node as each C++-compatible quadtile posting
// value. It requires a fresh database; Open rejects earlier versions.
const formatVersion = 4

// DB is one open bbolt database. It is not a store.Transaction: a read goes
// through Read or View, which is where the snapshot begins.
type DB struct {
	db          *bbolt.DB
	osmBase     string
	attribution string

	// nodeCount is the number of nodes Create wrote, read out of the meta
	// bucket at Open. nodeRecordsInBbox uses it for the deterministic work budget.
	nodeCount int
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
		// Only element buckets are required. Reverse indexes and an incomplete
		// node index are optional: their readers fall back to a full scan.
		for _, name := range [][]byte{bucketNodes, bucketWays, bucketRelations} {
			if tx.Bucket(name) == nil {
				return fmt.Errorf("the %s bucket is missing", name)
			}
		}
		count := meta.Get(metaNodeCount)
		complete := meta.Get(metaNodeIndexComplete)
		quad := tx.Bucket(bucketNodesByQuadtile)
		if complete != nil && (len(complete) != 1 || complete[0] != 1) {
			return fmt.Errorf("the node quadtile completion marker is malformed")
		}
		if complete != nil && quad == nil {
			return errors.New("the node quadtile completion marker has no bucket")
		}
		if complete != nil {
			if len(count) != 8 {
				return fmt.Errorf("the node count is %d bytes, want 8", len(count))
			}
			out.nodeCount = int(binary.BigEndian.Uint64(count))
		}
		// An interrupted writer can commit primary records and postings before
		// its final count and completion transaction. Without the marker, the
		// count is not useful and all node reads safely scan primary records.
		// The string conversion copies, which it must: the value is a
		// window into the mmap and this outlives the transaction.
		out.osmBase = string(meta.Get(metaOSMBase))
		out.attribution = string(meta.Get(metaAttribution))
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

// Attribution is the optional source notice for a database.
func (d *DB) Attribution() string { return d.attribution }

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
	quadNodes *bbolt.Bucket
	wayByNode *bbolt.Bucket
	relByMbr  *bbolt.Bucket

	// nodeCount is DB.nodeCount, carried here for nodeRecordsInBbox.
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
	quad := tx.Bucket(bucketNodesByQuadtile)
	meta := tx.Bucket(bucketMeta)
	if meta == nil || len(meta.Get(metaNodeIndexComplete)) != 1 || meta.Get(metaNodeIndexComplete)[0] != 1 {
		quad = nil
	}
	return &Tx{
		tx:        tx,
		nodeCount: nodeCount,
		nodes:     tx.Bucket(bucketNodes),
		ways:      tx.Bucket(bucketWays),
		relations: tx.Bucket(bucketRelations),
		quadNodes: quad,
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
		if records, ok := t.nodeRecordsInBbox(*sel.Bbox); ok {
			return nodesFromQuadtile(t, records, *sel.Bbox)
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
// whole bucket. It reuses one cursor so that each lookup does not create its
// own bbolt cursor. An absent id is skipped and a repeated one yields once,
// which package storetest pins.
func byIDs[T any](t *Tx, b *bbolt.Bucket, ids []datatypes.ObjectID, decode decoder[T]) iter.Seq[T] {
	sorted := sortedIDs(ids)
	return func(yield func(T) bool) {
		if b == nil {
			return
		}
		cursor := b.Cursor()
		var scratch [8]byte
		for _, id := range sorted {
			want := idKey(scratch[:0], id)
			key, value := cursor.Seek(want)
			if !bytes.Equal(key, want) {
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

func sortedIDs(ids []datatypes.ObjectID) []datatypes.ObjectID {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

type nodeRecord struct {
	id    datatypes.ObjectID
	value []byte
}

// nodesFromQuadtile reads coordinates before fields that allocate. A
// posting names every node that can match the box, but border tiles can also
// name nodes outside it. The exact predicate stays in package geo. Rejected
// nodes do not allocate their user or tag strings.
func nodesFromQuadtile(t *Tx, records []nodeRecord, box geometry.Bbox) iter.Seq[datatypes.NodeSkeleton] {
	return func(yield func(datatypes.NodeSkeleton) bool) {
		for _, record := range records {
			lat, lon, err := decodeNodeCoordinates(record.id, record.value)
			if err != nil {
				t.fail(err)
				continue
			}
			if !geo.BboxMatches(lat, lon, box.South, box.North, box.West, box.East) {
				continue
			}
			n, err := decodeNode(record.id, record.value)
			if err != nil {
				t.fail(err)
				continue
			}
			if !yield(n) {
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

// nodeRecordsInBbox returns encoded nodes from C++-compatible quadtile
// postings. It returns ok=false when the index is absent, the box is not
// suitable, or the deterministic work budget is exhausted. A full scan is
// always a safe fallback because the selection is only a candidate hint.
// Complete border tiles can add candidates; the exact predicate removes
// them. The returned records are in ascending ID order with no duplicates.
func (t *Tx) nodeRecordsInBbox(box geometry.Bbox) ([]nodeRecord, bool) {
	if t.quadNodes == nil || !validBbox(box) {
		return nil, false
	}
	return collectPostingRecords(t.quadNodes, quadtile.CalcRanges(box.South, box.North, box.West, box.East), t.nodeCount)
}

// A fixed budget makes fallback independent of machine speed. It prices each
// range seek and record read. The budget is one quarter of the fixed full-scan
// cost. The raw posting count is deliberately charged before deduplication
// because it bounds both cursor work and memory.
const (
	postingSeekCost       uint64 = 1
	postingRecordReadCost uint64 = 8192
	fullScanCost          uint64 = 8192
)

func collectPostingRecords(bucket *bbolt.Bucket, ranges []quadtile.NodeRange, count int) ([]nodeRecord, bool) {
	if bucket == nil {
		return nil, false
	}
	if count == 0 {
		return []nodeRecord{}, true
	}
	budget := uint64(count) * fullScanCost / 4
	if budget == 0 {
		return nil, false
	}
	var work uint64
	records := make([]nodeRecord, 0)
	cursor := bucket.Cursor()
	var key, value []byte
	var scratch [4]byte
	exhausted := false
	for _, r := range ranges {
		if exhausted {
			break
		}
		start := binary.BigEndian.AppendUint32(scratch[:0], uint32(r.Start))
		if key == nil || len(key) != quadtileKeySize || uint64(quadtileOfKey(key)) < uint64(r.Start) {
			work += postingSeekCost
			if work > budget {
				return nil, false
			}
			key, value = cursor.Seek(start)
		}
		if key != nil && len(key) != quadtileKeySize {
			return nil, false
		}
		for key != nil && uint64(quadtileOfKey(key)) < r.End {
			work += postingRecordReadCost
			if work > budget {
				return nil, false
			}
			id, err := idOf(key[4:])
			if err != nil {
				return nil, false
			}
			records = append(records, nodeRecord{id: id, value: value})
			key, value = cursor.Next()
			if key != nil && len(key) != quadtileKeySize {
				return nil, false
			}
		}
		if key == nil {
			exhausted = true
		}
	}
	slices.SortFunc(records, func(a, b nodeRecord) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	return slices.CompactFunc(records, func(a, b nodeRecord) bool { return a.id == b.id }), true
}

func validBbox(box geometry.Bbox) bool {
	return !math.IsNaN(box.South) && !math.IsNaN(box.West) && !math.IsNaN(box.North) && !math.IsNaN(box.East) &&
		!math.IsInf(box.South, 0) && !math.IsInf(box.West, 0) && !math.IsInf(box.North, 0) && !math.IsInf(box.East, 0) &&
		box.South > -90 && box.North < 90 && box.South <= box.North && box.West >= -180 && box.East <= 180 && box.West <= box.East
}

func validCoordinate(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) && !math.IsInf(lat, 0) && !math.IsInf(lon, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}
