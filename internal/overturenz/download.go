package overturenz

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/peterstace/simplefeatures/geom"
)

var types = []struct{ theme, kind string }{
	{"addresses", "address"},
	{"base", "bathymetry"}, {"base", "infrastructure"}, {"base", "land"}, {"base", "land_cover"}, {"base", "land_use"}, {"base", "water"},
	{"buildings", "building"}, {"buildings", "building_part"},
	{"divisions", "division"}, {"divisions", "division_area"}, {"divisions", "division_boundary"},
	{"places", "place"},
	{"transportation", "segment"}, {"transportation", "connector"},
}

type country struct {
	areas  []geom.PreparedGeometry
	bounds []box
}

func geometry(row record) (geom.Geometry, error) {
	wkb, ok := row["geometry"].(string)
	if !ok {
		return geom.Geometry{}, fmt.Errorf("missing WKB for %v", row["id"])
	}
	return geom.UnmarshalWKB([]byte(wkb), geom.NoValidate{})
}

func newZealand(index []asset, release string) (country, error) {
	var nz country
	// Both land and territorial waters have country areas covering Christchurch.
	probe := []box{{172.62, -43.55, 172.66, -43.51}}
	err := scan(index, release, "divisions", "division_area", probe, func(row record) error {
		if row["country"] != "NZ" || row["subtype"] != "country" {
			return nil
		}
		g, err := geometry(row)
		if err != nil {
			return err
		}
		area, err := geom.Prepare(g)
		if err != nil {
			return err
		}
		nz.areas = append(nz.areas, area)
		// Group islands by hemisphere so a single envelope doesn't span the globe.
		var east, west geom.Envelope
		for _, part := range g.Dump() {
			e := part.Envelope()
			lo, _, _ := e.MinMaxXYs()
			if lo.X < 0 {
				west = west.ExpandToIncludeEnvelope(e)
			} else {
				east = east.ExpandToIncludeEnvelope(e)
			}
		}
		for _, e := range []geom.Envelope{east, west} {
			if lo, hi, ok := e.MinMaxXYs(); ok {
				nz.bounds = append(nz.bounds, box{lo.X, lo.Y, hi.X, hi.Y})
			}
		}
		return nil
	})
	if err == nil && len(nz.areas) < 2 {
		err = fmt.Errorf("expected NZ land and territorial country areas in %s", release)
	}
	return nz, err
}

func (nz country) intersects(g geom.Geometry) (bool, error) {
	lo, hi, ok := g.Envelope().MinMaxXYs()
	if !ok || !(box{lo.X, lo.Y, hi.X, hi.Y}).overlaps(nz.bounds) {
		return false, nil
	}
	for _, area := range nz.areas {
		if hit, err := area.Intersects(g); hit || err != nil {
			return hit, err
		}
	}
	return false, nil
}

// Download reuses completed sequences in a dedicated directory for this release.
func Download(dir, release string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	var index []asset
	var nz country
	for _, t := range types {
		path := filepath.Join(dir, t.kind+".geojsonseq")
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			continue
		}
		if index == nil {
			var err error
			index, err = files(release)
			if err != nil {
				return err
			}
			nz, err = newZealand(index, release)
			if err != nil {
				return err
			}
		}
		fmt.Fprintln(os.Stderr, "Downloading", t.kind)
		if err := nz.write(index, release, t.theme, t.kind, path); err != nil {
			return fmt.Errorf("%s: %w", t.kind, err)
		}
	}
	return nil
}

func (nz country) write(index []asset, release, theme, kind, path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+kind+"-*.partial")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	out := bufio.NewWriter(f)
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	count := 0
	// Each shard is scanned once even when it intersects both hemispheres.
	err = scan(index, release, theme, kind, nz.bounds, func(row record) error {
		g, err := geometry(row)
		if err != nil {
			return err
		}
		if hit, err := nz.intersects(g); err != nil || !hit {
			return err
		}
		id, ok := row["id"].(string)
		if !ok || id == "" {
			return fmt.Errorf("missing feature ID")
		}
		delete(row, "id")
		delete(row, "geometry")
		for k, v := range row {
			if v == nil {
				delete(row, k)
			}
		}
		normalizeProperties(row)
		row["theme"], row["type"] = theme, kind
		count++
		return encoder.Encode(record{"type": "Feature", "id": id, "geometry": g, "properties": row})
	})
	if err == nil {
		err = out.Flush()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("no NZ features in release %s", release)
	}
	fmt.Fprintf(os.Stderr, "%s: %d features\n", kind, count)
	return os.Rename(f.Name(), path)
}

// Overture string maps were exported as pairs by the original extractor.
// parquet-go can return their values as byte pointers, which encoding/json
// would otherwise turn into base64. Sort keys for repeatable output.
func normalizeProperties(value any) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			normalizeProperties(item)
		}
	case record:
		for name, item := range v {
			m, ok := item.(record)
			if !ok || (name != "common" && name != "local_type" && name != "source_tags") {
				normalizeProperties(item)
				continue
			}
			pairs := make([][2]any, 0, len(m))
			for _, k := range slices.Sorted(maps.Keys(m)) {
				val := m[k]
				switch b := val.(type) {
				case *[]byte:
					if b != nil {
						val = string(*b)
					}
				case []byte:
					val = string(b)
				}
				pairs = append(pairs, [2]any{k, val})
			}
			v[name] = pairs
		}
	}
}

// Clean removes only the sequences managed by this downloader.
func Clean(dir string) {
	for _, t := range types {
		if err := os.Remove(filepath.Join(dir, t.kind+".geojsonseq")); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	os.Remove(dir)
}
