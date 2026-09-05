package main

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store/pbf"
)

func TestManifestCoversRelationDownwardRecursionAndDataParameter(t *testing.T) {
	m, err := readManifest("nz-manifest.json")
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	if m.Data.PathParameter != "data" {
		t.Fatalf("PBF path parameter = %q, want data", m.Data.PathParameter)
	}
	hasRelationDownward := false
	hasWayCenter := false
	hasWayBounds := false
	for _, q := range m.Cases {
		switch q.Name {
		case "downward-recurse-relation":
			hasRelationDownward = true
		case "around":
			hasWayCenter = strings.Contains(q.Query, "way(") && strings.Contains(q.Query, "out center")
		case "way-output-bounds":
			hasWayBounds = strings.Contains(q.Query, "way(") && strings.Contains(q.Query, "out bb")
		}
	}
	if !hasRelationDownward {
		t.Fatal("manifest has no relation downward-recursion case")
	}
	if !hasWayCenter || !hasWayBounds {
		t.Fatal("manifest does not exercise bounds and centers on ways")
	}
	for _, q := range m.Cases {
		if q.Name == "metadata" && !hasPath(q.KnownAbsencePaths, "/children/2/attrs/|uid") {
			t.Fatal("metadata allowlist does not name the node after note and meta")
		}
		if q.Name == "node-tag-bbox-json" && !hasPath(q.KnownAbsencePaths, "/osm3s/timestamp_areas_base") {
			t.Fatal("JSON areas allowlist has the wrong normalized path")
		}
	}
}

func hasPath(paths []string, want string) bool {
	for _, path := range paths {
		if path == want {
			return true
		}
	}
	return false
}

func TestKnownAbsenceRulesKeepPathsNarrowExceptNamedProbes(t *testing.T) {
	pathRule := queryCase{KnownAbsencePaths: []string{"/elements/0/uid"}}
	if !allowedKnownAbsence(pathRule, "/elements/0/uid") {
		t.Fatal("exact path rule was not accepted")
	}
	if allowedKnownAbsence(pathRule, "/elements/0/changeset") {
		t.Fatal("path rule accepted a different path")
	}
	probe := queryCase{KnownAbsenceProbe: true, KnownAbsenceResultPath: "/elements/0"}
	if !allowedKnownAbsence(probe, "/elements/0/version") {
		t.Fatal("named result-level probe was not accepted")
	}
	if allowedKnownAbsence(probe, "/elements/1/id") || allowedKnownAbsence(probe, "/status") || allowedKnownAbsence(probe, "/content-type") {
		t.Fatal("named probe accepted a difference outside its result")
	}
}

func TestCompareCaseChecksPastApprovedDifference(t *testing.T) {
	q := queryCase{Format: "json", KnownAbsencePaths: []string{"/elements/0/uid"}}
	a := response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"elements":[{"id":1,"name":"local"}]}`)}
	b := response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"elements":[{"id":1,"name":"public","uid":2}]}`)}
	d, approved := compareCase(q, a, b)
	if approved || d == nil || d.Path != "/elements/0/name" {
		t.Fatalf("compareCase = (%#v, %t), want unapproved name difference", d, approved)
	}

	b.Body = []byte(`{"elements":[{"id":1,"name":"local","uid":2}]}`)
	d, approved = compareCase(q, a, b)
	if !approved || d == nil || d.Path != "/elements/0/uid" {
		t.Fatalf("compareCase = (%#v, %t), want approved uid difference", d, approved)
	}
}

func TestNamedProbeDoesNotApproveProtocolDifference(t *testing.T) {
	q := queryCase{Format: "json", KnownAbsenceProbe: true, KnownAbsenceResultPath: "/elements/0"}
	d, approved := compareCase(q,
		response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"elements":[]}`)},
		response{Status: http.StatusBadRequest, ContentType: "application/json", Body: []byte(`{"elements":[]}`)},
	)
	if approved || d == nil || d.Path != "/status" {
		t.Fatalf("compareCase = (%#v, %t), want unapproved status difference", d, approved)
	}
}

func TestXMLNormalizationRemovesOnlyDeclaredEnvelopeValue(t *testing.T) {
	q := queryCase{Format: "xml", VolatilePaths: []string{"/attrs/|generator"}}
	a := response{Status: http.StatusOK, ContentType: "application/osm3s+xml", Body: xmlDocument(t, "local", "base")}
	b := response{Status: http.StatusOK, ContentType: "application/osm3s+xml", Body: xmlDocument(t, "public", "base")}
	if d := compare(q, a, b); d != nil {
		t.Fatalf("declared XML envelope difference = %#v", d)
	}
	b.Body = xmlDocument(t, "public", "other")
	if d := compare(q, a, b); d == nil || d.Path != "/children/0/attrs/|osm_base" {
		t.Fatalf("XML difference = %#v, want /children/0/attrs/|osm_base", d)
	}
}

func TestOSMBaseReadsMetaEnvelope(t *testing.T) {
	base, ok := osmBase(xmlDocument(t, "local", "2026-08-27T20:21:06Z"))
	if !ok || base != "2026-08-27T20:21:06Z" {
		t.Fatalf("osm_base = (%q, %t)", base, ok)
	}
}

func xmlDocument(t *testing.T, generator, osmBase string) []byte {
	t.Helper()
	v := struct {
		XMLName   xml.Name `xml:"osm"`
		Generator string   `xml:"generator,attr"`
		Meta      struct {
			OSMBase string `xml:"osm_base,attr"`
		} `xml:"meta"`
	}{Generator: generator}
	v.Meta.OSMBase = osmBase
	b, err := xml.Marshal(v)
	if err != nil {
		t.Fatalf("marshaling XML fixture: %v", err)
	}
	return b
}

func TestCompareRejectsUnexpectedSelectedContentType(t *testing.T) {
	q := queryCase{Format: "xml"}
	d := compare(q,
		response{Status: http.StatusOK, ContentType: "text/plain", Body: xmlDocument(t, "one", "base")},
		response{Status: http.StatusOK, ContentType: "text/plain", Body: xmlDocument(t, "one", "base")},
	)
	if d == nil || d.Path != "/content-type" {
		t.Fatalf("content type difference = %#v", d)
	}
}

func TestNamedProbeDoesNotApproveEnvelopeDifference(t *testing.T) {
	q := queryCase{Format: "json", KnownAbsenceProbe: true, KnownAbsenceResultPath: "/elements/0"}
	d, approved := compareCase(q,
		response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"generator":"local","elements":[{"id":1}]}`)},
		response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"generator":"public","elements":[{"id":1}]}`)},
	)
	if approved || d == nil || d.Path != "/generator" {
		t.Fatalf("compareCase = (%#v, %t), want unapproved envelope difference", d, approved)
	}
}

func TestCompareReportsStructuralPath(t *testing.T) {
	q := queryCase{Format: "json"}
	d := compare(q,
		response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"elements":[{"id":1,"tags":{"name":"local"}}]}`)},
		response{Status: http.StatusOK, ContentType: "application/json", Body: []byte(`{"elements":[{"id":1,"tags":{"name":"public"}}]}`)},
	)
	if d == nil || d.Path != "/elements/0/tags/name" {
		t.Fatalf("difference = %#v, want path /elements/0/tags/name", d)
	}
	if d.LocalContext == "" || d.PublicContext == "" {
		t.Fatalf("difference has no nearby array context: %#v", d)
	}
}

func TestManifestQueriesPrepareWithTheirExactText(t *testing.T) {
	m, err := readManifest("nz-manifest.json")
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	for _, q := range m.Cases {
		if q.Language == "ql" {
			p := engine.PrepareQL(q.Query)
			if got := p.Errors().ParseErrors(); len(got) != 0 {
				t.Errorf("case %q has parse errors: %v", q.Name, got)
			}
			if p.Errors().HasStaticError() {
				t.Errorf("case %q has a static error", q.Name)
			}
			if got := p.OutputFormat().Name(); got != q.Format {
				t.Errorf("case %q format = %q, want %q", q.Name, got, q.Format)
			}
		} else {
			p := engine.PrepareXML(q.Query)
			if got := p.Errors().ParseErrors(); len(got) != 0 {
				t.Errorf("case %q has parse errors: %v", q.Name, got)
			}
			if p.Errors().HasStaticError() {
				t.Errorf("case %q has a static error", q.Name)
			}
			if got := p.OutputFormat().Name(); got != q.Format {
				t.Errorf("case %q format = %q, want %q", q.Name, got, q.Format)
			}
		}
	}
}

func TestManifestRequiresQuotedPinnedDateOnEveryCase(t *testing.T) {
	q := queryCase{Language: "ql", Query: "[date:2026-08-27T20:21:06Z][out:xml];node(1);out;"}
	if hasPinnedDate(q, "2026-08-27T20:21:06Z") {
		t.Fatal("QL query with an unquoted pinned date was accepted")
	}
	q.Query = `[date:"2026-08-27T20:21:06Z"][out:xml];node(1);out;`
	if !hasPinnedDate(q, "2026-08-27T20:21:06Z") {
		t.Fatal("QL query with a quoted pinned date was rejected")
	}
	q = queryCase{Language: "xml", Query: `<osm-script date="2026-08-27T20:21:06Z"/>`}
	if !hasPinnedDate(q, "2026-08-27T20:21:06Z") {
		t.Fatal("XML query with its pinned date was rejected")
	}
}

func TestMalformedPublicSentinelIsInfrastructureFailure(t *testing.T) {
	if got := sentinelResponseClass("public"); got != infrastructureFailure {
		t.Fatalf("public sentinel class = %s, want %s", got, infrastructureFailure)
	}
	if got := sentinelResponseClass("local"); got != dataMismatch {
		t.Fatalf("local sentinel class = %s, want %s", got, dataMismatch)
	}
}

func TestBoundaryMustMatchPBFHeaderExactly(t *testing.T) {
	m := manifest{}
	m.Data.Boundary = "-42,174,-40,176"
	header := pbf.HeaderInfo{BBox: &pbf.HeaderBBox{South: -42_000_000_000, West: 174_000_000_000, North: -40_000_000_000, East: 176_000_000_000}}
	if err := verifyBoundary(header, m); err != nil {
		t.Fatalf("matching header boundary: %v", err)
	}
	header.BBox.East++
	if err := verifyBoundary(header, m); err == nil {
		t.Fatal("different header boundary was accepted")
	}
	if _, err := parseBoundary("1,2,1,3"); err == nil {
		t.Fatal("flat non-empty boundary was accepted")
	}
}

func TestXMLNormalizationRejectsExtraTopLevelNodes(t *testing.T) {
	_, err := normal([]byte("<osm/><extra/>"), "xml", nil)
	if err == nil || !strings.Contains(err.Error(), "multiple root") {
		t.Fatalf("multiple XML roots error = %v", err)
	}
	_, err = normal([]byte("<!-- changed --><osm/>"), "xml", nil)
	if err == nil || !strings.Contains(err.Error(), "top-level comment") {
		t.Fatalf("top-level XML comment error = %v", err)
	}
}

func TestRunStopsBeforeNetworkWhenPBFIdentityFails(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls++
	}))
	defer s.Close()
	class, err := run(config{
		data:      filepath.Join(t.TempDir(), "missing.osm.pbf"),
		localURL:  s.URL,
		publicURL: s.URL,
		manifest:  "nz-manifest.json",
		artifacts: t.TempDir(),
		timeout:   time.Second,
	})
	if err == nil || class != dataMismatch {
		t.Fatalf("run = (%q, %v), want DATA_MISMATCH", class, err)
	}
	if calls != 0 {
		t.Fatalf("preflight made %d network calls", calls)
	}
}
