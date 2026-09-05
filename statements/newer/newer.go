// Package newer ports Newer_Statement (newer.cc/newer.h): the
// `(newer:"<timestamp>")` filter usable only inside `query`. Per PLAN.md
// phase 7, this is a deliberately thin port: the real engine's filter walks
// a Meta_Collector over a changelog/attic index (newer.cc's
// newer_filter_map/newer_filter_map_attic) to look up each element's true
// edit timestamp; this rewrite's store only ever holds one (current) version
// per element (datatypes.NodeSkeleton/WaySkeleton/RelationSkeleton's
// Timestamp field — see their doc comments), so the filter here is a direct
// Timestamp-field comparison instead.
//
// Deliberate simplifications (see also statements/retro's package doc for
// the broader precedent this follows):
//
//   - Timestamp parsing uses Go's time.Parse(time.RFC3339, ...) rather than
//     the real engine's bespoke Timestamp string grammar, exactly like
//     statements/retro's `than`-equivalent criterion.
//   - An empty or unparseable `than` is a static error, matching
//     newer.cc:161-163 exactly (a static error halts execution of the
//     *entire* query tree, not just this statement — an earlier draft of
//     this port treated it as a silent fallback to time.Now() reasoning
//     that "nothing in the store has a future timestamp anyway," but that's
//     not equivalent: a silent fallback lets the rest of the query run with
//     an overly strict filter instead of halting altogether, which is an
//     observable behavioral difference worth avoiding since matching the
//     real engine here costs nothing extra).
//   - An element with Timestamp == 0 (unset/unknown, per the field's
//     documented convention) never passes the filter: a Timestamp of 0
//     means "we don't know when this was edited", which can't be proven
//     newer than anything. This is a sensible interpretation for this
//     rewrite's simplified data model, not a literal C++ behavior — the
//     real engine always has a real timestamp once Meta_Collector finds a
//     metadata record at all.
package newer

import (
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func init() {
	statement.Register("newer", New)
}

// Statement is the Go port of Newer_Statement.
type Statement struct {
	statement.Base
	threshold int64 // Unix seconds
}

// New constructs a newer statement. An empty or unparseable `than` is a
// static error, matching newer.cc (see package doc comment).
func New(lineNumber int, attributes map[string]string, gs *statement.GlobalSettings) statement.Statement {
	full := map[string]string{"than": ""}
	statement.EvalAttributesArray("newer", full, attributes, gs.Errors)

	s := &Statement{}
	s.Init(lineNumber, gs.Errors, s)

	t, err := time.Parse(time.RFC3339, full["than"])
	if err != nil {
		gs.Errors.AddStaticError(`The attribute "than" must contain a timestamp exactly in the form yyyy-mm-ddThh:mm:ssZ.`)
		return s
	}
	s.threshold = t.Unix()

	return s
}

func (s *Statement) Name() string       { return "newer" }
func (s *Statement) ResultName() string { return "" }

// Execute is a literal no-op, matching newer.cc's
// `void Newer_Statement::execute(Resource_Manager& rman) {}` exactly — the
// spec explicitly calls out that `newer` standalone is a no-op, only usable
// as a filter inside `query`.
func (s *Statement) Execute(rman *resource.Manager) {}

// QueryConstraint exposes newer as a filter usable inside `query`.
func (s *Statement) QueryConstraint() statement.QueryConstraint {
	return &constraint{threshold: s.threshold}
}

type constraint struct {
	statement.BaseConstraint
	threshold int64
}

// DeliversData matches newer.cc's Newer_Constraint::delivers_data, which
// always returns ids_required.
func (c *constraint) DeliversData(rman *resource.Manager) statement.QueryFilterStrategy {
	return statement.IDsRequired
}

// FilterExpensive is the only filter phase newer.cc implements (no cheap
// prefilter): keep only elements whose Timestamp is at or after the
// threshold. See the package doc comment for why a zero Timestamp never
// passes.
func (c *constraint) FilterExpensive(stmt statement.Statement, rman *resource.Manager, set *datatypes.Set) {
	keepNode := func(n datatypes.NodeSkeleton) bool { return n.Timestamp > 0 && n.Timestamp >= c.threshold }
	keepWay := func(w datatypes.WaySkeleton) bool { return w.Timestamp > 0 && w.Timestamp >= c.threshold }
	keepRelation := func(r datatypes.RelationSkeleton) bool { return r.Timestamp > 0 && r.Timestamp >= c.threshold }

	set.Nodes = datatypes.FilterMap(set.Nodes, keepNode)
	set.AtticNodes = datatypes.FilterMap(set.AtticNodes, keepNode)
	set.Ways = datatypes.FilterMap(set.Ways, keepWay)
	set.AtticWays = datatypes.FilterMap(set.AtticWays, keepWay)
	set.Relations = datatypes.FilterMap(set.Relations, keepRelation)
	set.AtticRelations = datatypes.FilterMap(set.AtticRelations, keepRelation)
}
