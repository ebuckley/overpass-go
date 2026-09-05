package query

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/around"
	"github.com/ebuckley/overpass-go/statements/bboxquery"
	"github.com/ebuckley/overpass-go/statements/idquery"
	"github.com/ebuckley/overpass-go/statements/polygonquery"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// ---------------------------------------------------------------------
// query: type parsing
// ---------------------------------------------------------------------

func TestTypeParsingBitmasks(t *testing.T) {
	cases := []struct {
		typ  string
		want int
	}{
		{"node", Node},
		{"way", Way},
		{"relation", Relation},
		{"derived", Derived},
		{"nwr", Node | Way | Relation},
		{"nw", Node | Way},
		{"wr", Way | Relation},
		{"nr", Node | Relation},
		{"area", Area | Way | ClosedWay},
	}
	for _, c := range cases {
		gs := newGS()
		s := New(1, map[string]string{"type": c.typ}, gs)
		if gs.Errors.HasStaticError() {
			t.Fatalf("type=%q: unexpected static errors: %v", c.typ, gs.Errors.StaticErrors())
		}
		qs := s.(*Statement)
		if qs.typ != c.want {
			t.Fatalf("type=%q: got bitmask %d, want %d", c.typ, qs.typ, c.want)
		}
	}
}

func TestTypeParsingResultContents(t *testing.T) {
	// One node, one way, one relation, each with no tags.
	seed := func() *store.MemTransaction {
		tx := store.NewMemTransaction()
		tx.PutNode(datatypes.NodeSkeleton{ID: 1})
		tx.PutWay(datatypes.WaySkeleton{ID: 2})
		tx.PutRelation(datatypes.RelationSkeleton{ID: 3})
		return tx
	}

	cases := []struct {
		typ                                string
		wantNodes, wantWays, wantRelations int
	}{
		{"node", 1, 0, 0},
		{"way", 0, 1, 0},
		{"relation", 0, 0, 1},
		{"nwr", 1, 1, 1},
		{"nw", 1, 1, 0},
		{"wr", 0, 1, 1},
		{"nr", 1, 0, 1},
		// derived produces no results yet: no derived producer exists.
		{"derived", 0, 0, 0},
		// area is Area | Way | ClosedWay, and the seeded way 2 has no node
		// references at all, so the closed-way filter drops it. The AREAS half
		// finds nothing here for the reason the package doc gives.
		{"area", 0, 0, 0},
	}
	for _, c := range cases {
		tx := seed()
		gs := newGS()
		s := New(1, map[string]string{"type": c.typ}, gs)
		if gs.Errors.HasStaticError() {
			t.Fatalf("type=%q: unexpected static errors: %v", c.typ, gs.Errors.StaticErrors())
		}
		rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
		s.Execute(rman)
		got := rman.GetSet("_")
		if n := len(got.Nodes[datatypes.UnindexedBucket]); n != c.wantNodes {
			t.Fatalf("type=%q: got %d nodes, want %d", c.typ, n, c.wantNodes)
		}
		if n := len(got.Ways[datatypes.UnindexedBucket]); n != c.wantWays {
			t.Fatalf("type=%q: got %d ways, want %d", c.typ, n, c.wantWays)
		}
		if n := len(got.Relations[datatypes.UnindexedBucket]); n != c.wantRelations {
			t.Fatalf("type=%q: got %d relations, want %d", c.typ, n, c.wantRelations)
		}
	}
}

// TestAreaTypeAnswersWithClosedWays pins query.cc:72-76 and its closed-way
// filter (query.cc:1208-1212): type="area" is Area | Way | ClosedWay, so an
// `area[foo=bar]` query answers with the closed ways that carry the tag and
// leaves the open ones out.
func TestAreaTypeAnswersWithClosedWays(t *testing.T) {
	tx := store.NewMemTransaction()
	tags := map[string]string{"foo": "bar"}
	tx.PutWay(datatypes.WaySkeleton{ID: 601, NodeRefs: []datatypes.ObjectID{1, 2, 3}, Tags: tags})
	tx.PutWay(datatypes.WaySkeleton{ID: 602, NodeRefs: []datatypes.ObjectID{1, 2, 3, 1}, Tags: tags})
	tx.PutWay(datatypes.WaySkeleton{ID: 603, NodeRefs: []datatypes.ObjectID{4, 5, 4}})

	gs := newGS()
	s := New(1, map[string]string{"type": "area"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "foo", "v": "bar"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	ways := rman.GetSet("_").Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 602 {
		t.Fatalf("expected only the closed tagged way 602, got %+v", ways)
	}
}

func TestInvalidOrMissingTypeIsStaticError(t *testing.T) {
	for _, typ := range []string{"", "bogus", "NODE"} {
		gs := newGS()
		New(1, map[string]string{"type": typ}, gs)
		if !gs.Errors.HasStaticError() {
			t.Fatalf("type=%q: expected a static error", typ)
		}
	}
}

// ---------------------------------------------------------------------
// query: into
// ---------------------------------------------------------------------

func TestDefaultIntoIsUnderscore(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	if s.(*Statement).into != "_" {
		t.Fatalf("expected default into to be %q, got %q", "_", s.(*Statement).into)
	}
}

func TestCustomIntoIsRespected(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})

	gs := newGS()
	s := New(1, map[string]string{"type": "node", "into": "foo"}, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)

	if rman.GetSet("_") != nil {
		t.Fatalf("expected nothing published under the default set name")
	}
	got := rman.GetSet("foo")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected 1 node published under \"foo\", got %+v", got)
	}
}

// ---------------------------------------------------------------------
// has-kv: static errors
// ---------------------------------------------------------------------

func TestHasKvStaticErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"missing k and regk": {},
		"both k and regk set": {
			"k": "amenity", "regk": "amen.*",
		},
		// The C++ error text says "regk must be combined with regv", but
		// the actual guard is "you set plain v alongside regk instead of
		// regv" (regk with no v/regv at all is *not* an error — see
		// package doc comment / NewHasKv).
		"regk paired with plain v instead of regv": {
			"regk": "amen.*", "v": "cafe",
		},
		"v and regv both set": {
			"k": "amenity", "v": "cafe", "regv": "caf.*",
		},
		"invalid case value": {
			"k": "amenity", "case": "bogus",
		},
		"invalid modv value": {
			"k": "amenity", "modv": "bogus",
		},
		"modv=not combined with regk": {
			"regk": "amen.*", "regv": "caf.*", "modv": "not",
		},
		"invalid key regex syntax": {
			"regk": "(",
		},
		"invalid value regex syntax": {
			"k": "amenity", "regv": "(",
		},
	}
	for name, attrs := range cases {
		t.Run(name, func(t *testing.T) {
			gs := newGS()
			NewHasKv(1, attrs, gs)
			if !gs.Errors.HasStaticError() {
				t.Fatalf("expected a static error for attrs %v", attrs)
			}
		})
	}
}

func TestHasKvBareRegkWithoutRegvIsNotAnError(t *testing.T) {
	// regk alone (no v, no regv) is a legal combination: "any value" for a
	// key matching the regex.
	gs := newGS()
	NewHasKv(1, map[string]string{"regk": "amen.*"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
}

// ---------------------------------------------------------------------
// has-kv: positive matching
// ---------------------------------------------------------------------

func TestHasKvBareKeyPresence(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"shop": "bakery"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (has amenity key), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestHasKvKeyEqualsValue(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (amenity=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestHasKvValueRegex(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafeteria"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "regv": "^cafe$"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (amenity matches ^cafe$), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestHasKvKeyRegex(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"addr:city": "Berlin"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"addr:street": "Wrong"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"name": "Berlin"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"regk": "^addr:.*", "regv": "^Berlin$"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (addr:city=Berlin matches key/value regex), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestHasKvCaseInsensitiveMatching(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "CAFE"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "regv": "^cafe$", "case": "ignore"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (case-insensitive CAFE match), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

// ---------------------------------------------------------------------
// has-kv: negative matching
// ---------------------------------------------------------------------

func TestHasKvNegatedValue(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe", "modv": "not"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	ids := idSet(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 2 || ids[2] == false || ids[3] == false {
		t.Fatalf("expected nodes 2 and 3 (amenity!=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestHasKvNegatedValueRegex(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafeteria"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4, Tags: map[string]string{}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "regv": "^cafe.*", "modv": "not"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	ids := idSet(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 2 || ids[3] == false || ids[4] == false {
		t.Fatalf("expected nodes 3 and 4 (amenity doesn't match ^cafe.*), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestHasKvNegatedBareKeyMeansKeyAbsent(t *testing.T) {
	// Deliberate deviation from query.cc's quirk (see package doc comment):
	// bare key + modv="not" means "must not have this key at all".
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"shop": "bakery"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "modv": "not"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 2 {
		t.Fatalf("expected only node 2 (no amenity key), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func idSet(nodes []datatypes.NodeSkeleton) map[datatypes.ObjectID]bool {
	m := make(map[datatypes.ObjectID]bool, len(nodes))
	for _, n := range nodes {
		m[n.ID] = true
	}
	return m
}

func TestHasKvFiltersWays(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 1, Tags: map[string]string{"highway": "residential"}})
	tx.PutWay(datatypes.WaySkeleton{ID: 2, Tags: map[string]string{"highway": "primary"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "way"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "highway", "v": "primary"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Ways[datatypes.UnindexedBucket]) != 1 || got.Ways[datatypes.UnindexedBucket][0].ID != 2 {
		t.Fatalf("expected only way 2 (highway=primary), got %+v", got.Ways[datatypes.UnindexedBucket])
	}
}

func TestHasKvFiltersRelations(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutRelation(datatypes.RelationSkeleton{ID: 1, Tags: map[string]string{"type": "multipolygon"}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 2, Tags: map[string]string{"type": "route"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "relation"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "type", "v": "route"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Relations[datatypes.UnindexedBucket]) != 1 || got.Relations[datatypes.UnindexedBucket][0].ID != 2 {
		t.Fatalf("expected only relation 2 (type=route), got %+v", got.Relations[datatypes.UnindexedBucket])
	}
}

// TestMultipleHasKvChildrenOnSameKeyAreANDed pins the deliberate divergence
// from query.cc's key_union quirk (see package doc comment): two has-kv
// clauses on the *same* key are ANDed like any other pair of clauses, not
// OR-merged. A node can satisfy at most one of two contradictory
// equality clauses on the same key, so this also proves the AND (an OR
// implementation would wrongly keep both nodes).
func TestMultipleHasKvChildrenOnSameKeyAreANDed(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "bar"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 0 {
		t.Fatalf("expected no nodes (amenity=cafe AND amenity=bar is unsatisfiable), got %+v",
			got.Nodes[datatypes.UnindexedBucket])
	}
}

// ---------------------------------------------------------------------
// query: AND semantics across multiple has-kv children
// ---------------------------------------------------------------------

func TestMultipleHasKvChildrenAreANDed(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe", "cuisine": "italian"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe", "cuisine": "french"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar", "cuisine": "italian"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	s.AddStatement(NewHasKv(1, map[string]string{"k": "cuisine", "v": "italian"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (both amenity=cafe AND cuisine=italian), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

// ---------------------------------------------------------------------
// query: non-constraint, non-has-kv children are rejected
// ---------------------------------------------------------------------

// fakeLeaf is a minimal statement.Statement whose QueryConstraint is nil (the
// statement.Base default), used to exercise the "cannot appear as
// sub-element" rejection path.
type fakeLeaf struct {
	statement.Base
}

func (f *fakeLeaf) Name() string                   { return "fake-leaf" }
func (f *fakeLeaf) ResultName() string             { return "_" }
func (f *fakeLeaf) Execute(rman *resource.Manager) {}

func TestNonConstraintNonHasKvChildIsStaticError(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)

	f := &fakeLeaf{}
	f.Init(1, gs.Errors, f)
	s.AddStatement(f, "")

	if !gs.Errors.HasStaticError() {
		t.Fatalf("expected a static error when adding a non-constraint child")
	}
	found := false
	for _, msg := range gs.Errors.StaticErrors() {
		if msg == "Element \"fake-leaf\" cannot be subelement of element \"query\"." {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the standard substatement-rejection message, got %v", gs.Errors.StaticErrors())
	}
}

// ---------------------------------------------------------------------
// query: integration with Phase 2 constraints
// ---------------------------------------------------------------------

func TestBboxQueryConstraintANDedWithHasKv(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5, Tags: map[string]string{"amenity": "cafe"}})   // inside bbox, matches tag
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 5, Lon: 5, Tags: map[string]string{"amenity": "bar"}})    // inside bbox, no tag match
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 50, Lon: 50, Tags: map[string]string{"amenity": "cafe"}}) // outside bbox

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	bq := bboxquery.New(1, map[string]string{"s": "0", "n": "10", "w": "0", "e": "10"}, gs)
	s.AddStatement(bq, "")
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (inside bbox AND amenity=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestIDQueryConstraintANDedWithHasKv(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	idq := idquery.New(1, map[string]string{"type": "node", "ref_0": "1", "ref_1": "3"}, gs)
	s.AddStatement(idq, "")
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (id-restricted to {1,3} AND amenity=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestPolygonQueryConstraintANDedWithHasKv(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5, Tags: map[string]string{"amenity": "cafe"}})   // inside polygon, matches
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 5, Lon: 5, Tags: map[string]string{"amenity": "bar"}})    // inside polygon, no match
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 50, Lon: 50, Tags: map[string]string{"amenity": "cafe"}}) // outside polygon

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	pq := polygonquery.New(1, map[string]string{"bounds": "0 0 0 10 10 10 10 0"}, gs)
	s.AddStatement(pq, "")
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (inside polygon AND amenity=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestAroundConstraintANDedWithHasKv(t *testing.T) {
	tx := store.NewMemTransaction()
	// ~111m north of (0,0): within a 1000m radius.
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 0.001, Lon: 0, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 0.001, Lon: 0, Tags: map[string]string{"amenity": "bar"}})
	// ~1111km away: well outside the radius.
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 10, Lon: 0, Tags: map[string]string{"amenity": "cafe"}})

	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	ar := around.New(1, map[string]string{"radius": "1000", "lat": "0", "lon": "0"}, gs)
	s.AddStatement(ar, "")
	s.AddStatement(NewHasKv(1, map[string]string{"k": "amenity", "v": "cafe"}, gs), "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	s.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1 {
		t.Fatalf("expected only node 1 (within radius AND amenity=cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestElementLimitStopsQueryBeforePublishingCompleteResult(t *testing.T) {
	gs := newGS()
	s := New(1, map[string]string{"type": "node"}, gs)
	tx := store.NewMemTransaction()
	for id := datatypes.ObjectID(1); id <= 3; id++ {
		tx.PutNode(datatypes.NodeSkeleton{ID: id})
	}
	rman := resource.NewManager(resource.Limits{ElementLimit: 2}, gs.Errors, tx)

	defer func() {
		if _, ok := recover().(diagnostics.ResourceError); !ok {
			t.Fatal("query did not stop with a resource error")
		}
		if got := rman.GetSet("_"); got != nil {
			t.Fatal("query published a complete result before enforcing maxsize")
		}
	}()
	s.Execute(rman)
}
