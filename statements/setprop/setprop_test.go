package setprop

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/evaluator"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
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

// fakeNonEvaluator is a statement.Statement that does not implement
// evaluator.Evaluator.
type fakeNonEvaluator struct {
	statement.Base
}

func (f *fakeNonEvaluator) Name() string                   { return "fake-non-evaluator" }
func (f *fakeNonEvaluator) ResultName() string             { return "" }
func (f *fakeNonEvaluator) Execute(rman *resource.Manager) {}

func newFakeNonEvaluator(gs *statement.GlobalSettings) *fakeNonEvaluator {
	f := &fakeNonEvaluator{}
	f.Init(1, gs.Errors, f)
	return f
}

func TestKeytypeVariantsConstructCorrectly(t *testing.T) {
	cases := []struct {
		keytype string
		attrs   map[string]string
		mode    Mode
	}{
		{"tag", map[string]string{"keytype": "tag", "k": "amenity"}, ModeTag},
		{"id", map[string]string{"keytype": "id"}, ModeID},
		{"geometry", map[string]string{"keytype": "geometry"}, ModeGeometry},
		{"generic", map[string]string{"keytype": "generic"}, ModeGeneric},
	}
	for _, c := range cases {
		gs := newGS()
		s := New(1, c.attrs, gs).(*Statement)
		if gs.Errors.HasStaticError() {
			t.Fatalf("keytype=%q: unexpected static errors: %v", c.keytype, gs.Errors.StaticErrors())
		}
		if s.Mode() != c.mode {
			t.Fatalf("keytype=%q: expected mode %v, got %v", c.keytype, c.mode, s.Mode())
		}
	}
}

func TestInvalidKeytypeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"keytype": "bogus"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for an invalid keytype")
	}
	want := `For the attribute "keytype" of the element "set-prop" the only allowed values are "tag", "id", "geometry", or "generic".`
	if !containsString(gs.Errors.StaticErrors(), want) {
		t.Fatalf("expected exact error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestMissingKUnderTagKeytypeIsStaticError(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"keytype": "tag"}, gs)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for missing k under keytype=tag")
	}
	want := `For the statement "set-prop" in mode "keytype"="tag", the attribute "k" must be nonempty.`
	if !containsString(gs.Errors.StaticErrors(), want) {
		t.Fatalf("expected exact error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestFromSetUnderNonGenericKeytypeIsStaticError(t *testing.T) {
	for _, keytype := range []string{"tag", "id", "geometry"} {
		gs := newGS()
		attrs := map[string]string{"keytype": keytype, "from": "other"}
		if keytype == "tag" {
			attrs["k"] = "amenity"
		}
		New(1, attrs, gs)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("keytype=%q: expected a static error for from set under non-generic keytype", keytype)
		}
		want := `The attribute "from" of the element "set-prop" can only be set to a non-empty value if "keytype" is "generic".`
		if !containsString(gs.Errors.StaticErrors(), want) {
			t.Fatalf("keytype=%q: expected exact error message, got %v", keytype, gs.Errors.StaticErrors())
		}
	}
}

func TestFromSetUnderGenericKeytypeIsFine(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "generic", "from": "other"}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	if s.From() != "other" {
		t.Fatalf("expected From() == %q, got %q", "other", s.From())
	}
}

func TestAddStatementRejectsSecondEvaluatorChild(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "tag", "k": "amenity"}, gs).(*Statement)

	s.AddStatement(newLiteral(t, gs, "cafe"), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors after first child: %v", gs.Errors.StaticErrors())
	}

	s.AddStatement(newLiteral(t, gs, "bar"), "")
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a second evaluator child")
	}
	want := `set-prop must have exactly one evaluator substatement.`
	if !containsString(gs.Errors.StaticErrors(), want) {
		t.Fatalf("expected exact error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestAddStatementRejectsNonEvaluatorChild(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "tag", "k": "amenity"}, gs).(*Statement)

	c := newFakeNonEvaluator(gs)
	s.AddStatement(c, "")
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a non-evaluator child")
	}
	want := "Element \"fake-non-evaluator\" cannot be subelement of element \"set-prop\"."
	if !containsString(gs.Errors.StaticErrors(), want) {
		t.Fatalf("expected exact error message, got %v", gs.Errors.StaticErrors())
	}
}

func TestApplyModeTagSetsValue(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "tag", "k": "amenity"}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "cafe"), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	var result datatypes.Derived
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if tagOf(result.Tags, "amenity") != "cafe" {
		t.Fatalf("expected into[\"amenity\"] == \"cafe\", got %q", tagOf(result.Tags, "amenity"))
	}
	if idSet {
		t.Fatalf("ModeTag must not touch idSet")
	}
}

func TestApplyModeTagDeletesKeyWhenNoValue(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "tag", "k": "amenity"}, gs).(*Statement)
	// No evaluator child attached: the delete form.
	if s.HasValue() {
		t.Fatalf("expected HasValue() == false with no attached evaluator")
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	result := datatypes.Derived{Tags: datatypes.TagList{{K: "amenity", V: "cafe"}, {K: "name", V: "Joe's"}}}
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if _, ok := result.Tags.Get("amenity"); ok {
		t.Fatalf("expected \"amenity\" to be deleted, got %v", result.Tags)
	}
	if tagOf(result.Tags, "name") != "Joe's" {
		t.Fatalf("expected unrelated key to survive, got %v", result.Tags)
	}
}

func TestApplyModeIDValidNumericString(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "id"}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "42"), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	var result datatypes.Derived
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if !idSet {
		t.Fatalf("expected idSet == true")
	}
	if result.ID != 42 {
		t.Fatalf("expected id == 42, got %d", result.ID)
	}
}

func TestApplyModeIDInvalidNumericStringLeavesIDUntouched(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "id"}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "not-a-number"), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	result := datatypes.Derived{ID: 99}
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if idSet {
		t.Fatalf("expected idSet to remain false on unparseable id")
	}
	if result.ID != 99 {
		t.Fatalf("expected id to remain untouched (99), got %d", result.ID)
	}
}

// TestApplyModeIDFirstWinsAgainstASecondEvaluator pins a fix: Apply must not
// let a second ModeID Apply call overwrite an id already set by a prior one
// in the same accumulator, matching Set_Prop_Plain_Task::process's
// `if (!id_set)` guard. make/convert's AddStatement records a static error
// for a second id-mode set-prop but still appends it (matching C++), so
// Apply is the only remaining guard against silent overwrite.
func TestApplyModeIDFirstWinsAgainstASecondEvaluator(t *testing.T) {
	gs := newGS()
	first := New(1, map[string]string{"keytype": "id"}, gs).(*Statement)
	first.AddStatement(newLiteral(t, gs, "1"), "")
	second := New(1, map[string]string{"keytype": "id"}, gs).(*Statement)
	second.AddStatement(newLiteral(t, gs, "2"), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	var result datatypes.Derived
	idSet := false

	first.Apply(rman, nil, &result, &idSet, nil)
	second.Apply(rman, nil, &result, &idSet, nil)

	if result.ID != 1 {
		t.Fatalf("expected the first evaluator's id (1) to win, got %d", result.ID)
	}
}

// TestKeyReportsNoKeyWhenTagKeytypeHasEmptyK pins a fix: a "tag"-mode
// set-prop whose required "k" attribute was left empty (already a static
// error at construction) must not report itself as key-bearing — mirrors
// C++'s get_key() returning null in that case (key stays unset, only
// populated in the attributes["k"] != "" branch), so make/convert's
// AddStatement routes it into the id/geometry/generic uniqueness checks
// like any other incomplete set-prop, not the key-collision check.
func TestKeyReportsNoKeyWhenTagKeytypeHasEmptyK(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "tag"}, gs).(*Statement)
	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for missing k")
	}

	if key, hasKey := s.Key(); hasKey {
		t.Fatalf("expected hasKey == false for an empty-k tag-mode set-prop, got (%q, true)", key)
	}
}

// TestApplyModeTagSkipsEmptyKey pins a fix: Apply's ModeTag branch must not
// leak an empty-string key into the result map for the same broken
// (missing-k) set-prop as above, even if a test calls Execute directly
// without checking for static errors first.
func TestApplyModeTagSkipsEmptyKey(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "tag"}, gs).(*Statement)
	// Use a separate GlobalSettings for the literal child so its
	// construction isn't rejected by the set-prop's already-recorded
	// missing-k static error (newLiteral fails the test on any pre-existing
	// error in the GlobalSettings it's passed).
	s.AddStatement(newLiteral(t, newGS(), "value"), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	var result datatypes.Derived
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if _, ok := result.Tags.Get(""); ok {
		t.Fatalf("expected no empty-string key to leak into the result, got %+v", result.Tags)
	}
	if len(result.Tags) != 0 {
		t.Fatalf("expected no keys at all to be set, got %+v", result.Tags)
	}
}

// TestApplyModeGeometryIgnoresAStringChild pins the run-time half of the
// choice evaluator/geometry.go documents: a set-prop in geometry mode whose
// child has no geometry valuation writes nothing at all, where the C++
// refuses the query while it parses.
func TestApplyModeGeometryIgnoresAStringChild(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "geometry"}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "whatever"), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	result := datatypes.Derived{ID: 7, Tags: datatypes.TagList{{K: "existing", V: "value"}}}
	idSet := true

	s.Apply(rman, nil, &result, &idSet, nil)

	if len(result.Tags) != 1 || tagOf(result.Tags, "existing") != "value" {
		t.Fatalf("expected the tag list untouched, got %v", result.Tags)
	}
	if !idSet || result.ID != 7 {
		t.Fatalf("expected id/idSet untouched, got id=%d idSet=%v", result.ID, idSet)
	}
	if result.Geom.Kind() != geometry.KindNull {
		t.Fatalf("expected no geometry, got kind %v", result.Geom.Kind())
	}
}

// TestApplyModeGeometryWritesAGeometry is the other half: a geometry-valued
// child does write, which is what Set_Prop_Geometry_Task::process does and
// what makes `make x(::geom=...)` produce anything at all.
func TestApplyModeGeometryWritesAGeometry(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "geometry"}, gs).(*Statement)

	pt := statement.Create("eval-point", 1, nil, gs)
	pt.AddStatement(newLiteral(t, gs, "51.5"), "")
	pt.AddStatement(newLiteral(t, gs, "7.25"), "")
	s.AddStatement(pt, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	var result datatypes.Derived
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if result.Geom.Kind() != geometry.KindPoint {
		t.Fatalf("expected a point geometry, got kind %v", result.Geom.Kind())
	}
	if p, ok := result.Geom.Center(); !ok || p.Lat != 51.5 || p.Lon != 7.25 {
		t.Errorf("Center() = %+v, want 51.5/7.25", p)
	}
	if len(result.Tags) != 0 || idSet {
		t.Errorf("geometry mode must touch neither the tags nor the id")
	}
}

// TestApplyModeGenericTakesTheKeysOfTheWholeFromSet is the shape `make` needs
// (Set_Prop_Generic_Task): the keys are the union of every element's keys, and
// the value of each is what the attached evaluator says with that key in
// scope. Here that evaluator is a constant, which is make case 90.
func TestApplyModeGenericTakesTheKeysOfTheWholeFromSet(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "generic", "from": "other"}, gs).(*Statement)
	s.AddStatement(newLiteral(t, gs, "..."), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe", "name": "Joe's"}},
	}
	src.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 1, Tags: map[string]string{"highway": "residential"}},
	}
	rman.SwapSet("other", src)

	var result datatypes.Derived
	idSet := false
	declared := map[string]bool{"name": true}

	// No element context at all, which is what make gives: the keys still
	// come from the set, and only the values would need an element.
	s.Apply(rman, nil, &result, &idSet, declared)

	want := datatypes.TagList{{K: "amenity", V: "..."}, {K: "highway", V: "..."}}
	if len(result.Tags) != len(want) {
		t.Fatalf("Tags = %v, want %v", result.Tags, want)
	}
	for i, tag := range want {
		if result.Tags[i] != tag {
			t.Fatalf("Tags = %v, want %v (keys are sorted, declared ones dropped)", result.Tags, want)
		}
	}
}

// TestApplyModeGenericTakesTheCurrentElementsKeysWithoutFrom is the shape
// `convert` needs (Set_Prop_Plain_Task's generic branch): the keys are the
// current element's own, and `::` reads that element's value for each — which
// together is the plain tag copy every convert case makes.
func TestApplyModeGenericTakesTheCurrentElementsKeysWithoutFrom(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "generic"}, gs).(*Statement)
	s.AddStatement(evaluator.NewGeneric(1, nil, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	way := datatypes.WaySkeleton{ID: 1, Tags: map[string]string{
		"highway": "residential", "surface": "asphalt",
	}}

	var result datatypes.Derived
	idSet := false
	declared := map[string]bool{"surface": true}

	s.Apply(rman, evaluator.WayContext(datatypes.UnindexedBucket, &way), &result, &idSet, declared)

	if tagOf(result.Tags, "highway") != "residential" {
		t.Fatalf("expected highway copied, got %v", result.Tags)
	}
	if _, ok := result.Tags.Get("surface"); ok {
		t.Fatalf("expected declared key \"surface\" excluded, got %v", result.Tags)
	}
}

// TestApplyModeGenericWithoutFromAndWithoutAnElementWritesNothing pins what a
// generic set-prop on a `make` with no "from" does: there is no key set to
// take, so it writes nothing. The C++ agrees — its get_task builds the generic
// task out of the named set alone — and its parser refuses `::=` outside
// convert for the same reason.
func TestApplyModeGenericWithoutFromAndWithoutAnElementWritesNothing(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "generic"}, gs).(*Statement)
	s.AddStatement(evaluator.NewGeneric(1, nil, gs), "")

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	var result datatypes.Derived
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if len(result.Tags) != 0 {
		t.Fatalf("expected no tags, got %v", result.Tags)
	}
}

// TestApplyModeGenericWithoutAValueWritesNothing pins the C++'s `if (!rhs)
// return;`: a generic set-prop with no evaluator child has no value to write,
// whatever keys are in reach.
func TestApplyModeGenericWithoutAValueWritesNothing(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"keytype": "generic", "from": "other"}, gs).(*Statement)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("other", src)

	var result datatypes.Derived
	idSet := false

	s.Apply(rman, nil, &result, &idSet, nil)

	if len(result.Tags) != 0 {
		t.Fatalf("expected no tags, got %v", result.Tags)
	}
}

func containsString(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// tagOf is the value under k, or "" -- the reading half of what a
// map[string]string gave these tests before Derived tags became ordered.
func tagOf(l datatypes.TagList, k string) string {
	v, _ := l.Get(k)
	return v
}
