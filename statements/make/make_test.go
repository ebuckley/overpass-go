package make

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

// newTagSetProp builds a keytype="tag" set-prop with the given key, with a
// Literal evaluator attached producing value.
func newTagSetProp(t *testing.T, gs *statement.GlobalSettings, key, value string) *setprop.Statement {
	t.Helper()
	sp := setprop.New(1, map[string]string{"keytype": "tag", "k": key}, gs).(*setprop.Statement)
	sp.AddStatement(newLiteral(t, gs, value), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing tag set-prop: %v", gs.Errors.StaticErrors())
	}
	return sp
}

func newModeSetProp(t *testing.T, gs *statement.GlobalSettings, keytype, value string) *setprop.Statement {
	t.Helper()
	sp := setprop.New(1, map[string]string{"keytype": keytype}, gs).(*setprop.Statement)
	sp.AddStatement(newLiteral(t, gs, value), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors constructing %s set-prop: %v", keytype, gs.Errors.StaticErrors())
	}
	return sp
}

// fakeNonSetProp is a statement.Statement that is not a *setprop.Statement.
type fakeNonSetProp struct {
	statement.Base
}

func (f *fakeNonSetProp) Name() string                   { return "fake-non-set-prop" }
func (f *fakeNonSetProp) ResultName() string             { return "" }
func (f *fakeNonSetProp) Execute(rman *resource.Manager) {}

func newFakeNonSetProp(gs *statement.GlobalSettings) *fakeNonSetProp {
	f := &fakeNonSetProp{}
	f.Init(1, gs.Errors, f)
	return f
}

func derivedElements(s *datatypes.Set) []datatypes.Derived {
	var out []datatypes.Derived
	for _, elems := range s.Deriveds {
		out = append(out, elems...)
	}
	return out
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

func TestSingleTagPropProducesOneDerivedElement(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newTagSetProp(t, gs, "amenity", "cafe"), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	got := derivedElements(rman.GetSet("_"))
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 derived element, got %d", len(got))
	}
	if got[0].Type != "sample" || got[0].Tags.Map()["amenity"] != "cafe" {
		t.Fatalf("unexpected derived element: %+v", got[0])
	}
}

func TestIDModePropFixesID(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newModeSetProp(t, gs, "id", "555"), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	s.Execute(rman)

	got := derivedElements(rman.GetSet("_"))
	if len(got) != 1 || got[0].ID != 555 {
		t.Fatalf("expected id 555 fixed by the evaluator, got %+v", got)
	}
}

func TestNoIDModePropDispensesUniqueIDsPerExecution(t *testing.T) {
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)

	s1 := New(1, map[string]string{"type": "sample", "into": "a"}, gs).(*Statement)
	s1.AddStatement(newTagSetProp(t, gs, "amenity", "cafe"), "")
	s1.Execute(rman)

	s2 := New(1, map[string]string{"type": "sample", "into": "b"}, gs).(*Statement)
	s2.AddStatement(newTagSetProp(t, gs, "amenity", "bar"), "")
	s2.Execute(rman)

	id1 := derivedElements(rman.GetSet("a"))[0].ID
	id2 := derivedElements(rman.GetSet("b"))[0].ID

	if id1 == id2 {
		t.Fatalf("expected distinct dispensed ids across two make executions, got %d and %d", id1, id2)
	}
}

func TestDuplicateExplicitKeyIsStaticErrorWithKeyName(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newTagSetProp(t, gs, "amenity", "cafe"), "")
	s.AddStatement(newTagSetProp(t, gs, "amenity", "bar"), "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a duplicate explicit key")
	}
	want := `A key cannot be added twice to an element: "amenity"`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error message %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestSecondIDModePropIsStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newModeSetProp(t, gs, "id", "1"), "")
	s.AddStatement(newModeSetProp(t, gs, "id", "2"), "")

	want := `A make statement can have at most one set-prop statement of subtype setting the id.`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error message %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestSecondGeometryModePropIsStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newModeSetProp(t, gs, "geometry", "1"), "")
	s.AddStatement(newModeSetProp(t, gs, "geometry", "2"), "")

	want := `A make statement can have at most one set-prop statement of subtype setting the geometry.`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error message %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestSecondGenericModePropIsStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)
	s.AddStatement(newModeSetProp(t, gs, "generic", "1"), "")
	s.AddStatement(newModeSetProp(t, gs, "generic", "2"), "")

	want := `A make statement can have at most one any-key set-prop statement.`
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error message %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestNonSetPropChildIsStandardRejectionError(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "sample"}, gs).(*Statement)

	c := newFakeNonSetProp(gs)
	s.AddStatement(c, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error for a non-set-prop child")
	}
	want := "Element \"fake-non-set-prop\" cannot be subelement of element \"make\"."
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exact error message %q, got %v", want, gs.Errors.StaticErrors())
	}
	if len(s.evaluators) != 0 {
		t.Fatalf("expected the non-set-prop child NOT to be appended, got %d evaluators", len(s.evaluators))
	}
}
