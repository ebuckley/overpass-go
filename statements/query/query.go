// Package query ports Query_Statement and Has_Kv_Statement (query.cc/
// query.h): the `query` QL statement (`node[amenity=cafe](bbox);` etc.) and
// its leaf `has-kv` tag-predicate child. This is the highest-complexity,
// highest-coverage statement in the C++ engine (178 golden test cases per
// the rewrite spec) but, per PLAN.md phase 3, is deliberately NOT a
// line-by-line port of query.cc's multi-phase collect/get_data/
// apply_all_filters pipeline — that machinery exists to drive
// Block_Backend's tile-indexed range scans, which don't exist in this
// rewrite (Phase 2 precedent: statements deposit results under
// datatypes.UnindexedBucket against a full-scan store.Transaction). Instead
// Execute does, per selected element type: try a constraint's data-collect
// hook, else id-restrict-or-full-scan, then FilterCheap, then the has-kv tag
// predicate, then FilterExpensive — the same shape as the C++ pipeline,
// collapsed to one pass since there's no chunked/tile-indexed reader to
// stream through.
//
// Documented simplifications (deliberate, not accidental):
//
//   - The key_union OR-merge-per-key quirk (query.cc:474-483, where several
//     positive has-kv clauses on the *same* key get OR'd together rather
//     than AND'd — an artifact of the tile-indexed tag scan) is NOT
//     reproduced. Every has-kv child is instead an independent, AND'd
//     predicate — the ordinary, spec-documented user-facing contract for
//     `[k1=v1][k2=v2]`.
//   - The bare-key + modv="not" quirk (query.cc's add_statement, final
//     `else keys.push_back(...)` branch, which ignores `straight` entirely
//     for a bare key with no value/regex) is NOT reproduced. This rewrite
//     gives it the sensible meaning instead: "element must not have this
//     key at all". This looks like a C++ engine oversight rather than
//     load-bearing behavior, and the spec's quirk catalog doesn't call it
//     out as something to preserve.
//   - The "Filters too weak" runtime soft error (query.cc:1155/1189/1251),
//     which exists to protect a production server from an unbounded
//     full-table scan, has no analogue here: this rewrite's full-scan
//     store.Transaction is a test/scratch backend with no such
//     production-safety concern. Revisit once a real indexed backend
//     exists.
//   - type="area" answers with closed ways, and with nothing else. That is
//     not a simplification: query.cc:72-76 sets QUERY_AREA | QUERY_WAY |
//     QUERY_CLOSED_WAY for it, so the C++ answers with the closed ways of the
//     element database plus whatever the AREAS index holds, and
//     query.cc:1252-1261 swallows an ENOENT on that index. With no area
//     database prepared — the configuration the C++'s own implicit-area
//     corpus tests, and the one this rewrite is always in — the two halves
//     agree exactly. See PLAN.md Phase 19.
//   - type="derived" is accepted at parse time but yields no results at
//     Execute time: no derived-element producer exists yet.
//   - Multi-chunk streaming / progress reporting (set_progress,
//     Collect_Items chunked reads) isn't implemented — irrelevant without a
//     real indexed backend; each type's full working set is processed in
//     one pass.
//   - Step 1 (constraint-provided collection via CollectNodes/Collect) is
//     wired up as a forward-compatibility hook mirroring query.cc:792-826,
//     even though no Phase 2 constraint currently overrides it (every one
//     inherits statement.BaseConstraint's `return false`), so it's
//     presently dead code. This means a future statement that *does*
//     implement it (e.g. `recurse`) won't require touching this file.
package query

import (
	"regexp"
	"strconv"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/bboxquery"
	"github.com/ebuckley/overpass-go/store"
)

// Type bitmask constants, mirroring query.h's QUERY_* constants.
const (
	Node      = 1
	Way       = 2
	ClosedWay = 4
	Relation  = 8
	Derived   = 16
	Area      = 32
)

func init() {
	statement.Register("query", New)
	statement.Register("has-kv", NewHasKv)
}

// ---------------------------------------------------------------------
// has-kv
// ---------------------------------------------------------------------

// HasKv is the Go port of Has_Kv_Statement: a single tag-predicate clause,
// only ever meaningful as a direct child of `query` (see
// Statement.AddStatement, which classifies it structurally rather than via
// QueryConstraint — has-kv's own QueryConstraint is always nil).
type HasKv struct {
	statement.Base
	k, v          string
	keyRegex      *regexp.Regexp
	valueRegex    *regexp.Regexp
	straight      bool
	caseSensitive bool
}

// NewHasKv constructs a has-kv statement. Bad attributes are recorded as
// static errors on gs.Errors; construction always finishes normally (§1.1)
// — no panic on bad input. Validation order matches Has_Kv_Statement's
// constructor (query.cc:1296-1395) exactly.
func NewHasKv(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"k": "", "regk": "", "v": "", "regv": "", "modv": "", "case": "sensitive"}
	statement.EvalAttributesArray("has-kv", full, attributes, gs.Errors)

	h := &HasKv{straight: true}
	h.Init(lineNumber, gs.Errors, h)

	k, v, regk, regv := full["k"], full["v"], full["regk"], full["regv"]

	if k == "" && regk == "" {
		gs.Errors.AddStaticError(`For the attribute "k" of the element "has-kv" the only allowed values are non-empty strings.`)
	}

	if full["case"] != "ignore" {
		if full["case"] != "sensitive" {
			gs.Errors.AddStaticError(`For the attribute "case" of the element "has-kv" the only allowed values are "sensitive" or "ignore".`)
		}
		h.caseSensitive = true
	}

	if regk != "" {
		if k != "" {
			gs.Errors.AddStaticError(`In the element "has-kv" only one of the attributes "k" and "regk" can be nonempty.`)
		}
		if v != "" {
			gs.Errors.AddStaticError(`In the element "has-kv" the attribute "regk" must be combined with "regv".`)
		}
		if re, err := compileRegex(regk, h.caseSensitive); err != nil {
			gs.Errors.AddStaticError(`Invalid regular expression: "` + regk + `"`)
		} else {
			h.keyRegex = re
			k = regk
		}
	}
	h.k = k

	if regv != "" {
		if v != "" {
			gs.Errors.AddStaticError(`In the element "has-kv" only one of the attributes "v" and "regv" can be nonempty.`)
		}
		if re, err := compileRegex(regv, h.caseSensitive); err != nil {
			gs.Errors.AddStaticError(`Invalid regular expression: "` + regv + `"`)
		} else {
			h.valueRegex = re
			v = regv
		}
	}
	h.v = v

	switch full["modv"] {
	case "":
		// no-op: straight stays true
	case "not":
		if regk == "" {
			h.straight = false
		} else {
			gs.Errors.AddStaticError(`In the element "has-kv" regular expressions on keys cannot be combined with negation.`)
		}
	default:
		gs.Errors.AddStaticError(`In the element "has-kv" the attribute "modv" can only be empty or std::set to "not".`)
	}

	return h
}

// compileRegex compiles pattern as a Go regexp, case-insensitively
// (prefixing with "(?i)") whenever caseSensitive is false, i.e. has-kv's
// case="ignore".
func compileRegex(pattern string, caseSensitive bool) (*regexp.Regexp, error) {
	if !caseSensitive {
		pattern = "(?i)" + pattern
	}
	return regexp.Compile(pattern)
}

func (h *HasKv) Name() string                   { return "has-kv" }
func (h *HasKv) ResultName() string             { return "" }
func (h *HasKv) Execute(rman *resource.Manager) {}

// Key is Has_Kv_Statement::get_key: "" whenever a key regex is in play.
func (h *HasKv) Key() string {
	if h.keyRegex != nil {
		return ""
	}
	return h.k
}

// KeyRegex is Has_Kv_Statement::get_key_regex.
func (h *HasKv) KeyRegex() *regexp.Regexp { return h.keyRegex }

// Value is Has_Kv_Statement::get_value: "" whenever a value regex is in play.
func (h *HasKv) Value() string {
	if h.valueRegex != nil {
		return ""
	}
	return h.v
}

// ValueRegex is Has_Kv_Statement::get_regex.
func (h *HasKv) ValueRegex() *regexp.Regexp { return h.valueRegex }

// Straight is Has_Kv_Statement::get_straight: false iff modv="not" (and no
// key regex — that combination is a static error, see NewHasKv).
func (h *HasKv) Straight() bool { return h.straight }

// CaseSensitive reports whether plain/regex matching is case-sensitive
// (true unless case="ignore").
func (h *HasKv) CaseSensitive() bool { return h.caseSensitive }

// ---------------------------------------------------------------------
// query's tag-predicate machinery (built up by Statement.AddStatement from
// has-kv children; see the package doc comment for the two C++ quirks
// deliberately not reproduced here)
// ---------------------------------------------------------------------

// kv is a plain key=value pair.
type kv struct {
	Key, Value string
}

// keyRegexValue pairs a fixed key with a value regex (has-kv's k[+regv] form).
type keyRegexValue struct {
	Key   string
	Value *regexp.Regexp
}

// regKeyValue pairs a key regex with an optional value regex (has-kv's
// regk[+regv] form). Value is nil when regk was given without regv, meaning
// "any value" — the key still has to be present and match the key regex.
type regKeyValue struct {
	Key   *regexp.Regexp
	Value *regexp.Regexp
}

// tagPredicate is the AND-of-all-has-kv-children predicate set built up by
// Statement.AddStatement, evaluated per element (node/way/relation).
type tagPredicate struct {
	keysPresent []string
	keysAbsent  []string

	keyValues  []kv
	keyNValues []kv

	keyRegexValues  []keyRegexValue
	keyNRegexValues []keyRegexValue

	regKeyValues []regKeyValue
}

func (p *tagPredicate) empty() bool {
	return len(p.keysPresent) == 0 && len(p.keysAbsent) == 0 &&
		len(p.keyValues) == 0 && len(p.keyNValues) == 0 &&
		len(p.keyRegexValues) == 0 && len(p.keyNRegexValues) == 0 &&
		len(p.regKeyValues) == 0
}

func (p *tagPredicate) matches(tags map[string]string) bool {
	for _, k := range p.keysPresent {
		if _, ok := tags[k]; !ok {
			return false
		}
	}
	for _, k := range p.keysAbsent {
		if _, ok := tags[k]; ok {
			return false
		}
	}
	for _, c := range p.keyValues {
		if tags[c.Key] != c.Value {
			return false
		}
	}
	for _, c := range p.keyNValues {
		if v, ok := tags[c.Key]; ok && v == c.Value {
			return false
		}
	}
	for _, c := range p.keyRegexValues {
		v, ok := tags[c.Key]
		if !ok || !c.Value.MatchString(v) {
			return false
		}
	}
	for _, c := range p.keyNRegexValues {
		if v, ok := tags[c.Key]; ok && c.Value.MatchString(v) {
			return false
		}
	}
	for _, c := range p.regKeyValues {
		matched := false
		for k, v := range tags {
			if c.Key.MatchString(k) && (c.Value == nil || c.Value.MatchString(v)) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------
// query
// ---------------------------------------------------------------------

// Statement is the Go port of Query_Statement. It does not implement
// QueryConstraint (inherits statement.Base's nil default) — the C++
// Query_Statement doesn't override get_query_constraint() either, so a
// `query` nested inside another `query` isn't itself usable as a filter.
type Statement struct {
	statement.Base
	into string
	typ  int

	pred tagPredicate

	constraints   []statement.QueryConstraint
	substatements []statement.Statement
}

// New constructs a query statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
//
// It also ports query.cc:86-89: when the root installed a valid global bbox,
// New builds the equivalent bbox-query and adds only its query constraint.
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"into": "_", "type": ""}
	statement.EvalAttributesArray("query", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	switch full["type"] {
	case "node":
		s.typ = Node
	case "way":
		s.typ = Way
	case "relation":
		s.typ = Relation
	case "derived":
		s.typ = Derived
	case "nwr":
		s.typ = Node | Way | Relation
	case "nw":
		s.typ = Node | Way
	case "wr":
		s.typ = Way | Relation
	case "nr":
		s.typ = Node | Relation
	case "area":
		s.typ = Area | Way | ClosedWay
	default:
		gs.Errors.AddStaticError(`For the attribute "type" of the element "query" the only allowed values are "node", "way", "relation", "nwr", "nw", "wr", "nr", or "area".`)
	}

	// Query_Statement injects the root's global bbox as a bbox-query
	// constraint (query.cc:86-89). It is not a substatement, so it limits this
	// query but has no standalone execution or output effect.
	if bbox := gs.GlobalBBox; bbox != nil && bbox.Valid() {
		global := bboxquery.New(lineNumber, map[string]string{
			"s": formatCoord(bbox.South),
			"w": formatCoord(bbox.West),
			"n": formatCoord(bbox.North),
			"e": formatCoord(bbox.East),
		}, gs)
		s.constraints = append(s.constraints, global.QueryConstraint())
	}

	return s
}

func formatCoord(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func (s *Statement) Name() string       { return "query" }
func (s *Statement) ResultName() string { return s.into }

// AddStatement classifies has-kv children into the AND'd tagPredicate (see
// the package doc comment for the two quirks deliberately not reproduced)
// and every other child by its QueryConstraint, mirroring query.cc:100-149.
func (s *Statement) AddStatement(child statement.Statement, text string) {
	if hk, ok := child.(*HasKv); ok {
		s.substatements = append(s.substatements, child)
		switch {
		case hk.Value() != "":
			if hk.Straight() {
				s.pred.keyValues = append(s.pred.keyValues, kv{hk.Key(), hk.Value()})
			} else {
				s.pred.keyNValues = append(s.pred.keyNValues, kv{hk.Key(), hk.Value()})
			}
		case hk.KeyRegex() != nil:
			// has-kv's constructor statically rejects regk combined with
			// modv="not", so hk.Straight() is always true here.
			s.pred.regKeyValues = append(s.pred.regKeyValues, regKeyValue{hk.KeyRegex(), hk.ValueRegex()})
		case hk.ValueRegex() != nil:
			if hk.Straight() {
				s.pred.keyRegexValues = append(s.pred.keyRegexValues, keyRegexValue{hk.Key(), hk.ValueRegex()})
			} else {
				s.pred.keyNRegexValues = append(s.pred.keyNRegexValues, keyRegexValue{hk.Key(), hk.ValueRegex()})
			}
		default:
			// Bare key, no value/regex: unlike query.cc's add_statement
			// (which funnels this case to `keys` regardless of `straight`
			// — a quirk we deliberately don't reproduce, see package doc),
			// we honor modv="not" here with the sensible meaning: the
			// element must not have this key at all.
			if hk.Straight() {
				s.pred.keysPresent = append(s.pred.keysPresent, hk.Key())
			} else {
				s.pred.keysAbsent = append(s.pred.keysAbsent, hk.Key())
			}
		}
		return
	}

	if qc := child.QueryConstraint(); qc != nil {
		s.constraints = append(s.constraints, qc)
		s.substatements = append(s.substatements, child)
		return
	}

	s.Errors.AddStaticError(statement.SubstatementError(s.Name(), child.Name()))
}

// Execute runs, for each of node/way/relation selected by s.typ: constraint
// collection (step 1), id-restrict-or-full-scan (step 2), FilterCheap (step
// 3), the AND'd has-kv tag predicate (step 4), FilterExpensive (step 5),
// then unions the type's working set into the overall result (step 6). See
// the package doc comment for what is deliberately not ported from
// query.cc's execute() (chunked streaming and "filters too weak").
func (s *Statement) Execute(rman *resource.Manager) {
	result := datatypes.NewSet()
	txn := rman.Transaction()

	if s.typ&Node != 0 {
		s.processType(rman, txn, Node, result)
	}
	if s.typ&Way != 0 {
		s.processType(rman, txn, Way, result)
	}
	if s.typ&Relation != 0 {
		s.processType(rman, txn, Relation, result)
	}

	rman.SwapSet(s.into, result)
	rman.HealthCheck(0, 0)
}

// isClosedWay is filter_elems_for_closed_ways' own test
// (collect_members.h:872): a way with at least one node reference whose first
// and last references are the same.
func isClosedWay(w datatypes.WaySkeleton) bool {
	return len(w.NodeRefs) > 0 && w.NodeRefs[0] == w.NodeRefs[len(w.NodeRefs)-1]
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
	for _, v := range set.AtticNodes {
		n += uint64(len(v))
	}
	for _, v := range set.AtticWays {
		n += uint64(len(v))
	}
	for _, v := range set.AtticRelations {
		n += uint64(len(v))
	}
	return n
}

// processType runs the six-step pipeline documented on Execute for one
// element type and merges its working set into result.
func (s *Statement) processType(rman *resource.Manager, txn store.Transaction, elemType int, result *datatypes.Set) {
	set := datatypes.NewSet()

	// Step 1: constraint-provided collection (forward-compat hook; see
	// package doc comment — presently dead code).
	if !s.collectViaConstraints(rman, elemType, set) {
		// Step 2: id-restrict-or-full-scan.
		if ids, ok := s.restrictedIDs(rman, elemType); ok {
			s.fetchByIDs(rman, txn, elemType, ids, set)
		} else if txn != nil {
			s.fullScan(rman, txn, elemType, set)
		}
	}

	// Step 2b: closed-way filtering, which type="area" asks for
	// (query.cc:970-971 and :1208-1212, filter_elems_for_closed_ways in
	// collect_members.h:864-877). It runs on what was just collected, before
	// any filter does.
	if elemType == Way && s.typ&ClosedWay != 0 {
		set.Ways = datatypes.FilterMap(set.Ways, isClosedWay)
		set.AtticWays = datatypes.FilterMap(set.AtticWays, isClosedWay)
	}

	// Step 3: FilterCheap.
	for _, c := range s.constraints {
		c.FilterCheap(rman, set)
	}

	// Step 4: the AND'd has-kv tag predicate.
	s.applyTagFilters(rman, set)

	// Step 5: FilterExpensive.
	for _, c := range s.constraints {
		c.FilterExpensive(s, rman, set)
	}

	// Step 6: union into the overall result. Each type's working set is
	// built fresh above, so its UnindexedBucket-keyed maps can't collide
	// with another type's — a direct assign is enough (see package doc
	// comment / PLAN.md phase 2 on UnindexedBucket).
	mergeTypeInto(result, elemType, set)
}

// collectViaConstraints is step 1: mirrors query.cc:792-826's
// collect_nodes/collect_elems. See the package doc comment — no Phase 2
// constraint overrides CollectNodes/Collect, so this is presently dead code,
// wired up for the next statement that does.
func (s *Statement) collectViaConstraints(rman *resource.Manager, elemType int, set *datatypes.Set) bool {
	for _, c := range s.constraints {
		switch elemType {
		case Node:
			if c.CollectNodes(rman, set, nil, false) {
				return true
			}
		case Way, Relation:
			if c.Collect(rman, set, nil, false) {
				return true
			}
		}
	}
	return false
}

// restrictedIDs is step 2's id-gathering half: the intersection of every
// constraint's GetNodeIDs/GetWayIDs/GetRelationIDs, mirroring
// Id_Constraint::restrict_to. ok is false when no constraint provided ids at
// all (meaning: no restriction, i.e. full scan).
func (s *Statement) restrictedIDs(rman *resource.Manager, elemType int) (ids []datatypes.ObjectID, ok bool) {
	for _, c := range s.constraints {
		var got []datatypes.ObjectID
		var gotOK bool
		switch elemType {
		case Node:
			got, gotOK = c.GetNodeIDs(rman)
		case Way:
			got, gotOK = c.GetWayIDs(rman)
		case Relation:
			got, gotOK = c.GetRelationIDs(rman)
		}
		if !gotOK {
			continue
		}
		if !ok {
			ids, ok = got, true
		} else {
			ids = intersectIDs(ids, got)
		}
	}
	return ids, ok
}

func intersectIDs(a, b []datatypes.ObjectID) []datatypes.ObjectID {
	present := make(map[datatypes.ObjectID]bool, len(b))
	for _, id := range b {
		present[id] = true
	}
	var result []datatypes.ObjectID
	for _, id := range a {
		if present[id] {
			result = append(result, id)
		}
	}
	return result
}

// fetchByIDs is step 2's read half: one id-restricted scan per element type,
// which is the discrete range read the C++ does here
// (query.cc:1141-1160). Every id list that reaches this point came from
// id-query's constraint and is therefore already ascending, so a scan
// delivers them in the order the per-id loop before it did.
func (s *Statement) fetchByIDs(rman *resource.Manager, txn store.Transaction, elemType int, ids []datatypes.ObjectID, set *datatypes.Set) {
	if txn == nil {
		return
	}
	switch elemType {
	case Node:
		for n := range store.NodesByIDs(txn, ids) {
			if s.pred.empty() || s.pred.matches(n.Tags) {
				rman.HealthCheck(0, 1)
				set.Nodes[datatypes.UnindexedBucket] = append(set.Nodes[datatypes.UnindexedBucket], n)
			}
		}
	case Way:
		for w := range store.WaysByIDs(txn, ids) {
			if s.pred.empty() || s.pred.matches(w.Tags) {
				rman.HealthCheck(0, 1)
				set.Ways[datatypes.UnindexedBucket] = append(set.Ways[datatypes.UnindexedBucket], w)
			}
		}
	case Relation:
		for rel := range store.RelationsByIDs(txn, ids) {
			if s.pred.empty() || s.pred.matches(rel.Tags) {
				rman.HealthCheck(0, 1)
				set.Relations[datatypes.UnindexedBucket] = append(set.Relations[datatypes.UnindexedBucket], rel)
			}
		}
	}
}

func (s *Statement) fullScan(rman *resource.Manager, txn store.Transaction, elemType int, set *datatypes.Set) {
	switch elemType {
	case Node:
		for n := range txn.Nodes(store.All()) {
			if s.pred.empty() || s.pred.matches(n.Tags) {
				rman.HealthCheck(0, 1)
				set.Nodes[datatypes.UnindexedBucket] = append(set.Nodes[datatypes.UnindexedBucket], n)
			}
		}
	case Way:
		for w := range txn.Ways(store.All()) {
			if s.pred.empty() || s.pred.matches(w.Tags) {
				rman.HealthCheck(0, 1)
				set.Ways[datatypes.UnindexedBucket] = append(set.Ways[datatypes.UnindexedBucket], w)
			}
		}
	case Relation:
		for rel := range txn.Relations(store.All()) {
			if s.pred.empty() || s.pred.matches(rel.Tags) {
				rman.HealthCheck(0, 1)
				set.Relations[datatypes.UnindexedBucket] = append(set.Relations[datatypes.UnindexedBucket], rel)
			}
		}
	}
}

func (s *Statement) applyTagFilters(rman *resource.Manager, set *datatypes.Set) {
	if s.pred.empty() {
		return
	}
	var iteration uint64
	check := func() { rman.HealthCheckEvery(iteration); iteration++ }
	set.Nodes = datatypes.FilterMap(set.Nodes, func(n datatypes.NodeSkeleton) bool { check(); return s.pred.matches(n.Tags) })
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, func(n datatypes.NodeSkeleton) bool { check(); return s.pred.matches(n.Tags) })
	set.Ways = datatypes.FilterMap(set.Ways, func(w datatypes.WaySkeleton) bool { check(); return s.pred.matches(w.Tags) })
	set.AtticWays = datatypes.FilterMap(set.AtticWays, func(w datatypes.WaySkeleton) bool { check(); return s.pred.matches(w.Tags) })
	set.Relations = datatypes.FilterMap(set.Relations, func(rel datatypes.RelationSkeleton) bool { check(); return s.pred.matches(rel.Tags) })
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, func(rel datatypes.RelationSkeleton) bool { check(); return s.pred.matches(rel.Tags) })
}

func mergeTypeInto(result *datatypes.Set, elemType int, set *datatypes.Set) {
	switch elemType {
	case Node:
		result.Nodes = set.Nodes
		result.AtticNodes = set.AtticNodes
	case Way:
		result.Ways = set.Ways
		result.AtticWays = set.AtticWays
	case Relation:
		result.Relations = set.Relations
		result.AtticRelations = set.AtticRelations
	}
}
