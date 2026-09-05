package idquery

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func TestSingleRefFetchesNode(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 42, Lat: 1, Lon: 2})

	gs := newGS()
	s := New(1, map[string]string{"type": "node", "ref": "42"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected 1 node fetched, got %+v", got)
	}
	if got.Nodes[datatypes.UnindexedBucket][0].ID != 42 {
		t.Fatalf("expected node 42, got %+v", got.Nodes[datatypes.UnindexedBucket][0])
	}
}

func TestMultiRefUnderscoreForm(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1})
	tx.PutWay(datatypes.WaySkeleton{ID: 2})
	tx.PutWay(datatypes.WaySkeleton{ID: 3})

	gs := newGS()
	s := New(1, map[string]string{"type": "way", "ref_0": "1", "ref_1": "2"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Ways[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected 2 ways fetched, got %+v", got.Ways)
	}
}

func TestLowerUpperRangeIsExclusiveOnUpper(t *testing.T) {
	tx := store.NewMemTransaction()
	for id := 1; id <= 5; id++ {
		tx.PutNode(datatypes.NodeSkeleton{ID: datatypes.ObjectID(id)})
	}

	gs := newGS()
	// lower/upper is inclusive-inclusive from the user's perspective: this
	// should match ids 2,3,4 (upper=4 inclusive), i.e. internally becomes
	// the exclusive range [2,5).
	s := New(1, map[string]string{"type": "node", "lower": "2", "upper": "4"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 3 {
		t.Fatalf("expected 3 nodes (ids 2,3,4), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestUnknownTypeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "bogus", "ref": "1"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unknown type to record a static error")
	}
}

func TestNoIDsGivenIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "node"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected missing ref/ref_N/lower-upper to record a static error")
	}
}

func TestUnknownAttributeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "node", "ref": "1", "bogus": "x"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unknown attribute to record a static error")
	}
}

func TestMissingIDIsSilentlyOmitted(t *testing.T) {
	tx := store.NewMemTransaction()
	// id 99 deliberately not present.

	gs := newGS()
	s := New(1, map[string]string{"type": "node", "ref": "99"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 0 {
		t.Fatalf("expected no nodes for an id absent from the transaction, got %+v", got.Nodes)
	}
}

func TestQueryConstraintDeliversDataPrefersRanges(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node", "ref": "1"}, gs)
	qc := s.QueryConstraint()
	if qc == nil {
		t.Fatalf("expected id-query to expose a QueryConstraint")
	}
	if qc.DeliversData(nil) != statement.PreferRanges {
		t.Fatalf("expected DeliversData to always return PreferRanges")
	}
}

func TestQueryConstraintGetIDsReturnsRefsForAnyType(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node", "ref_0": "1", "ref_1": "2"}, gs)
	qc := s.QueryConstraint()

	nodeIDs, ok := qc.GetNodeIDs(nil)
	if !ok || len(nodeIDs) != 2 {
		t.Fatalf("expected GetNodeIDs to return the 2 refs, got %v ok=%v", nodeIDs, ok)
	}
	wayIDs, ok := qc.GetWayIDs(nil)
	if !ok || len(wayIDs) != 2 {
		t.Fatalf("expected GetWayIDs to return the same 2 refs regardless of statement type, got %v ok=%v", wayIDs, ok)
	}
}

func TestQueryConstraintFilterCheapKeepsOnlyMatchingIDs(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node", "ref": "2"}, gs)
	qc := s.QueryConstraint()

	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}, {ID: 3}}

	qc.FilterCheap(nil, set)

	if len(set.Nodes[datatypes.UnindexedBucket]) != 1 || set.Nodes[datatypes.UnindexedBucket][0].ID != 2 {
		t.Fatalf("expected only id 2 to survive the filter, got %+v", set.Nodes[datatypes.UnindexedBucket])
	}
}

// An empty type is not an error: it is what the criterion maker produces for
// the four combined element types (nwr/nw/wr/nr), where the enclosing query
// says what to fetch and the id-query only contributes its ids
// (id_query.cc:64-65). Execute produces nothing on its own for it.
func TestEmptyTypeIsAcceptedAndProducesNothingOnItsOwn(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"ref": "1"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("expected an empty type to be accepted, got %v", gs.Errors.StaticErrors())
	}

	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 0 || len(got.Ways[datatypes.UnindexedBucket]) != 0 {
		t.Fatalf("expected a typeless id-query to produce nothing, got %+v", got)
	}
	// Its ids are still what a query reads off the constraint.
	if ids, ok := s.QueryConstraint().GetNodeIDs(rman); !ok || len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("expected the constraint to offer id 1, got %v, %v", ids, ok)
	}
}

func TestUnknownTypeErrorMessageMatchesCPPVerbatim(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "bogus", "ref": "1"}, gs)
	want := `For the attribute "type" of the element "id-query"` +
		` the only allowed values are "node", "way", "relation", or "area".`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the C++'s exact message, got %v", gs.Errors.StaticErrors())
	}
}
