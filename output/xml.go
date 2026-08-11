// This file ports output_formats/output_xml.cc — the one output format the
// C++ test fixtures are written in, and therefore the one this rewrite can
// be compared against byte for byte. See the package doc for the branches of
// that file which are deliberately absent.
package output

import (
	"io"
	"strconv"

	"overpass-go/datatypes"
)

// XML writes the osm3s XML format. It is the port of Output_XML; where the
// C++ writes to std::cout unconditionally and ignores write failures, this
// writes to any io.Writer and keeps the first error for Err to report.
type XML struct {
	w   io.Writer
	err error

	// Generator fills the <osm generator="..."> attribute. The C++ builds
	// it as "Overpass API " + version + " " + first 8 of the source hash
	// (output_xml.cc:36-37); there is no version or source hash here, and
	// the checked-in C++ fixtures were produced by a build that emitted the
	// bare name, so that is the default.
	Generator string
}

// NewXML returns an XML handler writing to w.
func NewXML(w io.Writer) *XML {
	return &XML{w: w, Generator: "Overpass API"}
}

// Err reports the first write error, if any.
func (x *XML) Err() error { return x.err }

func (x *XML) print(s string) {
	if x.err != nil {
		return
	}
	if _, err := io.WriteString(x.w, s); err != nil {
		x.err = err
	}
}

// WriteHeader ports Output_XML::write_payload_header (output_xml.cc:32-44),
// including its blank line after the <meta/> element.
func (x *XML) WriteHeader(timestamp, areaTimestamp string) {
	x.print("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<osm version=\"0.6\"" +
		" generator=\"" + x.Generator + "\">\n" +
		"<note>The data included in this document is from www.openstreetmap.org. " +
		"The data is made available under ODbL.</note>\n")
	x.print("<meta osm_base=\"" + timestamp + "\"")
	if areaTimestamp != "" {
		x.print(" areas=\"" + areaTimestamp + "\"")
	}
	x.print("/>\n\n")
}

// WriteFooter ports Output_XML::write_footer (output_xml.cc:47-50). The
// leading newline is the reason every fixture has a blank line before
// </osm>.
func (x *XML) WriteFooter() { x.print("\n</osm>\n") }

// DisplayRemark ports Output_XML::display_remark (output_xml.cc:53-56),
// spaces inside the tag included.
func (x *XML) DisplayRemark(text string) { x.print("<remark> " + text + " </remark>\n") }

// DisplayError ports Output_XML::display_error (output_xml.cc:59-62), which
// is character for character the same as display_remark.
func (x *XML) DisplayError(text string) { x.print("<remark> " + text + " </remark>\n") }

// PrintNode ports print_node (output_xml.cc:368-391).
func (x *XML) PrintNode(skel datatypes.NodeSkeleton, tags []Tag, mode Mode) {
	x.print("  <node")
	if mode.Has(ModeID) {
		x.print(" id=\"" + strconv.FormatUint(uint64(skel.ID), 10) + "\"")
	}
	// The C++ gates this on geometry.has_center(), which a node's
	// Point_Geometry always answers true to, so a node in any of these four
	// modes always carries its coordinates.
	if mode.Has(ModeCoords | ModeGeometry | ModeBounds | ModeCenter) {
		x.print(" lat=\"" + coord(skel.Lat) + "\" lon=\"" + coord(skel.Lon) + "\"")
	}
	x.printMeta(mode, skel.Version, skel.Timestamp, skel.User)

	innerPrinted := false
	x.printTags(tags, mode, &innerPrinted)
	x.closeElement("node", innerPrinted)
}

// PrintWay ports print_way (output_xml.cc:394-415) and the way overload of
// print_members (287-306), minus its per-nd geometry coordinates.
func (x *XML) PrintWay(skel datatypes.WaySkeleton, tags []Tag, mode Mode) {
	x.print("  <way")
	if mode.Has(ModeID) {
		x.print(" id=\"" + strconv.FormatUint(uint64(skel.ID), 10) + "\"")
	}
	x.printMeta(mode, skel.Version, skel.Timestamp, skel.User)

	innerPrinted := false
	if mode.Has(ModeNDs) && len(skel.NodeRefs) > 0 {
		x.openInner(&innerPrinted)
		for _, ref := range skel.NodeRefs {
			x.print("    <nd ref=\"" + strconv.FormatUint(uint64(ref), 10) + "\"/>\n")
		}
	}
	x.printTags(tags, mode, &innerPrinted)
	x.closeElement("way", innerPrinted)
}

// PrintRelation ports print_relation (output_xml.cc:418-441) and the
// relation overload of print_members (309-365), minus its per-member
// geometry coordinates and the resulting nested <nd> form for way members.
func (x *XML) PrintRelation(skel datatypes.RelationSkeleton, tags []Tag, mode Mode) {
	x.print("  <relation")
	if mode.Has(ModeID) {
		x.print(" id=\"" + strconv.FormatUint(uint64(skel.ID), 10) + "\"")
	}
	x.printMeta(mode, skel.Version, skel.Timestamp, skel.User)

	innerPrinted := false
	if mode.Has(ModeMembers) && len(skel.Members) > 0 {
		x.openInner(&innerPrinted)
		for _, m := range skel.Members {
			x.print("    <member type=\"" + memberTypeName(m.Type) +
				"\" ref=\"" + strconv.FormatUint(uint64(m.Ref), 10) +
				"\" role=\"" + EscapeXML(m.Role) + "\"/>\n")
		}
	}
	x.printTags(tags, mode, &innerPrinted)
	x.closeElement("relation", innerPrinted)
}

// PrintDerived ports Output_XML::print_item's Derived_Skeleton overload
// (output_xml.cc:555-576), minus its geometry branch.
func (x *XML) PrintDerived(typeName string, id datatypes.ObjectID, tags []Tag, mode Mode) {
	x.print("  <" + typeName)
	if mode.Has(ModeID) {
		x.print(" id=\"" + strconv.FormatUint(uint64(id), 10) + "\"")
	}

	innerPrinted := false
	x.printTags(tags, mode, &innerPrinted)
	x.closeElement(typeName, innerPrinted)
}

// printTags ports print_tags (output_xml.cc:143-157).
func (x *XML) printTags(tags []Tag, mode Mode, innerPrinted *bool) {
	if !mode.Has(ModeTags) || len(tags) == 0 {
		return
	}
	x.openInner(innerPrinted)
	for _, t := range tags {
		x.print("    <tag k=\"" + EscapeXML(t.K) + "\" v=\"" + EscapeXML(t.V) + "\"/>\n")
	}
}

// printMeta ports print_meta_xml (output_xml.cc:76-85), minus changeset and
// uid — see the package doc for why those two are missing rather than
// invented. The C++ prints nothing at all when an element's metadata was not
// fetched; the equivalent here is an element that carries none of the three
// fields.
func (x *XML) printMeta(mode Mode, version uint32, timestamp int64, user string) {
	if !mode.Has(ModeVersion|ModeMeta) || (version == 0 && timestamp == 0 && user == "") {
		return
	}
	x.print(" version=\"" + strconv.FormatUint(uint64(version), 10) +
		"\" timestamp=\"" + ISOString(timestamp) + "\"")
	if user != "" {
		x.print(" user=\"" + EscapeXML(user) + "\"")
	}
}

// openInner writes the ">" that turns a self-closing element into one with
// children, at most once per element — the inner_tags_printed flag every
// printing helper in output_xml.cc threads through by reference.
func (x *XML) openInner(innerPrinted *bool) {
	if !*innerPrinted {
		x.print(">\n")
		*innerPrinted = true
	}
}

func (x *XML) closeElement(name string, innerPrinted bool) {
	if innerPrinted {
		x.print("  </" + name + ">\n")
	} else {
		x.print("/>\n")
	}
}

// coord formats a coordinate the way every coordinate in output_xml.cc is
// formatted: std::fixed with setprecision(7).
func coord(v float64) string { return strconv.FormatFloat(v, 'f', 7, 64) }

// memberTypeName ports member_type_name (frontend/output_handler.cc:22-37),
// including its "invalid" fallback for a type the C++ enum does not cover.
// The C++ indexes a table by a numeric type id; this rewrite's
// RelationMember.Type is already the name, so the table becomes a
// membership test.
func memberTypeName(t string) string {
	switch t {
	case "node", "way", "relation":
		return t
	default:
		return "invalid"
	}
}
