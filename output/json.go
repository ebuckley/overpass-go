package output

import (
	"io"
	"strconv"
	"strings"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
)

// JSON writes Output_JSON documents. It ports
// output_formats/output_json.cc:25-404, including its field order, spacing,
// JSONP framing, and delayed top-level remark.
type JSON struct {
	w          io.Writer
	err        error
	check      func()
	iterations uint64

	jsonp     string
	first     bool
	messages  string
	generator string
}

// NewJSON returns a JSON handler writing to w. jsonp must have passed
// FormatJSON.Configure.
func NewJSON(w io.Writer, jsonp string) *JSON {
	return &JSON{w: w, jsonp: jsonp, first: true, generator: "Overpass API"}
}

func (j *JSON) Err() error { return j.err }

// SetCheckpoint installs the request health check used by serialization loops.
func (j *JSON) SetCheckpoint(check func()) { j.check = check }

func (j *JSON) checkpoint() {
	if j.iterations%256 == 0 && j.check != nil {
		j.check()
	}
	j.iterations++
}
func (j *JSON) print(s string) {
	if j.err == nil {
		_, j.err = io.WriteString(j.w, s)
	}
}

func (j *JSON) WriteHeader(timestamp, areaTimestamp string) {
	if j.jsonp != "" {
		j.print(j.jsonp + "(")
	}
	j.print("{\n  \"version\": 0.6,\n  \"generator\": \"" + escapeJSON(j.generator) + "\",\n  \"osm3s\": {\n    \"timestamp_osm_base\": \"" + escapeJSON(timestamp) + "\",\n")
	if areaTimestamp != "" {
		j.print("    \"timestamp_areas_base\": \"" + escapeJSON(areaTimestamp) + "\",\n")
	}
	j.print("    \"copyright\": \"The data included in this document is from www.openstreetmap.org. The data is made available under ODbL.\"\n  },\n  \"elements\": [\n\n")
}
func (j *JSON) WriteFooter() {
	remark := ""
	if j.messages != "" {
		remark = ",\n\"remark\": \"" + escapeJSON(j.messages) + "\""
	}
	j.print("\n\n  ]" + remark + "\n}")
	if j.jsonp != "" {
		j.print(");\n")
	} else {
		j.print("\n")
	}
}
func (j *JSON) DisplayRemark(text string) { j.messages += text }
func (j *JSON) DisplayError(text string)  { j.messages += text }
func (j *JSON) start() {
	if !j.first {
		j.print(",\n")
	}
	j.first = false
	j.print("{\n")
}
func (j *JSON) field(name, value string)      { j.print("  \"" + name + "\": " + value) }
func (j *JSON) commaField(name, value string) { j.print(",\n  \"" + name + "\": " + value) }
func (j *JSON) finish()                       { j.print("\n}") }

func (j *JSON) PrintNode(s datatypes.NodeSkeleton, tags []Tag, mode Mode) {
	j.start()
	j.field("type", `"node"`)
	if mode.Has(ModeID) {
		j.commaField("id", uintID(s.ID))
	}
	if mode.Has(ModeCoords | ModeGeometry | ModeBounds | ModeCenter) {
		j.commaField("lat", coord(s.Lat))
		j.commaField("lon", coord(s.Lon))
	}
	j.meta(mode, s.Version, s.Timestamp, s.User)
	j.tags(tags, mode)
	j.finish()
}
func (j *JSON) PrintWay(s datatypes.WaySkeleton, geom geometry.Geometry, tags []Tag, mode Mode) {
	j.start()
	j.field("type", `"way"`)
	if mode.Has(ModeID) {
		j.commaField("id", uintID(s.ID))
	}
	j.meta(mode, s.Version, s.Timestamp, s.User)
	j.bounds(geom, mode)
	if mode.Has(ModeNDs) && len(s.NodeRefs) > 0 {
		j.commaField("nodes", j.ids(s.NodeRefs))
	}
	if mode.Has(ModeGeometry) && geom.Positions() != nil {
		j.commaField("geometry", j.positions(geom.Positions(), "    "))
	}
	j.tags(tags, mode)
	j.finish()
}
func (j *JSON) PrintRelation(s datatypes.RelationSkeleton, geom geometry.Geometry, tags []Tag, mode Mode) {
	j.start()
	j.field("type", `"relation"`)
	if mode.Has(ModeID) {
		j.commaField("id", uintID(s.ID))
	}
	j.meta(mode, s.Version, s.Timestamp, s.User)
	j.bounds(geom, mode)
	if mode.Has(ModeMembers) && len(s.Members) > 0 {
		j.commaField("members", j.members(s.Members, geom))
	}
	j.tags(tags, mode)
	j.finish()
}
func (j *JSON) PrintDerived(name string, id datatypes.ObjectID, geom geometry.Geometry, tags []Tag, mode Mode) {
	j.start()
	j.field("type", quote(name))
	if mode.Has(ModeID) {
		j.commaField("id", uintID(id))
	}
	j.derivedGeometry(geom, mode)
	j.tags(tags, mode)
	j.finish()
}
func (j *JSON) meta(mode Mode, v uint32, ts int64, user string) {
	if mode.Has(ModeVersion|ModeMeta) && (v != 0 || ts != 0 || user != "") {
		j.commaField("timestamp", quote(ISOString(ts)))
		j.commaField("version", strconv.FormatUint(uint64(v), 10))
		if user != "" {
			j.commaField("user", quote(user))
		}
	}
}
func (j *JSON) tags(tags []Tag, mode Mode) {
	if !mode.Has(ModeTags) || len(tags) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("{\n")
	for i, t := range tags {
		j.checkpoint()
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString("    " + quote(t.K) + ": " + quote(t.V))
	}
	b.WriteString("\n  }")
	j.commaField("tags", b.String())
}
func (j *JSON) bounds(g geometry.Geometry, mode Mode) {
	if b, ok := g.Bbox(); mode.Has(ModeBounds) && ok {
		j.commaField("bounds", "{\n    \"minlat\": "+coord(b.South)+",\n    \"minlon\": "+coord(b.West)+",\n    \"maxlat\": "+coord(b.North)+",\n    \"maxlon\": "+coord(b.East)+"\n  }")
	} else if p, ok := g.Center(); mode.Has(ModeCenter) && ok {
		j.commaField("center", "{\n    \"lat\": "+coord(p.Lat)+",\n    \"lon\": "+coord(p.Lon)+"\n  }")
	}
}
func (j *JSON) members(ms []datatypes.RelationMember, g geometry.Geometry) string {
	var b strings.Builder
	b.WriteString("[")
	cs := g.Components()
	for i, m := range ms {
		j.checkpoint()
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n    {\n      \"type\": \"" + memberTypeName(m.Type) + "\",\n      \"ref\": " + uintID(m.Ref) + ",\n      \"role\": " + quote(m.Role))
		var c geometry.Geometry
		if i < len(cs) {
			c = cs[i]
		}
		if m.Type == "node" {
			if p, ok := c.Center(); cs != nil && ok {
				b.WriteString(",\n      \"lat\": " + coord(p.Lat) + ",\n      \"lon\": " + coord(p.Lon))
			}
		} else if m.Type == "way" && cs != nil {
			b.WriteString(",\n      \"geometry\": " + j.positions(c.Positions(), "         "))
		}
		b.WriteString("\n    }")
	}
	b.WriteString("\n  ]")
	return b.String()
}
func (j *JSON) derivedGeometry(g geometry.Geometry, m Mode) {
	if m.Has(ModeGeometry) {
		if _, ok := g.Center(); ok {
			j.commaField("geometry", j.geoJSON(g, "  "))
			return
		}
	}
	if b, ok := g.Bbox(); m.Has(ModeBounds) && ok {
		j.commaField("geometry", bboxJSON(b))
		return
	}
	if p, ok := g.Center(); m.Has(ModeCenter) && ok {
		j.commaField("geometry", pointJSON(p.Lat, p.Lon, "  "))
	}
}
func (j *JSON) positions(ps []geometry.Position, indent string) string {
	var b strings.Builder
	closeIndent := "  "
	if indent == "         " { // relation member geometry, output_json.cc:270
		closeIndent = "      "
	}
	b.WriteString("[")
	for i, p := range ps {
		j.checkpoint()
		if i > 0 {
			b.WriteString(",")
		}
		if p.Known {
			b.WriteString("\n" + indent + "{ \"lat\": " + coord(p.Lat) + ", \"lon\": " + coord(p.Lon) + " }")
		} else {
			b.WriteString("\n" + indent + "null")
		}
	}
	b.WriteString("\n" + closeIndent + "]")
	return b.String()
}
func (j *JSON) ids(ids []datatypes.ObjectID) string {
	var b strings.Builder
	b.WriteString("[")
	for i, id := range ids {
		j.checkpoint()
		if i == 0 {
			b.WriteString("\n    ")
		} else {
			b.WriteString(",\n    ")
		}
		b.WriteString(uintID(id))
	}
	b.WriteString("\n  ]")
	return b.String()
}
func (j *JSON) geoJSON(g geometry.Geometry, indent string) string {
	if g.HasComponents() {
		var b strings.Builder
		b.WriteString("{\n" + indent + "  \"type\": \"GeometryCollection\",\n" + indent + "  \"geometries\": [")
		n := 0
		for _, c := range g.Components() {
			j.checkpoint()
			if _, ok := c.Center(); !ok {
				continue
			}
			if n > 0 {
				b.WriteString(",")
			}
			b.WriteString("\n" + indent + "    " + j.geoJSON(c, indent+"    "))
			n++
		}
		b.WriteString("\n" + indent + "  ]\n" + indent + "}")
		return b.String()
	}
	if g.HasLineGeometry() {
		return j.lineJSON("LineString", [][]geometry.Position{g.PointList()}, indent)
	}
	if g.HasMultilineGeometry() {
		var lines [][]geometry.Position
		for _, l := range g.MultilineGeometry() {
			j.checkpoint()
			var ps []geometry.Position
			for _, p := range l {
				j.checkpoint()
				ps = append(ps, geometry.Position{Lat: p.Lat, Lon: p.Lon, Known: true})
			}
			lines = append(lines, ps)
		}
		return j.lineJSON("Polygon", lines, indent)
	}
	p, _ := g.Center()
	return pointJSON(p.Lat, p.Lon, indent)
}
func (j *JSON) lineJSON(kind string, lines [][]geometry.Position, indent string) string {
	var b strings.Builder
	b.WriteString("{\n" + indent + "  \"type\": \"" + kind + "\",\n" + indent + "  \"coordinates\": [")
	if kind == "LineString" {
		lines = [][]geometry.Position{lines[0]}
	}
	for i, l := range lines {
		j.checkpoint()
		if i > 0 {
			b.WriteString(",")
		}
		if kind == "LineString" {
			for k, p := range l {
				j.checkpoint()
				if k > 0 {
					b.WriteString(",")
				}
				b.WriteString("\n" + indent + "    [" + coord(p.Lon) + ", " + coord(p.Lat) + "]")
			}
		} else {
			b.WriteString("\n" + indent + "    [")
			for k, p := range l {
				j.checkpoint()
				if k > 0 {
					b.WriteString(",")
				}
				b.WriteString("\n" + indent + "      [" + coord(p.Lon) + ", " + coord(p.Lat) + "]")
			}
			b.WriteString("\n" + indent + "    ]")
		}
	}
	b.WriteString("\n" + indent + "  ]\n" + indent + "}")
	return b.String()
}
func pointJSON(lat, lon float64, indent string) string {
	return "{\n" + indent + "  \"type\": \"Point\",\n" + indent + "  \"coordinates\": [ " + coord(lon) + ", " + coord(lat) + " ]\n" + indent + "}"
}
func bboxJSON(b geometry.Bbox) string {
	return "{\n    \"type\": \"Polygon\",\n    \"coordinates\": [\n      [" + coord(b.West) + ", " + coord(b.South) + "],\n      [" + coord(b.East) + ", " + coord(b.South) + "],\n      [" + coord(b.East) + ", " + coord(b.North) + "],\n      [" + coord(b.West) + ", " + coord(b.North) + "],\n      [" + coord(b.West) + ", " + coord(b.South) + "]\n    ]\n  }"
}
func uintID(id datatypes.ObjectID) string { return strconv.FormatUint(uint64(id), 10) }
func quote(s string) string               { return `"` + escapeJSON(s) + `"` }

// escapeJSON ports expat/escape_json.cc:24-45.
func escapeJSON(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if s[i] < 32 {
				b.WriteByte('?')
			} else {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}
