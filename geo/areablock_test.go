package geo

import "testing"

// TestIndexRoundTrip pins the quadtile pair: a coordinate that goes into an
// index and an offset must come back out of them unchanged.
func TestIndexRoundTrip(t *testing.T) {
	for _, p := range []Point{
		{Lat: 0, Lon: 0},
		{Lat: 51.5, Lon: -0.125},
		{Lat: -33.86, Lon: 151.21},
		{Lat: 90, Lon: 180},
		{Lat: -90, Lon: -180},
	} {
		ilat := ILat(p.Lat)
		ilon := ILon(p.Lon)
		upper := LLUpper(ilat, ilon)
		lower := LLLower(ilat, ilon)
		if got := ILatOf(upper, lower); got != ilat {
			t.Errorf("%v: latitude came back as %d, want %d", p, got, ilat)
		}
		if got := ILonOf(upper, lower); got != ilon {
			t.Errorf("%v: longitude came back as %d, want %d", p, got, ilon)
		}
	}
}

// TestCalcAlignedSegmentsStaysInOneTile pins that an edge shorter than a tile
// is one segment, and that both of its end points carry the same tile index.
func TestCalcAlignedSegmentsStaysInOneTile(t *testing.T) {
	var segments []AlignedSegment
	if wraps := CalcAlignedSegmentsDeg(&segments, 0, 0, 0, 0.05); wraps {
		t.Fatalf("a short edge must not count as one that crosses the date line")
	}
	if len(segments) != 1 {
		t.Fatalf("expected one segment, got %d", len(segments))
	}
	if segments[0].Upper != LLUpper(ILat(0), ILon(0))&0xffffff00 {
		t.Errorf("segment sits in tile %#x, want the tile of 0/0", segments[0].Upper)
	}
}

// TestCalcAlignedSegmentsCutsAtTileBorders pins the cut itself: an edge that
// spans several tile rows becomes one segment per row.
func TestCalcAlignedSegmentsCutsAtTileBorders(t *testing.T) {
	var segments []AlignedSegment
	CalcAlignedSegmentsDeg(&segments, 0, 0, 1, 0)
	if len(segments) < 9 {
		t.Fatalf("a one-degree edge spans about ten 0x100000 rows, got %d segments", len(segments))
	}
	seen := map[uint32]bool{}
	for _, s := range segments {
		if seen[s.Upper] {
			t.Fatalf("tile %#x holds two pieces of the same edge", s.Upper)
		}
		seen[s.Upper] = true
	}
}

// TestCalcAlignedSegmentsReportsDateLine pins the branch that made
// polygon_query case 2 disagree: an edge whose two ends are on opposite sides
// of the date line is cut there, not drawn the long way round.
func TestCalcAlignedSegmentsReportsDateLine(t *testing.T) {
	var segments []AlignedSegment
	if !CalcAlignedSegmentsDeg(&segments, 49.75, -119.25, 78.875, 103.5) {
		t.Fatalf("an edge from 119.25W to 103.5E must count as crossing the date line")
	}
	if len(segments) == 0 {
		t.Fatalf("the date-line branch produced no segments")
	}
}

// TestCheckAreaBlockBorderIsHit pins the three answers of the point test on
// one horizontal chain: on it, north of it, and south of it.
func TestCheckAreaBlockBorderIsHit(t *testing.T) {
	var segments []AlignedSegment
	CalcAlignedSegmentsDeg(&segments, 0, 0, 0, 0.05)
	seg := segments[0]
	block := AreaBlock{Coors: []uint64{seg.LowerA, seg.LowerB}}

	cases := []struct {
		lat, lon float64
		want     int
	}{
		{0, 0.025, HIT},
		{0.01, 0.025, ToggleEast | ToggleWest},
		{-0.01, 0.025, 0},
	}
	for _, c := range cases {
		got := CheckAreaBlock(seg.Upper, block, ILat(c.lat), ILon(c.lon))
		if got != c.want {
			t.Errorf("point %v/%v against the chain: got %d, want %d", c.lat, c.lon, got, c.want)
		}
	}
}

// TestAddSegmentBlocksClosesTheRowToTheNorth pins add_segment_blocks: the
// border of a polygon taller than one tile row leaves the row of segments
// with a gap that a point-in-area test cannot read, and the closing segment
// added to the row above is what fills it.
func TestAddSegmentBlocksClosesTheRowToTheNorth(t *testing.T) {
	// A square of about five tile rows, so that its inner rows hold nothing
	// but the two vertical border pieces.
	corners := []Point{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 0.5}, {Lat: 0.5, Lon: 0.5}, {Lat: 0.5, Lon: 0}}
	var segments []AlignedSegment
	for i := range corners {
		next := corners[(i+1)%len(corners)]
		CalcAlignedSegmentsDeg(&segments, corners[i].Lat, corners[i].Lon, next.Lat, next.Lon)
	}

	closed := AddSegmentBlocks(segments)
	if len(closed) <= len(segments) {
		t.Fatalf("expected closing segments to be added, got %d from %d", len(closed), len(segments))
	}

	// The tile indices must still come out grouped and ascending, which is
	// what the walk over them assumes.
	seen := map[uint32]bool{}
	last := uint32(0)
	for i, s := range closed {
		if i > 0 && s.Upper != last {
			if seen[s.Upper] {
				t.Fatalf("tile %#x appears in two groups", s.Upper)
			}
			if s.Upper < last {
				t.Fatalf("tile %#x follows the bigger tile %#x", s.Upper, last)
			}
		}
		seen[s.Upper] = true
		last = s.Upper
	}
}
