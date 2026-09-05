// Package recurse ports Recurse_Statement (recurse.h/recurse.cc): traversal
// between node/way/relation sets along OSM's parent/child membership
// structure — "all nodes of these ways" (type="way-node", QL `w`/`<`-family
// use it too), "all ways containing this node" (type="node-way", QL `bn`),
// relation membership in both directions, the `way_cnt`/`way_link` junction
// queries, and the transitive `down`/`down-rel`/`up`/`up-rel` families (QL
// `>`/`>>`/`<`/`<<`). All 19 RECURSE_* type constants from recurse.cc are
// ported (the C++ constructor's own error message only lists 12 of them —
// see below), not just the ~15 that have a standalone QL criterion form
// (Criterion_Maker_1); `down`/`down-rel`/`up`/`up-rel` are Criterion_Maker_2's
// QL surface (`<`/`<<`/`>`/`>>`, never standalone) but are ordinary `type=`
// attribute values at the XML/statement-tree level this package operates at,
// and `>` (`rel(1); >; out;`) is one of the most common real-world query
// shapes, so it would be a disservice to leave them out.
//
// Every traversal is computed by one full scan of the current
// store.Transaction (no tile-indexed Block_Backend, no Uint31/Uint32_Index
// range machinery — same simplification as every prior phase) rather than
// porting the C++ engine's Ranges<>-driven get_node_ranges/get_way_ranges/
// get_relation_ranges prefetch machinery, which exists purely to narrow a
// tile-indexed scan and has no purpose against a full-scan store.Transaction.
//
// Role restriction (role/role-restricted) and pos/lower/upper all use the
// C++ constructor's exact validation rules and static-error text, including
// two verbatim-preserved quirks:
//
//   - The "type" attribute's error message ("For the attribute \"type\" of
//     the element \"recurse\" the only allowed values are...") only lists 12
//     of the 19 accepted values (missing the relation-nwr/nw/wr/nr and
//     way-count/way-link/node-wr forms) — recurse.cc's own message went
//     stale as more types were added; reproduced verbatim, not corrected.
//   - The role-restriction error message ("A role can only be specified for
//     values \"relation-relation\", \"relation-backwards\",\"relation-way\",
//     \"relation-node\", \"way-relation\",or \"node-relation\".") has a
//     missing space before "or" — a verbatim copy-paste bug in recurse.cc's
//     constructor, reproduced exactly. (An earlier draft of this port also
//     dropped "way-relation" from the list, which recurse.cc's actual string
//     does include — that was a transcription error introduced during the
//     port, not a real C++ quirk, and has been corrected.)
//   - Per the rewrite spec: an unknown "type" string is recorded as a
//     static error, but the constructor doesn't bail — Execute (via
//     compute, below) then falls through every type case and quietly
//     returns an empty result, exactly matching recurse.cc's execute() (an
//     if/else-if chain with no final else/default).
//
// Unlike the C++ engine, this rewrite has no role-string-to-id dictionary
// (determine_role_id), so there's no "role never used anywhere, so its id
// is undefined" failure mode to reproduce for an unrecognized role string —
// role matching here is direct string equality against
// datatypes.RelationMember.Role, which already yields an empty result for a
// role no member happens to have, the same observable outcome.
//
// QueryConstraint wires into `query`'s step-1 "constraint-provided
// collection" hook (CollectNodes/Collect — see statements/query's package
// doc, which calls this hook "presently dead code" until a statement
// implements it; recurse is that statement). Both always return true
// (handled) whenever the "from" input set exists, even for a type/element
// combination that produces nothing (e.g. Collect on a way-node recurse,
// which only ever populates nodes) — this mirrors recurse.cc's own
// Recurse_Constraint::get_data, whose Uint32_Index (node) overload has no
// final else and so always returns true, though its Uint31_Index
// (way+relation) overload does return false for a few genuinely-unhandled
// type/element combinations (notably type="node-wr", which recurse.cc's own
// get_data never special-cases at all — a real, if narrow, upstream gap).
// This rewrite deliberately does not reproduce that last true/false
// distinction: every type this statement supports produces a deterministic
// (possibly empty) way/relation result, so there is no meaningful "not
// handled, please full-scan instead" case worth preserving, and doing so
// would require bug-for-bug replicating which of the ~19 types the C++
// get_data if/else-if chain happens to enumerate.
//
// Note for future maintainers: statement.QueryConstraint.Collect's `ids`
// parameter is typed []datatypes.Index (a spatial-bucket key), not
// []datatypes.ObjectID (an element id) — a pre-existing mismatch in
// statement/constraint.go inherited from Phase 1, never exercised until
// now since no earlier statement implemented Collect. It can't express an
// id restriction, so this package's Collect ignores it entirely (every
// current caller passes nil anyway); CollectNodes's `ids` parameter is
// correctly typed and is honored.
package recurse

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("recurse", New)
}

// recurseType mirrors recurse.cc's RECURSE_* constants. Values are private
// to this package; only the string form (the "type" attribute) is a public
// contract.
type recurseType int

const (
	typeUnknown recurseType = iota
	typeRelationRelation
	typeRelationBackwards
	typeRelationWay
	typeRelationNode
	typeRelationNWR
	typeRelationNW
	typeRelationWR
	typeRelationNR
	typeWayNode
	typeWayLink
	typeWayCount
	typeWayRelation
	typeNodeRelation
	typeNodeWay
	typeNodeWR
	typeDown
	typeDownRel
	typeUp
	typeUpRel
)

var typeByAttr = map[string]recurseType{
	"relation-relation":  typeRelationRelation,
	"relation-backwards": typeRelationBackwards,
	"relation-way":       typeRelationWay,
	"relation-node":      typeRelationNode,
	"relation-nwr":       typeRelationNWR,
	"relation-nw":        typeRelationNW,
	"relation-wr":        typeRelationWR,
	"relation-nr":        typeRelationNR,
	"way-node":           typeWayNode,
	"way-link":           typeWayLink,
	"way-count":          typeWayCount,
	"way-relation":       typeWayRelation,
	"node-relation":      typeNodeRelation,
	"node-way":           typeNodeWay,
	"node-wr":            typeNodeWR,
	"down":               typeDown,
	"down-rel":           typeDownRel,
	"up":                 typeUp,
	"up-rel":             typeUpRel,
}

// roleEligible is the set of types recurse.cc's constructor accepts a
// role/role-restricted attribute for.
var roleEligible = map[recurseType]bool{
	typeRelationRelation:  true,
	typeRelationBackwards: true,
	typeRelationWay:       true,
	typeRelationNode:      true,
	typeRelationNWR:       true,
	typeRelationNW:        true,
	typeRelationWR:        true,
	typeRelationNR:        true,
	typeNodeRelation:      true,
	typeWayRelation:       true,
}

const maxUint32 = 1<<32 - 1

// Statement is the Go port of Recurse_Statement.
type Statement struct {
	statement.Base
	from, into     string
	typ            recurseType
	role           string
	restrictToRole bool
	pos            []int
	lower, upper   uint
}

// New constructs a recurse statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1) — in
// particular, an unrecognized "type" records a static error but does not
// stop construction, matching recurse.cc exactly (see package doc comment).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{
		"from": "_", "into": "_", "pos": "", "lower": "", "upper": "",
		"role": "", "role-restricted": "no", "type": "",
	}
	statement.EvalAttributesArray("recurse", full, attributes, gs.Errors)

	s := &Statement{from: full["from"], into: full["into"], lower: 1, upper: 0}
	s.Init(lineNumber, gs.Errors, s)

	if t, ok := typeByAttr[full["type"]]; ok {
		s.typ = t
	} else {
		s.typ = typeUnknown
		gs.Errors.AddStaticError(`For the attribute "type" of the element "recurse" the only allowed values are "relation-relation", "relation-backwards","relation-way", "relation-node", "way-node", "way-relation","node-relation", "node-way", "down", "down-rel", "up", or "up-rel".`)
	}

	if full["role"] != "" || full["role-restricted"] == "yes" {
		if !roleEligible[s.typ] {
			gs.Errors.AddStaticError(`A role can only be specified for values "relation-relation", "relation-backwards","relation-way", "relation-node", "way-relation",or "node-relation".`)
		} else {
			s.role = full["role"]
			s.restrictToRole = true
		}
	}

	if full["pos"] != "" {
		if s.typ != typeWayNode && s.typ != typeNodeWay {
			gs.Errors.AddStaticError(`A role can only be specified for values "way-node" or "node-way",`)
		} else {
			for part := range strings.SplitSeq(full["pos"], ",") {
				v := atollLike(part)
				if v == 0 {
					gs.Errors.AddStaticError(fmt.Sprintf("Invalid pos '%s' in positions list.", part))
				}
				s.pos = append(s.pos, int(v))
			}
			sort.Ints(s.pos)
		}
	}

	if full["lower"] != "" || full["upper"] != "" {
		lowerI := atollLike(full["lower"])
		upperI := atollLike(full["upper"])
		if lowerI <= 0 {
			gs.Errors.AddStaticError("lower must be an integer greater or equal 1")
		}
		if full["upper"] == "" {
			upperI = maxUint32
		} else if upperI < lowerI {
			gs.Errors.AddStaticError("upper must be an integer greater or equal lower")
		}
		s.lower = uint(lowerI)
		s.upper = uint(upperI)
	}

	return s
}

// atollLike mimics C++'s atoll: skip leading whitespace, an optional sign,
// then a run of digits; 0 if no digits are found. Used for pos/lower/upper
// parsing, matching recurse.cc's own use of atoll (not strtol/stoi, which
// would throw/reject rather than default to 0).
func atollLike(s string) int64 {
	i := 0
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\v', '\f', '\r':
			i++
			continue
		}
		break
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var val int64
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		val = val*10 + int64(s[i]-'0')
		i++
	}
	if i == start {
		return 0
	}
	if neg {
		return -val
	}
	return val
}

func (s *Statement) Name() string       { return "recurse" }
func (s *Statement) ResultName() string { return s.into }

// Execute runs the traversal and publishes it into s.into.
func (s *Statement) Execute(rman *resource.Manager) {
	into := s.compute(rman)
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, 0)
}

func checkpoint(rman *resource.Manager, iteration *uint64) {
	if rman != nil {
		rman.HealthCheckEvery(*iteration)
	}
	*iteration++
}

func elementCount(set *datatypes.Set) uint64 {
	var n uint64
	for _, v := range set.Nodes {
		n += uint64(len(v))
	}
	for _, v := range set.Ways {
		n += uint64(len(v))
	}
	for _, v := range set.Relations {
		n += uint64(len(v))
	}
	return n
}

// compute is the traversal engine behind Execute, and behind the
// QueryConstraint's CollectNodes/Collect for every type except "down" and
// "down-rel" (those two use constraintDownNodes for their node computation
// instead — see its doc comment for why get_data's node algorithm
// genuinely differs from execute()'s for just those two types). compute
// reads the "from" input set, dispatches on s.typ exactly as
// Recurse_Statement::execute()'s if/else-if chain does, and returns a fresh
// Set. An unrecognized type (recorded as a static error at construction,
// see New) matches no case below and yields an empty Set, matching
// recurse.cc's own quirk of never erroring at Execute time.
func (s *Statement) compute(rman *resource.Manager) *datatypes.Set {
	input := rman.GetSet(s.from)
	if input == nil {
		return datatypes.NewSet()
	}
	txn := rman.Transaction()

	inputNodes := flatten(rman, input.Nodes)
	inputWays := flatten(rman, input.Ways)
	inputRelations := flatten(rman, input.Relations)

	var role *string
	if s.restrictToRole {
		role = &s.role
	}

	acc := newAccumulator(rman)

	switch s.typ {
	case typeRelationRelation:
		acc.addRelationIDs(txn, membersOfType(rman, inputRelations, "relation", role))
	case typeRelationBackwards:
		acc.addRelationObjs(parentRelations(rman, txn, "relation", relationIDs(rman, inputRelations), role))
	case typeRelationWay:
		acc.addWayIDs(txn, membersOfType(rman, inputRelations, "way", role))
	case typeRelationNode:
		acc.addNodeIDs(txn, membersOfType(rman, inputRelations, "node", role))
	case typeRelationNWR, typeRelationNW, typeRelationWR, typeRelationNR:
		if s.typ == typeRelationNWR || s.typ == typeRelationWR || s.typ == typeRelationNR {
			acc.addRelationIDs(txn, membersOfType(rman, inputRelations, "relation", role))
		}
		if s.typ == typeRelationNWR || s.typ == typeRelationNW || s.typ == typeRelationWR {
			acc.addWayIDs(txn, membersOfType(rman, inputRelations, "way", role))
		}
		if s.typ == typeRelationNWR || s.typ == typeRelationNW || s.typ == typeRelationNR {
			acc.addNodeIDs(txn, membersOfType(rman, inputRelations, "node", role))
		}
	case typeWayNode:
		acc.addNodeIDs(txn, wayNodeRefs(rman, inputWays, s.pos))
	case typeWayCount:
		acc.addNodeIDs(txn, wayCountNodeIDs(rman, inputWays, s.lower, s.upper))
	case typeWayLink:
		acc.addNodeIDs(txn, wayLinkNodeIDs(rman, inputWays, s.lower, s.upper))
	case typeWayRelation:
		acc.addRelationObjs(parentRelations(rman, txn, "way", wayIDs(rman, inputWays), role))
	case typeNodeRelation:
		acc.addRelationObjs(parentRelations(rman, txn, "node", nodeIDs(rman, inputNodes), role))
	case typeNodeWay:
		acc.addWayObjs(parentWays(rman, txn, nodeIDs(rman, inputNodes), s.pos))
	case typeNodeWR:
		acc.addWayObjs(parentWays(rman, txn, nodeIDs(rman, inputNodes), s.pos))
		acc.addRelationObjs(parentRelations(rman, txn, "node", nodeIDs(rman, inputNodes), nil))
	case typeDown:
		computeDown(rman, acc, txn, inputWays, inputRelations)
	case typeDownRel:
		computeDownRel(rman, acc, txn, inputWays, inputRelations)
	case typeUp:
		computeUp(rman, acc, txn, inputNodes, inputWays, inputRelations, false)
	case typeUpRel:
		computeUp(rman, acc, txn, inputNodes, inputWays, inputRelations, true)
	}

	return acc.toSet()
}

// computeDown ports RECURSE_DOWN (`>`): one level down through
// add_nw_member_objects — relations expand to their way+node members, and
// every way in scope (input's own ways union the relations' way members)
// expands to its node refs. Relations never appear in the result (`>` is
// not transitive over relation-relation membership; that's `>>`).
func computeDown(rman *resource.Manager, acc *accumulator, txn store.Transaction, inputWays []datatypes.WaySkeleton, inputRelations []datatypes.RelationSkeleton) {
	relWays := fetchWays(rman, txn, membersOfType(rman, inputRelations, "way", nil))
	acc.addWayObjs(relWays)

	acc.addNodeIDs(txn, membersOfType(rman, inputRelations, "node", nil))

	sourceWays := unionWaysByID(rman, inputWays, relWays)
	acc.addNodeIDs(txn, wayNodeRefs(rman, sourceWays, nil))
}

// computeDownRel ports RECURSE_DOWN_REL (`>>`): like computeDown, but first
// transitively closes input's relations over relation-relation membership
// (relationsLoop) so nested relations-of-relations all contribute their
// way/node members too, and relations are populated (the whole transitive
// closure). Like computeDown, the *way* output is relation-derived ways
// only — input's own ways are unioned into a throwaway set solely to seed
// the node computation, then discarded, never published to the result.
// (An earlier draft published the unioned set as the way result; recurse.cc
// (RECURSE_DOWN_REL branch of execute(), and Recurse_Constraint::get_data's
// RECURSE_DOWN_REL/QUERY_WAY branch) swaps into.ways out, unions it into a
// throwaway source_ways used only to seed node computation, then swaps it
// back untouched — so input's own ways never leak into a down-rel result.)
func computeDownRel(rman *resource.Manager, acc *accumulator, txn store.Transaction, inputWays []datatypes.WaySkeleton, inputRelations []datatypes.RelationSkeleton) {
	closure := relationsLoop(rman, txn, inputRelations)
	acc.addRelationObjs(closure)

	relWays := fetchWays(rman, txn, membersOfType(rman, closure, "way", nil))
	acc.addWayObjs(relWays)

	sourceWays := unionWaysByID(rman, inputWays, relWays)
	acc.addNodeIDs(txn, membersOfType(rman, closure, "node", nil))
	acc.addNodeIDs(txn, wayNodeRefs(rman, sourceWays, nil))
}

// constraintDownNodes ports recurse_down_nodes (recurse.cc), the node
// computation Recurse_Constraint::get_data's Uint32_Index overload uses for
// type="down"/"down-rel" when recurse is nested as a QueryConstraint inside
// `query` — a genuinely different algorithm from computeDown/computeDownRel
// above (which back Execute, via add_nw_member_objects). Unlike the Execute
// path, this never unions in input's own ways when computing node refs: it
// derives nodes purely from the (optionally transitively-closed) relations'
// own way/node members. transitive selects RECURSE_DOWN_REL's relationsLoop
// closure vs. RECURSE_DOWN's plain inputRelations.
func constraintDownNodes(rman *resource.Manager, txn store.Transaction, inputRelations []datatypes.RelationSkeleton, transitive bool) []datatypes.NodeSkeleton {
	closure := inputRelations
	if transitive {
		closure = relationsLoop(rman, txn, inputRelations)
	}
	relWays := fetchWays(rman, txn, membersOfType(rman, closure, "way", nil))

	acc := newAccumulator(rman)
	acc.addNodeIDs(txn, membersOfType(rman, closure, "node", nil))
	acc.addNodeIDs(txn, wayNodeRefs(rman, relWays, nil))
	return acc.toSet().Nodes[datatypes.UnindexedBucket]
}

// computeUp ports RECURSE_UP (`<`, transitive=false) and RECURSE_UP_REL
// (`<<`, transitive=true): one level up from input's nodes to their parent
// ways, then up from both those ways and input's own ways/nodes to every
// parent relation; transitive additionally closes that relation set over
// relation-backwards membership (relationsUpLoop) until it stops growing.
func computeUp(rman *resource.Manager, acc *accumulator, txn store.Transaction, inputNodes []datatypes.NodeSkeleton, inputWays []datatypes.WaySkeleton, inputRelations []datatypes.RelationSkeleton, transitive bool) {
	nIDs := nodeIDs(rman, inputNodes)
	nodeParentWays := parentWays(rman, txn, nIDs, nil)
	acc.addWayObjs(nodeParentWays)

	relWays := unionWaysByID(rman, inputWays, nodeParentWays)

	relRels := make(map[datatypes.ObjectID]datatypes.RelationSkeleton, len(inputRelations))
	var iteration uint64
	for _, r := range inputRelations {
		checkpoint(rman, &iteration)
		relRels[r.ID] = r
	}
	for _, r := range parentRelations(rman, txn, "way", wayIDs(rman, relWays), nil) {
		relRels[r.ID] = r
	}
	for _, r := range parentRelations(rman, txn, "node", nIDs, nil) {
		relRels[r.ID] = r
	}

	if transitive {
		relRels = relationsUpLoop(rman, txn, relRels)
	}
	acc.addRelationObjs(slices.Collect(maps.Values(relRels)))
}

// relationsLoop transitively closes seed over forward relation-relation
// membership (a relation's "relation" members), fixpoint-iterating until no
// new relation is found — recurse.cc's relations_loop. The result includes
// seed itself.
func relationsLoop(rman *resource.Manager, txn store.Transaction, seed []datatypes.RelationSkeleton) []datatypes.RelationSkeleton {
	working := make(map[datatypes.ObjectID]datatypes.RelationSkeleton, len(seed))
	var iteration uint64
	for _, r := range seed {
		checkpoint(rman, &iteration)
		working[r.ID] = r
	}
	for {
		checkpoint(rman, &iteration)
		current := make([]datatypes.RelationSkeleton, 0, len(working))
		for _, r := range working {
			checkpoint(rman, &iteration)
			current = append(current, r)
		}
		grew := false
		for _, id := range membersOfType(rman, current, "relation", nil) {
			if _, ok := working[id]; ok || txn == nil {
				continue
			}
			if r, ok := txn.RelationByID(id); ok {
				working[r.ID] = r
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	out := make([]datatypes.RelationSkeleton, 0, len(working))
	for _, r := range working {
		checkpoint(rman, &iteration)
		out = append(out, r)
	}
	return out
}

// relationsUpLoop transitively closes working over backward
// relation-relation membership (which relations have any of working AS a
// member), fixpoint-iterating until no new relation is found —
// recurse.cc's relations_up_loop.
func relationsUpLoop(rman *resource.Manager, txn store.Transaction, working map[datatypes.ObjectID]datatypes.RelationSkeleton) map[datatypes.ObjectID]datatypes.RelationSkeleton {
	var iteration uint64
	for {
		checkpoint(rman, &iteration)
		ids := make([]datatypes.ObjectID, 0, len(working))
		for id := range working {
			checkpoint(rman, &iteration)
			ids = append(ids, id)
		}
		grew := false
		for _, r := range parentRelations(rman, txn, "relation", ids, nil) {
			if _, ok := working[r.ID]; !ok {
				working[r.ID] = r
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	return working
}

// membersOfType returns the deduplicated Ref ids of every member of type
// memberType across rels, optionally restricted to members whose Role
// equals *role.
func membersOfType(rman *resource.Manager, rels []datatypes.RelationSkeleton, memberType string, role *string) []datatypes.ObjectID {
	seen := make(map[datatypes.ObjectID]bool)
	var out []datatypes.ObjectID
	var iteration uint64
	for _, r := range rels {
		for _, m := range r.Members {
			checkpoint(rman, &iteration)
			if m.Type != memberType {
				continue
			}
			if role != nil && m.Role != *role {
				continue
			}
			if !seen[m.Ref] {
				seen[m.Ref] = true
				out = append(out, m.Ref)
			}
		}
	}
	return out
}

// parentRelations returns the relations with at least one member of type
// memberType whose Ref is in ids (optionally role-restricted) — the reverse
// of membersOfType.
//
// store.RelationsByMember is the reverse-membership read, which a backend
// with a built index answers with a prefix seek and every other backend
// answers with the full scan this function used to do itself. The role test
// stays here either way: it is not part of the index, and a backend is
// allowed to deliver more than was asked for.
func parentRelations(rman *resource.Manager, txn store.Transaction, memberType string, ids []datatypes.ObjectID, role *string) []datatypes.RelationSkeleton {
	var out []datatypes.RelationSkeleton
	want := toIDSet(rman, ids)
	var iteration uint64
	for r := range store.RelationsByMember(txn, memberType, ids) {
		for _, m := range r.Members {
			checkpoint(rman, &iteration)
			if m.Type != memberType || !want[m.Ref] {
				continue
			}
			if role != nil && m.Role != *role {
				continue
			}
			out = append(out, r)
			break
		}
	}
	return out
}

// parentWays returns the ways referencing any of nodeIDs, optionally
// restricted to only consider node refs at the given 1-based (or negative,
// from-the-end) positions — the reverse of wayNodeRefs, reusing the same
// position semantics (see wayNodesAtPositions).
//
// store.WaysByNode is the reverse-membership read; see parentRelations for
// why the test below stays here. The position restriction is the reason it
// especially has to: a way that holds the node at the wrong position is a
// parent to the index and not to this statement.
func parentWays(rman *resource.Manager, txn store.Transaction, nodeIDs []datatypes.ObjectID, pos []int) []datatypes.WaySkeleton {
	want := toIDSet(rman, nodeIDs)
	var out []datatypes.WaySkeleton
	var iteration uint64
	for w := range store.WaysByNode(txn, nodeIDs) {
		refs := w.NodeRefs
		if len(pos) > 0 {
			refs = wayNodesAtPositions(rman, w, pos)
		}
		for _, ref := range refs {
			checkpoint(rman, &iteration)
			if want[ref] {
				out = append(out, w)
				break
			}
		}
	}
	return out
}

// wayNodesAtPositions ports way_nd_ids_pos for a single way: pos entries
// are 1-based from the front (2 = second node) or negative from the back
// (-1 = last node); pos must be pre-sorted ascending (New sorts s.pos).
// A pos entry of exactly 0 or out of range is silently skipped, matching
// the C++ bounds checks.
func wayNodesAtPositions(rman *resource.Manager, w datatypes.WaySkeleton, pos []int) []datatypes.ObjectID {
	n := len(w.NodeRefs)
	var out []datatypes.ObjectID
	i := 0
	var iteration uint64
	for i < len(pos) && pos[i] < 0 {
		checkpoint(rman, &iteration)
		if pos[i]+n >= 0 {
			out = append(out, w.NodeRefs[pos[i]+n])
		}
		i++
	}
	for i < len(pos) && pos[i] == 0 {
		checkpoint(rman, &iteration)
		i++
	}
	for i < len(pos) {
		checkpoint(rman, &iteration)
		if pos[i] < n+1 {
			out = append(out, w.NodeRefs[pos[i]-1])
		}
		i++
	}
	return out
}

// wayNodeRefs returns the deduplicated node ids referenced by ways (across
// all of them), optionally restricted per-way to the given positions.
func wayNodeRefs(rman *resource.Manager, ways []datatypes.WaySkeleton, pos []int) []datatypes.ObjectID {
	seen := make(map[datatypes.ObjectID]bool)
	var out []datatypes.ObjectID
	var iteration uint64
	for _, w := range ways {
		refs := w.NodeRefs
		if len(pos) > 0 {
			refs = wayNodesAtPositions(rman, w, pos)
		}
		for _, id := range refs {
			checkpoint(rman, &iteration)
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

// wayCountNodeIDs ports way_cnt_nd_ids: for each node, count the number of
// distinct ways (in ways) that reference it at least once, and keep it iff
// that count is in [lower,upper].
func wayCountNodeIDs(rman *resource.Manager, ways []datatypes.WaySkeleton, lower, upper uint) []datatypes.ObjectID {
	counts := make(map[datatypes.ObjectID]uint)
	var iteration uint64
	for _, w := range ways {
		seenInWay := make(map[datatypes.ObjectID]bool, len(w.NodeRefs))
		for _, ref := range w.NodeRefs {
			checkpoint(rman, &iteration)
			if !seenInWay[ref] {
				seenInWay[ref] = true
				counts[ref]++
			}
		}
	}
	var out []datatypes.ObjectID
	for id, c := range counts {
		checkpoint(rman, &iteration)
		if c >= lower && c <= upper {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// wayLinkNodeIDs ports way_link_nd_ids: for each node, score =
// 2*(total occurrences across all ways' node-ref lists, duplicates within a
// way included) - (occurrences as a way's first or last node ref); keep it
// iff score is in [lower,upper]. A pure interior node of one way scores 2
// per way; a node that's a way's endpoint (but not shared with another way
// there) scores 1; a closed way's start/end node scores 0 from that way
// alone (both occurrences also count as first/last).
func wayLinkNodeIDs(rman *resource.Manager, ways []datatypes.WaySkeleton, lower, upper uint) []datatypes.ObjectID {
	occurrences := make(map[datatypes.ObjectID]int)
	firstLast := make(map[datatypes.ObjectID]int)
	var iteration uint64
	for _, w := range ways {
		for _, ref := range w.NodeRefs {
			checkpoint(rman, &iteration)
			occurrences[ref]++
		}
		if len(w.NodeRefs) > 0 {
			firstLast[w.NodeRefs[0]]++
			firstLast[w.NodeRefs[len(w.NodeRefs)-1]]++
		}
	}
	var out []datatypes.ObjectID
	for id, occ := range occurrences {
		checkpoint(rman, &iteration)
		score := 2*occ - firstLast[id]
		if score >= 0 && uint(score) >= lower && uint(score) <= upper {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func unionWaysByID(rman *resource.Manager, a, b []datatypes.WaySkeleton) []datatypes.WaySkeleton {
	seen := make(map[datatypes.ObjectID]bool, len(a)+len(b))
	out := make([]datatypes.WaySkeleton, 0, len(a)+len(b))
	var iteration uint64
	for _, w := range a {
		checkpoint(rman, &iteration)
		if !seen[w.ID] {
			seen[w.ID] = true
			out = append(out, w)
		}
	}
	for _, w := range b {
		checkpoint(rman, &iteration)
		if !seen[w.ID] {
			seen[w.ID] = true
			out = append(out, w)
		}
	}
	return out
}

// fetchWays reads the named ways in one id-restricted scan, so the result is
// in ascending id order and not in the order of ids. Every caller either
// hands the list to the accumulator, which keys by id, or to unionWaysByID,
// whose own result is only ever read for its node references — so no answer
// depends on this order.
func fetchWays(rman *resource.Manager, txn store.Transaction, ids []datatypes.ObjectID) []datatypes.WaySkeleton {
	var out []datatypes.WaySkeleton
	var iteration uint64
	for w := range store.WaysByIDs(txn, ids) {
		checkpoint(rman, &iteration)
		out = append(out, w)
	}
	return out
}

func toIDSet(rman *resource.Manager, ids []datatypes.ObjectID) map[datatypes.ObjectID]bool {
	m := make(map[datatypes.ObjectID]bool, len(ids))
	var iteration uint64
	for _, id := range ids {
		checkpoint(rman, &iteration)
		m[id] = true
	}
	return m
}

func nodeIDs(rman *resource.Manager, nodes []datatypes.NodeSkeleton) []datatypes.ObjectID {
	out := make([]datatypes.ObjectID, len(nodes))
	var iteration uint64
	for i, n := range nodes {
		checkpoint(rman, &iteration)
		out[i] = n.ID
	}
	return out
}

func wayIDs(rman *resource.Manager, ways []datatypes.WaySkeleton) []datatypes.ObjectID {
	out := make([]datatypes.ObjectID, len(ways))
	var iteration uint64
	for i, w := range ways {
		checkpoint(rman, &iteration)
		out[i] = w.ID
	}
	return out
}

func relationIDs(rman *resource.Manager, rels []datatypes.RelationSkeleton) []datatypes.ObjectID {
	out := make([]datatypes.ObjectID, len(rels))
	var iteration uint64
	for i, r := range rels {
		checkpoint(rman, &iteration)
		out[i] = r.ID
	}
	return out
}

func flatten[T any](rman *resource.Manager, m map[datatypes.Index][]T) []T {
	var out []T
	var iteration uint64
	for _, v := range m {
		for _, elem := range v {
			checkpoint(rman, &iteration)
			out = append(out, elem)
		}
	}
	return out
}

// accumulator dedups by element id (mirroring the C++ engine's
// indexed_set_union) while a compute() call gathers results from possibly
// overlapping sources (e.g. computeUp merging input relations with
// newly-found parent relations), then flushes to a fresh, sorted
// (deterministic) datatypes.Set.
type accumulator struct {
	rman  *resource.Manager
	nodes map[datatypes.ObjectID]datatypes.NodeSkeleton
	ways  map[datatypes.ObjectID]datatypes.WaySkeleton
	rels  map[datatypes.ObjectID]datatypes.RelationSkeleton
}

func newAccumulator(rman *resource.Manager) *accumulator {
	return &accumulator{
		rman:  rman,
		nodes: make(map[datatypes.ObjectID]datatypes.NodeSkeleton),
		ways:  make(map[datatypes.ObjectID]datatypes.WaySkeleton),
		rels:  make(map[datatypes.ObjectID]datatypes.RelationSkeleton),
	}
}

func (a *accumulator) retain(present bool) {
	if !present && a.rman != nil {
		a.rman.HealthCheck(0, 1)
	}
}

// addNodeIDs, addWayIDs and addRelationIDs each read one id-restricted scan
// rather than one lookup per id, which is the discrete range read the C++
// does here. The order a scan delivers in is not the order of ids, and it
// does not matter: the accumulator keys by element id and toSet sorts.
func (a *accumulator) addNodeIDs(txn store.Transaction, ids []datatypes.ObjectID) {
	for n := range store.NodesByIDs(txn, ids) {
		_, present := a.nodes[n.ID]
		a.retain(present)
		a.nodes[n.ID] = n
	}
}

func (a *accumulator) addWayIDs(txn store.Transaction, ids []datatypes.ObjectID) {
	a.addWayObjs(fetchWays(a.rman, txn, ids))
}

func (a *accumulator) addRelationIDs(txn store.Transaction, ids []datatypes.ObjectID) {
	for r := range store.RelationsByIDs(txn, ids) {
		_, present := a.rels[r.ID]
		a.retain(present)
		a.rels[r.ID] = r
	}
}

func (a *accumulator) addWayObjs(ways []datatypes.WaySkeleton) {
	var iteration uint64
	for _, w := range ways {
		checkpoint(a.rman, &iteration)
		_, present := a.ways[w.ID]
		a.retain(present)
		a.ways[w.ID] = w
	}
}

func (a *accumulator) addRelationObjs(rels []datatypes.RelationSkeleton) {
	var iteration uint64
	for _, r := range rels {
		checkpoint(a.rman, &iteration)
		_, present := a.rels[r.ID]
		a.retain(present)
		a.rels[r.ID] = r
	}
}

func (a *accumulator) toSet() *datatypes.Set {
	result := datatypes.NewSet()
	var iteration uint64
	if len(a.nodes) > 0 {
		nodes := make([]datatypes.NodeSkeleton, 0, len(a.nodes))
		for _, n := range a.nodes {
			checkpoint(a.rman, &iteration)
			nodes = append(nodes, n)
		}
		sort.Slice(nodes, func(i, j int) bool { checkpoint(a.rman, &iteration); return nodes[i].ID < nodes[j].ID })
		result.Nodes[datatypes.UnindexedBucket] = nodes
	}
	if len(a.ways) > 0 {
		ways := make([]datatypes.WaySkeleton, 0, len(a.ways))
		for _, w := range a.ways {
			checkpoint(a.rman, &iteration)
			ways = append(ways, w)
		}
		sort.Slice(ways, func(i, j int) bool { checkpoint(a.rman, &iteration); return ways[i].ID < ways[j].ID })
		result.Ways[datatypes.UnindexedBucket] = ways
	}
	if len(a.rels) > 0 {
		rels := make([]datatypes.RelationSkeleton, 0, len(a.rels))
		for _, r := range a.rels {
			checkpoint(a.rman, &iteration)
			rels = append(rels, r)
		}
		sort.Slice(rels, func(i, j int) bool { checkpoint(a.rman, &iteration); return rels[i].ID < rels[j].ID })
		result.Relations[datatypes.UnindexedBucket] = rels
	}
	return result
}

// QueryConstraint exposes recurse as a filter usable inside `query` (see
// package doc comment for the CollectNodes/Collect "always handled"
// simplification and the Collect ids-type-mismatch note).
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{stmt: s}
}

type constraint struct {
	statement.BaseConstraint
	stmt *Statement
}

func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.PreferRanges
}

func (c *constraint) CollectNodes(rman *resource.Manager, into *datatypes.Set, ids []datatypes.ObjectID, invertIDs bool) bool {
	var nodes []datatypes.NodeSkeleton
	if c.stmt.typ == typeDown || c.stmt.typ == typeDownRel {
		// constraintDownNodes, not compute: get_data's node computation for
		// down/down-rel deliberately differs from Execute's (see its doc
		// comment) — it never unions in the input's own ways.
		input := rman.GetSet(c.stmt.from)
		if input == nil {
			return true
		}
		nodes = constraintDownNodes(rman, rman.Transaction(), flatten(rman, input.Relations), c.stmt.typ == typeDownRel)
	} else {
		nodes = c.stmt.compute(rman).Nodes[datatypes.UnindexedBucket]
	}
	if len(ids) > 0 {
		nodes = filterNodesByID(rman, nodes, ids, invertIDs)
	}
	if len(nodes) > 0 {
		into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], nodes...)
	}
	return true
}

// Collect ignores its ids parameter (see package doc comment: its declared
// type, []datatypes.Index, can't express an element-id restriction, and
// every current caller passes nil/empty anyway).
func (c *constraint) Collect(rman *resource.Manager, into *datatypes.Set, ids []datatypes.Index, invertIDs bool) bool {
	computed := c.stmt.compute(rman)
	if ways := computed.Ways[datatypes.UnindexedBucket]; len(ways) > 0 {
		into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], ways...)
	}
	if rels := computed.Relations[datatypes.UnindexedBucket]; len(rels) > 0 {
		into.Relations[datatypes.UnindexedBucket] = append(into.Relations[datatypes.UnindexedBucket], rels...)
	}
	return true
}

// FilterCheap ports Recurse_Constraint::filter (recurse.cc:686-820): when a
// query holds more than one criterion, the ones that did not supply the
// candidates have to cut them down, and for a recursion that means "keep only
// what this recursion would have produced". The C++ writes one id list per
// element type and per recurse type; here compute() already produces exactly
// that set, so the filter is an id intersection against it.
//
// Two shapes of the C++ survive the reduction and are kept:
//
//   - "down" and "down-rel" filter nothing at all (recurse.cc:695-696), so a
//     second one of those in a query widens nothing and narrows nothing.
//   - "up" and "up-rel" filter the ways but leave the relations alone
//     (recurse.cc:816-817). Their nodes still go, because the C++ runs the
//     node filter with an empty id list for every type that produces no
//     nodes.
//
// This is the cheap half. The C++ splits its filter the same way, and its
// expensive half is the geometry work that this rewrite's recurse has no
// counterpart for.
func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	if c.stmt.typ == typeDown || c.stmt.typ == typeDownRel {
		return
	}
	computed := c.stmt.compute(rman)

	var iteration uint64
	check := func() { checkpoint(rman, &iteration) }
	nodeIDs := idsOf(rman, computed.Nodes[datatypes.UnindexedBucket], func(n datatypes.NodeSkeleton) datatypes.ObjectID { return n.ID })
	set.Nodes = datatypes.FilterMap(set.Nodes, func(n datatypes.NodeSkeleton) bool { check(); return nodeIDs[n.ID] })
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, func(n datatypes.NodeSkeleton) bool { check(); return nodeIDs[n.ID] })

	wayIDs := idsOf(rman, computed.Ways[datatypes.UnindexedBucket], func(w datatypes.WaySkeleton) datatypes.ObjectID { return w.ID })
	set.Ways = datatypes.FilterMap(set.Ways, func(w datatypes.WaySkeleton) bool { check(); return wayIDs[w.ID] })
	set.AtticWays = datatypes.FilterMap(set.AtticWays, func(w datatypes.WaySkeleton) bool { check(); return wayIDs[w.ID] })

	if c.stmt.typ == typeUp || c.stmt.typ == typeUpRel {
		return
	}
	relIDs := idsOf(rman, computed.Relations[datatypes.UnindexedBucket], func(r datatypes.RelationSkeleton) datatypes.ObjectID { return r.ID })
	set.Relations = datatypes.FilterMap(set.Relations, func(r datatypes.RelationSkeleton) bool { check(); return relIDs[r.ID] })
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, func(r datatypes.RelationSkeleton) bool { check(); return relIDs[r.ID] })
}

// idsOf is the id set of one element container, the Id_Predicate the C++
// builds for each of its filter steps.
func idsOf[T any](rman *resource.Manager, elems []T, idOf func(T) datatypes.ObjectID) map[datatypes.ObjectID]bool {
	ids := make(map[datatypes.ObjectID]bool, len(elems))
	var iteration uint64
	for _, e := range elems {
		checkpoint(rman, &iteration)
		ids[idOf(e)] = true
	}
	return ids
}

func filterNodesByID(rman *resource.Manager, nodes []datatypes.NodeSkeleton, ids []datatypes.ObjectID, invert bool) []datatypes.NodeSkeleton {
	want := toIDSet(rman, ids)
	var out []datatypes.NodeSkeleton
	var iteration uint64
	for _, n := range nodes {
		checkpoint(rman, &iteration)
		if want[n.ID] != invert {
			out = append(out, n)
		}
	}
	return out
}
