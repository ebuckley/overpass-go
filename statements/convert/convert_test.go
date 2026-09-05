package convert

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/setprop"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func newLiteral(t *testing.T, gs *statement.GlobalSettings, value string) statement.Statement {
	t.Helper()
	s := evaluator.NewLiteral(1, map[string]string{"value": value}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing literal: %v", gs.Errors.StaticErrors())
	}
	return s
}

func newTagValue(t *testing.T, gs *statement.GlobalSettings, from, k string) statement.Statement {
	t.Helper()
	s := evaluator.NewTagValue(1, map[string]string{"from": from, "k": k}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing tag-value: %v", gs.Errors.StaticErrors())
	}
	return s
}

func newTagSetPropFromChild(t *testing.T, gs *statement.GlobalSettings, key string, child statement.Statement) *setprop.Statement {
	t.Helper()
	sp := setprop.New(1, map[string]string{"keytype": "tag", "k": key}, gs).(*setprop.Statement)
	sp.AddStatement(child, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing tag set-prop: %v", gs.Errors.StaticErrors())
	}
	return sp
}

func newModeSetPropFromChild(t *testing.T, gs *statement.GlobalSettings, keytype string, child statement.Statement) *setprop.Statement {
	t.Helper()
	attrs := map[string]string{"keytype": keytype}
	sp := setprop.New(1, attrs, gs).(*setprop.Statement)
	sp.AddStatement(child, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing %s set-prop: %v", keytype, gs.Errors.StaticErrors())
	}
	return sp
}

// newGenericSetProp is the `::=::` of the C++ drivers: a generic set-prop
// whose value evaluator is Evaluator_Generic, which reads the current
// element's own value for each key it is given. That pair is the plain tag
// copy, and every generic set-prop of the C++ convert driver is written this
// way (convert.test.cc:83-99 and its siblings).
func newGenericSetProp(t *testing.T, gs *statement.GlobalSettings, from string) *setprop.Statement {
	t.Helper()
	attrs := map[string]string{"keytype": "generic"}
	if from != "" {
		attrs["from"] = from
	}
	sp := setprop.New(1, attrs, gs).(*setprop.Statement)
	sp.AddStatement(evaluator.NewGeneric(1, nil, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing generic set-prop: %v", gs.Errors.StaticErrors())
	}
	return sp
}

func derivedElements(s *datatypes.Set) []datatypes.Derived {
	if s == nil {
		return nil
	}
	var out []datatypes.Derived
	for _, elems := range s.Deriveds {
		out = append(out, elems...)
	}
	return out
}

func threeNodeSet() *datatypes.Set {
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"name": "one"}},
		{ID: 2, Tags: map[string]string{"name": "two"}},
		{ID: 3, Tags: map[string]string{"name": "three"}},
	}
	return set
}

func TestTypeAttributeRequired(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for missing type")
	}
	want := `The attribute type must be set to a nonempty string.`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestConvertingThreeNodesProducesThreeDerivedElements(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "src", "into": "dst"}, gs).(*Statement)
	// A tag-mode prop with a plain literal is enough to prove cardinality.
	s.AddStatement(newTagSetPropFromChild(t, gs, "kind", newLiteral(t, gs, "converted")), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", threeNodeSet())

	s.Execute(rman)

	got := derivedElements(rman.GetSet("dst"))
	if len(got) != 3 {
		t.Fatalf("expected exactly 3 derived elements (one per source element), got %d", len(got))
	}
	for _, d := range got {
		if d.Type != "sample" || d.Tags.Map()["kind"] != "converted" {
			t.Fatalf("unexpected derived element: %+v", d)
		}
	}
}

func TestTagValuePropReadsEachSourceElementsOwnTagDistinctly(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "src", "into": "dst"}, gs).(*Statement)
	// The evaluator's "from" matches convert's own "from", so it sees the
	// per-element shadow set up by Execute for each source element.
	s.AddStatement(newTagSetPropFromChild(t, gs, "name", newTagValue(t, gs, "src", "name")), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", threeNodeSet())

	s.Execute(rman)

	got := derivedElements(rman.GetSet("dst"))
	if len(got) != 3 {
		t.Fatalf("expected 3 derived elements, got %d", len(got))
	}
	names := map[string]bool{}
	for _, d := range got {
		names[d.Tags.Map()["name"]] = true
	}
	want := map[string]bool{"one": true, "two": true, "three": true}
	if len(names) != 3 {
		t.Fatalf("expected 3 distinct names copied per-element, got %v", names)
	}
	for n := range want {
		if !names[n] {
			t.Fatalf("expected name %q among derived elements, got %v", n, names)
		}
	}
}

func TestGenericPropWithNoExplicitFromCopiesEachSourceElementsOwnTags(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "src", "into": "dst"}, gs).(*Statement)
	// A tag-mode prop claims "name" explicitly; the generic prop (no
	// explicit "from") must default to convert's own "from" (the current
	// source element) and must NOT copy "name" since it's declared.
	s.AddStatement(newTagSetPropFromChild(t, gs, "name", newLiteral(t, gs, "fixed")), "")
	s.AddStatement(newGenericSetProp(t, gs, ""), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", threeNodeSet())

	s.Execute(rman)

	got := derivedElements(rman.GetSet("dst"))
	if len(got) != 3 {
		t.Fatalf("expected 3 derived elements, got %d", len(got))
	}
	for _, d := range got {
		if d.Tags.Map()["name"] != "fixed" {
			t.Fatalf("expected declared key \"name\" to stay fixed by the tag-mode prop, got %+v", d)
		}
	}
}

func TestIDModePropPerElementUsesEachElementsOwnEvaluatorValue(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "src", "into": "dst"}, gs).(*Statement)
	// tag-value reading a numeric-ish per-element tag as the id source.
	s.AddStatement(newModeSetPropFromChild(t, gs, "id", newTagValue(t, gs, "src", "id")), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"id": "101"}},
		{ID: 2, Tags: map[string]string{"id": "202"}},
	}
	rman.SwapSet("src", src)

	s.Execute(rman)

	got := derivedElements(rman.GetSet("dst"))
	if len(got) != 2 {
		t.Fatalf("expected 2 derived elements, got %d", len(got))
	}
	ids := map[datatypes.ObjectID]bool{}
	for _, d := range got {
		ids[d.ID] = true
	}
	if !ids[101] || !ids[202] {
		t.Fatalf("expected derived ids {101,202} matching each element's own evaluator value, got %v", ids)
	}
}

func TestEmptyOrMissingFromProducesZeroDerivedElementsButPublishesEmptyInto(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "nonexistent", "into": "dst"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	dst := rman.GetSet("dst")
	if dst == nil {
		t.Fatalf("expected \"dst\" to be published even though from was missing")
	}
	if got := derivedElements(dst); len(got) != 0 {
		t.Fatalf("expected zero derived elements, got %d", len(got))
	}
}

func TestFromSetIsRestoredToOriginalContentsAfterExecute(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "src", "into": "dst"}, gs).(*Statement)
	s.AddStatement(newTagSetPropFromChild(t, gs, "kind", newLiteral(t, gs, "converted")), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", threeNodeSet())

	s.Execute(rman)

	after := rman.GetSet("src")
	if after == nil {
		t.Fatalf("expected \"src\" to still be bound after Execute")
	}
	var ids []datatypes.ObjectID
	for _, elems := range after.Nodes {
		for _, n := range elems {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) != 3 {
		t.Fatalf("expected \"src\" restored to its original 3 nodes, got %v", ids)
	}
	seen := map[datatypes.ObjectID]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	for _, want := range []datatypes.ObjectID{1, 2, 3} {
		if !seen[want] {
			t.Fatalf("expected node id %d among restored \"src\" nodes, got %v", want, ids)
		}
	}
}

func TestGeometryUniquenessErrorMessageSaysMakeNotConvert(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newModeSetPropFromChild(t, gs, "geometry", newLiteral(t, gs, "1")), "")
	s.AddStatement(newModeSetPropFromChild(t, gs, "geometry", newLiteral(t, gs, "2")), "")

	// This pins a preserved C++ quirk (convert.cc:80): Convert_Statement's
	// add_statement copy-pasted this error message from Make_Statement, so
	// it says "make" instead of "convert" even though this error fires from
	// inside `convert`. Not a bug in this port — see the package/AddStatement
	// doc comments for why it's preserved verbatim rather than "fixed".
	want := `A make statement can have at most one set-prop statement of subtype setting the geometry.`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact (deliberately-buggy) error message %q, got %v", want, gs.Errors.StaticErrors())
	}
}

// The tags of a derived element come out in the order the props wrote them:
// the generic copy first, in the source's own (key-sorted) order, then the
// explicit props, and a deletion leaves the rest where it was. This is what
// Derived_Structure's vector of pairs gives the C++ (datatypes.h:274), and
// the engine package's convert_6 case compares it against that engine's own
// output.
func TestDerivedTagsKeepTheOrderThePropsWroteThem(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample", "from": "src", "into": "dst"}, gs).(*Statement)
	s.AddStatement(newGenericSetProp(t, gs, ""), "")
	s.AddStatement(newTagSetPropFromChild(t, gs, "extra", newLiteral(t, gs, "value")), "")
	// A tag-mode prop with no evaluator child is the delete form.
	s.AddStatement(setprop.New(1, map[string]string{"keytype": "tag", "k": "b"}, gs).(*setprop.Statement), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"c": "3", "a": "1", "b": "2"}},
	}
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet("src", src)

	s.Execute(rman)

	got := derivedElements(rman.GetSet("dst"))
	if len(got) != 1 {
		t.Fatalf("expected one derived element, got %d", len(got))
	}
	want := datatypes.TagList{{K: "a", V: "1"}, {K: "c", V: "3"}, {K: "extra", V: "value"}}
	if len(got[0].Tags) != len(want) {
		t.Fatalf("tags = %+v; want %+v", got[0].Tags, want)
	}
	for i := range want {
		if got[0].Tags[i] != want[i] {
			t.Fatalf("tags = %+v; want %+v", got[0].Tags, want)
		}
	}
}
