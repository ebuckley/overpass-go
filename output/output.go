// Package output is the serialization layer: the Go analogue of the C++
// engine's Output_Handler (frontend/output_handler.h) and its format
// implementations (output_formats/). Until now this rewrite had no output
// layer at all — every statement was tested by assertions on Set contents —
// which is why `print` counted elements and printed nothing, and why the QL
// front-end had to reject `out geom`/`bb`/`center`.
//
// Handler is the seam. resource.Manager carries one, statements/print writes
// through it, and the engine package installs one for a whole query run.
//
// # What is ported
//
// Output_Mode's bit values verbatim, escape_xml, and the whole of
// output_xml.cc that this rewrite's data model can reach: the payload header
// and footer, remarks and errors, nodes with coordinates, ways with their
// node references, relations with their members, and derived structures
// (which is also how areas and `out count`'s result are printed, exactly as
// print.cc does it).
//
// # What is deliberately absent
//
//   - Every geometry-bearing branch of output_xml.cc (<bounds>, <center>,
//     <vertex>, <linestring>, <point>, per-nd and per-member coordinates,
//     <group>). They need the Opaque_Geometry subsystem this rewrite has
//     documented as missing since Phase 5. The GEOMETRY/BOUNDS/CENTER mode
//     bits exist here with their real values, but nothing ever sets them —
//     ql/script.go reports the gap when a query asks for them.
//   - The diff/augmented-diff machinery: Feature_Action, <action>, <old>,
//     <new>, visible="false". It needs the version history Phase 7
//     documented as missing.
//   - The JSON, CSV, custom and popup formats. XML is the format the C++
//     test fixtures are written in, so it is the one that can be compared
//     against; the others are additive work behind the same interface.
//   - write_http_headers, since nothing here speaks CGI.
//
// # Two divergences inside what is ported
//
// Handler has an Err method, which Output_Handler has no counterpart for.
// The C++ writes to std::cout and ignores write failures; this rewrite is a
// library whose caller supplies the destination, so a failed write must be
// reportable rather than silently truncating the document. engine.Run
// returns it.
//
// The default Generator is the bare name "Overpass API", where the C++ builds
// "Overpass API " + version + " " + the first 8 characters of the source hash
// (output_xml.cc:36-37). There is no version and no source hash here, and the
// checked-in C++ fixtures were made by a build that emitted the bare name, so
// the bare name is both the honest value and the one that compares.
//
// print_meta_xml writes version, timestamp, changeset, uid and user. This
// rewrite's skeletons carry a version, a timestamp and a user *name*, but no
// changeset id and no numeric uid (see statements/user's Phase 7 note and
// evaluator/properties.go's uid()/changeset() gap), so PrintNode and friends
// write the three attributes that have data behind them and omit the two
// that do not. A golden diff of `out meta` therefore shows exactly the two
// missing attributes rather than two fabricated zeroes.
package output

import (
	"sort"

	"overpass-go/datatypes"
)

// Mode is the output-content bitmask, ported value-for-value from
// Output_Mode (frontend/output_handler.h:27-45).
type Mode uint32

// The Output_Mode bit values. Geometry, Bounds and Center are ported for
// fidelity but are never set by anything in this rewrite — see the package
// doc.
const (
	ModeID       Mode = 0x1
	ModeCoords   Mode = 0x2
	ModeNDs      Mode = 0x4
	ModeMembers  Mode = 0x8
	ModeTags     Mode = 0x10
	ModeVersion  Mode = 0x20
	ModeMeta     Mode = 0x40
	ModeGeometry Mode = 0x80
	ModeBounds   Mode = 0x100
	ModeCenter   Mode = 0x200
	ModeCount    Mode = 0x400
)

// Has reports whether m has *any* of want's bits set. That is the test
// output_xml.cc makes everywhere — `mode.mode & (COORDS | GEOMETRY | BOUNDS |
// CENTER)` asks whether a node needs its coordinates for any reason at all,
// not whether all four were requested.
func (m Mode) Has(want Mode) bool { return m&want != 0 }

// Tag is one key/value pair in the order the caller wants it printed. The
// C++ hands print_item a std::vector< std::pair< string, string > > for the
// same reason: ordering is the caller's business, not the format's. Real
// elements arrive sorted by key (Tag_Store's order); a derived element
// arrives in the order the query wrote its tags (datatypes.TagList); `out
// count`'s synthetic element arrives in make_count_tags' fixed order.
type Tag struct {
	K, V string
}

// Handler is the Go analogue of the abstract Output_Handler class. A
// statement never formats anything itself; it calls these methods and the
// installed handler decides what the bytes look like.
//
// The print methods take an already-ordered tag slice rather than reading
// tags off the skeleton, mirroring the C++ signature — see Tag.
type Handler interface {
	// WriteHeader emits the document preamble. timestamp is the database's
	// osm_base timestamp; areaTimestamp is the area database's, and is
	// omitted entirely when empty (Output_XML::write_payload_header).
	WriteHeader(timestamp, areaTimestamp string)

	// WriteFooter emits the document postamble.
	WriteFooter()

	// DisplayRemark and DisplayError emit a non-fatal remark and a fatal
	// error respectively. Output_XML spells both the same way; other
	// formats do not, which is why the interface keeps them apart.
	DisplayRemark(text string)
	DisplayError(text string)

	PrintNode(skel datatypes.NodeSkeleton, tags []Tag, mode Mode)
	PrintWay(skel datatypes.WaySkeleton, tags []Tag, mode Mode)
	PrintRelation(skel datatypes.RelationSkeleton, tags []Tag, mode Mode)

	// PrintDerived prints a derived structure under its own element name.
	// print.cc routes three different things through this one call: a
	// `make`/`convert` result, an area (as type name "area"), and `out
	// count`'s synthetic "count" element.
	PrintDerived(typeName string, id datatypes.ObjectID, tags []Tag, mode Mode)

	// Err reports the first write failure the handler met, or nil. See the
	// package doc for why this method has no counterpart in the C++.
	Err() error
}

// OrderedTags returns a derived element's tags as they are stored, which is
// the order the query wrote them in. See datatypes.TagList for why a derived
// element keeps an order of its own and every other element does not.
func OrderedTags(l datatypes.TagList) []Tag {
	if len(l) == 0 {
		return nil
	}
	tags := make([]Tag, 0, len(l))
	for _, t := range l {
		tags = append(tags, Tag{K: t.K, V: t.V})
	}
	return tags
}

// SortedTags returns m's pairs ordered by key — the order the C++ Tag_Store
// yields for an element read out of the database, and therefore the order
// every golden fixture is written in.
func SortedTags(m map[string]string) []Tag {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	tags := make([]Tag, 0, len(keys))
	for _, k := range keys {
		tags = append(tags, Tag{K: k, V: m[k]})
	}
	return tags
}
