package evaluator

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func TestEvalContextNodeAccessors(t *testing.T) {
	n := datatypes.NodeSkeleton{
		ID: 7, Version: 3, Lat: 1, Lon: 2,
		Tags: map[string]string{"amenity": "cafe"}, User: "Alice", Timestamp: 1600000000,
	}
	c := NodeContext(datatypes.UnindexedBucket, &n)

	if got := c.TypeName(); got != "node" {
		t.Errorf("TypeName() = %q; want %q", got, "node")
	}
	if got := c.Tags()["amenity"]; got != "cafe" {
		t.Errorf("Tags()[amenity] = %q; want %q", got, "cafe")
	}
	if id, ok := c.ID(); !ok || id != 7 {
		t.Errorf("ID() = %d, %v; want 7, true", id, ok)
	}
	if v, ok := c.Version(); !ok || v != 3 {
		t.Errorf("Version() = %d, %v; want 3, true", v, ok)
	}
	if got := c.User(); got != "Alice" {
		t.Errorf("User() = %q; want %q", got, "Alice")
	}
	if ts, ok := c.Timestamp(); !ok || ts != 1600000000 {
		t.Errorf("Timestamp() = %d, %v; want 1600000000, true", ts, ok)
	}
}

func TestEvalContextWayAndRelationAccessors(t *testing.T) {
	w := datatypes.WaySkeleton{ID: 11, Version: 2, NodeRefs: []datatypes.ObjectID{1, 2},
		Tags: map[string]string{"highway": "primary"}, User: "Bob", Timestamp: 5}
	wc := WayContext(datatypes.UnindexedBucket, &w)
	if wc.TypeName() != "way" || wc.Tags()["highway"] != "primary" || wc.User() != "Bob" {
		t.Errorf("way context accessors wrong: %q %q %q", wc.TypeName(), wc.Tags()["highway"], wc.User())
	}
	if id, ok := wc.ID(); !ok || id != 11 {
		t.Errorf("way ID() = %d, %v; want 11, true", id, ok)
	}

	r := datatypes.RelationSkeleton{ID: 12, Version: 1,
		Members: []datatypes.RelationMember{{Type: "node", Ref: 1, Role: "outer"}},
		Tags:    map[string]string{"type": "multipolygon"}}
	rc := RelationContext(datatypes.UnindexedBucket, &r)
	if rc.TypeName() != "relation" || rc.Tags()["type"] != "multipolygon" {
		t.Errorf("relation context accessors wrong: %q %q", rc.TypeName(), rc.Tags()["type"])
	}
	if id, ok := rc.ID(); !ok || id != 12 {
		t.Errorf("relation ID() = %d, %v; want 12, true", id, ok)
	}
	if v, ok := rc.Version(); !ok || v != 1 {
		t.Errorf("relation Version() = %d, %v; want 1, true", v, ok)
	}
	if got := rc.User(); got != "" {
		t.Errorf("relation User() = %q; want empty for an unset user", got)
	}
	// Timestamp 0 means "unset" (datatypes.RelationSkeleton), so ok is false.
	if ts, ok := rc.Timestamp(); ok || ts != 0 {
		t.Errorf("relation Timestamp() = %d, %v; want 0, false for an unset timestamp", ts, ok)
	}
}

func TestEvalContextAreaAndDerivedCarryNoMetadata(t *testing.T) {
	a := datatypes.Area{ID: 3600000001, Tags: map[string]string{"name": "Zone"},
		Rings: [][]geo.Point{{{Lat: 0, Lon: 0}}}}
	ac := AreaContext(datatypes.UnindexedBucket, &a)
	if ac.TypeName() != "area" || ac.Tags()["name"] != "Zone" {
		t.Errorf("area context accessors wrong: %q %q", ac.TypeName(), ac.Tags()["name"])
	}
	if id, ok := ac.ID(); !ok || id != 3600000001 {
		t.Errorf("area ID() = %d, %v; want 3600000001, true", id, ok)
	}
	if _, ok := ac.Version(); ok {
		t.Error("area Version() reported ok; areas carry no version")
	}
	if ac.User() != "" {
		t.Errorf("area User() = %q; want empty — areas carry no metadata", ac.User())
	}
	if _, ok := ac.Timestamp(); ok {
		t.Error("area Timestamp() reported ok; areas carry no metadata")
	}

	// A derived element reports the type name `make`/`convert` wrote, not a
	// fixed "derived" — matching Derived_Structure carrying its own type.
	d := datatypes.Derived{Type: "stat", ID: 1, Tags: datatypes.TagList{{K: "count", V: "5"}}}
	dc := DerivedContext(datatypes.UnindexedBucket, &d)
	if got := dc.TypeName(); got != "stat" {
		t.Errorf("derived TypeName() = %q; want %q", got, "stat")
	}
	if id, ok := dc.ID(); !ok || id != 1 {
		t.Errorf("derived ID() = %d, %v; want 1, true", id, ok)
	}
	if _, ok := dc.Version(); ok {
		t.Error("derived Version() reported ok; derived elements carry no version")
	}
	if got := dc.User(); got != "" {
		t.Errorf("derived User() = %q; want empty — derived elements carry no metadata", got)
	}
	if _, ok := dc.Timestamp(); ok {
		t.Error("derived Timestamp() reported ok; derived elements carry no metadata")
	}
}

func TestNilEvalContextAccessorsAreSafeAndEmpty(t *testing.T) {
	// A nil context is "no current element", the state `if` and `retro`
	// evaluate in. Every accessor must answer without panicking.
	var c *EvalContext

	if got := c.TypeName(); got != "" {
		t.Errorf("nil TypeName() = %q; want empty", got)
	}
	if got := c.Tags(); got != nil {
		t.Errorf("nil Tags() = %v; want nil", got)
	}
	if _, ok := c.ID(); ok {
		t.Error("nil ID() reported ok")
	}
	if _, ok := c.Version(); ok {
		t.Error("nil Version() reported ok")
	}
	if got := c.User(); got != "" {
		t.Errorf("nil User() = %q; want empty", got)
	}
	if _, ok := c.Timestamp(); ok {
		t.Error("nil Timestamp() reported ok")
	}
	// Reading a tag off a nil context is the empty string, not a panic.
	if got := c.Tags()["k"]; got != "" {
		t.Errorf("nil Tags()[k] = %q; want empty", got)
	}
}

func TestTagValuePrefersContextElementOverNamedSet(t *testing.T) {
	gs := newGS()
	// from names a set holding a *different* value, so a result of "ctx-value"
	// can only have come from the context element.
	tv := NewTagValue(1, map[string]string{"from": "other", "k": "name"}, gs).(*TagValue)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	other := datatypes.NewSet()
	other.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 99, Tags: map[string]string{"name": "set-value"}},
	}
	rman.SwapSet("other", other)

	n := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "ctx-value"}}
	if got := tv.EvalString(rman, NodeContext(datatypes.UnindexedBucket, &n)); got != "ctx-value" {
		t.Fatalf("with a context, EvalString = %q; want %q", got, "ctx-value")
	}

	// With no context, the Phase 4b named-set fallback still applies.
	if got := tv.EvalString(rman, nil); got != "set-value" {
		t.Fatalf("with no context, EvalString = %q; want the named set's %q", got, "set-value")
	}
}

func TestTagValueWithContextIgnoresMissingKeyAndTaglessElement(t *testing.T) {
	gs := newGS()
	tv := NewTagValue(1, map[string]string{"k": "name"}, gs).(*TagValue)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	withOther := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}}
	if got := tv.EvalString(rman, NodeContext(datatypes.UnindexedBucket, &withOther)); got != "" {
		t.Errorf("absent key = %q; want empty", got)
	}

	tagless := datatypes.NodeSkeleton{ID: 2}
	if got := tv.EvalString(rman, NodeContext(datatypes.UnindexedBucket, &tagless)); got != "" {
		t.Errorf("tagless element = %q; want empty", got)
	}
}

// TestAKeyOnlyContextHasNoElement pins the state make's generic set-prop
// evaluates in: a key is in scope and there is no element, and every accessor
// must answer as it does for a nil receiver. Without this, an evaluator that
// tests `ctx != nil` would read a key-only context as an element with no id,
// no tags and no type.
func TestAKeyOnlyContextHasNoElement(t *testing.T) {
	key := "amenity"
	ctx := (*EvalContext)(nil).WithKey(&key)

	if ctx.HasElement() {
		t.Fatalf("a key-only context must not report an element")
	}
	if ctx.Key == nil || *ctx.Key != key {
		t.Fatalf("Key = %v; want %q", ctx.Key, key)
	}
	if name := ctx.TypeName(); name != "" {
		t.Errorf("TypeName = %q; want empty", name)
	}
	if tags := ctx.Tags(); tags != nil {
		t.Errorf("Tags = %v; want nil", tags)
	}
	if _, ok := ctx.ID(); ok {
		t.Errorf("ID reported ok on a key-only context")
	}
}

// TestWithKeyKeepsTheElement is the other direction: convert evaluates each
// key against the current element, so WithKey must copy rather than replace.
func TestWithKeyKeepsTheElement(t *testing.T) {
	n := datatypes.NodeSkeleton{ID: 7, Tags: map[string]string{"amenity": "cafe"}}
	base := NodeContext(datatypes.UnindexedBucket, &n)

	key := "amenity"
	withKey := base.WithKey(&key)

	if !withKey.HasElement() || withKey.Node != &n {
		t.Fatalf("WithKey must keep the element")
	}
	if base.Key != nil {
		t.Fatalf("WithKey must not write back into the context it copied")
	}
}

func TestGenericReadsTheIteratedKey(t *testing.T) {
	gs := newGS()
	g := NewGeneric(1, nil, gs).(*Generic)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	n := datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}}
	ctx := NodeContext(datatypes.UnindexedBucket, &n)

	present, absent := "amenity", "name"
	if got := g.EvalString(rman, ctx.WithKey(&present)); got != "cafe" {
		t.Errorf("with the key in scope = %q; want %q", got, "cafe")
	}
	if got := g.EvalString(rman, ctx.WithKey(&absent)); got != "" {
		t.Errorf("absent key = %q; want empty", got)
	}
	// No key in scope, and no element at all: both are "".
	if got := g.EvalString(rman, ctx); got != "" {
		t.Errorf("no key in scope = %q; want empty", got)
	}
	if got := g.EvalString(rman, (*EvalContext)(nil).WithKey(&present)); got != "" {
		t.Errorf("no element = %q; want empty", got)
	}
	if got := g.EvalString(rman, nil); got != "" {
		t.Errorf("no context = %q; want empty", got)
	}
}

// TestAggregatorCarriesTheKeyIntoEachElement is what make's generic-key mode
// rests on: `set(::)` under an iterated key reads each element's value for
// that key, so the aggregator must pass the key on where it replaces the
// element.
func TestAggregatorCarriesTheKeyIntoEachElement(t *testing.T) {
	gs := newGS()
	agg := statement.Create("eval-set", 1, map[string]string{"from": "src"}, gs)
	agg.AddStatement(NewGeneric(1, nil, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"name": "first"}},
		{ID: 2, Tags: map[string]string{"name": "second"}},
	}
	rman.SwapSet("src", src)

	key := "name"
	got := agg.(Evaluator).EvalString(rman, (*EvalContext)(nil).WithKey(&key))
	if got != "first;second" {
		t.Fatalf("set(::) over the key %q = %q; want %q", key, got, "first;second")
	}
}
