package user

import (
	"testing"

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
	s := New(1, map[string]string{"type": "node", "uid": "1"}, gs)
	if s.Name() != "user" {
		t.Fatalf("expected Name() == \"user\", got %q", s.Name())
	}
	if s.ResultName() != "_" {
		t.Fatalf("expected default ResultName() == \"_\", got %q", s.ResultName())
	}

	gs2 := newGS()
	s2 := New(1, map[string]string{"type": "node", "uid": "1", "into": "foo"}, gs2)
	if s2.ResultName() != "foo" {
		t.Fatalf("expected ResultName() == %q, got %q", "foo", s2.ResultName())
	}
}

func TestTypeBitmaskAllSixValidValues(t *testing.T) {
	for _, typ := range []string{"node", "way", "relation", "nwr", "nw", "wr", "nr"} {
		gs := newGS()
		New(1, map[string]string{"type": typ, "uid": "1"}, gs)
		if gs.Errors.HasStaticError() {
			t.Fatalf("expected type %q to be valid, got static errors: %v", typ, gs.Errors.StaticErrors())
		}
	}
}

func TestTypeMissingOrInvalidIsStaticError(t *testing.T) {
	for _, typ := range []string{"", "bogus", "area"} {
		gs := newGS()
		attrs := map[string]string{"uid": "1"}
		if typ != "" {
			attrs["type"] = typ
		}
		New(1, attrs, gs)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("expected type %q to record a static error", typ)
		}
		found := false
		for _, msg := range gs.Errors.StaticErrors() {
			if msg == `For the attribute "type" of the element "user" the only allowed values are "node", "way", "relation", "nwr", "nw", "wr", or "nr".` {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected exact type error wording for %q, got %v", typ, gs.Errors.StaticErrors())
		}
	}
}

func TestCriterionValidValues(t *testing.T) {
	for _, c := range []string{"last", "touched"} {
		gs := newGS()
		New(1, map[string]string{"type": "node", "uid": "1", "criterion": c}, gs)
		if gs.Errors.HasStaticError() {
			t.Fatalf("expected criterion %q to be valid, got static errors: %v", c, gs.Errors.StaticErrors())
		}
	}
}

func TestCriterionInvalidIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "node", "uid": "1", "criterion": "bogus"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected an invalid criterion to record a static error")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `For the attribute "criterion" of the element "user" the only allowed values are "last" or "touched".` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact criterion error wording, got %v", gs.Errors.StaticErrors())
	}
}

// TestExactlyOneUidOrNameRequired pins a fix: user.cc:370-371 requires
// EXACTLY one of the uid*/name* attribute families (an XOR — errors when
// both are empty AND when both are given), not "at least one." An earlier
// draft of this port only checked "at least one," which was looser than
// both the C++ contract and the rewrite spec's explicit "must reproduce"
// list — caught by independent review.
func TestExactlyOneUidOrNameRequired(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "node"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected missing uid/name to record a static error")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `Exactly one of the two attributes "name" and "uid" must be set.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact missing-uid/name error wording, got %v", gs.Errors.StaticErrors())
	}
}

// TestBothUidAndNameFamiliesIsStaticError pins the other half of the XOR:
// giving both a uid* and a name* attribute is equally a static error, not
// just giving neither.
func TestBothUidAndNameFamiliesIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "node", "uid": "1", "name": "alice"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected both uid and name to record a static error")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == `Exactly one of the two attributes "name" and "uid" must be set.` {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact both-uid-and-name error wording, got %v", gs.Errors.StaticErrors())
	}
}

func TestArbitraryArityUidAttributes(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{
		"type":  "node",
		"uid_0": "alice",
		"uid_1": "bob",
	}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "alice"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, User: "bob"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, User: "carol"})

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	gotIDs := idsOfNodes(got.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotIDs, []datatypes.ObjectID{1, 2}) {
		t.Fatalf("expected nodes {1,2} (alice/bob) to match, got %v", gotIDs)
	}
}

func TestArbitraryArityNameAttributes(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{
		"type":   "node",
		"name_0": "carol",
		"name_1": "dave",
	}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "alice"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, User: "carol"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, User: "dave"})

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	gotIDs := idsOfNodes(got.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotIDs, []datatypes.ObjectID{3, 4}) {
		t.Fatalf("expected nodes {3,4} (carol/dave) to match, got %v", gotIDs)
	}
}

func TestUnknownAttributeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "node", "uid": "1", "bogus": "x"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unknown attribute to record a static error")
	}
}

func TestExecuteKeepsMatchingUserDropsOthers(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "nwr", "name": "alice"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "alice"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, User: "bob"})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, User: "alice"})
	tx.PutWay(datatypes.WaySkeleton{ID: 11, User: "bob"})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 20, User: "alice"})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 21, User: "bob"})

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (alice), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
	if len(got.Ways[datatypes.UnindexedBucket]) != 1 || got.Ways[datatypes.UnindexedBucket][0].ID != 10 {
		t.Fatalf("expected only way 10 (alice), got %+v", got.Ways[datatypes.UnindexedBucket])
	}
	if len(got.Relations[datatypes.UnindexedBucket]) != 1 || got.Relations[datatypes.UnindexedBucket][0].ID != 20 {
		t.Fatalf("expected only relation 20 (alice), got %+v", got.Relations[datatypes.UnindexedBucket])
	}
}

// TestCriterionTouchedMatchesLast pins the documented quirk explicitly:
// this rewrite's single-current-version data model has no way to
// distinguish "currently authored by" (last) from "ever touched by, across
// full edit history" (touched), since there's no version history to
// inspect. criterion="touched" must therefore produce identical results to
// criterion="last" for the same input.
func TestCriterionTouchedMatchesLast(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "alice"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, User: "bob"})

	gsLast := newGS()
	sLast := New(1, map[string]string{"type": "node", "name": "alice", "criterion": "last"}, gsLast)
	rmanLast := resource.NewManager(resource.Limits{}, gsLast.Errors, tx)
	sLast.Execute(rmanLast)
	gotLast := idsOfNodes(rmanLast.GetSet("_").Nodes[datatypes.UnindexedBucket])

	gsTouched := newGS()
	sTouched := New(1, map[string]string{"type": "node", "name": "alice", "criterion": "touched"}, gsTouched)
	rmanTouched := resource.NewManager(resource.Limits{}, gsTouched.Errors, tx)
	sTouched.Execute(rmanTouched)
	gotTouched := idsOfNodes(rmanTouched.GetSet("_").Nodes[datatypes.UnindexedBucket])

	if !equalIDSets(gotLast, gotTouched) {
		t.Fatalf("expected criterion=last and criterion=touched to produce identical results, last=%v touched=%v", gotLast, gotTouched)
	}
}

func TestDeliversDataIsIDsUseful(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node", "uid": "1"}, gs)
	qc := s.QueryConstraint()
	if qc == nil {
		t.Fatalf("expected user to expose a QueryConstraint")
	}
	if got := qc.DeliversData(nil); got != statement.IDsUseful {
		t.Fatalf("expected DeliversData == IDsUseful, got %v", got)
	}
}

func TestQueryConstraintFilterCheapKeepsOnlyMatchingUser(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node", "name": "alice"}, gs)
	qc := s.QueryConstraint()

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, User: "alice"},
		{ID: 2, User: "bob"},
	}
	qc.FilterCheap(nil, set)

	gotIDs := idsOfNodes(set.Nodes[datatypes.UnindexedBucket])
	if !equalIDSets(gotIDs, []datatypes.ObjectID{1}) {
		t.Fatalf("expected only node 1 (alice) to survive FilterCheap, got %v", gotIDs)
	}
}

// TestIntegrationInsideQuery proves user actually composes as a
// QueryConstraint inside a real query.Statement, matching the integration
// pattern statements/query's own tests use for bbox-query/around/id-query/
// polygon-query/area-query.
func TestIntegrationInsideQuery(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "alice", Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, User: "bob", Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, User: "alice", Tags: map[string]string{"amenity": "bar"}})

	gs := newGS()
	qs := query.New(1, map[string]string{"type": "node"}, gs)
	us := New(1, map[string]string{"type": "node", "name": "alice"}, gs)
	qs.AddStatement(us, "")
	qs.AddStatement(query.NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	qs.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (alice AND amenity=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestElementLimitStopsUserBeforePublishingCompleteResult(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node", "name": "alice"}, gs)
	tx := store.NewMemTransaction()
	for id := datatypes.ObjectID(1); id <= 3; id++ {
		tx.PutNode(datatypes.NodeSkeleton{ID: id, User: "alice"})
	}
	rman := resource.NewManager(resource.Limits{ElementLimit: 2}, gs.Errors, tx)

	defer func() {
		if _, ok := recover().(diagnostics.ResourceError); !ok {
			t.Fatal("user did not stop with a resource error")
		}
		if got := rman.GetSet("_"); got != nil {
			t.Fatal("user published a complete result before enforcing maxsize")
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
