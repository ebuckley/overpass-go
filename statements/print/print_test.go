package print

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

func hasError(gs *statement.GlobalSettings, want string) bool {
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == want {
			return true
		}
	}
	return false
}

func TestModeValidation(t *testing.T) {
	for _, m := range []string{"ids_only", "skeleton", "body", "tags", "meta", "count"} {
		gs := newGS()
		New(1, map[string]string{"mode": m}, gs)
		if gs.Errors.HasStaticError() {
			t.Errorf("mode=%q: unexpected static errors: %v", m, gs.Errors.StaticErrors())
		}
	}

	gs := newGS()
	New(1, map[string]string{"mode": "bogus"}, gs)
	want := `For the attribute "mode" of the element "print" the only allowed values are "ids_only", "skeleton", "body", "tags",  "count", or "meta".`
	if !gs.Errors.HasStaticError() || !hasError(gs, want) {
		t.Fatalf("mode=bogus: expected error %q, got %v", want, gs.Errors.StaticErrors())
	}
}

func TestLimitValidation(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"limit": ""}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("limit=\"\": unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	gs = newGS()
	New(1, map[string]string{"limit": "42"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("limit=42: unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	want := `For the attribute "limit" of the element "print" the value must be a non-negative integer.`
	for _, v := range []string{"-1", "abc"} {
		gs = newGS()
		New(1, map[string]string{"limit": v}, gs)
		if !gs.Errors.HasStaticError() || !hasError(gs, want) {
			t.Fatalf("limit=%q: expected error %q, got %v", v, want, gs.Errors.StaticErrors())
		}
	}
}

func TestOrderValidation(t *testing.T) {
	for _, o := range []string{"id", "quadtile"} {
		gs := newGS()
		New(1, map[string]string{"order": o}, gs)
		if gs.Errors.HasStaticError() {
			t.Errorf("order=%q: unexpected static errors: %v", o, gs.Errors.StaticErrors())
		}
	}

	gs := newGS()
	New(1, map[string]string{"order": "bogus"}, gs)
	want := `For the attribute "order" of the element "print" the only allowed values are "id" or "quadtile".`
	if !gs.Errors.HasStaticError() || !hasError(gs, want) {
		t.Fatalf("order=bogus: expected error %q, got %v", want, gs.Errors.StaticErrors())
	}
}

// TestOrderQTMatchesAscObservableBehavior pins that order="quadtile" doesn't
// change Execute's observable behavior versus order="id" for the same
// input, since this rewrite has no quadtile index to sort by — same
// reasoning as statements/user's criterion="touched"-equals-"last" pinning
// test from Phase 7.
func TestOrderQTMatchesAscObservableBehavior(t *testing.T) {
	from := "_"
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}

	run := func(order string) Counts {
		gs := newGS()
		s := New(1, map[string]string{"mode": "count", "order": order, "from": from}, gs).(*Statement)
		if gs.Errors.HasStaticError() {
			t.Fatalf("order=%q: unexpected static errors: %v", order, gs.Errors.StaticErrors())
		}
		rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
		rman.SwapSet(from, set)
		s.Execute(rman)
		return s.LastCounts
	}

	asc := run("id")
	qt := run("quadtile")
	if asc != qt {
		t.Fatalf("expected order=asc and order=qt to produce identical LastCounts, got asc=%+v qt=%+v", asc, qt)
	}
}

func TestBboxValidation(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"s": "10", "w": "10", "n": "20", "e": "20"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("all four bbox attrs given: unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	// Any subset less than all four is a static error naming the missing
	// attribute(s) exactly, not just "some error happened".
	subsetCases := []struct {
		attrs        map[string]string
		wantMessages []string
	}{
		{
			map[string]string{"s": "10"},
			[]string{
				`print: attribute "w" must be set together with the other of s/w/n/e.`,
				`print: attribute "n" must be set together with the other of s/w/n/e.`,
				`print: attribute "e" must be set together with the other of s/w/n/e.`,
			},
		},
		{
			map[string]string{"s": "10", "w": "10"},
			[]string{
				`print: attribute "n" must be set together with the other of s/w/n/e.`,
				`print: attribute "e" must be set together with the other of s/w/n/e.`,
			},
		},
		{
			map[string]string{"s": "10", "w": "10", "n": "20"},
			[]string{`print: attribute "e" must be set together with the other of s/w/n/e.`},
		},
	}
	for _, c := range subsetCases {
		gs = newGS()
		New(1, c.attrs, gs)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("partial bbox attrs %v: expected a static error", c.attrs)
		}
		for _, want := range c.wantMessages {
			if !hasError(gs, want) {
				t.Fatalf("partial bbox attrs %v: expected message %q, got %v", c.attrs, want, gs.Errors.StaticErrors())
			}
		}
	}

	// Out-of-range lat/lon is a static error with the exact wording.
	gs = newGS()
	New(1, map[string]string{"s": "100", "w": "10", "n": "20", "e": "20"}, gs)
	if !hasError(gs, `print: attribute "s" must be a number in [-90,90].`) {
		t.Fatalf("out-of-range s: expected exact error wording, got %v", gs.Errors.StaticErrors())
	}

	gs = newGS()
	New(1, map[string]string{"s": "10", "w": "200", "n": "20", "e": "20"}, gs)
	if !hasError(gs, `print: attribute "w" must be a number in [-180,180].`) {
		t.Fatalf("out-of-range w: expected exact error wording, got %v", gs.Errors.StaticErrors())
	}

	// Exact boundary values are accepted, not rejected.
	gs = newGS()
	New(1, map[string]string{"s": "-90", "w": "-180", "n": "90", "e": "180"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("boundary bbox values: unexpected static errors: %v", gs.Errors.StaticErrors())
	}
}

func TestModeCountCountsAcrossCategoriesAndIndices(t *testing.T) {
	from := "_"
	set := datatypes.NewSet()
	set.Nodes[datatypes.Index(1)] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}
	set.Nodes[datatypes.Index(2)] = []datatypes.NodeSkeleton{{ID: 3}}
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10}}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 20}, {ID: 21}}
	set.Areas[datatypes.Index(5)] = []datatypes.Area{{ID: 30}}
	set.Deriveds[datatypes.UnindexedBucket] = []datatypes.Derived{{ID: 40}, {ID: 41}, {ID: 42}}

	gs := newGS()
	s := New(1, map[string]string{"mode": "count", "from": from}, gs).(*Statement)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SwapSet(from, set)
	s.Execute(rman)

	want := Counts{Nodes: 3, Ways: 1, Relations: 2, Areas: 1, Deriveds: 3}
	if s.LastCounts != want {
		t.Fatalf("expected LastCounts %+v, got %+v", want, s.LastCounts)
	}
}

func TestNonCountModesLeaveLastCountsZero(t *testing.T) {
	from := "_"
	set := datatypes.NewSet()
	set.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}, {ID: 2}}

	for _, m := range []string{"ids_only", "skeleton", "body", "tags", "meta"} {
		gs := newGS()
		s := New(1, map[string]string{"mode": m, "from": from}, gs).(*Statement)
		if gs.Errors.HasStaticError() {
			t.Fatalf("mode=%q: unexpected static errors: %v", m, gs.Errors.StaticErrors())
		}
		rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
		rman.SwapSet(from, set)
		s.Execute(rman)

		if s.LastCounts != (Counts{}) {
			t.Fatalf("mode=%q: expected LastCounts to stay zero, got %+v", m, s.LastCounts)
		}
	}
}
