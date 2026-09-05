package store

import "github.com/ebuckley/overpass-go/datatypes"

// Sink is where a reader puts the elements it read: the write counterpart of
// Transaction. It sits above a backend and below every reader, so that a
// reader writes into an in-memory store or into a database with no special
// case for either.
//
// It is not a new idea. MemTransaction has had exactly these three methods
// since the first phase, and both readers of this package — LoadOSMXML and
// the snapshot — call only these three. The interface names a seam which was
// already there, and which the streaming writer of store/boltstore is the
// second implementation of.
//
// The name is Sink and not Writer because io.Writer is already in scope, and
// because a backend's writer is a thing which satisfies this interface, not
// the interface itself.
//
// # No error, on purpose
//
// A Put reports nothing. An implementation which can fail — a file-backed
// one — keeps its first fault and reports it when it closes. The precedent
// is boltstore.Tx, which keeps a decode fault and reports it at Err, for the
// same reason: the interface has nowhere to put an error, and a reader which
// checked one per element would be three checks per element for a fault
// which is the same fault every time.
type Sink interface {
	PutNode(n datatypes.NodeSkeleton)
	PutWay(w datatypes.WaySkeleton)
	PutRelation(r datatypes.RelationSkeleton)
}

var _ Sink = (*MemTransaction)(nil)
