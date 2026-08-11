package engine_test

import (
	"errors"
	"strings"
	"testing"

	"overpass-go/datatypes"
	"overpass-go/engine"
	"overpass-go/resource"
	"overpass-go/store"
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
