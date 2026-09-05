// This file's tests are Phase 10c-2's end-to-end coverage: one QL snippet per
// registered criterion keyword, parsed through ParseStatement and then
// executed, so both the maker's attribute mapping and the resulting statement
// are exercised. Like parser_test.go it lives in package ql_test (see that
// file's header for why) and shares its helpers -- parseQL,
// requireNoStaticErrors, requireStaticError, nodeIDs.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/statements/around"
	_ "github.com/ebuckley/overpass-go/statements/bboxquery"
	_ "github.com/ebuckley/overpass-go/statements/changed"
	_ "github.com/ebuckley/overpass-go/statements/newer"
	_ "github.com/ebuckley/overpass-go/statements/polygonquery"
	_ "github.com/ebuckley/overpass-go/statements/user"
)

// execQL parses src and executes the resulting statement against tx,
// returning the node ids published under "_".
func execQL(t *testing.T, tx *store.MemTransaction, src string, sets map[string]*datatypes.Set) map[datatypes.ObjectID]bool {
	t.Helper()
	stmt, gs := parseQL(src)
	requireNoStaticErrors(t, gs)
	if stmt == nil {
		t.Fatalf("expected a parsed statement for %q", src)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	for name, set := range sets {
		rman.SwapSet(name, set)
	}
	stmt.Execute(rman)
	return nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
}

// --- around ---------------------------------------------------------------

func TestAroundCriterionWithExplicitCentre(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.0, Lon: 7.0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.0, Lon: 7.0})

	stmt, gs := parseQL(`node(around:1000,50.0,7.0);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "around" {
		t.Fatalf("expected around used standalone for type=node, got %v", stmt)
	}

	ids := execQL(t, tx, `node(around:1000,50.0,7.0);`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 within 1km of (50.0, 7.0), got %+v", ids)
	}
}

func TestAroundCriterionWithInputSet(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.0, Lon: 7.0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.0, Lon: 7.0})

	centre := datatypes.NewSet()
	centre.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 99, Lat: 51.0, Lon: 7.0}}

	ids := execQL(t, tx, `node(around.centre:1000);`, map[string]*datatypes.Set{"centre": centre})
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2 (within 1km of .centre's node), got %+v", ids)
	}
}

// TestAroundCriterionPolyline pins the multi-coordinate form, including that
// the coordinates are re-reversed into written order for the "polyline"
// attribute: node 3 sits near the second written centre, so it only matches
// if both centres survived the walk.
func TestAroundCriterionPolyline(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.0, Lon: 7.0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.0, Lon: 7.0})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 50.0, Lon: 8.0})

	ids := execQL(t, tx, `node(around:500,50.0,7.0,50.0,8.0);`, nil)
	if len(ids) != 2 || !ids[1] || !ids[3] {
		t.Fatalf("expected nodes 1 and 3 (one per polyline vertex), got %+v", ids)
	}
}

func TestAroundCriterionEvenArgumentCountIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(around:1000,50.0);`)
	requireStaticError(t, gs, "around requires an odd number of arguments")
}

func TestAroundCriterionWithoutRadiusIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(around);`)
	requireStaticError(t, gs, "around requires the radius as first argument")
}

// --- bbox -----------------------------------------------------------------

func TestBboxCriterionFromBareNumberList(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.15, Lon: 7.15})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.0, Lon: 7.15})

	stmt, gs := parseQL(`node(50.1,7.1,50.2,7.2);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "bbox-query" {
		t.Fatalf("expected the numeric-override rule to build a bbox-query, got %v", stmt)
	}

	ids := execQL(t, tx, `node(50.1,7.1,50.2,7.2);`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 inside the bbox, got %+v", ids)
	}
}

func TestBboxCriterionWithTooFewArgumentsIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(50.1,7.1);`)
	requireStaticError(t, gs, "bbox requires four arguments")
}

// --- poly -----------------------------------------------------------------

func TestPolyCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.05, Lon: 7.05})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.0, Lon: 7.05})

	stmt, gs := parseQL(`node(poly:"50.0 7.0 50.0 7.2 50.2 7.1");`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "polygon-query" {
		t.Fatalf("expected a polygon-query, got %v", stmt)
	}

	ids := execQL(t, tx, `node(poly:"50.0 7.0 50.0 7.2 50.2 7.1");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 inside the polygon, got %+v", ids)
	}
}

// --- newer ----------------------------------------------------------------

func TestNewerCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: 1400000000})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: 1300000000})

	stmt, gs := parseQL(`node(newer:"2013-06-01T00:00:00Z");`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected newer wrapped in a query (it never stands alone), got %v", stmt)
	}

	ids := execQL(t, tx, `node(newer:"2013-06-01T00:00:00Z");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (the newer one), got %+v", ids)
	}
}

// --- changed --------------------------------------------------------------

func TestChangedCriterionWithTwoTimestamps(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Timestamp: 1400000000})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Timestamp: 1300000000})

	ids := execQL(t, tx, `node(changed:"2014-01-01T00:00:00Z","2014-12-31T00:00:00Z");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (inside the changed window), got %+v", ids)
	}
}

// TestBareChangedSurfacesTheAutoLimitation pins the documented Phase 7 gap:
// the maker passes "auto" through exactly as the C++ does, and this rewrite's
// changed statement -- which deliberately doesn't implement the diff-mode
// "auto" resolution -- rejects it. See statements/changed's package doc.
func TestBareChangedSurfacesTheAutoLimitation(t *testing.T) {
	_, gs := parseQL(`node(changed);`)
	requireStaticError(t, gs, `changed: attribute "since" must be a valid RFC3339 timestamp.`)
}

func TestChangedCriterionWithUnexpectedTokenIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(changed.foo);`)
	requireStaticError(t, gs, `Unexpected token "." after "changed"`)
}

// --- user -----------------------------------------------------------------

func TestUserCriterionByName(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "Alice"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, User: "Bob"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, User: "Carol"})

	stmt, gs := parseQL(`node(user:"Alice");`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected user wrapped in a query (it never stands alone), got %v", stmt)
	}

	ids := execQL(t, tx, `node(user:"Alice","Bob");`, nil)
	if len(ids) != 2 || !ids[1] || !ids[2] {
		t.Fatalf("expected nodes 1 and 2 (both listed users), got %+v", ids)
	}
}

func TestUserCriterionByUID(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "42"})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, User: "43"})

	ids := execQL(t, tx, `node(uid:42);`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1, got %+v", ids)
	}
}

// TestUserTouchedKeywordSetsCriterion pins that the "_touched" spelling picks
// criterion="touched" (accepted by user's constructor; this rewrite has no
// per-version history, so it behaves the same as "last" at run time -- see
// statements/user's package doc).
func TestUserTouchedKeywordSetsCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, User: "Alice"})

	ids := execQL(t, tx, `node(user_touched:"Alice");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected node 1, got %+v", ids)
	}
}

// --- recurse (Criterion_Maker_1) ------------------------------------------

func TestRecurseWayNodeCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})
	tx.PutNode(datatypes.NodeSkeleton{ID: 101})
	tx.PutNode(datatypes.NodeSkeleton{ID: 102})

	ways := datatypes.NewSet()
	ways.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{100, 101}},
	}

	stmt, gs := parseQL(`node(w.ways);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "recurse" {
		t.Fatalf("expected recurse used standalone for type=node, got %v", stmt)
	}

	ids := execQL(t, tx, `node(w.ways);`, map[string]*datatypes.Set{"ways": ways})
	if len(ids) != 2 || !ids[100] || !ids[101] {
		t.Fatalf("expected the way's two member nodes, got %+v", ids)
	}
}

func TestRecurseWayNodeCriterionWithPosition(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})
	tx.PutNode(datatypes.NodeSkeleton{ID: 101})
	tx.PutNode(datatypes.NodeSkeleton{ID: 102})

	ways := datatypes.NewSet()
	ways.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{100, 101, 102}},
	}

	ids := execQL(t, tx, `node(w.ways:2);`, map[string]*datatypes.Set{"ways": ways})
	if len(ids) != 1 || !ids[101] {
		t.Fatalf("expected only the way's second member node, got %+v", ids)
	}
}

func TestRecurseBackNodeCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{100}})
	tx.PutWay(datatypes.WaySkeleton{ID: 11, NodeRefs: []datatypes.ObjectID{200}})

	nodes := datatypes.NewSet()
	nodes.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 100}}

	stmt, gs := parseQL(`way(bn.nodes);`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	rman.SwapSet("nodes", nodes)
	stmt.Execute(rman)

	got := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(got) != 1 || got[0].ID != 10 {
		t.Fatalf("expected only way 10 (the one containing node 100), got %+v", got)
	}
}

func TestRecurseRelationMemberCriterionWithRole(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})
	tx.PutNode(datatypes.NodeSkeleton{ID: 101})

	stop := "stop"
	rels := datatypes.NewSet()
	rels.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 1, Members: []datatypes.RelationMember{
			{Type: "node", Ref: 100, Role: stop},
			{Type: "node", Ref: 101, Role: "platform"},
		}},
	}

	ids := execQL(t, tx, `node(r.rels:"stop");`, map[string]*datatypes.Set{"rels": rels})
	if len(ids) != 1 || !ids[100] {
		t.Fatalf("expected only the node with role \"stop\", got %+v", ids)
	}
}

func TestRecurseCriterionWrongResultTypeIsStaticError(t *testing.T) {
	_, gs := parseQL(`way(w);`)
	requireStaticError(t, gs, "A recursion of type 'w' produces nodes.")

	_, gs2 := parseQL(`node(br);`)
	requireStaticError(t, gs2, "A recursion of type 'br' produces relations.")
}

// --- recurse (Criterion_Maker_2) ------------------------------------------

// TestRecurseOperatorAsCriterion covers the operator forms written inside a
// criterion clause rather than as a bare statement (parseFullRecurse's
// territory) -- the same four operators, reached through the registry.
//
// There is no input-set spelling of this form: a leading operator is parsed
// as unary, so "(>.foo)" builds ">" with the ".foo" hanging off its right
// (leaving the maker's input-set branch unreachable, see its doc comment)
// and "(.foo>)" dispatches on a leftmost "." that matches no keyword at all.
// The statement form ".foo >;" is how a non-default input set is written.
func TestRecurseOperatorAsCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})
	tx.PutNode(datatypes.NodeSkeleton{ID: 200})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{100}})

	input := datatypes.NewSet()
	input.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 1, Members: []datatypes.RelationMember{
			{Type: "way", Ref: 10},
			{Type: "node", Ref: 200},
		}},
	}

	ids := execQL(t, tx, `node(>);`, map[string]*datatypes.Set{"_": input})
	if len(ids) != 2 || !ids[100] || !ids[200] {
		t.Fatalf("expected nodes 100 and 200 (recursed down from the default set), got %+v", ids)
	}
}

// --- remaining maker branches ---------------------------------------------

// TestCriterionMakersReturningNothingSilently covers the makers whose
// malformed-input path is a bare `return 0` with no error_output call: the
// clause simply produces no statement and no diagnostic, exactly as in the
// C++.
func TestCriterionMakersReturningNothingSilently(t *testing.T) {
	for _, src := range []string{`node(newer);`, `node(poly);`} {
		stmt, gs := parseQL(src)
		requireNoStaticErrors(t, gs)
		if stmt != nil {
			t.Fatalf("%s: expected no statement, got %v", src, stmt)
		}
	}
}

func TestChangedCriterionWithColonButNoDateIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(changed:);`)
	requireStaticError(t, gs, `Date required after "changed" with colon`)
}

// TestRecurseCriterionKeywordTypeMatrix walks every keyword/element-type pair
// Criterion_Maker_1 maps to a recurse type, asserting each parses cleanly.
// The resulting type attribute isn't directly observable, so the pairs that
// are *not* accepted (covered by TestRecurseCriterionWrongResultTypeIsStaticError
// and below) are what pin the mapping's edges.
func TestRecurseCriterionKeywordTypeMatrix(t *testing.T) {
	for _, src := range []string{
		`node(r.s);`, `way(r.s);`, `rel(r.s);`, `nwr(r.s);`, `nw(r.s);`, `wr(r.s);`, `nr(r.s);`,
		`node(w.s);`, `node(way_link.s);`, `node(way_cnt.s:2);`,
		`rel(br.s);`, `rel(bw.s);`,
		`way(bn.s);`, `rel(bn.s);`, `wr(bn.s);`,
	} {
		stmt, gs := parseQL(src)
		requireNoStaticErrors(t, gs)
		if stmt == nil {
			t.Fatalf("%s: expected a statement", src)
		}
	}
}

func TestRecurseCriterionRemainingTypeErrors(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`area(r.s);`, "A recursion of type 'r' produces nodes, ways, or relations."},
		{`way(way_link.s);`, "A recursion of type 'way_link' produces nodes."},
		{`way(way_cnt.s);`, "A recursion of type 'way_cnt' produces nodes."},
		{`node(bw.s);`, "A recursion of type 'bw' produces relations."},
		{`node(bn.s);`, "A recursion of type 'bn' produces ways or relations."},
	} {
		_, gs := parseQL(c.src)
		requireStaticError(t, gs, c.want)
	}
}

// TestRecurseWayCountRangeCriterion covers the "lower-upper" argument form,
// which reaches the maker as a binary minus node rather than a role token.
func TestRecurseWayCountRangeCriterion(t *testing.T) {
	stmt, gs := parseQL(`node(way_cnt.s:2-5);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "recurse" {
		t.Fatalf("expected a recurse statement, got %v", stmt)
	}
}

// TestRecurseRoleRangeWithoutRoleToken covers the guard replacing the C++'s
// unguarded roles.back(): a range argument on a role-taking form leaves no
// role token at all, which reads off the back of an empty vector there.
func TestRecurseRoleRangeWithoutRoleToken(t *testing.T) {
	stmt, gs := parseQL(`rel(r.s:1-2);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "recurse" {
		t.Fatalf("expected a recurse statement with an empty role, got %v", stmt)
	}
}

func TestRecurseStructuredRoleIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(r.s:1+2);`)
	requireStaticError(t, gs, "Simple role token expected, structured syntax tree found.")
}

// TestRecurseCriterionCannotHaveRestrictions covers the maker's last
// role-handling branch: a keyword/element-type pair that accepts no argument
// at all. Note "way(bn.s:1)" would NOT reach it -- the role dispatch tests
// the *element* type before the keyword, so anything producing ways takes the
// position-list branch regardless of keyword; "wr" is the only element type
// "bn" accepts that is neither way nor relation.
func TestRecurseCriterionCannotHaveRestrictions(t *testing.T) {
	_, gs := parseQL(`wr(bn.s:1);`)
	requireStaticError(t, gs, "A recursion of type 'bn' cannot have restrictions.")
}

func TestAllFourRecurseOperatorsAsCriteria(t *testing.T) {
	for _, op := range []string{"<", "<<", ">", ">>"} {
		stmt, gs := parseQL(`node(` + op + `);`)
		requireNoStaticErrors(t, gs)
		if stmt == nil || stmt.Name() != "query" {
			t.Fatalf("op %q: expected the recurse wrapped in a query, got %v", op, stmt)
		}
	}
}

// TestChangedCriterionWithOneTimestamp covers the single-argument form, where
// since and until are set to the same instant.
func TestChangedCriterionWithOneTimestamp(t *testing.T) {
	stmt, gs := parseQL(`node(changed:"2014-06-01T00:00:00Z");`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected changed wrapped in a query, got %v", stmt)
	}
}

// TestRecursePositionListCriterion covers the comma-spine walk of a
// multi-argument criterion (here two member positions).
func TestRecursePositionListCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})
	tx.PutNode(datatypes.NodeSkeleton{ID: 101})
	tx.PutNode(datatypes.NodeSkeleton{ID: 102})

	ways := datatypes.NewSet()
	ways.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{100, 101, 102}},
	}

	ids := execQL(t, tx, `node(w.ways:1,3);`, map[string]*datatypes.Set{"ways": ways})
	if len(ids) != 2 || !ids[100] || !ids[102] {
		t.Fatalf("expected the way's first and third member nodes, got %+v", ids)
	}
}
