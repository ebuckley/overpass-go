// Package user ports User_Statement (user.cc/user.h): the
// `user(...)`/`(user:"...")` statement that (in the real engine) resolves a
// set of usernames to internal numeric uids via a by-id user-index DB, then
// filters elements by whichever uid authored/touched them. Per PLAN.md phase
// 7, the DB-backed half of this (User_Statement::get_ids(Transaction&),
// get_user_ids, the USER_DATA/USER_INDICES Block_Backend lookups) isn't
// ported — no user-index DB exists in this rewrite. Instead, both uid* and
// name* inputs are compared directly, as raw strings, against
// datatypes.NodeSkeleton/WaySkeleton/RelationSkeleton's single User field
// (see those types' doc comments): this rewrite's data model has no
// separate numeric-uid-vs-username distinction the way the real engine's
// User_Data/user_id indirection does, so "uid=1234" and "name=\"jsmith\""
// are both just membership tests against the same string field.
//
// Deliberate simplifications (see also statements/newer and
// statements/changed's package docs for the broader Phase 7 precedent this
// follows):
//
//   - criterion="touched" is accepted but behaves IDENTICALLY to "last".
//     The real engine's distinction is "currently authored by" (last) vs.
//     "ever touched by, across full edit history" (touched) — a distinction
//     that requires per-version metadata (OSM_Element_Metadata_Skeleton
//     records, one per historical edit) this rewrite's single-current-
//     version data model simply doesn't store (see WaySkeleton's Timestamp
//     doc comment). This is a direct, documented consequence of that
//     Phase 2/7 data-model simplification, not a bug.
//   - No global-bbox limitation (bbox_limitation/Bbox_Filter, user.cc:514-
//     522) — matches statements/query's own documented lack of
//     <osm-script bbox="..."> injection (no GlobalSettings field for it
//     yet).
//   - type="" is a static error here (unlike the real engine, where an
//     empty result_type means "all three of node/way/relation" — see
//     user.cc:487/496/505's `(result_type == "") || (result_type == ...)`
//     checks). This rewrite instead requires an explicit type, mirroring
//     statements/query's own type-attribute validation exactly (see New's
//     switch below) — deliberately consistent with this rewrite's existing
//     convention rather than a literal port of user.cc's default.
package user

import (
	"strings"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("user", New)
}

// Type bitmask constants, mirroring statements/query's Node/Way/Relation
// values but scoped to this package — user.h supports only the six
// element-type combinations (no "area", one fewer than query.h's type
// attribute).
const (
	Node     = 1
	Way      = 2
	Relation = 4
)

// Statement is the Go port of User_Statement.
type Statement struct {
	statement.Base
	into      string
	typ       int
	criterion string
	match     map[string]bool
}

// New constructs a user statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1) — no
// panic on bad input. Mirrors User_Statement's constructor (user.cc:322-379)
// for the attribute shape, substituting this rewrite's simplified uid/name
// matching (see package doc comment) for the DB-backed get_ids resolution.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "type": "", "criterion": "last", "uid": "", "name": ""}
	for k := range attributes {
		if strings.HasPrefix(k, "uid_") || strings.HasPrefix(k, "name_") {
			full[k] = ""
		}
	}
	statement.EvalAttributesArray("user", full, attributes, gs.Errors)

	s := &Statement{into: full["into"], criterion: full["criterion"]}
	s.Init(lineNumber, gs.Errors, s)

	switch full["type"] {
	case "node":
		s.typ = Node
	case "way":
		s.typ = Way
	case "relation":
		s.typ = Relation
	case "nwr":
		s.typ = Node | Way | Relation
	case "nw":
		s.typ = Node | Way
	case "wr":
		s.typ = Way | Relation
	case "nr":
		s.typ = Node | Relation
	default:
		gs.Errors.AddStaticError(`For the attribute "type" of the element "user" the only allowed values are "node", "way", "relation", "nwr", "nw", "wr", or "nr".`)
	}

	switch full["criterion"] {
	case "last", "touched":
	default:
		gs.Errors.AddStaticError(`For the attribute "criterion" of the element "user" the only allowed values are "last" or "touched".`)
	}

	match := make(map[string]bool)
	hasUID, hasName := false, false
	if full["uid"] != "" {
		match[full["uid"]] = true
		hasUID = true
	}
	if full["name"] != "" {
		match[full["name"]] = true
		hasName = true
	}
	for k, v := range full {
		if v == "" {
			continue
		}
		if strings.HasPrefix(k, "uid_") {
			match[v] = true
			hasUID = true
		} else if strings.HasPrefix(k, "name_") {
			match[v] = true
			hasName = true
		}
	}
	// Exactly one of the uid* / name* attribute families must be given —
	// matches user.cc:370-371's `if (!(user_ids.empty() ^ user_names.empty()))`
	// (XOR: errors when both are empty OR both are non-empty), including its
	// exact error message. An earlier draft of this port only required "at
	// least one," which was looser than both the C++ contract and the
	// rewrite spec's explicit "must reproduce" list — caught by independent
	// review.
	if hasUID == hasName {
		gs.Errors.AddStaticError(`Exactly one of the two attributes "name" and "uid" must be set.`)
	}
	s.match = match

	return s
}

func (s *Statement) Name() string       { return "user" }
func (s *Statement) ResultName() string { return s.into }

// Execute full-scans every element type selected by s.typ (matching this
// rewrite's established full-scan pattern, e.g. statements/bboxquery) and
// keeps only those whose User field is present in the collected uid/name
// set.
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	txn := rman.Transaction()
	if txn != nil {
		if s.typ&Node != 0 {
			for n := range txn.Nodes(store.All()) {
				if s.match[n.User] {
					rman.HealthCheck(0, 1)
					into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
				}
			}
		}
		if s.typ&Way != 0 {
			for w := range txn.Ways(store.All()) {
				if s.match[w.User] {
					rman.HealthCheck(0, 1)
					into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], w)
				}
			}
		}
		if s.typ&Relation != 0 {
			for r := range txn.Relations(store.All()) {
				if s.match[r.User] {
					rman.HealthCheck(0, 1)
					into.Relations[datatypes.UnindexedBucket] = append(into.Relations[datatypes.UnindexedBucket], r)
				}
			}
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, 0)
}

// QueryConstraint exposes user as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{match: s.match}
}

type constraint struct {
	statement.BaseConstraint
	match map[string]bool
}

// DeliversData: there's no cheap range-based shortcut without a real
// user-index DB, but it's also not as fundamentally unbounded as newer/
// changed's pure-timestamp filters — matches statements/areaquery's
// same-value fallback for "no shortcut available".
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.IDsUseful
}

// FilterCheap is a plain string-set membership check — no geometry or
// transaction lookups needed, so it belongs in the cheap phase rather than
// the expensive one.
func (c *constraint) FilterCheap(rman *resource.Manager, set *datatypes.Set) {
	var iteration uint64
	check := func() {
		if rman != nil {
			rman.HealthCheckEvery(iteration)
		}
		iteration++
	}
	keepNode := func(n datatypes.NodeSkeleton) bool { check(); return c.match[n.User] }
	keepWay := func(w datatypes.WaySkeleton) bool { check(); return c.match[w.User] }
	keepRelation := func(r datatypes.RelationSkeleton) bool { check(); return c.match[r.User] }

	set.Nodes = datatypes.FilterMap(set.Nodes, keepNode)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keepNode)
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)
	set.Relations = datatypes.FilterMap(set.Relations, keepRelation)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRelation)
}
