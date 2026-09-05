package store

import (
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
)

func TestMemTransactionRoundTrip(t *testing.T) {
	tx := NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 10, Lon: 20})
	tx.PutWay(datatypes.WaySkeleton{ID: 2, NodeRefs: []datatypes.ObjectID{1}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 3})

	if n, ok := tx.NodeByID(1); !ok || n.Lat != 10 || n.Lon != 20 {
		t.Fatalf("expected node 1 to round-trip, got %+v ok=%v", n, ok)
	}
	if _, ok := tx.NodeByID(999); ok {
		t.Fatalf("expected unknown node id to miss")
	}
	if w, ok := tx.WayByID(2); !ok || len(w.NodeRefs) != 1 {
		t.Fatalf("expected way 2 to round-trip, got %+v ok=%v", w, ok)
	}
	if _, ok := tx.RelationByID(3); !ok {
		t.Fatalf("expected relation 3 to round-trip")
	}
}

func TestMemTransactionScanCounts(t *testing.T) {
	tx := NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	tx.PutWay(datatypes.WaySkeleton{ID: 3})

	if n := len(slices.Collect(tx.Nodes(All()))); n != 2 {
		t.Fatalf("expected 2 nodes, got %d", n)
	}
	if n := len(slices.Collect(tx.Ways(All()))); n != 1 {
		t.Fatalf("expected 1 way, got %d", n)
	}
	if n := len(slices.Collect(tx.Relations(All()))); n != 0 {
		t.Fatalf("expected 0 relations, got %d", n)
	}
}

// TestMemTransactionSortedCacheIsInvalidated pins the one piece of state the
// scan keeps: a write after a scan must be visible to the next scan, and must
// be visible in its sorted place and not appended at the end.
func TestMemTransactionSortedCacheIsInvalidated(t *testing.T) {
	tx := NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 3})
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	if n := len(slices.Collect(tx.Nodes(All()))); n != 2 {
		t.Fatalf("expected 2 nodes before the second write, got %d", n)
	}

	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	var ids []datatypes.ObjectID
	for n := range tx.Nodes(All()) {
		ids = append(ids, n.ID)
	}
	if !slices.Equal(ids, []datatypes.ObjectID{1, 2, 3}) {
		t.Fatalf("expected [1 2 3] after the late write, got %v", ids)
	}
}
