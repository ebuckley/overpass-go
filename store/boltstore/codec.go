package boltstore

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/ebuckley/overpass-go/datatypes"
)

// This file is the codec: the hand-written encoding of the three skeletons,
// and the one rule that makes it safe.
//
// # The must-copy rule
//
// A []byte that bbolt gives back is a window into the memory-mapped file.
// It is valid only while its read transaction is open, and it is read-only.
// Every skeleton this package produces outlives the call that produced it —
// a statement puts it in a Set and the Set travels through the whole query —
// so a skeleton that pointed into that window would be silently wrong later
// rather than loudly wrong now. PLAN.md names this as the failure of the
// bbolt choice that is silent rather than loud.
//
// The rule is kept structurally, not by remembering it: **the decoder below
// never returns a sub-slice of its input.** It returns numbers, which are
// copies by definition, and strings built with a []byte-to-string conversion,
// which the Go compiler must copy because a string is immutable. There is no
// unsafe.String and no unsafe.Pointer anywhere in this package, which is what
// makes the rule checkable by reading the imports.
//
// The one place where the rule needs care is the tag map and the node
// reference list: both are freshly allocated per decode, so a caller that
// keeps one keeps its own.
//
// # The format
//
// A value is a byte string in the field order below. Numbers are varints
// (binary.Uvarint), which is what makes an id list and a version cheap;
// coordinates are the eight bytes of the IEEE double, because a lossy
// coordinate would move an answer and every alternative encoding is lossy
// somewhere. A string is a length and then its bytes.
//
//	node:     version, lat, lon, timestamp, user, tags
//	way:      version, timestamp, user, node-ref count, refs..., tags
//	relation: version, timestamp, user, member count, members..., tags
//	member:   type, ref, role
//	tags:     count, then count pairs of key and value
//
// The order inside each value follows datatypes' own field order, so that a
// field added to a skeleton has an obvious place here and a version bump is
// the visible consequence of adding one.
//
// The encoder writes tags in ascending key order, so that one store gives
// one file: a Go map has no order, and a file that reordered its own tags
// could not be compared against itself.

// encodeNode appends the value form of n to dst.
func encodeNode(dst []byte, n datatypes.NodeSkeleton) []byte {
	dst = binary.AppendUvarint(dst, uint64(n.Version))
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(n.Lat))
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(n.Lon))
	dst = binary.AppendVarint(dst, n.Timestamp)
	dst = appendString(dst, n.User)
	return appendTags(dst, n.Tags)
}

// decodeNode reads a value encodeNode wrote. The id comes from the key, not
// the value: it is already there, and writing it twice would let the two
// disagree.
func decodeNode(id datatypes.ObjectID, value []byte) (datatypes.NodeSkeleton, error) {
	r := reader{buf: value}
	n := datatypes.NodeSkeleton{ID: id}
	n.Version = uint32(r.uvarint())
	n.Lat = math.Float64frombits(r.uint64())
	n.Lon = math.Float64frombits(r.uint64())
	n.Timestamp = r.varint()
	n.User = r.string()
	n.Tags = r.tags()
	if r.err != nil {
		return datatypes.NodeSkeleton{}, fmt.Errorf("decoding node %d: %w", id, r.err)
	}
	return n, nil
}

// decodeNodeCoordinates reads only the fixed prefix needed for a spatial
// predicate. It does not reach the user or tags, so rejected candidates do
// not allocate strings or a tag map.
func decodeNodeCoordinates(id datatypes.ObjectID, value []byte) (float64, float64, error) {
	r := reader{buf: value}
	r.uvarint() // version
	lat := math.Float64frombits(r.uint64())
	lon := math.Float64frombits(r.uint64())
	if r.err != nil {
		return 0, 0, fmt.Errorf("decoding node %d: %w", id, r.err)
	}
	return lat, lon, nil
}

// encodeWay appends the value form of w to dst.
func encodeWay(dst []byte, w datatypes.WaySkeleton) []byte {
	dst = binary.AppendUvarint(dst, uint64(w.Version))
	dst = binary.AppendVarint(dst, w.Timestamp)
	dst = appendString(dst, w.User)
	dst = binary.AppendUvarint(dst, uint64(len(w.NodeRefs)))
	for _, ref := range w.NodeRefs {
		dst = binary.AppendUvarint(dst, uint64(ref))
	}
	return appendTags(dst, w.Tags)
}

func decodeWay(id datatypes.ObjectID, value []byte) (datatypes.WaySkeleton, error) {
	r := reader{buf: value}
	w := datatypes.WaySkeleton{ID: id}
	w.Version = uint32(r.uvarint())
	w.Timestamp = r.varint()
	w.User = r.string()
	if count := r.count(); count > 0 {
		w.NodeRefs = make([]datatypes.ObjectID, 0, count)
		for i := 0; i < count && r.err == nil; i++ {
			w.NodeRefs = append(w.NodeRefs, datatypes.ObjectID(r.uvarint()))
		}
	}
	w.Tags = r.tags()
	if r.err != nil {
		return datatypes.WaySkeleton{}, fmt.Errorf("decoding way %d: %w", id, r.err)
	}
	return w, nil
}

// encodeRelation appends the value form of rel to dst.
func encodeRelation(dst []byte, rel datatypes.RelationSkeleton) []byte {
	dst = binary.AppendUvarint(dst, uint64(rel.Version))
	dst = binary.AppendVarint(dst, rel.Timestamp)
	dst = appendString(dst, rel.User)
	dst = binary.AppendUvarint(dst, uint64(len(rel.Members)))
	for _, m := range rel.Members {
		dst = appendString(dst, m.Type)
		dst = binary.AppendUvarint(dst, uint64(m.Ref))
		dst = appendString(dst, m.Role)
	}
	return appendTags(dst, rel.Tags)
}

func decodeRelation(id datatypes.ObjectID, value []byte) (datatypes.RelationSkeleton, error) {
	r := reader{buf: value}
	rel := datatypes.RelationSkeleton{ID: id}
	rel.Version = uint32(r.uvarint())
	rel.Timestamp = r.varint()
	rel.User = r.string()
	if count := r.count(); count > 0 {
		rel.Members = make([]datatypes.RelationMember, 0, count)
		for i := 0; i < count && r.err == nil; i++ {
			m := datatypes.RelationMember{Type: r.string()}
			m.Ref = datatypes.ObjectID(r.uvarint())
			m.Role = r.string()
			rel.Members = append(rel.Members, m)
		}
	}
	rel.Tags = r.tags()
	if r.err != nil {
		return datatypes.RelationSkeleton{}, fmt.Errorf("decoding relation %d: %w", id, r.err)
	}
	return rel, nil
}

// appendString writes a length and then the bytes.
func appendString(dst []byte, s string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

// appendTags writes the pairs in ascending key order. See the file comment
// for why the order is part of the format.
func appendTags(dst []byte, tags map[string]string) []byte {
	list := datatypes.NewTagList(tags)
	dst = binary.AppendUvarint(dst, uint64(len(list)))
	for _, t := range list {
		dst = appendString(dst, t.K)
		dst = appendString(dst, t.V)
	}
	return dst
}

// idKey is the key form of an element id: eight bytes, big-endian, so that
// bbolt's byte order over keys is numeric order over ids. That equality is
// the whole reason a scan of a bucket satisfies the ascending-id contract of
// package store without sorting anything.
func idKey(dst []byte, id datatypes.ObjectID) []byte {
	return binary.BigEndian.AppendUint64(dst, uint64(id))
}

// idOf is idKey backwards. A key of the wrong length is a corrupt database,
// not a missing element, so it is an error and not a miss.
func idOf(key []byte) (datatypes.ObjectID, error) {
	if len(key) != 8 {
		return 0, fmt.Errorf("key is %d bytes, want 8", len(key))
	}
	return datatypes.ObjectID(binary.BigEndian.Uint64(key)), nil
}

// pairKey is the key form of the way_by_node bucket: the node id and then
// the way id, both big-endian, so that every way of one node is one
// contiguous run under the node's own eight bytes.
func pairKey(dst []byte, first, second datatypes.ObjectID) []byte {
	return idKey(idKey(dst, first), second)
}

// memberKey is the key form of the rel_by_member bucket: the member type,
// the member's own id, and the relation id. The type comes first so that
// each of the three types is its own contiguous region, which is what makes
// "the relations that have this *way* as a member" one seek and not three.
//
// A member type this rewrite does not know gives ok=false, and the caller
// leaves that member out of the index.
func memberKey(dst []byte, memberType string, ref, relation datatypes.ObjectID) ([]byte, bool) {
	code, ok := memberTypeCode(memberType)
	if !ok {
		return nil, false
	}
	return idKey(idKey(append(dst, code), ref), relation), true
}

// memberTypeCode is the one byte a member type is written as. The numbers
// are this package's own and appear nowhere else; the strings are the ones
// datatypes.RelationMember.Type holds.
func memberTypeCode(memberType string) (byte, bool) {
	switch memberType {
	case "node":
		return 1, true
	case "way":
		return 2, true
	case "relation":
		return 3, true
	}
	return 0, false
}

// quadtileKey is the key form of a nodes_by_quadtile posting: the raw C++
// Uint32_Index and node id, both big-endian. It ports the node order used by
// src/overpass_api/core/basic_types.h:120-162.
func quadtileKey(dst []byte, index uint32, id datatypes.ObjectID) []byte {
	dst = binary.BigEndian.AppendUint32(dst, index)
	return idKey(dst, id)
}

// quadtileOfKey reads the raw Uint32_Index from a posting key.
func quadtileOfKey(key []byte) uint32 { return binary.BigEndian.Uint32(key) }

// reader walks a value. It records the first fault and then reads nothing
// more, so that a corrupt value gives one error rather than a panic — a
// bounds check per field, once, instead of at every call site.
type reader struct {
	buf []byte
	err error
}

func (r *reader) fail(what string) {
	if r.err == nil {
		r.err = fmt.Errorf("the value ends inside its %s", what)
	}
	r.buf = nil
}

func (r *reader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.buf)
	if n <= 0 {
		r.fail("varint")
		return 0
	}
	r.buf = r.buf[n:]
	return v
}

func (r *reader) varint() int64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Varint(r.buf)
	if n <= 0 {
		r.fail("varint")
		return 0
	}
	r.buf = r.buf[n:]
	return v
}

func (r *reader) uint64() uint64 {
	if r.err != nil {
		return 0
	}
	if len(r.buf) < 8 {
		r.fail("fixed-width number")
		return 0
	}
	v := binary.LittleEndian.Uint64(r.buf)
	r.buf = r.buf[8:]
	return v
}

// string is the must-copy rule in one line: the conversion allocates, so the
// result does not point into the memory-mapped page the value came from.
func (r *reader) string() string {
	if r.err != nil {
		return ""
	}
	length := r.uvarint()
	if r.err != nil {
		return ""
	}
	if uint64(len(r.buf)) < length {
		r.fail("string")
		return ""
	}
	s := string(r.buf[:length])
	r.buf = r.buf[length:]
	return s
}

// count reads a length that is about to size an allocation. A corrupt value
// can hold any 64-bit number, so it is refused when it cannot fit in what is
// left: a length prefix alone is at least one byte per element.
func (r *reader) count() int {
	n := r.uvarint()
	if r.err != nil {
		return 0
	}
	if n > uint64(len(r.buf)) {
		r.fail("element count")
		return 0
	}
	return int(n)
}

func (r *reader) tags() map[string]string {
	count := r.count()
	if count == 0 || r.err != nil {
		return nil
	}
	tags := make(map[string]string, count)
	for i := 0; i < count && r.err == nil; i++ {
		k := r.string()
		v := r.string()
		if r.err == nil {
			tags[k] = v
		}
	}
	if r.err != nil {
		return nil
	}
	return tags
}
