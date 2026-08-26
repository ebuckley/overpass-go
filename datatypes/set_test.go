package datatypes

import "testing"

func TestSetSwap(t *testing.T) {
	a := NewSet()
	a.Nodes[1] = []NodeSkeleton{{ID: 10}}
	b := NewSet()
	b.Nodes[2] = []NodeSkeleton{{ID: 20}}

	a.Swap(b)

	if _, ok := a.Nodes[2]; !ok {
		t.Fatalf("expected a to hold b's contents after swap")
	}
	if _, ok := b.Nodes[1]; !ok {
		t.Fatalf("expected b to hold a's original contents after swap")
	}
}

func TestSetClear(t *testing.T) {
	s := NewSet()
	s.Nodes[1] = []NodeSkeleton{{ID: 10}}
	s.Areas[1] = []Area{{ID: 5}}

	s.Clear()

	if !s.Empty() {
		t.Fatalf("expected set to be empty after Clear")
	}
}

func TestSetEmpty(t *testing.T) {
	s := NewSet()
	if !s.Empty() {
		t.Fatalf("expected fresh set to be empty")
	}
	s.Ways[1] = []WaySkeleton{{ID: 1}}
	if s.Empty() {
		t.Fatalf("expected set with a way to be non-empty")
	}
}

func TestUnionDedupesByID(t *testing.T) {
	a := NewSet()
	a.Nodes[1] = []NodeSkeleton{{ID: 1}, {ID: 2}}
	b := NewSet()
	b.Nodes[1] = []NodeSkeleton{{ID: 2}, {ID: 3}}

	u := Union(a, b)

	if got := len(u.Nodes[1]); got != 3 {
		t.Fatalf("expected 3 deduplicated nodes, got %d: %+v", got, u.Nodes[1])
	}

	// Union must not mutate its inputs.
	if len(a.Nodes[1]) != 2 || len(b.Nodes[1]) != 2 {
		t.Fatalf("Union must not mutate its operands")
	}
}

func TestUnionAcrossDifferentIndexes(t *testing.T) {
	a := NewSet()
	a.Nodes[1] = []NodeSkeleton{{ID: 1}}
	b := NewSet()
	b.Nodes[2] = []NodeSkeleton{{ID: 2}}

	u := Union(a, b)

	if len(u.Nodes) != 2 {
		t.Fatalf("expected union to keep both indexes, got %+v", u.Nodes)
	}
}

func TestSubtractRemovesMatchingIDs(t *testing.T) {
	a := NewSet()
	a.Nodes[1] = []NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}
	b := NewSet()
	b.Nodes[1] = []NodeSkeleton{{ID: 2}}

	d := Subtract(a, b)

	if got := len(d.Nodes[1]); got != 2 {
		t.Fatalf("expected 2 remaining nodes, got %d: %+v", got, d.Nodes[1])
	}
	for _, sk := range d.Nodes[1] {
		if sk.ID == 2 {
			t.Fatalf("expected id 2 to be subtracted out")
		}
	}
}

func TestSubtractIndexWithNoCounterpartIsKept(t *testing.T) {
	a := NewSet()
	a.Nodes[1] = []NodeSkeleton{{ID: 1}}
	b := NewSet()

	d := Subtract(a, b)

	if len(d.Nodes[1]) != 1 {
		t.Fatalf("expected index with no counterpart in b to survive untouched")
	}
}

func TestTagListSetAppendsThenOverwritesInPlace(t *testing.T) {
	var l TagList
	l.Set("b", "1")
	l.Set("a", "2")
	l.Set("b", "3")

	if len(l) != 2 || l[0] != (Tag{K: "b", V: "3"}) || l[1] != (Tag{K: "a", V: "2"}) {
		t.Fatalf("expected b then a, with b overwritten in place, got %+v", l)
	}
}

func TestTagListDeleteKeepsTheRestInOrder(t *testing.T) {
	l := TagList{{K: "a", V: "1"}, {K: "b", V: "2"}, {K: "c", V: "3"}}
	l.Delete("b")
	l.Delete("absent")

	if len(l) != 2 || l[0].K != "a" || l[1].K != "c" {
		t.Fatalf("expected a then c, got %+v", l)
	}
}

func TestTagListGetAndMap(t *testing.T) {
	l := TagList{{K: "a", V: "1"}}
	if v, ok := l.Get("a"); !ok || v != "1" {
		t.Fatalf(`Get("a") = %q, %v`, v, ok)
	}
	if _, ok := l.Get("b"); ok {
		t.Fatal(`Get("b") reported present`)
	}
	if m := l.Map(); len(m) != 1 || m["a"] != "1" {
		t.Fatalf("Map() = %+v", m)
	}
	if m := TagList(nil).Map(); m != nil {
		t.Fatalf("Map() of an empty list = %+v; want nil", m)
	}
}

// A generic copy starts from a map, and the C++ reads that element's tags out
// of the database sorted by key, so the copy has to start sorted.
func TestNewTagListSortsByKey(t *testing.T) {
	l := NewTagList(map[string]string{"c": "3", "a": "1", "b": "2"})
	if len(l) != 3 || l[0].K != "a" || l[1].K != "b" || l[2].K != "c" {
		t.Fatalf("expected a, b, c, got %+v", l)
	}
	if NewTagList(nil) != nil {
		t.Fatal("expected an empty map to give a nil list")
	}
}
