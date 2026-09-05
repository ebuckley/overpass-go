package output_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/output"
)

func renderJSON(f func(*output.JSON)) string {
	var b strings.Builder
	j := output.NewJSON(&b, "")
	f(j)
	return b.String()
}

func TestJSONNodeWayRelationAndTags(t *testing.T) {
	got := renderJSON(func(j *output.JSON) {
		j.WriteHeader("base", "")
		j.PrintNode(datatypes.NodeSkeleton{ID: 1, Lat: 1, Lon: 2}, []output.Tag{{K: "a", V: "b"}}, bodyMode)
		j.PrintWay(datatypes.WaySkeleton{ID: 2, NodeRefs: []datatypes.ObjectID{1, 3}}, geometry.Null(), nil, bodyMode)
		j.PrintRelation(datatypes.RelationSkeleton{ID: 3, Members: []datatypes.RelationMember{{Type: "node", Ref: 1, Role: "label"}}}, geometry.Null(), nil, bodyMode)
		j.WriteFooter()
	})
	for _, want := range []string{`"type": "node"`, `"lat": 1.0000000`, `"nodes": [`, `"type": "relation"`, `"role": "label"`, `"tags": {`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
}

func TestJSONGeometryAndDerivedBranches(t *testing.T) {
	got := renderJSON(func(j *output.JSON) {
		j.PrintWay(datatypes.WaySkeleton{ID: 1}, geometry.Way([]geometry.Position{{Lat: 1, Lon: 2, Known: true}, {Known: false}}), nil, output.ModeID|output.ModeGeometry|output.ModeBounds)
		j.PrintDerived("x", 2, geometry.Point(3, 4), nil, output.ModeID|output.ModeGeometry)
		j.PrintDerived("box", 3, geometry.Box(geometry.Bbox{South: 1, West: 2, North: 3, East: 4}), nil, output.ModeID|output.ModeBounds)
		j.PrintDerived("count", 0, geometry.Null(), []output.Tag{{K: "nodes", V: "1"}, {K: "total", V: "1"}}, output.ModeID|output.ModeTags)
	})
	for _, want := range []string{`"bounds"`, `{ "lat": 1.0000000, "lon": 2.0000000 }`, `null`, `"type": "Point"`, `[ 4.0000000, 3.0000000 ]`, `"type": "Polygon"`, `"type": "count"`, `"nodes": "1"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
}

func TestJSONMetadataRemarksAndEmptyOutput(t *testing.T) {
	got := renderJSON(func(j *output.JSON) {
		j.WriteHeader("base", "areas")
		j.PrintNode(datatypes.NodeSkeleton{ID: 1, Version: 2, Timestamp: 1, User: "u"}, nil, output.ModeID|output.ModeMeta)
		j.DisplayRemark("one")
		j.DisplayError("two")
		j.WriteFooter()
	})
	for _, want := range []string{`"timestamp_areas_base": "areas"`, `"timestamp": "1970-01-01T00:00:01Z"`, `"version": 2`, `"user": "u"`, `"remark": "onetwo"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
	if strings.Contains(got, "changeset") || strings.Contains(got, "uid") {
		t.Errorf("invented absent metadata: %q", got)
	}
	empty := renderJSON(func(j *output.JSON) { j.WriteHeader("base", ""); j.WriteFooter() })
	if !strings.Contains(empty, `"elements": [`+"\n\n\n\n  ]") {
		t.Errorf("empty output did not close array: %q", empty)
	}
}

func TestJSONPAndFormatConfiguration(t *testing.T) {
	f, ok := output.Lookup("json")
	if !ok || f.ContentType() != "application/json" || f.Name() != "json" {
		t.Fatalf("bad JSON format: %v %t", f, ok)
	}
	if _, ok := output.Lookup("JSON"); ok {
		t.Fatal("format names must be case-sensitive")
	}
	cfg, err := f.Configure(output.HandlerOptions{JSONP: "callback.fn_1"})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	j := f.NewHandler(&b, cfg)
	j.WriteHeader("base", "")
	j.WriteFooter()
	if !strings.HasPrefix(b.String(), "callback.fn_1(") || !strings.HasSuffix(b.String(), ");\n") {
		t.Errorf("bad JSONP framing: %q", b.String())
	}
	if _, err := f.Configure(output.HandlerOptions{JSONP: "bad()"}); err == nil {
		t.Fatal("invalid JSONP accepted")
	}
	if _, err := output.FormatXML.Configure(output.HandlerOptions{JSONP: "bad()"}); err != nil {
		t.Fatal("XML must ignore JSONP")
	}
}
