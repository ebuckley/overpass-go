// This file compares Phase 16a's geometry output against output the C++
// engine itself produced. Phase 16a was written on the finding that no such
// comparison was possible: none of the 137 whole-document golden fixtures of
// the C++ suite has geometry in it, and the corpus cases that do exercise
// geometry are evaluator-side and belong to Phase 16b.
//
// That finding was too pessimistic. The C++ suite's *area* test group prints
// geometry (osm-3s_testing/expected/area/), and while the queries there need
// the area database this rewrite does not have, the *output* does not: what
// each fixture shows is a way or a relation rendered with `out geom`, which
// depends only on the elements and their coordinates. A store built by hand
// with the coordinates the fixture itself shows therefore reproduces it.
//
// The two documents below are copied from:
//
//   - osm-3s_testing/expected/area/area_bbox.out (one way)
//   - osm-3s_testing/expected/area/way_101_r.out (five relations: node
//     members, way members, and the bounds that fold them)
//
// They pin what hand-written expectations cannot: the attribute order and the
// seven-decimal formatting of <bounds>, that <bounds> comes before the node
// references and the tags come after, that a way member's <nd> carries no ref
// attribute where a way's own <nd> does, and that a relation's bounds fold
// every member.
//
// The ids of the nodes inside a way member are free, because a way member's
// <nd> prints no ref. They are 1 to 4 below.

package engine_test

import (
	"strings"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/engine"
	"github.com/ebuckley/overpass-go/store"
)

// TestRelationGeometryAgainstCpp reproduces way_101_r.out.
func TestRelationGeometryAgainstCpp(t *testing.T) {
	tx := store.NewMemTransaction()
	n := func(id datatypes.ObjectID, lat, lon float64) {
		tx.PutNode(datatypes.NodeSkeleton{ID: id, Lat: lat, Lon: lon})
	}
	n(10114, 51.2500002, 7.1500002)
	n(10118, 51.2500000, 7.1500000)
	n(10115, 51.2500002, 7.1500001)
	// The nds of a way member print no ref, so these ids are free.
	n(1, 51.2505000, 7.1500000)
	n(2, 51.2505000, 7.1500002)
	n(3, 51.2501001, 7.1510002)
	n(4, 51.2500001, 7.1510002)
	tx.PutWay(datatypes.WaySkeleton{ID: 10101, NodeRefs: []datatypes.ObjectID{1, 2}})
	tx.PutWay(datatypes.WaySkeleton{ID: 10141, NodeRefs: []datatypes.ObjectID{3, 4}})

	rel := func(id datatypes.ObjectID, members ...datatypes.RelationMember) {
		tx.PutRelation(datatypes.RelationSkeleton{ID: id, Members: members})
	}
	node := func(ref datatypes.ObjectID) datatypes.RelationMember {
		return datatypes.RelationMember{Type: "node", Ref: ref}
	}
	way := func(ref datatypes.ObjectID) datatypes.RelationMember {
		return datatypes.RelationMember{Type: "way", Ref: ref}
	}
	rel(10101, node(10114))
	rel(10103, node(10118), node(10114))
	rel(10105, node(10115), node(10114))
	rel(10151, way(10101))
	rel(10153, way(10141), way(10101))

	var b strings.Builder
	res, err := engine.RunQL(`rel(id:10101,10103,10105,10151,10153); out geom;`, tx, &b,
		engine.Options{Timestamp: ""})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors.HasStaticError() {
		t.Fatalf("static errors: %v", res.Errors.StaticErrors())
	}

	want := `  <relation id="10101">
    <bounds minlat="51.2500002" minlon="7.1500002" maxlat="51.2500002" maxlon="7.1500002"/>
    <member type="node" ref="10114" role="" lat="51.2500002" lon="7.1500002"/>
  </relation>
  <relation id="10103">
    <bounds minlat="51.2500000" minlon="7.1500000" maxlat="51.2500002" maxlon="7.1500002"/>
    <member type="node" ref="10118" role="" lat="51.2500000" lon="7.1500000"/>
    <member type="node" ref="10114" role="" lat="51.2500002" lon="7.1500002"/>
  </relation>
  <relation id="10105">
    <bounds minlat="51.2500002" minlon="7.1500001" maxlat="51.2500002" maxlon="7.1500002"/>
    <member type="node" ref="10115" role="" lat="51.2500002" lon="7.1500001"/>
    <member type="node" ref="10114" role="" lat="51.2500002" lon="7.1500002"/>
  </relation>
  <relation id="10151">
    <bounds minlat="51.2505000" minlon="7.1500000" maxlat="51.2505000" maxlon="7.1500002"/>
    <member type="way" ref="10101" role="">
      <nd lat="51.2505000" lon="7.1500000"/>
      <nd lat="51.2505000" lon="7.1500002"/>
    </member>
  </relation>
  <relation id="10153">
    <bounds minlat="51.2500001" minlon="7.1500000" maxlat="51.2505000" maxlon="7.1510002"/>
    <member type="way" ref="10141" role="">
      <nd lat="51.2501001" lon="7.1510002"/>
      <nd lat="51.2500001" lon="7.1510002"/>
    </member>
    <member type="way" ref="10101" role="">
      <nd lat="51.2505000" lon="7.1500000"/>
      <nd lat="51.2505000" lon="7.1500002"/>
    </member>
  </relation>
`
	if got := payloadOf(b.String()); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestWayGeometryAgainstCpp reproduces area_bbox.out.
func TestWayGeometryAgainstCpp(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 60101, Lat: 51.25001, Lon: 8.15001})
	tx.PutNode(datatypes.NodeSkeleton{ID: 60102, Lat: 51.25, Lon: 8.15})
	tx.PutNode(datatypes.NodeSkeleton{ID: 60103, Lat: 51.25, Lon: 8.15002})
	tx.PutWay(datatypes.WaySkeleton{ID: 602,
		NodeRefs: []datatypes.ObjectID{60101, 60102, 60103, 60101},
		Tags:     map[string]string{"foo": "bar"}})

	want := `  <way id="602">
    <bounds minlat="51.2500000" minlon="8.1500000" maxlat="51.2500100" maxlon="8.1500200"/>
    <nd ref="60101" lat="51.2500100" lon="8.1500100"/>
    <nd ref="60102" lat="51.2500000" lon="8.1500000"/>
    <nd ref="60103" lat="51.2500000" lon="8.1500200"/>
    <nd ref="60101" lat="51.2500100" lon="8.1500100"/>
    <tag k="foo" v="bar"/>
  </way>
`
	if got := runGeom(t, tx, `way(602); out geom;`); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestCenterElementShapeAgainstCpp pins the shape of the <center> element,
// which osm-3s_testing/expected/attic_updater/diff_clone_query.out shows as
//
//	<center lat="10.3015000" lon="3.0202000"/>
//
// written before the tags. That fixture's own data needs the attic database,
// so the coordinates here are this rewrite's own, chosen so that the middle of
// the bounding box is exact in decimal and the formatting is the only thing
// under test.
func TestCenterElementShapeAgainstCpp(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 51.25, Lon: 7.15})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 51.27, Lon: 7.19})
	tx.PutWay(datatypes.WaySkeleton{ID: 5, NodeRefs: []datatypes.ObjectID{1, 2},
		Tags: map[string]string{"foo": "bar"}})

	want := `  <way id="5">
    <center lat="51.2600000" lon="7.1700000"/>
    <nd ref="1"/>
    <nd ref="2"/>
    <tag k="foo" v="bar"/>
  </way>
`
	if got := runGeom(t, tx, `way(5); out center;`); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// runGeom runs one query and returns its payload, failing on any error.
func runGeom(t *testing.T, tx *store.MemTransaction, ql string) string {
	t.Helper()
	var b strings.Builder
	res, err := engine.RunQL(ql, tx, &b, engine.Options{Timestamp: ""})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors.HasStaticError() {
		t.Fatalf("static errors: %v", res.Errors.StaticErrors())
	}
	return payloadOf(b.String())
}
