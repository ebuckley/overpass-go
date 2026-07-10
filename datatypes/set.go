// Package datatypes holds the core data model shared by every statement,
// mirroring src/overpass_api/core/datatypes.h from the C++ engine.
package datatypes

// Index is a coarse spatial/temporal bucket key. The C++ engine distinguishes
// Uint31_Index (ways/relations) from Uint32_Index (nodes); that split is
// deferred until the data-access layer needs it.
type Index uint64

// ObjectID is an OSM element id (node/way/relation).
type ObjectID uint64

// Skeleton is the minimal identity+version record for a node/way/relation.
// Tags and geometry are attached by later phases as the corresponding
// statements are implemented.
type Skeleton struct {
	ID      ObjectID
	Version uint32
}

// Area is an entry in the areas half of a Set.
type Area struct {
	ID ObjectID
}

// Derived is a synthetic element produced by make/convert.
type Derived struct {
	Type string
	ID   ObjectID
}

// Set is the plain aggregate every statement reads and writes: six
// Index->[]Skeleton maps (nodes/ways/relations x current/attic) plus areas
// and deriveds. It intentionally has no behavior beyond Swap/Clear/Empty —
// statements swap whole Sets rather than copy them (Go maps make this O(1)
// already, same as the C++ std::map swap).
type Set struct {
	Nodes          map[Index][]Skeleton
	Ways           map[Index][]Skeleton
	Relations      map[Index][]Skeleton
	AtticNodes     map[Index][]Skeleton
	AtticWays      map[Index][]Skeleton
	AtticRelations map[Index][]Skeleton
	Areas          map[Index][]Area
	Deriveds       map[Index][]Derived
}

// NewSet returns an empty, ready-to-use Set.
func NewSet() *Set {
	return &Set{
		Nodes:          make(map[Index][]Skeleton),
		Ways:           make(map[Index][]Skeleton),
		Relations:      make(map[Index][]Skeleton),
		AtticNodes:     make(map[Index][]Skeleton),
		AtticWays:      make(map[Index][]Skeleton),
		AtticRelations: make(map[Index][]Skeleton),
		Areas:          make(map[Index][]Area),
		Deriveds:       make(map[Index][]Derived),
	}
}

// Swap exchanges the full contents of s and other in place.
func (s *Set) Swap(other *Set) {
	*s, *other = *other, *s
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

func unionSkeletons(a, b []Skeleton) []Skeleton {
	seen := make(map[ObjectID]bool, len(a))
	result := make([]Skeleton, 0, len(a)+len(b))
	for _, sk := range a {
		if !seen[sk.ID] {
			seen[sk.ID] = true
			result = append(result, sk)
		}
	}
	for _, sk := range b {
		if !seen[sk.ID] {
			seen[sk.ID] = true
			result = append(result, sk)
		}
	}
	return result
}

func unionSkeletonMaps(a, b map[Index][]Skeleton) map[Index][]Skeleton {
	result := make(map[Index][]Skeleton, len(a))
	for idx, sk := range a {
		result[idx] = append([]Skeleton(nil), sk...)
	}
	for idx, sk := range b {
		if existing, ok := result[idx]; ok {
			result[idx] = unionSkeletons(existing, sk)
		} else {
			result[idx] = append([]Skeleton(nil), sk...)
		}
	}
	return result
}

// Union returns a new Set containing the (index,id)-deduplicated union of a
// and b, matching the dedup semantics documented for the `union` statement.
func Union(a, b *Set) *Set {
	return &Set{
		Nodes:          unionSkeletonMaps(a.Nodes, b.Nodes),
		Ways:           unionSkeletonMaps(a.Ways, b.Ways),
		Relations:      unionSkeletonMaps(a.Relations, b.Relations),
		AtticNodes:     unionSkeletonMaps(a.AtticNodes, b.AtticNodes),
		AtticWays:      unionSkeletonMaps(a.AtticWays, b.AtticWays),
		AtticRelations: unionSkeletonMaps(a.AtticRelations, b.AtticRelations),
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

func subtractSkeletons(a, b []Skeleton) []Skeleton {
	exclude := make(map[ObjectID]bool, len(b))
	for _, sk := range b {
		exclude[sk.ID] = true
	}
	result := make([]Skeleton, 0, len(a))
	for _, sk := range a {
		if !exclude[sk.ID] {
			result = append(result, sk)
		}
	}
	return result
}

func subtractSkeletonMaps(a, b map[Index][]Skeleton) map[Index][]Skeleton {
	result := make(map[Index][]Skeleton, len(a))
	for idx, sk := range a {
		if other, ok := b[idx]; ok {
			if diff := subtractSkeletons(sk, other); len(diff) > 0 {
				result[idx] = diff
			}
		} else {
			result[idx] = append([]Skeleton(nil), sk...)
		}
	}
	return result
}

// Subtract returns a new Set containing every element of a whose (index,id)
// does not appear in b, matching the `difference` statement's element-level
// semantics.
func Subtract(a, b *Set) *Set {
	return &Set{
		Nodes:          subtractSkeletonMaps(a.Nodes, b.Nodes),
		Ways:           subtractSkeletonMaps(a.Ways, b.Ways),
		Relations:      subtractSkeletonMaps(a.Relations, b.Relations),
		AtticNodes:     subtractSkeletonMaps(a.AtticNodes, b.AtticNodes),
		AtticWays:      subtractSkeletonMaps(a.AtticWays, b.AtticWays),
		AtticRelations: subtractSkeletonMaps(a.AtticRelations, b.AtticRelations),
		Areas:          a.Areas,
		Deriveds:       a.Deriveds,
	}
}
