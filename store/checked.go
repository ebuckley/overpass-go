package store

import (
	"iter"

	"github.com/ebuckley/overpass-go/datatypes"
)

// ErrorTransaction is the optional corruption-reporting part of a read
// transaction. A checked transaction preserves it for callers that must
// inspect a backend error after execution.
type ErrorTransaction interface {
	Err() error
}

// CheckedTransaction returns a transaction that invokes check before and after
// each ID lookup and before a scan starts and yields an element. A nil check
// leaves txn unchanged. The wrapper preserves ParentIndex and ErrorTransaction
// only when txn provides them.
func CheckedTransaction(txn Transaction, check func()) Transaction {
	if txn == nil || check == nil {
		return txn
	}
	base := &checkedTransaction{txn: txn, check: check}
	parent, hasParent := txn.(ParentIndex)
	errs, hasErrors := txn.(ErrorTransaction)
	switch {
	case hasParent && hasErrors:
		return &checkedParentErrorTransaction{checkedParentTransaction: checkedParentTransaction{checkedTransaction: base, parent: parent}, errors: errs}
	case hasParent:
		return &checkedParentTransaction{checkedTransaction: base, parent: parent}
	case hasErrors:
		return &checkedErrorTransaction{checkedTransaction: base, errors: errs}
	default:
		return base
	}
}

type checkedTransaction struct {
	txn   Transaction
	check func()
}

// checkpoint is intentionally private. Store fallback helpers use it to make
// their nested membership loops cooperative without exposing a new optional
// transaction capability to callers.
func (t *checkedTransaction) checkpoint() { t.check() }

func (t *checkedTransaction) NodeByID(id datatypes.ObjectID) (datatypes.NodeSkeleton, bool) {
	t.check()
	n, ok := t.txn.NodeByID(id)
	t.check()
	return n, ok
}

func (t *checkedTransaction) WayByID(id datatypes.ObjectID) (datatypes.WaySkeleton, bool) {
	t.check()
	w, ok := t.txn.WayByID(id)
	t.check()
	return w, ok
}

func (t *checkedTransaction) RelationByID(id datatypes.ObjectID) (datatypes.RelationSkeleton, bool) {
	t.check()
	r, ok := t.txn.RelationByID(id)
	t.check()
	return r, ok
}

func (t *checkedTransaction) Nodes(sel Selection) iter.Seq[datatypes.NodeSkeleton] {
	return checkedSeq(t.txn.Nodes(sel), t.check)
}

func (t *checkedTransaction) Ways(sel Selection) iter.Seq[datatypes.WaySkeleton] {
	return checkedSeq(t.txn.Ways(sel), t.check)
}

func (t *checkedTransaction) Relations(sel Selection) iter.Seq[datatypes.RelationSkeleton] {
	return checkedSeq(t.txn.Relations(sel), t.check)
}

func checkedSeq[T any](seq iter.Seq[T], check func()) iter.Seq[T] {
	return func(yield func(T) bool) {
		check()
		for value := range seq {
			check()
			if !yield(value) {
				return
			}
		}
	}
}

type checkpointingTransaction interface {
	checkpoint()
}

// checkpointEvery checks the nested work that happens between transaction
// scan yields. An unchecked transaction deliberately remains unchanged.
func checkpointEvery(txn Transaction, iteration uint64) {
	if iteration%256 == 0 {
		if checked, ok := txn.(checkpointingTransaction); ok {
			checked.checkpoint()
		}
	}
}

type checkedParentTransaction struct {
	*checkedTransaction
	parent ParentIndex
}

func (t *checkedParentTransaction) WaysByNode(ids []datatypes.ObjectID) iter.Seq[datatypes.WaySkeleton] {
	return checkedSeq(t.parent.WaysByNode(ids), t.check)
}

func (t *checkedParentTransaction) RelationsByMember(kind string, ids []datatypes.ObjectID) iter.Seq[datatypes.RelationSkeleton] {
	return checkedSeq(t.parent.RelationsByMember(kind, ids), t.check)
}

type checkedErrorTransaction struct {
	*checkedTransaction
	errors ErrorTransaction
}

func (t *checkedErrorTransaction) Err() error { return t.errors.Err() }

type checkedParentErrorTransaction struct {
	checkedParentTransaction
	errors ErrorTransaction
}

func (t *checkedParentErrorTransaction) Err() error { return t.errors.Err() }
