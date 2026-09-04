// Package quadtile ports the Overpass API node tile and parent range core.
// It is independent of storage and geometry. Ranges are candidate selectors;
// callers must apply their exact spatial predicate after a range lookup.
//
// Ported from src/overpass_api/core/index_computations.h:59-310,947-1211 and
// src/overpass_api/core/basic_types.h:120-162. Range normalization follows
// src/template_db/ranges.def.h:112-153.
package quadtile

import "sort"

// NodeIndex is one 16-bit-per-axis Morton leaf index.
type NodeIndex uint32

// ParentIndex is a raw Uint31_Index for a way or relation.
type ParentIndex uint32

// StorageOrdinal is the Uint31_Index order position. It can represent the
// half-open endpoint after the last Uint31_Index.
type StorageOrdinal uint64

// NodeRange is a half-open node-index interval. End can be 1<<32.
type NodeRange struct {
	Start NodeIndex
	End   uint64
}

// ParentRange is a half-open interval in Uint31_Index storage order.
type ParentRange struct {
	Start StorageOrdinal
	End   StorageOrdinal
}

// NodeIndexAt returns ll_upper_(lat, lon). lat and lon must be valid OSM
// coordinates. It ports index_computations.h:59-87 and 1218-1266.
func NodeIndexAt(lat, lon float64) NodeIndex {
	return NodeIndex(nodeIndex(iLat(lat), uint32(iLon(lon))))
}

// ParentIndexFor returns calc_index for node members. It ports
// index_computations.h:117-310. An empty member list has index 0xfe.
func ParentIndexFor(members []NodeIndex) ParentIndex {
	values := make([]uint32, len(members))
	for i, member := range members {
		values[i] = uint32(member)
	}
	return parentIndexFor(values)
}

// ParentIndexForMembers returns calc_index for direct node and parent members.
// Use NodeMember and ParentMember to make the conversion explicit. It ports
// index_computations.h:117-310.
func ParentIndexForMembers(members []MemberIndex) ParentIndex {
	values := make([]uint32, len(members))
	for i, member := range members {
		values[i] = uint32(member)
	}
	return parentIndexFor(values)
}

// MemberIndex is a node or parent index accepted by ParentIndexForMembers.
type MemberIndex uint32

// NodeMember converts a node index for relation parent calculation.
func NodeMember(index NodeIndex) MemberIndex { return MemberIndex(index) }

// ParentMember converts a way or relation parent index for relation parent calculation.
func ParentMember(index ParentIndex) MemberIndex { return MemberIndex(index) }

func parentIndexFor(members []uint32) ParentIndex {
	if len(members) == 0 {
		return 0xfe
	}
	first := members[0]
	latMin, latMax := first&0x2aaaaaaa, first&0x2aaaaaaa
	lonMin, lonMax := first&0x55555555, first&0x55555555
	if first&0x80000000 != 0 {
		var global bool
		latMin, lonMin, latMax, lonMax, global = parentBounds(first)
		if global {
			return 0x80000080
		}
	}
	for _, v := range members[1:] {
		var lat, lon, latU, lonU uint32
		if v&0x80000000 != 0 {
			var global bool
			lat, lon, latU, lonU, global = parentBounds(v)
			if global {
				return 0x80000080
			}
		} else {
			lat, lon, latU, lonU = v&0x2aaaaaaa, v&0x55555555, v&0x2aaaaaaa, v&0x55555555
		}
		if lat < latMin {
			latMin = lat
		}
		if latU > latMax {
			latMax = latU
		}
		if lon < lonMin {
			lonMin = lon
		}
		if lonU > lonMax {
			lonMax = lonU
		}
	}
	if latMax == latMin && lonMax == lonMin {
		return ParentIndex(first)
	}
	ilatMin, ilatMax := upperILat(latMin), upperILat(latMax)
	ilonMin, ilonMax := upperILon(lonMin), upperILon(lonMax)
	levels := []struct{ mask, span, flag uint32 }{
		{0xfffe, 4, 1}, {0xfff8, 0x10, 2}, {0xffe0, 0x40, 4},
		{0xff80, 0x100, 8}, {0xfe00, 0x400, 0x10}, {0xf800, 0x1000, 0x20}, {0xe000, 0x4000, 0x40},
	}
	clear := []uint32{0xfffffffc, 0xffffffc0, 0xfffffc00, 0xffffc000, 0xfffc0000, 0xffc00000, 0xfc000000}
	for i, level := range levels {
		if (ilatMax&level.mask)-(ilatMin&level.mask) < level.span && (ilonMax&level.mask)-(ilonMin&level.mask) < level.span {
			return ParentIndex(((lonMin | latMin) & clear[i]) | 0x80000000 | level.flag)
		}
	}
	return 0x80000080
}

// CalcRanges returns normalized node ranges that touch the inclusive bbox.
// west greater than east denotes an antimeridian-crossing bbox. It ports
// index_computations.h:1072-1211.
func CalcRanges(south, north, west, east float64) []NodeRange {
	isouth, inorth := iLat(south), iLat(north)
	iwest, ieast := iLon(west), iLon(east)
	var ranges []NodeRange
	add := func(w, e int32) {
		recursivelyCalcRanges(isouth&0xffff0000, inorth&0xffff0000, uint32(w)&0xffff0000, uint32(e)&0xffff0000, 1, &ranges)
	}
	if west <= east {
		if west < 0 && east >= 0 {
			add(0, ieast)
			add(iwest, -65536)
		} else {
			add(iwest, ieast)
		}
	} else {
		if west < 0 {
			add(iwest, -65536)
			add(0, 1800000000)
		} else {
			add(iwest, 1800000000)
		}
		if east > 0 {
			add(-1800000000, -65536)
			add(0, ieast)
		} else {
			add(-1800000000, ieast)
		}
	}
	return normalizeNodeRanges(ranges)
}

// CalcParents returns normalized candidate parent ranges for node ranges.
// It ports index_computations.h:947-1066. Empty input still selects global.
func CalcParents(nodes []NodeRange) []ParentRange {
	out := []ParentRange{parentInterval(0x80000080, 0x80000081)}
	for _, r := range nodes {
		for lower := uint64(r.Start); lower < r.End; {
			upper := decompEnd(lower, r.End)
			addParentCandidates(uint32(lower), uint32(upper-1), &out)
			lower = upper
		}
	}
	return normalizeParentRanges(out)
}

// StorageOrdinalOf returns Uint31_Index's low-31-bits-first order position.
// It ports Uint31_Index::operator< in basic_types.h:126-156.
func StorageOrdinalOf(index ParentIndex) StorageOrdinal {
	v := uint32(index)
	return StorageOrdinal(uint64(v&0x7fffffff)*2 + uint64(v>>31))
}

func iLat(lat float64) uint32 { return uint32((lat+91)*10000000 + .5) }
func iLon(lon float64) int32 {
	if lon > 0 {
		return int32(lon*10000000 + .5)
	}
	return int32(lon*10000000 - .5)
}
func spread(v uint32) uint32 {
	v &= 0xffff0000
	v |= v >> 8
	v &= 0xff00ff00
	v |= v >> 4
	v &= 0xf0f0f0f0
	v |= v >> 2
	v &= 0xcccccccc
	v |= v >> 1
	return v & 0xaaaaaaaa
}
func llUpperRaw(lat, lon uint32) uint32 { return spread(lat) | spread(lon)>>1 }
func nodeIndex(lat, lon uint32) uint32  { return llUpperRaw(lat, lon) ^ 0x40000000 }
func upperILat(q uint32) uint32 {
	r := (q & 0xaaaaaaaa) >> 1
	r |= r >> 1
	r &= 0x33333333
	r |= r >> 2
	r &= 0x0f0f0f0f
	r |= r >> 4
	r &= 0x00ff00ff
	r |= r >> 8
	return r & 0xffff
}
func upperILon(q uint32) uint32 {
	r := q & 0x55555555
	r |= r >> 1
	r &= 0x33333333
	r |= r >> 2
	r &= 0x0f0f0f0f
	r |= r >> 4
	r &= 0x00ff00ff
	r |= r >> 8
	return r & 0xffff
}

func parentBounds(v uint32) (lat, lon, latU, lonU uint32, global bool) {
	var latMask, lonMask, max uint32
	switch {
	case v&1 != 0:
		latMask, lonMask, max = 0x2aaaaaa8, 0x55555554, 3
	case v&2 != 0:
		latMask, lonMask, max = 0x2aaaaa80, 0x55555540, 0xf
	case v&4 != 0:
		latMask, lonMask, max = 0x2aaaa800, 0x55555400, 0x3f
	case v&8 != 0:
		latMask, lonMask, max = 0x2aaa8000, 0x55554000, 0xff
	case v&0x10 != 0:
		latMask, lonMask, max = 0x2aa80000, 0x55540000, 0x3ff
	case v&0x20 != 0:
		latMask, lonMask, max = 0x2a800000, 0x55400000, 0xfff
	case v&0x40 != 0:
		latMask, lonMask, max = 0x28000000, 0x54000000, 0x3fff
	default:
		return 0, 0, 0, 0, true
	}
	lat, lon = v&latMask, v&lonMask
	return lat, lon, llUpperRaw((upperILat(lat)+max)<<16, 0), llUpperRaw(0, (upperILon(lon)+max)<<16), false
}

func recursivelyCalcRanges(south, north, west, east, level uint32, out *[]NodeRange) {
	dist := (uint32(0xffff0000) >> level) & 0xffff0000
	if south+dist == north && west+dist == east {
		*out = append(*out, NodeRange{NodeIndex(nodeIndex(south, west)), uint64(nodeIndex(north, east)) + 1})
		return
	}
	dist = (dist >> 1) & 0xffff0000
	northSplit, eastSplit := north|dist != south|dist, east|dist != west|dist
	if northSplit && eastSplit {
		recursivelyCalcRanges(south, south|dist, west, west|dist, level+1, out)
		recursivelyCalcRanges(south, south|dist, (west|dist)+0x10000, east, level+1, out)
		recursivelyCalcRanges((south|dist)+0x10000, north, west, west|dist, level+1, out)
		recursivelyCalcRanges((south|dist)+0x10000, north, (west|dist)+0x10000, east, level+1, out)
	} else if northSplit {
		recursivelyCalcRanges(south, south|dist, west, east, level+1, out)
		recursivelyCalcRanges((south|dist)+0x10000, north, west, east, level+1, out)
	} else if eastSplit {
		recursivelyCalcRanges(south, north, west, west|dist, level+1, out)
		recursivelyCalcRanges(south, north, (west|dist)+0x10000, east, level+1, out)
	} else {
		recursivelyCalcRanges(south, north, west, east, level+1, out)
	}
}

func normalizeNodeRanges(in []NodeRange) []NodeRange {
	sort.Slice(in, func(i, j int) bool { return in[i].Start < in[j].Start })
	out := make([]NodeRange, 0, len(in))
	for _, r := range in {
		if len(out) == 0 || out[len(out)-1].End < uint64(r.Start) {
			out = append(out, r)
		} else if r.End > out[len(out)-1].End {
			out[len(out)-1].End = r.End
		}
	}
	return out
}
func decompEnd(lower, end uint64) uint64 {
	// This order is deliberate. It matches add_decomp_range: each failed
	// larger alignment selects the preceding power-of-four block.
	for _, size := range []uint64{4, 0x10, 0x40, 0x100, 0x400, 0x1000, 0x4000, 0x10000, 0x40000, 0x100000, 0x400000, 0x1000000, 0x4000000, 0x10000000, 0x40000000} {
		if lower&(size-1) != 0 || lower+size > end {
			return lower + size/4
		}
	}
	return lower + 0x40000000
}
func parentInterval(a, b uint32) ParentRange {
	return ParentRange{StorageOrdinalOf(ParentIndex(a)), StorageOrdinalOf(ParentIndex(b))}
}
func addParentCandidates(lower, upper uint32, out *[]ParentRange) {
	*out = append(*out, parentInterval(lower, upper+1))
	for _, x := range []struct {
		distance, mask, lowerMask uint32
	}{
		{2, 0x80000001, 0x7ffffffc}, {8, 0x80000002, 0x7fffffc0},
		{0x20, 0x80000004, 0x7ffffc00}, {0x80, 0x80000008, 0x7fffc000},
		{0x200, 0x80000010, 0x7ffc0000}, {0x800, 0x80000020, 0x7fc00000},
		{0x2000, 0x80000040, 0x7c000000},
	} {
		blur(x.distance, x.mask, lower&x.lowerMask, upper&x.lowerMask, out)
	}
}
func blur(distance, mask, lower, upper uint32, out *[]ParentRange) {
	source := uint32(0x10000) - distance
	minLat, minLon := upperILat(lower)&source, upperILon(lower)&source
	maxLat, maxLon := upperILat(upper)&source, upperILon(upper)&source
	for lat := minLat - distance; lat <= maxLat; lat += distance {
		v := llUpperRaw(lat<<16, (minLon-distance)<<16) | mask
		*out = append(*out, parentInterval(v, (v+1)&0x7fffffff))
		if lat+distance < lat {
			break
		}
	}
	for lon := minLon; lon <= maxLon; lon += distance {
		v := llUpperRaw((minLat-distance)<<16, lon<<16) | mask
		*out = append(*out, parentInterval(v, (v+1)&0x7fffffff))
		if lon+distance < lon {
			break
		}
	}
	v := llUpperRaw(maxLat<<16, maxLon<<16) | mask
	*out = append(*out, parentInterval(v, (v+1)&0x7fffffff))
}
func normalizeParentRanges(in []ParentRange) []ParentRange {
	sort.Slice(in, func(i, j int) bool { return in[i].Start < in[j].Start })
	out := make([]ParentRange, 0, len(in))
	for _, r := range in {
		if len(out) == 0 || out[len(out)-1].End < r.Start {
			out = append(out, r)
		} else if r.End > out[len(out)-1].End {
			out[len(out)-1].End = r.End
		}
	}
	return out
}
