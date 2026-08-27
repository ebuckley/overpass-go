// Package store is the data-access indirection every statement goes
// through instead of touching storage directly — the Go analogue of
// Request_Context forwarding to Transaction::data_index/random_index
// (spec §1.6). Transaction here is a full in-memory scan interface rather
// than the real engine's tile-indexed Block_Backend, because that indexed
// storage subsystem doesn't exist yet in this rewrite. This is still the
// intended seam: statements are written against Transaction, so swapping in
// a real indexed backend later never touches statement code, exactly as
// the spec requires of Request_Context.
//
// # The shape of a read
//
// A read is one of two things, and the C++ keeps them in two different
// files, so this interface does too:
//
//   - By id — NodeByID and friends. The C++ answers this from the `.map`
//     file, a Random_File< Id_Type, Uint32_Index > that maps an element id
//     straight to its tile. It is the hottest call in the engine: geomstore
//     makes one per node reference of every way it draws.
//   - By scan — Nodes, Ways and Relations, each returning an iter.Seq. The
//     C++ answers this from the `.bin` file through Block_Backend, whose
//     three iterators (flat, discrete, range) are the reason a scan here
//     takes a Selection.
//
// A missing element is not an error: NodeByID returns ok=false, which is the
// deleted-member case geomstore and the spatial filters already handle.
//
// # Selection, and the "may return more" rule
//
// Selection is what a caller wants, in the caller's own terms. A backend may
// return *more* than the Selection asks for — every caller filters again
// anyway — but never less. That rule is what lets MemTransaction ignore the
// whole struct and stay correct, while a tile-indexed backend reads it and
// reads fewer blocks. It also means a caller may fill a Selection in before
// any backend honors it, with no test's answer moving.
//
// What is deliberately *not* here is the C++'s Ranges< Index >
// (template_db/ranges.h): the sorted list of tile-index intervals that its
// range iterator takes. Ranges is the *encoded* form of a spatial
// restriction, and the encoding is a quadtile backend's own business —
// core/index_computations.h:1074 (calc_ranges) and :1022 (calc_parents) are
// where the C++ does it, and only four statements ever feed it (bbox-query,
// around, polygon-query, area-query), with query.cc:1074-1095 intersecting
// what they give. A backend that has a quadtile file computes the intervals
// from Selection.Bbox itself. Nothing in the seam needs to know.
//
// # Order is part of the contract
//
// A scan delivers elements in ascending id order, which under the current
// single-bucket index (datatypes.UnindexedBucket) is the (index, id) order
// the C++ guarantees. A statement that keeps first-match order is therefore
// stable across runs. Before this was stated, MemTransaction returned Go map
// order and every such statement was silently run-to-run unstable.
//
// # LoadOSMXML, and what it drops
//
// osmxml.go adds a reader for OSM interchange XML, so that a fixture the C++
// test suite generates can be loaded here and queried over identical input.
// It is not a port of anything: the C++ reads its data from an indexed
// database, and nothing in this rewrite's data model holds an element's
// `uid`, `changeset`, `visible` or `action`, so the loader drops all four.
// The first two are the same gap output's package doc records for `out meta`;
// the last two need the version history Phase 7 documented as missing.
//
// MemTransaction.Counts is also new, and exists only so that a loader's
// caller can assert it read what it expected. No statement uses it.
package store

import (
	"iter"
	"slices"

	"overpass-go/datatypes"
	"overpass-go/geometry"
)

// Selection is what a scan asks for. Its zero value is "everything".
//
// A backend may return more than a Selection asks for, but never less. See
// the package doc comment for why that rule is the load-bearing one.
type Selection struct {
	// IDs restricts the scan to these element ids. A nil slice means "any
	// id". The ids need not be sorted or unique.
	IDs []datatypes.ObjectID

	// Bbox restricts the scan to elements that could fall inside this box.
	// A nil box means "anywhere". It is a hint, not a filter: a backend is
	// free to return elements outside it, and MemTransaction always does.
	Bbox *geometry.Bbox
}

// Transaction is the read-only data-access surface a statement's Execute
// uses to fetch elements. Every scan yields in ascending id order.
type Transaction interface {
	NodeByID(id datatypes.ObjectID) (datatypes.NodeSkeleton, bool)
	WayByID(id datatypes.ObjectID) (datatypes.WaySkeleton, bool)
	RelationByID(id datatypes.ObjectID) (datatypes.RelationSkeleton, bool)
	Nodes(sel Selection) iter.Seq[datatypes.NodeSkeleton]
	Ways(sel Selection) iter.Seq[datatypes.WaySkeleton]
	Relations(sel Selection) iter.Seq[datatypes.RelationSkeleton]
}

// All is the Selection that asks for everything. It is the zero value, named
// so that a full scan reads as one at its call site.
func All() Selection { return Selection{} }

// ByIDs is the Selection of one explicit id list.
func ByIDs(ids []datatypes.ObjectID) Selection { return Selection{IDs: ids} }

// MemTransaction is an in-memory Transaction: the "scratch DB" tests and
// early development substitute in place of real indexed storage. It honors
// Selection.IDs, because doing so is free here, and ignores Selection.Bbox,
// because it has no index to answer it from.
type MemTransaction struct {
	nodes     map[datatypes.ObjectID]datatypes.NodeSkeleton
	ways      map[datatypes.ObjectID]datatypes.WaySkeleton
	relations map[datatypes.ObjectID]datatypes.RelationSkeleton

	// Sorted id lists, built on the first scan after a write and dropped by
	// the next write. The contract is ascending id order, and sorting once
	// per load beats sorting once per scan.
	nodeIDs []datatypes.ObjectID
	wayIDs  []datatypes.ObjectID
	relIDs  []datatypes.ObjectID
}

var _ Transaction = (*MemTransaction)(nil)

// NewMemTransaction returns an empty in-memory Transaction.
func NewMemTransaction() *MemTransaction {
	return &MemTransaction{
		nodes:     make(map[datatypes.ObjectID]datatypes.NodeSkeleton),
		ways:      make(map[datatypes.ObjectID]datatypes.WaySkeleton),
		relations: make(map[datatypes.ObjectID]datatypes.RelationSkeleton),
	}
}

func (m *MemTransaction) PutNode(n datatypes.NodeSkeleton) {
	m.nodes[n.ID] = n
	m.nodeIDs = nil
}

func (m *MemTransaction) PutWay(w datatypes.WaySkeleton) {
	m.ways[w.ID] = w
	m.wayIDs = nil
}

func (m *MemTransaction) PutRelation(r datatypes.RelationSkeleton) {
	m.relations[r.ID] = r
	m.relIDs = nil
}

func (m *MemTransaction) NodeByID(id datatypes.ObjectID) (datatypes.NodeSkeleton, bool) {
	n, ok := m.nodes[id]
	return n, ok
}

func (m *MemTransaction) WayByID(id datatypes.ObjectID) (datatypes.WaySkeleton, bool) {
	w, ok := m.ways[id]
	return w, ok
}

func (m *MemTransaction) RelationByID(id datatypes.ObjectID) (datatypes.RelationSkeleton, bool) {
	r, ok := m.relations[id]
	return r, ok
}

func (m *MemTransaction) Nodes(sel Selection) iter.Seq[datatypes.NodeSkeleton] {
	if m.nodeIDs == nil {
		m.nodeIDs = sortedKeys(m.nodes)
	}
	return scan(m.nodes, m.nodeIDs, sel)
}

func (m *MemTransaction) Ways(sel Selection) iter.Seq[datatypes.WaySkeleton] {
	if m.wayIDs == nil {
		m.wayIDs = sortedKeys(m.ways)
	}
	return scan(m.ways, m.wayIDs, sel)
}

func (m *MemTransaction) Relations(sel Selection) iter.Seq[datatypes.RelationSkeleton] {
	if m.relIDs == nil {
		m.relIDs = sortedKeys(m.relations)
	}
	return scan(m.relations, m.relIDs, sel)
}

// sortedKeys returns the ids of m in ascending order.
func sortedKeys[T any](m map[datatypes.ObjectID]T) []datatypes.ObjectID {
	ids := make([]datatypes.ObjectID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// scan yields the elements of m in ascending id order, walking either every
// id of the store or, when the Selection names ids, a sorted copy of those.
// Selection.Bbox is ignored: an in-memory map has no index to answer it
// from, and returning too much is allowed.
func scan[T any](m map[datatypes.ObjectID]T, all []datatypes.ObjectID, sel Selection) iter.Seq[T] {
	ids := all
	if sel.IDs != nil {
		ids = slices.Clone(sel.IDs)
		slices.Sort(ids)
		ids = slices.Compact(ids)
	}
	return func(yield func(T) bool) {
		for _, id := range ids {
			e, ok := m[id]
			if !ok {
				continue
			}
			if !yield(e) {
				return
			}
		}
	}
}
