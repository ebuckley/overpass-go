// Package datatypes holds the core data model shared by every statement,
// mirroring src/overpass_api/core/datatypes.h from the C++ engine.
package datatypes

import (
	"slices"

	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/geometry"
)

// Index is a coarse spatial/temporal bucket key. The C++ engine computes
// real tile indices (Uint32_Index for nodes from lat/lon, Uint31_Index
// parent tiles for ways/relations) so Block_Backend can range-scan
// efficiently. That tile-index subsystem doesn't exist yet in this rewrite
// (no indexed storage backend yet — see store.MemTransaction), so statements
// built so far deposit their results under UnindexedBucket rather than a
// real tile key. Real bucketing is added when the indexed storage layer is.
type Index uint64

// UnindexedBucket is the placeholder Index used by statements until real
// tile-index computation exists.
const UnindexedBucket Index = 0

// ObjectID is an OSM element id (node/way/relation).
type ObjectID uint64

// identifiable lets Union/Subtract work generically across node/way/relation
// skeleton types by (index,id) rather than tripling the same logic.
type identifiable interface {
	elementID() ObjectID
}

// NodeSkeleton is a node's identity, version, coordinate, tags, and metadata
// (User/Timestamp — see the doc comment on WaySkeleton's Timestamp field for
// what this simplifies away).
type NodeSkeleton struct {
	ID        ObjectID
	Version   uint32
	Lat       float64
	Lon       float64
	Tags      map[string]string
	User      string
	Timestamp int64 // Unix seconds; 0 means "unknown/unset"
}

func (s NodeSkeleton) elementID() ObjectID { return s.ID }

// RelationMember is one member reference inside a RelationSkeleton.
type RelationMember struct {
	Type string // "node" | "way" | "relation"
	Ref  ObjectID
	Role string
}

// WaySkeleton is a way's identity, version, ordered node references, tags,
// and metadata (User/Timestamp). The real engine stores full version
// history per element (OSM_Element_Metadata_Skeleton records, one per
// version, in a separate changelog/meta index) so statements like `user`'s
// criterion="touched" and `changed`'s since/until range queries can inspect
// every historical edit; this rewrite's store only ever holds one (the
// current) version per element, so User/Timestamp here reflect only "the
// current version's metadata" — see statements/user, statements/changed,
// statements/newer package docs (Phase 7) for what this simplifies away.
type WaySkeleton struct {
	ID        ObjectID
	Version   uint32
	NodeRefs  []ObjectID
	Tags      map[string]string
	User      string
	Timestamp int64 // Unix seconds; 0 means "unknown/unset"
}

func (s WaySkeleton) elementID() ObjectID { return s.ID }

// RelationSkeleton is a relation's identity, version, members, tags, and
// metadata (User/Timestamp — see WaySkeleton's Timestamp doc comment for
// what this simplifies away).
type RelationSkeleton struct {
	ID        ObjectID
	Version   uint32
	Members   []RelationMember
	Tags      map[string]string
	User      string
	Timestamp int64 // Unix seconds; 0 means "unknown/unset"
}

func (s RelationSkeleton) elementID() ObjectID { return s.ID }

// Area is an entry in the areas half of a Set. Rings is zero or more closed
// polygon rings (each a []geo.Point, first point not required to repeat
// last); a point is considered inside the area when it's inside an odd
// number of rings (a simplified even-odd multipolygon rule — see
// statements/makearea's package doc for the Phase 6 simplifications this
// implies: no true outer/inner ring role distinction, no multi-polygon
// relation support beyond what falls out of this rule incidentally).
// There is no persistent, by-id area index anywhere in this rewrite (see
// Phases 6 and 19 in PLAN.md) — an Area only ever exists as the contents of a
// named Set, produced by make-area and consumed by area-query/pivot/
// map-to-area via ordinary named-set references.
//
// It is not the only kind of area, and since Phase 19 it is not the usual
// one. A closed way is an area too, without any Area value existing: that is
// the C++'s own implicit area, which area-query and coord-query answer from
// (geo/tilewise.go, geomstore.Areas), and it is what the whole area corpus of
// the C++ suite tests.
type Area struct {
	ID    ObjectID
	Tags  map[string]string
	Rings [][]geo.Point
}

// Tag is one key/value pair of a TagList.
type Tag struct {
	K, V string
}

// TagList is the tags of a derived element, in the order they were written.
// The C++ stores them the same way and for the same reason
// (Derived_Structure::tags is a `std::vector< std::pair< std::string,
// std::string > >`, datatypes.h:274): a derived element's tags have no
// natural order, so the order the query wrote them in is the only one there
// is, and it is what the output shows. Every other element's tags come out of
// the database sorted by key and stay a map here.
//
// The operations are linear scans, as in the C++. A derived element holds a
// handful of tags, and keeping insertion order is the whole point.
type TagList []Tag

// Get returns the value under k, and whether k is present.
func (l TagList) Get(k string) (string, bool) {
	for _, t := range l {
		if t.K == k {
			return t.V, true
		}
	}
	return "", false
}

// Set writes k, in place if k is already present and appended otherwise.
func (l *TagList) Set(k, v string) {
	for i := range *l {
		if (*l)[i].K == k {
			(*l)[i].V = v
			return
		}
	}
	*l = append(*l, Tag{K: k, V: v})
}

// Delete removes k if present, and keeps the order of everything else.
func (l *TagList) Delete(k string) {
	for i := range *l {
		if (*l)[i].K == k {
			*l = append((*l)[:i], (*l)[i+1:]...)
			return
		}
	}
}

// Map returns the pairs as a map, for the readers that only ask by key. A
// later pair wins over an earlier one with the same key, which Set makes
// impossible to build in the first place.
func (l TagList) Map() map[string]string {
	if len(l) == 0 {
		return nil
	}
	m := make(map[string]string, len(l))
	for _, t := range l {
		m[t.K] = t.V
	}
	return m
}

// NewTagList returns m's pairs ordered by key, which is the order the
// database yields an ordinary element's tags in and therefore the order a
// generic copy of one starts from.
func NewTagList(m map[string]string) TagList {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	l := make(TagList, 0, len(keys))
	for _, k := range keys {
		l = append(l, Tag{K: k, V: m[k]})
	}
	return l
}

// Derived is a synthetic element produced by make/convert: a type name, an
// id, an ordered tag list, and a geometry.
//
// Geom is the one geometry this data model stores rather than computes, and
// it is Derived_Structure::get_geometry (core/datatypes.h). A node's, a way's
// or a relation's geometry is its coordinates and is derived data, so
// geomstore builds it on demand; a derived element's geometry is not derived
// from anything — it is what a `::geom=` property wrote. Its zero value is a
// Null_Geometry, which is what a derived element with no such property has.
type Derived struct {
	Type string
	ID   ObjectID
	Tags TagList
	Geom geometry.Geometry
}

// Set is the plain aggregate every statement reads and writes: six
// Index->[]<Skeleton> maps (nodes/ways/relations x current/attic) plus areas
// and deriveds. It intentionally has no behavior beyond Swap/Clear/Empty —
// statements swap whole Sets rather than copy them (Go maps make this O(1)
// already, same as the C++ std::map swap).
type Set struct {
	Nodes          map[Index][]NodeSkeleton
	Ways           map[Index][]WaySkeleton
	Relations      map[Index][]RelationSkeleton
	AtticNodes     map[Index][]NodeSkeleton
	AtticWays      map[Index][]WaySkeleton
	AtticRelations map[Index][]RelationSkeleton
	Areas          map[Index][]Area
	Deriveds       map[Index][]Derived
}

// NewSet returns an empty, ready-to-use Set.
func NewSet() *Set {
	return &Set{
		Nodes:          make(map[Index][]NodeSkeleton),
		Ways:           make(map[Index][]WaySkeleton),
		Relations:      make(map[Index][]RelationSkeleton),
		AtticNodes:     make(map[Index][]NodeSkeleton),
		AtticWays:      make(map[Index][]WaySkeleton),
		AtticRelations: make(map[Index][]RelationSkeleton),
		Areas:          make(map[Index][]Area),
		Deriveds:       make(map[Index][]Derived),
	}
}

// Swap exchanges the full contents of s and other in place.
func (s *Set) Swap(other *Set) {
	*s, *other = *other, *s
}

// FilterMap returns a new Index->[]T map containing only the elements of m
// for which keep returns true, dropping any index whose kept slice would be
// empty. This is the shared building block every id/bbox/polygon/around
// filter uses instead of hand-rolling the same map-of-slices walk per
// element type.
func FilterMap[T any](m map[Index][]T, keep func(T) bool) map[Index][]T {
	result := make(map[Index][]T, len(m))
	for idx, elems := range m {
		var kept []T
		for _, e := range elems {
			if keep(e) {
				kept = append(kept, e)
			}
		}
		if len(kept) > 0 {
			result[idx] = kept
		}
	}
	return result
}

// Clear empties s in place.
func (s *Set) Clear() {
	*s = *NewSet()
}

// Empty reports whether every container in s is empty.
func (s *Set) Empty() bool {
	return len(s.Nodes) == 0 && len(s.Ways) == 0 && len(s.Relations) == 0 &&
		len(s.AtticNodes) == 0 && len(s.AtticWays) == 0 && len(s.AtticRelations) == 0 &&
		len(s.Areas) == 0 && len(s.Deriveds) == 0
}

func unionElements[T identifiable](a, b []T) []T {
	seen := make(map[ObjectID]bool, len(a))
	result := make([]T, 0, len(a)+len(b))
	for _, el := range a {
		if !seen[el.elementID()] {
			seen[el.elementID()] = true
			result = append(result, el)
		}
	}
	for _, el := range b {
		if !seen[el.elementID()] {
			seen[el.elementID()] = true
			result = append(result, el)
		}
	}
	return result
}

func unionMaps[T identifiable](a, b map[Index][]T) map[Index][]T {
	result := make(map[Index][]T, len(a))
	for idx, el := range a {
		result[idx] = append([]T(nil), el...)
	}
	for idx, el := range b {
		if existing, ok := result[idx]; ok {
			result[idx] = unionElements(existing, el)
		} else {
			result[idx] = append([]T(nil), el...)
		}
	}
	return result
}

// Union returns a new Set containing the (index,id)-deduplicated union of a
// and b, matching the dedup semantics documented for the `union` statement.
func Union(a, b *Set) *Set {
	return &Set{
		Nodes:          unionMaps(a.Nodes, b.Nodes),
		Ways:           unionMaps(a.Ways, b.Ways),
		Relations:      unionMaps(a.Relations, b.Relations),
		AtticNodes:     unionMaps(a.AtticNodes, b.AtticNodes),
		AtticWays:      unionMaps(a.AtticWays, b.AtticWays),
		AtticRelations: unionMaps(a.AtticRelations, b.AtticRelations),
		Areas:          mergeAreas(a.Areas, b.Areas),
		Deriveds:       mergeDeriveds(a.Deriveds, b.Deriveds),
	}
}

func mergeAreas(a, b map[Index][]Area) map[Index][]Area {
	result := make(map[Index][]Area, len(a))
	for idx, v := range a {
		result[idx] = append([]Area(nil), v...)
	}
	for idx, v := range b {
		result[idx] = append(result[idx], v...)
	}
	return result
}

func mergeDeriveds(a, b map[Index][]Derived) map[Index][]Derived {
	result := make(map[Index][]Derived, len(a))
	for idx, v := range a {
		result[idx] = append([]Derived(nil), v...)
	}
	for idx, v := range b {
		result[idx] = append(result[idx], v...)
	}
	return result
}

func subtractElements[T identifiable](a, b []T) []T {
	exclude := make(map[ObjectID]bool, len(b))
	for _, el := range b {
		exclude[el.elementID()] = true
	}
	result := make([]T, 0, len(a))
	for _, el := range a {
		if !exclude[el.elementID()] {
			result = append(result, el)
		}
	}
	return result
}

func subtractMaps[T identifiable](a, b map[Index][]T) map[Index][]T {
	result := make(map[Index][]T, len(a))
	for idx, el := range a {
		if other, ok := b[idx]; ok {
			if diff := subtractElements(el, other); len(diff) > 0 {
				result[idx] = diff
			}
		} else {
			result[idx] = append([]T(nil), el...)
		}
	}
	return result
}

// Subtract returns a new Set containing every element of a whose (index,id)
// does not appear in b, matching the `difference` statement's element-level
// semantics.
func Subtract(a, b *Set) *Set {
	return &Set{
		Nodes:          subtractMaps(a.Nodes, b.Nodes),
		Ways:           subtractMaps(a.Ways, b.Ways),
		Relations:      subtractMaps(a.Relations, b.Relations),
		AtticNodes:     subtractMaps(a.AtticNodes, b.AtticNodes),
		AtticWays:      subtractMaps(a.AtticWays, b.AtticWays),
		AtticRelations: subtractMaps(a.AtticRelations, b.AtticRelations),
		Areas:          a.Areas,
		Deriveds:       a.Deriveds,
	}
}
