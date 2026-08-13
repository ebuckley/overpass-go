// This file's tests are Phase 10e-2's coverage of the make/convert grammar
// (synthesis.go) and of set-prop's evaluator maker (statements/setprop/ql.go).
// Like parser_test.go it lives in package ql_test and shares its helpers.
package ql_test

import (
	"testing"

	"overpass-go/datatypes"
	"overpass-go/resource"
	"overpass-go/store"

	_ "overpass-go/statements/convert"
	_ "overpass-go/statements/make"
	_ "overpass-go/statements/setprop"
)

// derivedTags returns the tags of the single derived element published under
// name, failing the test if there isn't exactly one.
func derivedTags(t *testing.T, rman *resource.Manager, name string) map[string]string {
	t.Helper()
	set := rman.GetSet(name)
	if set == nil {
		t.Fatalf("no set published under %q", name)
	}
	deriveds := set.Deriveds[datatypes.UnindexedBucket]
	if len(deriveds) != 1 {
		t.Fatalf("expected exactly one derived element under %q, got %+v", name, deriveds)
	}
	return deriveds[0].Tags.Map()
}

// --- make -----------------------------------------------------------------

func TestMakeWithLiteralProperties(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`make stat name="Foo", count="3";`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "make" {
		t.Fatalf("expected a make statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	tags := derivedTags(t, rman, "_")
	if tags["name"] != "Foo" || tags["count"] != "3" {
		t.Fatalf("expected both properties set, got %+v", tags)
	}
}

func TestMakeWithInto(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`make stat name="Foo"->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	if tags := derivedTags(t, rman, "result"); tags["name"] != "Foo" {
		t.Fatalf("expected the derived element under \"result\", got %+v", tags)
	}
}

// TestMakePropertyFromATagValue covers a property whose value is a tag
// lookup rather than a literal -- the same evaluator chain if's condition
// uses, reached through set-prop's value subtree.
func TestMakePropertyFromATagValue(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`make stat name=t["name"];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"name": "Bar"}},
	}
	rman.SwapSet("_", src)

	stmt.Execute(rman)

	if tags := derivedTags(t, rman, "_"); tags["name"] != "Bar" {
		t.Fatalf("expected the tag value to be copied, got %+v", tags)
	}
}

// --- convert --------------------------------------------------------------

func TestConvertWithFromAndGenericTagCopy(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`.src convert stat ::=::, extra="1"->.result;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "convert" {
		t.Fatalf("expected a convert statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("src", src)

	stmt.Execute(rman)

	tags := derivedTags(t, rman, "result")
	if tags["amenity"] != "cafe" || tags["extra"] != "1" {
		t.Fatalf("expected the copied tag and the explicit one, got %+v", tags)
	}
}

// TestGenericPropertyOutsideConvertIsStaticError pins set-prop's own context
// gate: "::=" is only meaningful in convert.
func TestGenericPropertyOutsideConvertIsStaticError(t *testing.T) {
	_, gs := parseQL(`make stat ::="x";`)
	requireStaticError(t, gs, "The generic tag set property can only be called from convert")
}

// --- set-prop spellings ---------------------------------------------------

func TestSpecialPropertySpellings(t *testing.T) {
	for _, src := range []string{`make stat ::id="42";`, `make stat ::geom="x";`} {
		stmt, gs := parseQL(src)
		requireNoStaticErrors(t, gs)
		if stmt == nil || stmt.Name() != "make" {
			t.Fatalf("%s: expected a make statement, got %v", src, stmt)
		}
	}
}

func TestUnknownSpecialPropertyIsStaticError(t *testing.T) {
	_, gs := parseQL(`make stat ::bogus="x";`)
	requireStaticError(t, gs, `The only allowed special properties are "id" and "geometry"`)
}

// TestTagDeletionProperty covers the "!k" spelling, which set-prop's maker
// handles before the equal-sign shapes.
func TestTagDeletionProperty(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`.src convert stat ::=::, !amenity->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe", "name": "Foo"}},
	}
	rman.SwapSet("src", src)

	stmt.Execute(rman)

	tags := derivedTags(t, rman, "result")
	if _, present := tags["amenity"]; present {
		t.Fatalf("expected the deleted tag to be absent, got %+v", tags)
	}
	if tags["name"] != "Foo" {
		t.Fatalf("expected the other tags to survive, got %+v", tags)
	}
}

// --- make/convert errors --------------------------------------------------

func TestPropertyWithoutAValueIsStaticError(t *testing.T) {
	_, gs := parseQL(`make stat name=;`)
	requireStaticError(t, gs, "To set a property it must have a value to the right of the equal sign")
}

func TestPropertyWithoutANameIsStaticError(t *testing.T) {
	_, gs := parseQL(`make stat ="x";`)
	requireStaticError(t, gs, "To set a property it must have a name to the left of the equal sign")
}

func TestMakeWithoutAClassNameIsStaticError(t *testing.T) {
	_, gs := parseQL(`make "quoted" name="x";`)
	requireStaticError(t, gs, `Element class name expected - '"quoted"' found.`)
}

// TestMakeWithNoPropertiesAtAll covers the empty-property-list path (the
// token tree has no content), which is legal.
func TestMakeWithNoPropertiesAtAll(t *testing.T) {
	stmt, gs := parseQL(`make stat;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "make" {
		t.Fatalf("expected a make statement, got %v", stmt)
	}
}

// TestEqualsOutsideAPropertyListIsNotASetProp pins set-prop's maker declining
// outside make/convert: in an if condition, "=" has no evaluator meaning at
// all and falls through to createEvaluator's operator diagnostics.
func TestEqualsOutsideAPropertyListIsNotASetProp(t *testing.T) {
	_, gs := parseQL(`if ("a" = "b") {.x;}`)
	requireStaticError(t, gs, `"=" cannot be used as binary operator`)
}

// TestGenericPropertyWithAnExplicitSource covers the generic property's
// named-source spelling. The set name goes to the LEFT of the "::"
// ("src::=::"), since set_prop.cc reads it from the "::" node's own left
// child -- "::src=" instead parses as a special property named "src" and is
// rejected as one (pinned by TestUnknownSpecialPropertyIsStaticError).
func TestGenericPropertyWithAnExplicitSource(t *testing.T) {
	tx := store.NewMemTransaction()

	stmt, gs := parseQL(`.src convert stat src::=::->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
	}
	rman.SwapSet("src", src)

	stmt.Execute(rman)

	if tags := derivedTags(t, rman, "result"); tags["amenity"] != "cafe" {
		t.Fatalf("expected the tags copied from the named set, got %+v", tags)
	}
}

// TestPropertyNameWithASpecialCharacterIsStaticError pins set_prop.cc's own
// hint: an unquoted property name that parses as an expression rather than a
// single token.
func TestPropertyNameWithASpecialCharacterIsStaticError(t *testing.T) {
	_, gs := parseQL(`make stat a-b="x";`)
	requireStaticError(t, gs, `if special character "-" is present in property name then the property name must be in quotes`)
}
