package newer

import (
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/query"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func TestNameAndResultName(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	if s.Name() != "newer" {
		t.Fatalf("expected Name() == \"newer\", got %q", s.Name())
	}
	if s.ResultName() != "" {
		t.Fatalf("expected ResultName() == \"\", got %q", s.ResultName())
	}
}

// TestExecuteIsNoOp pins newer.cc's literal no-op execute(): calling it with
// a nil *resource.Manager must not panic, proving Execute never dereferences
// rman at all (a real implementation touching rman in any way would panic on
// nil).
func TestExecuteIsNoOp(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"than": "2020-01-01T00:00:00Z"}, gs)
	s.Execute(nil)
}

// TestExecuteDoesNotPublishAnything double-checks the no-op against a real
// Manager: nothing under any name is created or changed by Execute.
func TestExecuteDoesNotPublishAnything(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, store.NewMemTransaction())

	before := rman.GetSet("_")
	s.Execute(rman)
	after := rman.GetSet("_")

	if before != after {
		t.Fatalf("expected Execute to leave set %q untouched, before=%v after=%v", "_", before, after)
	}
}

func TestDeliversDataIsIDsRequired(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"than": "2020-01-01T00:00:00Z"}, gs)
	qc := s.QueryConstraint()
	if qc == nil {
		t.Fatalf("expected newer to expose a QueryConstraint")
	}
	if got := qc.DeliversData(nil); got != statement.IDsRequired {
		t.Fatalf("expected DeliversData == IDsRequired, got %v", got)
	}
}

func TestFilterExpensiveKeepsAtOrAfterThreshold(t *testing.T) {
	gs := newGS()
	threshold := time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)
	s := New(1, map[string]string{"than": threshold.Format(time.RFC3339)}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	qc := s.QueryConstraint()

	before := threshold.Add(-time.Hour).Unix()
	at := threshold.Unix()
	after := threshold.Add(time.Hour).Unix()

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Timestamp: before}, // older: dropped
		{ID: 2, Timestamp: at},     // exactly at threshold: kept
		{ID: 3, Timestamp: after},  // newer: kept
		{ID: 4, Timestamp: 0},      // unset: dropped
	}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, Timestamp: before},
		{ID: 11, Timestamp: after},
		{ID: 12, Timestamp: 0},
	}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 20, Timestamp: before},
		{ID: 21, Timestamp: after},
		{ID: 22, Timestamp: 0},
	}

	qc.FilterExpensive(nil, nil, set)

	gotNodeIDs := idsOfNodes(set.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotNodeIDs, []datatypes.ObjectID{2, 3}) {
		t.Fatalf("expected nodes {2,3} to survive, got %v", gotNodeIDs)
	}
	gotWayIDs := idsOfWays(set.Ways[datatypes.UnindexedBucket])
	if !equalIDSets(gotWayIDs, []datatypes.ObjectID{11}) {
		t.Fatalf("expected way {11} to survive, got %v", gotWayIDs)
	}
	gotRelIDs := idsOfRelations(set.Relations[datatypes.UnindexedBucket])
	if !equalIDSets(gotRelIDs, []datatypes.ObjectID{21}) {
		t.Fatalf("expected relation {21} to survive, got %v", gotRelIDs)
	}
}

// TestEmptyThanIsStaticError and TestUnparseableThanIsStaticError pin a
// fix: matching newer.cc:161-163 exactly, an empty or unparseable `than` is
// a static error (which halts the whole query tree's execution), not a
// silent fallback to time.Now() — those aren't equivalent, since a silent
// fallback would let the rest of the query run anyway with an overly
// strict filter instead of halting. See the package doc comment.
func TestEmptyThanIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected empty than to be a static error")
	}
}

func TestUnparseableThanIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"than": "not-a-timestamp"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unparseable than to be a static error")
	}
}

// TestIntegrationInsideQuery proves newer actually composes as a
// QueryConstraint inside a real query.Statement, matching the integration
// pattern statements/query's own tests use for bbox-query/around/id-query/
// polygon-query/area-query.
func TestIntegrationInsideQuery(t *testing.T) {
	tx := store.NewMemTransaction()
	threshold := time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: threshold.Add(time.Hour).Unix()})  // newer: kept
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: threshold.Add(-time.Hour).Unix()}) // older: dropped
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Timestamp: 0})                                // unset: dropped

	gs := newGS()
	qs := query.New(1, map[string]string{"type": "node"}, gs)
	nw := New(1, map[string]string{"than": threshold.Format(time.RFC3339)}, gs)
	qs.AddStatement(nw, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	qs.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (newer than threshold), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func idsOfNodes(ns []datatypes.NodeSkeleton) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for _, n := range ns {
		ids = append(ids, n.ID)
	}
	return ids
}

func idsOfWays(ws []datatypes.WaySkeleton) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for _, w := range ws {
		ids = append(ids, w.ID)
	}
	return ids
}

func idsOfRelations(rs []datatypes.RelationSkeleton) []datatypes.ObjectID {
	var ids []datatypes.ObjectID
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	return ids
}

func equalIDSets(a, b []datatypes.ObjectID) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[datatypes.ObjectID]bool, len(a))
	for _, id := range a {
		seen[id] = true
	}
	for _, id := range b {
		if !seen[id] {
			return false
		}
	}
	return true
}
