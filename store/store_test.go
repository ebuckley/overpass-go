package store

import (
	"testing"

	"overpass-go/datatypes"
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

func TestMemTransactionAllX(t *testing.T) {
	tx := NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	tx.PutWay(datatypes.WaySkeleton{ID: 3})

	if len(tx.AllNodes()) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(tx.AllNodes()))
	}
	if len(tx.AllWays()) != 1 {
		t.Fatalf("expected 1 way, got %d", len(tx.AllWays()))
	}
	if len(tx.AllRelations()) != 0 {
		t.Fatalf("expected 0 relations, got %d", len(tx.AllRelations()))
	}
}
