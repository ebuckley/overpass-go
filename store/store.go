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
	"math"
	"slices"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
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
	//
	// Build it with WithinBbox, which is where the rule about which boxes
	// are usable at all lives.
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

// ParentIndex is the optional half of the seam: reverse membership, which a
// backend can answer from a built index and which every other backend has to
// full-scan for.
//
// It is separate from Transaction, and optional, because it is the one
// capability that no storage *format* gives — only an index built at load
// time does. MemTransaction does not implement it and never will; a
// file-backed backend does, and turns recurse's `<`, `<<` and `w(bn)` from a
// scan of every way or every relation into a prefix seek.
//
// The same rule as everywhere else applies, and here it is the tighter half
// that matters: an implementation must yield *every* parent. Yielding a
// non-parent is allowed and the caller filters again; missing one loses an
// element silently.
//
// A caller reaches it with a type assertion, and falls back to its own scan
// when the assertion fails — see WaysByNode and RelationsByMember, which are
// that pattern written once.
type ParentIndex interface {
	// WaysByNode yields, in ascending id order, every way that references
	// one of nodeIDs.
	WaysByNode(nodeIDs []datatypes.ObjectID) iter.Seq[datatypes.WaySkeleton]

	// RelationsByMember yields, in ascending id order, every relation with
	// a member of memberType whose ref is one of refs. memberType is
	// "node", "way" or "relation".
	RelationsByMember(memberType string, refs []datatypes.ObjectID) iter.Seq[datatypes.RelationSkeleton]
}

// WaysByNode yields every way of txn that references one of nodeIDs, using
// the backend's own index when it has one and a full scan when it does not.
//
// The scan is the fallback and not the exception: MemTransaction has no such
// index, and the whole engine corpus runs through this path.
func WaysByNode(txn Transaction, nodeIDs []datatypes.ObjectID) iter.Seq[datatypes.WaySkeleton] {
	want := idSet(nodeIDs)
	return func(yield func(datatypes.WaySkeleton) bool) {
		if txn == nil || len(want) == 0 {
			return
		}
		if idx, ok := txn.(ParentIndex); ok {
			for w := range idx.WaysByNode(nodeIDs) {
				if !yield(w) {
					return
				}
			}
			return
		}
		for w := range txn.Ways(All()) {
			for i, ref := range w.NodeRefs {
				checkpointEvery(txn, uint64(i))
				if want[ref] {
					if !yield(w) {
						return
					}
					break
				}
			}
		}
	}
}

// RelationsByMember is WaysByNode for a relation's members.
func RelationsByMember(txn Transaction, memberType string, refs []datatypes.ObjectID) iter.Seq[datatypes.RelationSkeleton] {
	want := idSet(refs)
	return func(yield func(datatypes.RelationSkeleton) bool) {
		if txn == nil || len(want) == 0 {
			return
		}
		if idx, ok := txn.(ParentIndex); ok {
			for r := range idx.RelationsByMember(memberType, refs) {
				if !yield(r) {
					return
				}
			}
			return
		}
		for r := range txn.Relations(All()) {
			for i, m := range r.Members {
				checkpointEvery(txn, uint64(i))
				if m.Type == memberType && want[m.Ref] {
					if !yield(r) {
						return
					}
					break
				}
			}
		}
	}
}

// All is the Selection that asks for everything. It is the zero value, named
// so that a full scan reads as one at its call site.
func All() Selection { return Selection{} }

// ByIDs is the Selection of one explicit id list.
func ByIDs(ids []datatypes.ObjectID) Selection { return Selection{IDs: ids} }

// WithinBbox is the Selection of one bounding box, and every caller of the
// seam builds one this way. A box it cannot use is not an error: the result
// is All(), which asks for everything and is always correct.
//
// One place goes around it, and it is the right place: package storetest
// writes Selection{Bbox: ...} by hand, because it tests what a *backend*
// does with a box and not what this function permits. A rule about which
// boxes reach a backend cannot be tested through the rule itself.
//
// It refuses three kinds of box, and the reason is the same each time — a
// hint that is wrong loses elements, and losing elements is the silent
// failure this whole seam is arranged to avoid:
//
//   - A box with no numbers in it (NaN or an infinity), which no arithmetic
//     recovers from.
//   - An empty box (north below south), which a caller reaches by expanding
//     nothing at all.
//   - A box that crosses the antimeridian (east below west, the convention
//     of geometry.Bbox), or one whose longitude left the valid range because
//     a caller expanded it past the border. A quadtile backend has to cut
//     such a box in two, and no caller here needs it enough to make that
//     path a requirement. This is the cost PLAN.md names for `around`: a
//     query at the date line reads the whole store.
//
// A latitude outside the valid range is clamped rather than refused: it is
// what an expansion near a pole produces, and clamping only widens the box.
func WithinBbox(south, west, north, east float64) Selection {
	for _, v := range [4]float64{south, west, north, east} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return All()
		}
	}
	if north < south || east < west {
		return All()
	}
	if west < -180 || east > 180 {
		return All()
	}
	south = math.Max(south, -90)
	north = math.Min(north, 90)
	if north < south {
		return All()
	}
	return Selection{Bbox: &geometry.Bbox{South: south, West: west, North: north, East: east}}
}

// NodesByIDs yields exactly the named nodes, in ascending id order, from
// whatever the backend answered a Selection.IDs scan with.
//
// The second half of that sentence is why these three functions exist. A
// backend may return more than a Selection asks for, so a caller that wants
// *only* the named elements must check again — and a caller that forgets
// publishes elements the query never asked for. One id at a time through
// NodeByID has no such hazard, which is why the by-id path stays that way
// wherever the list is short; these are for the call sites that hand over a
// whole list, where one ordered walk beats a tree descent per id.
func NodesByIDs(txn Transaction, ids []datatypes.ObjectID) iter.Seq[datatypes.NodeSkeleton] {
	want := idSet(ids)
	return func(yield func(datatypes.NodeSkeleton) bool) {
		if txn == nil || len(want) == 0 {
			return
		}
		for n := range txn.Nodes(ByIDs(ids)) {
			if want[n.ID] && !yield(n) {
				return
			}
		}
	}
}

// WaysByIDs is NodesByIDs for ways.
func WaysByIDs(txn Transaction, ids []datatypes.ObjectID) iter.Seq[datatypes.WaySkeleton] {
	want := idSet(ids)
	return func(yield func(datatypes.WaySkeleton) bool) {
		if txn == nil || len(want) == 0 {
			return
		}
		for w := range txn.Ways(ByIDs(ids)) {
			if want[w.ID] && !yield(w) {
				return
			}
		}
	}
}

// RelationsByIDs is NodesByIDs for relations.
func RelationsByIDs(txn Transaction, ids []datatypes.ObjectID) iter.Seq[datatypes.RelationSkeleton] {
	want := idSet(ids)
	return func(yield func(datatypes.RelationSkeleton) bool) {
		if txn == nil || len(want) == 0 {
			return
		}
		for r := range txn.Relations(ByIDs(ids)) {
			if want[r.ID] && !yield(r) {
				return
			}
		}
	}
}

func idSet(ids []datatypes.ObjectID) map[datatypes.ObjectID]bool {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[datatypes.ObjectID]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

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
