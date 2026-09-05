// These tests cover print's half of Phase 16a: the `geometry` attribute, and
// the decision of which geometry each mode asks the builders for. What that
// geometry then *looks like* is output's subject, so these assert on the
// geometry values that reach the handler rather than on bytes.
package print

import (
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geometry"
	"github.com/ebuckley/overpass-go/output"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/store"
)

func TestGeometryValidation(t *testing.T) {
	for _, g := range []string{"skeleton", "full", "bounds", "center"} {
		gs := newGS()
		New(1, map[string]string{"geometry": g}, gs)
		if gs.Errors.HasStaticError() {
			t.Errorf("geometry=%q: unexpected static errors: %v", g, gs.Errors.StaticErrors())
		}
	}

	gs := newGS()
	New(1, map[string]string{"geometry": "bogus"}, gs)
	want := `For the attribute "geometry" of the element "print" the only allowed values are "skeleton", "full", "bounds", or "center".`
	if !hasError(gs, want) {
		t.Fatalf("geometry=bogus: expected error %q, got %v", want, gs.Errors.StaticErrors())
	}
}

// recorder is an output.Handler that keeps the geometry each element was
// printed with, and nothing else.
type recorder struct {
	wayGeom geometry.Geometry
	relGeom geometry.Geometry
	mode    output.Mode
}

func (r *recorder) WriteHeader(string, string) {}
func (r *recorder) WriteFooter()               {}
func (r *recorder) DisplayRemark(string)       {}
func (r *recorder) DisplayError(string)        {}
func (r *recorder) Err() error                 { return nil }

func (r *recorder) PrintNode(datatypes.NodeSkeleton, []output.Tag, output.Mode) {}

func (r *recorder) PrintWay(_ datatypes.WaySkeleton, g geometry.Geometry, _ []output.Tag, m output.Mode) {
	r.wayGeom, r.mode = g, m
}

func (r *recorder) PrintRelation(_ datatypes.RelationSkeleton, g geometry.Geometry, _ []output.Tag, m output.Mode) {
	r.relGeom, r.mode = g, m
}

func (r *recorder) PrintDerived(string, datatypes.ObjectID, geometry.Geometry, []output.Tag, output.Mode) {
}

// recordGeometry runs a print statement with the given attributes over one
// way and one relation, and returns what the handler was given.
func recordGeometry(t *testing.T, attrs map[string]string) *recorder {
	t.Helper()
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 51, Lon: 7})
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 8})
	tx.PutWay(datatypes.WaySkeleton{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2}})

	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1, 2}},
	}
	set.Relations[datatypes.UnindexedBucket] = []datatypes.RelationSkeleton{
		{ID: 20, Members: []datatypes.RelationMember{{Type: "node", Ref: 1}}},
	}

	gs := newGS()
	stmt := New(1, attrs, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}
	rec := &recorder{}
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	rman.SetOutputHandler(rec)
	rman.SwapSet("_", set)
	stmt.Execute(rman)
	return rec
}

// TestBodyModeAsksForNoGeometry pins the gate print.cc:220 puts on the whole
// subsystem: with none of the three bits set nothing is built, so `out` and
// `out body` are exactly what they were before Phase 16a.
func TestBodyModeAsksForNoGeometry(t *testing.T) {
	rec := recordGeometry(t, map[string]string{})
	if rec.wayGeom.Kind() != geometry.KindNull || rec.relGeom.Kind() != geometry.KindNull {
		t.Errorf("way %v, relation %v, want both KindNull", rec.wayGeom.Kind(), rec.relGeom.Kind())
	}
	if rec.mode.Has(output.ModeGeometry | output.ModeBounds | output.ModeCenter) {
		t.Errorf("mode %b should carry none of the geometry bits", rec.mode)
	}
}

// TestGeometryFullAsksForTheWholeThing pins that "full" — what `out geom`
// spells — sets GEOMETRY *and* BOUNDS (print.cc:117-118) and asks the
// builders for the per-position geometry.
func TestGeometryFullAsksForTheWholeThing(t *testing.T) {
	rec := recordGeometry(t, map[string]string{"geometry": "full"})
	if !rec.mode.Has(output.ModeGeometry) || !rec.mode.Has(output.ModeBounds) {
		t.Errorf("mode %b, want GEOMETRY and BOUNDS", rec.mode)
	}
	if rec.wayGeom.Kind() != geometry.KindWay {
		t.Errorf("way geometry %v, want KindWay", rec.wayGeom.Kind())
	}
	if rec.relGeom.Kind() != geometry.KindRelation {
		t.Errorf("relation geometry %v, want KindRelation", rec.relGeom.Kind())
	}
	if len(rec.wayGeom.Positions()) != 2 {
		t.Errorf("way positions %v, want the two the store holds", rec.wayGeom.Positions())
	}
}

func TestGeometryBoundsAsksForABox(t *testing.T) {
	rec := recordGeometry(t, map[string]string{"geometry": "bounds"})
	if rec.mode.Has(output.ModeGeometry) {
		t.Errorf("mode %b, want BOUNDS without GEOMETRY", rec.mode)
	}
	if rec.wayGeom.Kind() != geometry.KindBbox || rec.relGeom.Kind() != geometry.KindBbox {
		t.Errorf("way %v, relation %v, want both KindBbox", rec.wayGeom.Kind(), rec.relGeom.Kind())
	}
	want := geometry.Bbox{South: 50, West: 7, North: 51, East: 8}
	if got, _ := rec.wayGeom.Bbox(); got != want {
		t.Errorf("way bbox %+v, want %+v", got, want)
	}
}

func TestGeometryCenterAsksForAPoint(t *testing.T) {
	rec := recordGeometry(t, map[string]string{"geometry": "center"})
	if !rec.mode.Has(output.ModeCenter) || rec.mode.Has(output.ModeBounds) {
		t.Errorf("mode %b, want CENTER alone", rec.mode)
	}
	if rec.wayGeom.Kind() != geometry.KindPoint {
		t.Errorf("way geometry %v, want KindPoint", rec.wayGeom.Kind())
	}
	if c, _ := rec.wayGeom.Center(); c.Lat != 50.5 || c.Lon != 7.5 {
		t.Errorf("way center %+v, want 50.5/7.5", c)
	}
}

// TestGeometryIsEmptyWithoutATransaction pins that an element whose nodes
// cannot be read at all falls back to no geometry rather than failing. Every
// unit test written before Phase 16a builds its Manager with a nil
// transaction, so this is the path they all take.
func TestGeometryIsEmptyWithoutATransaction(t *testing.T) {
	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{
		{ID: 10, NodeRefs: []datatypes.ObjectID{1}},
	}
	gs := newGS()
	stmt := New(1, map[string]string{"geometry": "full"}, gs)
	rec := &recorder{}
	rman := resource.NewManager(resource.Limits{}, gs.Errors, nil)
	rman.SetOutputHandler(rec)
	rman.SwapSet("_", set)
	stmt.Execute(rman)
	if rec.wayGeom.Kind() != geometry.KindNull {
		t.Errorf("way geometry %v, want KindNull", rec.wayGeom.Kind())
	}
}

// TestBboxAttributesClipTheGeometry pins that s/w/n/e are no longer inert.
// They are not an output filter: the way is still printed, and only the
// positions the box cannot see lose their coordinates.
func TestBboxAttributesClipTheGeometry(t *testing.T) {
	rec := recordGeometry(t, map[string]string{
		"geometry": "full",
		"s":        "50.9", "w": "6.9", "n": "51.1", "e": "7.1",
	})
	pos := rec.wayGeom.Positions()
	if len(pos) != 2 {
		t.Fatalf("positions %v, want both kept", pos)
	}
	// Node 1 (51/7) is inside the box; node 2 (50/8) is its neighbour, so
	// the crossing segment keeps both ends.
	if !pos[0].Known || !pos[1].Known {
		t.Errorf("positions %v, want both still known", pos)
	}

	// A box far away from the way keeps no coordinate at all.
	rec = recordGeometry(t, map[string]string{
		"geometry": "full",
		"s":        "10", "w": "10", "n": "11", "e": "11",
	})
	for i, p := range rec.wayGeom.Positions() {
		if p.Known {
			t.Errorf("position %d survived a box that cannot see it: %+v", i, p)
		}
	}
}
