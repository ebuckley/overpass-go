package store

import (
	"errors"
	"iter"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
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

func TestCheckedFallbackMembershipLoopsEvery256References(t *testing.T) {
	tests := []struct {
		name string
		run  func(Transaction)
	}{
		{
			name: "ways by node",
			run: func(tx Transaction) {
				for range WaysByNode(tx, []datatypes.ObjectID{9999}) {
				}
			},
		},
		{
			name: "relations by member",
			run: func(tx Transaction) {
				for range RelationsByMember(tx, "node", []datatypes.ObjectID{9999}) {
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tx := NewMemTransaction()
			refs := make([]datatypes.ObjectID, 257)
			if tc.name == "ways by node" {
				tx.PutWay(datatypes.WaySkeleton{ID: 1, NodeRefs: refs})
			} else {
				members := make([]datatypes.RelationMember, len(refs))
				for i := range members {
					members[i] = datatypes.RelationMember{Type: "node"}
				}
				tx.PutRelation(datatypes.RelationSkeleton{ID: 1, Members: members})
			}
			checks := 0
			checked := CheckedTransaction(tx, func() {
				checks++
				if checks == 4 {
					panic("stop")
				}
			})
			defer func() {
				if recover() != "stop" {
					t.Fatal("membership fallback did not reach its bounded checkpoint")
				}
				if checks != 4 {
					t.Fatalf("checks = %d, want 4", checks)
				}
			}()
			tc.run(checked)
		})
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
