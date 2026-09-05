package output_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/output"
)

// render runs f against a fresh XML handler and returns what it wrote.
func render(f func(x *output.XML)) string {
	var b strings.Builder
	x := output.NewXML(&b)
	f(x)
	return b.String()
}

const bodyMode = output.ModeID | output.ModeCoords | output.ModeNDs |
	output.ModeMembers | output.ModeTags

func TestHeaderAndFooter(t *testing.T) {
	got := render(func(x *output.XML) {
		x.WriteHeader("mock-up-init", "")
		x.WriteFooter()
	})
	want := `<?xml version="1.0" encoding="UTF-8"?>
<osm version="0.6" generator="Overpass API">
<note>The data included in this document is from www.openstreetmap.org. The data is made available under ODbL.</note>
<meta osm_base="mock-up-init"/>


</osm>
`
	if got != want {
		t.Errorf("header/footer mismatch\n got %q\nwant %q", got, want)
	}
}

// TestHeaderAreaTimestampIsOmittedWhenEmpty pins write_payload_header's
// conditional: the areas attribute appears only when there is one.
func TestHeaderAreaTimestampIsOmittedWhenEmpty(t *testing.T) {
	with := render(func(x *output.XML) { x.WriteHeader("base", "areas-stamp") })
	if !strings.Contains(with, `<meta osm_base="base" areas="areas-stamp"/>`) {
		t.Errorf("expected the areas attribute, got %q", with)
	}
	without := render(func(x *output.XML) { x.WriteHeader("base", "") })
	if !strings.Contains(without, `<meta osm_base="base"/>`) {
		t.Errorf("expected no areas attribute, got %q", without)
	}
}

// TestRemarkAndErrorAreSpelledIdentically pins that Output_XML::display_error
// is character for character display_remark, spaces inside the tag included.
func TestRemarkAndErrorAreSpelledIdentically(t *testing.T) {
	remark := render(func(x *output.XML) { x.DisplayRemark("something") })
	fault := render(func(x *output.XML) { x.DisplayError("something") })
	if remark != "<remark> something </remark>\n" {
		t.Errorf("unexpected remark spelling: %q", remark)
	}
	if remark != fault {
		t.Errorf("remark %q and error %q should be spelled the same", remark, fault)
	}
}

func TestNodeSelfClosesWithoutTags(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Lat: 51.0125, Lon: 7.0125}
	got := render(func(x *output.XML) { x.PrintNode(node, nil, bodyMode) })
	want := "  <node id=\"1\" lat=\"51.0125000\" lon=\"7.0125000\"/>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNodeWithTags(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Lat: 51.0125, Lon: 7.0125,
		Tags: map[string]string{"b": "2", "a": "1"}}
	got := render(func(x *output.XML) {
		x.PrintNode(node, output.SortedTags(node.Tags), bodyMode)
	})
	want := "  <node id=\"1\" lat=\"51.0125000\" lon=\"7.0125000\">\n" +
		"    <tag k=\"a\" v=\"1\"/>\n" +
		"    <tag k=\"b\" v=\"2\"/>\n" +
		"  </node>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestModeIDOmitsEverythingElse pins that mode="ids"'s bitmask really does
// suppress coordinates and tags, not merely go unused.
func TestModeIDOmitsEverythingElse(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 7, Lat: 1, Lon: 2, Tags: map[string]string{"k": "v"}}
	got := render(func(x *output.XML) {
		x.PrintNode(node, output.SortedTags(node.Tags), output.ModeID)
	})
	if got != "  <node id=\"7\"/>\n" {
		t.Errorf("got %q", got)
	}
}

// TestModeWithoutIDStillPrintsTheRest pins the ids="no" case: the element
// keeps its content and loses only its id attribute.
func TestModeWithoutIDStillPrintsTheRest(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 7, Lat: 1, Lon: 2}
	got := render(func(x *output.XML) { x.PrintNode(node, nil, bodyMode&^output.ModeID) })
	if got != "  <node lat=\"1.0000000\" lon=\"2.0000000\"/>\n" {
		t.Errorf("got %q", got)
	}
}

func TestWayWithNodeRefsAndTags(t *testing.T) {
	way := datatypes.WaySkeleton{ID: 5, NodeRefs: []datatypes.ObjectID{3, 1, 2},
		Tags: map[string]string{"highway": "track"}}
	got := render(func(x *output.XML) {
		x.PrintWay(way, geometry.Null(), output.SortedTags(way.Tags), bodyMode)
	})
	want := "  <way id=\"5\">\n" +
		"    <nd ref=\"3\"/>\n" +
		"    <nd ref=\"1\"/>\n" +
		"    <nd ref=\"2\"/>\n" +
		"    <tag k=\"highway\" v=\"track\"/>\n" +
		"  </way>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestWayNodeRefOrderIsNotSorted pins that a way's node references keep the
// order they are stored in — they are a path, and sorting them would be a
// silent corruption. The previous test's refs are 3,1,2 for that reason.
func TestWayNodeRefOrderIsNotSorted(t *testing.T) {
	way := datatypes.WaySkeleton{ID: 5, NodeRefs: []datatypes.ObjectID{3, 1, 2}}
	got := render(func(x *output.XML) { x.PrintWay(way, geometry.Null(), nil, bodyMode) })
	if strings.Index(got, `ref="3"`) > strings.Index(got, `ref="1"`) {
		t.Errorf("node references were reordered: %q", got)
	}
}

// TestWayInSkeletonModeKeepsRefsButDropsTags pins that NDS and TAGS are
// separate bits.
func TestWayInSkeletonModeKeepsRefsButDropsTags(t *testing.T) {
	way := datatypes.WaySkeleton{ID: 5, NodeRefs: []datatypes.ObjectID{1},
		Tags: map[string]string{"k": "v"}}
	got := render(func(x *output.XML) {
		x.PrintWay(way, geometry.Null(), output.SortedTags(way.Tags), bodyMode&^output.ModeTags)
	})
	want := "  <way id=\"5\">\n    <nd ref=\"1\"/>\n  </way>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRelationMembers(t *testing.T) {
	rel := datatypes.RelationSkeleton{ID: 2, Members: []datatypes.RelationMember{
		{Type: "node", Ref: 1, Role: "one"},
		{Type: "way", Ref: 9, Role: ""},
		{Type: "relation", Ref: 4, Role: "sub"},
	}}
	got := render(func(x *output.XML) { x.PrintRelation(rel, geometry.Null(), nil, bodyMode) })
	want := "  <relation id=\"2\">\n" +
		"    <member type=\"node\" ref=\"1\" role=\"one\"/>\n" +
		"    <member type=\"way\" ref=\"9\" role=\"\"/>\n" +
		"    <member type=\"relation\" ref=\"4\" role=\"sub\"/>\n" +
		"  </relation>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestUnknownMemberTypeIsCalledInvalid pins member_type_name's fallback for
// a type outside the C++ enum's three values.
func TestUnknownMemberTypeIsCalledInvalid(t *testing.T) {
	rel := datatypes.RelationSkeleton{ID: 1, Members: []datatypes.RelationMember{
		{Type: "wombat", Ref: 1},
	}}
	got := render(func(x *output.XML) { x.PrintRelation(rel, geometry.Null(), nil, bodyMode) })
	if !strings.Contains(got, `type="invalid"`) {
		t.Errorf("expected the invalid fallback, got %q", got)
	}
}

func TestDerivedUsesItsOwnTypeName(t *testing.T) {
	got := render(func(x *output.XML) {
		x.PrintDerived("count", 0, geometry.Null(), []output.Tag{{K: "total", V: "3"}}, bodyMode)
	})
	want := "  <count id=\"0\">\n    <tag k=\"total\" v=\"3\"/>\n  </count>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestDerivedTagOrderIsTheCallersPins that PrintDerived does not sort what
// it is given: `out count`'s tags are in make_count_tags' order, which is
// not alphabetical.
func TestDerivedTagOrderIsTheCallers(t *testing.T) {
	got := render(func(x *output.XML) {
		x.PrintDerived("count", 0, geometry.Null(), []output.Tag{
			{K: "nodes", V: "1"}, {K: "ways", V: "2"}, {K: "total", V: "3"},
		}, bodyMode)
	})
	if strings.Index(got, "nodes") > strings.Index(got, "total") {
		t.Errorf("tags were reordered: %q", got)
	}
}

// --- metadata -------------------------------------------------------------

func TestMetaModePrintsVersionTimestampAndUser(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Version: 3, Timestamp: 1500000000, User: "someone"}
	got := render(func(x *output.XML) {
		x.PrintNode(node, nil, bodyMode|output.ModeVersion|output.ModeMeta)
	})
	want := "  <node id=\"1\" lat=\"0.0000000\" lon=\"0.0000000\"" +
		" version=\"3\" timestamp=\"2017-07-14T02:40:00Z\" user=\"someone\"/>\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestMetaIsSkippedWithoutAnyMetadata pins the analogue of the C++'s
// "metadata was not fetched, so print none of it".
func TestMetaIsSkippedWithoutAnyMetadata(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1}
	got := render(func(x *output.XML) {
		x.PrintNode(node, nil, bodyMode|output.ModeVersion|output.ModeMeta)
	})
	if strings.Contains(got, "version=") || strings.Contains(got, "timestamp=") {
		t.Errorf("expected no metadata attributes, got %q", got)
	}
}

// TestMetaOmitsChangesetAndUID pins this rewrite's documented divergence:
// print_meta_xml writes five attributes and this writes the three that have
// data behind them. If a uid or changeset field is ever added to the
// skeletons, this test is the one that should fail.
func TestMetaOmitsChangesetAndUID(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Version: 1, User: "u"}
	got := render(func(x *output.XML) {
		x.PrintNode(node, nil, bodyMode|output.ModeMeta)
	})
	if strings.Contains(got, "changeset=") || strings.Contains(got, "uid=") {
		t.Errorf("changeset/uid have no data behind them and must not be invented: %q", got)
	}
}

// TestMetaBitsAreEitherOr pins that VERSION alone is enough, matching the
// C++'s `mode & (VERSION | META)` test.
func TestMetaBitsAreEitherOr(t *testing.T) {
	node := datatypes.NodeSkeleton{ID: 1, Version: 2}
	got := render(func(x *output.XML) { x.PrintNode(node, nil, output.ModeID|output.ModeVersion) })
	if !strings.Contains(got, `version="2"`) {
		t.Errorf("VERSION alone should print metadata, got %q", got)
	}
}

// --- coordinates ----------------------------------------------------------

// TestCoordinatesUseSevenFixedDecimals pins std::fixed << setprecision(7),
// including the trailing zeroes a Go author would naturally drop.
func TestCoordinatesUseSevenFixedDecimals(t *testing.T) {
	for _, tc := range []struct {
		lat, lon   float64
		wantSubstr string
	}{
		{51.0125, 7.0125, `lat="51.0125000" lon="7.0125000"`},
		{0, 0, `lat="0.0000000" lon="0.0000000"`},
		{-10, -15, `lat="-10.0000000" lon="-15.0000000"`},
		{29.375, 73.5, `lat="29.3750000" lon="73.5000000"`},
	} {
		got := render(func(x *output.XML) {
			x.PrintNode(datatypes.NodeSkeleton{ID: 1, Lat: tc.lat, Lon: tc.lon}, nil, bodyMode)
		})
		if !strings.Contains(got, tc.wantSubstr) {
			t.Errorf("for %v/%v got %q, wanted %q", tc.lat, tc.lon, got, tc.wantSubstr)
		}
	}
}

// --- errors ---------------------------------------------------------------

// TestWriteErrorIsKeptAndStopsFurtherWrites pins that the first failure is
// remembered and reported, unlike the C++, which writes to std::cout and
// never checks.
func TestWriteErrorIsKeptAndStopsFurtherWrites(t *testing.T) {
	fw := &failingWriter{}
	x := output.NewXML(fw)
	x.WriteHeader("ts", "")
	x.PrintNode(datatypes.NodeSkeleton{ID: 1}, nil, bodyMode)
	x.WriteFooter()
	if x.Err() == nil {
		t.Fatal("expected the write error to be reported")
	}
	if fw.calls != 1 {
		t.Errorf("expected writing to stop after the first failure, got %d calls", fw.calls)
	}
}

type failingWriter struct{ calls int }

func (f *failingWriter) Write(p []byte) (int, error) {
	f.calls++
	return 0, errFailed
}

var errFailed = errStub("write failed")

type errStub string

func (e errStub) Error() string { return string(e) }
