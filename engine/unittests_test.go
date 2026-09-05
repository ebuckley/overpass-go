// This file is the second comparison against the C++, beside golden_test.go.
//
// golden_test.go compares whole documents against fixtures the C++ suite keeps
// checked in. That corpus is 21 cases. The C++ also has a much larger corpus,
// its per-statement unit tests (src/test-bin/run_unittests_statements.sh): 178
// cases for query, 133 for make, 36 for recurse, 19 for around, and smaller
// groups for the other statements. This file compares against that corpus.
//
// # How that corpus works, and what must be translated
//
// The C++ suite has no checked-in expected files for these tests. It computes
// them when it runs: for each case it calls its own data generator a second
// time, with the case name as an argument
// (`generate_test_file 40 recurse_1 0`), and the generator writes the elements
// that the case must find. The generator includes nothing but the C++ standard
// library, so it builds here with one g++ command, the same way golden_test.go
// builds it for the dataset:
//
//	g++ -O2 -o gentest .../osm-backend/generate_test_file.cc
//	for i in $(seq 1 36); do
//	  ./gentest 40 recurse_$i 0 > engine/testdata/expected_statements/recurse_$i.xml
//	done
//
// The node-id offset must be 0, the value that golden_test.go's dataset was
// generated with. The C++ suite runs this corpus with an offset of
// 10000000000, which changes every node id in the data and in the expected
// files together. Offset 0 lets both corpora share one dataset.
//
// The queries need translation, and that is the work of this corpus. Each
// case is a hand-built C++ statement tree in a `.test.cc` driver, not a
// query text, and some cases are loops that put many small results into one
// Set. Each case below therefore carries a summary of what the driver builds
// beside the QL that does the same thing. The expected side is untranslated.
//
// # What is compared
//
// The payload, not the whole document. The drivers print a bare `<osm>` root
// with no <note> and no <meta>, because they call the print statement directly
// and write the two frame lines themselves. Only the elements can therefore be
// compared, which is what the C++ suite compares too — its own print_5 case
// reduces a document to `grep "^  <"`. payloadOf is that same rule: an element
// or tag line is indented, and every frame line starts at column 0.
package engine_test

import (
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/engine"
)

// unitCase is one case of one C++ statement driver.
type unitCase struct {
	// n is the case number: the `test_to_execute` argument of the driver, and
	// the name of the expected file (recurse_<n>.xml).
	n int
	// cc says what the driver builds, since there is no query text to quote.
	cc string
	// ql is this rewrite's hand-written translation, in Overpass QL.
	ql string
	// xml is the translation instead written in the XML query language, for a
	// case QL cannot spell. Exactly one of ql and xml is set. Phase 17 added
	// the second front-end and with it 111 cases that had no QL form, all of
	// them in the make and convert drivers: a statement's type name is its
	// element name in the output, and a name with a hyphen in it is not a QL
	// identifier. See xmlquery's package doc comment.
	xml string
	// sorted compares the element lines sorted, and drops the tag lines,
	// for a case whose expected file the C++ suite itself reduces that way
	// (`grep "^  <" | sort`) because the case's order is undefined.
	sorted bool
}

// source is the query text of a case and the front door that runs it.
func (tc unitCase) source() (src string, xml bool) {
	if tc.xml != "" {
		return tc.xml, true
	}
	return tc.ql, false
}

// unitDriver is one C++ statement driver: its name, which is also the
// prefix of its expected files, and every case of it.
type unitDriver struct {
	name  string
	cases []unitCase
}

// unitDrivers is the whole per-statement corpus in one list.
//
// Each driver has its own file here, and each of those files runs its own
// cases against the in-memory fixture. This list exists for the *other*
// runs of the same corpus — one per backend — which must all run the same
// cases and would otherwise each hold their own copy of the list. There are
// two of them now (boltstore_test.go and writer_test.go), and the second
// one is what made a copy a thing to remove.
func unitDrivers() []unitDriver {
	var queryCases []unitCase
	queryCases = append(queryCases, queryTagCases...)
	queryCases = append(queryCases, queryBboxCases...)
	queryCases = append(queryCases, queryRegexCases...)
	queryCases = append(queryCases, queryMultiBboxCases...)
	queryCases = append(queryCases, queryFilterCases...)
	queryCases = append(queryCases, queryPreviousElementCases...)
	queryCases = append(queryCases, queryRecurseCases...)
	queryCases = append(queryCases, queryRoleRecurseCases...)
	queryCases = append(queryCases, queryIDCases...)
	queryCases = append(queryCases, queryCntLinkCases...)
	queryCases = append(queryCases, queryAroundCases...)

	return []unitDriver{
		{"around", aroundCases},
		{"bbox_query", bboxQueryCases},
		{"complete", completeCases},
		{"convert", convertCases},
		{"difference", differenceCases},
		{"foreach", foreachCases},
		{"if", ifCases},
		{"make", makeCases},
		{"polygon_query", polygonQueryCases},
		{"print", printCases},
		{"query", queryCases},
		{"recurse", recurseCases},
		{"union", unionCases},
	}
}

// runUnitCases runs every case of one driver against the shared dataset.
// exec is the driver name ("recurse"), which is also the expected files'
// prefix.
func runUnitCases(t *testing.T, exec string, cases []unitCase) {
	t.Helper()
	tx := fixtureStore(t)

	// Some cases legitimately expect nothing (recurse_3 asks for the ways of a
	// node that no way uses). A whole corpus that expects nothing is instead a
	// corpus that was never generated, and it would pass every case without
	// comparing anything, so it is counted and refused below.
	withElements := 0

	for _, tc := range cases {
		name := exec + "_" + strconv.Itoa(tc.n)
		t.Run(name, func(t *testing.T) {
			reduce := payloadOf
			if tc.sorted {
				reduce = sortedElementsOf
			}

			want := reduce(readFixture(t, "testdata/expected_statements/"+name+".xml"))
			if want != "" {
				withElements++
			}

			src, isXML := tc.source()
			run := engine.RunQL
			if isXML {
				run = engine.RunXML
			}

			var got strings.Builder
			res, err := run(src, tx, &got, engine.Options{Timestamp: "mock-up-init"})
			if err != nil {
				t.Fatalf("runtime error: %v", err)
			}
			if res.Errors.HasStaticError() {
				t.Fatalf("static errors: %v", res.Errors.StaticErrors())
			}

			if payload := reduce(got.String()); payload != want {
				t.Errorf("output differs from the C++ engine's.\nWhat the C++ driver builds:\n%s\nTranslation:\n%s\n%s",
					tc.cc, src, firstDifference(want, payload))
			}
		})
	}

	if withElements == 0 {
		t.Fatalf("every expected file of the %s corpus is empty -- regenerate them, see this file's doc comment", exec)
	}
}

// payloadOf keeps the element lines of a document and drops its frame. Every
// element line and every tag line is indented; `<?xml`, `<osm>`, `<note>`,
// `<meta/>`, the blank line and `</osm>` all start at column 0. This is the
// rule the C++ suite uses on its own print_5 case (`grep "^  <" | sort`),
// minus the sort, since element order is part of what these cases compare.
func payloadOf(doc string) string {
	var b strings.Builder
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(line, " ") {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// sortedElementsOf keeps the element lines of a document, drops the tag and
// member lines, and sorts what is left. It is the C++ suite's own
// `grep "^  <" | sort`, which that suite uses on the one case whose order is
// a storage order rather than a defined one.
func sortedElementsOf(doc string) string {
	var lines []string
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(line, "  <") {
			lines = append(lines, line)
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------
// The XML builders that the make and convert corpora write their cases with
// ---------------------------------------------------------------------

// el is one XML element: a name, a ready-made attribute string (empty for
// none), and any number of children. With no child it closes itself, which is
// what every leaf evaluator looks like.
func el(name, attrs string, children ...string) string {
	open := "<" + name
	if attrs != "" {
		open += " " + attrs
	}
	if len(children) == 0 {
		return open + "/>"
	}
	return open + ">" + strings.Join(children, "") + "</" + name + ">"
}

// attr is one name="value" pair, escaped.
func attr(name, value string) string { return name + `="` + escapeAttr(value) + `"` }

// escapeAttr escapes a value for an XML attribute. Tab, newline and carriage
// return become character references and not themselves: an XML parser
// replaces each *literal* one of them in an attribute value with a space
// (attribute-value normalization), and several values of the lrs corpus are
// exactly one of those characters. A character reference is not normalized, so
// it carries the character through unchanged.
func escapeAttr(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\t':
			b.WriteString("&#9;")
		case '\n':
			b.WriteString("&#10;")
		case '\r':
			b.WriteString("&#13;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fixed is Evaluator_Fixed, the drivers' add_fixed_stmt.
func fixed(v string) string { return el("eval-fixed", attr("v", v)) }

// ev is any evaluator element that takes no attributes.
func ev(name string, children ...string) string { return el(name, "", children...) }

// prop is Set_Prop_Statement in tag mode, the drivers' add_prop_stmt.
func prop(k string, children ...string) string {
	return el("set-prop", attr("k", k), children...)
}

// geomProp is Set_Prop_Statement with keytype="geometry".
func geomProp(children ...string) string {
	return el("set-prop", `keytype="geometry"`, children...)
}

// genericProp is Set_Prop_Statement with keytype="generic" and an optional
// source set. The distinction between no "from" attribute and from="_" is
// real and both drivers use it: with none the keys are the current element's,
// and with one they are the whole named set's (set_prop.cc:288-311).
func genericProp(from string, children ...string) string {
	return el("set-prop", attrList(`keytype="generic"`, fromAttr(from, true)), children...)
}

// mk is Make_Statement with a type and nothing else.
func mk(typ string, children ...string) string {
	return el("make", attr("type", typ), children...)
}

// pt is the drivers' add_point: an Evaluator_Point over two fixed values.
func pt(lat, lon string) string { return ev("eval-point", fixed(lat), fixed(lon)) }

// out is Print_Statement with no attributes, and outGeom is the one with
// geometry="full" that every geometry case ends with.
const (
	out     = `<print/>`
	outGeom = `<print geometry="full"/>`
)
