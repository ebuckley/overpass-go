// Command overpass-diff is the manual live compatibility gate. It compares a
// frozen local extract through a separately running server with a public
// Overpass interpreter. It never runs as part of the Go test suite.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store/pbf"
)

type manifest struct {
	Name string `json:"name"`
	Data struct {
		PathParameter string `json:"path_parameter"`
		Bytes         int64  `json:"bytes"`
		SHA256        string `json:"sha256"`
		OSMBase       string `json:"osm_base"`
		Boundary      string `json:"boundary"`
	} `json:"data"`
	Sentinels []sentinel  `json:"sentinels"`
	Cases     []queryCase `json:"cases"`
}
type sentinel struct {
	Type    string       `json:"type"`
	ID      uint64       `json:"id"`
	Parents []elementRef `json:"parents"`
}
type elementRef struct {
	Type string `json:"type"`
	ID   uint64 `json:"id"`
}
type queryCase struct {
	Name                   string   `json:"name"`
	Query                  string   `json:"query"`
	Language               string   `json:"language"`
	Format                 string   `json:"format"`
	Comparison             string   `json:"comparison"`
	Labels                 []string `json:"labels"`
	VolatilePaths          []string `json:"volatile_paths"`
	KnownAbsencePaths      []string `json:"known_absence_paths"`
	KnownAbsenceProbe      bool     `json:"known_absence_probe"`
	KnownAbsenceResultPath string   `json:"known_absence_result_path"`
}
type resultClass string

const (
	dataMismatch             resultClass = "DATA_MISMATCH"
	infrastructureFailure    resultClass = "INFRASTRUCTURE_FAILURE"
	implementationDifference resultClass = "IMPLEMENTATION_DIFFERENCE"
	knownAbsence             resultClass = "KNOWN_ABSENCE"
)

type response struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        []byte `json:"-"`
	Endpoint    string `json:"endpoint"`
	Err         string `json:"error,omitempty"`
}
type difference struct {
	Path          string `json:"path"`
	Local         string `json:"local"`
	Public        string `json:"public"`
	LocalContext  string `json:"local_context,omitempty"`
	PublicContext string `json:"public_context,omitempty"`
}
type config struct {
	data, localURL, publicURL, manifest, artifacts string
	timeout                                        time.Duration
}

func main() {
	c := config{manifest: "cmd/overpass-diff/nz-manifest.json", artifacts: "overpass-diff-artifacts", timeout: 45 * time.Second}
	flag.StringVar(&c.data, "data", "", "frozen New Zealand PBF file (required)")
	flag.StringVar(&c.localURL, "local-url", "", "local interpreter URL (required)")
	flag.StringVar(&c.publicURL, "public-url", "", "public interpreter URL (required)")
	flag.StringVar(&c.manifest, "manifest", c.manifest, "frozen data and query manifest")
	flag.StringVar(&c.artifacts, "artifacts", c.artifacts, "failure artifact directory")
	flag.DurationVar(&c.timeout, "timeout", c.timeout, "HTTP request timeout")
	flag.Parse()
	if flag.NArg() != 0 || c.data == "" || c.localURL == "" || c.publicURL == "" {
		fmt.Fprintln(os.Stderr, "overpass-diff: -data, -local-url, and -public-url are required")
		os.Exit(2)
	}
	class, err := run(c)
	if err != nil {
		fmt.Fprintf(os.Stderr, "overpass-diff: %s: %v\n", class, err)
		os.Exit(1)
	}
}
func run(c config) (resultClass, error) {
	m, err := readManifest(c.manifest)
	if err != nil {
		return fail(c, queryCase{Name: "manifest"}, dataMismatch, response{}, response{}, &difference{Path: "/manifest", Local: err.Error()})
	}
	if err = preflightFile(c.data, m); err != nil {
		return fail(c, queryCase{Name: "pbf-identity"}, dataMismatch, response{}, response{}, &difference{Path: "/pbf", Local: err.Error()})
	}
	client := &http.Client{Timeout: c.timeout}
	local, err := request(client, c.localURL, "[out:xml];node(0);out;", "ql")
	if err != nil {
		return fail(c, queryCase{Name: "local-osm-base"}, infrastructureFailure, local, response{}, &difference{Path: "/request", Local: err.Error()})
	}
	if serviceFailure(local) {
		return fail(c, queryCase{Name: "local-osm-base"}, infrastructureFailure, local, response{}, &difference{Path: "/status", Local: fmt.Sprint(local.Status)})
	}
	if base, ok := osmBase(local.Body); !ok || base != m.Data.OSMBase {
		return fail(c, queryCase{Name: "local-osm-base"}, dataMismatch, local, response{}, &difference{Path: "/osm/meta/@osm_base", Local: base, Public: m.Data.OSMBase})
	}
	if x := verifySentinels(client, c, m); x != nil {
		return fail(c, queryCase{Name: "sentinel-preflight"}, x.class, response{}, response{}, &difference{Path: "/sentinel", Local: x.err.Error()})
	}
	for _, q := range m.Cases {
		a, e := request(client, c.localURL, q.Query, q.Language)
		if e != nil {
			return fail(c, q, infrastructureFailure, a, response{}, &difference{Path: "/request", Local: e.Error()})
		}
		b, e := request(client, c.publicURL, q.Query, q.Language)
		if e != nil {
			return fail(c, q, infrastructureFailure, a, b, &difference{Path: "/request", Public: e.Error()})
		}
		// A public service failure is not evidence about the local engine. A
		// local status remains in the strict comparison, where it is an
		// implementation difference from a comparable public response.
		if serviceFailure(b) {
			return fail(c, q, infrastructureFailure, a, b, &difference{Path: "/status", Local: fmt.Sprint(a.Status), Public: fmt.Sprint(b.Status)})
		}
		d, approved := compareCase(q, a, b)
		if d == nil {
			continue
		}
		if d.Path == "/public" {
			return fail(c, q, infrastructureFailure, a, b, d)
		}
		if d.Path == "/local" {
			return fail(c, q, implementationDifference, a, b, d)
		}
		if approved {
			if e := writeArtifact(c.artifacts, q, knownAbsence, a, b, d); e != nil {
				return infrastructureFailure, e
			}
			fmt.Fprintf(os.Stderr, "overpass-diff: %s: %s differs at %s\n", knownAbsence, q.Name, d.Path)
			continue
		}
		return fail(c, q, implementationDifference, a, b, d)
	}
	return "", nil
}
func fail(c config, q queryCase, class resultClass, a, b response, d *difference) (resultClass, error) {
	if e := writeArtifact(c.artifacts, q, class, a, b, d); e != nil {
		return infrastructureFailure, e
	}
	return class, fmt.Errorf("%s differs at %s: local %s; public %s", q.Name, d.Path, d.Local, d.Public)
}
func serviceFailure(r response) bool {
	return r.Status == http.StatusTooManyRequests || r.Status >= http.StatusInternalServerError
}
func readManifest(path string) (manifest, error) {
	var m manifest
	b, e := os.ReadFile(path)
	if e != nil {
		return m, e
	}
	if e = json.Unmarshal(b, &m); e != nil {
		return m, e
	}
	if m.Data.PathParameter != "data" || m.Data.Bytes <= 0 || len(m.Data.SHA256) != 64 || strings.Trim(m.Data.SHA256, "0") == "" || m.Data.OSMBase == "" || m.Data.Boundary == "" {
		return m, errors.New("manifest has no concrete frozen-data identity")
	}
	if len(m.Sentinels) < 3 || len(m.Cases) == 0 {
		return m, errors.New("manifest is incomplete")
	}
	types := map[string]bool{}
	for _, s := range m.Sentinels {
		if !validType(s.Type) || s.ID == 0 {
			return m, fmt.Errorf("invalid sentinel %s/%d", s.Type, s.ID)
		}
		for _, p := range s.Parents {
			if !validType(p.Type) || p.ID == 0 {
				return m, fmt.Errorf("invalid parent sentinel %s/%d", p.Type, p.ID)
			}
		}
		types[s.Type] = true
	}
	if len(types) != 3 {
		return m, errors.New("manifest needs node, way, and relation sentinels")
	}
	for _, q := range m.Cases {
		if q.Name == "" || q.Query == "" || (q.Language != "ql" && q.Language != "xml") || (q.Format != "xml" && q.Format != "json") {
			return m, fmt.Errorf("invalid case %q", q.Name)
		}
		for _, p := range append(append([]string{}, q.VolatilePaths...), q.KnownAbsencePaths...) {
			if !strings.HasPrefix(p, "/") || p == "/" {
				return m, fmt.Errorf("case %q has invalid structural path %q", q.Name, p)
			}
		}
		if q.Comparison != "strict" {
			return m, fmt.Errorf("case %q has unsupported comparison mode %q", q.Name, q.Comparison)
		}
		if !hasPinnedDate(q, m.Data.OSMBase) {
			return m, fmt.Errorf("case %q does not use frozen osm_base %q", q.Name, m.Data.OSMBase)
		}
		if q.KnownAbsenceProbe && (len(q.KnownAbsencePaths) != 0 || !validResultPath(q)) {
			return m, fmt.Errorf("known-absence probe %q needs one result path and no path rules", q.Name)
		}
		if !q.KnownAbsenceProbe && q.KnownAbsenceResultPath != "" {
			return m, fmt.Errorf("ordinary case %q has a known-absence result path", q.Name)
		}
	}
	return m, nil
}
func validType(t string) bool { return t == "node" || t == "way" || t == "relation" }

// validResultPath permits one exact result subtree for a named probe. It does
// not permit an envelope or protocol difference to become a known absence.
func validResultPath(q queryCase) bool {
	if q.Format == "json" {
		return strings.HasPrefix(q.KnownAbsenceResultPath, "/elements/")
	}
	// XML output has note and meta envelope children before result elements.
	return strings.HasPrefix(q.KnownAbsenceResultPath, "/children/2")
}

// hasPinnedDate makes the date part of every manifest query's frozen-data
// identity. The comparison does not silently use current public data.
func hasPinnedDate(q queryCase, osmBase string) bool {
	if q.Language == "xml" {
		return strings.Contains(q.Query, `date="`+osmBase+`"`)
	}
	return strings.Contains(q.Query, `[date:"`+osmBase+`"]`)
}

func preflightFile(path string, m manifest) error {
	info, e := os.Stat(path)
	if e != nil {
		return e
	}
	if info.Size() != m.Data.Bytes {
		return fmt.Errorf("PBF size %d, want %d", info.Size(), m.Data.Bytes)
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return e
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.Data.SHA256) {
		return errors.New("PBF SHA-256 differs from manifest")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return e
	}
	header, e := pbf.ReadHeader(f)
	if e != nil {
		return e
	}
	if header.OSMBase != m.Data.OSMBase {
		return fmt.Errorf("PBF osm_base %q, want %q", header.OSMBase, m.Data.OSMBase)
	}
	if e = verifyBoundary(header, m); e != nil {
		return e
	}
	return nil
}

type boundary struct{ south, west, north, east float64 }

// parseBoundary accepts the manifest's south,west,north,east form. The
// boundary identifies the frozen extract, so it must agree with its sentinels.
func parseBoundary(text string) (boundary, error) {
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return boundary{}, errors.New("boundary must be south,west,north,east")
	}
	var b boundary
	values := []*float64{&b.south, &b.west, &b.north, &b.east}
	for i, part := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return boundary{}, fmt.Errorf("invalid boundary: %w", err)
		}
		*values[i] = v
	}
	if b.south < -90 || b.north > 90 || b.south >= b.north || b.west < -180 || b.west > 180 || b.east < -180 || b.east > 180 {
		return boundary{}, errors.New("invalid boundary extent")
	}
	return b, nil
}
func (b boundary) contains(lat, lon float64) bool {
	if lat < b.south || lat > b.north {
		return false
	}
	if b.west <= b.east {
		return lon >= b.west && lon <= b.east
	}
	return lon >= b.west || lon <= b.east
}

// verifyBoundary binds the manifest boundary to the PBF HeaderBBox. A
// sentinel inside two different boxes cannot prove that the extract identity
// is the same, so this checks all four exact nanodegree values.
func verifyBoundary(header pbf.HeaderInfo, m manifest) error {
	b, err := parseBoundary(m.Data.Boundary)
	if err != nil {
		return err
	}
	if header.BBox == nil {
		return errors.New("PBF header has no boundary bbox")
	}
	want := pbf.HeaderBBox{
		South: nanodegrees(b.south),
		West:  nanodegrees(b.west),
		North: nanodegrees(b.north),
		East:  nanodegrees(b.east),
	}
	if *header.BBox != want {
		return fmt.Errorf("PBF header boundary %#v, want %#v", *header.BBox, want)
	}
	return nil
}

func nanodegrees(v float64) int64 { return int64(math.Round(v * 1_000_000_000)) }
func request(c *http.Client, endpoint, query, language string) (response, error) {
	r, e := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(query))
	if e != nil {
		return response{Endpoint: endpoint, Err: e.Error()}, e
	}
	if language == "xml" {
		r.Header.Set("Content-Type", "application/osm3s+xml")
	} else {
		r.Header.Set("Content-Type", "text/plain")
	}
	x, e := c.Do(r)
	if e != nil {
		return response{Endpoint: endpoint, Err: e.Error()}, e
	}
	defer x.Body.Close()
	b, e := io.ReadAll(x.Body)
	if e != nil {
		return response{Status: x.StatusCode, Endpoint: endpoint, Err: e.Error()}, e
	}
	return response{Status: x.StatusCode, ContentType: strings.TrimSpace(strings.Split(x.Header.Get("Content-Type"), ";")[0]), Body: b, Endpoint: endpoint}, nil
}
func osmBase(b []byte) (string, bool) {
	x, err := parseXML(b)
	if err != nil {
		return "", false
	}
	var find func(xmlValue) (string, bool)
	find = func(v xmlValue) (string, bool) {
		if v.Kind == "element" && v.Local == "meta" {
			base := attr(v, "", "osm_base")
			return base, base != ""
		}
		for _, child := range v.Children {
			if base, ok := find(child); ok {
				return base, true
			}
		}
		return "", false
	}
	return find(x)
}

type classifiedError struct {
	class resultClass
	err   error
}

func verifySentinels(client *http.Client, c config, m manifest) *classifiedError {
	want := map[string]map[uint64]bool{"node": {}, "way": {}, "relation": {}}
	for _, s := range m.Sentinels {
		want[s.Type][s.ID] = true
		for _, p := range s.Parents {
			want[p.Type][p.ID] = true
		}
	}
	f, e := os.Open(c.data)
	if e != nil {
		return &classifiedError{dataMismatch, e}
	}
	defer f.Close()
	sink := &sentinelSink{want: want, items: map[string]map[uint64]any{"node": {}, "way": {}, "relation": {}}}
	if _, e = pbf.Read(f, sink); e != nil {
		return &classifiedError{dataMismatch, e}
	}
	for _, s := range m.Sentinels {
		if sink.items[s.Type][s.ID] == nil {
			return &classifiedError{dataMismatch, fmt.Errorf("PBF sentinel %s/%d is absent", s.Type, s.ID)}
		}
		for _, p := range s.Parents {
			if sink.items[p.Type][p.ID] == nil || !isParent(sink.items[s.Type][s.ID], p, sink.items[p.Type][p.ID]) {
				return &classifiedError{dataMismatch, fmt.Errorf("parent closure for %s/%d is incomplete", s.Type, s.ID)}
			}
		}
	}
	for typ, byID := range sink.items {
		for id, source := range byID {
			q := fmt.Sprintf(`[date:"%s"][out:xml];%s(%d);out meta;`, m.Data.OSMBase, typ, id)
			want := elementValue(source)
			for _, server := range []struct{ name, url string }{{"local", c.localURL}, {"public", c.publicURL}} {
				got, e := request(client, server.url, q, "ql")
				if e != nil {
					return &classifiedError{infrastructureFailure, fmt.Errorf("%s sentinel: %w", server.name, e)}
				}
				if serviceFailure(got) {
					return &classifiedError{infrastructureFailure, fmt.Errorf("%s sentinel status %d", server.name, got.Status)}
				}
				actual, e := oneElement(got.Body, typ, id)
				if e != nil {
					return &classifiedError{sentinelResponseClass(server.name), fmt.Errorf("%s sentinel %s/%d: %w", server.name, typ, id, e)}
				}
				if d := diffValue("/sentinel", want, actual); d != nil {
					return &classifiedError{dataMismatch, fmt.Errorf("%s sentinel %s/%d differs at %s", server.name, typ, id, d.Path)}
				}
			}
		}
	}
	return nil
}

// sentinelResponseClass keeps public malformed replies separate from local
// frozen-data identity errors. A public reply cannot prove a data mismatch.
func sentinelResponseClass(server string) resultClass {
	if server == "public" {
		return infrastructureFailure
	}
	return dataMismatch
}

type sentinelSink struct {
	want  map[string]map[uint64]bool
	items map[string]map[uint64]any
}

func (s *sentinelSink) PutNode(v datatypes.NodeSkeleton) {
	if s.want["node"][uint64(v.ID)] {
		s.items["node"][uint64(v.ID)] = v
	}
}
func (s *sentinelSink) PutWay(v datatypes.WaySkeleton) {
	if s.want["way"][uint64(v.ID)] {
		s.items["way"][uint64(v.ID)] = v
	}
}
func (s *sentinelSink) PutRelation(v datatypes.RelationSkeleton) {
	if s.want["relation"][uint64(v.ID)] {
		s.items["relation"][uint64(v.ID)] = v
	}
}
func isParent(child any, _ elementRef, parent any) bool {
	switch x := parent.(type) {
	case datatypes.WaySkeleton:
		n, ok := child.(datatypes.NodeSkeleton)
		if ok {
			for _, id := range x.NodeRefs {
				if id == n.ID {
					return true
				}
			}
		}
	case datatypes.RelationSkeleton:
		var typ string
		var id datatypes.ObjectID
		switch y := child.(type) {
		case datatypes.NodeSkeleton:
			typ, id = "node", y.ID
		case datatypes.WaySkeleton:
			typ, id = "way", y.ID
		case datatypes.RelationSkeleton:
			typ, id = "relation", y.ID
		}
		for _, m := range x.Members {
			if m.Type == typ && m.Ref == id {
				return true
			}
		}
	}
	return false
}
