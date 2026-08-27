// This file runs the store.Transaction conformance suite against
// MemTransaction, the one implementation that exists. It is in the external
// test package because storetest imports store, and a test inside package
// store could not import it back.
//
// A second backend adds a file just like this one in its own package, with
// its own Loader. Nothing else about the suite changes.
package store_test

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/store"
	"overpass-go/store/storetest"
)

func TestMemTransactionConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T,
		nodes []datatypes.NodeSkeleton,
		ways []datatypes.WaySkeleton,
		rels []datatypes.RelationSkeleton,
	) store.Transaction {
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
	})
}
