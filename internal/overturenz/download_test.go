package overturenz

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/peterstace/simplefeatures/geom"
)

type transport func(*http.Request) (*http.Response, error)

func (rt transport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func parquetData[T any](t *testing.T, rows []T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := parquet.Write(&buf, rows, parquet.MaxRowsPerRowGroup(1)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type feature struct {
	ID       string `parquet:"id"`
	Country  string `parquet:"country"`
	Subtype  string `parquet:"subtype"`
	Geometry []byte `parquet:"geometry"`
	BBox     box    `parquet:"bbox"`
}

func sample(t *testing.T, id, wkt string) feature {
	t.Helper()
	g, err := geom.UnmarshalWKT(wkt)
	if err != nil {
		t.Fatal(err)
	}
	lo, hi, _ := g.Envelope().MinMaxXYs()
	return feature{id, "NZ", "country", g.AsBinary(), box{lo.X, lo.Y, hi.X, hi.Y}}
}

func TestDownload(t *testing.T) {
	const rel = "2026-11-18.0"
	data := map[string][]byte{catalog + "catalog.json": []byte(`{"latest":"` + rel + `"}`)}
	var index []asset
	for _, typ := range types {
		rows := []feature{
			sample(t, "outside", "POINT(0 0)"),
			sample(t, "near", "POINT(172.63 -43.52)"),
			sample(t, "west", "POINT(-176 -44)"),
			sample(t, "crossing", "LINESTRING(171 -43.52,174 -43.52)"),
			sample(t, "miss", "POINT(172.05 -43.05)"),
		}
		if typ.kind == "division_area" {
			rows = []feature{
				sample(t, "land", "POLYGON((172 -44,173 -44,173 -43,172 -44))"),
				sample(t, "sea", "MULTIPOLYGON(((172 -44,173 -44,173 -43,172 -44)),((-177 -45,-175 -45,-175 -43,-177 -43,-177 -45)))"),
			}
		}
		a := asset{Collection: typ.kind, BBox: box{-180, -90, 180, 90}}
		url := bucket + rel + "/theme=" + typ.theme + "/type=" + typ.kind + "/test.parquet"
		data[url] = parquetData(t, rows)
		a.Assets.AWS.URL = url
		a.Assets.AWS.Size = int64(len(data[url]))
		index = append(index, a)
	}
	data[catalog+rel+"/collections.parquet"] = parquetData(t, index)
	old := client
	t.Cleanup(func() { client = old })
	missing := index[1].Assets.AWS.URL
	client = &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		url := req.URL.String()
		w := httptest.NewRecorder()
		if url == missing {
			w.WriteHeader(404)
		} else if b, ok := data[url]; ok {
			if req.Header.Get("Range") == "" {
				w.Write(b)
			} else {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(b)-1, len(b)))
				w.WriteHeader(206)
				w.Write(b)
			}
		} else {
			t.Fatalf("unexpected URL %s", url)
		}
		return w.Result(), nil
	})}
	release, err := Release("latest")
	if err != nil || release != rel {
		t.Fatal(release, err)
	}
	dir := t.TempDir()
	if err := Download(dir, release); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected failed download, got %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "address.geojsonseq" {
		t.Fatal(entries)
	}
	missing = index[0].Assets.AWS.URL
	if err := Download(dir, release); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, "place.geojsonseq"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for _, id := range []string{"near", "west", "crossing"} {
		var got struct {
			ID         string
			Properties record
			Geometry   geom.Geometry
		}
		if err := dec.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.ID != id || got.Properties["theme"] != "places" || got.Properties["type"] != "place" {
			t.Fatal(got)
		}
		if id == "crossing" && got.Geometry.AsText() != "LINESTRING(171 -43.52,174 -43.52)" {
			t.Fatal(got.Geometry)
		}
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		t.Fatal("extra feature", err)
	}
	f.Close()
	Clean(dir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestProperties(t *testing.T) {
	name := []byte("Ōtautahi")
	r := record{"names": record{"common": record{"mi": &name, "en": []byte("Christchurch")}}}
	normalizeProperties(r)
	b, err := json.Marshal(r)
	if err != nil || string(b) != `{"names":{"common":[["en","Christchurch"],["mi","Ōtautahi"]]}}` {
		t.Fatal(string(b), err)
	}
	if _, err := Release("../bad"); err == nil {
		t.Fatal("accepted invalid release")
	}
}
