package recurse

import (
	"context"
	"sort"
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

type cancelAfterChecks struct{ checks int }

func (*cancelAfterChecks) Deadline() (time.Time, bool) { return time.Time{}, false }
func (*cancelAfterChecks) Done() <-chan struct{}       { return nil }
func (c *cancelAfterChecks) Err() error {
	c.checks++
	if c.checks >= 3 {
		return context.Canceled
	}
	return nil
}
func (*cancelAfterChecks) Value(any) any { return nil }

func TestWayCountChecksCancellationEvery256References(t *testing.T) {
	ctx := &cancelAfterChecks{}
	gs := newGS()
	rman := resource.NewManagerWithContext(ctx, resource.Limits{}, gs.Errors, nil)
	refs := make([]datatypes.ObjectID, 1024)
	for i := range refs {
		refs[i] = datatypes.ObjectID(i + 1)
	}

	defer func() {
		if _, ok := recover().(diagnostics.CancellationError); !ok {
			t.Fatal("way-count did not stop with a cancellation error")
		}
		if ctx.checks != 3 {
			t.Fatalf("health checks = %d, want 3", ctx.checks)
		}
	}()
	wayCountNodeIDs(rman, []datatypes.WaySkeleton{{ID: 1, NodeRefs: refs}}, 0, 1024)
}

func newRman(gs *statement.GlobalSettings, tx store.Transaction) *resource.Manager {
	return resource.NewManager(resource.Limits{}, gs.Errors, tx)
}

func nodeIDsOf(set *datatypes.Set) []int {
	var out []int
	for _, n := range set.Nodes[datatypes.UnindexedBucket] {
		out = append(out, int(n.ID))
	}
	sort.Ints(out)
	return out
}

func wayIDsOf(set *datatypes.Set) []int {
	var out []int
	for _, w := range set.Ways[datatypes.UnindexedBucket] {
		out = append(out, int(w.ID))
	}
	sort.Ints(out)
	return out
}

func relationIDsOf(set *datatypes.Set) []int {
	var out []int
	for _, r := range set.Relations[datatypes.UnindexedBucket] {
		out = append(out, int(r.ID))
	}
	sort.Ints(out)
	return out
}

func intsEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// baseFixture builds a small, shared graph:
//
//	Way 10:  nodes [1,2,3]
//	Way 11:  nodes [3,4]
//	Relation 100: members way/10 (role "outer"), node/2 (role "stop")
//	Relation 101: members relation/100 (role "member")
func baseFixture() *store.MemTransaction {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}, Tags: map[string]string{"highway": "primary"}})
	tx.PutWay(datatypes.WaySkeleton{ID: 11, NodeRefs: []datatypes.ObjectID{3, 4}, Tags: map[string]string{"highway": "secondary"}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 100, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 10, Role: "outer"},
		{Type: "node", Ref: 2, Role: "stop"},
	}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 101, Members: []datatypes.RelationMember{
		{Type: "relation", Ref: 100, Role: "member"},
	}})
	return tx
}

func putSet(rman *resource.Manager, name string, set *datatypes.Set) {
	rman.SwapSet(name, set)
}

// --- construction / validation -------------------------------------------

func TestUnknownTypeIsStaticErrorButConstructorFinishes(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "bogus"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected unknown type to record a static error")
	}
	if s == nil {
		t.Fatalf("expected constructor to finish and return a statement despite the error")
	}
}

func TestUnknownTypeErrorMessageMatchesCPPVerbatim(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "bogus"}, gs)
	want := `For the attribute "type" of the element "recurse" the only allowed values are "relation-relation", "relation-backwards","relation-way", "relation-node", "way-node", "way-relation","node-relation", "node-way", "down", "down-rel", "up", or "up-rel".`
	found := false
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact C++ error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestUnknownTypeExecuteYieldsEmptyResult(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "bogus", "from": "_"}, gs)

	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}}}
	putSet(rman, "_", set)

	// Should not panic despite the recorded static error; execute() quietly
	// matches nothing and produces an empty result, matching recurse.cc.
	s.Execute(rman)
	got := rman.GetSet("_")
	if got == nil || !got.Empty() {
		t.Fatalf("expected empty result for an unknown type, got %+v", got)
	}
}

func TestRoleRestrictionErrorForIneligibleType(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "way-node", "role": "outer"}, gs)
	want := `A role can only be specified for values "relation-relation", "relation-backwards","relation-way", "relation-node", "way-relation",or "node-relation".`
	found := false
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact C++ role error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestPosRestrictionErrorForIneligibleType(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "relation-node", "pos": "1"}, gs)
	want := `A role can only be specified for values "way-node" or "node-way",`
	found := false
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact C++ pos error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestInvalidPosValueIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "way-node", "pos": "1,abc,0"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected non-numeric/zero pos entries to record static errors")
	}
}

func TestLowerMustBeAtLeastOne(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "way-count", "lower": "0", "upper": "5"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected lower=0 to be a static error")
	}
}

func TestUpperMustBeAtLeastLower(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"type": "way-count", "lower": "5", "upper": "2"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected upper<lower to be a static error")
	}
}

// --- forward/backward directions ------------------------------------------

func TestWayNodeForward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "way-node", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}}}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := nodeIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{1, 2, 3}) {
		t.Fatalf("expected nodes [1 2 3], got %v", got)
	}
}

func TestNodeWayBackward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "node-way", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 3}}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := wayIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{10, 11}) {
		t.Fatalf("expected ways [10 11] (both reference node 3), got %v", got)
	}
}

func TestRelationNodeForward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "relation-node", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(100)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := nodeIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{2}) {
		t.Fatalf("expected node [2], got %v", got)
	}
}

func TestRelationWayForward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "relation-way", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(100)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := wayIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{10}) {
		t.Fatalf("expected way [10], got %v", got)
	}
}

func TestRelationRelationForward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "relation-relation", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(101)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := relationIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{100}) {
		t.Fatalf("expected relation [100] (member of 101), got %v", got)
	}
}

func TestRelationBackwards(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "relation-backwards", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(100)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := relationIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{101}) {
		t.Fatalf("expected relation [101] (has 100 as a member), got %v", got)
	}
}

func TestWayRelationBackward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "way-relation", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	way, _ := tx.WayByID(10)
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{way}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := relationIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{100}) {
		t.Fatalf("expected relation [100] (has way 10 as a member), got %v", got)
	}
}

func TestNodeRelationBackward(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "node-relation", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	node, _ := tx.NodeByID(2)
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{node}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := relationIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{100}) {
		t.Fatalf("expected relation [100] (has node 2 as a member), got %v", got)
	}
}

// --- role / pos restrictions ------------------------------------------------

func TestRoleRestrictionFiltersMembers(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 100, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 2, Role: "stop"},
		{Type: "node", Ref: 4, Role: "unrelated"},
	}})

	gs := newGS()
	s := New(1, map[string]string{"type": "relation-node", "role": "stop", "from": "_", "into": "out"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(100)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := nodeIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{2}) {
		t.Fatalf("expected only role=stop member [2], got %v", got)
	}
}

func TestRoleRestrictionToUnusedRoleYieldsEmpty(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "relation-node", "role": "nonexistent", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(100)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := rman.GetSet("out")
	if got == nil || !got.Empty() {
		t.Fatalf("expected empty result for a role no member has, got %+v", got)
	}
}

func TestPosRestrictionFirstAndLast(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "way-node", "pos": "1,-1", "from": "_", "into": "out"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	way, _ := tx.WayByID(10) // nodes [1,2,3]
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{way}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := nodeIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{1, 3}) {
		t.Fatalf("expected only first+last nodes [1 3], got %v", got)
	}
}

// --- lower/upper: way-count / way-link -------------------------------------

func TestWayCountSharedNode(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "way-count", "lower": "2", "upper": "2", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	w10, _ := tx.WayByID(10)
	w11, _ := tx.WayByID(11)
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{w10, w11}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := nodeIDsOf(rman.GetSet("out"))
	if !intsEqual(got, []int{3}) {
		t.Fatalf("expected only node [3] (shared by both ways), got %v", got)
	}
}

func TestWayLinkEndpointsVsInterior(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	w10, _ := tx.WayByID(10) // [1,2,3]
	w11, _ := tx.WayByID(11) // [3,4]
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{w10, w11}
	putSet(rman, "_", set)

	// score(1)=1 (front, only way), score(2)=2 (interior), score(3)=2 (back
	// of 10 + front of 11), score(4)=1 (back, only way).
	sEndpoints := New(1, map[string]string{"type": "way-link", "lower": "1", "upper": "1", "from": "_", "into": "endpoints"}, gs)
	sEndpoints.Execute(rman)
	gotEndpoints := nodeIDsOf(rman.GetSet("endpoints"))
	if !intsEqual(gotEndpoints, []int{1, 4}) {
		t.Fatalf("expected endpoint nodes [1 4], got %v", gotEndpoints)
	}

	sJunctions := New(1, map[string]string{"type": "way-link", "lower": "2", "upper": "2", "from": "_", "into": "junctions"}, gs)
	sJunctions.Execute(rman)
	gotJunctions := nodeIDsOf(rman.GetSet("junctions"))
	if !intsEqual(gotJunctions, []int{2, 3}) {
		t.Fatalf("expected interior/junction nodes [2 3], got %v", gotJunctions)
	}
}

// --- down / down-rel / up / up-rel -----------------------------------------

func TestDownOneLevelFromRelation(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "down", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(100)
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := rman.GetSet("out")
	if w := wayIDsOf(got); !intsEqual(w, []int{10}) {
		t.Fatalf("expected ways [10], got %v", w)
	}
	if n := nodeIDsOf(got); !intsEqual(n, []int{1, 2, 3}) {
		t.Fatalf("expected nodes [1 2 3] (relation's direct node member + way 10's node refs), got %v", n)
	}
	if r := relationIDsOf(got); len(r) != 0 {
		t.Fatalf("expected `down` to never produce relations, got %v", r)
	}
}

func TestDownRelTransitiveClosure(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "down-rel", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	rel, _ := tx.RelationByID(101) // 101 -> member relation 100 -> member way 10, node 2
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := rman.GetSet("out")
	if r := relationIDsOf(got); !intsEqual(r, []int{100, 101}) {
		t.Fatalf("expected relations [100 101] (transitive closure), got %v", r)
	}
	if w := wayIDsOf(got); !intsEqual(w, []int{10}) {
		t.Fatalf("expected ways [10], got %v", w)
	}
	if n := nodeIDsOf(got); !intsEqual(n, []int{1, 2, 3}) {
		t.Fatalf("expected nodes [1 2 3], got %v", n)
	}
}

// TestDownRelWayInputDoesNotLeakIntoWayResult is a regression test for a
// bug caught in independent review: an earlier draft of computeDownRel
// published the union of input's own ways and the relation-derived ways as
// the *way* result, but recurse.cc's RECURSE_DOWN_REL branch of execute()
// (and Recurse_Constraint::get_data's RECURSE_DOWN_REL/QUERY_WAY branch)
// only ever publishes relation-derived ways — input's own ways are unioned
// into a throwaway set solely to seed node computation, never the way
// result itself.
func TestDownRelWayInputDoesNotLeakIntoWayResult(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "down-rel", "from": "_", "into": "out"}, gs)
	rman := newRman(gs, tx)

	set := datatypes.NewSet()
	way11, _ := tx.WayByID(11) // input's own way, not a member of any relation
	rel101, _ := tx.RelationByID(101)
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{way11}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel101}
	putSet(rman, "_", set)

	s.Execute(rman)
	got := rman.GetSet("out")
	if w := wayIDsOf(got); !intsEqual(w, []int{10}) {
		t.Fatalf("expected ways [10] (relation-derived only; input's own way 11 must not leak in), got %v", w)
	}
	if r := relationIDsOf(got); !intsEqual(r, []int{100, 101}) {
		t.Fatalf("expected relations [100 101], got %v", r)
	}
	// Input's own way still seeds node computation (that part is correct
	// and unchanged): way 11's nodes (3,4) union with way 10's (1,2,3) and
	// relation 100's direct node member (2).
	if n := nodeIDsOf(got); !intsEqual(n, []int{1, 2, 3, 4}) {
		t.Fatalf("expected nodes [1 2 3 4], got %v", n)
	}
}

func TestUpAndUpRel(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	rman := newRman(gs, tx)
	set := datatypes.NewSet()
	node, _ := tx.NodeByID(2)
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{node}
	putSet(rman, "_", set)

	sUp := New(1, map[string]string{"type": "up", "from": "_", "into": "up_out"}, gs)
	sUp.Execute(rman)
	upSet := rman.GetSet("up_out")
	if w := wayIDsOf(upSet); !intsEqual(w, []int{10}) {
		t.Fatalf("up: expected parent way [10], got %v", w)
	}
	if r := relationIDsOf(upSet); !intsEqual(r, []int{100}) {
		t.Fatalf("up: expected direct parent relation [100] only (non-transitive), got %v", r)
	}

	sUpRel := New(1, map[string]string{"type": "up-rel", "from": "_", "into": "uprel_out"}, gs)
	sUpRel.Execute(rman)
	upRelSet := rman.GetSet("uprel_out")
	if r := relationIDsOf(upRelSet); !intsEqual(r, []int{100, 101}) {
		t.Fatalf("up-rel: expected transitive closure [100 101], got %v", r)
	}
}

// --- QueryConstraint integration --------------------------------------------

func TestQueryConstraintCollectReplacesFullScan(t *testing.T) {
	tx := baseFixture()
	gs := newGS()

	q := query.New(1, map[string]string{"type": "way"}, gs)
	rec := New(1, map[string]string{"type": "node-way", "from": "anchor"}, gs)
	q.AddStatement(rec, "")
	q.AddStatement(query.NewHasKv(1, map[string]string{"k": "highway", "v": "primary"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := newRman(gs, tx)
	anchor := datatypes.NewSet()
	node, _ := tx.NodeByID(2)
	anchor.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{node}
	putSet(rman, "anchor", anchor)

	q.Execute(rman)
	got := rman.GetSet("_")
	// node-way(anchor={2}) -> ways referencing node 2 -> {10} (only way 10
	// contains node 2); AND highway=primary keeps it (way 10 has that tag,
	// way 11 wouldn't have matched anyway since it doesn't reference node 2).
	if w := wayIDsOf(got); !intsEqual(w, []int{10}) {
		t.Fatalf("expected way [10] from the recurse constraint ANDed with has-kv, got %v", w)
	}
}

// TestDownQueryConstraintNodesExcludeInputOwnWayNodes pins the divergence
// between compute() (backs Execute, ports add_nw_member_objects) and
// constraintDownNodes (backs CollectNodes for type="down"/"down-rel", ports
// recurse_down_nodes) flagged in independent review: only the Execute path
// unions the input's own ways into the node computation.
func TestDownQueryConstraintNodesExcludeInputOwnWayNodes(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	rman := newRman(gs, tx)

	anchor := datatypes.NewSet()
	way11, _ := tx.WayByID(11) // input's own way, not a member of relation 100
	rel100, _ := tx.RelationByID(100)
	anchor.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{way11}
	anchor.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{rel100}
	putSet(rman, "anchor", anchor)

	sExec := New(1, map[string]string{"type": "down", "from": "anchor", "into": "out"}, gs)
	sExec.Execute(rman)
	if n := nodeIDsOf(rman.GetSet("out")); !intsEqual(n, []int{1, 2, 3, 4}) {
		t.Fatalf("Execute: expected nodes [1 2 3 4] (input way 11's own nodes included), got %v", n)
	}

	q := query.New(1, map[string]string{"type": "node"}, gs)
	rec := New(1, map[string]string{"type": "down", "from": "anchor"}, gs)
	q.AddStatement(rec, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	q.Execute(rman)
	if n := nodeIDsOf(rman.GetSet("_")); !intsEqual(n, []int{1, 2, 3}) {
		t.Fatalf("QueryConstraint: expected nodes [1 2 3] (relation-derived only; node 4, only reachable via input's own way 11, must not leak in), got %v", n)
	}
}

func TestMissingFromSetYieldsEmptyResult(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	s := New(1, map[string]string{"type": "way-node", "from": "does-not-exist", "into": "out"}, gs)
	rman := newRman(gs, tx)

	s.Execute(rman)
	got := rman.GetSet("out")
	if got == nil || !got.Empty() {
		t.Fatalf("expected empty result when `from` set doesn't exist, got %+v", got)
	}
}

// --- the query constraint's filter ---------------------------------------

// A recursion used as a second criterion inside a query has to cut the
// candidates down to what it would itself have produced
// (Recurse_Constraint::filter, recurse.cc:686-820). Without it a query with
// two recursions returns the first one's result rather than the intersection,
// which is what the query corpus's double-recurse cases caught.
func TestConstraintFilterCheapKeepsOnlyWhatTheRecursionProduces(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	rman := newRman(gs, tx)

	// The input is way 10, whose nodes are 1, 2 and 3.
	input := datatypes.NewSet()
	input.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2, 3}}}
	putSet(rman, "_", input)

	s := New(1, map[string]string{"type": "way-node"}, gs)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 4}}
	// A way in the candidates goes: way-node produces nodes and nothing else.
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 11}}

	s.QueryConstraint().FilterCheap(rman, set)

	if got := nodeIDsOf(set); len(got) != 1 || got[0] != 1 {
		t.Fatalf("expected only node 1 to survive, got %v", got)
	}
	if got := wayIDsOf(set); len(got) != 0 {
		t.Fatalf("expected no ways to survive a way-node recursion, got %v", got)
	}
}

// "down" and "down-rel" filter nothing at all (recurse.cc:695-696).
func TestConstraintFilterCheapLeavesDownAlone(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	rman := newRman(gs, tx)
	putSet(rman, "_", datatypes.NewSet())

	s := New(1, map[string]string{"type": "down"}, gs)
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 4}}

	s.QueryConstraint().FilterCheap(rman, set)

	if got := nodeIDsOf(set); len(got) != 2 {
		t.Fatalf("expected down to filter nothing, got %v", got)
	}
}

// "up" and "up-rel" filter the ways but leave the relations alone
// (recurse.cc:816-817).
func TestConstraintFilterCheapLeavesRelationsAloneForUp(t *testing.T) {
	tx := baseFixture()
	gs := newGS()
	rman := newRman(gs, tx)

	input := datatypes.NewSet()
	input.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 4}}
	putSet(rman, "_", input)

	s := New(1, map[string]string{"type": "up"}, gs)
	set := datatypes.NewSet()
	// Way 11 uses node 4; way 10 does not.
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10}, {ID: 11}}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 999}}

	s.QueryConstraint().FilterCheap(rman, set)

	if got := wayIDsOf(set); len(got) != 1 || got[0] != 11 {
		t.Fatalf("expected only way 11 to survive, got %v", got)
	}
	if got := len(set.Relations[datatypes.UnindexedBucket]); got != 1 {
		t.Fatalf("expected up to leave the relations alone, got %d", got)
	}
}
