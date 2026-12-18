// Package overturenz extracts New Zealand GeoJSON sequences from Overture GeoParquet.
package overturenz

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/parquet-go/parquet-go"
)

const catalog = "https://stac.overturemaps.org/"
const bucket = "https://overturemaps-us-west-2.s3.us-west-2.amazonaws.com/release/"

var client = &http.Client{Timeout: 2 * time.Minute}

func Release(name string) (string, error) {
	if name == "" || name == "latest" {
		data, err := get(catalog+"catalog.json", "")
		if err != nil {
			return "", err
		}
		var c struct{ Latest string }
		if err := json.Unmarshal(data, &c); err != nil {
			return "", err
		}
		name = c.Latest
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.\d+$`).MatchString(name) {
		return "", fmt.Errorf("invalid Overture release %q", name)
	}
	return name, nil
}

func get(url, span string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	if span != "" {
		req.Header.Set("Range", "bytes="+span)
	}
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		var resp *http.Response
		resp, err = client.Do(req)
		if err != nil {
			continue
		}
		if span == "" && resp.StatusCode == 200 || span != "" && resp.StatusCode == 206 && strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes "+span+"/") {
			var data []byte
			data, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil {
				return data, nil
			}
		} else {
			resp.Body.Close()
			err = fmt.Errorf("%s range %s: unexpected response %s", url, span, resp.Status)
			if resp.StatusCode < 500 && resp.StatusCode != 429 {
				break
			}
		}
	}
	return nil, err
}

type box struct {
	Xmin float64 `parquet:"xmin"`
	Ymin float64 `parquet:"ymin"`
	Xmax float64 `parquet:"xmax"`
	Ymax float64 `parquet:"ymax"`
}

func (b box) overlaps(bounds []box) bool {
	for _, v := range bounds {
		if b.Xmin <= v.Xmax && b.Xmax >= v.Xmin && b.Ymin <= v.Ymax && b.Ymax >= v.Ymin {
			return true
		}
	}
	return false
}

type asset struct {
	Collection string `parquet:"collection"`
	BBox       box    `parquet:"bbox"`
	Assets     struct {
		AWS struct {
			URL  string `parquet:"href"`
			Size int64  `parquet:"file:size"`
		} `parquet:"aws"`
	} `parquet:"assets"`
}

func files(release string) ([]asset, error) {
	data, err := get(catalog+release+"/collections.parquet", "")
	if err != nil {
		return nil, err
	}
	return parquet.Read[asset](bytes.NewReader(data), int64(len(data)))
}

// S3 ranges let parquet-go skip row groups outside NZ. Columns are read
// interleaved, so keep blocks for one row group at a time.
type remote struct {
	url    string
	size   int64
	blocks map[int64][]byte
	last   int64
}

func (r *remote) ReadAt(p []byte, off int64) (int, error) {
	const block = 8 << 20
	n := 0
	for len(p) > 0 {
		if off >= r.size {
			return n, io.EOF
		}
		start := off / block * block
		r.last = start
		data := r.blocks[start]
		if data == nil {
			end := min(start+block, r.size)
			var err error
			data, err = get(r.url, fmt.Sprintf("%d-%d", start, end-1))
			if err != nil {
				return n, err
			}
			if int64(len(data)) != end-start {
				return n, io.ErrUnexpectedEOF
			}
			r.blocks[start] = data
		}
		m := copy(p, data[off-start:])
		n += m
		off += int64(m)
		p = p[m:]
	}
	return n, nil
}

type record = map[string]any

func scan(index []asset, release, theme, kind string, bounds []box, visit func(record) error) error {
	for _, a := range index {
		if a.Collection != kind || !a.BBox.overlaps(bounds) {
			continue
		}
		s := a.Assets.AWS
		if !strings.HasPrefix(s.URL, bucket+release+"/theme="+theme+"/type="+kind+"/") || s.Size <= 0 {
			return fmt.Errorf("invalid %s asset %q", kind, s.URL)
		}
		r := &remote{url: s.URL, size: s.Size, blocks: make(map[int64][]byte)}
		f, err := parquet.OpenFile(r, s.Size, parquet.SkipBloomFilters(true), parquet.SkipPageIndex(true), parquet.SkipMagicBytes(true))
		if err != nil {
			return fmt.Errorf("%s: %w", s.URL, err)
		}
		for _, group := range f.RowGroups() {
			if !matches(group, bounds) {
				continue
			}
			if err := readGroup(group, visit); err != nil {
				return fmt.Errorf("%s: %w", s.URL, err)
			}
			// Adjacent groups often share the same 8 MiB block.
			last := r.blocks[r.last]
			clear(r.blocks)
			r.blocks[r.last] = last
		}
	}
	return nil
}

func matches(group parquet.RowGroup, bounds []box) bool {
	var b box
	for key, dst := range map[string]*float64{"xmin": &b.Xmin, "ymin": &b.Ymin, "xmax": &b.Xmax, "ymax": &b.Ymax} {
		col, ok := group.Schema().Lookup("bbox", key)
		if !ok {
			return true
		}
		chunk, ok := group.ColumnChunks()[col.ColumnIndex].(*parquet.FileColumnChunk)
		if !ok {
			return true
		}
		lo, hi, ok := chunk.Bounds()
		if !ok {
			return true
		}
		if strings.HasSuffix(key, "max") {
			lo = hi
		}
		switch lo.Kind() {
		case parquet.Double:
			*dst = lo.Double()
		case parquet.Float:
			*dst = float64(lo.Float())
		default:
			return true
		}
	}
	return b.overlaps(bounds)
}

func readGroup(group parquet.RowGroup, visit func(record) error) error {
	r := parquet.NewRowGroupReader(group)
	defer r.Close()
	for i := int64(0); i < group.NumRows(); i++ {
		var row record
		if err := r.Read(&row); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return nil
}
