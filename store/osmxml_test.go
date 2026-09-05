package store

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

const sampleOSM = `<?xml version="1.0" encoding="UTF-8"?>
<osm>
  <node id="1" lat="51.0125000" lon="7.0125000">
    <tag k="node_key" v="node_few"/>
    <tag k="amenity" v="caf&#233;"/>
  </node>
  <node id="2" lat="-10.5000000" lon="-15.2500000" version="3"
        timestamp="2017-07-14T02:40:00Z" user="someone" uid="42" changeset="7"/>
  <way id="10">
    <nd ref="2"/>
    <nd ref="1"/>
    <tag k="highway" v="track"/>
  </way>
  <relation id="5">
    <member type="node" ref="1" role="one"/>
    <member type="way" ref="10" role=""/>
    <tag k="type" v="route"/>
  </relation>
</osm>`

func load(t *testing.T, src string) *MemTransaction {
	t.Helper()
	tx, err := LoadOSMXML(strings.NewReader(src))
	if err != nil {
		t.Fatalf("LoadOSMXML: %v", err)
	}
	return tx
}

func TestLoadOSMXMLCounts(t *testing.T) {
	nodes, ways, relations := load(t, sampleOSM).Counts()
	if nodes != 2 || ways != 1 || relations != 1 {
		t.Fatalf("got %d/%d/%d, want 2/1/1", nodes, ways, relations)
	}
}

func TestLoadOSMXMLNode(t *testing.T) {
	n, ok := load(t, sampleOSM).NodeByID(1)
	if !ok {
		t.Fatal("node 1 missing")
	}
	if n.Lat != 51.0125 || n.Lon != 7.0125 {
		t.Errorf("coordinates: got %v/%v", n.Lat, n.Lon)
	}
	if n.Tags["node_key"] != "node_few" {
		t.Errorf("tags: got %v", n.Tags)
	}
	// A character reference must be decoded, or a tag value would be
	// compared against its escaped form everywhere downstream.
	if n.Tags["amenity"] != "café" {
		t.Errorf("expected the character reference to be decoded, got %q", n.Tags["amenity"])
	}
}

func TestLoadOSMXMLNegativeCoordinates(t *testing.T) {
	n, _ := load(t, sampleOSM).NodeByID(2)
	if n.Lat != -10.5 || n.Lon != -15.25 {
		t.Errorf("got %v/%v, want -10.5/-15.25", n.Lat, n.Lon)
	}
}

func TestLoadOSMXMLMetadata(t *testing.T) {
	n, _ := load(t, sampleOSM).NodeByID(2)
	if n.Version != 3 || n.User != "someone" {
		t.Errorf("got version %d, user %q", n.Version, n.User)
	}
	if n.Timestamp != 1500000000 {
		t.Errorf("timestamp: got %d, want 1500000000", n.Timestamp)
	}
}

// TestLoadOSMXMLLeavesMetadataUnsetWhenAbsent pins that a file without
// metadata — which is what generate_test_file produces, and what the golden
// fixtures were computed from — yields elements that print no metadata.
func TestLoadOSMXMLLeavesMetadataUnsetWhenAbsent(t *testing.T) {
	n, _ := load(t, sampleOSM).NodeByID(1)
	if n.Version != 0 || n.Timestamp != 0 || n.User != "" {
		t.Errorf("expected unset metadata, got %+v", n)
	}
}

// TestLoadOSMXMLWayNodeRefOrder pins that a way's node references keep their
// document order: they describe a path.
func TestLoadOSMXMLWayNodeRefOrder(t *testing.T) {
	w, ok := load(t, sampleOSM).WayByID(10)
	if !ok {
		t.Fatal("way 10 missing")
	}
	want := []datatypes.ObjectID{2, 1}
	if len(w.NodeRefs) != len(want) || w.NodeRefs[0] != want[0] || w.NodeRefs[1] != want[1] {
		t.Errorf("got %v, want %v", w.NodeRefs, want)
	}
	if w.Tags["highway"] != "track" {
		t.Errorf("tags: got %v", w.Tags)
	}
}

func TestLoadOSMXMLRelationMembers(t *testing.T) {
	r, ok := load(t, sampleOSM).RelationByID(5)
	if !ok {
		t.Fatal("relation 5 missing")
	}
	if len(r.Members) != 2 {
		t.Fatalf("got %d members, want 2", len(r.Members))
	}
	if r.Members[0] != (datatypes.RelationMember{Type: "node", Ref: 1, Role: "one"}) {
		t.Errorf("first member: %+v", r.Members[0])
	}
	// An empty role is a real role, not a missing one.
	if r.Members[1] != (datatypes.RelationMember{Type: "way", Ref: 10, Role: ""}) {
		t.Errorf("second member: %+v", r.Members[1])
	}
}

func TestLoadOSMXMLEmptyDocument(t *testing.T) {
	nodes, ways, relations := load(t, `<osm></osm>`).Counts()
	if nodes != 0 || ways != 0 || relations != 0 {
		t.Fatalf("got %d/%d/%d, want all zero", nodes, ways, relations)
	}
}

func TestLoadOSMXMLMalformedInputIsAnError(t *testing.T) {
	if _, err := LoadOSMXML(strings.NewReader(`<osm><node id="1"`)); err == nil {
		t.Fatal("expected an error for truncated input")
	}
}
