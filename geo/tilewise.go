// This file (tilewise.go) is the second half of the C++ engine's polygon
// machinery, and it is the half that answers "is this point inside this
// *closed way*". areablock.go holds the other half, the one that works on a
// prepared area in the area database (`Area_Block` rows, 0x100000-wide
// tiles). This one works on a way that is still only a way, cut into
// 0x10000-wide tiles at query time, and it is what makes an area usable
// without an area database ever existing.
//
// It is a bit-for-bit port of data/tilewise_geometry.h, which is one header
// with no .cc file:
//
//   - Segment (tilewise_geometry.h:149-185) -> TileSegment;
//   - touched_index (117-146) -> touchedIndex;
//   - make_entries (188-215) -> makeEntries;
//   - calculate_auxiliary_points (218-330) -> calcAuxiliaryPoints;
//   - calculate_south_north_sequence (333-371) -> calcSouthNorthSequence;
//   - Great_Circle (core/geometry.h:603-658) -> greatCircle;
//   - eastern_sw_is_inside (631-648), northern_sw_is_inside (651-662);
//   - rel_pos_ilat_ilon (665-810) -> relPosInBlock;
//   - rel_position(idx, segment, block) (813-880) -> segmentRelPosInBlock;
//   - Tilewise_Const_Area_Iterator (514-628, 909-932, 959-975, 1002-1023)
//     and Tilewise_Way_Iterator (1067-1189) -> TileIndex.
//
// # What the algorithm is
//
// Each closed way is cut into pieces, one per 0x10000-by-0x10000 tile of the
// integer coordinate grid. A point's inside-ness is then the parity of the
// border crossings along an L-shaped path: east along the tile's southern
// edge from the tile's south-west corner to the point's longitude, then north
// to the point. The parity at the south-west corner itself is carried in from
// the tile to the west (`sw_is_inside`), which is why the tiles must be
// walked in ascending index order and why a tile with no segment at all can
// still report "inside".
//
// # Where this port differs, and why
//
// The C++ classes are streaming iterators: refill() reads only as many ways
// as it needs to answer the current tile, because in the real engine the ways
// arrive from a Block_Backend range scan. TileIndex builds every tile up
// front instead. Nothing in this rewrite streams (PLAN.md Phase 1: there is
// no tile index in the store, every statement full-scans), and refill()'s
// own contract is that all ways touching a tile are loaded before that tile
// is answered, so the two agree on every answer.
//
// Tilewise_Area_Iterator::set_limits (438-442), the latitude band that
// coord_query.cc:349 and :372 install, is not ported for the same reason. It
// suppresses propagate_inside_flag outside the band of the points being
// asked about, and propagation only ever writes east (same row) or north
// (only from the column west of -180 degrees, which the guard lets through
// up to maxlat). So the band changes how much work happens, not what any
// point in the band is told.
//
// The C++ orders the blocks inside one tile by the address of the
// Way_Skeleton (Full_Way_Ref::operator<, 397-401). This port orders them by
// the caller's own reference number. The order is not observable: every
// caller either takes the first "inside" answer, or asks each block
// separately.
package geo

import (
	"math"
	"sort"
)

// RelPos is Tilewise_Area_Iterator::Relative_Position
// (tilewise_geometry.h:378).
type RelPos int

const (
	Outside RelPos = iota
	Inside
	Border
)

// TileSegment is Segment (tilewise_geometry.h:149-185): one piece of a
// polygon edge, with its two ends sorted west to east.
type TileSegment struct {
	ILatWest uint32
	ILonWest int32
	ILatEast uint32
	ILonEast int32
}

// newTileSegment is Segment::populate (tilewise_geometry.h:163-179).
func newTileSegment(ilatLhs uint32, ilonLhs int32, ilatRhs uint32, ilonRhs int32) TileSegment {
	if ilonLhs < ilonRhs {
		return TileSegment{ILatWest: ilatLhs, ILonWest: ilonLhs, ILatEast: ilatRhs, ILonEast: ilonRhs}
	}
	return TileSegment{ILatWest: ilatRhs, ILonWest: ilonRhs, ILatEast: ilatLhs, ILonEast: ilonLhs}
}

// TileBlock is Tilewise_Area_Iterator::Index_Block
// (tilewise_geometry.h:380-386): one way's pieces inside one tile, plus the
// parity carried in from the tile to the west.
type TileBlock struct {
	Segments   []TileSegment
	SWIsInside bool
}

// QuadCoordOf packs a coordinate in degrees the way the C++ engine's node
// store holds it: an index and an offset inside it.
func QuadCoordOf(lat, lon float64) QuadCoord {
	ilat, ilon := ILat(lat), ILon(lon)
	return QuadCoord{Upper: LLUpper(ilat, ilon), Lower: LLLower(ilat, ilon)}
}

// TileIndex is the tile decomposition of a group of polylines, each named by
// a reference number the caller chooses. It stands for both
// Tilewise_Const_Area_Iterator (whose polylines are closed ways used as
// areas) and Tilewise_Way_Iterator (whose polylines are the ways being
// tested against them).
type TileIndex struct {
	blocks map[uint32]map[int]*TileBlock
}

// NewTileIndex returns an empty index.
func NewTileIndex() *TileIndex {
	return &TileIndex{blocks: map[uint32]map[int]*TileBlock{}}
}

// Add cuts one polyline into tiles under the reference ref, which is
// make_entries (tilewise_geometry.h:188-215) with this file's own collector.
func (t *TileIndex) Add(ref int, geom []QuadCoord) {
	makeEntries(func(idx uint32, s TileSegment) {
		t.blockFor(idx, ref).Segments = append(t.blockFor(idx, ref).Segments, s)
	}, geom)
}

func (t *TileIndex) blockFor(idx uint32, ref int) *TileBlock {
	byRef, ok := t.blocks[idx]
	if !ok {
		byRef = map[int]*TileBlock{}
		t.blocks[idx] = byRef
	}
	block, ok := byRef[ref]
	if !ok {
		block = &TileBlock{}
		byRef[ref] = block
	}
	return block
}

// Indexes returns every tile the index holds, in ascending order.
func (t *TileIndex) Indexes() []uint32 {
	result := make([]uint32, 0, len(t.blocks))
	for idx := range t.blocks {
		result = append(result, idx)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}

// Refs returns the reference numbers present in one tile, in ascending order.
func (t *TileIndex) Refs(idx uint32) []int {
	byRef := t.blocks[idx]
	result := make([]int, 0, len(byRef))
	for ref := range byRef {
		result = append(result, ref)
	}
	sort.Ints(result)
	return result
}

// Segments returns one reference's pieces inside one tile.
func (t *TileIndex) Segments(idx uint32, ref int) []TileSegment {
	if block := t.blocks[idx][ref]; block != nil {
		return block.Segments
	}
	return nil
}

// Propagate is the sw_is_inside walk: Tilewise_Const_Area_Iterator::next
// calling propagate_inside_flag before it leaves each tile
// (tilewise_geometry.h:546-552 and 959-975). It must run once, after every
// polygon is added and before any point is tested. It adds tiles: a tile
// that the border does not touch but that lies inside a polygon holds no
// segment and is reached only this way.
func (t *TileIndex) Propagate() {
	order := t.Indexes()
	for i := 0; i < len(order); i++ {
		idx := order[i]
		south := ILatOf(idx, 0)
		west := ILonOf(idx, 0)

		for _, ref := range t.Refs(idx) {
			block := t.blocks[idx][ref]
			if easternSWIsInside(block, south, west) {
				target := LLUpper(south, west+0x10000)
				order = t.markInside(order, target, ref)
			}
			if west < -1800000000 && northernSWIsInside(block) {
				target := LLUpper(south+0x10000, west)
				order = t.markInside(order, target, ref)
			}
		}
	}
}

// markInside sets sw_is_inside on one block of a tile ahead of the walk,
// inserting that tile into the walk order when it is new. Appending is enough:
// the target of a propagation is always east or north of the tile the walk is
// on, so its index is always the bigger one and its place in the order is
// always later than the current position.
func (t *TileIndex) markInside(order []uint32, target uint32, ref int) []uint32 {
	_, known := t.blocks[target]
	t.blockFor(target, ref).SWIsInside = true
	if known {
		return order
	}
	p := sort.Search(len(order), func(k int) bool { return order[k] >= target })
	order = append(order, 0)
	copy(order[p+1:], order[p:])
	order[p] = target
	return order
}

// PointRelPos is Tilewise_Const_Area_Iterator::rel_pos_ilat_ilon
// (tilewise_geometry.h:1002-1023): where a point sits relative to the whole
// group of polygons. idx and lower are the point's own index and offset, so
// the tile is the point's own.
func (t *TileIndex) PointRelPos(idx, lower uint32, acceptBorder bool) RelPos {
	latP := ILatOf(idx, lower)
	lonP := ILonOf(idx, lower)
	south := ILatOf(idx, 0)
	west := ILonOf(idx, 0)
	if latP < south || latP-south > 65535 || lonP < west || lonP-west > 65535 {
		return Outside
	}
	for _, ref := range t.Refs(idx) {
		switch relPosInBlock(latP, lonP, t.blocks[idx][ref], south, west) {
		case Inside:
			return Inside
		case Border:
			if acceptBorder {
				return Border
			}
		}
	}
	return Outside
}

// CoveringRefs is Tilewise_Area_Iterator::move_covering_ways
// (tilewise_geometry.h:1026-1063) without the moving: the references whose
// polygon covers the point, the border counted as covered.
func (t *TileIndex) CoveringRefs(idx, lower uint32) []int {
	latP := ILatOf(idx, lower)
	lonP := ILonOf(idx, lower)
	south := ILatOf(idx, 0)
	west := ILonOf(idx, 0)

	var result []int
	for _, ref := range t.Refs(idx) {
		if relPosInBlock(latP, lonP, t.blocks[idx][ref], south, west) != Outside {
			result = append(result, ref)
		}
	}
	return result
}

// SegmentsRelPos is Tilewise_Const_Area_Iterator::rel_position
// (tilewise_geometry.h:909-932): where a group of way pieces, all inside the
// tile idx, sits relative to the polygons of this index.
//
// The C++ takes an accept_border parameter and never reads it; the two call
// sites in area_query.cc:209 and :249 both pass true. Left out here.
func (t *TileIndex) SegmentsRelPos(idx uint32, segments []TileSegment) RelPos {
	south := ILatOf(idx, 0)
	west := ILonOf(idx, 0)
	refs := t.Refs(idx)

	for _, seg := range segments {
		if t.pointRelPosInTile(idx, seg.ILatWest, seg.ILonWest, south, west, refs) == Inside {
			return Inside
		}
		if t.pointRelPosInTile(idx, seg.ILatEast, seg.ILonEast, south, west, refs) == Inside {
			return Inside
		}
		for _, ref := range refs {
			if result := segmentRelPosInBlock(idx, seg, t.blocks[idx][ref]); result != Outside {
				return result
			}
		}
	}
	return Outside
}

// pointRelPosInTile is PointRelPos for a point given as a coordinate pair
// rather than an index and an offset, with accept_border false — the shape
// rel_position (tilewise_geometry.h:914-919) asks for.
func (t *TileIndex) pointRelPosInTile(idx uint32, latP uint32, lonP int32, south uint32, west int32, refs []int) RelPos {
	if latP < south || latP-south > 65535 || lonP < west || lonP-west > 65535 {
		return Outside
	}
	for _, ref := range refs {
		if relPosInBlock(latP, lonP, t.blocks[idx][ref], south, west) == Inside {
			return Inside
		}
	}
	return Outside
}

// ---------------------------------------------------------------------
// The tile decomposition
// ---------------------------------------------------------------------

// segmentCollector is the Segment_Collector template parameter
// (tilewise_geometry.h:458-469).
type segmentCollector func(idx uint32, s TileSegment)

// makeEntries is make_entries (tilewise_geometry.h:188-215).
func makeEntries(push segmentCollector, geom []QuadCoord) {
	if len(geom) == 0 {
		return
	}
	for i := 1; i < len(geom); i++ {
		if geom[i].Upper == geom[i-1].Upper {
			push(geom[i].Upper, segmentOf(geom[i-1], geom[i]))
			continue
		}
		extraIdx := touchedIndex(geom[i-1], geom[i])
		if extraIdx == 0xff {
			calcAuxiliaryPoints(push, geom[i-1], geom[i])
			continue
		}
		push(geom[i-1].Upper, segmentOf(geom[i-1], geom[i]))
		push(geom[i].Upper, segmentOf(geom[i-1], geom[i]))
		if extraIdx != 0 {
			push(extraIdx, segmentOf(geom[i-1], geom[i]))
		}
	}
}

// segmentOf is Segment's Quad_Coord constructor (tilewise_geometry.h:156-161).
func segmentOf(lhs, rhs QuadCoord) TileSegment {
	return newTileSegment(
		ILatOf(lhs.Upper, lhs.Lower), ILonOf(lhs.Upper, lhs.Lower),
		ILatOf(rhs.Upper, rhs.Lower), ILonOf(rhs.Upper, rhs.Lower))
}

// touchedIndex is touched_index (tilewise_geometry.h:117-146): the one extra
// tile an edge between two neighbouring tiles passes through, 0 for none, and
// 0xff for "this edge needs the full auxiliary-point computation".
func touchedIndex(lhs, rhs QuadCoord) uint32 {
	latLhs := ILatOf(lhs.Upper, lhs.Lower) >> 16
	lonLhs := ILonOf(lhs.Upper, lhs.Lower) >> 16
	latRhs := ILatOf(rhs.Upper, rhs.Lower) >> 16
	lonRhs := ILonOf(rhs.Upper, rhs.Lower) >> 16

	if latLhs == latRhs && absInt32(lonRhs-lonLhs) <= 1 {
		return 0
	}
	if lonLhs == lonRhs && (latRhs-latLhs <= 1 || latLhs-latRhs <= 1) {
		return 0
	}
	if (latRhs-latLhs <= 1 || latLhs-latRhs <= 1) && absInt32(lonRhs-lonLhs) <= 1 {
		// The C++ reuses the same four names here for the unshifted values.
		fullLatLhs := ILatOf(lhs.Upper, lhs.Lower)
		fullLonLhs := ILonOf(lhs.Upper, lhs.Lower)
		fullLatRhs := ILatOf(rhs.Upper, rhs.Lower)
		fullLonRhs := ILonOf(rhs.Upper, rhs.Lower)

		lonBoundary := int32(uint32(maxInt32(fullLonLhs, fullLonRhs)) & 0xffff0000)
		latBoundary := toUint32(
			(float64(fullLatRhs)-float64(fullLatLhs))*
				float64(lonBoundary-fullLonLhs)/float64(fullLonRhs-fullLonLhs) +
				float64(fullLatLhs))

		missingLon := fullLonLhs
		if fullLatLhs < fullLatRhs {
			if latBoundary < fullLatRhs&0xffff0000 {
				missingLon = fullLonRhs
			} else {
				missingLon = fullLonLhs
			}
		} else {
			if latBoundary < fullLatLhs&0xffff0000 {
				missingLon = fullLonLhs
			} else {
				missingLon = fullLonRhs
			}
		}
		return LLUpper(latBoundary, missingLon)
	}
	return 0xff
}

// calcSouthNorthSequence is calculate_south_north_sequence
// (tilewise_geometry.h:333-371): it cuts an edge at every latitude tile
// border and files each piece under the tile row it belongs to.
func calcSouthNorthSequence(push segmentCollector, latLhs uint32, lonLhs int32, latRhs uint32, lonRhs int32) {
	if latLhs&0xffff0000 == latRhs&0xffff0000 {
		push(LLUpper(latLhs, lonLhs), newTileSegment(latLhs, lonLhs, latRhs, lonRhs))
		return
	}

	if latRhs < latLhs {
		latLhs, latRhs = latRhs, latLhs
		lonLhs, lonRhs = lonRhs, lonLhs
	}
	minLon := minInt32(lonLhs, lonRhs)

	iLat := (latLhs & 0xffff0000) + 0x10000
	iLon := interpolateLon(lonLhs, lonRhs, latLhs, latRhs, iLat)
	push(LLUpper(latLhs, minLon), newTileSegment(latLhs, lonLhs, iLat, iLon))

	for iLat+0x10000 < latRhs {
		lastILat, lastILon := iLat, iLon
		iLat += 0x10000
		iLon = interpolateLon(lonLhs, lonRhs, latLhs, latRhs, iLat)
		push(LLUpper(lastILat, minLon), newTileSegment(lastILat, lastILon, iLat, iLon))
	}

	push(LLUpper(iLat, minLon), newTileSegment(iLat, iLon, latRhs, lonRhs))
}

// interpolateLon is the longitude on the edge at latitude iLat, the
// expression calculate_south_north_sequence writes twice
// (tilewise_geometry.h:352 and :362). The C++ adds a double to an int32 and
// stores the sum in an int32, so the result truncates toward zero.
func interpolateLon(lonLhs, lonRhs int32, latLhs, latRhs, iLat uint32) int32 {
	return int32(float64(lonLhs) +
		(float64(iLat)-float64(latLhs))/float64(int32(latRhs)-int32(latLhs))*float64(lonRhs-lonLhs))
}

// calcAuxiliaryPoints is calculate_auxiliary_points
// (tilewise_geometry.h:218-330): the general case, for an edge that leaves
// its tile's own neighbourhood. It follows the great circle between the two
// ends, cuts it at every longitude tile border, and hands each piece to
// calcSouthNorthSequence.
func calcAuxiliaryPoints(push segmentCollector, lhs, rhs QuadCoord) {
	latLhs := ILatOf(lhs.Upper, lhs.Lower)
	lonLhs := ILonOf(lhs.Upper, lhs.Lower)
	latRhs := ILatOf(rhs.Upper, rhs.Lower)
	lonRhs := ILonOf(rhs.Upper, rhs.Lower)

	if uint32(lonLhs)&0xffff0000 == uint32(lonRhs)&0xffff0000 {
		calcSouthNorthSequence(push, latLhs, lonLhs, latRhs, lonRhs)
		return
	}

	gc := newGreatCircle(
		LatOf(latLhs), LonOf(lonLhs),
		LatOf(latRhs), LonOf(lonRhs))
	minQ, maxQ := lhs, rhs
	if lonRhs < lonLhs {
		minQ, maxQ = rhs, lhs
	}
	iILon := ILonOf(minQ.Upper, minQ.Lower)
	iLonMax := ILonOf(maxQ.Upper, maxQ.Lower)

	switch {
	case int64(iLonMax)-int64(iILon) < 1800000000:
		iILat := ILat(gc.latOf(LonOf(nextLonBorder(iILon))))
		calcSouthNorthSequence(push,
			ILatOf(minQ.Upper, minQ.Lower), iILon, iILat, nextLonBorder(iILon))
		for iILon = nextLonBorder(iILon); iILon+0x10000 < iLonMax; iILon += 0x10000 {
			lastILat := iILat
			iILat = ILat(gc.latOf(LonOf(iILon + 0x10000)))
			calcSouthNorthSequence(push, lastILat, iILon, iILat, iILon+0x10000)
		}
		calcSouthNorthSequence(push, iILat, iILon, ILatOf(maxQ.Upper, maxQ.Lower), iLonMax)

	case iLonMax-iILon == 1800000000:
		iLatMin := uint64(ILatOf(minQ.Upper, minQ.Lower))
		iLatMax := uint64(ILatOf(maxQ.Upper, maxQ.Lower))
		if iLatMin+iLatMax > 2*910000000 {
			calcSouthNorthSequence(push, uint32(iLatMin), iILon, 1810000000, iILon)
			calcSouthNorthSequence(push, uint32(iLatMax), iLonMax, 1810000000, iLonMax)
		} else {
			calcSouthNorthSequence(push, 10000000, iILon, uint32(iLatMin), iILon)
			calcSouthNorthSequence(push, 10000000, iLonMax, uint32(iLatMax), iLonMax)
		}

	default:
		// The edge crosses the date line. The C++ walks the western piece to
		// -180 degrees, then the eastern piece to +180 degrees, and closes the
		// second with a one-unit segment exactly on the border.
		// `x &^ 0xffff` is the C++'s `x & 0xffff0000` on a two's-complement
		// int32, and it keeps the sign of a negative longitude.
		if iILon&^0xffff == -1800000000&^0xffff {
			calcSouthNorthSequence(push,
				ILat(gc.latOf(-180.)), -1800000000, ILatOf(minQ.Upper, minQ.Lower), iILon)
		} else {
			iILat := ILat(gc.latOf(-180.))
			westEnd := iILon
			iILon = -1800000000
			calcSouthNorthSequence(push,
				ILatOf(minQ.Upper, minQ.Lower), iILon, iILat, nextLonBorder(iILon))
			for iILon = nextLonBorder(iILon); iILon+0x10000 < westEnd; iILon += 0x10000 {
				lastILat := iILat
				iILat = ILat(gc.latOf(LonOf(iILon + 0x10000)))
				calcSouthNorthSequence(push, lastILat, iILon, iILat, iILon+0x10000)
			}
			calcSouthNorthSequence(push, iILat, iILon, ILatOf(minQ.Upper, minQ.Lower), westEnd)
		}

		if iLonMax&^0xffff == 1800000000&^0xffff {
			antiLat := ILat(gc.latOf(180.))
			calcSouthNorthSequence(push,
				ILatOf(maxQ.Upper, maxQ.Lower), iLonMax, antiLat, 1800000000)
			push(LLUpper(antiLat, 1800000000),
				newTileSegment(antiLat, 1800000000, antiLat, 1800000001))
		} else {
			iILon = iLonMax
			iILat := ILat(gc.latOf(LonOf(nextLonBorder(iILon))))
			calcSouthNorthSequence(push,
				ILatOf(maxQ.Upper, maxQ.Lower), iILon, iILat, nextLonBorder(iILon))
			for iILon = nextLonBorder(iILon); iILon+0x10000 < 1800000000; iILon += 0x10000 {
				lastILat := iILat
				iILat = ILat(gc.latOf(LonOf(iILon + 0x10000)))
				calcSouthNorthSequence(push, lastILat, iILon, iILat, iILon+0x10000)
			}
			antiLat := ILat(gc.latOf(180.))
			calcSouthNorthSequence(push, iILat, iILon, antiLat, 1800000000)
			push(LLUpper(antiLat, 1800000000),
				newTileSegment(antiLat, 1800000000, antiLat, 1800000001))
		}
	}
}

// nextLonBorder is the C++'s `(i_ilon & 0xffff0000) + 0x10000`, which it
// computes in unsigned arithmetic and stores back into an int32.
func nextLonBorder(ilon int32) int32 {
	return int32(uint32(ilon)&0xffff0000 + 0x10000)
}

// ---------------------------------------------------------------------
// The point-in-polygon test
// ---------------------------------------------------------------------

// easternSWIsInside is eastern_sw_is_inside (tilewise_geometry.h:631-648):
// the parity at the south-west corner of the tile to the east.
func easternSWIsInside(block *TileBlock, south uint32, west int32) bool {
	isInside := block.SWIsInside
	for _, it := range block.Segments {
		if (it.ILatWest <= south) != (it.ILatEast <= south) {
			isectLon := southCrossingLon(it, south)
			if float64(west) <= isectLon && isectLon < float64(west+0x10000) {
				isInside = !isInside
			}
		}
	}
	return isInside
}

// northernSWIsInside is northern_sw_is_inside (tilewise_geometry.h:651-662).
func northernSWIsInside(block *TileBlock) bool {
	isInside := block.SWIsInside
	for _, it := range block.Segments {
		if it.ILonWest == -1800000000 && it.ILonEast != -1800000000 {
			isInside = !isInside
		}
	}
	return isInside
}

// southCrossingLon is the longitude where a segment crosses the latitude
// `south`, the expression tilewise_geometry.h writes at :639, :707 and :767.
func southCrossingLon(it TileSegment, south uint32) float64 {
	return float64(it.ILonWest) +
		(float64(south)-float64(it.ILatWest))*float64(it.ILonEast-it.ILonWest)/
			float64(int32(it.ILatEast)-int32(it.ILatWest))
}

// crossingLat is the latitude where a segment crosses the longitude lonP,
// the expression tilewise_geometry.h writes at :694, :727, :753 and :782.
func crossingLat(it TileSegment, lonP int32) float64 {
	return float64(it.ILatWest) +
		(float64(lonP)-float64(it.ILonWest))*float64(int32(it.ILatEast)-int32(it.ILatWest))/
			float64(it.ILonEast-it.ILonWest)
}

// relPosInBlock is ::rel_pos_ilat_ilon (tilewise_geometry.h:665-810): where a
// point sits relative to one polygon inside one tile. The parity starts at
// the tile's south-west corner and counts the crossings of the L-shaped path
// to the point; a crossing within half a unit of the point is a border hit.
func relPosInBlock(latP uint32, lonP int32, block *TileBlock, south uint32, west int32) RelPos {
	isInside := block.SWIsInside

	for _, it := range block.Segments {
		switch {
		case it.ILatWest > south && it.ILatEast > south:
			// A northern segment, not touching the southern boundary.
			switch {
			case it.ILonWest == lonP:
				if it.ILatWest == latP {
					return Border
				}
				if it.ILonWest == it.ILonEast {
					if minUint32(it.ILatWest, it.ILatEast) <= latP && latP <= maxUint32(it.ILatWest, it.ILatEast) {
						return Border
					}
				} else if it.ILatWest < latP {
					isInside = !isInside
				}
			case it.ILonEast == lonP:
				if it.ILatEast == latP {
					return Border
				}
			case it.ILonWest < lonP && lonP < it.ILonEast:
				isectLat := crossingLat(it, lonP)
				if isectLat-.5 < float64(latP) {
					if float64(latP) < isectLat+.5 {
						return Border
					}
					isInside = !isInside
				}
			}

		case (it.ILatWest <= south) != (it.ILatEast <= south):
			isectLon := southCrossingLon(it, south)
			if float64(west) <= isectLon && isectLon < float64(west+0x10000) {
				if it.ILatWest <= south {
					if it.ILonEast <= lonP {
						if it.ILonEast == lonP {
							if it.ILatEast == latP {
								return Border
							}
							if it.ILonWest == it.ILonEast && latP <= it.ILatEast {
								return Border
							}
						}
						isInside = !isInside
					} else if isectLon < float64(lonP) {
						isectLat := crossingLat(it, lonP)
						if float64(latP) < isectLat+.5 {
							if isectLat-.5 < float64(latP) {
								return Border
							}
							isInside = !isInside
						}
					}
				} else {
					if isectLon <= float64(lonP) {
						if isectLon == float64(lonP) {
							if latP == south {
								return Border
							}
							if isectLon == float64(it.ILonWest) && latP <= it.ILatWest {
								return Border
							}
						}
						isInside = !isInside
					} else if it.ILonWest <= lonP {
						isectLat := crossingLat(it, lonP)
						if isectLat-.5 < float64(latP) {
							if float64(latP) < isectLat+.5 {
								return Border
							}
							isInside = !isInside
						}
					}
				}
			} else {
				// A northern segment, handled as above.
				switch {
				case it.ILonWest == lonP:
					if it.ILatWest == latP {
						return Border
					}
					// Here it.ILonWest == lonP implies south < it.ILatWest.
					if it.ILatWest < latP {
						isInside = !isInside
					}
				case it.ILonEast == lonP:
					if it.ILatEast == latP {
						return Border
					}
				case it.ILonWest < lonP && lonP < it.ILonEast:
					isectLat := crossingLat(it, lonP)
					if isectLat-.5 < float64(latP) {
						if float64(latP) < isectLat+.5 {
							return Border
						}
						isInside = !isInside
					}
				}
			}

		case it.ILatWest == south && it.ILatEast == south:
			// A segment on the southern boundary.
			if latP == south && it.ILonWest <= lonP && lonP <= it.ILonEast {
				return Border
			}
			if it.ILonWest == -1800000000 {
				isInside = !isInside
			}
		}
	}

	if isInside {
		return Inside
	}
	return Outside
}

// segmentRelPosInBlock is ::rel_position (tilewise_geometry.h:813-880): where
// one piece of a way sits relative to one polygon inside one tile. It reports
// inside when the two cross properly; when they only touch, it tests the
// midpoint of each part the touches divide the piece into.
func segmentRelPosInBlock(idx uint32, segment TileSegment, block *TileBlock) RelPos {
	type coord struct {
		lat uint32
		lon int32
	}
	var touching []coord

	for _, ait := range block.Segments {
		if !(ait.ILonWest <= segment.ILonEast && segment.ILonWest <= ait.ILonEast) {
			continue
		}
		// The scalar products of both ends of one segment with the other
		// segment's direction. Different signs mean the intersection of the
		// two lines is inside the segment.
		scalAitWest := (float64(ait.ILatWest)-float64(segment.ILatWest))*float64(segment.ILonEast-segment.ILonWest) -
			float64(ait.ILonWest-segment.ILonWest)*(float64(segment.ILatEast)-float64(segment.ILatWest))
		scalAitEast := (float64(ait.ILatEast)-float64(segment.ILatWest))*float64(segment.ILonEast-segment.ILonWest) -
			float64(ait.ILonEast-segment.ILonWest)*(float64(segment.ILatEast)-float64(segment.ILatWest))
		if scalAitEast*scalAitWest > 0 {
			continue
		}

		scalItWest := (float64(segment.ILatWest)-float64(ait.ILatWest))*float64(ait.ILonEast-ait.ILonWest) -
			float64(segment.ILonWest-ait.ILonWest)*(float64(ait.ILatEast)-float64(ait.ILatWest))
		scalItEast := (float64(segment.ILatEast)-float64(ait.ILatWest))*float64(ait.ILonEast-ait.ILonWest) -
			float64(segment.ILonEast-ait.ILonWest)*(float64(ait.ILatEast)-float64(ait.ILatWest))
		if scalItEast*scalItWest > 0 {
			continue
		}

		switch {
		case scalAitWest == 0:
			touching = append(touching, coord{ait.ILatWest, ait.ILonWest})
			if scalAitEast == 0 {
				touching = append(touching, coord{ait.ILatEast, ait.ILonEast})
			}
		case scalAitEast == 0:
			touching = append(touching, coord{ait.ILatEast, ait.ILonEast})
		case scalItWest == 0:
			touching = append(touching, coord{segment.ILatWest, segment.ILonWest})
		case scalItEast != 0:
			return Inside
		}
	}

	if len(touching) == 0 {
		return Outside
	}

	touching = append(touching,
		coord{segment.ILatWest, segment.ILonWest},
		coord{segment.ILatEast, segment.ILonEast})
	sort.Slice(touching, func(i, j int) bool {
		if touching[i].lat != touching[j].lat {
			return touching[i].lat < touching[j].lat
		}
		return touching[i].lon < touching[j].lon
	})
	unique := touching[:0]
	for i, c := range touching {
		if i == 0 || c != unique[len(unique)-1] {
			unique = append(unique, c)
		}
	}
	touching = unique

	south := ILatOf(idx, 0)
	west := ILonOf(idx, 0)
	for i := 1; i < len(touching); i++ {
		midLat := uint32((uint64(touching[i-1].lat) + uint64(touching[i].lat)) / 2)
		midLon := int32((int64(touching[i-1].lon) + int64(touching[i].lon)) / 2)
		if relPosInBlock(midLat, midLon, block, south, west) == Inside {
			return Inside
		}
	}
	return Outside
}

// ---------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------

// greatCircle is Great_Circle (core/geometry.h:603-658): the great circle
// through two points, as the normal vector of its plane.
type greatCircle struct {
	orthoS  float64
	orthoCS float64
	orthoCC float64
}

func newGreatCircle(lhsLat, lhsLon, rhsLat, rhsLon float64) greatCircle {
	lhsS := math.Sin(lhsLat / 180. * math.Pi)
	lhsCos := math.Cos(lhsLat / 180. * math.Pi)
	lhsCS := lhsCos * math.Sin(lhsLon/180.*math.Pi)
	lhsCC := lhsCos * math.Cos(lhsLon/180.*math.Pi)

	rhsS := math.Sin(rhsLat / 180. * math.Pi)
	rhsCos := math.Cos(rhsLat / 180. * math.Pi)
	rhsCS := rhsCos * math.Sin(rhsLon/180.*math.Pi)
	rhsCC := rhsCos * math.Cos(rhsLon/180.*math.Pi)

	gc := greatCircle{
		orthoS:  lhsCS*rhsCC - lhsCC*rhsCS,
		orthoCS: lhsCC*rhsS - lhsS*rhsCC,
		orthoCC: lhsS*rhsCS - lhsCS*rhsS,
	}
	if (lhsLon < rhsLon && rhsLon-lhsLon > 180.) || (rhsLon < lhsLon && lhsLon-rhsLon < 180.) {
		gc.orthoS = -gc.orthoS
		gc.orthoCS = -gc.orthoCS
		gc.orthoCC = -gc.orthoCC
	}
	norm := math.Sqrt(gc.orthoS*gc.orthoS + gc.orthoCS*gc.orthoCS + gc.orthoCC*gc.orthoCC)
	if norm > 0 {
		gc.orthoS /= norm
		gc.orthoCS /= norm
		gc.orthoCC /= norm
	}
	return gc
}

// latOf is Great_Circle::lat_of (core/geometry.h:644-652).
func (g greatCircle) latOf(lon float64) float64 {
	gCC := g.orthoCC*math.Cos(lon/180.*math.Pi) + g.orthoCS*math.Sin(lon/180.*math.Pi)
	normProd := math.Sqrt(gCC*gCC + g.orthoS*g.orthoS)
	if gCC > normProd {
		return 90.
	}
	return math.Asin(gCC/normProd) / math.Pi * 180.
}

// toUint32 is the C++'s narrowing of a double to a uint32: it truncates
// toward zero and then keeps the low 32 bits.
func toUint32(v float64) uint32 { return uint32(int64(v)) }

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func minInt32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

func maxInt32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func minUint32(a, b uint32) uint32 {
	if a < b {
		return a
	}
	return b
}

func maxUint32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}
