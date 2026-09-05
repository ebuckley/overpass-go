package store

import (
	"iter"
	"math"
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

// TestWithinBboxKeepsAUsableBox pins the ordinary case: a box that is valid
// arrives as a hint, unchanged.
func TestWithinBboxKeepsAUsableBox(t *testing.T) {
	sel := WithinBbox(52.0, 13.0, 53.0, 14.0)
	if sel.Bbox == nil {
		t.Fatal("expected a hint box")
	}
	if sel.Bbox.South != 52 || sel.Bbox.West != 13 || sel.Bbox.North != 53 || sel.Bbox.East != 14 {
		t.Fatalf("got %+v, want the box it was given", *sel.Bbox)
	}
}

// TestWithinBboxRefusesWhatItCannotUse pins the whole refusal rule in one
// table. Each of these must give All(), which reads too much and is
// therefore always correct — the opposite failure, a hint that is wrong,
// loses elements silently.
func TestWithinBboxRefusesWhatItCannotUse(t *testing.T) {
	cases := []struct {
		name                     string
		south, west, north, east float64
	}{
		{"NaN", math.NaN(), 0, 1, 1},
		{"an infinity", 0, 0, math.Inf(1), 1},
		{"north below south", 10, 0, 5, 1},
		{"crossing the date line", 0, 170, 1, -170},
		{"longitude past the western border", 0, -190, 1, 0},
		{"longitude past the eastern border", 0, 0, 1, 190},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if sel := WithinBbox(c.south, c.west, c.north, c.east); sel.Bbox != nil {
				t.Fatalf("expected All(), got the box %+v", *sel.Bbox)
			}
		})
	}
}

// TestWithinBboxClampsLatitude pins the one input it corrects instead of
// refusing: an expansion near a pole overshoots, and clamping only widens.
func TestWithinBboxClampsLatitude(t *testing.T) {
	sel := WithinBbox(-95, -10, 95, 10)
	if sel.Bbox == nil {
		t.Fatal("expected a clamped box, not a refusal")
	}
	if sel.Bbox.South != -90 || sel.Bbox.North != 90 {
		t.Fatalf("got %+v, want latitudes clamped to -90/90", *sel.Bbox)
	}
}

// TestWithinBboxAcceptsAPoint pins that a box of zero extent is usable: it
// is what a single source point expanded by a radius of zero gives.
func TestWithinBboxAcceptsAPoint(t *testing.T) {
	if sel := WithinBbox(52.5, 13.4, 52.5, 13.4); sel.Bbox == nil {
		t.Fatal("expected a point to be a usable box")
	}
}

func byIDsFixture() *MemTransaction {
	m := NewMemTransaction()
	m.PutNode(datatypes.NodeSkeleton{ID: 1})
	m.PutNode(datatypes.NodeSkeleton{ID: 2})
	m.PutNode(datatypes.NodeSkeleton{ID: 3})
	m.PutWay(datatypes.WaySkeleton{ID: 10})
	m.PutWay(datatypes.WaySkeleton{ID: 11})
	m.PutRelation(datatypes.RelationSkeleton{ID: 20})
	return m
}

// TestByIDsYieldsOnlyWhatWasNamed is the reason these helpers exist: a
// backend may return more than a Selection asks for, so the helper must
// check again. A caller that forgot would publish elements the query never
// asked for.
func TestByIDsYieldsOnlyWhatWasNamed(t *testing.T) {
	txn := byIDsFixture()

	var nodes []datatypes.ObjectID
	for n := range NodesByIDs(txn, []datatypes.ObjectID{3, 1}) {
		nodes = append(nodes, n.ID)
	}
	if !slices.Equal(nodes, []datatypes.ObjectID{1, 3}) {
		t.Errorf("nodes: got %v, want [1 3]", nodes)
	}

	var ways []datatypes.ObjectID
	for w := range WaysByIDs(txn, []datatypes.ObjectID{11}) {
		ways = append(ways, w.ID)
	}
	if !slices.Equal(ways, []datatypes.ObjectID{11}) {
		t.Errorf("ways: got %v, want [11]", ways)
	}

	var rels []datatypes.ObjectID
	for r := range RelationsByIDs(txn, []datatypes.ObjectID{20, 99}) {
		rels = append(rels, r.ID)
	}
	if !slices.Equal(rels, []datatypes.ObjectID{20}) {
		t.Errorf("relations: got %v, want [20]", rels)
	}
}

// TestByIDsOverDeliveringBackend is the same assertion against a backend
// that answers every scan with the whole store, which is the widest reading
// the "may return more, never less" rule allows.
func TestByIDsOverDeliveringBackend(t *testing.T) {
	txn := overDelivering{byIDsFixture()}
	var got []datatypes.ObjectID
	for n := range NodesByIDs(txn, []datatypes.ObjectID{2}) {
		got = append(got, n.ID)
	}
	if !slices.Equal(got, []datatypes.ObjectID{2}) {
		t.Fatalf("got %v, want [2]: the helper must filter what the backend over-delivers", got)
	}
}

// TestByIDsEdgeCases pins the three inputs a caller reaches by accident.
func TestByIDsEdgeCases(t *testing.T) {
	txn := byIDsFixture()

	for range NodesByIDs(txn, nil) {
		t.Error("a nil id list must name nothing, not everything")
	}
	for range NodesByIDs(txn, []datatypes.ObjectID{}) {
		t.Error("an empty id list must name nothing")
	}
	for range NodesByIDs(nil, []datatypes.ObjectID{1}) {
		t.Error("a nil transaction must yield nothing rather than panic")
	}

	// A repeated id yields once, which is what the per-id loop these
	// helpers replaced did not do.
	var got []datatypes.ObjectID
	for n := range NodesByIDs(txn, []datatypes.ObjectID{1, 1, 1}) {
		got = append(got, n.ID)
	}
	if !slices.Equal(got, []datatypes.ObjectID{1}) {
		t.Errorf("a repeated id: got %v, want [1]", got)
	}
}

// TestByIDsStopsEarly pins that the helper passes a caller's break through
// to the backend, rather than draining the scan.
func TestByIDsStopsEarly(t *testing.T) {
	txn := byIDsFixture()
	var seen int
	for range NodesByIDs(txn, []datatypes.ObjectID{1, 2, 3}) {
		seen++
		break
	}
	if seen != 1 {
		t.Fatalf("got %d elements after one break, want 1", seen)
	}
}

// overDelivering is a Transaction that ignores every Selection and answers
// each scan with the whole store — the legal extreme of the "may return
// more" rule, and the one a bbolt backend approaches when a tile holds more
// than the query asked for.
type overDelivering struct{ *MemTransaction }

func (o overDelivering) Nodes(Selection) iter.Seq[datatypes.NodeSkeleton] {
	return o.MemTransaction.Nodes(All())
}
func (o overDelivering) Ways(Selection) iter.Seq[datatypes.WaySkeleton] {
	return o.MemTransaction.Ways(All())
}
func (o overDelivering) Relations(Selection) iter.Seq[datatypes.RelationSkeleton] {
	return o.MemTransaction.Relations(All())
}
