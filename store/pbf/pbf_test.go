package pbf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

// This file is the acceptance test of the reader, and it is arranged
// against the one encoding which is most likely to be decoded wrongly: the
// dense node block. A small .pbf is encoded here by hand — the only way to
// make a dense block on purpose — and the same data is written as OSM XML.
// The two are read into two in-memory stores, and the two stores must be
// equal element by element and tag by tag. An error of one in the delta walk
// or the tag walk of the dense block moves every node after it with no error
// raised, so only an equality across the whole store catches it.
//
// The fixture contains everything the ticket names: a dense block of several
// nodes, a node with tags and a node without, a way which names one node
// twice, and a relation with a member of each of the three types.

// The string table of the fixture. Index 0 is the empty string, which is
// the role of the way member of the relation.
var fixtureStrings = []string{"", "amenity", "cafe", "highway", "track", "someone", "one", "two", "type", "route"}

// The replication timestamp of the header, and the Unix seconds of the
// elements' timestamps. 1500000000 is 2017-07-14T02:40:00Z.
const (
	replicationTS = 1787862066 // 2026-08-27T20:21:06Z
	elementTS     = 1500000000
	pbfElementTS  = elementTS * 2 // date_granularity is 500 ms
)

// The coordinate values of the nodes, in units of the block's granularity
// (200 nanodegrees, so one unit is 2e-7 degrees).
const (
	lat1 = 257500000 // 51.5
	lon1 = 36250000  // 7.25
	lat2 = -52500000 // -10.5
	lon2 = -76250000 // -15.25
	lat4 = 7500000   // 1.5
	lon4 = -12500000 // -2.5
)

// The same data as OSM XML. The dense block is nodes 1..3, the way names
// node 1 twice, and the relation has one member of each type.
const fixtureXML = `<osm>
  <node id="1" lat="51.5" lon="7.25" version="3" timestamp="2017-07-14T02:40:00Z" user="someone">
    <tag k="amenity" v="cafe"/>
    <tag k="highway" v="track"/>
  </node>
  <node id="2" lat="-10.5" lon="-15.25"/>
  <node id="3" lat="0" lon="0"/>
  <node id="4" lat="1.5" lon="-2.5">
    <tag k="amenity" v="cafe"/>
  </node>
  <way id="10" version="1" timestamp="2017-07-14T02:40:00Z" user="someone">
    <nd ref="1"/>
    <nd ref="1"/>
    <tag k="highway" v="track"/>
  </way>
  <relation id="5">
    <member type="node" ref="1" role="one"/>
    <member type="way" ref="10" role=""/>
    <member type="relation" ref="5" role="two"/>
    <tag k="type" v="route"/>
  </relation>
</osm>`

// fixturePBF is the same data, encoded by hand as OSM PBF. The data blob is
// zlib-compressed, as a real file is; the header blob is raw.
func fixturePBF() []byte {
	var out []byte
	out = writeBlob(out, "OSMHeader", buildRawBlob(buildHeaderBlock()))
	out = writeBlob(out, "OSMData", buildZlibBlob(buildDataBlock()))
	return out
}

// buildHeaderBlock is the HeaderBlock message used by the fixture.
func buildHeaderBlock() []byte {
	var h []byte
	var bbox []byte
	bbox = putVarintField(bbox, 1, zigzag(-174_780_000_000))
	bbox = putVarintField(bbox, 2, zigzag(174_790_000_000))
	bbox = putVarintField(bbox, 3, zigzag(-41_290_000_000))
	bbox = putVarintField(bbox, 4, zigzag(-41_310_000_000))
	h = putBytesField(h, 1, bbox)
	h = putVarintField(h, 32, replicationTS)
	return h
}

// buildDataBlock is the PrimitiveBlock message: a string table and one
// primitive group holding the dense block, the way and the relation.
func buildDataBlock() []byte {
	var blk []byte
	blk = putBytesField(blk, 1, buildStringTable(fixtureStrings))

	// One group per primitive type, as the format requires.
	for _, group := range []struct {
		field int
		data  []byte
	}{
		{1, buildNode()},
		{2, buildDense()},
		{3, buildWay()},
		{4, buildRelation()},
	} {
		var g []byte
		g = putBytesField(g, group.field, group.data)
		blk = putBytesField(blk, 2, g)
	}

	// Put non-default settings after the groups. Protobuf permits any field
	// order, so the reader must collect the settings before it decodes the
	// group slices.
	blk = putVarintField(blk, 17, 200)
	blk = putVarintField(blk, 18, 500)
	return blk
}

// buildStringTable is the StringTable message: a repeated bytes field.
func buildStringTable(strs []string) []byte {
	var st []byte
	for _, s := range strs {
		st = putBytesField(st, 1, []byte(s))
	}
	return st
}

// buildDense is the DenseNodes message for nodes 1, 2 and 3. Node 1 has two
// tags and a DenseInfo; nodes 2 and 3 have none. The coords are delta-coded
// and the tags are one flat keys_vals array with a zero after each node.
func buildDense() []byte {
	var d []byte

	// ids 1, 2, 3, delta-coded: 1, 1, 1.
	d = putBytesField(d, 1, packedSint64(1, 1, 1))
	// lats 51.5, -10.5, 0, delta-coded.
	d = putBytesField(d, 8, packedSint64(lat1, lat2-lat1, -lat2))
	// lons 7.25, -15.25, 0, delta-coded.
	d = putBytesField(d, 9, packedSint64(lon1, lon2-lon1, -lon2))
	// keys_vals: node1 [amenity,cafe,highway,track] then 0, node2 0, node3 0.
	d = putBytesField(d, 10, packedInt32(1, 2, 3, 4, 0, 0, 0))

	// DenseInfo for all nodes. Nodes 2 and 3 have zero values; timestamps
	// and user_sid are delta-coded back to zero after node 1.
	var di []byte
	di = putBytesField(di, 1, packedInt32(3, 0, 0))
	di = putBytesField(di, 2, packedSint64(pbfElementTS, -pbfElementTS, 0))
	di = putBytesField(di, 5, packedSint64(5, -5, 0))
	d = putBytesField(d, 5, di)

	return d
}

// buildNode is non-dense node 4, with one tag.
func buildNode() []byte {
	var n []byte
	n = putVarintField(n, 1, zigzag(4))
	n = putBytesField(n, 2, packedUint32(1)) // keys: amenity
	n = putBytesField(n, 3, packedUint32(2)) // vals: cafe
	n = putVarintField(n, 8, zigzag(lat4))
	n = putVarintField(n, 9, zigzag(lon4))
	return n
}

// buildWay is the Way message for way 10, which names node 1 twice.
func buildWay() []byte {
	var w []byte
	w = putVarintField(w, 1, 10)
	w = putBytesField(w, 2, packedUint32(3)) // keys: highway
	w = putBytesField(w, 3, packedUint32(4)) // vals: track
	w = putBytesField(w, 4, buildInfo(1, pbfElementTS, 5))
	// refs 1, 1, delta-coded: 1, 0.
	w = putBytesField(w, 8, packedSint64(1, 0))
	return w
}

// buildRelation is the Relation message for relation 5, with one member of
// each type. The role of the way member is the empty string, index 0.
func buildRelation() []byte {
	var r []byte
	r = putVarintField(r, 1, 5)
	r = putBytesField(r, 2, packedUint32(8))      // keys: type
	r = putBytesField(r, 3, packedUint32(9))      // vals: route
	r = putBytesField(r, 8, packedInt32(6, 0, 7)) // roles: one, "", two
	// memids 1, 10, 5, delta-coded: 1, 9, -5.
	r = putBytesField(r, 9, packedSint64(1, 9, -5))
	r = putBytesField(r, 10, packedInt32(0, 1, 2)) // node, way, relation
	return r
}

// buildInfo is the Info message of a non-dense element.
func buildInfo(version int32, ts int64, userSid int32) []byte {
	var inf []byte
	inf = putVarintField(inf, 1, uint64(version))
	inf = putVarintField(inf, 2, uint64(ts))
	inf = putVarintField(inf, 5, uint64(userSid))
	return inf
}

// buildRawBlob wraps raw data in an uncompressed Blob.
func buildRawBlob(raw []byte) []byte {
	var blob []byte
	blob = putBytesField(blob, 1, raw)
	blob = putVarintField(blob, 2, uint64(len(raw)))
	return blob
}

// buildZlibBlob wraps raw data in a Blob whose payload is zlib-compressed.
func buildZlibBlob(raw []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(raw)
	zw.Close()

	var blob []byte
	blob = putVarintField(blob, 2, uint64(len(raw))) // raw_size
	blob = putBytesField(blob, 3, buf.Bytes())       // zlib_data
	return blob
}

// writeBlob appends one (BlobHeader, Blob) pair to out.
func writeBlob(out []byte, blobType string, blob []byte) []byte {
	var hdr []byte
	hdr = putBytesField(hdr, 1, []byte(blobType))
	hdr = putVarintField(hdr, 3, uint64(len(blob)))
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(hdr)))
	out = append(out, size[:]...)
	out = append(out, hdr...)
	out = append(out, blob...)
	return out
}

// packedSint64 encodes values as a packed repeated sint64 (zigzag varints).
func packedSint64(vs ...int64) []byte {
	var out []byte
	for _, v := range vs {
		out = putVarint(out, zigzag(v))
	}
	return out
}

// packedInt32 encodes values as a packed repeated int32 (plain varints).
func packedInt32(vs ...int32) []byte {
	var out []byte
	for _, v := range vs {
		out = putVarint(out, uint64(v))
	}
	return out
}

// packedUint32 encodes values as a packed repeated uint32 (plain varints).
func packedUint32(vs ...uint32) []byte {
	var out []byte
	for _, v := range vs {
		out = putVarint(out, uint64(v))
	}
	return out
}

// putVarint appends a base-128 varint.
func putVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// putTag appends a field key: the field number and wire type.
func putTag(b []byte, num, wire int) []byte {
	return putVarint(b, uint64(num)<<3|uint64(wire))
}

// putVarintField appends a varint field.
func putVarintField(b []byte, num int, v uint64) []byte {
	b = putTag(b, num, 0)
	return putVarint(b, v)
}

// putBytesField appends a length-delimited field.
func putBytesField(b []byte, num int, data []byte) []byte {
	b = putTag(b, num, 2)
	b = putVarint(b, uint64(len(data)))
	return append(b, data...)
}

// zigzag encodes a signed value as an unsigned zigzag varint.
func zigzag(v int64) uint64 {
	return uint64(v<<1) ^ uint64(v>>63)
}

func TestIsDetectsPBFWithoutConsumingInput(t *testing.T) {
	data := fixturePBF()
	buffered := bufio.NewReaderSize(bytes.NewReader(data), maxHeaderSize+4)
	if !Is(buffered) {
		t.Fatal("Is did not detect the PBF header")
	}
	got, err := buffered.Peek(len(data))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("Is consumed or changed the input")
	}
	if Is(bufio.NewReader(strings.NewReader(`<osm/>`))) {
		t.Fatal("Is detected XML as PBF")
	}
}

// TestReadMatchesXML is the acceptance test: the hand-encoded PBF and the
// same data as OSM XML give two equal in-memory stores.
func TestReadMatchesXML(t *testing.T) {
	pbfTx, err := readFixture(t, fixturePBF())
	if err != nil {
		t.Fatalf("reading PBF: %v", err)
	}
	xmlTx, err := store.LoadOSMXML(strings.NewReader(fixtureXML))
	if err != nil {
		t.Fatalf("reading XML: %v", err)
	}
	assertEqualStores(t, xmlTx, pbfTx)
}

// readFixture reads a PBF file into a MemTransaction.
func readFixture(t *testing.T, data []byte) (*store.MemTransaction, error) {
	t.Helper()
	tx := store.NewMemTransaction()
	_, err := Read(bytes.NewReader(data), tx)
	return tx, err
}

// assertEqualStores asserts that two stores hold the same elements, element
// by element and tag by tag. The order of a scan is part of the contract, so
// a difference in order is a difference in the store.
func assertEqualStores(t *testing.T, want, got *store.MemTransaction) {
	t.Helper()

	wn, ww, wr := want.Counts()
	gn, gw, gr := got.Counts()
	if wn != gn || ww != gw || wr != gr {
		t.Fatalf("counts differ: XML has %d/%d/%d, PBF has %d/%d/%d",
			wn, ww, wr, gn, gw, gr)
	}

	i := 0
	for n := range want.Nodes(store.All()) {
		g, ok := got.NodeByID(n.ID)
		if !ok {
			t.Fatalf("node %d missing from the PBF store", n.ID)
		}
		if g.ID != n.ID || g.Lat != n.Lat || g.Lon != n.Lon ||
			g.Version != n.Version || g.Timestamp != n.Timestamp || g.User != n.User {
			t.Fatalf("node %d differs:\nXML %+v\nPBF  %+v", n.ID, n, g)
		}
		assertEqualTags(t, "node "+formatID(n.ID), n.Tags, g.Tags)
		i++
	}
	if i != wn {
		t.Fatalf("the XML store yielded %d nodes, want %d", i, wn)
	}

	i = 0
	for w := range want.Ways(store.All()) {
		g, ok := got.WayByID(w.ID)
		if !ok {
			t.Fatalf("way %d missing from the PBF store", w.ID)
		}
		if g.ID != w.ID || g.Version != w.Version || g.Timestamp != w.Timestamp || g.User != w.User {
			t.Fatalf("way %d differs:\nXML %+v\nPBF  %+v", w.ID, w, g)
		}
		if len(g.NodeRefs) != len(w.NodeRefs) {
			t.Fatalf("way %d has %d refs, want %d", w.ID, len(g.NodeRefs), len(w.NodeRefs))
		}
		for j := range w.NodeRefs {
			if g.NodeRefs[j] != w.NodeRefs[j] {
				t.Fatalf("way %d ref %d differs: XML %d, PBF %d", w.ID, j, w.NodeRefs[j], g.NodeRefs[j])
			}
		}
		assertEqualTags(t, "way "+formatID(w.ID), w.Tags, g.Tags)
		i++
	}
	if i != ww {
		t.Fatalf("the XML store yielded %d ways, want %d", i, ww)
	}

	i = 0
	for r := range want.Relations(store.All()) {
		g, ok := got.RelationByID(r.ID)
		if !ok {
			t.Fatalf("relation %d missing from the PBF store", r.ID)
		}
		if g.ID != r.ID || g.Version != r.Version || g.Timestamp != r.Timestamp || g.User != r.User {
			t.Fatalf("relation %d differs:\nXML %+v\nPBF  %+v", r.ID, r, g)
		}
		if len(g.Members) != len(r.Members) {
			t.Fatalf("relation %d has %d members, want %d", r.ID, len(g.Members), len(r.Members))
		}
		for j := range r.Members {
			if g.Members[j] != r.Members[j] {
				t.Fatalf("relation %d member %d differs: XML %+v, PBF %+v", r.ID, j, r.Members[j], g.Members[j])
			}
		}
		assertEqualTags(t, "relation "+formatID(r.ID), r.Tags, g.Tags)
		i++
	}
	if i != wr {
		t.Fatalf("the XML store yielded %d relations, want %d", i, wr)
	}
}

// assertEqualTags asserts two tag maps are equal, and reports the element
// they belong to.
func assertEqualTags(t *testing.T, what string, want, got map[string]string) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s has %d tags, want %d: XML %v, PBF %v", what, len(got), len(want), want, got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s tag %q differs: XML %q, PBF %q", what, k, v, got[k])
		}
	}
}

func formatID(id datatypes.ObjectID) string {
	return strconv.FormatUint(uint64(id), 10)
}

// TestReadReturnsOSMBase pins the header's replication timestamp becoming
// the <meta osm_base> stamp, as peekOSMBase does on the XML path.
func TestReadReturnsOSMBase(t *testing.T) {
	base, err := HeaderTimestamp(bytes.NewReader(fixturePBF()))
	if err != nil {
		t.Fatalf("reading PBF header: %v", err)
	}
	if base != "2026-08-27T20:21:06Z" {
		t.Fatalf("header osm_base = %q, want 2026-08-27T20:21:06Z", base)
	}
	header, err := ReadHeader(bytes.NewReader(fixturePBF()))
	if err != nil {
		t.Fatalf("reading PBF header info: %v", err)
	}
	wantBBox := HeaderBBox{South: -41_310_000_000, West: -174_780_000_000, North: -41_290_000_000, East: 174_790_000_000}
	if header.BBox == nil || *header.BBox != wantBBox {
		t.Fatalf("header bbox = %#v, want %#v", header.BBox, wantBBox)
	}

	tx := store.NewMemTransaction()
	base, err = Read(bytes.NewReader(fixturePBF()), tx)
	if err != nil {
		t.Fatalf("reading PBF: %v", err)
	}
	if base != "2026-08-27T20:21:06Z" {
		t.Fatalf("osm_base = %q, want 2026-08-27T20:21:06Z", base)
	}
}

// TestNoReplicationTimestamp is the empty-stamp case: a header without field
// 32 gives "", which is what the XML path gives for a file with no <meta
// osm_base>.
func TestNoReplicationTimestamp(t *testing.T) {
	// A header with only the sort-order field, no timestamp.
	var h []byte
	h = putVarintField(h, 5, 3) // Sort.Type_then_ID
	var out []byte
	out = writeBlob(out, "OSMHeader", buildRawBlob(h))
	out = writeBlob(out, "OSMData", buildZlibBlob(buildDataBlock()))

	tx := store.NewMemTransaction()
	base, err := Read(bytes.NewReader(out), tx)
	if err != nil {
		t.Fatalf("reading PBF: %v", err)
	}
	if base != "" {
		t.Fatalf("osm_base = %q, want empty", base)
	}
}

// TestTruncatedFile pins that a file cut short gives an error and not a
// partial store that looks complete.
func TestTruncatedFile(t *testing.T) {
	data := fixturePBF()
	for _, cut := range []int{1, 10, len(data) / 2, len(data) - 1} {
		tx := store.NewMemTransaction()
		_, err := Read(bytes.NewReader(data[:cut]), tx)
		if err == nil {
			t.Fatalf("a file truncated at %d bytes read without error", cut)
		}
	}
}

// TestCorruptZlib pins that a blob whose zlib stream does not decode gives
// an error and not a partial store.
func TestCorruptZlib(t *testing.T) {
	// The data blob, with bytes which are not a zlib stream.
	var blob []byte
	blob = putVarintField(blob, 2, 100)
	blob = putBytesField(blob, 3, []byte("not zlib"))
	var out []byte
	out = writeBlob(out, "OSMData", blob)

	tx := store.NewMemTransaction()
	_, err := Read(bytes.NewReader(out), tx)
	if err == nil {
		t.Fatal("a corrupt zlib blob read without error")
	}
}

// TestCorruptHeaderTooLarge pins that a header which claims to be bigger
// than the ceiling is an error and not an allocation.
func TestCorruptHeaderTooLarge(t *testing.T) {
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], maxHeaderSize+1)
	tx := store.NewMemTransaction()
	out := size[:]
	_, err := Read(bytes.NewReader(out), tx)
	if err == nil {
		t.Fatal("an oversized blob header read without error")
	}
}
