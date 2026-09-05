// Package output is the serialization layer: the Go analogue of the C++
// engine's Output_Handler (frontend/output_handler.h) and its format
// implementations (output_formats/). Until Phase 12 this rewrite had no
// output layer at all — every statement was tested by assertions on Set
// contents — which is why `print` counted elements and printed nothing.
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
// Since Phase 16a that includes the geometry-bearing branches an OSM element
// can reach: print_bounds' <bounds> and <center> (output_xml.cc:160-188), the
// per-nd lat/lon of a way (287-306), and the per-member coordinates of a
// relation with the nested <nd> form a way member then takes (309-365). The
// GEOMETRY/BOUNDS/CENTER mode bits are what `out geom`/`bb`/`center` set, and
// the geometry itself is a geometry.Geometry that statements/print builds.
//
// Phase 16b added the other half: print_geometry (output_xml.cc:191-284) and
// its <group>, <linestring>, <vertex> and <point> elements, which the
// Derived_Skeleton overload of print_item is the only caller of. It is not
// print_bounds with more branches — it has its own element vocabulary, it
// recurses through a compound's components, and it carries an indent that
// grows one level per nesting.
//
// # What is deliberately absent
//
//   - The diff/augmented-diff machinery: Feature_Action, <action>, <old>,
//     <new>, visible="false". It needs the version history Phase 7
//     documented as missing.
//   - CSV, custom and popup formats. XML and JSON are implemented; JSON ports
//     output_formats/output_json.cc:25-404, including JSONP framing.
//     XML is the format the C++
//     test fixtures are written in, so it is the one that can be compared
//     against; the others are additive work behind the same interface.
//   - write_http_headers, since nothing here speaks CGI.
//
// # Divergences inside what is ported
//
// JSON has the same missing changeset and uid metadata fields as XML: it
// writes timestamp, version, and nonempty user only. It also keeps the
// rewrite's established count-area behavior.
//
// PrintWay and PrintRelation take a geometry and PrintNode does not, where
// every print_item overload takes one. The C++ passes a node's geometry
// because Node_Skeleton stores only the lower half of its index-encoded
// coordinate, so print.cc has to rebuild the pair (print.cc:264-268); a
// datatypes.NodeSkeleton carries its own Lat and Lon, and a node's geometry
// is always Point_Geometry of exactly those two numbers.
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

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
)

// Mode is the output-content bitmask, ported value-for-value from
// Output_Mode (frontend/output_handler.h:27-45).
type Mode uint32

// The Output_Mode bit values. Geometry, Bounds and Center are what
// `out geom`, `out bb` and `out center` set; note that `out geom` sets
// Geometry *and* Bounds, as print.cc:117-118 does, so a way or a relation
// printed with it carries a <bounds> element as well as its coordinates.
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

	// PrintWay and PrintRelation take the geometry the output mode asked
	// for, in the argument position Output_Handler::print_item puts it in.
	// PrintNode does not: the C++ passes one because Node_Skeleton stores
	// only the lower half of its index-encoded coordinate and print.cc has
	// to rebuild the pair (print.cc:264-268), while a
	// datatypes.NodeSkeleton carries its own Lat and Lon. A node's geometry
	// is always Point_Geometry of exactly those two numbers, so the argument
	// could only repeat them.
	PrintNode(skel datatypes.NodeSkeleton, tags []Tag, mode Mode)
	PrintWay(skel datatypes.WaySkeleton, geom geometry.Geometry, tags []Tag, mode Mode)
	PrintRelation(skel datatypes.RelationSkeleton, geom geometry.Geometry, tags []Tag, mode Mode)

	// PrintDerived prints a derived structure under its own element name.
	// print.cc routes three different things through this one call: a
	// `make`/`convert` result, an area (as type name "area"), and `out
	// count`'s synthetic "count" element. Only the first can carry a
	// geometry; print.cc:318-323 hands an area a Null_Geometry outright.
	PrintDerived(typeName string, id datatypes.ObjectID, geom geometry.Geometry, tags []Tag, mode Mode)

	// Err reports the first write failure the handler met, or nil. See the
	// package doc for why this method has no counterpart in the C++.
	Err() error
}

// CheckpointHandler lets a request manager install cooperative cancellation
// checks inside one element's serialization loops.
type CheckpointHandler interface {
	SetCheckpoint(func())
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
