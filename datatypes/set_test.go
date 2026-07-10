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
