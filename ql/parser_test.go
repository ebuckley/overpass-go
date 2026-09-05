// This file's tests live in an external package (ql_test, not ql) because
// they need to import real statements/* packages (statements/idquery,
// statements/item, statements/query, statements/recurse) to exercise
// ParseStatement end-to-end -- statements/idquery itself imports ql (to
// register its criterion maker), so importing it from an *internal* ql test
// file would be an import cycle. See criterion_test.go (package ql) for the
// registry-only unit tests that don't need real statements.
package ql_test

import (
	"slices"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/ql"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"

	_ "github.com/ebuckley/overpass-go/statements/idquery"
	_ "github.com/ebuckley/overpass-go/statements/item"
	_ "github.com/ebuckley/overpass-go/statements/query"
	_ "github.com/ebuckley/overpass-go/statements/recurse"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// parseQL parses src (a single QL statement) through a fresh Lexer/
// GlobalSettings pair and returns the resulting Statement (nil on error)
// together with gs so tests can inspect recorded errors.
func parseQL(src string) (statement.Statement, *statement.GlobalSettings) {
	gs := newGS()
	lex := ql.New(src)
	stmt := ql.ParseStatement(lex, gs)
	return stmt, gs
}

func requireNoStaticErrors(t *testing.T, gs *statement.GlobalSettings) {
	t.Helper()
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
}

func nodeIDs(ns []datatypes.NodeSkeleton) map[datatypes.ObjectID]bool {
	m := make(map[datatypes.ObjectID]bool, len(ns))
	for _, n := range ns {
		m[n.ID] = true
	}
	return m
}

// --- bracket filters ----------------------------------------------------

func TestBareBracketFilteredQuery(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`node[amenity=cafe];`)
	requireNoStaticErrors(t, gs)
	if stmt == nil {
		t.Fatalf("expected a parsed statement")
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestMultipleBracketFiltersAreANDed(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe", "name": "Foo"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe", "name": "Bar"}})

	stmt, gs := parseQL(`node[amenity=cafe][name=Foo];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (both filters match), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestBangKeyShortcutMeansKeyAbsent(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": "Foo"}})

	stmt, gs := parseQL(`node[!amenity];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2 (no amenity tag), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestRegexValueFilterStraightAndNegated(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "Foobar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": "Baz"}})

	stmt, gs := parseQL(`node[name~"^Foo"];`)
	requireNoStaticErrors(t, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 to match the regex, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}

	stmt2, gs2 := parseQL(`node[name!~"^Foo"];`)
	requireNoStaticErrors(t, gs2)
	rman2 := resource.NewManager(resource.Limits{}, gs2.Errors, tx)
	stmt2.Execute(rman2)
	got2 := rman2.GetSet("_")
	ids2 := nodeIDs(got2.Nodes[datatypes.UnindexedBucket])
	if len(ids2) != 1 || !ids2[2] {
		t.Fatalf("expected only node 2 to match the negated regex, got %+v", got2.Nodes[datatypes.UnindexedBucket])
	}
}

func TestRegexValueFilterCaseInsensitive(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "FOOBAR"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": "Baz"}})

	stmt, gs := parseQL(`node[name~"^foo",i];`)
	requireNoStaticErrors(t, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 to match case-insensitively, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestKeyRegexValueRegexForm(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"shop": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`node[~"^amen"~"cafe"];`)
	requireNoStaticErrors(t, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (key matches ^amen, value matches cafe), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestEmptyValueDropsTheClauseAndYieldsEmptyQueryError(t *testing.T) {
	_, gs := parseQL(`node[amenity=];`)
	requireStaticError(t, gs, "An empty query is not allowed")
}

// --- item references -----------------------------------------------------

func TestBareItemReference(t *testing.T) {
	stmt, gs := parseQL(`.foo;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "item" {
		t.Fatalf("expected a bare item statement, got %v", stmt)
	}

	tx := store.NewMemTransaction()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	src := datatypes.NewSet()
	src.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 5}}
	rman.SwapSet("foo", src)

	stmt.Execute(rman)
	got := rman.GetSet("_")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 5 {
		t.Fatalf("expected node 5 copied from foo into _, got %+v", got)
	}
}

// TestTypeDotFromWordOrderWithBracketFilter pins that "type.from[...]"
// applies both restrictions: the .foo item substatement (which, as the only
// data-delivering constraint, supplies the candidate elements) and the tag
// filter on top of it. Node 2 is in the DB and matches the tag filter but
// isn't in .foo; node 3 is in .foo but doesn't match the tag filter.
//
// The .foo fixture carries full tags because that's what every set in this
// rewrite holds -- unlike the C++, where a Set stores tagless skeletons and
// query re-reads tags from the DB (Tag_Store) at filter time, here tags live
// in the skeleton and travel with it (see statements/item's constraint doc
// comment for the divergence this implies for a hand-built or stale set).
func TestTypeDotFromWordOrderWithBracketFilter(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`node.foo[amenity=cafe];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	restrict := datatypes.NewSet()
	restrict.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{
		{ID: 1, Tags: map[string]string{"amenity": "cafe"}},
		{ID: 3, Tags: map[string]string{"amenity": "bar"}},
	}
	rman.SwapSet("foo", restrict)

	stmt.Execute(rman)
	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (restricted by .foo AND tag filter), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

// --- ->.into naming --------------------------------------------------------

func TestIntoNaming(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})

	stmt, gs := parseQL(`node[amenity=cafe]->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)

	got := rman.GetSet("result")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the result published under \"result\", got %+v", got)
	}
	if def := rman.GetSet("_"); def != nil && len(def.Nodes[datatypes.UnindexedBucket]) != 0 {
		t.Fatalf("expected nothing published under the default \"_\", got %+v", def)
	}
}

// --- id criterion ---------------------------------------------------------

func TestBareIDCriterionStandalone(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1234567})
	tx.PutNode(datatypes.NodeSkeleton{ID: 42})

	stmt, gs := parseQL(`node(1234567);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "id-query" {
		t.Fatalf("expected id-query to be used standalone for type=node, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 1234567 {
		t.Fatalf("expected only node 1234567, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

func TestIDPrefixedCriterionList(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3})
	tx.PutNode(datatypes.NodeSkeleton{ID: 4})

	stmt, gs := parseQL(`node(id:1,2,3);`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	if len(ids) != 3 || !ids[1] || !ids[2] || !ids[3] {
		t.Fatalf("expected nodes 1,2,3, got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

// The numeric-override rule's other half -- a bare comma-rooted number list
// resolving to "bbox" rather than "id" -- is pinned in criterion_makers_test.go
// (TestBboxCriterionFromBareNumberList), which can assert on the resulting
// bbox-query directly now that bbox-query registers a criterion maker.

// --- recurse operators ------------------------------------------------

func TestBareRecurseOperators(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutRelation(datatypes.RelationSkeleton{ID: 1, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 10},
	}})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{100}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})

	for _, op := range []string{"<", "<<", ">", ">>"} {
		stmt, gs := parseQL(`.rel` + op + `;`)
		requireNoStaticErrors(t, gs)
		if stmt == nil || stmt.Name() != "recurse" {
			t.Fatalf("op %q: expected a recurse statement, got %v", op, stmt)
		}
	}

	// ">" (down): from a relation, collect its member way (and, per
	// recurse's own semantics, that way's nodes too).
	stmt, gs := parseQL(`.rel>;`)
	requireNoStaticErrors(t, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	rels := datatypes.NewSet()
	rels.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{{ID: 1, Members: []datatypes.RelationMember{{Type: "way", Ref: 10}}}}
	rman.SwapSet("rel", rels)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Ways[datatypes.UnindexedBucket]) != 1 || got.Ways[datatypes.UnindexedBucket][0].ID != 10 {
		t.Fatalf("expected way 10 collected via down-recurse, got %+v", got.Ways[datatypes.UnindexedBucket])
	}
}

func TestRecurseOperatorWithInto(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{100}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})

	stmt, gs := parseQL(`.w>->.result;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	ways := datatypes.NewSet()
	ways.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10, NodeRefs: []datatypes.ObjectID{100}}}
	rman.SwapSet("w", ways)

	stmt.Execute(rman)
	got := rman.GetSet("result")
	if got == nil || len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 100 {
		t.Fatalf("expected node 100 published under \"result\", got %+v", got)
	}
}

// --- empty query error ------------------------------------------------

func TestEmptyQueryIsStaticError(t *testing.T) {
	_, gs := parseQL(`node;`)
	requireStaticError(t, gs, "An empty query is not allowed")
}

// --- shape-branch coverage ----------------------------------------------

// TestSingleCriterionStandaloneVsWrapped covers branch 4: id-query's
// CanStandalone is true for type=node (used directly as the top-level
// statement) and false for type=nwr (wrapped inside a `query`).
func TestSingleCriterionStandaloneVsWrapped(t *testing.T) {
	stmtNode, gs := parseQL(`node(42);`)
	requireNoStaticErrors(t, gs)
	if stmtNode == nil || stmtNode.Name() != "id-query" {
		t.Fatalf("expected id-query used standalone for type=node, got %v", stmtNode)
	}

	stmtNwr, gs2 := parseQL(`nwr(42);`)
	if stmtNwr == nil || stmtNwr.Name() != "query" {
		t.Fatalf("expected id-query wrapped in a query statement for type=nwr, got %v (errors: %v)",
			stmtNwr, gs2.Errors.StaticErrors())
	}
}

// TestGeneralCaseCombinesTagFilterAndCriterion covers branch 5: a bracket
// filter together with a "(...)" criterion clause both present forces the
// general wrapped-substatements case (subtrees non-empty rules out branch
// 3's single-clause collapse).
func TestGeneralCaseCombinesTagFilterAndCriterion(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`node[amenity=cafe](id:1,2,3);`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected a wrapping query statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	ids := nodeIDs(got.Nodes[datatypes.UnindexedBucket])
	// Nodes 1 and 2 satisfy both the tag filter (amenity=cafe) and the id
	// restriction (1,2,3); node 3 is in the id list but tagged amenity=bar.
	if len(ids) != 2 || !ids[1] || !ids[2] {
		t.Fatalf("expected nodes 1 and 2 (tag AND id match), got %+v", got.Nodes[datatypes.UnindexedBucket])
	}
}

// --- remaining grammar shapes -------------------------------------------

// TestTypeDotFromWithNoFilters covers the empty-clause branch's third case:
// a type keyword plus a from set and nothing else wraps an item statement in
// a query (rather than collapsing to a bare item, which is what the same
// shape without a type does -- see TestBareItemReference).
func TestTypeDotFromWithNoFilters(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})

	stmt, gs := parseQL(`node.foo;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "query" {
		t.Fatalf("expected a query wrapping an item, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	restrict := datatypes.NewSet()
	restrict.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 1}}
	rman.SwapSet("foo", restrict)

	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (the contents of .foo), got %+v", ids)
	}
}

// TestTrailingItemClause covers parseQuery's own "." branch (probe_from) --
// distinct from ParseStatement's two leading .from checks: an item reference
// written *after* a bracket filter is collected as an ordinary clause.
func TestTrailingItemClause(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "cafe"}})

	stmt, gs := parseQL(`node[amenity=cafe].foo;`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	restrict := datatypes.NewSet()
	restrict.Nodes[datatypes.UnindexedBucket] = []datatypes.NodeSkeleton{{ID: 2, Tags: map[string]string{"amenity": "cafe"}}}
	rman.SwapSet("foo", restrict)

	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2 (in .foo and tagged cafe), got %+v", ids)
	}
}

func TestBareKeyPresenceFilter(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": "Foo"}})

	stmt, gs := parseQL(`node[amenity];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (has an amenity tag), got %+v", ids)
	}
}

func TestNegatedEqualityFilter(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"amenity": "bar"}})

	stmt, gs := parseQL(`node[amenity!=cafe];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[2] {
		t.Fatalf("expected only node 2 (amenity != cafe), got %+v", ids)
	}
}

// TestQuotedValueEscapesAreDecoded pins readTextToken/decodeQuoted: \t and \n
// become their control characters and any other backslash escape (here \")
// stands for the character itself.
func TestQuotedValueEscapesAreDecoded(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"name": "Foo\tBar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"name": `Say "hi"`}})

	stmt, gs := parseQL(`node[name="Foo\tBar"];`)
	requireNoStaticErrors(t, gs)
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1 (tab escape decoded), got %+v", ids)
	}

	stmt2, gs2 := parseQL(`node[name="Say \"hi\""];`)
	requireNoStaticErrors(t, gs2)
	rman2 := resource.NewManager(resource.Limits{}, gs2.Errors, tx)
	stmt2.Execute(rman2)
	ids2 := nodeIDs(rman2.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids2) != 1 || !ids2[2] {
		t.Fatalf("expected only node 2 (escaped quotes taken literally), got %+v", ids2)
	}
}

// --- static errors --------------------------------------------------------

// requireStaticError asserts want appears verbatim among gs's static errors,
// pinning the exact C++ message text (spec §3.3 item 2).
func requireStaticError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	if !slices.Contains(gs.Errors.StaticErrors(), want) {
		t.Fatalf("expected %q among static errors, got %v", want, gs.Errors.StaticErrors())
	}
}

func requireParseError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	if !slices.Contains(gs.Errors.ParseErrors(), want) {
		t.Fatalf("expected %q among parse errors, got %v", want, gs.Errors.ParseErrors())
	}
}

func TestUnknownTypeKeyword(t *testing.T) {
	_, gs := parseQL(`bogus[amenity=cafe];`)
	requireStaticError(t, gs, `Unknown type "bogus"`)
}

func TestRelIsAnAliasForRelation(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutRelation(datatypes.RelationSkeleton{ID: 1, Tags: map[string]string{"type": "route"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"type": "route"}})

	stmt, gs := parseQL(`rel[type=route];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Relations[datatypes.UnindexedBucket]) != 1 {
		t.Fatalf("expected the relation matched, got %+v", got.Relations)
	}
	if len(got.Nodes[datatypes.UnindexedBucket]) != 0 {
		t.Fatalf("expected \"rel\" to mean relations only, got nodes %+v", got.Nodes)
	}
}

// TestKeyRegexWithNonRegexValueIsStaticError pins both spots parse_query
// rejects a key regex not paired with a value regex ("[~kre]" and "[~kre=v]").
func TestKeyRegexWithNonRegexValueIsStaticError(t *testing.T) {
	want := "A regular expression for a key can only be combined with a regular expression as value criterion"

	_, gs := parseQL(`node[~"^amen"];`)
	requireStaticError(t, gs, want)

	_, gs2 := parseQL(`node[~"^amen"=cafe];`)
	requireStaticError(t, gs2, want)
}

func TestMissingKeyIsStaticError(t *testing.T) {
	_, gs := parseQL(`node[=cafe];`)
	requireStaticError(t, gs, "Key expected - '=' found.")
}

// TestUnclosedBracketRecovers covers expectAfter's recovery path: the
// mismatched token is reported, then tokens are skipped until the expected
// one turns up.
func TestUnclosedBracketRecovers(t *testing.T) {
	_, gs := parseQL(`node[amenity=cafe;`)
	requireParseError(t, gs, "']' expected - ';' found.")
}

// TestExpectAfterHittingEndOfInput covers expectAfter's two exhausted-input
// paths: nothing left at all, and nothing matching left after recovery began.
func TestExpectAfterHittingEndOfInput(t *testing.T) {
	_, gs := parseQL(`node[amenity=cafe]`)
	requireParseError(t, gs, "';' expected - '' found.")

	_, gs2 := parseQL(`node[amenity=cafe`)
	requireParseError(t, gs2, "']' expected - '' found.")
}

func TestIntoWithoutASetNameIsStaticError(t *testing.T) {
	_, gs := parseQL(`node[amenity=cafe]->.`)
	requireStaticError(t, gs, "Variable expected - '' found.")
}

func TestEmptyInputYieldsNoStatement(t *testing.T) {
	stmt, gs := parseQL(``)
	if stmt != nil {
		t.Fatalf("expected nil for exhausted input, got %v", stmt)
	}
	requireNoStaticErrors(t, gs)
}

// TestEmptyCriterionClauseIsStaticError covers parseQuery's "(" branch when
// input ends immediately after the opening parenthesis.
func TestEmptyCriterionClauseIsStaticError(t *testing.T) {
	_, gs := parseQL(`node(`)
	requireStaticError(t, gs, "':' or '.' expected.")
}

// TestRecurseOperatorWithoutFromDefaultsToUnderscore covers parseFullRecurse's
// empty-from path (the "_" default), the shape ">;" takes in a real query.
func TestRecurseOperatorWithoutFromDefaultsToUnderscore(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{100}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 100})

	stmt, gs := parseQL(`>;`)
	requireNoStaticErrors(t, gs)
	if stmt == nil || stmt.Name() != "recurse" {
		t.Fatalf("expected a recurse statement, got %v", stmt)
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	ways := datatypes.NewSet()
	ways.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{{ID: 10, NodeRefs: []datatypes.ObjectID{100}}}
	rman.SwapSet("_", ways)

	stmt.Execute(rman)
	got := rman.GetSet("_")
	if len(got.Nodes[datatypes.UnindexedBucket]) != 1 || got.Nodes[datatypes.UnindexedBucket][0].ID != 100 {
		t.Fatalf("expected node 100 recursed out of the default set, got %+v", got.Nodes)
	}
}

// TestUnquotedNumericValues covers readTextToken's two bare-token branches
// that aren't identifier-leading: a digit-leading token and a negative number
// (which the lexer hands over as a single "-5" token).
func TestUnquotedNumericValues(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Tags: map[string]string{"lanes": "2", "ele": "-5"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Tags: map[string]string{"lanes": "3", "ele": "7"}})

	stmt, gs := parseQL(`node[lanes=2][ele=-5];`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	stmt.Execute(rman)
	ids := nodeIDs(rman.GetSet("_").Nodes[datatypes.UnindexedBucket])
	if len(ids) != 1 || !ids[1] {
		t.Fatalf("expected only node 1, got %+v", ids)
	}
}

func TestValueAtEndOfInputIsStaticError(t *testing.T) {
	_, gs := parseQL(`node[name=`)
	requireStaticError(t, gs, "Value expected - '' found.")
}
