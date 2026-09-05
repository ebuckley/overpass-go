// Package makearea ports Make_Area_Statement (make_area.cc/make_area.h):
// builds a single Area out of the ways in a named set, chaining them into
// one closed ring. See PLAN.md Phase 6 for the top-level design decision
// this whole phase rests on: there is no persistent, by-id area database in
// this rewrite — an Area produced here only ever exists as an entry of the
// named `into` Set, exactly like nodes/ways/relations.
//
// Documented simplifications (deliberate, not accidental):
//
//   - Ring construction is a from-scratch, deliberately simple single-ring
//     chaining algorithm, not a port of make_area.cc's tile-indexed
//     Area_Block/segment-splitting machinery (the constructor at the top of
//     that file and its comment — "assumes ways can be concatenated such
//     that they form only closed ways" — is what's actually ported; the
//     Area_Block-building machinery in the middle of the file is not). It
//     greedily extends a single chain from one end only (no branching, no
//     multipolygon, no self-intersection handling); see buildRing's doc
//     comment for the exact termination rules. A way that can't be chained
//     into a closed ring, or that references a node id the current
//     Transaction can't resolve, is NOT a hard error: it mirrors the C++
//     engine's own non-fatal runtime_remark-then-empty-area quirk for
//     analogous odd-parity/missing-node situations — Execute calls
//     rman.Errors().RuntimeRemark and produces an Area with a nil Rings
//     slice rather than panicking or recording a static/hard error.
//   - The id-offset convention used when a `pivot` element is a way or
//     relation (way.ID+2_400_000_000, relation.ID+3_600_000_000) matches the
//     real engine and is shared with statements/pivot and
//     statements/maptoarea, which decode it back. The real engine also has a
//     third, node-pivot id convention for when the pivot element is a node —
//     this rewrite does NOT replicate it: a node pivot (or no pivot element
//     found at all) falls back to rman.DispenseDerivedID() instead. This
//     mirrors the same documented gap in statements/pivot (which likewise
//     doesn't decode a node-pivot id range) and statements/maptoarea (which
//     never produces one).
//   - `return-area="no"` in the real engine still commits the area to the
//     persistent area database for later `ref`-based lookup while omitting
//     it from the immediate result set. Since this rewrite has no persistent
//     area database at all, there's nothing to commit to — here,
//     `return-area="no"` simply means "publish an empty `into` Set," full
//     stop.
package makearea

import (
	"fmt"
	"slices"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("make-area", New)
}

// Statement is the Go port of Make_Area_Statement.
type Statement struct {
	statement.Base
	from, into, pivot string
	returnArea        bool
}

// New constructs a make-area statement. Bad attributes are recorded as
// static errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"from": "_", "into": "_", "pivot": "", "return-area": "yes"}
	statement.EvalAttributesArray("make-area", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"], pivot: full["pivot"], returnArea: true}
	s.Init(lineNumber, gs.Errors, s)

	switch full["return-area"] {
	case "yes":
		s.returnArea = true
	case "no":
		s.returnArea = false
	default:
		gs.Errors.AddStaticError(`For the attribute "return-area" of the element "make-area" the only allowed values are "yes" or "no", default is "yes".`)
	}

	return s
}

func (s *Statement) Name() string       { return "make-area" }
func (s *Statement) ResultName() string { return s.into }

// Execute builds one Area from s.from's ways (see buildRing), assigns it an
// id/tags derived from s.pivot (see pivotElement/firstPivotElement), and
// publishes it under s.into — unless return-area="no", in which case an
// empty Set is published instead (see package doc comment).
func (s *Statement) Execute(rman *resource.Manager) {
	base := rman.GetSet(s.from)

	var ways []datatypes.WaySkeleton
	if base != nil {
		ways = flattenWays(base.Ways)
	}
	var rings [][]geo.Point
	if ring := buildRing(rman, ways); ring != nil {
		rings = [][]geo.Point{ring}
	}

	var tags map[string]string
	var id datatypes.ObjectID
	idAssigned := false

	if s.pivot != "" {
		if pivotSet := rman.GetSet(s.pivot); pivotSet != nil {
			if elem, ok := firstPivotElement(pivotSet); ok {
				tags = elem.tags
				switch elem.kind {
				case pivotWayKind:
					id = elem.id + 2_400_000_000
					idAssigned = true
				case pivotRelationKind:
					id = elem.id + 3_600_000_000
					idAssigned = true
				case pivotNodeKind:
					// No node-pivot id convention here; see package doc.
				}
			}
		}
	}
	if !idAssigned {
		id = rman.DispenseDerivedID()
	}

	result := datatypes.Area{ID: id, Tags: tags, Rings: rings}

	into := datatypes.NewSet()
	if s.returnArea {
		into.Areas[datatypes.UnindexedBucket] = []datatypes.Area{result}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, 1)
}

// flattenWays collects every way across every index of m, in sorted-index
// order (for reproducibility — matters for buildRing's deterministic choice
// of which way starts the chain).
func flattenWays(m map[datatypes.Index][]datatypes.WaySkeleton) []datatypes.WaySkeleton {
	indices := make([]datatypes.Index, 0, len(m))
	for idx := range m {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	var result []datatypes.WaySkeleton
	for _, idx := range indices {
		result = append(result, m[idx]...)
	}
	return result
}

// buildRing attempts to chain ways into a single closed ring of resolved
// lat/lon points. It starts the chain with ways[0]'s node-ref sequence, then
// repeatedly looks for an unused way whose first or last node ref matches
// the chain's current open end (the chain's last node id) and appends it
// (reversed first, if it matched via its last node), dropping the duplicated
// shared node. This continues until either the chain closes (first node id
// == last node id) or no unused way can be attached. Deliberately no
// prepending at the chain's start end, no branching/multipolygon support,
// and no handling of self-intersecting topologies — see package doc comment.
//
// On success, the closing duplicate node is dropped and every remaining node
// id is resolved to a geo.Point via rman.Transaction().NodeByID. On any
// failure — the ring can't close, or a node id can't be resolved — this
// records a rman.Errors().RuntimeRemark and returns nil (an empty ring),
// mirroring the C++ engine's own non-fatal quirk for these situations rather
// than a hard/static error. len(ways) == 0 is treated as the vacuous case
// (nil rings, no ways to chain) without a remark, matching how a nil `from`
// Set is already treated as empty by Execute.
func buildRing(rman *resource.Manager, ways []datatypes.WaySkeleton) []geo.Point {
	if len(ways) == 0 {
		return nil
	}

	used := make([]bool, len(ways))
	chain := append([]datatypes.ObjectID(nil), ways[0].NodeRefs...)
	used[0] = true
	remaining := len(ways) - 1
	var steps uint64

	for remaining > 0 && (len(chain) == 0 || chain[0] != chain[len(chain)-1]) {
		if len(chain) == 0 {
			break
		}
		openEnd := chain[len(chain)-1]
		attached := false
		for i, w := range ways {
			rman.HealthCheckEvery(steps)
			steps++
			if used[i] || len(w.NodeRefs) == 0 {
				continue
			}
			if w.NodeRefs[0] == openEnd {
				chain = append(chain, w.NodeRefs[1:]...)
				used[i] = true
				attached, remaining = true, remaining-1
				break
			}
			if w.NodeRefs[len(w.NodeRefs)-1] == openEnd {
				reversed := reverseIDs(w.NodeRefs)
				chain = append(chain, reversed[1:]...)
				used[i] = true
				attached, remaining = true, remaining-1
				break
			}
		}
		if !attached {
			break
		}
	}

	if len(chain) < 2 || chain[0] != chain[len(chain)-1] {
		rman.Errors().RuntimeRemark("make-area: ways could not be chained into a closed ring; producing an area with no rings.")
		return nil
	}
	if remaining > 0 {
		// The chain closed, but not every way in `from` was consumed into
		// it — per the C++ header comment's assumption that all ways in
		// `from` combine into the ring, leftover unattached ways mean the
		// input wasn't a single simple ring (e.g. an unrelated extra way),
		// not a success to silently accept.
		rman.Errors().RuntimeRemark("make-area: some ways in \"from\" were not part of the closed ring; producing an area with no rings.")
		return nil
	}
	// Drop the duplicated closing node id (Area.Rings' documented
	// convention: "first point not required to repeat last").
	chain = chain[:len(chain)-1]

	txn := rman.Transaction()
	if txn == nil {
		rman.Errors().RuntimeRemark("make-area: no transaction available to resolve ring nodes; producing an area with no rings.")
		return nil
	}
	points := make([]geo.Point, 0, len(chain))
	for i, nodeID := range chain {
		rman.HealthCheckEvery(uint64(i))
		n, ok := txn.NodeByID(nodeID)
		if !ok {
			rman.Errors().RuntimeRemark(fmt.Sprintf("make-area: node %d referenced by a way could not be resolved; producing an area with no rings.", nodeID))
			return nil
		}
		points = append(points, geo.Point{Lat: n.Lat, Lon: n.Lon})
	}
	return points
}

func reverseIDs(ids []datatypes.ObjectID) []datatypes.ObjectID {
	reversed := make([]datatypes.ObjectID, len(ids))
	for i, v := range ids {
		reversed[len(ids)-1-i] = v
	}
	return reversed
}

// pivotKind classifies which container firstPivotElement found its result
// in.
type pivotKind int

const (
	pivotNoneKind pivotKind = iota
	pivotNodeKind
	pivotWayKind
	pivotRelationKind
)

// pivotElement is the (tags, id, kind) triple firstPivotElement extracts
// from a pivot Set's first element.
type pivotElement struct {
	kind pivotKind
	id   datatypes.ObjectID
	tags map[string]string
}

// firstPivotElement finds the first element of set, visiting nodes then ways
// then relations, each in sorted-index order — the same sorted-index rule
// already established by evaluator.TagValue and statements/setprop's
// firstElementTags (both reimplement it locally rather than share a helper
// across packages; this is a third, equally small, local reimplementation).
func firstPivotElement(set *datatypes.Set) (pivotElement, bool) {
	if n, ok := firstElement(set.Nodes); ok {
		return pivotElement{kind: pivotNodeKind, id: n.ID, tags: n.Tags}, true
	}
	if w, ok := firstElement(set.Ways); ok {
		return pivotElement{kind: pivotWayKind, id: w.ID, tags: w.Tags}, true
	}
	if r, ok := firstElement(set.Relations); ok {
		return pivotElement{kind: pivotRelationKind, id: r.ID, tags: r.Tags}, true
	}
	return pivotElement{}, false
}

// firstElement returns the first element of m, visiting m's indices in
// sorted order and taking the first element of the first non-empty index's
// slice. ok is false only when m has no elements at all.
func firstElement[T any](m map[datatypes.Index][]T) (T, bool) {
	var zero T
	indices := make([]datatypes.Index, 0, len(m))
	for idx := range m {
		indices = append(indices, idx)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		if elems := m[idx]; len(elems) > 0 {
			return elems[0], true
		}
	}
	return zero, false
}
