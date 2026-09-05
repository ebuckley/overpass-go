// This file runs the store.Transaction conformance suite against
// MemTransaction, the one implementation that exists. It is in the external
// test package because storetest imports store, and a test inside package
// store could not import it back.
//
// A second backend adds a file just like this one in its own package, with
// its own Loader. Nothing else about the suite changes.
package store_test

import (
	"bytes"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/storetest"
)

// loadMem is the Loader of MemTransaction, and the first half of the
// snapshot's Loader too.
func loadMem(nodes []datatypes.NodeSkeleton, ways []datatypes.WaySkeleton, rels []datatypes.RelationSkeleton) *store.MemTransaction {
	txn := store.NewMemTransaction()
	for _, n := range nodes {
		txn.PutNode(n)
	}
	for _, w := range ways {
		txn.PutWay(w)
	}
	for _, r := range rels {
		txn.PutRelation(r)
	}
	return txn
}

func TestMemTransactionConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T,
		nodes []datatypes.NodeSkeleton,
		ways []datatypes.WaySkeleton,
		rels []datatypes.RelationSkeleton,
	) store.Transaction {
		return loadMem(nodes, ways, rels)
	})
}

// TestSnapshotConformance runs the same suite against a store that came back
// from a Save/Load round trip. A snapshot is not a backend — it rebuilds a
// MemTransaction — so this cannot fail on its own; it fails when the format
// loses something, which is the check a field-by-field comparison of one
// fixture does not give.
func TestSnapshotConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T,
		nodes []datatypes.NodeSkeleton,
		ways []datatypes.WaySkeleton,
		rels []datatypes.RelationSkeleton,
	) store.Transaction {
		var buf bytes.Buffer
		if err := store.Save(&buf, loadMem(nodes, ways, rels), ""); err != nil {
			t.Fatalf("Save: %v", err)
		}
		back, _, err := store.Load(&buf)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		return back
	})
}
