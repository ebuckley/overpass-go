package statement

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
)

// QueryFilterStrategy is Query_Filter_Strategy: how a constraint prefers to
// be evaluated inside a `query`.
type QueryFilterStrategy int

const (
	IDsRequired QueryFilterStrategy = iota
	IDsUseful
	PreferRanges
)

// Ranges is a placeholder for the Ranges<Uint31_Index>/Ranges<Uint32_Index>
// range-set types; it gains real content once the first range-based
// constraint (bbox-query) is implemented.
type Ranges struct {
	Nodes []datatypes.Index
	Other []datatypes.Index
}

// QueryConstraint is the filter/criterion interface (§1.4, statement.h:52-124).
// DeliversData is the only mandatory method; everything else is opt-in and
// defaults to "not supported" via BaseConstraint, which concrete constraints
// embed and selectively override — mirroring the C++ class's non-pure
// virtuals with default bodies.
type QueryConstraint interface {
	DeliversData(rman *resource.Manager) QueryFilterStrategy

	CollectNodes(rman *resource.Manager, into *datatypes.Set, ids []datatypes.ObjectID, invertIDs bool) bool
	Collect(rman *resource.Manager, into *datatypes.Set, ids []datatypes.Index, invertIDs bool) bool
	CollectAll(rman *resource.Manager, into *datatypes.Set) bool

	GetRanges(rman *resource.Manager, ranges *Ranges) bool

	GetNodeIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool)
	GetWayIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool)
	GetRelationIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool)
	GetAreaIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool)

	GetData(stmt Statement, rman *resource.Manager, into *datatypes.Set, ranges *Ranges, invertIDs bool) bool

	// FilterCheap is the cheap prefilter that runs first (bbox/range
	// elimination); FilterExpensive is the exact filter that runs last
	// (great-circle distance, ray casting). Preserve this two-phase split —
	// collapsing to always-expensive changes the performance profile large
	// `query` statements depend on (§1.4).
	FilterCheap(rman *resource.Manager, set *datatypes.Set)
	FilterExpensive(stmt Statement, rman *resource.Manager, set *datatypes.Set)
}

// BaseConstraint gives every method above a default "not supported" body so
// a concrete constraint only needs to override what it actually implements.
type BaseConstraint struct{}

func (BaseConstraint) CollectNodes(rman *resource.Manager, into *datatypes.Set, ids []datatypes.ObjectID, invertIDs bool) bool {
	return false
}

func (BaseConstraint) Collect(rman *resource.Manager, into *datatypes.Set, ids []datatypes.Index, invertIDs bool) bool {
	return false
}

func (BaseConstraint) CollectAll(rman *resource.Manager, into *datatypes.Set) bool { return false }

func (BaseConstraint) GetRanges(rman *resource.Manager, ranges *Ranges) bool { return false }

func (BaseConstraint) GetNodeIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return nil, false
}
func (BaseConstraint) GetWayIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return nil, false
}
func (BaseConstraint) GetRelationIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return nil, false
}
func (BaseConstraint) GetAreaIDs(rman *resource.Manager) ([]datatypes.ObjectID, bool) {
	return nil, false
}

func (BaseConstraint) GetData(stmt Statement, rman *resource.Manager, into *datatypes.Set, ranges *Ranges, invertIDs bool) bool {
	return false
}

func (BaseConstraint) FilterCheap(rman *resource.Manager, set *datatypes.Set)                     {}
func (BaseConstraint) FilterExpensive(stmt Statement, rman *resource.Manager, set *datatypes.Set) {}
