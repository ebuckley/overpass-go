package boltstore

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

func TestDecodeNodeCoordinatesReadsPrefixWithoutAllocating(t *testing.T) {
	value := encodeNode(nil, datatypes.NodeSkeleton{
		ID:      7,
		Version: 3,
		Lat:     52.5,
		Lon:     13.4,
		User:    "a user that must not be copied",
		Tags: map[string]string{
			"name":    "a tag value that must not be copied",
			"amenity": "cafe",
		},
	})
	lat, lon, err := decodeNodeCoordinates(7, value)
	if err != nil {
		t.Fatal(err)
	}
	if lat != 52.5 || lon != 13.4 {
		t.Fatalf("coordinates (%v, %v), want (52.5, 13.4)", lat, lon)
	}
	if got := testing.AllocsPerRun(1000, func() {
		_, _, err = decodeNodeCoordinates(7, value)
	}); got != 0 {
		t.Fatalf("coordinate-only decode allocated %v objects per run, want 0", got)
	}
}

func TestDecodeNodeCoordinatesReportsTruncatedPrefix(t *testing.T) {
	if _, _, err := decodeNodeCoordinates(7, []byte{1}); err == nil {
		t.Fatal("truncated coordinate prefix decoded without an error")
	}
}
