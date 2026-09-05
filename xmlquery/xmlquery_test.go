// These tests live in an external package (xmlquery_test, not xmlquery)
// because they need real statements/* packages to build a tree with, and
// those import ql and statement — importing them from an internal test file
// would be no cycle today but would tie this package to them tomorrow. The
// same reason ql's own parser test gives.
package xmlquery_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/xmlquery"

	_ "github.com/ebuckley/overpass-go/statements/idquery"
	_ "github.com/ebuckley/overpass-go/statements/item"
	_ "github.com/ebuckley/overpass-go/statements/osmscript"
	_ "github.com/ebuckley/overpass-go/statements/print"
	_ "github.com/ebuckley/overpass-go/statements/union"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// parse is ParseScript with the error output the caller must inspect.
func parse(src string) (statement.Statement, *statement.GlobalSettings) {
	gs := newGS()
	return xmlquery.ParseScript(src, gs), gs
}

// requireNoStaticErrors fails the test if the parse recorded one.
func requireNoStaticErrors(t *testing.T, gs *statement.GlobalSettings) {
	t.Helper()
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
}

// requireStaticError fails the test unless exactly one static error was
// recorded and it is want.
func requireStaticError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	got := gs.Errors.StaticErrors()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("static errors: want exactly [%q], got %q", want, got)
	}
}

func requireEncodingError(t *testing.T, gs *statement.GlobalSettings, want string) {
	t.Helper()
	got := gs.Errors.EncodingErrors()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("encoding errors: want exactly [%q], got %q", want, got)
	}
}

// TestAFragmentGetsTheRootTagAndRuns is autocomplete's main job: a query
// written without <osm-script> is wrapped in one, and the tree that comes out
// executes like any other.
func TestAFragmentGetsTheRootTagAndRuns(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})

	root, gs := parse(`<id-query type="node" ref="1"/>`)
	requireNoStaticErrors(t, gs)
	if root == nil {
		t.Fatalf("expected a root statement")
	}
	if root.Name() != "osm-script" {
		t.Fatalf("root is %q, want the supplied osm-script", root.Name())
	}

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	root.Execute(rman)

	nodes := rman.GetSet("_").Nodes[datatypes.UnindexedBucket]
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("expected node 1 alone, got %+v", nodes)
	}
}

// TestARootTagOfItsOwnIsKept is autocomplete's other branch: a document that
// mentions <osm-script itself gets only the declaration line, and its
// attributes reach the constructor.
func TestARootTagOfItsOwnIsKept(t *testing.T) {
	root, gs := parse(`<osm-script timeout="900"><id-query type="node" ref="1"/></osm-script>`)
	requireNoStaticErrors(t, gs)
	if root == nil || root.Name() != "osm-script" {
		t.Fatalf("expected the query's own osm-script root, got %v", root)
	}

	// An attribute the constructor validates proves the map arrived.
	_, gs = parse(`<osm-script timeout="0"><print/></osm-script>`)
	requireStaticError(t, gs, `For the attribute "timeout" of the element "osm-script"`+
		` the only allowed values are positive integers optionally with suffix "ki", "Mi", or "Gi".`)
}

// TestNestingBuildsTheTree pins that a child reaches its parent's
// AddStatement: the union executes its two children and answers with both.
func TestNestingBuildsTheTree(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2})

	root, gs := parse(`
		<union>
		  <id-query type="node" ref="1"/>
		  <id-query type="node" ref="2"/>
		</union>`)
	requireNoStaticErrors(t, gs)

	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	root.Execute(rman)

	if nodes := rman.GetSet("_").Nodes[datatypes.UnindexedBucket]; len(nodes) != 2 {
		t.Fatalf("expected both nodes, got %+v", nodes)
	}
}

// TestUnknownTagNamesItsLine is the line-number contract, and the four cases
// are the C++ suite's own interpreter_4, _8, _9 and _10
// (src/test-bin/run_testsuite_interpreter.sh:129-139), whose expected output
// is checked in at generate_test_file_interpreter.cc:334-357. They pin both
// the message and the two lines autocomplete adds in front of a fragment.
func TestUnknownTagNamesItsLine(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{"<foo/>\n", []string{`Unknown tag "foo" in line 3.`}},
		{"<foo/>\n<print/>\n", []string{`Unknown tag "foo" in line 3.`}},
		{"<print/>\n<foo/>\n", []string{`Unknown tag "foo" in line 4.`}},
		{"<foo/>\n<foo/>\n", []string{`Unknown tag "foo" in line 3.`, `Unknown tag "foo" in line 4.`}},
	}

	for _, tc := range cases {
		_, gs := parse(tc.src)
		got := gs.Errors.StaticErrors()
		if len(got) != len(tc.want) {
			t.Fatalf("%q: want %q, got %q", tc.src, tc.want, got)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%q: want %q, got %q", tc.src, tc.want, got)
				break
			}
		}
	}
}

// TestAnUnknownTagKeepsTheDocumentGoing pins that a nil statement on the stack
// does not lose the elements around it: the C++ pushes a null pointer and goes
// on, and so does this.
func TestAnUnknownTagKeepsTheDocumentGoing(t *testing.T) {
	root, gs := parse(`<union><foo/><id-query type="node" ref="1"/></union>`)
	if root == nil || root.Name() != "osm-script" {
		t.Fatalf("expected a root in spite of the unknown tag, got %v", root)
	}
	if len(gs.Errors.StaticErrors()) != 1 {
		t.Fatalf("expected the unknown tag alone to be an error, got %q", gs.Errors.StaticErrors())
	}
}

// TestTextInsideAnElementIsRefused is assure_no_text (statement.cc:73-84),
// which is the one thing a statement does with the character data this parser
// carries — see the package doc comment for the parents that do not check it.
func TestTextInsideAnElementIsRefused(t *testing.T) {
	_, gs := parse(`<print>hello</print>`)
	requireStaticError(t, gs, `Text "hello" not allowed as sub-element of <print>.`)

	_, gs = parse("<print>\n  \t</print>")
	requireNoStaticErrors(t, gs)
}

// TestAChildTheParentRefuses pins that AddStatement runs, with the parent's
// own message.
func TestAChildTheParentRefuses(t *testing.T) {
	_, gs := parse(`<print><item/></print>`)
	requireStaticError(t, gs, `Element "item" cannot be subelement of element "print".`)
}

// TestAnUnknownAttributeReachesTheConstructor pins that the attribute map is
// handed over whole.
func TestAnUnknownAttributeReachesTheConstructor(t *testing.T) {
	_, gs := parse(`<id-query type="node" ref="1" colour="red"/>`)
	requireStaticError(t, gs, `Unknown attribute "colour" for element "id-query".`)
}

// TestInputThatIsNotADocument covers autocomplete's three refusals. The first
// two carry the C++'s own message text (user_interface.cc:47-59); the third is
// this rewrite's, because the C++ has no such answer — it runs the text as
// Overpass QL instead (see the package doc comment).
func TestInputThatIsNotADocument(t *testing.T) {
	cases := []struct{ src, want string }{
		{"", "Your input is empty."},
		{"   \n\t ", "Your input contains only whitespace."},
		{"node(1); out;", "Your input does not start with a tag. Only an XML query can be parsed here."},
	}

	for _, tc := range cases {
		root, gs := parse(tc.src)
		if root != nil {
			t.Errorf("%q: expected no root statement", tc.src)
		}
		requireEncodingError(t, gs, tc.want)
	}
}

// TestAMalformedDocument pins that a document the XML parser refuses becomes a
// parse error naming the line, and that what was parsed before it survives —
// which is what the C++ does with its Parse_Error (scripting_core.cc:193-198).
func TestAMalformedDocument(t *testing.T) {
	root, gs := parse("<print/>\n<union>\n")
	if root == nil || root.Name() != "osm-script" {
		t.Fatalf("expected the wrapped root, got %v", root)
	}
	errs := gs.Errors.ParseErrors()
	if len(errs) != 1 || !strings.HasPrefix(errs[0], "line ") ||
		!strings.Contains(errs[0], "parse error: ") {
		t.Fatalf("expected one line-numbered parse error, got %q", errs)
	}
}

// TestTheWrappingIsRemarked pins the two encoding remarks, which are the
// C++'s own text (user_interface.cc:79-102) including the line shift they
// report.
func TestTheWrappingIsRemarked(t *testing.T) {
	_, gs := parse(`<print/>`)
	remarks := gs.Errors.StaticRemarks()
	if len(remarks) != 1 || !strings.Contains(remarks[0], "This shifts line numbering by -2 line(s).") {
		t.Fatalf("expected the fragment remark, got %q", remarks)
	}

	_, gs = parse(`<osm-script><print/></osm-script>`)
	remarks = gs.Errors.StaticRemarks()
	if len(remarks) != 1 || !strings.Contains(remarks[0], "contains an 'osm-script' tag") {
		t.Fatalf("expected the root-tag remark, got %q", remarks)
	}
}
