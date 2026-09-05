package evaluator

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/statement"
)

// evalProp builds the named property evaluator and evaluates it against ctx.
func evalProp(t *testing.T, name string, attrs map[string]string, ctx *EvalContext) string {
	t.Helper()
	gs := newGS()
	s := statement.Create(name, 1, attrs, gs)
	if s == nil {
		t.Fatalf("statement.Create(%q) returned nil", name)
	}
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors building %s: %v", name, gs.Errors.StaticErrors())
	}
	return s.(Evaluator).EvalString(newRman(gs), ctx)
}

func TestIDAndTypeProperties(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 7}
	way := datatypes.WaySkeleton{ID: 8}
	rel := datatypes.RelationSkeleton{ID: 9}
	area := datatypes.Area{ID: 10}
	derived := datatypes.Derived{Type: "stat", ID: 11}

	cases := []struct {
		ctx            *EvalContext
		wantID, wantTy string
	}{
		{NodeContext(0, &node), "7", "node"},
		{WayContext(0, &way), "8", "way"},
		{RelationContext(0, &rel), "9", "relation"},
		{AreaContext(0, &area), "10", "area"},
		// A derived element reports the type name make/convert gave it.
		{DerivedContext(0, &derived), "11", "stat"},
	}

	for _, c := range cases {
		if got := evalProp(t, "eval-id", nil, c.ctx); got != c.wantID {
			t.Errorf("id() for %s = %q; want %q", c.wantTy, got, c.wantID)
		}
		if got := evalProp(t, "eval-type", nil, c.ctx); got != c.wantTy {
			t.Errorf("type() = %q; want %q", got, c.wantTy)
		}
	}
}

func TestMetadataProperties(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 1, Version: 4, User: "Alice", Timestamp: 1600000000}
	ctx := NodeContext(0, &n)

	if got := evalProp(t, "eval-version", nil, ctx); got != "4" {
		t.Errorf("version() = %q; want %q", got, "4")
	}
	if got := evalProp(t, "eval-user", nil, ctx); got != "Alice" {
		t.Errorf("user() = %q; want %q", got, "Alice")
	}
	if got := evalProp(t, "eval-timestamp", nil, ctx); got != "2020-09-13T12:26:40Z" {
		t.Errorf("timestamp() = %q; want %q", got, "2020-09-13T12:26:40Z")
	}

	// An unset timestamp is "", the same as an element with no metadata record.
	bare := datatypes.NodeSkeleton{ID: 2}
	if got := evalProp(t, "eval-timestamp", nil, NodeContext(0, &bare)); got != "" {
		t.Errorf("timestamp() with an unset timestamp = %q; want empty", got)
	}
}

// uid() and changeset() are structurally inert: nothing in this rewrite's data
// model carries a numeric user id or a changeset id. Pinned so that the day
// those fields arrive, this test fails and gets updated rather than the gap
// going unnoticed. See properties.go's file doc comment.
func TestUIDAndChangesetAreAlwaysEmpty(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 1, User: "Alice", Timestamp: 1600000000}
	ctx := NodeContext(0, &n)

	if got := evalProp(t, "eval-uid", nil, ctx); got != "" {
		t.Errorf("uid() = %q; want empty until the data model carries a user id", got)
	}
	if got := evalProp(t, "eval-changeset", nil, ctx); got != "" {
		t.Errorf("changeset() = %q; want empty until the data model carries a changeset id", got)
	}
}

// "NaW" is the C++'s literal answer for a non-way, and it is *truthy* — worth
// pinning, because `(if: is_closed())` therefore keeps every node it sees.
func TestIsClosedAnswersNaWForAnythingButAWay(t *testing.T) {
	closed := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{10, 11, 12, 10}}
	open := datatypes.WaySkeleton{ID: 2, NodeRefs: []datatypes.ObjectID{10, 11, 12}}
	empty := datatypes.WaySkeleton{ID: 3}
	node := datatypes.NodeSkeleton{ID: 4}
	rel := datatypes.RelationSkeleton{ID: 5}

	if got := evalProp(t, "eval-is-closed", nil, WayContext(0, &closed)); got != "1" {
		t.Errorf("is_closed() on a closed way = %q; want %q", got, "1")
	}
	if got := evalProp(t, "eval-is-closed", nil, WayContext(0, &open)); got != "0" {
		t.Errorf("is_closed() on an open way = %q; want %q", got, "0")
	}
	if got := evalProp(t, "eval-is-closed", nil, WayContext(0, &empty)); got != "0" {
		t.Errorf("is_closed() on a way with no nodes = %q; want %q", got, "0")
	}
	for _, ctx := range []*EvalContext{NodeContext(0, &node), RelationContext(0, &rel)} {
		if got := evalProp(t, "eval-is-closed", nil, ctx); got != "NaW" {
			t.Errorf("is_closed() on a %s = %q; want %q", ctx.TypeName(), got, "NaW")
		}
	}
	if !StringRepresentsBooleanTrue("NaW") {
		t.Error(`"NaW" must be truthy — that is what makes (if: is_closed()) keep every node`)
	}
}

// lat()/lon() are the center of the element's geometry to seven fixed
// decimals, and "NaN" when there is no geometry to read. For a node that is
// its own coordinate; for a way it is its bounding box's center, which is
// what Phase 16b made reachable.
func TestLatLon(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 1, Lat: 50.1234567, Lon: -7.5}
	ctx := NodeContext(0, &n)

	if got := evalProp(t, "eval-lat", nil, ctx); got != "50.1234567" {
		t.Errorf("lat() = %q; want %q", got, "50.1234567")
	}
	if got := evalProp(t, "eval-lon", nil, ctx); got != "-7.5000000" {
		t.Errorf("lon() = %q; want %q (seven fixed decimals)", got, "-7.5000000")
	}

	// A way whose nodes are in the store answers with its box's center.
	gs := newGS()
	rman := geomRman(gs)
	way, _ := rman.Transaction().WayByID(10)
	lat := statement.Create("eval-lat", 1, nil, gs).(Evaluator)
	if got := lat.EvalString(rman, WayContext(0, &way)); got != "52.0000000" {
		t.Errorf("lat() on a way = %q; want %q", got, "52.0000000")
	}

	// A way whose nodes are not there has no center, and answers "NaN".
	empty := datatypes.WaySkeleton{ID: 2}
	if got := evalProp(t, "eval-lat", nil, WayContext(0, &empty)); got != "NaN" {
		t.Errorf("lat() on a way with no geometry = %q; want %q", got, "NaN")
	}
}

// Every property is "" with no current element, matching each C++ task's
// no-element eval() overload.
func TestEveryPropertyIsEmptyWithNoCurrentElement(t *testing.T) {
	for name := range propertyDefs {
		if got := evalProp(t, name, nil, nil); got != "" {
			t.Errorf("%s with a nil context = %q; want empty", name, got)
		}
	}
	if got := evalProp(t, "eval-is-tag", map[string]string{"k": "a"}, nil); got != "" {
		t.Errorf("is_tag() with a nil context = %q; want empty", got)
	}
	if got := evalProp(t, "eval-prop-count", map[string]string{"type": "tags"}, nil); got != "" {
		t.Errorf("count_tags() with a nil context = %q; want empty", got)
	}
}

// is_tag distinguishes a present-but-empty tag from an absent one, which
// t["k"] cannot.
func TestIsTagReportsPresenceNotValue(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "", "amenity": "cafe"}}
	ctx := NodeContext(0, &n)

	if got := evalProp(t, "eval-is-tag", map[string]string{"k": "name"}, ctx); got != "1" {
		t.Errorf(`is_tag("name") on a present-but-empty tag = %q; want "1"`, got)
	}
	if got := evalProp(t, "eval-is-tag", map[string]string{"k": "amenity"}, ctx); got != "1" {
		t.Errorf(`is_tag("amenity") = %q; want "1"`, got)
	}
	if got := evalProp(t, "eval-is-tag", map[string]string{"k": "absent"}, ctx); got != "0" {
		t.Errorf(`is_tag("absent") = %q; want "0"`, got)
	}
}

func TestCountTags(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"a": "1", "b": "2"}}
	if got := evalProp(t, "eval-prop-count", map[string]string{"type": "tags"}, NodeContext(0, &n)); got != "2" {
		t.Errorf("count_tags() = %q; want %q", got, "2")
	}

	bare := datatypes.NodeSkeleton{ID: 2}
	if got := evalProp(t, "eval-prop-count", map[string]string{"type": "tags"}, NodeContext(0, &bare)); got != "0" {
		t.Errorf("count_tags() with no tags = %q; want %q", got, "0")
	}
}

// A way's members are its node references, and only the unrestricted modes
// count them — tag_value.cc:662-680 falls through to "0" for anything else.
func TestCountMembersOnAWayCountsNodeReferences(t *testing.T) {
	w := datatypes.WaySkeleton{ID: 1, NodeRefs: []datatypes.ObjectID{10, 11, 10}}
	ctx := WayContext(0, &w)

	if got := evalProp(t, "eval-prop-count", map[string]string{"type": "members"}, ctx); got != "3" {
		t.Errorf("count_members() = %q; want %q", got, "3")
	}
	if got := evalProp(t, "eval-prop-count", map[string]string{"type": "distinct_members"}, ctx); got != "2" {
		t.Errorf("count_distinct_members() = %q; want %q", got, "2")
	}
	// A members_type restriction makes no sense for a way's node list, and is 0.
	got := evalProp(t, "eval-prop-count", map[string]string{"type": "members", "members_type": "nodes"}, ctx)
	if got != "0" {
		t.Errorf("count_members(nodes) on a way = %q; want %q", got, "0")
	}
	// So does a role restriction.
	got = evalProp(t, "eval-prop-count", map[string]string{"type": "by_role", "role": "outer"}, ctx)
	if got != "0" {
		t.Errorf("count_by_role on a way = %q; want %q", got, "0")
	}
}

func TestCountMembersOnARelation(t *testing.T) {
	r := datatypes.RelationSkeleton{ID: 1, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 10, Role: "outer"},
		{Type: "way", Ref: 11, Role: "outer"},
		{Type: "way", Ref: 11, Role: "inner"}, // same (type,ref) as the previous
		{Type: "relation", Ref: 12, Role: ""},
	}}
	ctx := RelationContext(0, &r)

	cases := []struct {
		attrs map[string]string
		want  string
		why   string
	}{
		{map[string]string{"type": "members"}, "4", "every member"},
		{map[string]string{"type": "distinct_members"}, "3", "way 11 appears twice"},
		{map[string]string{"type": "members", "members_type": "ways"}, "2", "both way members"},
		{map[string]string{"type": "distinct_members", "members_type": "ways"}, "1", "one distinct way"},
		{map[string]string{"type": "members", "members_type": "nodes"}, "1", ""},
		{map[string]string{"type": "members", "members_type": "rels"}, "1", `"rels" is an accepted alias`},
		{map[string]string{"type": "by_role", "role": "outer"}, "2", "two outer members"},
		{map[string]string{"type": "by_role", "role": "inner"}, "1", ""},
		{map[string]string{"type": "by_role", "role": "absent"}, "0", ""},
		{map[string]string{"type": "by_role", "role": "outer", "members_type": "ways"}, "1", "both filters apply"},
		{map[string]string{"type": "distinct_by_role", "role": "outer"}, "2", ""},
	}

	for _, c := range cases {
		if got := evalProp(t, "eval-prop-count", c.attrs, ctx); got != c.want {
			t.Errorf("count with %v = %q; want %q (%s)", c.attrs, got, c.want, c.why)
		}
	}
}

// A node has no members at all, so every members mode is 0.
func TestCountMembersOnANodeIsZero(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"a": "1"}}
	ctx := NodeContext(0, &n)

	for _, typ := range []string{"members", "distinct_members", "by_role", "distinct_by_role"} {
		got := evalProp(t, "eval-prop-count", map[string]string{"type": typ, "role": "x"}, ctx)
		if got != "0" {
			t.Errorf("count type=%s on a node = %q; want %q", typ, got, "0")
		}
	}
}

func TestPropCountValidatesItsAttributes(t *testing.T) {
	gs := newGS()
	statement.Create("eval-prop-count", 1, map[string]string{"type": "bogus"}, gs)
	requireError(t, gs, `For the attribute "type" of the element "eval-prop-count"`+
		` the only allowed values are "tags", "members", "distinct_members",`+
		` "by_role", or "distinct_by_role" strings.`)

	gs2 := newGS()
	statement.Create("eval-prop-count", 1, map[string]string{"type": "tags", "members_type": "bogus"}, gs2)
	requireError(t, gs2, `For the attribute "members_type" of the element "eval-prop-count"`+
		` the only allowed values are "all", "nodes", "ways", or "relations" strings.`)
}

func TestZeroArgumentPropertiesTakeNoAttributes(t *testing.T) {
	gs := newGS()
	statement.Create("eval-id", 1, map[string]string{"k": "x"}, gs)
	requireError(t, gs, `Unknown attribute "k" for element "eval-id".`)
}
