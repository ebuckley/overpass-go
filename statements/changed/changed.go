// Package changed ports Changed_Statement (changed.cc/changed.h): the
// `changed`/`(changed:"...")` statement that (in the real engine) reports
// every element touched within a `(since, until]` window (see matches' doc
// comment for why this is exclusive-since/inclusive-until rather than the
// more intuitive-looking half-open convention) by consulting a changelog
// index. Per PLAN.md phase 7, this is a deliberately thin port —
// changed.cc is the most branch-heavy statement in the C++ suite precisely
// because it reconciles a changelog-DB range scan
// (collect_changed_elements/Block_Backend<Timestamp,...>) with diff-mode and
// attic-mode timestamp arithmetic (Changed_Statement::get_since/get_until's
// diff-from/diff-to/desired-timestamp branching) that has no counterpart in
// this rewrite's single-current-version data model. Instead this package
// does a direct Timestamp-field range check against
// datatypes.NodeSkeleton/WaySkeleton/RelationSkeleton's Timestamp field (see
// their doc comments) — the same substitution statements/newer makes for
// `newer`.
//
// Deliberately NOT ported (all changelog/diff-mode-specific, per PLAN.md
// phase 7's scoping):
//
//   - The "auto" timestamp keyword (changed.cc:278-279's QL-only default,
//     resolved via Changed_Statement::get_since/get_until's diff-mode/
//     attic-mode/present-mode branching against rman.get_diff_from_timestamp/
//     get_diff_to_timestamp/get_desired_timestamp — none of which exist in
//     this rewrite's resource.Manager).
//   - behave_trivial (changed.cc:285-286's since="init" special case, which
//     changes Changed_Constraint::filter into a no-op).
//   - diff/attic-mode branching generally — this rewrite has no diff-mode or
//     attic/desired-timestamp concept anywhere yet.
//   - area_query_exists tracking (changed.h:59, a static flag consulted
//     elsewhere in the real engine's area subsystem; moot here).
//
// Timestamp parsing uses Go's time.Parse(time.RFC3339, ...), the same
// substitution statements/retro and statements/newer already establish for
// the real engine's bespoke Timestamp grammar. Unlike newer's `than` (whose
// C++ counterpart's own default reasoning this rewrite already diverges
// from, see statements/newer's package doc), an unparseable non-empty
// since/until here IS a static error — changed's since/until are ordinary
// user-supplied range bounds, not a "filter out everything by default"
// sentinel.
package changed

import (
	"math"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func init() {
	statement.Register("changed", New)
}

// Statement is the Go port of Changed_Statement.
type Statement struct {
	statement.Base
	into                 string
	sinceUnix, untilUnix int64 // Unix seconds; range is (sinceUnix, untilUnix] — see matches' doc comment
}

// New constructs a changed statement. Bad attributes are recorded as static
// errors on gs.Errors; construction always finishes normally (§1.1).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"since": "", "until": "", "into": "_"}
	statement.EvalAttributesArray("changed", full, attributes, gs.Errors)

	s := &Statement{into: full["into"]}
	s.Init(lineNumber, gs.Errors, s)

	// Empty since = no lower bound: every element with a known (nonzero)
	// Timestamp passes the lower-bound check.
	s.sinceUnix = 0
	if full["since"] != "" {
		if t, err := time.Parse(time.RFC3339, full["since"]); err != nil {
			gs.Errors.AddStaticError(`changed: attribute "since" must be a valid RFC3339 timestamp.`)
		} else {
			s.sinceUnix = t.Unix()
		}
	}

	// Empty until = no upper bound: use math.MaxInt64 rather than time.Now(),
	// so the bound stays genuinely open-ended (and testable) rather than
	// silently capped at construction time.
	s.untilUnix = math.MaxInt64
	if full["until"] != "" {
		if t, err := time.Parse(time.RFC3339, full["until"]); err != nil {
			gs.Errors.AddStaticError(`changed: attribute "until" must be a valid RFC3339 timestamp.`)
		} else {
			s.untilUnix = t.Unix()
		}
	}

	return s
}

func (s *Statement) Name() string       { return "changed" }
func (s *Statement) ResultName() string { return s.into }

// matches is the shared (since, until] range predicate: since is EXCLUSIVE
// and until is INCLUSIVE — this looks backwards next to the usual
// half-open-range convention, but it's what changed.cc's own two-argument
// case actually does: Changed_Statement::get_since/get_until both add 1 to
// the raw attribute value before the underlying range scan
// (changed.cc:349's `return since + 1;` and :391's `return until + 1;`),
// which in terms of the raw since/until values means an element with
// Timestamp == since is excluded and one with Timestamp == until is
// included. Ported to match exactly, even though it inverts the more
// intuitive [since, until) reading — this was caught by independent review
// against an earlier draft that had it backwards. A zero/unset Timestamp
// never matches regardless of bounds (nothing is "known to have changed"
// without a real timestamp — same reasoning statements/newer's
// FilterExpensive already documents).
func matches(ts, sinceUnix, untilUnix int64) bool {
	return ts > 0 && ts > sinceUnix && ts <= untilUnix
}

// Execute full-scans every node/way/relation in the current Transaction
// (matching this rewrite's established full-scan pattern, e.g.
// statements/bboxquery) and keeps only those whose Timestamp falls in
// (sinceUnix, untilUnix] — see matches' doc comment.
func (s *Statement) Execute(rman *resource.Manager) {
	into := datatypes.NewSet()
	if txn := rman.Transaction(); txn != nil {
		for n := range txn.Nodes(store.All()) {
			if matches(n.Timestamp, s.sinceUnix, s.untilUnix) {
				rman.HealthCheck(0, 1)
				into.Nodes[datatypes.UnindexedBucket] = append(into.Nodes[datatypes.UnindexedBucket], n)
			}
		}
		for w := range txn.Ways(store.All()) {
			if matches(w.Timestamp, s.sinceUnix, s.untilUnix) {
				rman.HealthCheck(0, 1)
				into.Ways[datatypes.UnindexedBucket] = append(into.Ways[datatypes.UnindexedBucket], w)
			}
		}
		for r := range txn.Relations(store.All()) {
			if matches(r.Timestamp, s.sinceUnix, s.untilUnix) {
				rman.HealthCheck(0, 1)
				into.Relations[datatypes.UnindexedBucket] = append(into.Relations[datatypes.UnindexedBucket], r)
			}
		}
	}
	rman.SwapSet(s.into, into)
	rman.HealthCheck(0, 0)
}

// QueryConstraint exposes changed as a filter usable inside `query`,
// matching changed.h:55's get_query_constraint().
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{sinceUnix: s.sinceUnix, untilUnix: s.untilUnix}
}

type constraint struct {
	statement.BaseConstraint
	sinceUnix, untilUnix int64
}

// DeliversData matches Changed_Constraint::delivers_data, which always
// returns ids_required.
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.IDsRequired
}

// FilterExpensive applies the same (since, until] range-keep logic as
// Execute, via datatypes.FilterMap.
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	var iteration uint64
	check := func() {
		if rman != nil {
			rman.HealthCheckEvery(iteration)
		}
		iteration++
	}
	keepNode := func(n datatypes.NodeSkeleton) bool { check(); return matches(n.Timestamp, c.sinceUnix, c.untilUnix) }
	keepWay := func(w datatypes.WaySkeleton) bool { check(); return matches(w.Timestamp, c.sinceUnix, c.untilUnix) }
	keepRelation := func(r datatypes.RelationSkeleton) bool {
		check()
		return matches(r.Timestamp, c.sinceUnix, c.untilUnix)
	}

	set.Nodes = datatypes.FilterMap(set.Nodes, keepNode)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keepNode)
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)
	set.Relations = datatypes.FilterMap(set.Relations, keepRelation)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRelation)
}
