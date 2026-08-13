// This file (areablock.go) is the tile-aligned polygon machinery of the C++
// engine, which polygon-query is built on and cannot be approximated away.
// It is a bit-for-bit port, because the arithmetic is what decides the
// answer:
//
//   - the quadtile index computations, core/index_computations.h:59-107 and
//     1218-1330 (ILat/ILon/LLUpper/LLLower/ILatOf/ILonOf);
//   - Area::calc_aligned_segments and its two helpers, core/type_area.h:34-215
//     (CalcAlignedSegments), which cut a polygon edge at every tile border and
//     also decide what an edge that crosses the date line covers;
//   - add_segment_blocks, statements/polygon_query.cc:161-221
//     (AddSegmentBlocks), which closes each tile row to the north;
//   - Coord_Query_Statement::check_area_block, statements/coord_query.cc:87-181
//     (CheckAreaBlock), the point-in-area test, which reports HIT for a point
//     exactly on the border;
//   - add_way_to_area_blocks, data/collect_members.cc:796-836
//     (AddWayToAreaBlocks), which cuts a way into the same tiles;
//   - intersects_inner and has_inner_points, statements/area_query.cc:649-819
//     (IntersectsInner/HasInnerPoints), the way-segment against area-segment
//     tests.
//
// geo.go's PointInPolygon stays where it is: statements/areaquery and
// statements/coordquery use it on a ring list, and this file is about one
// polygon given as raw lat/lon degrees.
//
// # Two integer quirks that this port keeps
//
// CalcAlignedSegments adds 3,600,000,000 to a longitude that is already
// negative and gives the sum, a uint64, to a parameter of type int32. The
// value is above 2^31 for most date-line edges, so the C++ silently wraps it
// and the split point of the edge moves. The result is a polygon that covers
// a different area than a correct computation would, and it is the area the
// C++ engine reports, so it is the area this port reports.
//
// orderedIntersectsInner subtracts one unsigned latitude from another before
// it makes a double of the difference, so a negative difference wraps to a
// value near 2^32. Kept for the same reason.
package geo

import (
	"math"
	"sort"
)

// The four bits Coord_Query_Statement::check_area_block and its callers use
// (coord_query.h:49-52). HIT means "exactly on the border".
const (
	HIT        = 1
	ToggleEast = 2
	ToggleWest = 4
	Intersect  = 8
)

// ILat converts a latitude in degrees to the engine's integer latitude,
// ::ilat (index_computations.h:1257-1260).
func ILat(lat float64) uint32 {
	return uint32((lat+91.0)*10000000 + 0.5)
}

// ILon converts a longitude in degrees to the engine's integer longitude,
// ::ilon (index_computations.h:1263-1266). The rounding term follows the
// sign, so that both directions round away from zero.
func ILon(lon float64) int32 {
	if lon > 0 {
		return int32(lon*10000000 + 0.5)
	}
	return int32(lon*10000000 - 0.5)
}

// LatOf is the inverse of ILat: ::lat(uint32 ilat)
// (index_computations.h:1294-1297).
func LatOf(ilat uint32) float64 { return float64(ilat)/10000000 - 91.0 }

// LonOf is the inverse of ILon: ::lon(int32 ilon)
// (index_computations.h:1325-1328).
func LonOf(ilon int32) float64 { return float64(ilon) / 10000000 }

// spread keeps the high 16 bits of v and moves them into the odd bit
// positions of the result, the inner half of ::ll_upper
// (index_computations.h:59-82).
func spread(v uint32) uint32 {
	v &= 0xffff0000
	v |= v >> 8
	v &= 0xff00ff00
	v |= v >> 4
	v &= 0xf0f0f0f0
	v |= v >> 2
	v &= 0xcccccccc
	v |= v >> 1
	v &= 0xaaaaaaaa
	return v
}

// LLUpper is ::ll_upper_ (index_computations.h:84-87): the interleaved index
// of a coordinate, with the longitude sign bit flipped so that the order is
// west to east.
func LLUpper(ilat uint32, ilon int32) uint32 {
	return (spread(ilat) | (spread(uint32(ilon)) >> 1)) ^ 0x40000000
}

// LLLower is ::ll_lower (index_computations.h:1237-1248): the low 16 bits of
// latitude and longitude interleaved.
func LLLower(ilat uint32, ilon int32) uint32 {
	var result uint32
	for i := uint(0); i < 16; i++ {
		result |= ((1 << i) & ilat) << (i + 1)
		result |= ((1 << i) & uint32(ilon)) << i
	}
	return result
}

// ILatOf is ::ilat(ll_upper, ll_lower) (index_computations.h:1270-1286): the
// integer latitude of an index/offset pair.
func ILatOf(upper, lower uint32) uint32 {
	u := upper & 0xaaaaaaaa
	u = (u | (u << 1)) & 0xcccccccc
	u = (u | (u << 2)) & 0xf0f0f0f0
	u = (u | (u << 4)) & 0xff00ff00
	u = (u | (u << 8)) & 0xffff0000

	l := lower & 0xaaaaaaaa
	l = (l | (l >> 1)) & 0x99999999
	l = (l | (l >> 2)) & 0x87878787
	l = (l | (l >> 4)) & 0x807f807f
	l = (l | (l >> 8)) & 0x80007fff
	l = (l | (l >> 16)) & 0x0000ffff

	return u | l
}

// ILonOf is ::ilon(ll_upper, ll_lower) (index_computations.h:1301-1317).
//
// A caller that passes only the low 8 bits of an index, as intersects_inner
// and has_inner_points do, gets a longitude that carries the 0x80000000 bias
// of the sign flip. Every comparison in those two functions is between two
// such values, so the bias cancels.
func ILonOf(upper, lower uint32) int32 {
	u := (upper ^ 0x40000000) & 0x55555555
	u = (u | (u << 1)) & 0x99999999
	u = (u | (u << 2)) & 0xe1e1e1e1
	u = (u | (u << 4)) & 0xfe01fe01
	u = (u | (u << 8)) & 0xfffe0001
	u = (u | (u << 16)) & 0xffff0000

	l := lower & 0x55555555
	l = (l | (l >> 1)) & 0x33333333
	l = (l | (l >> 2)) & 0x0f0f0f0f
	l = (l | (l >> 4)) & 0x00ff00ff
	l = (l | (l >> 8)) & 0x0000ffff

	return int32(u | l)
}

// AlignedSegment is Aligned_Segment (type_area.h:34-42): a piece of a polygon
// edge that stays inside one index tile. Upper is the tile, with its low 8
// bits cleared; each of the two end points keeps its own low 8 bits in bits
// 32-39 of its LowerA/LowerB word.
type AlignedSegment struct {
	Upper  uint32
	LowerA uint64
	LowerB uint64
}

// AreaBlock is Area_Block (type_area.h:309-327): an element id and a chain of
// packed coordinates. Each coordinate holds an offset in its low 32 bits and
// index bits above them; only the low 8 index bits are ever read.
type AreaBlock struct {
	ID    uint64
	Coors []uint64
}

// QuadCoord is Quad_Coord (type_node.h): one point as an index and an offset.
type QuadCoord struct {
	Upper uint32
	Lower uint32
}

// segmentFromLLQuad is Area::segment_from_ll_quad (type_area.h:48-61).
func segmentFromLLQuad(fromLat uint32, fromLon int32, toLat uint32, toLon int32) AlignedSegment {
	a := LLUpper(fromLat, fromLon)
	b := LLUpper(toLat, toLon)
	return AlignedSegment{
		Upper:  a & 0xffffff00,
		LowerA: uint64(LLLower(fromLat, fromLon)) | ((uint64(a) & 0xff) << 32),
		LowerB: uint64(LLLower(toLat, toLon)) | ((uint64(b) & 0xff) << 32),
	}
}

// proportion is Area::proportion (type_area.h:63-68): where a line from
// (clow,low) to (cup,up) stands when the first coordinate is cmid.
func proportion(clow, cmid, cup, low, up int32) int32 {
	if cup == clow {
		return low
	}
	return int32((int64(up)-int64(low))*(int64(cmid)-int64(clow))/(int64(cup)-int64(clow)) + int64(low))
}

// calcHorizAlignedSegments is Area::calc_horiz_aligned_segments
// (type_area.h:70-113): it cuts the edge at each 0x100000 latitude border.
func calcHorizAlignedSegments(out *[]AlignedSegment, fromLat uint32, fromLon int32, toLat uint32, toLon int32) {
	if fromLat&0xfff00000 == toLat&0xfff00000 {
		*out = append(*out, segmentFromLLQuad(fromLat, fromLon, toLat, toLon))
	} else if fromLat < toLat {
		splitLat := (fromLat & 0xfff00000) + 0x100000
		*out = append(*out, segmentFromLLQuad(fromLat, fromLon, splitLat-1,
			proportion(int32(fromLat), int32(splitLat), int32(toLat), fromLon, toLon)))
		for ; splitLat < toLat&0xfff00000; splitLat += 0x100000 {
			*out = append(*out, segmentFromLLQuad(
				splitLat, proportion(int32(fromLat), int32(splitLat), int32(toLat), fromLon, toLon),
				splitLat+0xfffff,
				proportion(int32(fromLat), int32(splitLat+0x100000), int32(toLat), fromLon, toLon)))
		}
		*out = append(*out, segmentFromLLQuad(
			splitLat, proportion(int32(fromLat), int32(splitLat), int32(toLat), fromLon, toLon),
			toLat, toLon))
	} else {
		splitLat := (toLat & 0xfff00000) + 0x100000
		*out = append(*out, segmentFromLLQuad(toLat, toLon, splitLat-1,
			proportion(int32(toLat), int32(splitLat), int32(fromLat), toLon, fromLon)))
		for ; splitLat < fromLat&0xfff00000; splitLat += 0x100000 {
			*out = append(*out, segmentFromLLQuad(
				splitLat, proportion(int32(toLat), int32(splitLat), int32(fromLat), toLon, fromLon),
				splitLat+0xfffff,
				proportion(int32(toLat), int32(splitLat+0x100000), int32(fromLat), toLon, fromLon)))
		}
		*out = append(*out, segmentFromLLQuad(
			splitLat, proportion(int32(toLat), int32(splitLat), int32(fromLat), toLon, fromLon),
			fromLat, fromLon))
	}
}

// calcVertAlignedSegments is Area::calc_vert_aligned_segments
// (type_area.h:115-171): it cuts the edge at each 0x100000 longitude border
// first, and hands each piece to the latitude cut.
func calcVertAlignedSegments(out *[]AlignedSegment, fromLat uint32, fromLon int32, toLat uint32, toLon int32) {
	if uint32(fromLon)&0xfff00000 == uint32(toLon)&0xfff00000 {
		calcHorizAlignedSegments(out, fromLat, fromLon, toLat, toLon)
	} else if fromLon < toLon {
		splitLon := int32(uint32(fromLon)&0xfff00000 + 0x100000)
		calcHorizAlignedSegments(out, fromLat, fromLon,
			uint32(proportion(fromLon, splitLon-1, toLon, int32(fromLat), int32(toLat))), splitLon-1)
		for ; splitLon < int32(uint32(toLon)&0xfff00000); splitLon += 0x100000 {
			calcHorizAlignedSegments(out,
				uint32(proportion(fromLon, splitLon, toLon, int32(fromLat), int32(toLat))), splitLon,
				uint32(proportion(fromLon, splitLon+0xfffff, toLon, int32(fromLat), int32(toLat))),
				splitLon+0xfffff)
		}
		calcHorizAlignedSegments(out,
			uint32(proportion(fromLon, splitLon, toLon, int32(fromLat), int32(toLat))), splitLon,
			toLat, toLon)
	} else {
		splitLon := int32(uint32(toLon)&0xfff00000 + 0x100000)
		calcHorizAlignedSegments(out, toLat, toLon,
			uint32(proportion(toLon, splitLon-1, fromLon, int32(toLat), int32(fromLat))), splitLon-1)
		for ; splitLon < int32(uint32(fromLon)&0xfff00000); splitLon += 0x100000 {
			calcHorizAlignedSegments(out,
				uint32(proportion(toLon, splitLon, fromLon, int32(toLat), int32(fromLat))), splitLon,
				uint32(proportion(toLon, splitLon+0xfffff, fromLon, int32(toLat), int32(fromLat))),
				splitLon+0xfffff)
		}
		calcHorizAlignedSegments(out,
			uint32(proportion(toLon, splitLon, fromLon, int32(toLat), int32(fromLat))), splitLon,
			fromLat, fromLon)
	}
}

// calcAlignedSegments is Area::calc_aligned_segments (type_area.h:158-190).
// It reports whether the edge was treated as one that crosses the date line:
// such an edge is cut at +-180 degrees and the two halves are aligned on
// their own.
//
// The two date-line branches keep the C++'s int32 overflow. The sum
// `(uint64)from_lon + 3600000000` is above 2^31 whenever from_lon is above
// -1,494,967,296 degrees*1e7, and the parameter it goes into is an int32, so
// it wraps to a large negative number and the split point moves. Nothing in
// the C++ corrects this, and its own expected files hold the result.
func calcAlignedSegments(out *[]AlignedSegment, fromLat uint32, fromLon int32, toLat uint32, toLon int32) bool {
	if fromLon < -900000000 && toLon > 900000000 {
		calcVertAlignedSegments(out, toLat, toLon,
			uint32(proportion(toLon, 1800000000, wrapToInt32(uint64(int64(fromLon))+3600000000),
				int32(toLat), int32(fromLat))), 1800000000)
		calcVertAlignedSegments(out,
			uint32(proportion(wrapToInt32(uint64(int64(toLon))-3600000000), -1800000000, fromLon,
				int32(toLat), int32(fromLat))), -1800000000, fromLat, fromLon)
		return true
	}
	if toLon < -900000000 && fromLon > 900000000 {
		calcVertAlignedSegments(out, fromLat, fromLon,
			uint32(proportion(fromLon, 1800000000, wrapToInt32(uint64(int64(toLon))+3600000000),
				int32(fromLat), int32(toLat))), 1800000000)
		calcVertAlignedSegments(out,
			uint32(proportion(wrapToInt32(uint64(int64(fromLon))-3600000000), -1800000000, toLon,
				int32(fromLat), int32(toLat))), -1800000000, toLat, toLon)
		return true
	}
	calcVertAlignedSegments(out, fromLat, fromLon, toLat, toLon)
	return false
}

// wrapToInt32 is the C++'s narrowing of a uint64 to an int32 parameter.
func wrapToInt32(v uint64) int32 {
	return int32(uint32(v))
}

// CalcAlignedSegmentsDeg appends the tile-aligned pieces of the edge
// (fromLat,fromLon) -> (toLat,toLon), given in degrees, to out. It is
// Area::calc_aligned_segments's double overload (type_area.h:207-214).
func CalcAlignedSegmentsDeg(out *[]AlignedSegment, fromLat, fromLon, toLat, toLon float64) bool {
	return calcAlignedSegments(out, ILat(fromLat), ILon(fromLon), ILat(toLat), ILon(toLon))
}

// CalcAlignedSegmentsPacked is the same for two packed index/offset words,
// Area::calc_aligned_segments's uint64 overload (type_area.h:193-204).
func CalcAlignedSegmentsPacked(out *[]AlignedSegment, from, to uint64) bool {
	return calcAlignedSegments(out,
		ILatOf(uint32(from>>32), uint32(from)), ILonOf(uint32(from>>32), uint32(from)),
		ILatOf(uint32(to>>32), uint32(to)), ILonOf(uint32(to>>32), uint32(to)))
}

// AddSegmentBlocks is add_segment_blocks (polygon_query.cc:161-221).
//
// The aligned segments of a polygon only describe its border. A tile that the
// border does not touch, but that lies inside the polygon, holds no segment
// at all, and the point-in-area test would then call every point in it
// outside. The fix is to close each tile row at its northern edge: collect the
// longitudes where the border leaves the row, drop each pair that cancels, and
// add the rest as a horizontal segment to the row above. A more northern tile
// always has a bigger index, so a row that gains a segment this way is still
// ahead of the walk and is processed with it.
func AddSegmentBlocks(segments []AlignedSegment) []AlignedSegment {
	byUpper := map[uint32][]AlignedSegment{}
	var keys []uint32
	for _, s := range segments {
		if _, ok := byUpper[s.Upper]; !ok {
			keys = append(keys, s.Upper)
		}
		byUpper[s.Upper] = append(byUpper[s.Upper], s)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	for i := 0; i < len(keys); i++ {
		idx := keys[i]

		lons := map[int32]bool{}
		toggle := func(v int32) {
			if lons[v] {
				delete(lons, v)
			} else {
				lons[v] = true
			}
		}
		for _, s := range byUpper[idx] {
			toggle(ILonOf(idx|uint32(s.LowerA>>32), uint32(s.LowerA)))
			toggle(ILonOf(idx|uint32(s.LowerB>>32), uint32(s.LowerB)))
		}
		if len(lons) == 0 {
			continue
		}

		// calc lat
		lat := ILatOf(idx, 0) + 16*65536
		lon := ILonOf(idx, 0)
		northern := LLUpper(lat, lon)

		ordered := make([]int32, 0, len(lons))
		for v := range lons {
			ordered = append(ordered, v)
		}
		sort.Slice(ordered, func(a, b int) bool { return ordered[a] < ordered[b] })

		if _, ok := byUpper[northern]; !ok {
			p := sort.Search(len(keys), func(k int) bool { return keys[k] >= northern })
			keys = append(keys, 0)
			copy(keys[p+1:], keys[p:])
			keys[p] = northern
			byUpper[northern] = nil
			if p <= i {
				i++
			}
		}

		// insert lons
		for j := 0; j+1 < len(ordered); j += 2 {
			from, to := ordered[j], ordered[j+1]
			byUpper[northern] = append(byUpper[northern], AlignedSegment{
				Upper:  northern,
				LowerA: ((uint64(LLUpper(lat, from)) & 0xff) << 32) | uint64(LLLower(lat, from)),
				LowerB: ((uint64(LLUpper(lat, to)) & 0xff) << 32) | uint64(LLLower(lat, to)),
			})
		}
	}

	result := make([]AlignedSegment, 0, len(segments))
	for _, k := range keys {
		result = append(result, byUpper[k]...)
	}
	return result
}

// AddWayToAreaBlocks is add_way_to_area_blocks
// (collect_members.cc:796-836): it cuts a way's geometry into the same tiles
// the polygon's own segments live in, so that the two can be compared tile by
// tile. It reports whether the way was treated as one that crosses the date
// line.
func AddWayToAreaBlocks(coords []QuadCoord, id uint64, areas map[uint32][]AreaBlock) bool {
	wraps := false
	if len(coords) < 2 {
		return false
	}

	var curIdx uint32
	var curPolyline []uint64
	for _, c := range coords {
		if c.Upper&0xffffff00 != curIdx {
			if curIdx != 0 {
				if len(curPolyline) > 1 {
					areas[curIdx] = append(areas[curIdx],
						AreaBlock{ID: id, Coors: append([]uint64(nil), curPolyline...)})
				}

				var aligned []AlignedSegment
				if CalcAlignedSegmentsPacked(&aligned,
					curPolyline[len(curPolyline)-1], uint64(c.Upper)<<32|uint64(c.Lower)) {
					wraps = !wraps
				}
				curPolyline = nil
				for _, s := range aligned {
					areas[s.Upper] = append(areas[s.Upper], AreaBlock{ID: id, Coors: []uint64{
						uint64(s.Upper)<<32 | s.LowerA,
						uint64(s.Upper)<<32 | s.LowerB,
					}})
				}
			}
			curIdx = c.Upper & 0xffffff00
		}
		curPolyline = append(curPolyline, uint64(c.Upper)<<32|uint64(c.Lower))
	}
	if curIdx != 0 && len(curPolyline) > 1 {
		areas[curIdx] = append(areas[curIdx],
			AreaBlock{ID: id, Coors: append([]uint64(nil), curPolyline...)})
	}

	return wraps
}

// CheckAreaBlock is Coord_Query_Statement::check_area_block
// (coord_query.cc:87-181): it counts how often a line that goes south from the
// point crosses the chain, and reports HIT if the point is on the chain.
//
// The two toggle bits are what makes a point that a chain end point lies
// exactly south of come out right: such a crossing toggles only the western
// or only the eastern side, and the point is inside if either side is odd at
// the end.
func CheckAreaBlock(llIndex uint32, block AreaBlock, coordLat uint32, coordLon int32) int {
	if len(block.Coors) == 0 {
		return 0
	}

	state := 0
	first := block.Coors[0]
	lat := ILatOf(llIndex|uint32((first>>32)&0xff), uint32(first))
	lon := ILonOf(llIndex|uint32((first>>32)&0xff), uint32(first))

	for _, c := range block.Coors[1:] {
		lastLat, lastLon := lat, lon
		lon = ILonOf(llIndex|uint32((c>>32)&0xff), uint32(c))
		lat = ILatOf(llIndex|uint32((c>>32)&0xff), uint32(c))

		if lastLon < lon {
			if lon < coordLon {
				continue // case (1)
			} else if lastLon > coordLon {
				continue // case (1)
			} else if lon == coordLon {
				if lat < coordLat {
					state ^= ToggleWest // case (4)
				} else if lat == coordLat {
					return HIT // case (2)
				}
				continue
			} else if lastLon == coordLon {
				if lastLat < coordLat {
					state ^= ToggleEast // case (4)
				} else if lastLat == coordLat {
					return HIT // case (2)
				}
				continue
			}
		} else if lastLon > lon {
			if lon > coordLon {
				continue // case (1)
			} else if lastLon < coordLon {
				continue // case (1)
			} else if lon == coordLon {
				if lat < coordLat {
					state ^= ToggleEast // case (4)
				} else if lat == coordLat {
					return HIT // case (2)
				}
				continue
			} else if lastLon == coordLon {
				if lastLat < coordLat {
					state ^= ToggleWest // case (4)
				} else if lastLat == coordLat {
					return HIT // case (2)
				}
				continue
			}
		} else { // lastLon == lon
			if lon == coordLon &&
				((lastLat <= coordLat && coordLat <= lat) || (lat <= coordLat && coordLat <= lastLat)) {
				return HIT // case (2)
			}
			continue // case (1)
		}

		intersectLat := uint32(int64(lat) +
			(int64(coordLon)-int64(lon))*(int64(lastLat)-int64(lat))/(int64(lastLon)-int64(lon)))
		if coordLat > intersectLat {
			state ^= ToggleEast | ToggleWest // case (3)
		} else if coordLat == intersectLat {
			return HIT // case (2)
		}
	}

	return state
}

// blockCoords is the lat/lon pair list intersects_inner and has_inner_points
// build from a chain (area_query.cc:751-761). Only the low 8 index bits are
// read, so both values keep the tile-local frame that the two functions
// compare in. The longitude stays a uint32 with the sign-flip bias, exactly
// as the C++ std::pair< uint32, uint32 > holds it.
func blockCoords(b AreaBlock) [][2]uint32 {
	out := make([][2]uint32, 0, len(b.Coors))
	for _, c := range b.Coors {
		upper := uint32((c >> 32) & 0xff)
		lower := uint32(c)
		out = append(out, [2]uint32{ILatOf(upper, lower), uint32(ILonOf(upper, lower))})
	}
	return out
}

// orderedIntersectsInner is ordered_intersects_inner
// (area_query.cc:653-676). Both segments run west to east.
//
// `latB0-latA0` is an unsigned subtraction that wraps, and the result then
// becomes a double. The C++ writes it that way; this port keeps it.
func orderedIntersectsInner(latA0, lonA0, latA1, lonA1, latB0, lonB0, latB1, lonB1 uint32) int {
	det := (float64(latA1)-float64(latA0))*(float64(lonB1)-float64(lonB0)) -
		(float64(latB1)-float64(latB0))*(float64(lonA1)-float64(lonA0))
	if det != 0 {
		lon := (float64(latB0-latA0) +
			float64(lonA0)/(float64(lonA1)-float64(lonA0))*(float64(latA1)-float64(latA0)) -
			float64(lonB0)/(float64(lonB1)-float64(lonB0))*(float64(latB1)-float64(latB0))) /
			det * (float64(lonA1) - float64(lonA0)) * (float64(lonB1) - float64(lonB0))
		if float64(lonA0) < lon && lon < float64(lonA1) &&
			float64(lonB0) <= lon && lon <= float64(lonB1) {
			if (latA0 != latB0 || lonA0 != lonB0) && (latA1 != latB1 || lonA1 != lonB1) {
				return Intersect
			}
			return 0
		}
	} else if math.Abs(float64(latA0)-(float64(lonA0)-float64(lonB0))/(float64(lonB1)-float64(lonB0))*
		(float64(latB1)-float64(latB0))-float64(latB0)) <= 1 ||
		math.Abs(float64(latA1)-(float64(lonA1)-float64(lonB0))/(float64(lonB1)-float64(lonB0))*
			(float64(latB1)-float64(latB0))-float64(latB0)) <= 1 {
		return HIT
	}

	return 0
}

// orderedAIntersectsInner is ordered_a_intersects_inner
// (area_query.cc:679-704): segment a runs west to east, segment b in either
// direction.
func orderedAIntersectsInner(latA0, lonA0, latA1, lonA1, latB0, lonB0, latB1, lonB1 uint32) int {
	if lonB0 < lonB1 {
		if lonA0 < lonB1 && lonB0 < lonA1 {
			return orderedIntersectsInner(latA0, lonA0, latA1, lonA1, latB0, lonB0, latB1, lonB1)
		}
	} else if lonB1 < lonB0 {
		if lonA0 < lonB0 && lonB1 < lonA1 {
			return orderedIntersectsInner(latA0, lonA0, latA1, lonA1, latB1, lonB1, latB0, lonB0)
		}
	} else { // lonB0 == lonB1
		if lonA0 < lonB0 && lonB0 < lonA1 {
			lat := (float64(lonB0)-float64(lonA0))/(float64(lonA1)-float64(lonA0))*
				(float64(latA1)-float64(latA0)) + float64(latA0)
			if (float64(latB0) < lat && lat < float64(latB1)) ||
				(float64(latB1) < lat && lat < float64(latB0)) {
				return Intersect
			}
			return 0
		}
	}

	return 0
}

// longitudeAIntersectsInner is longitude_a_intersects_inner
// (area_query.cc:707-748): segment a is a north-south line.
func longitudeAIntersectsInner(latA0, lonA, latA1, latB0, lonB0, latB1, lonB1 uint32) int {
	if lonB0 < lonB1 {
		if lonA < lonB1 && lonB0 < lonA {
			lat := (float64(lonA)-float64(lonB0))/(float64(lonB1)-float64(lonB0))*
				(float64(latB1)-float64(latB0)) + float64(latB0)
			if (float64(latA0) < lat && lat < float64(latA1)) ||
				(float64(latA1) < lat && lat < float64(latA0)) {
				return Intersect
			}
			return 0
		}
	} else if lonB1 < lonB0 {
		if lonA < lonB0 && lonB1 < lonA {
			lat := (float64(lonA)-float64(lonB0))/(float64(lonB1)-float64(lonB0))*
				(float64(latB1)-float64(latB0)) + float64(latB0)
			if (float64(latA0) < lat && lat < float64(latA1)) ||
				(float64(latA1) < lat && lat < float64(latA0)) {
				return Intersect
			}
			return 0
		}
	} else { // lonB0 == lonB1
		if lonA != lonB0 {
			return 0
		}
		if latA0 < latA1 {
			if latB0 < latB1 {
				if latA0 < latB1 && latB0 < latA1 {
					return HIT
				}
				return 0
			}
			if latA0 < latB0 && latB1 < latA1 {
				return HIT
			}
			return 0
		}
		if latB0 < latB1 {
			if latA1 < latB1 && latB0 < latA0 {
				return HIT
			}
			return 0
		}
		if latA1 < latB0 && latB1 < latA0 {
			return HIT
		}
		return 0
	}

	return 0
}

// IntersectsInner is intersects_inner (area_query.cc:751-799): it reports
// INTERSECT when a segment of chain a crosses a segment of chain b away from
// the shared end points, HIT when the two lie on each other, and 0 otherwise.
func IntersectsInner(stringA, stringB AreaBlock) int {
	coordsA := blockCoords(stringA)
	coordsB := blockCoords(stringB)

	for i := 0; i+1 < len(coordsA); i++ {
		if coordsA[i][1] < coordsA[i+1][1] {
			for j := 0; j+1 < len(coordsB); j++ {
				if r := orderedAIntersectsInner(
					coordsA[i][0], coordsA[i][1], coordsA[i+1][0], coordsA[i+1][1],
					coordsB[j][0], coordsB[j][1], coordsB[j+1][0], coordsB[j+1][1]); r != 0 {
					return r
				}
			}
		} else if coordsA[i+1][1] < coordsA[i][1] {
			for j := 0; j+1 < len(coordsB); j++ {
				if r := orderedAIntersectsInner(
					coordsA[i+1][0], coordsA[i+1][1], coordsA[i][0], coordsA[i][1],
					coordsB[j][0], coordsB[j][1], coordsB[j+1][0], coordsB[j+1][1]); r != 0 {
					return r
				}
			}
		} else {
			for j := 0; j+1 < len(coordsB); j++ {
				if r := longitudeAIntersectsInner(
					coordsA[i][0], coordsA[i][1], coordsA[i+1][0],
					coordsB[j][0], coordsB[j][1], coordsB[j+1][0], coordsB[j+1][1]); r != 0 {
					return r
				}
			}
		}
	}

	return 0
}

// HasInnerPoints is has_inner_points (area_query.cc:802-819): it tests the
// middle of each segment of chain a against chain b, so that a segment that
// runs through the area without an end point in it is also found.
func HasInnerPoints(stringA, stringB AreaBlock, inside *int) {
	coordsA := blockCoords(stringA)

	for i := 0; i+1 < len(coordsA); i++ {
		ilat := (coordsA[i][0] + coordsA[i+1][0]) / 2
		ilon := (coordsA[i][1]+coordsA[i+1][1])/2 + 0x80000000
		check := CheckAreaBlock(0, stringB, ilat, int32(ilon))
		if check&HIT != 0 {
			*inside = check
		} else if check != 0 {
			*inside ^= check
		}
	}
}
