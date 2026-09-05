// These tests are on values only — "these positions give this bbox" — and
// never on serialized text. The bytes are output's subject; see CLAUDE.md for
// why the two are kept apart.
package geometry_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/geometry"
)

func TestBboxValid(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    geometry.Bbox
		want bool
	}{
		{"an ordinary box", geometry.Bbox{South: 50, West: 6, North: 51, East: 7}, true},
		{"one point", geometry.Bbox{South: 50, West: 6, North: 50, East: 6}, true},
		// east < west is the date-line convention, not an error.
		{"crossing the date line", geometry.Bbox{South: 50, West: 179, North: 51, East: -179}, true},
		{"the whole world", geometry.Bbox{South: -90, West: -180, North: 90, East: 180}, true},
		{"north below south", geometry.Bbox{South: 51, West: 6, North: 50, East: 7}, false},
		{"the invalid sentinel", geometry.InvalidBbox, false},
		{"a longitude out of range", geometry.Bbox{South: 50, West: 6, North: 51, East: 181}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.Valid(); got != tc.want {
				t.Errorf("Valid() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestBboxCenterLon pins the two correcting branches of
// Bbox_Double::center_lon. For a box that crosses the date line the plain
// mean falls on the far side of the globe, so it is moved half a turn.
func TestBboxCenterLon(t *testing.T) {
	for _, tc := range []struct {
		name       string
		west, east float64
		want       float64
	}{
		{"the usual case", 6, 8, 7},
		{"crossing the date line, mean below zero", 170, -178, -4 + 180},
		{"crossing the date line, mean above zero", 178, -170, 4 - 180},
		{"the whole world", -180, 180, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := geometry.Bbox{South: 0, West: tc.west, North: 1, East: tc.east}
			if got := b.CenterLon(); got != tc.want {
				t.Errorf("CenterLon() = %v, want %v", got, tc.want)
			}
			if got := b.CenterLat(); got != 0.5 {
				t.Errorf("CenterLat() = %v, want 0.5", got)
			}
		})
	}
}

func known(lat, lon float64) geometry.Position {
	return geometry.Position{Lat: lat, Lon: lon, Known: true}
}

func wantBbox(t *testing.T, g geometry.Geometry, want geometry.Bbox) {
	t.Helper()
	got, ok := g.Bbox()
	if !ok {
		t.Fatalf("Bbox() reported no box, want %+v", want)
	}
	if got != want {
		t.Errorf("Bbox() = %+v, want %+v", got, want)
	}
}

func wantNoBbox(t *testing.T, g geometry.Geometry) {
	t.Helper()
	if got, ok := g.Bbox(); ok {
		t.Errorf("Bbox() = %+v, want none", got)
	}
	if got, ok := g.Center(); ok {
		t.Errorf("Center() = %+v, want none", got)
	}
}

func TestNullHasNothing(t *testing.T) {
	g := geometry.Null()
	if g.Kind() != geometry.KindNull {
		t.Errorf("Kind() = %v", g.Kind())
	}
	wantNoBbox(t, g)
	if g.Positions() != nil || g.Components() != nil {
		t.Error("a null geometry has neither positions nor components")
	}
}

// TestPointIsItsOwnBbox pins Point_Geometry: south equals north and west
// equals east, and the center is the point itself.
func TestPointIsItsOwnBbox(t *testing.T) {
	g := geometry.Point(51.25, 7.5)
	wantBbox(t, g, geometry.Bbox{South: 51.25, West: 7.5, North: 51.25, East: 7.5})
	c, ok := g.Center()
	if !ok || c.Lat != 51.25 || c.Lon != 7.5 {
		t.Errorf("Center() = %+v, %v", c, ok)
	}
	// Point_Geometry::way_size() is 0, so a point is never read as a way.
	if g.Positions() != nil {
		t.Error("a point has no way positions")
	}
}

func TestBoxKeepsWhatItWasGiven(t *testing.T) {
	b := geometry.Bbox{South: 50, West: 179, North: 51, East: -179}
	g := geometry.Box(b)
	wantBbox(t, g, b)
	c, _ := g.Center()
	if c.Lat != 50.5 || c.Lon != b.CenterLon() {
		t.Errorf("Center() = %+v, want the box's own center", c)
	}
}

func TestWayBbox(t *testing.T) {
	g := geometry.Way([]geometry.Position{known(51, 7), known(50, 8), known(52, 6)})
	wantBbox(t, g, geometry.Bbox{South: 50, West: 6, North: 52, East: 8})
	c, _ := g.Center()
	if c.Lat != 51 || c.Lon != 7 {
		t.Errorf("Center() = %+v, want the bbox center", c)
	}
}

// TestWayBboxCrossingTheDateLine pins the second pass of calc_bounds: a span
// wider than 180 degrees is read as a box that crosses the date line, and the
// result has east smaller than west — the convention core/geometry.h:80-84
// states.
func TestWayBboxCrossingTheDateLine(t *testing.T) {
	g := geometry.Way([]geometry.Position{known(50, 179), known(51, -179)})
	wantBbox(t, g, geometry.Bbox{South: 50, West: 179, North: 51, East: -179})
}

// TestWayBboxGoingRoundTheWorld pins the other half of that pass: when even
// the wrapped box would be no wider than 180 degrees the points really do go
// round the world, and the box becomes the whole longitude range.
func TestWayBboxGoingRoundTheWorld(t *testing.T) {
	g := geometry.Way([]geometry.Position{known(50, 179), known(51, 0), known(50, -179)})
	wantBbox(t, g, geometry.Bbox{South: 50, West: -180, North: 51, East: 180})
}

// TestPartialWayIgnoresUnknownPositions pins the Partial_Way_Geometry state:
// the positions are all there, so `<nd ref="..."/>` keeps its place, but only
// the known ones take part in the bbox.
func TestPartialWayIgnoresUnknownPositions(t *testing.T) {
	pts := []geometry.Position{known(51, 7), {}, known(50, 8)}
	g := geometry.Way(pts)
	wantBbox(t, g, geometry.Bbox{South: 50, West: 7, North: 51, East: 8})
	if len(g.Positions()) != 3 {
		t.Fatalf("Positions() = %v, want all three kept", g.Positions())
	}
	if g.Positions()[1].Known {
		t.Error("the middle position should not be known")
	}
}

func TestWayWithNoKnownPositionHasNoBbox(t *testing.T) {
	wantNoBbox(t, geometry.Way([]geometry.Position{{}, {}}))
}

// TestEmptyWayHasNoBbox pins this package's one deliberate disagreement with
// the C++. Standing alone such a way is a Linestring_Geometry, whose
// has_bbox() is a hard-coded true, so the C++ prints the invalid sentinel
// (minlat 100, minlon 200) as if it were data. As a relation member the same
// way answers false. This package answers false in both places.
func TestEmptyWayHasNoBbox(t *testing.T) {
	wantNoBbox(t, geometry.Way(nil))
}

// TestRelationBboxFoldsComponentBoxes pins calc_bounds' component overload,
// which is not the point overload applied to more points: it folds each
// component's own box.
func TestRelationBboxFoldsComponentBoxes(t *testing.T) {
	g := geometry.Relation([]geometry.Geometry{
		geometry.Point(51, 7),
		geometry.Way([]geometry.Position{known(50, 6), known(52, 9)}),
		geometry.Null(),
	})
	wantBbox(t, g, geometry.Bbox{South: 50, West: 6, North: 52, East: 9})
	if len(g.Components()) != 3 {
		t.Errorf("Components() = %v, want three", g.Components())
	}
}

// TestRelationBboxWithAWrappedComponent pins the component overload's own
// trigger: one component that already crosses the date line forces the
// second pass, with no span test at all.
func TestRelationBboxWithAWrappedComponent(t *testing.T) {
	g := geometry.Relation([]geometry.Geometry{
		geometry.Way([]geometry.Position{known(50, 179), known(51, -179)}),
		geometry.Point(50.5, 170),
	})
	wantBbox(t, g, geometry.Bbox{South: 50, West: 170, North: 51, East: -179})
}

// TestRelationBboxOfWildlyDistributedComponents pins the "too wildly
// distributed" branch: a component whose own box straddles zero longitude
// while another crosses the date line leaves no wrapped answer, so the box
// becomes the whole longitude range.
func TestRelationBboxOfWildlyDistributedComponents(t *testing.T) {
	g := geometry.Relation([]geometry.Geometry{
		geometry.Way([]geometry.Position{known(50, 179), known(51, -179)}),
		geometry.Way([]geometry.Position{known(50, -10), known(51, 10)}),
	})
	wantBbox(t, g, geometry.Bbox{South: 50, West: -180, North: 51, East: 180})
}

func TestRelationOfNullComponentsHasNoBbox(t *testing.T) {
	wantNoBbox(t, geometry.Relation([]geometry.Geometry{geometry.Null(), geometry.Null()}))
}

func TestRelationWithNoMembersHasNoBbox(t *testing.T) {
	wantNoBbox(t, geometry.Relation(nil))
}
