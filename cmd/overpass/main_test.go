package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

const commandFixtureXML = `<osm><meta osm_base="2026-08-27T20:21:06Z"/>` +
	`<node id="1" lat="-41.29" lon="174.77"><tag k="amenity" v="cafe"/></node>` +
	`<way id="2"><nd ref="1"/></way>` +
	`<relation id="3"><member type="way" ref="2" role=""/></relation></osm>`

func TestIndexStreamsXMLSnapshotAndPBF(t *testing.T) {
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "extract.anything")
	if err := os.WriteFile(xmlPath, []byte(commandFixtureXML), 0o644); err != nil {
		t.Fatal(err)
	}

	txn, err := store.LoadOSMXML(strings.NewReader(commandFixtureXML))
	if err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(dir, "extract.snapshot")
	var snapshot bytes.Buffer
	if err := store.Save(&snapshot, txn, "2026-08-27T20:21:06Z"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapshotPath, snapshot.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	pbfPath := filepath.Join(dir, "extract.without-pbf-extension")
	if err := os.WriteFile(pbfPath, emptyPBF(), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		input     string
		wantNodes int
		wantWays  int
		wantRels  int
		wantBase  string
	}{
		{name: "XML", input: xmlPath, wantNodes: 1, wantWays: 1, wantRels: 1, wantBase: "2026-08-27T20:21:06Z"},
		{name: "snapshot", input: snapshotPath, wantNodes: 1, wantWays: 1, wantRels: 1, wantBase: "2026-08-27T20:21:06Z"},
		{name: "PBF by content", input: pbfPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			indexPath := filepath.Join(dir, tc.name+".db")
			if err := run(tc.input, "", "", indexPath, nil, "ql", "", false); err != nil {
				t.Fatal(err)
			}
			gotNodes, gotWays, gotRels := databaseCounts(t, indexPath)
			if gotNodes != tc.wantNodes || gotWays != tc.wantWays || gotRels != tc.wantRels {
				t.Fatalf("database counts = (%d, %d, %d), want (%d, %d, %d)",
					gotNodes, gotWays, gotRels, tc.wantNodes, tc.wantWays, tc.wantRels)
			}
			if got := databaseBase(t, indexPath); got != tc.wantBase {
				t.Fatalf("database osm_base = %q, want %q", got, tc.wantBase)
			}
		})
	}
}

func TestDatabaseIsQueriedByTheSameCommand(t *testing.T) {
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "extract.osm")
	indexPath := filepath.Join(dir, "extract.db")
	if err := os.WriteFile(xmlPath, []byte(commandFixtureXML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(xmlPath, "", "", indexPath, nil, "ql", "", false); err != nil {
		t.Fatal(err)
	}

	stdout := captureFile(t, &os.Stdout, func() {
		if err := run(indexPath, "", "", "", []string{`node[amenity=cafe]; out;`}, "ql", "", false); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(stdout, `<node id="1"`) {
		t.Fatalf("query output does not contain the indexed node: %q", stdout)
	}
}

func TestOverturePlacesIndexSupportsOverpassQL(t *testing.T) {
	dir := t.TempDir()
	input := dataInput{path: filepath.Join(dir, "places.geojsonseq"), format: "overture-places"}
	indexPath := filepath.Join(dir, "places.db")
	const places = `{"id":"christchurch-cafe","type":"Feature","geometry":{"type":"Point","coordinates":[172.635,-43.532]},"properties":{"names":{"primary":"Test Cafe"},"taxonomy":{"primary":"coffee_shop"}}}
{"id":"christchurch-shop","type":"Feature","geometry":{"type":"Point","coordinates":[172.635,-43.532]},"properties":{"type":"place","taxonomy":{"primary":"bookstore"}}}
{"id":"wellington-cafe","type":"Feature","geometry":{"type":"Point","coordinates":[174.77,-41.29]},"properties":{"type":"place","taxonomy":{"primary":"coffee_shop"}}}`
	if err := os.WriteFile(input.path, []byte(places), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runWithWriterOptions(input, "", "", indexPath, nil, "ql", "", false, boltstore.WriterOptions{}); err != nil {
		t.Fatal(err)
	}

	stdout := captureFile(t, &os.Stdout, func() {
		query := `[out:json];node(around:1000,-43.5320,172.6362)["overture:taxonomy"="coffee_shop"];out;`
		if err := run(indexPath, "", "", "", []string{query}, "ql", "", false); err != nil {
			t.Fatal(err)
		}
	})
	var result struct {
		Elements []struct {
			Type string            `json:"type"`
			Tags map[string]string `json:"tags"`
		} `json:"elements"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Elements) != 1 || result.Elements[0].Type != "node" ||
		result.Elements[0].Tags["overture:id"] != "christchurch-cafe" || result.Elements[0].Tags["name"] != "Test Cafe" {
		t.Fatalf("query returned unexpected places: %s", stdout)
	}
}

func TestVerboseIndexReportsCountsAndElapsedTime(t *testing.T) {
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "extract.osm")
	if err := os.WriteFile(xmlPath, []byte(commandFixtureXML), 0o644); err != nil {
		t.Fatal(err)
	}

	stderr := captureFile(t, &os.Stderr, func() {
		if err := run(xmlPath, "", "", filepath.Join(dir, "extract.db"), nil, "ql", "", true); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(stderr, "indexed 1 nodes, 1 ways, 1 relations in ") {
		t.Fatalf("verbose report = %q", stderr)
	}
}

func TestWriterOptionsParsesMemoryUnits(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int64
	}{
		{"", 0}, {"1B", 1}, {"2k", 2 << 10}, {"3KiB", 3 << 10}, {"4MB", 4 << 20}, {"5gib", 5 << 30},
	} {
		opts, err := writerOptions(tc.in, "runs")
		if err != nil || opts.SortMemoryBytes != tc.want || opts.TempDir != "runs" {
			t.Errorf("writerOptions(%q) = %+v, %v; want memory %d", tc.in, opts, err, tc.want)
		}
	}
	for _, in := range []string{"0", "-1M", "M", "1.5M", "1XB", "999999999999G"} {
		if _, err := writerOptions(in, ""); err == nil {
			t.Errorf("writerOptions(%q) accepted invalid memory", in)
		}
	}
}

func TestFailedIndexLeavesOldDatabase(t *testing.T) {
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "extract.db")
	old := store.NewMemTransaction()
	old.PutNode(datatypes.NodeSkeleton{ID: 99})
	if err := boltstore.Create(indexPath, old, "old"); err != nil {
		t.Fatal(err)
	}

	// The first node reaches the sink before the broken way makes the reader
	// fail. This pins a failure after writing has started, not before it.
	brokenPath := filepath.Join(dir, "broken.osm")
	broken := `<osm><node id="1" lat="0" lon="0"/><way id="2"><nd ref="1"></osm>`
	if err := os.WriteFile(brokenPath, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(brokenPath, "", "", indexPath, nil, "ql", "", false); err == nil {
		t.Fatal("failed ingest returned no error")
	}
	if err := runWithWriterOptions(dataInput{path: xmlPathForInvalidTemp(t, dir), format: "auto"}, "", "", indexPath, nil, "ql", "", false,
		boltstore.WriterOptions{SortMemoryBytes: 64, TempDir: "/dev/null"}); err == nil {
		t.Fatal("new index option failure returned no error")
	}

	db, err := boltstore.Open(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if _, ok := tx.NodeByID(99); !ok {
		t.Fatal("failed ingest replaced the old database")
	}
	if _, ok := tx.NodeByID(1); ok {
		t.Fatal("failed ingest exposed a partial new database")
	}
}

func xmlPathForInvalidTemp(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "valid.osm")
	if err := os.WriteFile(path, []byte(commandFixtureXML), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func databaseBase(t *testing.T, path string) string {
	t.Helper()
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return db.OSMBase()
}

func databaseCounts(t *testing.T, path string) (nodes, ways, relations int) {
	t.Helper()
	db, err := boltstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	for range tx.Nodes(store.All()) {
		nodes++
	}
	for range tx.Ways(store.All()) {
		ways++
	}
	for range tx.Relations(store.All()) {
		relations++
	}
	return nodes, ways, relations
}

func captureFile(t *testing.T, target **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := *target
	*target = w
	defer func() { *target = old }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	*target = old
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// emptyPBF is a valid OSM PBF file with one empty OSMHeader blob. Its name
// has no format suffix in the test, so only content detection can select it.
func emptyPBF() []byte {
	blob := []byte{0x0a, 0x00} // Blob.raw = empty HeaderBlock
	header := append([]byte{0x0a, 0x09}, []byte("OSMHeader")...)
	header = append(header, 0x18, byte(len(blob)))
	var framed [4]byte
	binary.BigEndian.PutUint32(framed[:], uint32(len(header)))
	out := append(framed[:], header...)
	return append(out, blob...)
}
