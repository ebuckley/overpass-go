package changed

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

const (
	sinceStr = "2020-01-01T00:00:00Z"
	untilStr = "2020-06-01T00:00:00Z"
)

func mustUnix(t *testing.T, s string) int64 {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("bad fixture timestamp %q: %v", s, err)
	}
	return tm.Unix()
}

func TestNameAndResultName(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	if s.Name() != "changed" {
		t.Fatalf("expected Name() == \"changed\", got %q", s.Name())
	}
	if s.ResultName() != "_" {
		t.Fatalf("expected default ResultName() == \"_\", got %q", s.ResultName())
	}

	gs2 := newGS()
	s2 := New(1, map[string]string{"into": "foo"}, gs2)
	if s2.ResultName() != "foo" {
		t.Fatalf("expected ResultName() == %q, got %q", "foo", s2.ResultName())
	}
}

func TestUnparseableSinceIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"since": "not-a-timestamp"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an unparseable since to record a static error")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `changed: attribute "since" must be a valid RFC3339 timestamp.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact since error wording, got %v", gs.Errors.StaticErrors())
	}
}

func TestUnparseableUntilIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"until": "not-a-timestamp"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an unparseable until to record a static error")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `changed: attribute "until" must be a valid RFC3339 timestamp.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact until error wording, got %v", gs.Errors.StaticErrors())
	}
}

func TestEmptySinceAndUntilMatchEveryNonZeroTimestamp(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: 1})                     // ancient but nonzero: kept
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: mustUnix(t, untilStr)}) // arbitrary nonzero: kept
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Timestamp: 0})                     // unset: dropped

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected 2 nodes with nonzero timestamps to match, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestExecuteKeepsOnlyElementsInRange(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"since": sinceStr, "until": untilStr}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	since := mustUnix(t, sinceStr)
	until := mustUnix(t, untilStr)
	before := since - 1
	atSince := since
	inside := since + 1

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: before})  // before since: dropped
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: atSince}) // exactly since: dropped (exclusive)
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Timestamp: inside})  // inside range: kept
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Timestamp: until})   // exactly until: kept (inclusive)
	tx.PutNode(datatypes.NodeSkeleton{ID: 5, Timestamp: until + 1000})
	tx.PutNode(datatypes.NodeSkeleton{ID: 6, Timestamp: 0}) // unset: always dropped

	tx.PutWay(datatypes.WaySkeleton{ID: 10, Timestamp: inside})
	tx.PutWay(datatypes.WaySkeleton{ID: 11, Timestamp: before})

	tx.PutRelation(datatypes.RelationSkeleton{ID: 20, Timestamp: inside})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 21, Timestamp: until + 1000})

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	gotNodeIDs := idsOfNodes(got.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotNodeIDs, []datatypes.ObjectID{3, 4}) {
		t.Fatalf("expected nodes {3,4} to survive, got %v", gotNodeIDs)
	}
	gotWayIDs := idsOfWays(got.Ways[datatypes.UnindexedBucket])
	if !equalIDSets(gotWayIDs, []datatypes.ObjectID{10}) {
		t.Fatalf("expected way {10} to survive, got %v", gotWayIDs)
	}
	gotRelIDs := idsOfRelations(got.Relations[datatypes.UnindexedBucket])
	if !equalIDSets(gotRelIDs, []datatypes.ObjectID{20}) {
		t.Fatalf("expected relation {20} to survive, got %v", gotRelIDs)
	}
}

// TestSinceExclusiveUntilInclusiveBoundary pins a fix: an earlier draft of
// this port had the boundary direction backwards (since inclusive, until
// exclusive — the more intuitive-looking half-open-range convention). The
// real engine's two-argument since/until case (changed.cc:349's
// `return since + 1;`, :391's `return until + 1;`) is the opposite: an
// element with Timestamp == since is EXCLUDED, one with Timestamp == until
// is INCLUDED. Caught by independent review against the C++ source.
func TestSinceExclusiveUntilInclusiveBoundary(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"since": sinceStr, "until": untilStr}, gs)
	since := mustUnix(t, sinceStr)
	until := mustUnix(t, untilStr)

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: since}) // == since: dropped
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: until}) // == until: kept

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 2 {
		t.Fatalf("expected only node 2 (since is exclusive, until is inclusive), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestDeliversDataIsIDsRequired(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	qc := s.QueryConstraint()
	if qc == nil {
		t.Fatalf("expected changed to expose a QueryConstraint")
	}
	if got := qc.DeliversData(nil); got != statement.IDsRequired {
		t.Fatalf("expected DeliversData == IDsRequired, got %v", got)
	}
}

func TestQueryConstraintFilterExpensiveMatchesExecuteSemantics(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"since": sinceStr, "until": untilStr}, gs)
	qc := s.QueryConstraint()

	since := mustUnix(t, sinceStr)
	until := mustUnix(t, untilStr)

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Timestamp: since - 1},
		{ID: 2, Timestamp: since},
		{ID: 3, Timestamp: until},
		{ID: 4, Timestamp: 0},
	}
	qc.FilterExpensive(nil, nil, set)

	gotIDs := idsOfNodes(set.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotIDs, []datatypes.ObjectID{3}) {
		t.Fatalf("expected only node 3 to survive FilterExpensive, got %v", gotIDs)
	}
}

// TestIntegrationInsideQuery proves changed actually composes as a
// QueryConstraint inside a real query.Statement, matching the integration
// pattern statements/query's own tests use for bbox-query/around/id-query/
// polygon-query/area-query.
func TestIntegrationInsideQuery(t *testing.T) {
	tx := store.NewMemTransaction()
	since := mustUnix(t, sinceStr)
	until := mustUnix(t, untilStr)
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: since + 1}) // inside range: kept
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: since - 1}) // before range: dropped
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Timestamp: since})     // at since (exclusive): dropped
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Timestamp: until})     // at until (inclusive): kept

	gs := newGS()
	qs := query.New(1, map[string]string{"type": "node"}, gs)
	ch := New(1, map[string]string{"since": sinceStr, "until": untilStr}, gs)
	qs.AddStatement(ch, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	qs.Execute(rman)

	got := rman.GetSet("_")
	gotIDs := idsOfNodes(got.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotIDs, []datatypes.ObjectID{1, 4}) {
		t.Fatalf("expected nodes {1,4} (inside (since,until]), got %v", gotIDs)
	}
}

func TestElementLimitStopsChangedBeforePublishingCompleteResult(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{}, gs)
	tx := store.NewMemTransaction()
	for id := datatypes.ObjectID(1); id <= 3; id++ {
		tx.PutNode(datatypes.NodeSkeleton{ID: id, Timestamp: 1})
	}
	rman := resource.NewManager(resource.Limits{ElementLimit: 2}, gs.Errors, tx)

	defer func() {
		if _, ok := recover().(diagnostics.ResourceError); !ok {
			t.Fatal("changed did not stop with a resource error")
		}
		if got := rman.GetSet("_"); got != nil {
			t.Fatal("changed published a complete result before enforcing maxsize")
		}
	}()
	s.Execute(rman)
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
