// This file's tests are Phase 11c's QL-level coverage: the function-call form
// `name(args)` reaching maker_by_func_name, and each element-property evaluator
// answering for a real element. Like operators_test.go it lives in package
// ql_test and shares its helpers.
package ql_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/evaluator"
	_ "github.com/ebuckley/overpass-go/statements/filter"
)

func TestPropertyFunctionsInAFilter(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 50.5, Lon: 7.5, Version: 3,
		User: "Alice", Timestamp: 1600000000, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 10.0, Lon: 10.0, Version: 1,
		User: "Bob", Timestamp: 1500000000})

	cases := []struct {
		expr string
		want datatypes.ObjectID
		why  string
	}{
		{`id() == "1"`, 1, "id()"},
		{`type() == "node"`, 0, "type() matches both"},
		{`version() > "2"`, 1, "version()"},
		{`user() == "Bob"`, 2, "user()"},
		{`timestamp() > "2019-01-01T00:00:00Z"`, 1, "timestamp() compares as a string, which sorts correctly for RFC3339"},
		{`is_tag("amenity")`, 1, "is_tag()"},
		{`count_tags() == "1"`, 1, "count_tags()"},
		{`lat() > "40"`, 1, "lat()"},
		{`lon() < "8"`, 1, "lon()"},
	}

	for _, c := range cases {
		ids := execQL(t, tx, `node(if: `+c.expr+`);`, nil)
		switch c.want {
		case 0:
			if len(ids) != 2 {
				t.Errorf("%s: expected both nodes, got %+v (%s)", c.expr, ids, c.why)
			}
		default:
			if len(ids) != 1 || !ids[c.want] {
				t.Errorf("%s: expected only node %d, got %+v (%s)", c.expr, c.want, ids, c.why)
			}
		}
	}
}

// is_closed() answers "NaW" for a node, which is truthy, so it keeps
// everything — the quirk is visible from QL, not just at the unit level.
func TestIsClosedFromQL(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{10, 11, 10}})
	tx.PutWay(datatypes.WaySkeleton{ID: 2, NodeRefs: []datatypes.ObjectID{10, 11, 12}})

	stmt, gs := parseQL(`way(if: is_closed());`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ways := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 1 {
		t.Fatalf("expected only the closed way 1, got %+v", ways)
	}

	// The same filter over nodes keeps them all, because "NaW" is truthy.
	tx2 := store.NewMemTransaction()
	tx2.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx2.PutNode(datatypes.NodeSkeleton{ID: 2})
	ids := execQL(t, tx2, `node(if: is_closed());`, nil)
	if len(ids) != 2 {
		t.Fatalf(`expected both nodes ("NaW" is truthy), got %+v`, ids)
	}
}

func TestCountMembersFromQL(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutRelation(datatypes.RelationSkeleton{ID: 1, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 10, Role: "outer"},
		{Type: "way", Ref: 11, Role: "outer"},
	}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 2, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 10, Role: "inner"},
	}})

	cases := []struct {
		expr string
		want datatypes.ObjectID
	}{
		{`count_members() == "2"`, 1},
		{`count_members(ways) == "1"`, 1},
		{`count_by_role("inner") == "1"`, 2},
		{`count_distinct_members() == "1"`, 2},
		{`count_by_role("outer", ways) == "1"`, 1},
	}

	for _, c := range cases {
		stmt, gs := parseQL(`rel(if: ` + c.expr + `);`)
		requireNoStaticErrors(t, gs)

		rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
		stmt.Execute(rman)
		rels := rman.GetSet("_").Relations[datatypes.UnindexedBucket]
		if len(rels) != 1 || rels[0].ID != c.want {
			t.Errorf("%s: expected only relation %d, got %+v", c.expr, c.want, rels)
		}
	}
}

func TestUnknownFunctionIsReported(t *testing.T) {
	_, gs := parseQL(`node(if: nosuchfunc() == "1");`)
	requireStaticError(t, gs, `Function "nosuchfunc" not known`)
}

func TestZeroArgumentFunctionRejectsAnArgument(t *testing.T) {
	_, gs := parseQL(`node(if: id(1) == "1");`)
	// AssertHasArguments(false)'s own message, ported in Phase 10b.
	if !gs.Errors.HasStaticError() {
		t.Fatal("expected a static error for id() given an argument")
	}
}

func TestIsTagNeedsASimpleStringArgument(t *testing.T) {
	_, gs := parseQL(`node(if: is_tag(t["a"]));`)
	requireStaticError(t, gs, "is_tag(key) needs a simple string as argument")
}

func TestCountByRoleNeedsARoleArgument(t *testing.T) {
	_, gs := parseQL(`rel(if: count_by_role() == "1");`)
	requireStaticError(t, gs, "count_by_role() must have the name of the wanted role as argument")
}

func TestCountMembersRejectsANonMemberTypeArgument(t *testing.T) {
	_, gs := parseQL(`rel(if: count_members(bogus) == "1");`)
	requireStaticError(t, gs,
		"count_members(...) can only have one of the words nodes, ways, or relations as an argument")
}

func TestCountByRoleRejectsABadSecondArgument(t *testing.T) {
	_, gs := parseQL(`rel(if: count_by_role("outer", bogus) == "1");`)
	requireStaticError(t, gs,
		"count_by_role(...) can only have one of the words nodes, ways, or relations as second argument")
}

// A property function is also usable where any other evaluator is, which is
// what makes `convert` able to project element properties into tags.
func TestPropertyFunctionsInAConvert(t *testing.T) {
	tx := store.NewMemTransaction()
	stmt, gs := parseQL(`convert summary ::id=id(), kind=type(), tags=count_tags();`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 42, Tags: map[string]string{"a": "1", "b": "2"}},
	}
	rman.SwapSet("_", src)
	stmt.Execute(rman)

	got := rman.GetSet("_").Deriveds[datatypes.UnindexedBucket]
	if len(got) != 1 {
		t.Fatalf("expected one derived element, got %v", got)
	}
	if got[0].ID != 42 {
		t.Errorf("::id=id() gave id %d; want 42", got[0].ID)
	}
	if got[0].Tags.Map()["kind"] != "node" {
		t.Errorf("kind=type() gave %q; want %q", got[0].Tags.Map()["kind"], "node")
	}
	if got[0].Tags.Map()["tags"] != "2" {
		t.Errorf("tags=count_tags() gave %q; want %q", got[0].Tags.Map()["tags"], "2")
	}
}

// --- Phase 11f: the string endomorphisms -----------------------------------

func TestStringEndomorphismsFromQL(t *testing.T) {
	cases := []struct{ expr, want string }{
		{`number("5km")`, "5"},
		{`is_number("5km")`, "1"},
		{`is_number("abc")`, "0"},
		{`suffix("30 mph")`, "mph"},
		{`abs("-5")`, "5"},
		{`is_date("2020-01-01")`, "1"},
		{`is_date("nope")`, "0"},
		{`date("2020-01-01")`, "2020.064453125"},

		// They compose with the operators, which is the point of having them.
		{`number("5km") + "1"`, "6"},
		{`abs("-2") * "3"`, "6"},
		{`number(t["missing"])`, "NaN"},
	}

	for _, c := range cases {
		got, gs := evalViaMake(t, c.expr)
		if gs.Errors.HasStaticError() {
			t.Errorf("%s: unexpected static errors: %v", c.expr, gs.Errors.StaticErrors())
			continue
		}
		if got != c.want {
			t.Errorf("%s = %q; want %q", c.expr, got, c.want)
		}
	}
}

// An endomorphism reads its argument from the current element like anything
// else, so `number(t["lanes"])` works per element inside a filter.
func TestEndomorphismOverATagInAFilter(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"maxspeed": "30 mph"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"maxspeed": "50"}})

	ids := execQL(t, tx, `node(if: suffix(t["maxspeed"]) == "mph");`, nil)
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1, got %+v", ids)
	}

	// number() strips the unit so the comparison is numeric.
	ids = execQL(t, tx, `node(if: number(t["maxspeed"]) > "40");`, nil)
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2, got %+v", ids)
	}
}

func TestEndomorphismNeedsAnArgument(t *testing.T) {
	_, gs := parseQL(`make check v=abs();`)
	if !gs.Errors.HasStaticError() {
		t.Fatal("expected a static error for abs() with no argument")
	}
}
