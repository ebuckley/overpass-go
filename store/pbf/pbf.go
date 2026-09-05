// Package pbf reads the OSM PBF interchange format into a store.Sink, one
// element at a time. It is the PBF half of the pair that ReadOSMXML is the
// XML half of: the same data model, the same drops, and the same seam.
//
// It is written by hand and adds no dependency. compress/zlib is in the
// standard library, and the wire format needs only a varint reader,
// length-delimited fields and packed repeated integers. This follows the
// precedent of the hand-written codec of store/boltstore, which PLAN.md
// priced at about 300 lines for the same reason — the C++ engine writes its
// own codec too. The dependency rule of the storage seam holds: this
// package is the only place which knows the format, as store/boltstore is
// the only place which imports bbolt.
//
// # What it holds in memory
//
// One block. The file is a sequence of (BlobHeader, Blob) pairs, and a Blob
// decodes to either a header block or a primitive block. The reader reads a
// blob, decodes it, writes every element of it to the sink, and moves on; it
// never holds more than the one block it is decoding. The memory of an
// ingest is therefore the memory of one block plus whatever the sink keeps,
// and not the size of the file.
//
// # The header's replication timestamp
//
// Field 32 of the HeaderBlock is osmosis_replication_timestamp, the
// extract's own stamp. Read returns it as the <meta osm_base> stamp, which
// is the exact analogue of peekOSMBase on the XML path, and for the same
// stated reason: a document made here and a document made by a public
// instance are then comparable. ReadHeader also preserves HeaderBBox in
// nanodegrees for callers that verify frozen extract identity. Field 5,
// Sort.Type_then_ID, is the file's own claim that it ascends; the reader does
// not need it (the writer's ordering hint pays on it automatically), so it is
// read and ignored.
//
// # What it drops
//
// uid, changeset, visible and action, which is what LoadOSMXML drops, and
// for the reason its doc comment gives: this data model has nowhere to put
// them. Version, timestamp and user are kept, as the XML reader keeps them.
//
// # The dense-node encoding
//
// Ids, latitudes, longitudes and timestamps are all delta-coded against the
// previous node, and the tags of every node in a block are one flat array
// with a zero after each node's pairs. An error of one in that walk moves
// the tags of every node after it with no error raised — the same failure
// mode PLAN.md names for the bbolt codec: silent corruption and not a
// panic. The test is arranged against it: a small .pbf encoded by the test
// itself, and the same data as OSM XML, read into two in-memory stores
// which must be equal element by element and tag by tag.
package pbf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

// The two size ceilings. A blob header is a few dozen bytes and a blob is
// at most 32 MB by the format's own convention, so a header or a blob which
// claims to be bigger is a corrupt file and not a large one.
const (
	maxHeaderSize = 64 << 10
	maxBlobSize   = 32 << 20
)

// errTruncated is the fault of a message which ends in the middle of a
// field. It is distinct from io.EOF, which ends a message cleanly.
var errTruncated = errors.New("pbf: truncated message")

// Is reports whether r starts with a valid OSM PBF BlobHeader. It does not
// consume input. The first blob of an OSM PBF file must be OSMHeader.
func Is(r *bufio.Reader) bool {
	sizeBytes, err := r.Peek(4)
	if err != nil {
		return false
	}
	size := binary.BigEndian.Uint32(sizeBytes)
	if size == 0 || size > maxHeaderSize {
		return false
	}
	head, err := r.Peek(4 + int(size))
	if err != nil {
		return false
	}
	blobType, _, err := readBlobHeader(bufio.NewReader(bytes.NewReader(head)))
	return err == nil && blobType == "OSMHeader"
}

// HeaderBBox is an OSM PBF HeaderBlock bounding box in nanodegrees.
// Integer coordinates preserve the exact values in the PBF header.
type HeaderBBox struct {
	South, West, North, East int64
}

// HeaderInfo is the identity data in the first OSMHeader block. BBox is nil
// when the header has no bounding box.
type HeaderInfo struct {
	OSMBase string
	BBox    *HeaderBBox
}

// ReadHeader reads the first OSMHeader block. It does not read OSMData blocks.
func ReadHeader(r io.Reader) (HeaderInfo, error) {
	br := bufio.NewReader(r)
	blobType, dataSize, err := readBlobHeader(br)
	if err != nil {
		return HeaderInfo{}, err
	}
	if blobType != "OSMHeader" {
		return HeaderInfo{}, errors.New("pbf: first blob is not OSMHeader")
	}
	blob, err := readBlob(br, dataSize)
	if err != nil {
		return HeaderInfo{}, err
	}
	data, err := inflate(blob)
	if err != nil {
		return HeaderInfo{}, err
	}
	return parseHeaderInfo(data)
}

// HeaderTimestamp reads the first OSMHeader block and returns its
// osmosis_replication_timestamp as an RFC 3339 osm_base value. It does not
// read OSMData blocks.
func HeaderTimestamp(r io.Reader) (string, error) {
	header, err := ReadHeader(r)
	return header.OSMBase, err
}

// Read reads an OSM PBF file from r into sink, one element at a time, and
// returns the header's osmosis_replication_timestamp as the <meta osm_base>
// stamp ("" when the header carries none). The file is the sequence of
// (BlobHeader, Blob) pairs the format specifies; the first blob is the
// header and the rest are data.
//
// A truncated or corrupt file returns an error, and the elements already
// written to the sink are a partial store: the caller decides whether that
// is a problem, exactly as it does for ReadOSMXML. cmd/overpass writes to a
// temporary path and renames, so a failed ingest leaves no half-written
// database.
func Read(r io.Reader, sink store.Sink) (string, error) {
	br := bufio.NewReader(r)
	var osmBase string
	for {
		blobType, dataSize, err := readBlobHeader(br)
		if err == io.EOF {
			return osmBase, nil
		}
		if err != nil {
			return "", err
		}
		blob, err := readBlob(br, dataSize)
		if err != nil {
			return "", err
		}
		data, err := inflate(blob)
		if err != nil {
			return "", err
		}
		switch blobType {
		case "OSMHeader":
			base, err := parseHeader(data)
			if err != nil {
				return "", err
			}
			if base != "" {
				osmBase = base
			}
		case "OSMData":
			if err := parseBlock(data, sink); err != nil {
				return "", err
			}
		default:
			// A blob type this rewrite does not know is skipped. The
			// format allows it, and a file which carries one is still
			// readable.
		}
	}
}

// readBlobHeader reads one BlobHeader message and the size of the Blob that
// follows it. The message is framed by a four-byte big-endian length, then
// that many bytes. io.EOF before the first length byte means the file is
// done; io.EOF anywhere else is truncation.
func readBlobHeader(br *bufio.Reader) (blobType string, dataSize int, err error) {
	var size [4]byte
	n, err := io.ReadFull(br, size[:])
	if err == io.EOF && n == 0 {
		return "", 0, io.EOF
	}
	if err != nil {
		return "", 0, err
	}
	headerSize := binary.BigEndian.Uint32(size[:])
	if headerSize > maxHeaderSize {
		return "", 0, fmt.Errorf("pbf: blob header of %d bytes is too large", headerSize)
	}
	buf := make([]byte, headerSize)
	if _, err := io.ReadFull(br, buf); err != nil {
		return "", 0, err
	}

	m := &msg{data: buf}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			if blobType == "" || dataSize <= 0 {
				return "", 0, errors.New("pbf: blob header is missing a required field")
			}
			return blobType, dataSize, nil
		}
		if err != nil {
			return "", 0, err
		}
		switch {
		case num == 1 && wire == 2: // type
			b, err := m.bytesField()
			if err != nil {
				return "", 0, err
			}
			blobType = string(b)
		case num == 3 && wire == 0: // datasize
			v, err := m.varintField()
			if err != nil {
				return "", 0, err
			}
			dataSize = int(v)
		default:
			if err := m.skip(wire); err != nil {
				return "", 0, err
			}
		}
	}
}

// readBlob reads the Blob message which follows the header. It is exactly
// dataSize bytes, and the size is the header's own claim, so a size which
// is out of range is a corrupt file.
func readBlob(br *bufio.Reader, dataSize int) ([]byte, error) {
	if dataSize < 0 || dataSize > maxBlobSize {
		return nil, fmt.Errorf("pbf: blob of %d bytes is too large", dataSize)
	}
	buf := make([]byte, dataSize)
	if _, err := io.ReadFull(br, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// inflate returns the uncompressed payload of a Blob. A Blob carries either
// raw bytes (field 1) or a zlib stream (field 3); a blob with neither is
// corrupt. raw_size (field 2) is read so that a compressed blob can be
// decoded into a buffer of the right size.
func inflate(blob []byte) ([]byte, error) {
	var raw, compressed []byte
	var rawSize int
	m := &msg{data: blob}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1 && wire == 2: // raw
			b, err := m.bytesField()
			if err != nil {
				return nil, err
			}
			raw = b
		case num == 2 && wire == 0: // raw_size
			v, err := m.varintField()
			if err != nil {
				return nil, err
			}
			if v > maxBlobSize {
				return nil, fmt.Errorf("pbf: raw blob of %d bytes is too large", v)
			}
			rawSize = int(v)
		case num == 3 && wire == 2: // zlib_data
			b, err := m.bytesField()
			if err != nil {
				return nil, err
			}
			compressed = b
		default:
			if err := m.skip(wire); err != nil {
				return nil, err
			}
		}
	}
	if raw != nil {
		if compressed != nil {
			return nil, errors.New("pbf: blob has more than one data field")
		}
		if len(raw) > maxBlobSize {
			return nil, fmt.Errorf("pbf: raw blob of %d bytes is too large", len(raw))
		}
		if rawSize != 0 && rawSize != len(raw) {
			return nil, errors.New("pbf: raw data does not match raw_size")
		}
		return raw, nil
	}
	if compressed == nil {
		return nil, errors.New("pbf: blob has no data")
	}
	if rawSize == 0 {
		return nil, errors.New("pbf: compressed blob has no raw_size")
	}
	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("pbf: corrupt zlib stream: %w", err)
	}
	buf := bytes.NewBuffer(make([]byte, 0, rawSize))
	if _, err := io.Copy(buf, io.LimitReader(zr, int64(rawSize)+1)); err != nil {
		zr.Close()
		return nil, fmt.Errorf("pbf: corrupt zlib stream: %w", err)
	}
	if err := zr.Close(); err != nil {
		return nil, fmt.Errorf("pbf: corrupt zlib stream: %w", err)
	}
	if buf.Len() != rawSize {
		return nil, errors.New("pbf: zlib data does not match raw_size")
	}
	return buf.Bytes(), nil
}

// parseHeader reads the osmosis_replication_timestamp out of a HeaderBlock.
func parseHeader(data []byte) (string, error) {
	header, err := parseHeaderInfo(data)
	return header.OSMBase, err
}

// parseHeaderInfo reads the identity fields from a HeaderBlock and formats
// its timestamp the way peekOSMBase formats the XML stamp.
func parseHeaderInfo(data []byte) (HeaderInfo, error) {
	var header HeaderInfo
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			return header, nil
		}
		if err != nil {
			return HeaderInfo{}, err
		}
		switch {
		case num == 1 && wire == 2: // bbox
			data, err := m.bytesField()
			if err != nil {
				return HeaderInfo{}, err
			}
			bbox, err := parseHeaderBBox(data)
			if err != nil {
				return HeaderInfo{}, err
			}
			header.BBox = &bbox
		case num == 32 && wire == 0: // osmosis_replication_timestamp
			v, err := m.varintField()
			if err != nil {
				return HeaderInfo{}, err
			}
			header.OSMBase = time.Unix(int64(v), 0).UTC().Format(time.RFC3339)
		default:
			if err := m.skip(wire); err != nil {
				return HeaderInfo{}, err
			}
		}
	}
}

// parseHeaderBBox reads HeaderBBox's required sint64 fields. The file format
// stores them in nanodegrees, so no floating-point conversion occurs here.
func parseHeaderBBox(data []byte) (HeaderBBox, error) {
	var bbox HeaderBBox
	var have [4]bool
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			for _, ok := range have {
				if !ok {
					return HeaderBBox{}, errors.New("pbf: incomplete header bbox")
				}
			}
			return bbox, nil
		}
		if err != nil {
			return HeaderBBox{}, err
		}
		if wire != 0 || num < 1 || num > 4 {
			if err := m.skip(wire); err != nil {
				return HeaderBBox{}, err
			}
			continue
		}
		v, err := m.varintField()
		if err != nil {
			return HeaderBBox{}, err
		}
		coordinate := zigzag64(v)
		switch num {
		case 1:
			bbox.West, have[0] = coordinate, true
		case 2:
			bbox.East, have[1] = coordinate, true
		case 3:
			bbox.North, have[2] = coordinate, true
		case 4:
			bbox.South, have[3] = coordinate, true
		}
	}
}

// primitiveBlock is a decoded PrimitiveBlock, which is the unit a data blob
// decodes to. The defaults are the format's own: granularity 100 nanodegrees
// per unit and date_granularity 1000 milliseconds per unit.
type primitiveBlock struct {
	strings         []string
	granularity     int32
	latOffset       int64
	lonOffset       int64
	dateGranularity int32
}

func newPrimitiveBlock() *primitiveBlock {
	return &primitiveBlock{granularity: 100, dateGranularity: 1000}
}

// parseBlock decodes one PrimitiveBlock and writes every element of it to
// the sink. Protobuf fields can appear in any order, so it first reads the
// string table, block settings and group slices, then decodes the groups.
// Each group slice points into the one block; it does not copy group data.
func parseBlock(data []byte, sink store.Sink) error {
	blk := newPrimitiveBlock()
	var groups [][]byte
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch {
		case num == 1 && wire == 2: // stringtable
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			blk.strings, err = parseStringTable(b)
			if err != nil {
				return err
			}
		case num == 2 && wire == 2: // primitivegroup
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			groups = append(groups, b)
		case num == 17 && wire == 0: // granularity
			v, err := m.varintField()
			if err != nil {
				return err
			}
			blk.granularity = int32(v)
		case num == 18 && wire == 0: // date_granularity
			v, err := m.varintField()
			if err != nil {
				return err
			}
			blk.dateGranularity = int32(v)
		case num == 19 && wire == 0: // lat_offset
			v, err := m.varintField()
			if err != nil {
				return err
			}
			blk.latOffset = int64(v)
		case num == 20 && wire == 0: // lon_offset
			v, err := m.varintField()
			if err != nil {
				return err
			}
			blk.lonOffset = int64(v)
		default:
			if err := m.skip(wire); err != nil {
				return err
			}
		}
	}
	if len(blk.strings) == 0 {
		return errors.New("pbf: primitive block has no string table")
	}
	if blk.granularity <= 0 || blk.dateGranularity <= 0 {
		return errors.New("pbf: primitive block has invalid granularity")
	}
	for _, group := range groups {
		if err := parseGroup(group, blk, sink); err != nil {
			return err
		}
	}
	return nil
}

// parseStringTable decodes the StringTable message: a repeated bytes field.
func parseStringTable(data []byte) ([]string, error) {
	var strs []string
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			return strs, nil
		}
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1 && wire == 2: // s
			b, err := m.bytesField()
			if err != nil {
				return nil, err
			}
			strs = append(strs, string(b))
		default:
			if err := m.skip(wire); err != nil {
				return nil, err
			}
		}
	}
}

// parseGroup decodes one PrimitiveGroup. A group holds at most one kind of
// element — nodes, one dense block, ways, or relations — and each field is
// dispatched to its own decoder.
func parseGroup(data []byte, blk *primitiveBlock, sink store.Sink) error {
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case num == 1 && wire == 2: // nodes
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			if err := parseNode(b, blk, sink); err != nil {
				return err
			}
		case num == 2 && wire == 2: // dense
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			if err := parseDense(b, blk, sink); err != nil {
				return err
			}
		case num == 3 && wire == 2: // ways
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			if err := parseWay(b, blk, sink); err != nil {
				return err
			}
		case num == 4 && wire == 2: // relations
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			if err := parseRelation(b, blk, sink); err != nil {
				return err
			}
		default:
			if err := m.skip(wire); err != nil {
				return err
			}
		}
	}
}

// info is the decoded Info message of a non-dense element. userSid is -1
// when the element has no user, which is the difference between "the empty
// string" and "no string at all".
type info struct {
	version   int32
	timestamp int64
	userSid   int32
}

// parseInfo decodes an Info message. uid, changeset and visible are read
// and ignored; version, timestamp and user_sid are kept.
func parseInfo(data []byte) (info, error) {
	inf := info{userSid: -1}
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			return inf, nil
		}
		if err != nil {
			return inf, err
		}
		switch {
		case num == 1 && wire == 0: // version
			v, err := m.varintField()
			if err != nil {
				return inf, err
			}
			inf.version = int32(v)
		case num == 2 && wire == 0: // timestamp
			v, err := m.varintField()
			if err != nil {
				return inf, err
			}
			inf.timestamp = int64(v)
		case num == 5 && wire == 0: // user_sid
			v, err := m.varintField()
			if err != nil {
				return inf, err
			}
			inf.userSid = int32(v)
		default:
			if err := m.skip(wire); err != nil {
				return inf, err
			}
		}
	}
}

// parseNode decodes one non-dense Node. id, lat and lon are sint64 (zigzag
// encoded); keys and vals are parallel indices into the string table.
func parseNode(data []byte, blk *primitiveBlock, sink store.Sink) error {
	var id int64
	var keys, vals []uint32
	inf := info{userSid: -1}
	var lat, lon int64
	var hasLat, hasLon bool
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch {
		case num == 1 && wire == 0: // id
			v, err := m.varintField()
			if err != nil {
				return err
			}
			id = zigzag64(v)
		case num == 2 && wire == 2: // keys
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			keys, err = unpackUint32(b)
			if err != nil {
				return err
			}
		case num == 3 && wire == 2: // vals
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			vals, err = unpackUint32(b)
			if err != nil {
				return err
			}
		case num == 4 && wire == 2: // info
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			inf, err = parseInfo(b)
			if err != nil {
				return err
			}
		case num == 8 && wire == 0: // lat
			v, err := m.varintField()
			if err != nil {
				return err
			}
			lat = zigzag64(v)
			hasLat = true
		case num == 9 && wire == 0: // lon
			v, err := m.varintField()
			if err != nil {
				return err
			}
			lon = zigzag64(v)
			hasLon = true
		default:
			if err := m.skip(wire); err != nil {
				return err
			}
		}
	}

	if id < 0 {
		return errors.New("pbf: node has a negative id")
	}
	tags, err := tagsFrom(keys, vals, blk.strings)
	if err != nil {
		return err
	}
	n := datatypes.NodeSkeleton{
		ID:        datatypes.ObjectID(id),
		Tags:      tags,
		Version:   uint32(inf.version),
		Timestamp: tsSeconds(inf.timestamp, blk.dateGranularity),
	}
	if hasLat {
		n.Lat = coord(lat, blk.granularity, blk.latOffset)
	}
	if hasLon {
		n.Lon = coord(lon, blk.granularity, blk.lonOffset)
	}
	if inf.userSid >= 0 {
		if int(inf.userSid) >= len(blk.strings) {
			return errors.New("pbf: node user_sid is outside the string table")
		}
		n.User = blk.strings[inf.userSid]
	}
	sink.PutNode(n)
	return nil
}

// parseDense decodes one DenseNodes block. Ids, latitudes, longitudes and
// the dense timestamps are all delta-coded against the previous node, and
// the tags of every node are one flat keys_vals array with a zero after
// each node's pairs. This is the encoding the test arranges itself against:
// an error of one in the delta walk or the tag walk moves every node after
// it with no error raised.
func parseDense(data []byte, blk *primitiveBlock, sink store.Sink) error {
	var ids, lats, lons []int64
	var keysVals []int32
	var versions []int32
	var timestamps []int64
	var userSids []int32

	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch {
		case num == 1 && wire == 2: // id
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			ids, err = unpackSint64(b)
			if err != nil {
				return err
			}
		case num == 5 && wire == 2: // denseinfo
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			versions, timestamps, userSids, err = parseDenseInfo(b)
			if err != nil {
				return err
			}
		case num == 8 && wire == 2: // lat
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			lats, err = unpackSint64(b)
			if err != nil {
				return err
			}
		case num == 9 && wire == 2: // lon
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			lons, err = unpackSint64(b)
			if err != nil {
				return err
			}
		case num == 10 && wire == 2: // keys_vals
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			keysVals, err = unpackInt32(b)
			if err != nil {
				return err
			}
		default:
			if err := m.skip(wire); err != nil {
				return err
			}
		}
	}

	if len(ids) != len(lats) || len(ids) != len(lons) {
		return errors.New("pbf: dense node arrays have different lengths")
	}
	if len(versions) != 0 && len(versions) != len(ids) {
		return errors.New("pbf: dense version array has the wrong length")
	}
	if len(timestamps) != 0 && len(timestamps) != len(ids) {
		return errors.New("pbf: dense timestamp array has the wrong length")
	}
	if len(userSids) != 0 && len(userSids) != len(ids) {
		return errors.New("pbf: dense user_sid array has the wrong length")
	}

	// The three coordinate arrays are delta-coded.
	var prevID, prevLat, prevLon int64
	for i := range ids {
		prevID += ids[i]
		prevLat += lats[i]
		prevLon += lons[i]
		ids[i], lats[i], lons[i] = prevID, prevLat, prevLon
	}

	// The keys_vals array is one flat run of pairs with a zero after each
	// node's pairs. nodeTags[i] is the flat tags of node i.
	nodeTags, err := splitKeysVals(keysVals, len(ids))
	if err != nil {
		return err
	}

	for i := range ids {
		if ids[i] < 0 {
			return errors.New("pbf: dense node has a negative id")
		}
		n := datatypes.NodeSkeleton{
			ID:      datatypes.ObjectID(ids[i]),
			Lat:     coord(lats[i], blk.granularity, blk.latOffset),
			Lon:     coord(lons[i], blk.granularity, blk.lonOffset),
			Version: uint32(versionAt(versions, i)),
		}
		n.Tags, err = tagsFromFlat(nodeTags[i], blk.strings)
		if err != nil {
			return err
		}
		if i < len(timestamps) {
			n.Timestamp = tsSeconds(timestamps[i], blk.dateGranularity)
		}
		if i < len(userSids) && userSids[i] >= 0 {
			if int(userSids[i]) >= len(blk.strings) {
				return errors.New("pbf: dense user_sid is outside the string table")
			}
			n.User = blk.strings[userSids[i]]
		}
		sink.PutNode(n)
	}
	return nil
}

// parseDenseInfo decodes a DenseInfo message. timestamp and user_sid are
// delta-coded; version is not. Changeset, uid and visible are ignored.
func parseDenseInfo(data []byte) (versions []int32, timestamps []int64, userSids []int32, err error) {
	var ts, us []int64
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, nil, err
		}
		switch {
		case num == 1 && wire == 2: // version
			b, err := m.bytesField()
			if err != nil {
				return nil, nil, nil, err
			}
			versions, err = unpackInt32(b)
			if err != nil {
				return nil, nil, nil, err
			}
		case num == 2 && wire == 2: // timestamp
			b, err := m.bytesField()
			if err != nil {
				return nil, nil, nil, err
			}
			ts, err = unpackSint64(b)
			if err != nil {
				return nil, nil, nil, err
			}
		case num == 5 && wire == 2: // user_sid
			b, err := m.bytesField()
			if err != nil {
				return nil, nil, nil, err
			}
			us, err = unpackSint64(b)
			if err != nil {
				return nil, nil, nil, err
			}
		default:
			if err := m.skip(wire); err != nil {
				return nil, nil, nil, err
			}
		}
	}

	var prevTS int64
	for i := range ts {
		prevTS += ts[i]
		ts[i] = prevTS
	}
	userSids = make([]int32, len(us))
	var prevUS int64
	for i := range us {
		prevUS += us[i]
		userSids[i] = int32(prevUS)
	}
	return versions, ts, userSids, nil
}

// parseWay decodes one Way. id is int64; refs are sint64 and delta-coded.
func parseWay(data []byte, blk *primitiveBlock, sink store.Sink) error {
	var id int64
	var keys, vals []uint32
	inf := info{userSid: -1}
	var refs []int64
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch {
		case num == 1 && wire == 0: // id
			v, err := m.varintField()
			if err != nil {
				return err
			}
			id = int64(v)
		case num == 2 && wire == 2: // keys
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			keys, err = unpackUint32(b)
			if err != nil {
				return err
			}
		case num == 3 && wire == 2: // vals
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			vals, err = unpackUint32(b)
			if err != nil {
				return err
			}
		case num == 4 && wire == 2: // info
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			inf, err = parseInfo(b)
			if err != nil {
				return err
			}
		case num == 8 && wire == 2: // refs
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			refs, err = unpackSint64(b)
			if err != nil {
				return err
			}
		default:
			if err := m.skip(wire); err != nil {
				return err
			}
		}
	}

	var prev int64
	for i := range refs {
		prev += refs[i]
		refs[i] = prev
	}

	if id < 0 {
		return errors.New("pbf: way has a negative id")
	}
	tags, err := tagsFrom(keys, vals, blk.strings)
	if err != nil {
		return err
	}
	w := datatypes.WaySkeleton{
		ID:        datatypes.ObjectID(id),
		Tags:      tags,
		Version:   uint32(inf.version),
		Timestamp: tsSeconds(inf.timestamp, blk.dateGranularity),
	}
	for _, ref := range refs {
		w.NodeRefs = append(w.NodeRefs, datatypes.ObjectID(ref))
	}
	if inf.userSid >= 0 {
		if int(inf.userSid) >= len(blk.strings) {
			return errors.New("pbf: way user_sid is outside the string table")
		}
		w.User = blk.strings[inf.userSid]
	}
	sink.PutWay(w)
	return nil
}

// parseRelation decodes one Relation. memids are sint64 and delta-coded,
// roles_sid and types are parallel arrays, and types is the enum NODE=0,
// WAY=1, RELATION=2.
func parseRelation(data []byte, blk *primitiveBlock, sink store.Sink) error {
	var id int64
	var keys, vals []uint32
	inf := info{userSid: -1}
	var roles []int32
	var memids []int64
	var types []int32
	m := &msg{data: data}
	for {
		num, wire, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch {
		case num == 1 && wire == 0: // id
			v, err := m.varintField()
			if err != nil {
				return err
			}
			id = int64(v)
		case num == 2 && wire == 2: // keys
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			keys, err = unpackUint32(b)
			if err != nil {
				return err
			}
		case num == 3 && wire == 2: // vals
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			vals, err = unpackUint32(b)
			if err != nil {
				return err
			}
		case num == 4 && wire == 2: // info
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			inf, err = parseInfo(b)
			if err != nil {
				return err
			}
		case num == 8 && wire == 2: // roles_sid
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			roles, err = unpackInt32(b)
			if err != nil {
				return err
			}
		case num == 9 && wire == 2: // memids
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			memids, err = unpackSint64(b)
			if err != nil {
				return err
			}
		case num == 10 && wire == 2: // types
			b, err := m.bytesField()
			if err != nil {
				return err
			}
			types, err = unpackInt32(b)
			if err != nil {
				return err
			}
		default:
			if err := m.skip(wire); err != nil {
				return err
			}
		}
	}

	var prev int64
	for i := range memids {
		prev += memids[i]
		memids[i] = prev
	}

	if id < 0 {
		return errors.New("pbf: relation has a negative id")
	}
	if len(memids) != len(roles) || len(memids) != len(types) {
		return errors.New("pbf: relation member arrays have different lengths")
	}
	tags, err := tagsFrom(keys, vals, blk.strings)
	if err != nil {
		return err
	}
	rel := datatypes.RelationSkeleton{
		ID:        datatypes.ObjectID(id),
		Tags:      tags,
		Version:   uint32(inf.version),
		Timestamp: tsSeconds(inf.timestamp, blk.dateGranularity),
	}
	for i := range memids {
		t := "node"
		if i < len(types) {
			switch types[i] {
			case 1:
				t = "way"
			case 2:
				t = "relation"
			}
		}
		if types[i] < 0 || types[i] > 2 {
			return errors.New("pbf: relation has an unknown member type")
		}
		if roles[i] < 0 || int(roles[i]) >= len(blk.strings) {
			return errors.New("pbf: relation role is outside the string table")
		}
		role := blk.strings[roles[i]]
		rel.Members = append(rel.Members, datatypes.RelationMember{
			Type: t, Ref: datatypes.ObjectID(memids[i]), Role: role,
		})
	}
	if inf.userSid >= 0 {
		if int(inf.userSid) >= len(blk.strings) {
			return errors.New("pbf: relation user_sid is outside the string table")
		}
		rel.User = blk.strings[inf.userSid]
	}
	sink.PutRelation(rel)
	return nil
}

// tagsFrom builds a tag map from parallel keys and vals arrays of string
// table indices.
func tagsFrom(keys, vals []uint32, strs []string) (map[string]string, error) {
	if len(keys) != len(vals) {
		return nil, errors.New("pbf: tag key and value arrays have different lengths")
	}
	if len(keys) == 0 {
		return nil, nil
	}
	m := make(map[string]string, len(keys))
	for i, k := range keys {
		if int(k) >= len(strs) || int(vals[i]) >= len(strs) {
			return nil, errors.New("pbf: tag is outside the string table")
		}
		m[strs[k]] = strs[vals[i]]
	}
	return m, nil
}

// tagsFromFlat builds a tag map from one node's run of the flat keys_vals
// array, which is pairs of string table indices with no separator.
func tagsFromFlat(run []int32, strs []string) (map[string]string, error) {
	if len(run)%2 != 0 {
		return nil, errors.New("pbf: dense node has an unmatched tag key")
	}
	if len(run) == 0 {
		return nil, nil
	}
	m := make(map[string]string, len(run)/2)
	for i := 0; i < len(run); i += 2 {
		if run[i] < 0 || run[i+1] < 0 || int(run[i]) >= len(strs) || int(run[i+1]) >= len(strs) {
			return nil, errors.New("pbf: dense tag is outside the string table")
		}
		m[strs[run[i]]] = strs[run[i+1]]
	}
	return m, nil
}

// splitKeysVals cuts the flat keys_vals array of a dense block into one run
// per node. A zero ends each node's pairs, and a block which ends without a
// zero is treated as one trailing node.
func splitKeysVals(keysVals []int32, nodes int) ([][]int32, error) {
	if len(keysVals) == 0 {
		return make([][]int32, nodes), nil
	}
	out := make([][]int32, 0, nodes)
	start := 0
	for i, kv := range keysVals {
		if kv == 0 {
			out = append(out, keysVals[start:i])
			start = i + 1
		}
	}
	if start != len(keysVals) || len(out) != nodes {
		return nil, errors.New("pbf: dense keys_vals does not end every node")
	}
	return out, nil
}

// versionAt returns versions[i] when the array has an entry for it and 0
// otherwise, so that a dense block whose DenseInfo is shorter than its nodes
// leaves the missing versions at the zero value.
func versionAt(versions []int32, i int) int32 {
	if i < len(versions) {
		return versions[i]
	}
	return 0
}

// coord converts a raw coordinate value to degrees. The value is in units of
// granularity nanodegrees plus the block's offset, and 1e9 nanodegrees is
// one degree.
func coord(v int64, granularity int32, offset int64) float64 {
	return float64(v*int64(granularity)+offset) / 1e9
}

// tsSeconds converts a raw timestamp value to Unix seconds. The value is in
// units of date_granularity milliseconds, and the store's Timestamp is Unix
// seconds.
func tsSeconds(v int64, dateGranularity int32) int64 {
	return v * int64(dateGranularity) / 1000
}

// zigzag64 decodes a zigzag-encoded sint64.
func zigzag64(v uint64) int64 {
	return int64(v>>1) ^ -int64(v&1)
}

// unpackSint64 decodes a packed repeated sint64 (zigzag-encoded varints).
func unpackSint64(b []byte) ([]int64, error) {
	m := &msg{data: b}
	var out []int64
	for m.pos < len(b) {
		v, err := m.varint()
		if err != nil {
			return nil, err
		}
		out = append(out, zigzag64(v))
	}
	return out, nil
}

// unpackInt32 decodes a packed repeated int32 (plain varints).
func unpackInt32(b []byte) ([]int32, error) {
	m := &msg{data: b}
	var out []int32
	for m.pos < len(b) {
		v, err := m.varint()
		if err != nil {
			return nil, err
		}
		out = append(out, int32(v))
	}
	return out, nil
}

// unpackUint32 decodes a packed repeated uint32 (plain varints).
func unpackUint32(b []byte) ([]uint32, error) {
	m := &msg{data: b}
	var out []uint32
	for m.pos < len(b) {
		v, err := m.varint()
		if err != nil {
			return nil, err
		}
		out = append(out, uint32(v))
	}
	return out, nil
}

// msg is a decoded protobuf message: a slice of bytes and a read position.
// The field readers below advance the position, and next reports the end of
// the message with io.EOF.
type msg struct {
	data []byte
	pos  int
}

// next returns the next field number and wire type, or io.EOF at the end of
// the message.
func (m *msg) next() (num int, wire int, err error) {
	if m.pos >= len(m.data) {
		return 0, 0, io.EOF
	}
	key, err := m.varint()
	if err != nil {
		return 0, 0, err
	}
	return int(key >> 3), int(key & 7), nil
}

// varint reads a base-128 varint from the message.
func (m *msg) varint() (uint64, error) {
	var v uint64
	for i := 0; i < 10; i++ {
		if m.pos >= len(m.data) {
			return 0, errTruncated
		}
		b := m.data[m.pos]
		m.pos++
		v |= uint64(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return v, nil
		}
	}
	return 0, errTruncated
}

// varintField reads the value of a varint field.
func (m *msg) varintField() (uint64, error) { return m.varint() }

// bytesField reads the bytes of a length-delimited field.
func (m *msg) bytesField() ([]byte, error) {
	n, err := m.varint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(m.data)-m.pos) {
		return nil, errTruncated
	}
	b := m.data[m.pos : m.pos+int(n)]
	m.pos += int(n)
	return b, nil
}

// skip advances past a field whose value this reader does not need.
func (m *msg) skip(wire int) error {
	switch wire {
	case 0:
		_, err := m.varint()
		return err
	case 1:
		if m.pos+8 > len(m.data) {
			return errTruncated
		}
		m.pos += 8
		return nil
	case 2:
		_, err := m.bytesField()
		return err
	case 5:
		if m.pos+4 > len(m.data) {
			return errTruncated
		}
		m.pos += 4
		return nil
	default:
		return fmt.Errorf("pbf: unknown wire type %d", wire)
	}
}
