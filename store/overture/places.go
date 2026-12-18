// Package overture reads Overture feature extracts into the Overpass store.
package overture

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

type placeFeature struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Geometry struct {
		Type        string     `json:"type"`
		Coordinates []*float64 `json:"coordinates"`
	} `json:"geometry"`
	Properties struct {
		Type  string `json:"type"`
		Names struct {
			Primary string `json:"primary"`
		} `json:"names"`
		Taxonomy struct {
			Primary string `json:"primary"`
		} `json:"taxonomy"`
		BasicCategory   string `json:"basic_category"`
		OperatingStatus string `json:"operating_status"`
	} `json:"properties"`
}

// ReadPlaces reads the GeoJSONSeq output of overturemaps download --type=place.
// Node IDs are local to the extract. The source identifier travels in overture:id.
func ReadPlaces(r io.Reader, sink store.Sink) error {
	input := bufio.NewReader(r)
	var id datatypes.ObjectID
	for line := 1; ; line++ {
		raw, err := input.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return fmt.Errorf("reading Overture Places line %d: %w", line, err)
		}
		raw = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(raw), []byte{0x1e}))
		if len(raw) > 0 {
			id++
			node, decodeErr := decodePlace(raw, id)
			if decodeErr != nil {
				return fmt.Errorf("Overture Places line %d: %w", line, decodeErr)
			}
			sink.PutNode(node)
		}
		if err == io.EOF {
			return nil
		}
	}
}

func decodePlace(raw []byte, id datatypes.ObjectID) (datatypes.NodeSkeleton, error) {
	var feature placeFeature
	if err := json.Unmarshal(raw, &feature); err != nil {
		return datatypes.NodeSkeleton{}, err
	}
	if feature.Type != "Feature" || feature.ID == "" {
		return datatypes.NodeSkeleton{}, fmt.Errorf("expected a GeoJSON Feature with an id")
	}
	// The Overture CLI omits the partition type from GeoJSONSeq output.
	if feature.Properties.Type != "" && feature.Properties.Type != "place" {
		return datatypes.NodeSkeleton{}, fmt.Errorf("feature %q has type %q, expected place", feature.ID, feature.Properties.Type)
	}
	coords := feature.Geometry.Coordinates
	if feature.Geometry.Type != "Point" || len(coords) < 2 || coords[0] == nil || coords[1] == nil {
		return datatypes.NodeSkeleton{}, fmt.Errorf("place %q requires Point geometry with longitude and latitude", feature.ID)
	}
	lon, lat := *coords[0], *coords[1]
	if lon < -180 || lon > 180 || lat < -90 || lat > 90 {
		return datatypes.NodeSkeleton{}, fmt.Errorf("place %q has coordinates outside longitude or latitude bounds", feature.ID)
	}
	tags := map[string]string{"overture:id": feature.ID}
	for key, value := range map[string]string{
		"name":                      feature.Properties.Names.Primary,
		"overture:taxonomy":         feature.Properties.Taxonomy.Primary,
		"overture:basic_category":   feature.Properties.BasicCategory,
		"overture:operating_status": feature.Properties.OperatingStatus,
	} {
		if value != "" {
			tags[key] = value
		}
	}
	return datatypes.NodeSkeleton{ID: id, Lat: lat, Lon: lon, Tags: tags}, nil
}
