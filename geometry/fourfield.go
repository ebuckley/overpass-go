// This file (fourfield.go) ports core/four_field_index.{h,cc}: the quadtree
// the right-hand-rule polygon construction asks "is this point inside?" with.
//
// The structure is a quadtree over the 32-bit integer coordinate plane. Each
// node holds four fields, one per quadrant; a negative field is the index of
// a child node, a positive one is a leaf value, and zero is "nothing here".
// Only the leaves that hold a tile of the polygon's own segments carry a
// value, so the tree is small however far apart the corners of the polygon
// are.
//
// compute_inside_parts is what makes it an inside/outside oracle. It walks
// the whole tree once in south-west to north-east order, carrying the
// "is the south-west corner inside?" answer from each quadrant into the next,
// and asks the Area_Oracle to advance that answer across every tile that
// holds segments. A tile with no segments cannot change the answer, which is
// why a tree of the occupied tiles alone is enough.
//
// Not ported: Four_Field_Index::add_segment and to_string. add_segment has no
// caller in the C++ outside four_field_index.test.cc, and to_string is that
// test's read-out.
package geometry

import "github.com/ebuckley/overpass-go/geo"

// areaOracle is Area_Oracle (four_field_index.h:39-47), the seam between the
// quadtree and the polygon it indexes.
type areaOracle interface {
	// buildArea advances the inside/outside answer across one tile: given
	// that the tile's south-west corner is swCornerInside, it writes the
	// answer for the south-east and the north-west corner, for whichever of
	// the two the caller asked for.
	buildArea(swCornerInside bool, value int32, seCornerInside, nwCornerInside *bool)
	// pointStatus answers for one point inside the tile `value`.
	pointStatus(value int32, lat, lon float64) int8
}

// fourFieldEntry is Four_Field_Entry (four_field_index.h:29-37).
type fourFieldEntry struct{ sw, se, nw, ne int32 }

// fourFieldIndex is Four_Field_Index (four_field_index.h:49-79).
type fourFieldIndex struct {
	tree                []fourFieldEntry
	baseLat             uint32
	baseLon             int32
	baseSignificantBits int
	oracle              areaOracle

	minLon int32
}

func newFourFieldIndex(oracle areaOracle) *fourFieldIndex {
	return &fourFieldIndex{
		baseLon: 2000000000,
		oracle:  oracle,
		minLon:  geo.ILon(-180),
	}
}

// exchangeValue ports the file-local exchange_value (four_field_index.cc:
// 34-65): write value into the quadrant that bit 0x00010000 of the two
// coordinates names, and give back what was there.
func exchangeValue(entry *fourFieldEntry, ilat uint32, ilon int32, value int32) int32 {
	var result *int32
	if ilat&0x00010000 != 0 {
		if uint32(ilon)&0x00010000 != 0 {
			result = &entry.ne
		} else {
			result = &entry.nw
		}
	} else {
		if uint32(ilon)&0x00010000 != 0 {
			result = &entry.se
		} else {
			result = &entry.sw
		}
	}
	old := *result
	*result = value
	return old
}

// addPoint ports Four_Field_Index::add_point (four_field_index.cc:68-78).
func (f *fourFieldIndex) addPoint(lat, lon float64, value int32) int32 {
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return 0
	}
	ilat := geo.ILat(lat)
	ilon := geo.ILon(lon)

	pos := f.makeAvailable(ilat&0xfffe0000, int32(uint32(ilon)&0xfffe0000), 15)
	return exchangeValue(&f.tree[pos], ilat, ilon, value)
}

// makeAvailable ports Four_Field_Index::make_available (four_field_index.cc:
// 121-211): find, and create where missing, the node that covers the block
// (lat, lon) at `significantBits` bits of precision.
//
// The first loop widens the tree upwards when the new block is outside what
// the root covers: the old root becomes a child of a new one, one level
// coarser, until the two agree. The second walks down, adding a node per
// level.
//
// The C++ returns a reference into a std::vector it goes on appending to,
// which is only safe because the last append is before the return; this
// returns the index instead.
func (f *fourFieldIndex) makeAvailable(lat uint32, lon int32, significantBits int) int {
	if len(f.tree) == 0 {
		f.baseLat = lat
		f.baseLon = lon
		f.baseSignificantBits = significantBits
		f.tree = append(f.tree, fourFieldEntry{})
		return 0
	}

	bitmask := ^(uint32(0xffffffff) >> f.baseSignificantBits)
	for lat&bitmask != f.baseLat&bitmask || uint32(lon)&bitmask != uint32(f.baseLon)&bitmask {
		f.baseSignificantBits--

		f.tree = append(f.tree, f.tree[0])
		f.tree[0] = fourFieldEntry{}
		child := -int32(len(f.tree)) + 1
		if f.baseLat&(0x80000000>>f.baseSignificantBits) != 0 {
			if uint32(f.baseLon)&(0x80000000>>f.baseSignificantBits) != 0 {
				f.tree[0].ne = child
			} else {
				f.tree[0].nw = child
			}
		} else {
			if uint32(f.baseLon)&(0x80000000>>f.baseSignificantBits) != 0 {
				f.tree[0].se = child
			} else {
				f.tree[0].sw = child
			}
		}

		bitmask = ^(uint32(0xffffffff) >> f.baseSignificantBits)
		f.baseLat &= bitmask
		f.baseLon = int32(uint32(f.baseLon) & bitmask)
	}

	curBits := f.baseSignificantBits
	curPos := 0
	for curBits < significantBits {
		field := f.fieldAt(curPos, lat&(0x80000000>>curBits) != 0,
			uint32(lon)&(0x80000000>>curBits) != 0)
		if *field < 0 {
			curPos = int(-*field)
		} else {
			*field = -int32(len(f.tree))
			curPos = len(f.tree)
			f.tree = append(f.tree, fourFieldEntry{})
		}
		curBits++
	}
	return curPos
}

// fieldAt returns the quadrant field of one node.
func (f *fourFieldIndex) fieldAt(pos int, north, east bool) *int32 {
	entry := &f.tree[pos]
	switch {
	case north && east:
		return &entry.ne
	case north:
		return &entry.nw
	case east:
		return &entry.se
	}
	return &entry.sw
}

// computeInsideParts ports Four_Field_Index::compute_inside_parts
// (four_field_index.cc:213-216 and 293-374).
func (f *fourFieldIndex) computeInsideParts() {
	if f.oracle != nil && len(f.tree) > 0 {
		f.computeInsidePartsAt(f.baseLat, f.baseLon, f.baseSignificantBits, 0, false, nil, nil)
	}
}

func (f *fourFieldIndex) computeInsidePartsAt(lat uint32, lon int32, significantBits int, pos int,
	sw bool, rSe, rNw *bool) {
	step := int32(uint32(0x80000000) >> significantBits)

	// The second branch is for a node that lies west of the map: only its two
	// eastern quadrants are real, and the outside answer passes straight
	// through them.
	if significantBits == 0 || f.minLon <= lon+step {
		se, nw, ne := false, false, false

		if f.tree[pos].sw < 0 {
			f.computeInsidePartsAt(lat, lon, significantBits+1, int(-f.tree[pos].sw), sw, &se, &nw)
		} else if f.tree[pos].sw > 0 {
			f.oracle.buildArea(sw, f.tree[pos].sw, &se, &nw)
		} else {
			f.tree[pos].sw = boolToInt32(sw)
			se, nw = sw, sw
		}

		if f.tree[pos].se < 0 {
			f.computeInsidePartsAt(lat, lon+step, significantBits+1, int(-f.tree[pos].se), se, rSe, nil)
		} else if f.tree[pos].se > 0 {
			f.oracle.buildArea(se, f.tree[pos].se, rSe, nil)
		} else {
			f.tree[pos].se = boolToInt32(se)
			if rSe != nil {
				*rSe = se
			}
		}

		if f.tree[pos].nw < 0 {
			f.computeInsidePartsAt(lat+uint32(step), lon, significantBits+1, int(-f.tree[pos].nw), nw, &ne, rNw)
		} else if f.tree[pos].nw > 0 {
			f.oracle.buildArea(nw, f.tree[pos].nw, &ne, rNw)
		} else {
			f.tree[pos].nw = boolToInt32(nw)
			ne = nw
			if rNw != nil {
				*rNw = nw
			}
		}

		if f.tree[pos].ne < 0 {
			f.computeInsidePartsAt(lat+uint32(step), lon+step, significantBits+1, int(-f.tree[pos].ne), ne, nil, nil)
		} else if f.tree[pos].ne > 0 {
			f.oracle.buildArea(ne, f.tree[pos].ne, nil, nil)
		} else {
			f.tree[pos].ne = boolToInt32(ne)
		}
		return
	}

	ne := false

	if f.tree[pos].se < 0 {
		f.computeInsidePartsAt(lat, lon+step, significantBits+1, int(-f.tree[pos].se), sw, rSe, &ne)
	} else if f.tree[pos].se > 0 {
		f.oracle.buildArea(sw, f.tree[pos].se, rSe, &ne)
	} else {
		f.tree[pos].se = boolToInt32(sw)
		if rSe != nil {
			*rSe = sw
		}
	}

	if f.tree[pos].ne < 0 {
		f.computeInsidePartsAt(lat+uint32(step), lon+step, significantBits+1, int(-f.tree[pos].ne), ne, nil, rNw)
	} else if f.tree[pos].ne > 0 {
		f.oracle.buildArea(ne, f.tree[pos].ne, nil, rNw)
	} else {
		f.tree[pos].ne = boolToInt32(ne)
		if rNw != nil {
			*rNw = ne
		}
	}
}

func boolToInt32(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// pointStatus ports Four_Field_Index::get_point_status (four_field_index.cc:
// 219-291): walk down to the leaf that holds the point, and let the oracle
// answer for the tile it names. A leaf of zero — a tile with no segments —
// answers 0, "outside".
//
// It walks to 32 bits, past the 15 the leaves were made at, which is why a
// leaf value found on the way is returned rather than descended into.
func (f *fourFieldIndex) pointStatus(lat, lon float64) int8 {
	if f.oracle == nil || len(f.tree) == 0 {
		return 0
	}

	ilat := geo.ILat(lat)
	ilon := geo.ILon(lon)

	curBits := f.baseSignificantBits
	curPos := 0
	for curBits < 32 {
		field := *f.fieldAt(curPos, ilat&(0x80000000>>curBits) != 0,
			uint32(ilon)&(0x80000000>>curBits) != 0)
		if field < 0 {
			curPos = int(-field)
		} else if field > 0 {
			return f.oracle.pointStatus(field, lat, lon)
		} else {
			return 0
		}
		curBits++
	}
	return 0
}
