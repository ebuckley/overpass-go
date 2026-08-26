package geo

import "testing"

// square adds a closed square polygon to t under ref, with its corners at the
// four combinations of (minLat|maxLat, minLon|maxLon), given in degrees.
func square(idx *TileIndex, ref int, minLat, maxLat, minLon, maxLon float64) {
	idx.Add(ref, []QuadCoord{
		QuadCoordOf(minLat, minLon),
		QuadCoordOf(minLat, maxLon),
		QuadCoordOf(maxLat, maxLon),
		QuadCoordOf(maxLat, minLon),
		QuadCoordOf(minLat, minLon),
	})
}

func relPosOf(idx *TileIndex, lat, lon float64, acceptBorder bool) RelPos {
	i, lower := LLUpper(ILat(lat), ILon(lon)), LLLower(ILat(lat), ILon(lon))
	return idx.PointRelPos(i, lower, acceptBorder)
}

func TestPointInsideASmallSquare(t *testing.T) {
	idx := NewTileIndex()
	square(idx, 0, 51.25, 51.251, 7.15, 7.151)
	idx.Propagate()

	if got := relPosOf(idx, 51.2505, 7.1505, true); got != Inside {
		t.Fatalf("expected the centre to be Inside, got %v", got)
	}
	if got := relPosOf(idx, 51.26, 7.1505, true); got != Outside {
		t.Fatalf("expected a point to the north to be Outside, got %v", got)
	}
}

// TestPointOnTheBorder pins the answer the whole area corpus turns on: a
// point exactly on an edge is Border, and accept_border decides whether the
// caller ever sees it (tilewise_geometry.h:1002-1023).
func TestPointOnTheBorder(t *testing.T) {
	idx := NewTileIndex()
	square(idx, 0, 51.25, 51.251, 7.15, 7.151)
	idx.Propagate()

	if got := relPosOf(idx, 51.25, 7.1505, true); got != Border {
		t.Fatalf("expected a point on the southern edge to be Border, got %v", got)
	}
	if got := relPosOf(idx, 51.25, 7.1505, false); got != Outside {
		t.Fatalf("expected accept_border false to hide the border, got %v", got)
	}
	if got := relPosOf(idx, 51.25, 7.15, true); got != Border {
		t.Fatalf("expected a corner to be Border, got %v", got)
	}
}

// TestInsideNessCrossesTileBorders pins the sw_is_inside propagation: the
// tile grid is 0x10000 wide in each integer coordinate, about 0.0065536
// degrees, so a square a tenth of a degree across covers whole tiles that
// hold no segment at all. Those tiles are reached only by Propagate.
func TestInsideNessCrossesTileBorders(t *testing.T) {
	idx := NewTileIndex()
	square(idx, 0, 51.2, 51.3, 7.1, 7.2)
	idx.Propagate()

	for _, p := range [][2]float64{{51.25, 7.15}, {51.21, 7.19}, {51.29, 7.11}} {
		if got := relPosOf(idx, p[0], p[1], true); got != Inside {
			t.Fatalf("expected (%v, %v) to be Inside, got %v", p[0], p[1], got)
		}
	}
	if got := relPosOf(idx, 51.35, 7.15, true); got != Outside {
		t.Fatalf("expected a point north of the square to be Outside, got %v", got)
	}
}

// TestAPolygonAcrossTheDateLine pins calcAuxiliaryPoints' third branch, the
// one the way_204/way_205 cases of the C++'s own area corpus exercise.
func TestAPolygonAcrossTheDateLine(t *testing.T) {
	idx := NewTileIndex()
	idx.Add(0, []QuadCoord{
		QuadCoordOf(51.2500001, 179.9990001),
		QuadCoordOf(51.2500001, -179.9990001),
		QuadCoordOf(51.2510001, -179.9990001),
		QuadCoordOf(51.2510001, 179.9990001),
		QuadCoordOf(51.2500001, 179.9990001),
	})
	idx.Propagate()

	if got := relPosOf(idx, 51.2505, 180.0, true); got != Inside {
		t.Fatalf("expected the date line itself to be Inside, got %v", got)
	}
	if got := relPosOf(idx, 51.2505, 179.998, true); got != Outside {
		t.Fatalf("expected a point west of the polygon to be Outside, got %v", got)
	}
}

// TestSegmentsRelPos pins the way-against-polygon test: a way with an end
// point inside counts, and one that stays outside does not.
func TestSegmentsRelPos(t *testing.T) {
	areas := NewTileIndex()
	square(areas, 0, 51.25, 51.251, 7.15, 7.151)
	areas.Propagate()

	crossing := NewTileIndex()
	crossing.Add(0, []QuadCoord{QuadCoordOf(51.2505, 7.1505), QuadCoordOf(51.26, 7.16)})
	outside := NewTileIndex()
	outside.Add(0, []QuadCoord{QuadCoordOf(51.26, 7.16), QuadCoordOf(51.27, 7.17)})

	if !anyTileNotOutside(areas, crossing) {
		t.Fatal("expected a way with an end point inside to count")
	}
	if anyTileNotOutside(areas, outside) {
		t.Fatal("expected a way that stays outside not to count")
	}
}

func anyTileNotOutside(areas, ways *TileIndex) bool {
	for _, idx := range ways.Indexes() {
		for _, ref := range ways.Refs(idx) {
			if areas.SegmentsRelPos(idx, ways.Segments(idx, ref)) != Outside {
				return true
			}
		}
	}
	return false
}

// TestGreatCircleLatOf pins Great_Circle::lat_of on a meridian-to-meridian
// arc: the great circle through two points on the equator stays on it.
func TestGreatCircleLatOf(t *testing.T) {
	gc := newGreatCircle(0, 10, 0, 20)
	if got := gc.latOf(15); got < -1e-9 || got > 1e-9 {
		t.Fatalf("expected an equatorial arc to stay on the equator, got %v", got)
	}
}
