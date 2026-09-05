package ql

import (
	"testing"

	"github.com/ebuckley/overpass-go/diagnostics"
)

// parseTree runs NewTree over src through a fresh Lexer/ErrorOutput pair,
// returning both so tests can inspect the resulting shape and any recorded
// errors. lex is also returned so tests on the parenthesisExpected early
// return can confirm the unmatched closer was left unconsumed.
func parseTree(src string, parenthesisExpected bool) (*Tree, *diagnostics.ErrorOutput, *Lexer) {
	lex := New(src)
	errs := diagnostics.NewErrorOutput()
	tree := NewTree(lex, errs, parenthesisExpected)
	return tree, errs, lex
}

func tok(p NodePtr) string { return p.Get().Token }

func requireNoErrors(t *testing.T, errs *diagnostics.ErrorOutput) {
	t.Helper()
	if errs.HasStaticError() {
		t.Fatalf("unexpected static error(s): %v", errs.StaticErrors())
	}
}

// --- Tree-shape tests -------------------------------------------------

func TestColonShape(t *testing.T) {
	// "around:100" -> a ":" node with Lhs "around", Rhs "100".
	tree, errs, _ := parseTree("around:100", false)
	requireNoErrors(t, errs)

	root := tree.Root().Rhs()
	if tok(root) != ":" {
		t.Fatalf("root token = %q, want %q", tok(root), ":")
	}
	if tok(root.Lhs()) != "around" {
		t.Fatalf("root.Lhs = %q, want %q", tok(root.Lhs()), "around")
	}
	if tok(root.Rhs()) != "100" {
		t.Fatalf("root.Rhs = %q, want %q", tok(root.Rhs()), "100")
	}
}

func TestCommaChainShape(t *testing.T) {
	// "id:1,2,3" -> a left-associative "," chain with the ":" node buried
	// at the bottom-left: (( id:1 , 2 ) , 3 ).
	tree, errs, _ := parseTree("id:1,2,3", false)
	requireNoErrors(t, errs)

	outer := tree.Root().Rhs()
	if tok(outer) != "," {
		t.Fatalf("outer token = %q, want %q", tok(outer), ",")
	}
	if tok(outer.Rhs()) != "3" {
		t.Fatalf("outer.Rhs = %q, want %q", tok(outer.Rhs()), "3")
	}

	inner := outer.Lhs()
	if tok(inner) != "," {
		t.Fatalf("inner token = %q, want %q", tok(inner), ",")
	}
	if tok(inner.Rhs()) != "2" {
		t.Fatalf("inner.Rhs = %q, want %q", tok(inner.Rhs()), "2")
	}

	colon := inner.Lhs()
	if tok(colon) != ":" {
		t.Fatalf("colon token = %q, want %q", tok(colon), ":")
	}
	if tok(colon.Lhs()) != "id" {
		t.Fatalf("colon.Lhs = %q, want %q", tok(colon.Lhs()), "id")
	}
	if tok(colon.Rhs()) != "1" {
		t.Fatalf("colon.Rhs = %q, want %q", tok(colon.Rhs()), "1")
	}
}

func TestNestedBracketsFunctionCallShape(t *testing.T) {
	// "foo(bar(1,2),3)" -> outer "(" node: Lhs "foo" (function name),
	// Rhs a "," chain whose first argument is the inner "(" node
	// representing "bar(1,2)" and second argument "3".
	tree, errs, _ := parseTree("foo(bar(1,2),3)", false)
	requireNoErrors(t, errs)

	outer := tree.Root().Rhs()
	if tok(outer) != "(" {
		t.Fatalf("outer token = %q, want %q", tok(outer), "(")
	}
	if tok(outer.Lhs()) != "foo" {
		t.Fatalf("outer.Lhs = %q, want %q", tok(outer.Lhs()), "foo")
	}

	if name := outer.FunctionName(); name == nil || *name != "foo" {
		t.Fatalf("outer.FunctionName() = %v, want \"foo\"", name)
	}
	if !outer.AssertIsFunction(errs) {
		t.Fatalf("outer.AssertIsFunction() = false, want true")
	}
	requireNoErrors(t, errs)
	if !outer.AssertHasInputSet(errs, false) {
		t.Fatalf("outer.AssertHasInputSet(false) = false, want true")
	}
	if !outer.AssertHasArguments(errs, true) {
		t.Fatalf("outer.AssertHasArguments(true) = false, want true")
	}

	args := outer.Rhs()
	if tok(args) != "," {
		t.Fatalf("args token = %q, want %q", tok(args), ",")
	}
	if tok(args.Rhs()) != "3" {
		t.Fatalf("args.Rhs = %q, want %q", tok(args.Rhs()), "3")
	}

	inner := args.Lhs()
	if tok(inner) != "(" {
		t.Fatalf("inner token = %q, want %q", tok(inner), "(")
	}
	if name := inner.FunctionName(); name == nil || *name != "bar" {
		t.Fatalf("inner.FunctionName() = %v, want \"bar\"", name)
	}
	innerArgs := inner.Rhs()
	if tok(innerArgs) != "," {
		t.Fatalf("innerArgs token = %q, want %q", tok(innerArgs), ",")
	}
	if tok(innerArgs.Lhs()) != "1" || tok(innerArgs.Rhs()) != "2" {
		t.Fatalf("innerArgs children = %q, %q, want 1, 2", tok(innerArgs.Lhs()), tok(innerArgs.Rhs()))
	}
}

func TestInputDotFunctionShape(t *testing.T) {
	// "x.count(nodes)" -> a "." node: Lhs "x" (input set), Rhs a "("
	// node whose Lhs is "count" (function name) and whose Rhs is
	// "nodes" (the sole argument).
	tree, errs, _ := parseTree("x.count(nodes)", false)
	requireNoErrors(t, errs)

	root := tree.Root().Rhs()
	if tok(root) != "." {
		t.Fatalf("root token = %q, want %q", tok(root), ".")
	}
	if !root.AssertIsFunction(errs) {
		t.Fatalf("AssertIsFunction() = false, want true; errors: %v", errs.StaticErrors())
	}
	if name := root.FunctionName(); name == nil || *name != "count" {
		t.Fatalf("FunctionName() = %v, want \"count\"", name)
	}
	if !root.AssertHasInputSet(errs, true) {
		t.Fatalf("AssertHasInputSet(true) = false, want true")
	}
	if !root.AssertHasArguments(errs, true) {
		t.Fatalf("AssertHasArguments(true) = false, want true")
	}
	requireNoErrors(t, errs)
}

func TestSplitLeadingMinusMatchesSpacedForm(t *testing.T) {
	// "3-5" folds "-5" into one lexer token; NewTree must split it back
	// into a binary "-" with children "3"/"5", producing the exact same
	// shape as the spaced form "3 - 5".
	joined, errs1, _ := parseTree("3-5", false)
	requireNoErrors(t, errs1)
	spaced, errs2, _ := parseTree("3 - 5", false)
	requireNoErrors(t, errs2)

	for name, tree := range map[string]*Tree{"3-5": joined, "3 - 5": spaced} {
		root := tree.Root().Rhs()
		if tok(root) != "-" {
			t.Fatalf("%s: root token = %q, want %q", name, tok(root), "-")
		}
		if tok(root.Lhs()) != "3" {
			t.Fatalf("%s: root.Lhs = %q, want %q", name, tok(root.Lhs()), "3")
		}
		if tok(root.Rhs()) != "5" {
			t.Fatalf("%s: root.Rhs = %q, want %q", name, tok(root.Rhs()), "5")
		}
	}

	// Structural identity beyond just token text: same Node shape
	// (ignoring Line/Col, which legitimately differ between the two
	// source strings).
	same := func(a, b NodePtr) bool {
		na, nb := a.Get(), b.Get()
		if na.Token != nb.Token {
			return false
		}
		if (na.Lhs == 0) != (nb.Lhs == 0) || (na.Rhs == 0) != (nb.Rhs == 0) {
			return false
		}
		return true
	}
	jr, sr := joined.Root().Rhs(), spaced.Root().Rhs()
	if !same(jr, sr) || !same(jr.Lhs(), sr.Lhs()) || !same(jr.Rhs(), sr.Rhs()) {
		t.Fatalf("joined and spaced trees have different shapes")
	}
}

func TestUnmatchedBracketTypeQuirk(t *testing.T) {
	// "(a]" -- the "]" closes the "(" despite the type mismatch, with no
	// error, matching the C++'s lack of bracket-type-matching validation.
	tree, errs, _ := parseTree("(a]", false)
	requireNoErrors(t, errs)

	root := tree.Root().Rhs()
	if tok(root) != "(" {
		t.Fatalf("root token = %q, want %q", tok(root), "(")
	}
	if tok(root.Rhs()) != "a" {
		t.Fatalf("root.Rhs = %q, want %q", tok(root.Rhs()), "a")
	}
}

func TestParenthesisExpectedEarlyReturn(t *testing.T) {
	// With parenthesisExpected=true, an unconsumed unmatched ")" stops
	// parsing cleanly (no error, token left unconsumed for the caller).
	tree, errs, lex := parseTree("a)", true)
	requireNoErrors(t, errs)

	root := tree.Root().Rhs()
	if tok(root) != "a" {
		t.Fatalf("root token = %q, want %q", tok(root), "a")
	}
	tk, ok := lex.Peek()
	if !ok || tk.Text != ")" {
		t.Fatalf("expected unconsumed \")\" left on the lexer, got %q, ok=%v", tk.Text, ok)
	}
}

func TestUnmatchedClosingBracketWithoutParenthesisExpected(t *testing.T) {
	// The same input, but with parenthesisExpected=false, must record
	// "Unmatched )" and consume the token.
	tree, errs, lex := parseTree("a)", false)
	if !errs.HasStaticError() {
		t.Fatalf("expected a static error")
	}
	want := "Unmatched )"
	got := errs.StaticErrors()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
	root := tree.Root().Rhs()
	if tok(root) != "a" {
		t.Fatalf("root token = %q, want %q", tok(root), "a")
	}
	if lex.Good() {
		t.Fatalf("expected lexer exhausted (\")\" consumed)")
	}
}

func TestLeftBracketNotClosed(t *testing.T) {
	tree, errs, _ := parseTree("(a", false)
	want := "Left ( not closed."
	got := errs.StaticErrors()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
	root := tree.Root().Rhs()
	if tok(root) != "(" {
		t.Fatalf("root token = %q, want %q", tok(root), "(")
	}
}

func TestOperatorExpectedError(t *testing.T) {
	// Two adjacent operands with no operator between them.
	_, errs, _ := parseTree("a b", false)
	want := `Operator expected, but "b"found.`
	got := errs.StaticErrors()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestParenthesisExpectedStillErrorsOnTrulyUnmatchedType(t *testing.T) {
	// Sanity check that "(a" (unclosed opener) with parenthesisExpected
	// true still goes through the normal unclosed-bracket-at-EOF path,
	// not the unmatched-closer early return (there's no closer at all
	// here).
	_, errs, _ := parseTree("(a", true)
	want := "Left ( not closed."
	got := errs.StaticErrors()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

// --- Splice-copy constructor tests -------------------------------------

func TestNewSplicedTreeExcludesInteriorNode(t *testing.T) {
	// "a,b,c" -> outer "," (Lhs = inner ",", Rhs = "c"),
	//            inner "," (Lhs = "a", Rhs = "b").
	// Excluding the inner "," promotes its Rhs ("b") into its place and
	// drops its Lhs ("a") entirely, yielding "b,c".
	tree, errs, _ := parseTree("a,b,c", false)
	requireNoErrors(t, errs)

	outer := tree.Root().Rhs()
	inner := outer.Lhs()
	if tok(outer) != "," || tok(inner) != "," {
		t.Fatalf("unexpected shape: outer=%q inner=%q", tok(outer), tok(inner))
	}
	if tok(inner.Lhs()) != "a" || tok(inner.Rhs()) != "b" {
		t.Fatalf("unexpected inner children: lhs=%q rhs=%q", tok(inner.Lhs()), tok(inner.Rhs()))
	}

	spliced := NewSplicedTree(outer, inner)
	splicedRoot := spliced.Root().Rhs()
	if tok(splicedRoot) != "," {
		t.Fatalf("spliced root token = %q, want %q", tok(splicedRoot), ",")
	}
	if tok(splicedRoot.Lhs()) != "b" {
		t.Fatalf("spliced root.Lhs = %q, want %q (promoted from excluded node's Rhs)", tok(splicedRoot.Lhs()), "b")
	}
	if tok(splicedRoot.Rhs()) != "c" {
		t.Fatalf("spliced root.Rhs = %q, want %q", tok(splicedRoot.Rhs()), "c")
	}
	// The excluded node's own Lhs ("a") must not appear anywhere in the
	// spliced tree.
	for _, n := range spliced.Nodes {
		if n.Token == "a" {
			t.Fatalf("excluded node's Lhs (\"a\") leaked into spliced tree: %+v", spliced.Nodes)
		}
	}
}

func TestNewSplicedTreeExcludeWithNoRhsYieldsEmptySubtree(t *testing.T) {
	// Excluding a leaf node (no Rhs) promotes nothing.
	tree, errs, _ := parseTree("a,b", false)
	requireNoErrors(t, errs)

	root := tree.Root().Rhs() // "," node, Lhs "a", Rhs "b"
	leafA := root.Lhs()
	if tok(leafA) != "a" {
		t.Fatalf("leafA token = %q, want %q", tok(leafA), "a")
	}

	spliced := NewSplicedTree(root, leafA)
	splicedRoot := spliced.Root().Rhs()
	if tok(splicedRoot) != "," {
		t.Fatalf("spliced root token = %q, want %q", tok(splicedRoot), ",")
	}
	if splicedRoot.Get().Lhs != 0 {
		t.Fatalf("spliced root.Lhs should be 0 (excluded leaf had no Rhs to promote), got %d", splicedRoot.Get().Lhs)
	}
	if tok(splicedRoot.Rhs()) != "b" {
		t.Fatalf("spliced root.Rhs = %q, want %q", tok(splicedRoot.Rhs()), "b")
	}
}

// TestNewSplicedTreeExcludeNotPresentYieldsFaithfulCopy covers a splice-copy
// scenario independent review flagged as untested (no bug found, but no
// dedicated coverage either): if `exclude` never actually occurs in
// `root`'s subtree, addTreeNode's `root == exclude` branch is never taken
// during the recursion, so the result should be a structurally faithful
// full copy of root, not a modified one.
func TestNewSplicedTreeExcludeNotPresentYieldsFaithfulCopy(t *testing.T) {
	tree, errs, _ := parseTree("a,b,c", false)
	requireNoErrors(t, errs)

	root := tree.Root().Rhs() // outer "," (Lhs = inner "," (a,b), Rhs = "c")

	// Build an `exclude` pointer from a *different* tree entirely, so it
	// can never compare equal to any node reached while copying `root`.
	otherTree, otherErrs, _ := parseTree("x", false)
	requireNoErrors(t, otherErrs)
	unrelatedExclude := otherTree.Root().Rhs()

	spliced := NewSplicedTree(root, unrelatedExclude)
	splicedRoot := spliced.Root().Rhs()

	if tok(splicedRoot) != "," {
		t.Fatalf("spliced root token = %q, want %q", tok(splicedRoot), ",")
	}
	if tok(splicedRoot.Rhs()) != "c" {
		t.Fatalf("spliced root.Rhs = %q, want %q", tok(splicedRoot.Rhs()), "c")
	}
	inner := splicedRoot.Lhs()
	if tok(inner) != "," {
		t.Fatalf("spliced root.Lhs token = %q, want %q (faithful copy of inner \",\")", tok(inner), ",")
	}
	if tok(inner.Lhs()) != "a" || tok(inner.Rhs()) != "b" {
		t.Fatalf("faithful copy of inner node children = (%q, %q), want (\"a\", \"b\")", tok(inner.Lhs()), tok(inner.Rhs()))
	}
}

// --- Accessor method tests on hand-built trees --------------------------

// leaf returns a childless Node for hand-built trees below.
func leaf(token string) Node { return Node{Token: token} }

func TestFunctionNameBareParen(t *testing.T) {
	tr := &Tree{Nodes: []Node{
		{},                   // 0: sentinel
		{Token: "(", Lhs: 2}, // 1
		leaf("foo"),          // 2
	}}
	p := NewNodePtr(tr, 1)
	name := p.FunctionName()
	if name == nil || *name != "foo" {
		t.Fatalf("FunctionName() = %v, want \"foo\"", name)
	}
}

func TestFunctionNameInvalidPointer(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}}}
	p := NewNodePtr(tr, 99)
	if name := p.FunctionName(); name != nil {
		t.Fatalf("FunctionName() = %v, want nil for invalid pointer", *name)
	}
}

func TestAssertIsFunctionBareParenSuccess(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "(", Lhs: 2}, leaf("foo")}}
	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected success, errors: %v", errs.StaticErrors())
	}
	requireNoErrors(t, errs)
}

func TestAssertIsFunctionBareParenNoName(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "("}}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := "Function expected, but no function name found"
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionBareParenCompoundName(t *testing.T) {
	// Lhs ("foo") itself has a child -- a compound expression, not a
	// bare identifier.
	tr := &Tree{Nodes: []Node{
		{},
		{Token: "(", Lhs: 2},
		{Token: "foo", Lhs: 3},
		leaf("bar"),
	}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := "Function name expected, compound expression found"
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionDotShapeSuccess(t *testing.T) {
	tr := &Tree{Nodes: []Node{
		{},
		{Token: ".", Rhs: 2},
		{Token: "(", Lhs: 3},
		leaf("count"),
	}}
	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected success, errors: %v", errs.StaticErrors())
	}
	requireNoErrors(t, errs)
}

func TestAssertIsFunctionDotVoidRhs(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "."}}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := `Function expected, but token right of "." is void`
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionDotRhsNotParen(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: ".", Rhs: 2}, leaf("bar")}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := `Function left parenthesis expected, but "bar" found.`
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionDotParenNoName(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: ".", Rhs: 2}, {Token: "("}}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := "Function expected, but no function name found"
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionDotParenCompoundName(t *testing.T) {
	tr := &Tree{Nodes: []Node{
		{},
		{Token: ".", Rhs: 2},
		{Token: "(", Lhs: 3},
		{Token: "count", Rhs: 4},
		leaf("x"),
	}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := "Function name expected, compound expression found"
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionNeitherParenNorDot(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, leaf("foo")}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := `Function expected, but "foo" found.`
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertIsFunctionInvalidPointer(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 99).AssertIsFunction(errs) {
		t.Fatalf("expected failure")
	}
	want := "Function expected, but void token found."
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasInputSetBareParen(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "("}}}

	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(tr, 1).AssertHasInputSet(errs, false) {
		t.Fatalf("expected true for expected=false")
	}
	requireNoErrors(t, errs)

	errs2 := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasInputSet(errs2, true) {
		t.Fatalf("expected false for expected=true")
	}
	want := "Input set expected, but only function name found"
	if got := errs2.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasInputSetDotVoidLhs(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "."}}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasInputSet(errs, true) {
		t.Fatalf("expected failure")
	}
	want := `Input set expected, but token left of "." is void`
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasInputSetDotSimpleLhsExpected(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: ".", Lhs: 2}, leaf("x")}}
	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(tr, 1).AssertHasInputSet(errs, true) {
		t.Fatalf("expected success, errors: %v", errs.StaticErrors())
	}
	requireNoErrors(t, errs)
}

func TestAssertHasInputSetDotCompoundLhsExpected(t *testing.T) {
	tr := &Tree{Nodes: []Node{
		{},
		{Token: ".", Lhs: 2},
		{Token: "x", Lhs: 3},
		leaf("y"),
	}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasInputSet(errs, true) {
		t.Fatalf("expected failure")
	}
	want := "Input set expected, compound expression found"
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasInputSetDotNotExpectedWithFunctionName(t *testing.T) {
	// "." node shaped as a real x.count() function so FunctionName()
	// resolves to "count".
	tr := &Tree{Nodes: []Node{
		{},
		{Token: ".", Lhs: 2, Rhs: 3},
		leaf("x"),
		{Token: "(", Lhs: 4},
		leaf("count"),
	}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasInputSet(errs, false) {
		t.Fatalf("expected failure")
	}
	want := "count(...) cannot have an input set"
	if got := errs.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasArgumentsBareParenWithArgs(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "(", Lhs: 2, Rhs: 3}, leaf("foo"), leaf("1")}}

	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(tr, 1).AssertHasArguments(errs, true) {
		t.Fatalf("expected true for expected=true")
	}
	requireNoErrors(t, errs)

	errs2 := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasArguments(errs2, false) {
		t.Fatalf("expected false for expected=false")
	}
	want := "foo(...) does not accept any arguments"
	if got := errs2.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasArgumentsBareParenNoArgs(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, {Token: "(", Lhs: 2}, leaf("foo")}}

	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(tr, 1).AssertHasArguments(errs, false) {
		t.Fatalf("expected true for expected=false")
	}
	requireNoErrors(t, errs)

	errs2 := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasArguments(errs2, true) {
		t.Fatalf("expected false for expected=true")
	}
	want := "foo(...) must have one or more arguments"
	if got := errs2.StaticErrors(); len(got) != 1 || got[0] != want {
		t.Fatalf("errors = %v, want [%q]", got, want)
	}
}

func TestAssertHasInputSetNeitherParenNorDot(t *testing.T) {
	// Matches the C++'s lack of a final else-error branch: a node that is
	// neither "(" nor "." silently returns false with no error recorded.
	tr := &Tree{Nodes: []Node{{}, leaf("foo")}}
	errs := diagnostics.NewErrorOutput()
	if NewNodePtr(tr, 1).AssertHasInputSet(errs, true) {
		t.Fatalf("expected false")
	}
	requireNoErrors(t, errs)
}

func TestAssertHasArgumentsDotShape(t *testing.T) {
	// "." node whose Rhs is "(" node; arguments live off that "(" node's
	// own Rhs, not directly off the "."'s Rhs.
	withArgs := &Tree{Nodes: []Node{
		{},
		{Token: ".", Lhs: 2, Rhs: 3},
		leaf("x"),
		{Token: "(", Lhs: 4, Rhs: 5},
		leaf("count"),
		leaf("nodes"),
	}}
	errs := diagnostics.NewErrorOutput()
	if !NewNodePtr(withArgs, 1).AssertHasArguments(errs, true) {
		t.Fatalf("expected true, errors: %v", errs.StaticErrors())
	}

	noArgs := &Tree{Nodes: []Node{
		{},
		{Token: ".", Lhs: 2, Rhs: 3},
		leaf("x"),
		{Token: "(", Lhs: 4},
		leaf("count"),
	}}
	errs2 := diagnostics.NewErrorOutput()
	if !NewNodePtr(noArgs, 1).AssertHasArguments(errs2, false) {
		t.Fatalf("expected true for expected=false, errors: %v", errs2.StaticErrors())
	}
}

// --- FindLeftmostToken / FindLeftmostButOne -----------------------------

func TestFindLeftmostToken(t *testing.T) {
	// "id:1,2,3" chain -- leftmost token by repeated Lhs is "id".
	tree, errs, _ := parseTree("id:1,2,3", false)
	requireNoErrors(t, errs)
	root := tree.Root().Rhs()
	leftmost := FindLeftmostToken(root)
	if tok(leftmost) != "id" {
		t.Fatalf("FindLeftmostToken = %q, want %q", tok(leftmost), "id")
	}
}

func TestFindLeftmostButOne(t *testing.T) {
	tree, errs, _ := parseTree("id:1,2,3", false)
	requireNoErrors(t, errs)
	root := tree.Root().Rhs()
	butOne := FindLeftmostButOne(root)
	// One step short of "id": the ":" node whose Lhs is "id" (a leaf,
	// no further Lhs).
	if tok(butOne) != ":" {
		t.Fatalf("FindLeftmostButOne = %q, want %q", tok(butOne), ":")
	}
	if tok(butOne.Lhs()) != "id" {
		t.Fatalf("FindLeftmostButOne().Lhs = %q, want %q", tok(butOne.Lhs()), "id")
	}
}

func TestFindLeftmostTokenNoLeftChild(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, leaf("solo")}}
	p := NewNodePtr(tr, 1)
	if got := FindLeftmostToken(p); got != p {
		t.Fatalf("FindLeftmostToken on a leaf should return itself")
	}
	if got := FindLeftmostButOne(p); got != p {
		t.Fatalf("FindLeftmostButOne on a leaf should return itself")
	}
}

func TestOperatorPriorityTable(t *testing.T) {
	cases := []struct {
		op   string
		prio int
	}{
		{",", 1}, {"=", 2}, {"?", 3}, {":", 4}, {"||", 5}, {"&&", 6},
		{"==", 7}, {"!=", 7}, {"<", 8}, {"<=", 8}, {">", 8}, {">=", 8},
		{"+", 10}, {"-", 10}, {"*", 11}, {"/", 11}, {"%", 11},
		{".", 12}, {"->", 12}, {"!", 13}, {"::", 15},
		{"not-an-operator", 0}, {"", 0},
	}
	for _, c := range cases {
		if got := operatorPriority(c.op, false); got != c.prio {
			t.Errorf("operatorPriority(%q, false) = %d, want %d", c.op, got, c.prio)
		}
	}
	// unary bypasses the table entirely.
	if got := operatorPriority(",", true); got != 13 {
		t.Errorf("operatorPriority(_, true) = %d, want 13", got)
	}
	if got := operatorPriority("!", true); got != 13 {
		t.Errorf("operatorPriority(_, true) = %d, want 13", got)
	}
}

// --- NodePtr equality ----------------------------------------------------

func TestNodePtrEquality(t *testing.T) {
	tr := &Tree{Nodes: []Node{{}, leaf("a")}}
	p1 := NewNodePtr(tr, 1)
	p2 := NewNodePtr(tr, 1)
	if p1 != p2 {
		t.Fatalf("expected equal NodePtrs to compare ==")
	}
	other := &Tree{Nodes: []Node{{}, leaf("a")}}
	p3 := NewNodePtr(other, 1)
	if p1 == p3 {
		t.Fatalf("expected NodePtrs into different trees to compare !=, even with same token/pos")
	}
}
