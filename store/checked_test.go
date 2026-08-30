package store

import (
	"errors"
	"iter"
	"testing"

	"overpass-go/datatypes"
)

type indexedErrorTransaction struct{ *MemTransaction }

func (t indexedErrorTransaction) WaysByNode([]datatypes.ObjectID) iter.Seq[datatypes.WaySkeleton] {
	return func(yield func(datatypes.WaySkeleton) bool) { yield(datatypes.WaySkeleton{ID: 9}) }
}
func (t indexedErrorTransaction) RelationsByMember(string, []datatypes.ObjectID) iter.Seq[datatypes.RelationSkeleton] {
	return func(yield func(datatypes.RelationSkeleton) bool) { yield(datatypes.RelationSkeleton{ID: 8}) }
}
func (t indexedErrorTransaction) Err() error { return errors.New("corrupt") }

func TestCheckedTransactionChecksLookupsAndScans(t *testing.T) {
	tx := NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	checks := 0
	checked := CheckedTransaction(tx, func() { checks++ })
	checked.NodeByID(1)
	if checks != 2 {
		t.Fatalf("lookup checks = %d, want 2", checks)
	}
	for range checked.Nodes(All()) {
	}
	// One checkpoint starts the scan; one accompanies each yielded element.
	if checks != 5 {
		t.Fatalf("scan checks = %d, want 5", checks)
	}
}

func TestCheckedTransactionPreservesOptionalCapabilities(t *testing.T) {
	tx := indexedErrorTransaction{NewMemTransaction()}
	checked := CheckedTransaction(tx, func() {})
	index, ok := checked.(ParentIndex)
	if !ok {
		t.Fatal("checked indexed transaction lost ParentIndex")
	}
	for got := range index.WaysByNode([]datatypes.ObjectID{1}) {
		if got.ID != 9 {
			t.Fatalf("parent index result = %d, want 9", got.ID)
		}
	}
	errTxn, ok := checked.(ErrorTransaction)
	if !ok || errTxn.Err() == nil {
		t.Fatal("checked error transaction lost Err")
	}
	if _, ok := CheckedTransaction(NewMemTransaction(), func() {}).(ParentIndex); ok {
		t.Fatal("checked unindexed transaction acquired ParentIndex")
	}
}
