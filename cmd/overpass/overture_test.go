package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ebuckley/overpass-go/store/boltstore"
)

func TestOvertureDirectoryAndOSMBusRoutes(t *testing.T) {
	dir := t.TempDir()
	osm := filepath.Join(dir, "bus.osm")
	osmDB := filepath.Join(dir, "osm.db")
	const bus = `<osm><meta osm_base="2026-08-27T20:21:06Z"/>
<node id="1" lat="-43.53" lon="172.63"/><node id="2" lat="-43.531" lon="172.64"/>
<way id="10"><nd ref="1"/><nd ref="2"/></way>
<relation id="20"><member type="way" ref="10" role=""/><tag k="type" v="route"/><tag k="route" v="bus"/></relation>
</osm>`
	if err := os.WriteFile(osm, []byte(bus), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(osm, "", "", osmDB, nil, "ql", "", false); err != nil {
		t.Fatal(err)
	}
	const features = `{"id":"segment-id","type":"Feature","geometry":{"type":"LineString","coordinates":[[172.61,-43.52],[172.62,-43.51]]},"properties":{"type":"segment","subtype":"road","class":"residential"}}
{"id":"building-id","type":"Feature","geometry":{"type":"Polygon","coordinates":[[[172,-43],[174,-43],[174,-45],[172,-45],[172,-43]],[[172.2,-43.2],[172.8,-43.2],[172.8,-43.8],[172.2,-43.8],[172.2,-43.2]]]},"properties":{"type":"building"}}`
	if err := os.WriteFile(filepath.Join(dir, "features.geojsonseq"), []byte(features), 0o644); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(dir, "combined.db")
	input := dataInput{path: dir, format: "overture", overtureRelease: "2026-11-18.0", busRoutesFrom: osmDB}
	if err := runWithWriterOptions(input, "", "", indexPath, nil, "ql", "", false, boltstore.WriterOptions{}); err != nil {
		t.Fatal(err)
	}
	stdout := captureFile(t, &os.Stdout, func() {
		query := `[out:json];(way[highway=residential];nwr[building];rel[route=bus];);out geom;`
		if err := run(indexPath, "", "", "", []string{query}, "ql", "", false); err != nil {
			t.Fatal(err)
		}
	})
	var result struct {
		Meta struct {
			Timestamp   string `json:"timestamp_osm_base"`
			Attribution string `json:"copyright"`
		} `json:"osm3s"`
		Elements []struct {
			Type     string
			ID       uint64
			Tags     map[string]string
			Geometry []json.RawMessage
			Members  []struct {
				Role     string
				Ref      uint64
				Geometry []json.RawMessage
			}
		}
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if result.Meta.Timestamp != "2026-08-27T20:21:06Z" || result.Meta.Attribution != input.attribution() || len(result.Elements) != 3 {
		t.Fatalf("unexpected result: %s", stdout)
	}
	road, route, building := result.Elements[0], result.Elements[1], result.Elements[2]
	if road.Type != "way" || road.Tags["overture:id"] != "segment-id" || len(road.Geometry) != 2 {
		t.Fatalf("road geometry missing: %+v", road)
	}
	if route.ID != 20 || len(route.Members) != 1 || route.Members[0].Ref != 10 || len(route.Members[0].Geometry) != 2 {
		t.Fatalf("route references or geometry missing: %+v", route)
	}
	if building.Tags["overture:id"] != "building-id" || len(building.Members) != 2 ||
		building.Members[0].Role != "outer" || building.Members[1].Role != "inner" ||
		len(building.Members[0].Geometry) != 5 || len(building.Members[1].Geometry) != 5 {
		t.Fatalf("building rings missing: %+v", building)
	}
}

func TestUpdateNZ(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "data.db")
	input := dataInput{path: "-", format: "overture-nz", overtureRelease: "2026-11-18.0"}
	runUpdate := func() error {
		return runWithWriterOptions(input, "", "", target, nil, "ql", "", false, boltstore.WriterOptions{})
	}
	cache := func(broken bool) string {
		t.Helper()
		path := filepath.Join(target+".overture", input.overtureRelease)
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"address", "bathymetry", "infrastructure", "land", "land_cover", "land_use", "water", "building", "building_part", "division", "division_area", "division_boundary", "place", "segment", "connector"} {
			feature := `{"type":"Feature","id":"` + kind + `","geometry":{"type":"Point","coordinates":[172,-43]},"properties":{"type":"` + kind + `"}}`
			if kind == "water" && broken {
				feature = "{"
			}
			if err := os.WriteFile(filepath.Join(path, kind+".geojsonseq"), []byte(feature), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	path := cache(false)
	if err := runUpdate(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("default cache left after success")
	}
	first, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	cache(true)
	if err := runUpdate(); err != nil {
		t.Fatal("expected unchanged release to skip cache", err)
	}
	input.overtureRelease = "2026-12-16.0"
	cache(true)
	if err := runUpdate(); err == nil {
		t.Fatal("accepted corrupt input")
	}
	after, err := os.Stat(target)
	if err != nil || !os.SameFile(first, after) {
		t.Fatal("unchanged or failed import replaced database", err)
	}
	cache(false)
	if err := runUpdate(); err != nil {
		t.Fatal(err)
	}
	db, err := boltstore.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Attribution() != input.attribution() {
		t.Fatal(db.Attribution())
	}
}
