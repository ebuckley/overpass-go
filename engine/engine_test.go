package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"
)

// smallStore is three nodes and one way, enough to see a whole pipeline run
// without reaching for the C++ fixture dataset.
func smallStore() *store.MemTransaction {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 51.0, Lon: 7.0,
		Tags: map[string]string{"amenity": "cafe"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.5, Lon: 7.5,
		Tags: map[string]string{"amenity": "bar"}})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 52.0, Lon: 8.0,
		Tags: map[string]string{"amenity": "cafe"}})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2}})
	return tx
}

func runQL(t *testing.T, src string) (string, *engine.Result, error) {
	t.Helper()
	var b strings.Builder
	res, err := engine.RunQL(src, smallStore(), &b, engine.Options{Timestamp: "test-stamp"})
	return b.String(), res, err
}

func TestRunQLWrapsThePayloadInAWholeDocument(t *testing.T) {
	got, res, err := runQL(t, `node[amenity=cafe]; out ids;`)
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors.HasStaticError() {
		t.Fatalf("static errors: %v", res.Errors.StaticErrors())
	}
	want := `<?xml version="1.0" encoding="UTF-8"?>
<osm version="0.6" generator="Overpass API">
<note>The data included in this document is from www.openstreetmap.org. The data is made available under ODbL.</note>
<meta osm_base="test-stamp"/>

  <node id="1"/>
  <node id="3"/>

</osm>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestRunXMLIsTheSameRunThroughTheOtherFrontDoor pins that the two query
// languages meet: the XML spelling of the query above produces the same
// document, byte for byte. Everything after the parse is shared code, so this
// is the whole of what RunXML adds.
func TestGlobalBboxLimitsQueriesOnBothFrontEnds(t *testing.T) {
	tests := []struct {
		name        string
		withBBox    string
		withoutBBox string
		run         func(string, store.Transaction, *strings.Builder) (*engine.Result, error)
	}{
		{
			name:        "QL",
			withBBox:    `[bbox:50.9,6.9,51.1,7.1];node[amenity]; out ids;`,
			withoutBBox: `node[amenity]; out ids;`,
			run: func(src string, tx store.Transaction, out *strings.Builder) (*engine.Result, error) {
				return engine.RunQL(src, tx, out, engine.Options{Timestamp: "test-stamp"})
			},
		},
		{
			name: "XML",
			withBBox: `<osm-script bbox="50.9,6.9,51.1,7.1">` +
				`<query type="node"><has-kv k="amenity"/></query><print mode="ids_only"/></osm-script>`,
			withoutBBox: `<osm-script><query type="node"><has-kv k="amenity"/></query>` +
				`<print mode="ids_only"/></osm-script>`,
			run: func(src string, tx store.Transaction, out *strings.Builder) (*engine.Result, error) {
				return engine.RunXML(src, tx, out, engine.Options{Timestamp: "test-stamp"})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var withOutput, withoutOutput strings.Builder
			withResult, err := tc.run(tc.withBBox, smallStore(), &withOutput)
			if err != nil {
				t.Fatal(err)
			}
			withoutResult, err := tc.run(tc.withoutBBox, smallStore(), &withoutOutput)
			if err != nil {
				t.Fatal(err)
			}
			if withResult.Errors.HasStaticError() || withoutResult.Errors.HasStaticError() {
				t.Fatalf("static errors: with=%v without=%v", withResult.Errors.StaticErrors(), withoutResult.Errors.StaticErrors())
			}
			withNodes := withResult.Manager.GetSet("_").Nodes[datatypes.UnindexedBucket]
			withoutNodes := withoutResult.Manager.GetSet("_").Nodes[datatypes.UnindexedBucket]
			if len(withNodes) != 1 || withNodes[0].ID != 1 {
				t.Fatalf("bbox query returned %+v, want node 1", withNodes)
			}
			if len(withNodes) >= len(withoutNodes) {
				t.Fatalf("bbox query returned %d nodes; query without bbox returned %d", len(withNodes), len(withoutNodes))
			}
			if strings.Contains(withOutput.String(), "<bounds") {
				t.Fatalf("global bbox printed a top-level bounds element:\n%s", withOutput.String())
			}
		})
	}
}

func TestGlobalBboxDoesNotLimitStandaloneStatements(t *testing.T) {
	tests := []struct {
		name string
		run  func(*strings.Builder) (*engine.Result, error)
	}{
		{
			name: "QL",
			run: func(out *strings.Builder) (*engine.Result, error) {
				return engine.RunQL(`[bbox:50.9,6.9,51.1,7.1];node(3); out ids;`,
					smallStore(), out, engine.Options{})
			},
		},
		{
			name: "XML",
			run: func(out *strings.Builder) (*engine.Result, error) {
				return engine.RunXML(`<osm-script bbox="50.9,6.9,51.1,7.1">`+
					`<id-query type="node" ref="3"/><print mode="ids_only"/></osm-script>`,
					smallStore(), out, engine.Options{})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			result, err := tc.run(&out)
			if err != nil {
				t.Fatal(err)
			}
			if result.Errors.HasStaticError() {
				t.Fatalf("static errors: %v", result.Errors.StaticErrors())
			}
			nodes := result.Manager.GetSet("_").Nodes[datatypes.UnindexedBucket]
			if len(nodes) != 1 || nodes[0].ID != 3 {
				t.Fatalf("global bbox changed a standalone statement result: %+v", nodes)
			}
		})
	}
}

func TestRunXMLIsTheSameRunThroughTheOtherFrontDoor(t *testing.T) {
	want, _, err := runQL(t, `node[amenity=cafe]; out ids;`)
	if err != nil {
		t.Fatal(err)
	}

	var got strings.Builder
	res, err := engine.RunXML(`<query type="node"><has-kv k="amenity" v="cafe"/></query>`+
		`<print mode="ids_only"/>`,
		smallStore(), &got, engine.Options{Timestamp: "test-stamp"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors.HasStaticError() {
		t.Fatalf("static errors: %v", res.Errors.StaticErrors())
	}
	if got.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}

// TestRunXMLStaticErrorSuppressesTheWholeRun pins that the contract below
// holds through the XML front door too — an unknown tag is a static error, and
// a static error means nothing runs and nothing is written.
func TestRunXMLStaticErrorSuppressesTheWholeRun(t *testing.T) {
	var got strings.Builder
	res, err := engine.RunXML(`<print/><nonesuch/>`, smallStore(), &got, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Errors.HasStaticError() {
		t.Fatal("expected a static error")
	}
	if got.String() != "" {
		t.Errorf("expected nothing to be written, got %q", got.String())
	}
}

// TestStaticErrorSuppressesTheWholeRun pins §1.1's contract at the top
// level: a query that failed to build executes nothing, and therefore writes
// nothing at all — not even a header.
func TestStaticErrorSuppressesTheWholeRun(t *testing.T) {
	got, res, err := runQL(t, `node[amenity=cafe]; out bogus;`)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Errors.HasStaticError() {
		t.Fatal("expected a static error")
	}
	if got != "" {
		t.Errorf("expected nothing to be written, got %q", got)
	}
	if res.Manager != nil {
		t.Error("expected no Manager for a run that never executed")
	}
}

// TestRuntimeErrorBecomesARemarkInsideTheDocument pins the frontend's
// error path: a hard error is reported through the handler so that the
// truncated document is still well formed, and is also returned.
func TestRuntimeErrorBecomesARemarkInsideTheDocument(t *testing.T) {
	var b strings.Builder
	// A one-element budget that the query blows through. osm-script installs
	// its own limits from the settings header, so the header carries them.
	res, err := engine.RunQL(`[timeout:3600][maxsize:1];
		node[amenity=cafe];
		out ids;`, smallStore(), &b, engine.Options{Timestamp: "test-stamp"})
	if res.Errors.HasStaticError() {
		t.Fatalf("static errors: %v", res.Errors.StaticErrors())
	}
	if err == nil {
		// Not a skip: a query with a one-element budget that finishes
		// cleanly means quota enforcement stopped working, which is the one
		// regression this test exists to catch.
		t.Fatalf("expected the one-element budget to be exhausted, got a clean run: %q", b.String())
	}
	got := b.String()
	if !strings.Contains(got, "<remark>") {
		t.Errorf("expected the error as a remark, got %q", got)
	}
	if !strings.HasSuffix(got, "\n</osm>\n") {
		t.Errorf("expected the document to be closed anyway, got %q", got)
	}
}

func TestGeneratorIsConfigurable(t *testing.T) {
	var b strings.Builder
	_, err := engine.RunQL(`out ids;`, smallStore(), &b,
		engine.Options{Timestamp: "t", Generator: "Overpass API 0.7.61 abcdef12"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `generator="Overpass API 0.7.61 abcdef12"`) {
		t.Errorf("got %q", b.String())
	}
}

// TestNamedSetsSurviveForInspection pins that Result.Manager is usable: a
// caller that wants the Sets rather than the bytes can still have them, and
// can say so by passing no handler at all.
func TestNamedSetsSurviveForInspection(t *testing.T) {
	res, err := engine.Run(`node[amenity=cafe]->.cafes;`, smallStore(), nil, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	set := res.Manager.GetSet("cafes")
	if set == nil || len(set.Nodes[datatypes.UnindexedBucket]) != 2 {
		t.Fatalf("expected the named set to survive the run, got %+v", set)
	}
}

// TestEveryStatementIsRegistered is the reason this package blank-imports
// all of statements/: a spelling that reaches the factory must build
// something rather than reporting an unknown type.
func TestEveryStatementIsRegistered(t *testing.T) {
	for _, src := range []string{
		`node(1); out;`,
		`way(10); node(w); out;`,
		`(node(1); node(2);); out ids;`,
		`node(1); foreach { out ids; }`,
		`node[amenity](if: t["amenity"] == "cafe"); out ids;`,
		`node[amenity]; for (t["amenity"]) { out count; }`,
		// An aggregator such as count() is deferred (PLAN.md 11f), so this
		// uses an element property, which is not.
		`node(1); make stat kind=type();`,
		`node(1); convert item ::=::; out;`,
		`node(1); if (1) { out ids; }`,
		`node(1); out count;`,
	} {
		t.Run(src, func(t *testing.T) {
			var b strings.Builder
			res, err := engine.RunQL(src, smallStore(), &b, engine.Options{})
			if err != nil {
				t.Fatalf("runtime error: %v", err)
			}
			for _, msg := range res.Errors.StaticErrors() {
				if strings.Contains(msg, "Unknown type") ||
					strings.Contains(msg, "Unknown query clause") ||
					strings.Contains(msg, "not known") {
					t.Errorf("statement not registered: %s", msg)
				}
			}
		})
	}
}

// TestCountEndToEnd pins `out count` all the way through the QL front-end.
func TestCountEndToEnd(t *testing.T) {
	got, _, err := runQL(t, `node[amenity=cafe]; out count;`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `<tag k="nodes" v="2"/>`) ||
		!strings.Contains(got, `<tag k="total" v="2"/>`) {
		t.Errorf("got %q", got)
	}
}

// --- the caller's own budget ----------------------------------------------

// TestOptionsLimitsAreACeiling pins that a caller-imposed budget survives
// osm-script, which calls SetLimits with the query's own settings at the
// first instruction of every run. Before the ceiling existed, Options.Limits
// was overwritten there and never applied.
func TestOptionsLimitsAreACeiling(t *testing.T) {
	var b strings.Builder
	_, err := engine.RunQL(`[timeout:3600][maxsize:536870912];
		node[amenity=cafe];
		out ids;`, smallStore(), &b,
		engine.Options{Timestamp: "t", Limits: resource.Limits{ElementLimit: 1}})
	if err == nil {
		t.Fatalf("expected the caller's one-element ceiling to hold against the query's own budget, got %q", b.String())
	}
}

// TestOptionsLimitsDoNotRaiseAQuerysOwnBudget keeps the other direction: the
// ceiling caps, it does not grant. A query asking for less keeps less.
func TestOptionsLimitsDoNotRaiseAQuerysOwnBudget(t *testing.T) {
	var b strings.Builder
	_, err := engine.RunQL(`[maxsize:1];
		node[amenity=cafe];
		out ids;`, smallStore(), &b,
		engine.Options{Timestamp: "t", Limits: resource.Limits{ElementLimit: 1 << 30}})
	if err == nil {
		t.Fatalf("a generous ceiling must not raise the query's own budget, got %q", b.String())
	}
}

// --- write failures --------------------------------------------------------

// failingWriter fails every write after the first n bytes, standing in for a
// dropped connection or a full disk.
type failingWriter struct{ left int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.left <= 0 {
		return 0, errors.New("write failed")
	}
	w.left -= len(p)
	return len(p), nil
}

// TestWriteErrorIsReported pins that a truncated document is not reported as
// a clean run. The handler skips every write after the first failure, so
// without this the caller would receive a document with no </osm> and a nil
// error.
func TestWriteErrorIsReported(t *testing.T) {
	w := &failingWriter{left: 10}
	_, err := engine.RunQL(`node[amenity=cafe]; out ids;`, smallStore(), w,
		engine.Options{Timestamp: "t"})
	if err == nil {
		t.Fatal("expected the write failure to be returned")
	}
	if !strings.Contains(err.Error(), "write failed") {
		t.Errorf("expected the writer's own error, got %v", err)
	}
}

// TestRuntimeErrorBeatsAWriteError pins the precedence: a hard runtime error
// says more about why a run ended than the truncation it caused.
func TestRuntimeErrorBeatsAWriteError(t *testing.T) {
	w := &failingWriter{left: 10}
	_, err := engine.RunQL(`[maxsize:1]; node[amenity=cafe]; out ids;`, smallStore(), w,
		engine.Options{Timestamp: "t"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "write failed") {
		t.Errorf("expected the quota error to win, got %v", err)
	}
}

// --- geometry (Phase 16a) -------------------------------------------------

// geometryStore is a way of three nodes and a relation over that way plus one
// of the nodes: small enough that a whole `out geom` document fits in a test,
// and enough to reach each of print_members' member forms.
func geometryStore() *store.MemTransaction {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 51.25, Lon: 7})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51, Lon: 7.5})
	tx.PutNode(datatypes.NodeSkeleton{ID: 3, Lat: 51.5, Lon: 7.25})
	tx.PutWay(datatypes.WaySkeleton{ID: 10,
		NodeRefs: []datatypes.ObjectID{1, 2, 3},
		Tags:     map[string]string{"highway": "track"}})
	tx.PutRelation(datatypes.RelationSkeleton{ID: 20, Members: []datatypes.RelationMember{
		{Type: "way", Ref: 10, Role: "outer"},
		{Type: "node", Ref: 1, Role: "label"},
	}})
	return tx
}

// runGeometryQL runs src against geometryStore and returns the payload alone:
// what lies between the header's blank line and the footer's.
func runGeometryQL(t *testing.T, src string) string {
	t.Helper()
	var b strings.Builder
	if _, err := engine.RunQL(src, geometryStore(), &b,
		engine.Options{Timestamp: "test-stamp"}); err != nil {
		t.Fatal(err)
	}
	doc := b.String()
	start := strings.Index(doc, "/>\n\n")
	end := strings.LastIndex(doc, "\n</osm>\n")
	if start < 0 || end < 0 {
		t.Fatalf("not a whole document: %q", doc)
	}
	return doc[start+len("/>\n\n") : end]
}

// TestOutGeomEndToEnd is `out geom` all the way through: the QL modifier maps
// onto print's geometry="full", which sets GEOMETRY and BOUNDS, so a way
// carries a <bounds> element as well as its coordinates.
func TestOutGeomEndToEnd(t *testing.T) {
	got := runGeometryQL(t, `way(10); out geom;`)
	want := `  <way id="10">
    <bounds minlat="51.0000000" minlon="7.0000000" maxlat="51.5000000" maxlon="7.5000000"/>
    <nd ref="1" lat="51.2500000" lon="7.0000000"/>
    <nd ref="2" lat="51.0000000" lon="7.5000000"/>
    <nd ref="3" lat="51.5000000" lon="7.2500000"/>
    <tag k="highway" v="track"/>
  </way>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestOutGeomOnARelationEndToEnd reaches the two member forms a relation's
// geometry can produce: a way member opens and holds one <nd> per position,
// and a node member carries lat/lon attributes.
func TestOutGeomOnARelationEndToEnd(t *testing.T) {
	got := runGeometryQL(t, `rel(20); out geom;`)
	want := `  <relation id="20">
    <bounds minlat="51.0000000" minlon="7.0000000" maxlat="51.5000000" maxlon="7.5000000"/>
    <member type="way" ref="10" role="outer">
      <nd lat="51.2500000" lon="7.0000000"/>
      <nd lat="51.0000000" lon="7.5000000"/>
      <nd lat="51.5000000" lon="7.2500000"/>
    </member>
    <member type="node" ref="1" role="label" lat="51.2500000" lon="7.0000000"/>
  </relation>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestOutBbEndToEnd is `out bb`: a box and nothing else, so the <nd> elements
// keep their references and gain no coordinates.
func TestOutBbEndToEnd(t *testing.T) {
	got := runGeometryQL(t, `way(10); out bb;`)
	want := `  <way id="10">
    <bounds minlat="51.0000000" minlon="7.0000000" maxlat="51.5000000" maxlon="7.5000000"/>
    <nd ref="1"/>
    <nd ref="2"/>
    <nd ref="3"/>
    <tag k="highway" v="track"/>
  </way>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestOutCenterEndToEnd is `out center`: print_bounds falls through to its
// second branch, because CENTER is set and BOUNDS is not.
func TestOutCenterEndToEnd(t *testing.T) {
	got := runGeometryQL(t, `way(10); out center;`)
	want := `  <way id="10">
    <center lat="51.2500000" lon="7.2500000"/>
    <nd ref="1"/>
    <nd ref="2"/>
    <nd ref="3"/>
    <tag k="highway" v="track"/>
  </way>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestGeometryModifiersLeaveANodeAlone pins that a node needs neither
// <bounds> nor <center>: print_node does not call print_bounds, because the
// node's own lat/lon attributes already carry both answers.
func TestGeometryModifiersLeaveANodeAlone(t *testing.T) {
	for _, modifier := range []string{"", "geom", "bb", "center"} {
		got := runGeometryQL(t, `node(1); out `+modifier+`;`)
		want := "  <node id=\"1\" lat=\"51.2500000\" lon=\"7.0000000\"/>\n"
		if got != want {
			t.Errorf("out %s: got %q, want %q", modifier, got, want)
		}
	}
}

// TestOutWithoutAGeometryModifierIsUnchanged pins that Phase 16a left the
// ordinary output alone.
func TestOutWithoutAGeometryModifierIsUnchanged(t *testing.T) {
	got := runGeometryQL(t, `way(10); out;`)
	want := `  <way id="10">
    <nd ref="1"/>
    <nd ref="2"/>
    <nd ref="3"/>
    <tag k="highway" v="track"/>
  </way>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestOutGeomWithABboxClipsTheGeometry pins `out geom (s,w,n,e)`, which is
// not an output filter: the way is still printed whole, and only the
// positions the box cannot see lose their coordinates.
//
// Only node 3 is inside the box. Node 2 is its neighbour and keeps its
// coordinates so that the segment crossing the box's edge still has both
// ends; node 1 is two steps away and loses them. The <bounds> is then
// computed from what survived, not from the whole way.
func TestOutGeomWithABboxClipsTheGeometry(t *testing.T) {
	got := runGeometryQL(t, `way(10); out geom(51.4,7.2,51.6,7.3);`)
	want := `  <way id="10">
    <bounds minlat="51.0000000" minlon="7.2500000" maxlat="51.5000000" maxlon="7.5000000"/>
    <nd ref="1"/>
    <nd ref="2" lat="51.0000000" lon="7.5000000"/>
    <nd ref="3" lat="51.5000000" lon="7.2500000"/>
    <tag k="highway" v="track"/>
  </way>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
