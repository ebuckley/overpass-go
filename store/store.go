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

import "overpass-go/datatypes"

// Transaction is the read-only data-access surface a statement's Execute
// uses to fetch elements.
type Transaction interface {
	NodeByID(id datatypes.ObjectID) (datatypes.NodeSkeleton, bool)
	WayByID(id datatypes.ObjectID) (datatypes.WaySkeleton, bool)
	RelationByID(id datatypes.ObjectID) (datatypes.RelationSkeleton, bool)
	AllNodes() []datatypes.NodeSkeleton
	AllWays() []datatypes.WaySkeleton
	AllRelations() []datatypes.RelationSkeleton
}

// MemTransaction is an in-memory Transaction: the "scratch DB" tests and
// early development substitute in place of real indexed storage.
type MemTransaction struct {
	nodes     map[datatypes.ObjectID]datatypes.NodeSkeleton
	ways      map[datatypes.ObjectID]datatypes.WaySkeleton
	relations map[datatypes.ObjectID]datatypes.RelationSkeleton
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

func (m *MemTransaction) PutNode(n datatypes.NodeSkeleton)         { m.nodes[n.ID] = n }
func (m *MemTransaction) PutWay(w datatypes.WaySkeleton)           { m.ways[w.ID] = w }
func (m *MemTransaction) PutRelation(r datatypes.RelationSkeleton) { m.relations[r.ID] = r }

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

func (m *MemTransaction) AllNodes() []datatypes.NodeSkeleton {
	result := make([]datatypes.NodeSkeleton, 0, len(m.nodes))
	for _, n := range m.nodes {
		result = append(result, n)
	}
	return result
}

func (m *MemTransaction) AllWays() []datatypes.WaySkeleton {
	result := make([]datatypes.WaySkeleton, 0, len(m.ways))
	for _, w := range m.ways {
		result = append(result, w)
	}
	return result
}

func (m *MemTransaction) AllRelations() []datatypes.RelationSkeleton {
	result := make([]datatypes.RelationSkeleton, 0, len(m.relations))
	for _, r := range m.relations {
		result = append(result, r)
	}
	return result
}
