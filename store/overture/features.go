package overture

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

// FirstFeatureID reserves a range above OSM IDs and below the JSON safe integer limit.
const FirstFeatureID datatypes.ObjectID = 1 << 52

type feature struct {
	ID         string                     `json:"id"`
	Type       string                     `json:"type"`
	Geometry   featureGeometry            `json:"geometry"`
	Properties map[string]json.RawMessage `json:"properties"`
}

type featureGeometry struct {
	Type        string            `json:"type"`
	Coordinates json.RawMessage   `json:"coordinates"`
	Geometries  []featureGeometry `json:"geometries"`
}

// ReadDirectory imports the typed GeoJSONSeq files produced by the NZ downloader.
// Feature IDs are local to one import. Overture IDs are retained as tags.
func ReadDirectory(path string, sink store.Sink) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	reader := featureReader{sink: sink, id: FirstFeatureID}
	files := 0
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".geojsonseq" {
			continue
		}
		if err := reader.readFile(filepath.Join(path, entry.Name())); err != nil {
			return err
		}
		files++
	}
	if files == 0 {
		return fmt.Errorf("%s contains no .geojsonseq files", path)
	}
	return nil
}

type featureReader struct {
	sink store.Sink
	id   datatypes.ObjectID
}

func (r *featureReader) nextID() datatypes.ObjectID {
	id := r.id
	r.id++
	return id
}

func (r *featureReader) readFile(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	dec := json.NewDecoder(bufio.NewReader(file))
	for record := 1; ; record++ {
		var f feature
		if err := dec.Decode(&f); err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("%s feature %d: %w", path, record, err)
		}
		kind := propertyString(f.Properties["type"])
		if f.Type != "Feature" || f.ID == "" || kind == "" {
			return fmt.Errorf("%s feature %d: expected a GeoJSON Feature with an id and properties.type", path, record)
		}
		if _, err := r.writeGeometry(f.Geometry, f.tags(kind)); err != nil {
			return fmt.Errorf("%s feature %d (%s): %w", path, record, f.ID, err)
		}
	}
}

func (f feature) tags(kind string) map[string]string {
	tags := make(map[string]string, len(f.Properties)+3)
	tags["overture:id"] = f.ID
	for key, value := range f.Properties {
		if key == "bbox" || bytes.Equal(value, []byte("null")) {
			continue
		}
		if len(value) != 0 && value[0] == '"' {
			tags["overture:"+key] = propertyString(value)
		} else {
			tags["overture:"+key] = string(value)
		}
	}
	if name := primaryProperty(f.Properties["names"]); name != "" {
		tags["name"] = name
	}
	if category := primaryProperty(f.Properties["taxonomy"]); category != "" {
		tags["overture:taxonomy:json"] = tags["overture:taxonomy"]
		tags["overture:taxonomy"] = category
	}
	switch kind {
	case "building":
		tags["building"] = "yes"
	case "building_part":
		tags["building:part"] = "yes"
	case "segment":
		if tags["overture:subtype"] == "road" {
			class := tags["overture:class"]
			if class == "" {
				class = "road"
			}
			tags["highway"] = class
		}
	}
	return tags
}

func propertyString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func primaryProperty(raw json.RawMessage) string {
	var value struct{ Primary string }
	_ = json.Unmarshal(raw, &value)
	return value.Primary
}

type position [2]*float64

func (r *featureReader) writeGeometry(geom featureGeometry, tags map[string]string) (datatypes.RelationMember, error) {
	switch geom.Type {
	case "Point":
		var p position
		if err := json.Unmarshal(geom.Coordinates, &p); err != nil {
			return datatypes.RelationMember{}, err
		}
		return r.writePoint(p, tags)
	case "LineString":
		var points []position
		if err := json.Unmarshal(geom.Coordinates, &points); err != nil {
			return datatypes.RelationMember{}, err
		}
		return r.writeLine(points, false, tags)
	case "Polygon", "MultiPolygon":
		return r.writeSurface(geom, tags)
	case "MultiPoint", "MultiLineString", "GeometryCollection":
		return r.writeCollection(geom, tags)
	default:
		return datatypes.RelationMember{}, fmt.Errorf("unsupported geometry %q", geom.Type)
	}
}

func (r *featureReader) writePoint(p position, tags map[string]string) (datatypes.RelationMember, error) {
	if p[0] == nil || p[1] == nil || *p[0] < -180 || *p[0] > 180 || *p[1] < -90 || *p[1] > 90 {
		return datatypes.RelationMember{}, fmt.Errorf("invalid longitude or latitude")
	}
	id := r.nextID()
	r.sink.PutNode(datatypes.NodeSkeleton{ID: id, Lat: *p[1], Lon: *p[0], Tags: tags})
	return datatypes.RelationMember{Type: "node", Ref: id}, nil
}

func (r *featureReader) writeLine(points []position, closed bool, tags map[string]string) (datatypes.RelationMember, error) {
	if len(points) < 2 || closed && (len(points) < 4 || !samePosition(points[0], points[len(points)-1])) {
		return datatypes.RelationMember{}, fmt.Errorf("invalid line or polygon ring")
	}
	refs := make([]datatypes.ObjectID, 0, len(points))
	for i, point := range points {
		if closed && i == len(points)-1 {
			refs = append(refs, refs[0])
			break
		}
		member, err := r.writePoint(point, nil)
		if err != nil {
			return datatypes.RelationMember{}, err
		}
		refs = append(refs, member.Ref)
	}
	id := r.nextID()
	r.sink.PutWay(datatypes.WaySkeleton{ID: id, NodeRefs: refs, Tags: tags})
	return datatypes.RelationMember{Type: "way", Ref: id}, nil
}

func samePosition(a, b position) bool {
	return a[0] != nil && a[1] != nil && b[0] != nil && b[1] != nil && *a[0] == *b[0] && *a[1] == *b[1]
}

func (r *featureReader) writeSurface(geom featureGeometry, tags map[string]string) (datatypes.RelationMember, error) {
	var polygons [][][]position
	if geom.Type == "Polygon" {
		var rings [][]position
		if err := json.Unmarshal(geom.Coordinates, &rings); err != nil {
			return datatypes.RelationMember{}, err
		}
		polygons = append(polygons, rings)
	} else if err := json.Unmarshal(geom.Coordinates, &polygons); err != nil {
		return datatypes.RelationMember{}, err
	}
	if len(polygons) == 0 || len(polygons[0]) == 0 {
		return datatypes.RelationMember{}, fmt.Errorf("empty polygon")
	}
	if len(polygons) == 1 && len(polygons[0]) == 1 && tags != nil {
		tags["area"] = "yes"
		return r.writeLine(polygons[0][0], true, tags)
	}
	var members []datatypes.RelationMember
	for _, polygon := range polygons {
		for i, ring := range polygon {
			member, err := r.writeLine(ring, true, nil)
			if err != nil {
				return datatypes.RelationMember{}, err
			}
			member.Role = "outer"
			if i > 0 {
				member.Role = "inner"
			}
			members = append(members, member)
		}
	}
	return r.writeRelation("multipolygon", members, tags)
}

func (r *featureReader) writeCollection(geom featureGeometry, tags map[string]string) (datatypes.RelationMember, error) {
	parts := geom.Geometries
	if geom.Type != "GeometryCollection" {
		var coordinates []json.RawMessage
		if err := json.Unmarshal(geom.Coordinates, &coordinates); err != nil {
			return datatypes.RelationMember{}, err
		}
		kind := geom.Type[len("Multi"):]
		for _, coords := range coordinates {
			parts = append(parts, featureGeometry{Type: kind, Coordinates: coords})
		}
	}
	members := make([]datatypes.RelationMember, 0, len(parts))
	for _, part := range parts {
		member, err := r.writeGeometry(part, nil)
		if err != nil {
			return datatypes.RelationMember{}, err
		}
		members = append(members, member)
	}
	return r.writeRelation("collection", members, tags)
}

func (r *featureReader) writeRelation(kind string, members []datatypes.RelationMember, tags map[string]string) (datatypes.RelationMember, error) {
	if len(members) == 0 {
		return datatypes.RelationMember{}, fmt.Errorf("empty %s", kind)
	}
	if tags == nil {
		tags = make(map[string]string, 1)
	}
	tags["type"] = kind
	id := r.nextID()
	r.sink.PutRelation(datatypes.RelationSkeleton{ID: id, Members: members, Tags: tags})
	return datatypes.RelationMember{Type: "relation", Ref: id}, nil
}
