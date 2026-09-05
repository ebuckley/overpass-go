// This file is the end-to-end comparison against the C++ engine.
//
// Every prior phase of this rewrite was checked against the C++ by reading
// its source and porting behavior, then asserting on Set contents. That
// catches a misread contract; it cannot catch a shared misunderstanding, and
// it says nothing at all about whether a whole query pipeline — parse,
// execute, serialize — produces the same document the real engine does.
//
// # Where the fixtures come from
//
// testdata/generate_test_file_40.osm.gz is the verbatim output of the C++
// suite's own data generator, src/overpass_api/osm-backend/generate_test_file.cc,
// run with DATA_SIZE=40 (6400 nodes, 2454 ways, 33 relations). That program
// depends on nothing but the C++ standard library, so it compiles standalone:
//
//	g++ -O2 -o gentest .../osm-backend/generate_test_file.cc && ./gentest 40
//
// testdata/expected/osm3s_query_N.xml are the checked-in golden outputs from
// osm-3s_testing/expected/osm3s_query_N/stdout.log — the files the C++
// suite's own run_testsuite_osm3s_query.sh diffs its runs against. They are
// not regenerated here; they are the C++ engine's answers, byte for byte,
// including the blank lines and the two-space indent.
//
// # Two runs of every case, and only one of them is translated
//
// Those fixtures' inputs are written in the XML query language
// (`<id-query type="node" ref="1"/><print mode="ids_only"/>`). Each case
// carries a hand-written QL translation of the fixture's XML input beside the
// original, and TestGoldenAgainstCppFixtures runs the translation.
//
// Since Phase 17 there is an XML front-end (package xmlquery), so
// TestGoldenAgainstCppFixturesInXML runs the *original* as well, with nothing
// translated on either side of the comparison: the C++ suite's own query text
// in, and the bytes the C++ engine answered with as the expected output. The
// two runs must agree with the same fixture, which is also what pins the QL
// translations as faithful.
//
// # What is deliberately not covered
//
//   - The resource-exhaustion fixtures (26, 32, 35, 38, 41, 44, 47, 50, 53,
//     56, and every timeout=1 case) expect an empty payload because the C++
//     aborted on its element-limit partway through. That limit counts bytes
//     of a storage layout this rewrite does not have, so those fixtures test
//     C++ memory accounting rather than query semantics.
//   - The map_ql fixtures (70-137) compare a *dump* of the parsed statement
//     tree, not query results, and belong to the parser rather than here.
package engine_test

import (
	"compress/gzip"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
)

// goldenCase is one fixture from the C++ suite.
type goldenCase struct {
	// n is the fixture number: testdata/expected/osm3s_query_<n>.xml.
	n int
	// xml is the fixture's own input, verbatim, as the C++ suite feeds it.
	xml string
	// ql is this rewrite's hand-written translation of that input.
	ql string
}

var goldenCases = []goldenCase{
	{
		n:   3,
		xml: `<id-query type="node" ref="1"/><print mode="ids_only"/>`,
		ql:  `node(1); out ids;`,
	}, {
		// Same query as 3; the C++ suite runs it again under different
		// dispatcher flags, which do not reach the engine.
		n:   18,
		xml: `<id-query type="node" ref="1"/><print mode="ids_only"/>`,
		ql:  `node(1); out ids;`,
	}, {
		n: 20,
		xml: `<osm-script timeout="3600" element-limit="1024">` +
			`<query type="node"><has-kv k="node_key_5"/><has-kv k="node_key_7"/>` +
			`<has-kv k="node_key_11"/><has-kv k="node_key_15"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1024];
		     node[node_key_5][node_key_7][node_key_11][node_key_15];
		     out;`,
	}, {
		n: 21,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<query type="node"><has-kv k="node_key_5"/><has-kv k="node_key_7"/>` +
			`<has-kv k="node_key_11"/><has-kv k="node_key_15"/>` +
			`<has-kv k="node_unique"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     node[node_key_5][node_key_7][node_key_11][node_key_15][node_unique];
		     out;`,
	}, {
		n: 23,
		xml: `<osm-script timeout="3600" element-limit="1024">` +
			`<query type="way"><has-kv k="way_key_5"/><has-kv k="way_key_2/4"/>` +
			`<has-kv k="way_key_7"/><has-kv k="way_key_11"/>` +
			`<has-kv k="way_key_15"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1024];
		     way["way_key_5"]["way_key_2/4"]["way_key_7"]["way_key_11"]["way_key_15"];
		     out;`,
	}, {
		n: 24,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<query type="way"><has-kv k="way_key_5"/><has-kv k="way_key_2/4"/>` +
			`<has-kv k="way_key_7"/><has-kv k="way_key_11"/><has-kv k="way_key_15"/>` +
			`<has-kv k="way_unique"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     way["way_key_5"]["way_key_2/4"]["way_key_7"]["way_key_11"]["way_key_15"]["way_unique"];
		     out;`,
	}, {
		n: 27,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<query type="relation"><has-kv k="relation_key_5"/>` +
			`<has-kv k="relation_key_2/4"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     relation["relation_key_5"]["relation_key_2/4"];
		     out;`,
	}, {
		// A bbox-query nested in a query, alongside tag filters. QL writes a
		// bounding box as (south,west,north,east).
		n: 29,
		xml: `<osm-script timeout="3600" element-limit="1024">` +
			`<query type="node"><bbox-query s="51.0" n="52.0" w="7.0" e="8.0"/>` +
			`<has-kv k="node_key_5"/><has-kv k="node_key_7"/><has-kv k="node_key_11"/>` +
			`<has-kv k="node_key_15"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1024];
		     node(51.0,7.0,52.0,8.0)[node_key_5][node_key_7][node_key_11][node_key_15];
		     out;`,
	}, {
		n: 30,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<query type="node"><bbox-query s="51.0" n="52.0" w="7.0" e="8.0"/>` +
			`<has-kv k="node_key_5"/><has-kv k="node_key_7"/><has-kv k="node_key_11"/>` +
			`<has-kv k="node_key_15"/><has-kv k="node_unique"/></query><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     node(51.0,7.0,52.0,8.0)[node_key_5][node_key_7][node_key_11][node_key_15][node_unique];
		     out;`,
	}, {
		// recurse type="node-relation" is QL's rel(bn): the relations that
		// have one of the input's nodes as a member.
		n: 33,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<bbox-query s="51.0" n="52.0" w="7.0" e="8.0"/>` +
			`<recurse type="node-relation"/><print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     node(51.0,7.0,52.0,8.0);
		     rel(bn);
		     out ids;`,
	}, {
		// recurse type="node-way" is QL's way(bn).
		n: 36,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="node" ref="2"/><recurse type="node-way"/><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     node(2);
		     way(bn);
		     out;`,
	}, {
		n: 39,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="node" ref="2"/><recurse type="node-relation"/>` +
			`<print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     node(2);
		     rel(bn);
		     out ids;`,
	}, {
		// recurse type="way-node" is QL's node(w).
		n: 42,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="way" ref="2"/><recurse type="way-node"/><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     way(2);
		     node(w);
		     out;`,
	}, {
		// recurse type="way-relation" is QL's rel(bw).
		n: 45,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="way" ref="2"/><recurse type="way-relation"/><print/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     way(2);
		     rel(bw);
		     out;`,
	}, {
		// recurse type="relation-node" is QL's node(r). The fixture sends the
		// recursion to "__" and then prints the default set "_", which still
		// holds the id-query's own result — so the expected output is the
		// relation, not its nodes. The translation keeps that.
		n: 48,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="relation" ref="1"/><recurse type="relation-node" into="__"/>` +
			`<print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     relation(1);
		     node(r)->.__;
		     out ids;`,
	}, {
		// recurse type="relation-way" is QL's way(r).
		n: 51,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="relation" ref="6"/><recurse type="relation-way"/>` +
			`<print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     relation(6);
		     way(r);
		     out ids;`,
	}, {
		// recurse type="relation-relation" is QL's rel(r).
		n: 54,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="relation" ref="9"/><recurse type="relation-relation"/>` +
			`<print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     relation(9);
		     rel(r);
		     out ids;`,
	}, {
		// recurse type="relation-backwards" is QL's rel(br), and here the
		// print does read the "__" the recursion wrote to.
		n: 57,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<id-query type="relation" ref="1"/>` +
			`<recurse type="relation-backwards" into="__"/>` +
			`<print from="__" mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     relation(1);
		     rel(br)->.__;
		     .__ out ids;`,
	}, {
		// A bbox in the southern and western hemispheres, to pin the sign
		// handling all the way through to the serialized coordinates.
		n: 61,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<bbox-query s="-10.0" n="-7.75" w="-15.0" e="-12.0"/>` +
			`<print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     node(-10.0,-15.0,-7.75,-12.0);
		     out ids;`,
	}, {
		n: 65,
		xml: `<osm-script timeout="3600" element-limit="1073741824">` +
			`<query type="way"><has-kv k="way_key" v="way_few"/></query>` +
			`<print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     way[way_key=way_few];
		     out ids;`,
	}, {
		n: 69,
		xml: `<osm-script timeout="3600" element-limit="1073741824"><union>` +
			`<id-query type="relation" ref="9"/><id-query type="relation" ref="20"/>` +
			`<id-query type="relation" ref="31"/></union>` +
			`<recurse type="relation-relation"/><print mode="ids_only"/></osm-script>`,
		ql: `[timeout:3600][maxsize:1073741824];
		     (relation(9); relation(20); relation(31););
		     rel(r);
		     out ids;`,
	},
}

// TestGoldenAgainstCppFixtures runs each translated query against the C++
// suite's own dataset and compares the whole serialized document, byte for
// byte, with the document the C++ engine produced for the same query.
func TestGoldenAgainstCppFixtures(t *testing.T) {
	tx := fixtureStore(t)

	for _, tc := range goldenCases {
		t.Run(fixtureName(tc.n), func(t *testing.T) {
			want := readFixture(t, "testdata/expected/"+fixtureName(tc.n)+".xml")

			var got strings.Builder
			res, err := engine.RunQL(tc.ql, tx, &got, engine.Options{Timestamp: "mock-up-init"})
			if err != nil {
				t.Fatalf("runtime error: %v", err)
			}
			if res.Errors.HasStaticError() {
				t.Fatalf("static errors: %v", res.Errors.StaticErrors())
			}

			if got.String() != want {
				t.Errorf("output differs from the C++ engine's.\nXML input the fixture used:\n%s\nQL translation:\n%s\n%s",
					tc.xml, tc.ql, firstDifference(want, got.String()))
			}
		})
	}
}

// TestGoldenAgainstCppFixturesInXML runs the same 21 fixtures again through
// the other front-end, and this time there is no translation at all: the
// query text is the C++ suite's own input file, verbatim, the same bytes it
// fed its own engine. It is the strongest check either corpus makes, and it
// exists only since Phase 17 built the XML front-end (package xmlquery).
//
// Fixture 3 and its twin 18 are also the check on autocomplete: their input
// has no <osm-script> root, which the C++ front-end supplies before parsing
// (user_interface.cc:76-102), and so does this one.
func TestGoldenAgainstCppFixturesInXML(t *testing.T) {
	tx := fixtureStore(t)

	for _, tc := range goldenCases {
		t.Run(fixtureName(tc.n), func(t *testing.T) {
			want := readFixture(t, "testdata/expected/"+fixtureName(tc.n)+".xml")

			var got strings.Builder
			res, err := engine.RunXML(tc.xml, tx, &got, engine.Options{Timestamp: "mock-up-init"})
			if err != nil {
				t.Fatalf("runtime error: %v", err)
			}
			if res.Errors.HasStaticError() {
				t.Fatalf("static errors: %v", res.Errors.StaticErrors())
			}

			if got.String() != want {
				t.Errorf("output differs from the C++ engine's.\nXML input, the fixture's own:\n%s\n%s",
					tc.xml, firstDifference(want, got.String()))
			}
		})
	}
}

func fixtureName(n int) string {
	return "osm3s_query_" + strconv.Itoa(n)
}

// fixtureStore loads the C++ generator's dataset once and shares it: it is
// 6400 nodes, and every case in this file reads it without modifying it.
var (
	fixtureOnce sync.Once
	fixtureTx   *store.MemTransaction
	fixtureErr  error
)

func fixtureStore(t *testing.T) *store.MemTransaction {
	t.Helper()
	fixtureOnce.Do(func() {
		f, err := os.Open("testdata/generate_test_file_40.osm.gz")
		if err != nil {
			fixtureErr = err
			return
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			fixtureErr = err
			return
		}
		fixtureTx, fixtureErr = store.LoadOSMXML(gz)
	})
	if fixtureErr != nil {
		t.Fatalf("loading the C++ fixture dataset: %v", fixtureErr)
	}
	return fixtureTx
}

// TestFixtureDatasetShape pins that the checked-in dataset is the one the
// golden outputs were computed against, so that a mismatched or truncated
// fixture file fails as itself rather than as twenty confusing diffs.
func TestFixtureDatasetShape(t *testing.T) {
	nodes, ways, relations := fixtureStore(t).Counts()
	if nodes != 6400 || ways != 2454 || relations != 33 {
		t.Fatalf("expected generate_test_file 40's 6400/2454/33, got %d/%d/%d",
			nodes, ways, relations)
	}
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return string(b)
}

// firstDifference reports the first line that differs, with a little context,
// rather than dumping two multi-hundred-line documents into the test log.
func firstDifference(want, got string) string {
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")

	for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
		w, g := lineAt(wantLines, i), lineAt(gotLines, i)
		if w == g {
			continue
		}
		var b strings.Builder
		b.WriteString("first difference at line " + strconv.Itoa(i+1) + ":\n")
		for j := max(0, i-2); j < i; j++ {
			b.WriteString("   " + lineAt(wantLines, j) + "\n")
		}
		b.WriteString("  C++ : " + w + "\n")
		b.WriteString("  here: " + g + "\n")
		b.WriteString("(" + strconv.Itoa(len(wantLines)) + " lines expected, " +
			strconv.Itoa(len(gotLines)) + " produced)")
		return b.String()
	}
	return "documents are equal line by line but differ as strings"
}

func lineAt(lines []string, i int) string {
	if i < 0 || i >= len(lines) {
		return "<no such line>"
	}
	return lines[i]
}
