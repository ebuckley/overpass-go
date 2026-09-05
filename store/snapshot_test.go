package store

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

// filled is the store every snapshot case round-trips: one element of each
// type, with every field the format carries set to something non-zero, and a
// second node with no tags at all (the nil-map case Load and LoadOSMXML must
// agree on).
func filled() *MemTransaction {
	m := NewMemTransaction()
	m.PutNode(datatypes.NodeSkeleton{ID: 7, Version: 3, Lat: 51.5, Lon: -0.1,
		Tags: map[string]string{"amenity": "café", "name": "The Pub"},
		User: "someone", Timestamp: 1500000000})
	m.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: -10.5, Lon: -15.25})
	m.PutWay(datatypes.WaySkeleton{ID: 10, Version: 2,
		NodeRefs: []datatypes.ObjectID{2, 7}, Tags: map[string]string{"highway": "track"},
		User: "mapper", Timestamp: 1400000000})
	m.PutRelation(datatypes.RelationSkeleton{ID: 5, Version: 1,
		Members: []datatypes.RelationMember{
			{Type: "node", Ref: 7, Role: "one"},
			{Type: "way", Ref: 10, Role: ""},
		},
		Tags: map[string]string{"type": "route"}})
	return m
}

func saveLoad(t *testing.T, m *MemTransaction, osmBase string) (*MemTransaction, string) {
	t.Helper()
	var buf bytes.Buffer
	if err := Save(&buf, m, osmBase); err != nil {
		t.Fatalf("Save: %v", err)
	}
	back, base, err := Load(&buf)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return back, base
}

func TestSnapshotRoundTrip(t *testing.T) {
	back, base := saveLoad(t, filled(), "2017-07-14T02:40:00Z")

	if base != "2017-07-14T02:40:00Z" {
		t.Errorf("osm_base: got %q", base)
	}
	if n, w, r := back.Counts(); n != 2 || w != 1 || r != 1 {
		t.Fatalf("counts: got %d/%d/%d, want 2/1/1", n, w, r)
	}

	n, ok := back.NodeByID(7)
	if !ok {
		t.Fatal("node 7 missing")
	}
	want := datatypes.NodeSkeleton{ID: 7, Version: 3, Lat: 51.5, Lon: -0.1,
		Tags: map[string]string{"amenity": "café", "name": "The Pub"},
		User: "someone", Timestamp: 1500000000}
	if n.ID != want.ID || n.Version != want.Version || n.Lat != want.Lat || n.Lon != want.Lon ||
		n.User != want.User || n.Timestamp != want.Timestamp || len(n.Tags) != 2 ||
		n.Tags["amenity"] != "café" || n.Tags["name"] != "The Pub" {
		t.Errorf("node 7: got %+v, want %+v", n, want)
	}

	w, ok := back.WayByID(10)
	if !ok {
		t.Fatal("way 10 missing")
	}
	if !slices.Equal(w.NodeRefs, []datatypes.ObjectID{2, 7}) || w.Version != 2 ||
		w.User != "mapper" || w.Timestamp != 1400000000 || w.Tags["highway"] != "track" {
		t.Errorf("way 10: got %+v", w)
	}

	r, ok := back.RelationByID(5)
	if !ok {
		t.Fatal("relation 5 missing")
	}
	if !slices.Equal(r.Members, []datatypes.RelationMember{
		{Type: "node", Ref: 7, Role: "one"},
		{Type: "way", Ref: 10, Role: ""},
	}) {
		t.Errorf("relation 5 members: got %+v", r.Members)
	}
	if r.Tags["type"] != "route" {
		t.Errorf("relation 5 tags: got %v", r.Tags)
	}
}

// TestSnapshotEmptyTagsAreNil pins the agreement with LoadOSMXML: an element
// with no tags has a nil map, not an empty one, so that a snapshot and the
// XML it came from produce stores that compare equal.
func TestSnapshotEmptyTagsAreNil(t *testing.T) {
	back, _ := saveLoad(t, filled(), "")
	n, _ := back.NodeByID(2)
	if n.Tags != nil {
		t.Errorf("expected nil tags, got %v", n.Tags)
	}
	r, _ := back.RelationByID(5)
	if r.Members[1].Role != "" {
		t.Errorf("an empty role must stay empty, got %q", r.Members[1].Role)
	}
}

func TestSnapshotEmptyStore(t *testing.T) {
	back, base := saveLoad(t, NewMemTransaction(), "")
	if n, w, r := back.Counts(); n != 0 || w != 0 || r != 0 {
		t.Fatalf("counts: got %d/%d/%d, want 0/0/0", n, w, r)
	}
	if base != "" {
		t.Errorf("osm_base: got %q, want empty", base)
	}
}

// TestSnapshotIsDeterministic is the reason snapTags sorts: two saves of one
// store must give identical bytes, or a snapshot could never be compared
// against itself or cached by its own checksum.
func TestSnapshotIsDeterministic(t *testing.T) {
	m := filled()
	var first, second bytes.Buffer
	if err := Save(&first, m, "stamp"); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := Save(&second, m, "stamp"); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatalf("two saves of one store differ: %d and %d bytes", first.Len(), second.Len())
	}
}

// TestSnapshotFromOSMXMLMatches is the whole point of the format: the store a
// snapshot rebuilds must answer every query the store the XML built answers.
func TestSnapshotFromOSMXMLMatches(t *testing.T) {
	fromXML, err := LoadOSMXML(strings.NewReader(sampleOSM))
	if err != nil {
		t.Fatalf("LoadOSMXML: %v", err)
	}
	back, _ := saveLoad(t, fromXML, "")

	wantNodes := slices.Collect(fromXML.Nodes(All()))
	gotNodes := slices.Collect(back.Nodes(All()))
	if len(wantNodes) != len(gotNodes) {
		t.Fatalf("nodes: got %d, want %d", len(gotNodes), len(wantNodes))
	}
	for i := range wantNodes {
		if gotNodes[i].ID != wantNodes[i].ID || gotNodes[i].Lat != wantNodes[i].Lat ||
			gotNodes[i].Lon != wantNodes[i].Lon || len(gotNodes[i].Tags) != len(wantNodes[i].Tags) {
			t.Errorf("node %d: got %+v, want %+v", i, gotNodes[i], wantNodes[i])
		}
	}
	if w, ok := back.WayByID(10); !ok || !slices.Equal(w.NodeRefs, []datatypes.ObjectID{2, 1}) {
		t.Errorf("way 10: got %+v ok=%v, want refs [2 1]", w, ok)
	}
}

func TestSnapshotRejectsForeignData(t *testing.T) {
	if _, _, err := Load(strings.NewReader("not a snapshot at all")); err == nil {
		t.Fatal("expected an error from a file that is not a snapshot")
	}
}

// TestSnapshotRejectsTruncation is the failure this format meets first, and
// the one that would otherwise load quietly as a smaller extract.
func TestSnapshotRejectsTruncation(t *testing.T) {
	var buf bytes.Buffer
	if err := Save(&buf, filled(), ""); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cut := buf.Bytes()[:buf.Len()-20]
	if _, _, err := Load(bytes.NewReader(cut)); err == nil {
		t.Fatal("expected an error from a truncated snapshot")
	}
}
