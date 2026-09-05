package store

import (
	"bufio"
	"compress/gzip"
	"encoding/gob"
	"fmt"
	"io"

	"github.com/ebuckley/overpass-go/datatypes"
)

// Save and Load are the snapshot format of the element store: the contents
// of a MemTransaction written to one file, and read back.
//
// It is not a backend. A snapshot is neither seekable nor random-access, so
// the only thing Load can do is rebuild the whole MemTransaction in memory.
// It exists for two reasons, both recorded in PLAN.md's storage-seam entry:
//
//   - Startup. Parsing OSM interchange XML dominates cmd/overpass's start,
//     and every run of the same extract pays it again. A snapshot is read
//     back with no XML tokenizer and no per-attribute string parsing.
//   - It pins the encoding of the data model. The bbolt codec that comes
//     later encodes the same five value types (the three skeletons, a
//     relation member, a tag). Writing them once here, in the order the
//     codec will use, makes the harder work a change of encoder and not a
//     change of shape.
//
// # The format
//
// gob, optionally gzip-compressed, in one stream:
//
//	header                     — magic, version, the three counts, the stamp
//	snapNode   x header.Nodes  — ascending by id
//	snapWay    x header.Ways   — ascending by id
//	snapRel    x header.Rels   — ascending by id
//
// Each element is its own gob value rather than one big slice, so that Save
// streams the store instead of materializing a second copy of it, and Load
// fills the maps as it reads. gob writes each type description one time, so
// the cost of the choice is bytes for one description, not per element.
//
// The wire types below are *not* the datatypes structs. They are a separate,
// explicit declaration of what a snapshot holds, so that adding a field to
// a skeleton is a decision about the file format rather than a silent change
// of it. A tag list is a flat key/value slice, not a map, because a map has
// no order and a snapshot that reorders its own tags cannot be compared byte
// for byte against itself.
//
// # What it does not carry
//
// The same four things LoadOSMXML drops — uid, changeset, visible and action
// — because the data model still has nowhere to put them. It also carries no
// index: every element goes back under datatypes.UnindexedBucket, as
// everything in this rewrite does.

// The magic string and the format version, written in the header and
// checked by Load.
const (
	snapshotMagic   = "overpass-go/store"
	snapshotVersion = 1
)

// gzipMagic is the first two bytes of a gzip member (RFC 1952 §2.3.1). Load
// sniffs for it so that a snapshot written by hand, uncompressed, still
// loads.
var gzipMagic = [2]byte{0x1f, 0x8b}

type snapHeader struct {
	Magic     string
	Version   int
	Nodes     int
	Ways      int
	Relations int

	// OSMBase is the <meta osm_base> stamp of the extract this snapshot was
	// made from. It travels with the data because a document produced from
	// a snapshot must be comparable, byte for byte, with the document
	// produced from the XML it came from, and that stamp is part of the
	// document.
	OSMBase string
}

type snapTag struct {
	K, V string
}

type snapNode struct {
	ID        uint64
	Version   uint32
	Lat, Lon  float64
	Tags      []snapTag
	User      string
	Timestamp int64
}

type snapWay struct {
	ID        uint64
	Version   uint32
	NodeRefs  []uint64
	Tags      []snapTag
	User      string
	Timestamp int64
}

type snapMember struct {
	Type string
	Ref  uint64
	Role string
}

type snapRelation struct {
	ID        uint64
	Version   uint32
	Members   []snapMember
	Tags      []snapTag
	User      string
	Timestamp int64
}

// Save writes m to w as a gzip-compressed gob snapshot. osmBase is the
// extract's own <meta osm_base> stamp, which Load gives back; it may be "".
func Save(w io.Writer, m *MemTransaction, osmBase string) error {
	zw := gzip.NewWriter(w)
	enc := gob.NewEncoder(zw)

	nodes, ways, relations := m.Counts()
	header := snapHeader{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Nodes:     nodes,
		Ways:      ways,
		Relations: relations,
		OSMBase:   osmBase,
	}
	if err := enc.Encode(header); err != nil {
		return fmt.Errorf("writing the snapshot header: %w", err)
	}

	for n := range m.Nodes(All()) {
		rec := snapNode{ID: uint64(n.ID), Version: n.Version, Lat: n.Lat, Lon: n.Lon,
			Tags: snapTags(n.Tags), User: n.User, Timestamp: n.Timestamp}
		if err := enc.Encode(rec); err != nil {
			return fmt.Errorf("writing node %d: %w", n.ID, err)
		}
	}
	for way := range m.Ways(All()) {
		rec := snapWay{ID: uint64(way.ID), Version: way.Version,
			Tags: snapTags(way.Tags), User: way.User, Timestamp: way.Timestamp}
		for _, ref := range way.NodeRefs {
			rec.NodeRefs = append(rec.NodeRefs, uint64(ref))
		}
		if err := enc.Encode(rec); err != nil {
			return fmt.Errorf("writing way %d: %w", way.ID, err)
		}
	}
	for rel := range m.Relations(All()) {
		rec := snapRelation{ID: uint64(rel.ID), Version: rel.Version,
			Tags: snapTags(rel.Tags), User: rel.User, Timestamp: rel.Timestamp}
		for _, mem := range rel.Members {
			rec.Members = append(rec.Members, snapMember{Type: mem.Type, Ref: uint64(mem.Ref), Role: mem.Role})
		}
		if err := enc.Encode(rec); err != nil {
			return fmt.Errorf("writing relation %d: %w", rel.ID, err)
		}
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("finishing the snapshot: %w", err)
	}
	return nil
}

// Load reads a snapshot Save wrote into a MemTransaction, and reports the
// <meta osm_base> stamp it carries. An uncompressed snapshot is accepted
// too.
//
// It is ReadSnapshot into a MemTransaction, and it is the convenient form
// when the extract fits in memory. A caller which cannot hold its extract
// calls ReadSnapshot with a Sink of its own.
func Load(r io.Reader) (*MemTransaction, string, error) {
	m := NewMemTransaction()
	base, err := ReadSnapshot(r, m)
	if err != nil {
		return nil, "", err
	}
	return m, base, nil
}

// ReadSnapshot reads a snapshot Save wrote into a Sink, one element at a
// time, and reports the <meta osm_base> stamp it carries.
//
// The counts in the header are checked against what the stream actually
// holds: a truncated file is the failure this format is most likely to meet,
// and without the check it would load as a smaller extract and give a wrong
// answer quietly.
func ReadSnapshot(r io.Reader, sink Sink) (string, error) {
	buffered := bufio.NewReader(r)
	var in io.Reader = buffered
	if head, err := buffered.Peek(2); err == nil && head[0] == gzipMagic[0] && head[1] == gzipMagic[1] {
		zr, err := gzip.NewReader(buffered)
		if err != nil {
			return "", fmt.Errorf("reading the snapshot: %w", err)
		}
		defer zr.Close()
		in = zr
	}
	dec := gob.NewDecoder(in)

	var header snapHeader
	if err := dec.Decode(&header); err != nil {
		return "", fmt.Errorf("reading the snapshot header: %w", err)
	}
	if header.Magic != snapshotMagic {
		return "", fmt.Errorf("not a store snapshot: magic %q", header.Magic)
	}
	if header.Version != snapshotVersion {
		return "", fmt.Errorf("snapshot version %d, want %d", header.Version, snapshotVersion)
	}

	for i := 0; i < header.Nodes; i++ {
		var rec snapNode
		if err := dec.Decode(&rec); err != nil {
			return "", fmt.Errorf("reading node %d of %d: %w", i+1, header.Nodes, err)
		}
		sink.PutNode(datatypes.NodeSkeleton{ID: datatypes.ObjectID(rec.ID), Version: rec.Version,
			Lat: rec.Lat, Lon: rec.Lon, Tags: tagsOf(rec.Tags), User: rec.User, Timestamp: rec.Timestamp})
	}
	for i := 0; i < header.Ways; i++ {
		var rec snapWay
		if err := dec.Decode(&rec); err != nil {
			return "", fmt.Errorf("reading way %d of %d: %w", i+1, header.Ways, err)
		}
		way := datatypes.WaySkeleton{ID: datatypes.ObjectID(rec.ID), Version: rec.Version,
			Tags: tagsOf(rec.Tags), User: rec.User, Timestamp: rec.Timestamp}
		for _, ref := range rec.NodeRefs {
			way.NodeRefs = append(way.NodeRefs, datatypes.ObjectID(ref))
		}
		sink.PutWay(way)
	}
	for i := 0; i < header.Relations; i++ {
		var rec snapRelation
		if err := dec.Decode(&rec); err != nil {
			return "", fmt.Errorf("reading relation %d of %d: %w", i+1, header.Relations, err)
		}
		rel := datatypes.RelationSkeleton{ID: datatypes.ObjectID(rec.ID), Version: rec.Version,
			Tags: tagsOf(rec.Tags), User: rec.User, Timestamp: rec.Timestamp}
		for _, mem := range rec.Members {
			rel.Members = append(rel.Members, datatypes.RelationMember{
				Type: mem.Type, Ref: datatypes.ObjectID(mem.Ref), Role: mem.Role})
		}
		sink.PutRelation(rel)
	}
	return header.OSMBase, nil
}

// snapTags converts a skeleton's tag map to the wire form, in ascending key
// order. The order is what makes one store give one snapshot: a map's own
// order is different on every run.
func snapTags(m map[string]string) []snapTag {
	list := datatypes.NewTagList(m)
	if len(list) == 0 {
		return nil
	}
	tags := make([]snapTag, 0, len(list))
	for _, t := range list {
		tags = append(tags, snapTag{K: t.K, V: t.V})
	}
	return tags
}

// tagsOf converts the wire form back. No tags gives a nil map, which is what
// LoadOSMXML gives an element with no tags, and the two must agree.
func tagsOf(tags []snapTag) map[string]string {
	if len(tags) == 0 {
		return nil
	}
	m := make(map[string]string, len(tags))
	for _, t := range tags {
		m[t.K] = t.V
	}
	return m
}
