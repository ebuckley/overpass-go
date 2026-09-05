// This file (rhr.go) ports RHR_Polygon_Geometry's constructor
// (core/geometry.cc:1482-1583) and the five file-local functions it is built
// on: add_segment (824-841), replace_segment (844-891), try_intersect
// (895-1035), split_segments (1072-1142), collect_divertions (1150-1227),
// assemble_linestrings (1229-1281), toggle_if_inside (505-607) and the
// RHR_Polygon_Area_Oracle (1283-1461).
//
// What it does, in one paragraph. A Free_Polygon_Geometry is a list of rings
// that nothing has checked. The right-hand-rule form is the same rings after
// four steps: every edge is replaced by the chain of points that follows the
// great circle (interpolate.go); every self-intersection and every crossing
// between two rings is found and the rings are cut there; the pieces are
// joined back into closed rings, each piece used once; and each ring is
// turned around when it runs the wrong way, so that the inside of the polygon
// is always on the right hand of the direction of travel.
//
// Everything is indexed by tile, on a grid of 0x10000 units of 1e-7 degrees —
// about 0.0065536 degrees, some 730 metres. Two segments can only cross if
// they share a tile, which is what makes the intersection search cheap; and
// the inside/outside answer is carried from tile to tile through the quadtree
// in fourfield.go.
//
// The one place where a std::map's ordering is load-bearing is
// segments_per_idx: split_segments and collect_divertions both walk it in key
// order, and split_segments inserts into it as it walks — a key it inserts
// ahead of where it is gets visited, one behind does not. orderedSegments
// reproduces exactly that.
package geometry

import (
	"math"
	"sort"

	"github.com/ebuckley/overpass-go/geo"
)

// invalidDivertion is std::numeric_limits< uint >::max(), the "no following
// segment" mark of Line_Divertion.
const invalidDivertion = ^uint32(0)

// lineDivertion is Line_Divertion (core/geometry.cc:1057-1066): which segment
// follows a given one, named by the two endpoint positions in traversal
// order.
type lineDivertion struct{ toIdx, toRemoteIdx uint32 }

func newLineDivertion() lineDivertion {
	return lineDivertion{toIdx: invalidDivertion, toRemoteIdx: invalidDivertion}
}

// idxPerPointDouble is Idx_Per_Point_Double (core/geometry.cc:1035-1055): one
// end of one segment, with the position of that end and of the other one.
type idxPerPointDouble struct {
	pt          geo.Point
	idx, remote uint32
}

// lineDivertionIdx ports line_divertion_idx (core/geometry.cc:1144-1148). The
// division truncates towards zero in both languages, so a remote position one
// *below* idx gives 2*idx-1 where one above gives 2*idx.
func lineDivertionIdx(e idxPerPointDouble) int {
	return int(e.idx)*2 + (int(e.remote)-int(e.idx)-1)/2
}

// orderedSegments is the std::map< uint32, std::vector< unsigned int > > that
// holds, for each tile, the positions of the segments that touch it. A
// segment is named by the position of its first point: the segment `p` runs
// from allSegments[p] to allSegments[p+1].
type orderedSegments struct {
	byIdx map[uint32][]uint32
}

func newOrderedSegments() *orderedSegments {
	return &orderedSegments{byIdx: map[uint32][]uint32{}}
}

func (s *orderedSegments) add(idx uint32, pos uint32) {
	s.byIdx[idx] = append(s.byIdx[idx], pos)
}

// keys returns the tile indices in ascending order, which is the order a
// std::map yields them in.
func (s *orderedSegments) keys() []uint32 {
	keys := make([]uint32, 0, len(s.byIdx))
	for k := range s.byIdx {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// next returns the smallest key strictly above `after`, which is how a walk
// that inserts as it goes stays faithful to std::map iteration.
func (s *orderedSegments) next(after uint32, first bool) (uint32, bool) {
	found, ok := uint32(0), false
	for k := range s.byIdx {
		if !first && k <= after {
			continue
		}
		if !ok || k < found {
			found, ok = k, true
		}
	}
	return found, ok
}

// tileOf is the tile index of one point: the high 16 bits of the integer
// latitude, with the high 16 bits of the integer longitude below them.
func tileOf(p geo.Point) uint32 {
	return (geo.ILat(p.Lat) & 0xffff0000) | (uint32(geo.ILon(p.Lon)) >> 16)
}

// addSegment ports add_segment (core/geometry.cc:824-841): file the segment
// under every tile one of its two ends is in. An edge is short enough after
// interpolation that it cannot skip a tile, so its four corner combinations
// cover it.
func addSegment(segments *orderedSegments, from, to geo.Point, pos uint32) {
	lhsILat, lhsILon := geo.ILat(from.Lat), geo.ILon(from.Lon)
	rhsILat, rhsILon := geo.ILat(to.Lat), geo.ILon(to.Lon)

	segments.add((lhsILat&0xffff0000)|(uint32(lhsILon)>>16), pos)
	if lhsILon&int32(-65536) != rhsILon&int32(-65536) {
		segments.add((lhsILat&0xffff0000)|(uint32(rhsILon)>>16), pos)
	}
	if lhsILat&0xffff0000 != rhsILat&0xffff0000 {
		segments.add((rhsILat&0xffff0000)|(uint32(lhsILon)>>16), pos)
		if lhsILon&int32(-65536) != rhsILon&int32(-65536) {
			segments.add((rhsILat&0xffff0000)|(uint32(rhsILon)>>16), pos)
		}
	}
}

// replaceSegmentIn ports the one-vector replace_segment
// (core/geometry.cc:844-852).
func replaceSegmentIn(segments []uint32, oldPos, newPos uint32) {
	for i := range segments {
		if segments[i] == oldPos {
			segments[i] = newPos
		}
	}
}

// replaceSegment ports the map replace_segment (core/geometry.cc:854-892):
// one segment has become two, cut at `via`, and every tile that named the old
// one must name the right half of the new pair.
func replaceSegment(segments *orderedSegments, from, via, to geo.Point, oldPos, newPos uint32) {
	lhsILat := geo.ILat(from.Lat) & 0xffff0000
	lhsILon := geo.ILon(from.Lon) & int32(-65536)
	rhsILat := geo.ILat(to.Lat) & 0xffff0000
	rhsILon := geo.ILon(to.Lon) & int32(-65536)
	viaILat := geo.ILat(via.Lat) & 0xffff0000
	viaILon := geo.ILon(via.Lon) & int32(-65536)

	// The upper part is the one that possibly crosses the index boundary.
	if viaILat == lhsILat && viaILon == lhsILon {
		newPos++
	}

	replaceSegmentIn(segments.byIdx[lhsILat|(uint32(lhsILon)>>16)], oldPos, newPos)
	if lhsILon != rhsILon {
		replaceSegmentIn(segments.byIdx[lhsILat|(uint32(rhsILon)>>16)], oldPos, newPos)
	}
	if lhsILat != rhsILat {
		replaceSegmentIn(segments.byIdx[rhsILat|(uint32(lhsILon)>>16)], oldPos, newPos)
		if lhsILon != rhsILon {
			if (viaILat == lhsILat && viaILon == lhsILon) || (viaILat == rhsILat && viaILon == rhsILon) {
				replaceSegmentIn(segments.byIdx[rhsILat|(uint32(rhsILon)>>16)], oldPos, newPos)
			} else {
				segments.add(lhsILat|(uint32(rhsILon)>>16), newPos+1)
				segments.add(rhsILat|(uint32(lhsILon)>>16), newPos+1)
				replaceSegmentIn(segments.byIdx[rhsILat|(uint32(rhsILon)>>16)], oldPos, newPos+1)
			}
		}
	}

	if viaILat == lhsILat && viaILon == lhsILon {
		segments.add(lhsILat|(uint32(lhsILon)>>16), newPos-1)
	} else if viaILat == rhsILat && viaILon == rhsILon {
		segments.add(rhsILat|(uint32(rhsILon)>>16), newPos+1)
	}
}

// epsilonEqual is Point_Double::epsilon_equal (core/geometry.h:40-41).
func epsilonEqual(a, b geo.Point) bool {
	return math.Abs(a.Lat-b.Lat) < 1e-7 && math.Abs(a.Lon-b.Lon) < 1e-7
}

// tryIntersect ports try_intersect (core/geometry.cc:895-1035): where two
// segments cross, if they do.
//
// The long middle is the parallel case, where the determinant is zero. Two
// segments on the same beam that overlap report the first point of the
// overlap, chosen by whichever of latitude or longitude the segments run
// further in; two on parallel but distinct beams report nothing. The general
// case is the usual line-line solution, with a tolerance of 1e-7 on both
// parameters so that a crossing exactly at an end still counts.
func tryIntersect(lhsFrom, lhsTo, rhsFrom, rhsTo geo.Point) (geo.Point, bool) {
	var isect geo.Point

	rfmltLat := rhsFrom.Lat - lhsTo.Lat
	rfmltLon := rhsFrom.Lon - lhsTo.Lon

	// The two segments are connected by a vertex.
	if rfmltLat == 0 && rfmltLon == 0 {
		return isect, false
	}
	if lhsFrom == rhsTo || lhsFrom == rhsFrom || lhsTo == rhsTo {
		return isect, false
	}

	lfmltLat := lhsFrom.Lat - lhsTo.Lat
	lfmltLon := lhsFrom.Lon - lhsTo.Lon
	rfmrtLat := rhsFrom.Lat - rhsTo.Lat
	rfmrtLon := rhsFrom.Lon - rhsTo.Lon
	det := lfmltLat*rfmrtLon - rfmrtLat*lfmltLon

	if det == 0 {
		// Segments on parallel but distinct beams.
		if lfmltLat*rfmltLon-lfmltLon*rfmltLat != 0 {
			return isect, false
		}

		if math.Abs(rfmltLat) > math.Abs(rfmltLon) {
			return overlapStart(lhsFrom.Lat, lhsTo.Lat, rhsFrom.Lat, rhsTo.Lat,
				lhsFrom, lhsTo, rhsFrom, rhsTo)
		}
		return overlapStart(lhsFrom.Lon, lhsTo.Lon, rhsFrom.Lon, rhsTo.Lon,
			lhsFrom, lhsTo, rhsFrom, rhsTo)
	}

	x := (rfmrtLon*rfmltLat - rfmrtLat*rfmltLon) / det
	y := (lfmltLat*rfmltLon - lfmltLon*rfmltLat) / det

	if x <= -1e-7 || x >= 1+1e-7 || y <= -1e-7 || y >= 1+1e-7 {
		return isect, false
	}

	isect.Lat = lhsTo.Lat + x*lfmltLat
	isect.Lon = lhsTo.Lon + x*lfmltLon
	return isect, true
}

// overlapStart is the collinear branch of try_intersect (core/geometry.cc:
// 917-1019), which the C++ writes out twice — once comparing latitudes and
// once longitudes. The four coordinates are the ones of the chosen direction;
// the four points are the segments they came from.
func overlapStart(lf, lt, rf, rt float64, lhsFrom, lhsTo, rhsFrom, rhsTo geo.Point) (geo.Point, bool) {
	if lf < lt {
		if rf < rt {
			if lt < rf || rt < lf {
				return geo.Point{}, false
			}
			if lf < rf {
				return rhsFrom, true
			}
			return lhsFrom, true
		}
		if lt < rt || rf < lf {
			return geo.Point{}, false
		}
		if lf < rt {
			return rhsTo, true
		}
		return lhsFrom, true
	}
	if rf < rt {
		if lf < rf || rt < lt {
			return geo.Point{}, false
		}
		if lt < rf {
			return rhsFrom, true
		}
		return lhsTo, true
	}
	if lf < rt || rf < lt {
		return geo.Point{}, false
	}
	if lt < rt {
		return rhsTo, true
	}
	return lhsTo, true
}

// splitSegments ports split_segments (core/geometry.cc:1072-1142): cut every
// segment at every point where another segment crosses it.
//
// A cut appends three points to allSegments — the two ends of the old segment
// with the crossing between them — and marks the middle of the three as a
// gap, so the two new segments are separate. The old positions stay in place
// and are simply never followed again, which is why allSegments only grows.
func splitSegments(allSegments *[]geo.Point, gapPositions *[]uint32, segments *orderedSegments) {
	key, ok := segments.next(0, true)
	for ok {
		list := segments.byIdx[key]
		for i := 1; i < len(list); i++ {
			for j := 0; j < i; j++ {
				list = segments.byIdx[key]
				if i >= len(list) {
					break
				}
				isect, crosses := tryIntersect(
					(*allSegments)[list[j]], (*allSegments)[list[j]+1],
					(*allSegments)[list[i]], (*allSegments)[list[i]+1])
				if !crosses {
					continue
				}

				// Ensure that the same intersection is processed only in one
				// index.
				if tileOf(isect) != key {
					continue
				}

				// Avoid rounding artifacts.
				for k := 0; k < len(list); k++ {
					if epsilonEqual(isect, (*allSegments)[list[k]]) {
						isect = (*allSegments)[list[k]]
					}
					if epsilonEqual(isect, (*allSegments)[list[k]+1]) {
						isect = (*allSegments)[list[k]+1]
					}
				}

				for _, at := range []int{j, i} {
					pos := segments.byIdx[key][at]
					if isect == (*allSegments)[pos] || isect == (*allSegments)[pos+1] {
						continue
					}
					from, to := (*allSegments)[pos], (*allSegments)[pos+1]
					*allSegments = append(*allSegments, from, isect, to)
					insertGap(gapPositions, pos+1)
					*gapPositions = append(*gapPositions, uint32(len(*allSegments)))
					replaceSegment(segments, from, isect, to, pos, uint32(len(*allSegments))-3)
				}
			}
			list = segments.byIdx[key]
		}
		key, ok = segments.next(key, false)
	}
}

// insertGap is the std::lower_bound insertion split_segments makes into the
// sorted gap list.
func insertGap(gapPositions *[]uint32, value uint32) {
	at := sort.Search(len(*gapPositions), func(i int) bool { return (*gapPositions)[i] >= value })
	*gapPositions = append(*gapPositions, 0)
	copy((*gapPositions)[at+1:], (*gapPositions)[at:])
	(*gapPositions)[at] = value
}

// collectDivertions ports collect_divertions (core/geometry.cc:1150-1227):
// decide, for each point of one tile, which segment continues from which.
//
// Two segments meeting at a point simply continue into each other. Where more
// than two meet, the segments are sorted by the direction they leave the
// point in and paired off in that order, which is what keeps a crossing from
// joining the wrong two ends. The extra branch inside that loop handles two
// segments that leave in exactly the same direction.
func collectDivertions(allSegments []geo.Point, idx uint32, segments []uint32, divertions []lineDivertion) {
	var posPerPt []idxPerPointDouble

	for _, seg := range segments {
		if tileOf(allSegments[seg]) == idx {
			posPerPt = append(posPerPt, idxPerPointDouble{pt: allSegments[seg], idx: seg, remote: seg + 1})
		}
		if tileOf(allSegments[seg+1]) == idx {
			posPerPt = append(posPerPt, idxPerPointDouble{pt: allSegments[seg+1], idx: seg + 1, remote: seg})
		}
	}
	if len(posPerPt) == 0 {
		return
	}

	sort.SliceStable(posPerPt, func(i, j int) bool {
		if posPerPt[i].pt.Lat != posPerPt[j].pt.Lat {
			return posPerPt[i].pt.Lat < posPerPt[j].pt.Lat
		}
		if posPerPt[i].pt.Lon != posPerPt[j].pt.Lon {
			return posPerPt[i].pt.Lon < posPerPt[j].pt.Lon
		}
		return posPerPt[i].idx < posPerPt[j].idx
	})

	sameSince := 0
	for i := 0; i <= len(posPerPt); i++ {
		if i != len(posPerPt) && posPerPt[i].pt == posPerPt[sameSince].pt {
			continue
		}

		if i-sameSince == 2 {
			divertions[lineDivertionIdx(posPerPt[sameSince])] = lineDivertion{
				toIdx: posPerPt[sameSince+1].idx, toRemoteIdx: posPerPt[sameSince+1].remote}
			divertions[lineDivertionIdx(posPerPt[sameSince+1])] = lineDivertion{
				toIdx: posPerPt[sameSince].idx, toRemoteIdx: posPerPt[sameSince].remote}
		} else {
			type gradientEntry struct {
				gradient float64
				at       int
			}
			var byGradient []gradientEntry
			for j := sameSince; j < i; j++ {
				byGradient = append(byGradient, gradientEntry{
					gradient: math.Atan2(
						allSegments[posPerPt[j].remote].Lon-allSegments[posPerPt[j].idx].Lon,
						allSegments[posPerPt[j].remote].Lat-allSegments[posPerPt[j].idx].Lat),
					at: j})
			}
			sort.SliceStable(byGradient, func(a, b int) bool {
				if byGradient[a].gradient != byGradient[b].gradient {
					return byGradient[a].gradient < byGradient[b].gradient
				}
				return byGradient[a].at < byGradient[b].at
			})

			link := func(a, b int) {
				divertions[lineDivertionIdx(posPerPt[byGradient[a].at])] = lineDivertion{
					toIdx: posPerPt[byGradient[b].at].idx, toRemoteIdx: posPerPt[byGradient[b].at].remote}
			}
			for j := 0; j < len(byGradient); j += 2 {
				if j+3 < len(byGradient) && byGradient[j+1].gradient == byGradient[j+2].gradient {
					link(j, j+3)
					link(j+1, j+2)
					link(j+2, j+1)
					link(j+3, j)
					j += 2
				} else {
					link(j, j+1)
					link(j+1, j)
				}
			}
		}

		sameSince = i
	}
}

// assembleLinestrings ports assemble_linestrings (core/geometry.cc:1229-1281):
// follow the divertions until every segment has been used, and close each
// chain into a ring.
//
// It consumes the divertion list as it goes — each step marks the entry it
// came from invalid — which is what stops a segment from being used twice.
// A chain of two points or fewer is thrown away; anything longer gets its
// first point repeated at the end.
func assembleLinestrings(allSegments []geo.Point, divertions []lineDivertion) [][]geo.Point {
	var linestrings [][]geo.Point

	pos := 0
	count := 0
	for i := 0; i < len(divertions); i += 2 {
		if divertions[i+1].toIdx == invalidDivertion {
			count++
		}
	}

	for count < len(allSegments) {
		for divertions[2*pos].toIdx == invalidDivertion {
			pos++
			if pos == len(allSegments)-1 {
				pos = 0
			}
		}

		var curTarget []geo.Point

		dir := 1
		for divertions[2*pos+dir].toIdx != invalidDivertion {
			if len(curTarget) >= 2 && epsilonEqual(allSegments[pos], curTarget[len(curTarget)-2]) {
				// Remove pairs of equal segments.
				curTarget = curTarget[:len(curTarget)-1]
			} else if len(curTarget) == 0 || !epsilonEqual(allSegments[pos], curTarget[len(curTarget)-1]) {
				curTarget = append(curTarget, allSegments[pos])
			}

			oldDiv := 2*pos + dir
			divertion := divertions[2*pos+(3*dir-1)/2]
			dir = int(int32(divertion.toRemoteIdx - divertion.toIdx))
			pos = int(divertion.toIdx)

			count++
			divertions[oldDiv].toIdx = invalidDivertion
		}

		pos++
		if pos == len(allSegments)-1 {
			pos = 0
		}

		if len(curTarget) > 2 {
			curTarget = append(curTarget, curTarget[0])
			linestrings = append(linestrings, curTarget)
		}
	}

	return linestrings
}

// ---------------------------------------------------------------------
// The inside/outside oracle
// ---------------------------------------------------------------------

// toggleIfInside ports toggle_if_inside (core/geometry.cc:505-607): fold one
// segment into the answer of "is pt inside?", counted as crossings of the ray
// that runs from the south-west corner of pt's tile to pt.
//
// Its five branches are the five shapes a segment can have — horizontal,
// vertical, north-west to south-east, and south-west to north-east — and each
// of them decides separately whether pt sits on the segment or on one of its
// ends, which the caller reports as a distinct status.
func toggleIfInside(isInside, onVertex, onSegment *bool, borderLat, borderLon float64,
	pt, lhs, rhs geo.Point) {
	if pt.Lon < -179.9 {
		if lhs.Lon > 0 {
			lhs.Lon -= 360
		}
		if rhs.Lon > 0 {
			rhs.Lon -= 360
		}
	} else if pt.Lon > 179.9 {
		if lhs.Lon < 0 {
			lhs.Lon += 360
		}
		if rhs.Lon < 0 {
			rhs.Lon += 360
		}
	}

	switch {
	case lhs.Lat == rhs.Lat:
		if lhs.Lat < pt.Lat {
			*isInside = *isInside != ((lhs.Lon-pt.Lon)*(rhs.Lon-pt.Lon) < 0)
		} else if lhs.Lat == pt.Lat {
			if pt.Lon == lhs.Lon || pt.Lon == rhs.Lon {
				*onVertex = true
			} else if (lhs.Lon-pt.Lon)*(rhs.Lon-pt.Lon) < 0 {
				*onSegment = true
			}
		}
		// No else is needed: such a segment does not play a role.

	case lhs.Lon == rhs.Lon:
		switch {
		case (pt.Lat == lhs.Lat && pt.Lon == lhs.Lon) || (pt.Lat == rhs.Lat && pt.Lon == rhs.Lon):
			*onVertex = true
		case pt.Lon == lhs.Lon && (pt.Lat-lhs.Lat)*(pt.Lat-rhs.Lat) < 0:
			*onSegment = true
		case lhs.Lon < pt.Lon && (lhs.Lat < borderLat || rhs.Lat < borderLat):
			*isInside = !*isInside
		}

	case (lhs.Lat-rhs.Lat)*(lhs.Lon-rhs.Lon) < 0:
		// The segment runs from north-west to south-east, or the reverse.
		switch {
		case (pt.Lat == lhs.Lat && pt.Lon == lhs.Lon) || (pt.Lat == rhs.Lat && pt.Lon == rhs.Lon):
			*onVertex = true
		case (pt.Lon-lhs.Lon)*(pt.Lon-rhs.Lon) < 0:
			isectLat := lhs.Lat + (rhs.Lat-lhs.Lat)*(pt.Lon-lhs.Lon)/(rhs.Lon-lhs.Lon)
			if isectLat < pt.Lat {
				*isInside = !*isInside
			} else if isectLat == pt.Lat {
				*onSegment = true
			}
		case pt.Lon == lhs.Lon && rhs.Lon < pt.Lon:
			if lhs.Lat < pt.Lat {
				*isInside = !*isInside
			}
		case pt.Lon == rhs.Lon && lhs.Lon < pt.Lon:
			if rhs.Lat < pt.Lat {
				*isInside = !*isInside
			}
		case (borderLat-lhs.Lat)*(borderLat-rhs.Lat) < 0:
			isectLon := lhs.Lon + (rhs.Lon-lhs.Lon)*(borderLat-lhs.Lat)/(rhs.Lat-lhs.Lat)
			if borderLon < isectLon && isectLon < pt.Lon {
				*isInside = !*isInside
			}
		}

	default:
		// The segment runs from south-west to north-east, or the reverse.
		if (borderLat-lhs.Lat)*(borderLat-rhs.Lat) < 0 {
			isectLon := lhs.Lon + (rhs.Lon-lhs.Lon)*(borderLat-lhs.Lat)/(rhs.Lat-lhs.Lat)
			if (lhs.Lon <= pt.Lon || rhs.Lon <= pt.Lon) && borderLon < isectLon {
				*isInside = !*isInside
			}
		}
		if (pt.Lat == lhs.Lat && pt.Lon == lhs.Lon) || (pt.Lat == rhs.Lat && pt.Lon == rhs.Lon) {
			*onVertex = true
			return
		}

		switch {
		case (pt.Lon-lhs.Lon)*(pt.Lon-rhs.Lon) < 0:
			isectLat := lhs.Lat + (rhs.Lat-lhs.Lat)*(pt.Lon-lhs.Lon)/(rhs.Lon-lhs.Lon)
			if isectLat < pt.Lat {
				*isInside = !*isInside
			} else if isectLat == pt.Lat {
				*onSegment = true
			}
		case pt.Lon == lhs.Lon && rhs.Lon < pt.Lon:
			if lhs.Lat < pt.Lat {
				*isInside = !*isInside
			}
		case pt.Lon == rhs.Lon && lhs.Lon < pt.Lon:
			if rhs.Lat < pt.Lat {
				*isInside = !*isInside
			}
		}
	}
}

// rhrAreaOracle ports RHR_Polygon_Area_Oracle (core/geometry.cc:1283-1461).
type rhrAreaOracle struct {
	allSegments   []geo.Point
	segments      *orderedSegments
	insideCorners map[uint32]bool
}

func newRHRAreaOracle(allSegments []geo.Point, segments *orderedSegments) *rhrAreaOracle {
	return &rhrAreaOracle{allSegments: allSegments, segments: segments, insideCorners: map[uint32]bool{}}
}

// buildArea ports RHR_Polygon_Area_Oracle::build_area (1299-1428): carry the
// inside/outside answer from a tile's south-west corner to its south-east and
// north-west ones, by counting the segments that cross the tile's west edge
// and its south edge.
//
// The second half is the same computation for a tile on the far side of the
// date line, where a longitude has to be brought into one range before the
// comparisons mean anything.
func (o *rhrAreaOracle) buildArea(swCornerInside bool, value int32, seCornerInside, nwCornerInside *bool) {
	list, ok := o.segments.byIdx[uint32(value)]
	if !ok {
		return
	}

	if swCornerInside {
		o.insideCorners[uint32(value)] = true
	}

	if geo.LonOf(int32(uint32(value)<<16)) > -179.99 {
		if nwCornerInside != nil {
			*nwCornerInside = swCornerInside
			for _, seg := range list {
				lhsILon := geo.ILon(o.allSegments[seg].Lon) & int32(-65536)
				rhsILon := geo.ILon(o.allSegments[seg+1].Lon) & int32(-65536)

				if (lhsILon < value<<16 && rhsILon == value<<16) ||
					(lhsILon == value<<16 && rhsILon < value<<16) {
					isectLat := o.allSegments[seg].Lat +
						(o.allSegments[seg+1].Lat-o.allSegments[seg].Lat)*
							(geo.LonOf(int32(uint32(value)<<16))-o.allSegments[seg].Lon)/
							(o.allSegments[seg+1].Lon-o.allSegments[seg].Lon)
					if geo.ILat(isectLat)&0xffff0000 == uint32(value)&0xffff0000 {
						*nwCornerInside = !*nwCornerInside
					}
				}
			}
		}

		if seCornerInside != nil {
			*seCornerInside = swCornerInside
			for _, seg := range list {
				lhsILat := geo.ILat(o.allSegments[seg].Lat) & 0xffff0000
				rhsILat := geo.ILat(o.allSegments[seg+1].Lat) & 0xffff0000

				if (lhsILat < uint32(value)&0xffff0000 && rhsILat == uint32(value)&0xffff0000) ||
					(lhsILat == uint32(value)&0xffff0000 && rhsILat < uint32(value)&0xffff0000) {
					isectLon := o.allSegments[seg].Lon +
						(o.allSegments[seg+1].Lon-o.allSegments[seg].Lon)*
							(geo.LatOf(uint32(value)&0xffff0000)-o.allSegments[seg].Lat)/
							(o.allSegments[seg+1].Lat-o.allSegments[seg].Lat)
					if uint32(geo.ILon(isectLon))&0xffff0000 == uint32(value)<<16 {
						*seCornerInside = !*seCornerInside
					}
				}
			}
		}
		return
	}

	if nwCornerInside != nil {
		*nwCornerInside = swCornerInside
		for _, seg := range list {
			lhsLon := o.allSegments[seg].Lon
			if lhsLon > 0 {
				lhsLon -= 360
			}
			rhsLon := o.allSegments[seg+1].Lon
			if rhsLon > 0 {
				rhsLon -= 360
			}

			if geo.LonOf(int32(uint32(value)<<16)) > -180 {
				lhsILon := geo.ILon(lhsLon) & int32(-65536)
				rhsILon := geo.ILon(rhsLon) & int32(-65536)

				if (lhsILon < value<<16 && rhsILon == value<<16) ||
					(lhsILon == value<<16 && rhsILon < value<<16) {
					isectLat := o.allSegments[seg].Lat +
						(o.allSegments[seg+1].Lat-o.allSegments[seg].Lat)*
							(geo.LonOf(int32(uint32(value)<<16))-o.allSegments[seg].Lon)/
							(o.allSegments[seg+1].Lon-o.allSegments[seg].Lon)
					if geo.ILat(isectLat)&0xffff0000 == uint32(value)&0xffff0000 {
						*nwCornerInside = !*nwCornerInside
					}
				}
			} else if (lhsLon <= -180 && rhsLon > -180) || (rhsLon <= -180 && lhsLon > -180) {
				isectLat := o.allSegments[seg].Lat +
					(o.allSegments[seg+1].Lat-o.allSegments[seg].Lat)*
						(-180-o.allSegments[seg].Lon)/
						(o.allSegments[seg+1].Lon-o.allSegments[seg].Lon)
				if geo.ILat(isectLat)&0xffff0000 == uint32(value)&0xffff0000 {
					*nwCornerInside = !*nwCornerInside
				}
			}
		}
	}

	if seCornerInside != nil {
		*seCornerInside = swCornerInside
		for _, seg := range list {
			lhsILat := geo.ILat(o.allSegments[seg].Lat) & 0xffff0000
			rhsILat := geo.ILat(o.allSegments[seg+1].Lat) & 0xffff0000

			if (lhsILat < uint32(value)&0xffff0000 && rhsILat == uint32(value)&0xffff0000) ||
				(lhsILat == uint32(value)&0xffff0000 && rhsILat < uint32(value)&0xffff0000) {
				isectLon := o.allSegments[seg].Lon +
					(o.allSegments[seg+1].Lon-o.allSegments[seg].Lon)*
						(geo.LatOf(uint32(value)&0xffff0000)-o.allSegments[seg].Lat)/
						(o.allSegments[seg+1].Lat-o.allSegments[seg].Lat)
				if isectLon >= -180 && uint32(geo.ILon(isectLon))&0xffff0000 == uint32(value)<<16 {
					*seCornerInside = !*seCornerInside
				}
			}
		}
	}
}

// pointStatus ports RHR_Polygon_Area_Oracle::get_point_status (1433-1461).
// The three answers are combined: 0x20 means "on a corner of the polygon",
// 0x10 means "on an edge", and bit 1 means "inside". Only bit 1 is read by
// the right-hand-rule test, through `& 0x3`.
func (o *rhrAreaOracle) pointStatus(value int32, lat, lon float64) int8 {
	if value == 1 {
		return 1
	}

	list, ok := o.segments.byIdx[uint32(value)]
	if !ok {
		return 0
	}

	borderLon := math.Max(geo.LonOf(value<<16), -180)
	borderLat := geo.LatOf(uint32(value) & 0xffff0000)

	onVertex, onSegment := false, false
	isInside := o.insideCorners[uint32(value)]

	for _, seg := range list {
		toggleIfInside(&isInside, &onVertex, &onSegment, borderLat, borderLon,
			geo.Point{Lat: lat, Lon: lon}, o.allSegments[seg], o.allSegments[seg+1])
	}

	inside := int8(0)
	if isInside {
		inside = 2
	}
	if onVertex {
		return 0x20 + inside
	}
	if onSegment {
		return 0x10 + inside
	}
	return inside
}

// ---------------------------------------------------------------------
// The construction itself
// ---------------------------------------------------------------------

// strictlyWestOf ports strictly_west_of (core/geometry.cc:1464-1471): "<",
// with a gap of more than half the globe read as a date-line crossing.
func strictlyWestOf(lhs, rhs float64) bool {
	if lhs-rhs > 180 {
		return lhs-360 < rhs
	}
	return lhs < rhs
}

// weaklyWestOf ports weakly_west_of (core/geometry.cc:1473-1480).
func weaklyWestOf(lhs, rhs float64) bool {
	if lhs-rhs > 180 {
		return lhs-360 <= rhs
	}
	return lhs <= rhs
}

// RHRPolygon ports RHR_Polygon_Geometry's constructor
// (core/geometry.cc:1482-1583): the normalized form of a free polygon.
//
// free must be a KindFreePolygon; anything else gives a null geometry, which
// is the nearest thing to the C++'s "this constructor takes a
// Free_Polygon_Geometry and nothing else".
//
// The last loop is the right-hand-rule test itself. It looks at the first
// three points of each ring and asks whether the middle one is inside the
// polygon, then reverses the ring when the answer disagrees with the turn the
// three points make. Its five cases are the five arrangements those three
// longitudes can have, and only the first two can decide without the
// inside/outside oracle.
func RHRPolygon(free Geometry) Geometry {
	if free.kind != KindFreePolygon {
		return Null()
	}
	input := free.lines

	var allSegments []geo.Point
	gapPositions := []uint32{0}

	for _, ring := range input {
		if len(ring) == 0 {
			continue
		}
		allSegments = append(allSegments, ring[0])
		for i := 1; i < len(ring); i++ {
			interpolateSegment(ring[i-1].Lat, ring[i-1].Lon, ring[i].Lat, ring[i].Lon, &allSegments)
		}
		gapPositions = append(gapPositions, uint32(len(allSegments)))
	}
	if len(allSegments) == 0 {
		return Geometry{kind: KindRHRPolygon}
	}

	segments := newOrderedSegments()
	gapAt := 0
	for i := 0; i < len(allSegments); i++ {
		if gapAt < len(gapPositions) && int(gapPositions[gapAt]) == i {
			gapAt++
		} else {
			addSegment(segments, allSegments[i-1], allSegments[i], uint32(i-1))
		}
	}
	splitSegments(&allSegments, &gapPositions, segments)

	// divertions[2*i] names the segment that follows the one from
	// allSegments[i] to allSegments[i+1]; divertions[2*i-1] the one that
	// follows the segment from allSegments[i] to allSegments[i-1].
	divertions := make([]lineDivertion, 2*len(allSegments))
	for i := range divertions {
		divertions[i] = newLineDivertion()
	}

	// Fill the gaps with invalid following segments. Every entry is invalid
	// already, so this is a no-op in both engines; it is kept, and kept
	// before the real work, because that is where the C++ has it and the
	// order would matter if the entries ever stopped starting out invalid.
	for i := 1; i < len(gapPositions); i++ {
		divertions[gapPositions[i]*2-2] = newLineDivertion()
		divertions[gapPositions[i]*2-1] = newLineDivertion()
	}
	for _, key := range segments.keys() {
		collectDivertions(allSegments, key, segments.byIdx[key], divertions)
	}

	linestrings := assembleLinestrings(allSegments, divertions)

	oracle := newRHRAreaOracle(allSegments, segments)
	index := newFourFieldIndex(oracle)
	for _, key := range segments.keys() {
		index.addPoint(geo.LatOf(key|0x8000), geo.LonOf(int32(key<<16|0x8000)), int32(key))
	}
	index.computeInsideParts()

	inside := func(p geo.Point) bool { return index.pointStatus(p.Lat, p.Lon)&0x3 != 0 }

	for i := range linestrings {
		lstr := linestrings[i]
		if len(lstr) <= 2 {
			continue
		}
		reverse := false
		switch {
		case strictlyWestOf(lstr[0].Lon, lstr[1].Lon):
			if weaklyWestOf(lstr[1].Lon, lstr[2].Lon) {
				reverse = inside(lstr[1])
			} else {
				reverse = inside(lstr[1]) !=
					((lstr[1].Lat-lstr[0].Lat)/(lstr[1].Lon-lstr[0].Lon) <
						(lstr[2].Lat-lstr[1].Lat)/(lstr[2].Lon-lstr[1].Lon))
			}
		case strictlyWestOf(lstr[2].Lon, lstr[1].Lon):
			reverse = !inside(lstr[1])
		case lstr[0].Lon == lstr[1].Lon:
			reverse = inside(lstr[1]) != (lstr[0].Lat < lstr[1].Lat)
		case lstr[2].Lon == lstr[1].Lon:
			reverse = inside(lstr[1]) != (lstr[1].Lat < lstr[2].Lat)
		default:
			reverse = inside(lstr[1]) !=
				((lstr[1].Lat-lstr[0].Lat)/(lstr[1].Lon-lstr[0].Lon) <
					(lstr[2].Lat-lstr[1].Lat)/(lstr[2].Lon-lstr[1].Lon))
		}
		if reverse {
			for a, b := 0, len(lstr)-1; a < b; a, b = a+1, b-1 {
				lstr[a], lstr[b] = lstr[b], lstr[a]
			}
		}
	}

	return Geometry{kind: KindRHRPolygon, lines: linestrings}
}
