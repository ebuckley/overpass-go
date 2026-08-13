package evaluator

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/geo"
	"overpass-go/resource"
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
