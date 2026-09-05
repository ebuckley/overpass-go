// This file (implicitarea.go) is the bridge between a way in a Set and
// geo.TileIndex, the tile machinery that answers "is this point inside that
// closed way".
//
// The C++ builds the same bridge twice, once per iterator, and both times out
// of a Way_Geometry_Store: Tilewise_Const_Area_Iterator::refill
// (data/tilewise_geometry.h:594-624), which keeps only the closed ways, and
// Tilewise_Way_Iterator::refill (1158-1188), which keeps every way. Areas and
// Ways below are those two.
//
// # Why a closed way is an area here
//
// The C++ engine has an area database, three indexes reached through a
// transaction of their own (rman.get_area_transaction()). It is derived data:
// the area updater fills it from ways and relations, and a query that runs
// against a database whose area files were never written still answers area
// questions — from the closed ways of the element database. The C++ suite's
// own area corpus is exactly that configuration
// (src/test-bin/run_unittests_implicit_areas.sh:99-100 creates the two area
// files empty and never runs the updater), and its expected documents are
// what an implicit area answers.
//
// This rewrite has no area database and does not grow one here. See PLAN.md
// Phase 19 for the decision and for what it leaves undone: an area id, and
// therefore `(area:<ref>)` and `id-query type="area"`, still needs the by-id
// index that only a prepared area database has.
package geomstore

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/store"
)

// IsClosedWay is the closedness test the C++ writes in five places
// (tilewise_geometry.h:604, coord_query.cc:199, area_query.cc:515,
// collect_members.h:872): at least one node reference, and the first the same
// as the last.
func IsClosedWay(w datatypes.WaySkeleton) bool {
	return len(w.NodeRefs) > 0 && w.NodeRefs[0] == w.NodeRefs[len(w.NodeRefs)-1]
}

// Areas cuts every closed way of ways into tiles and runs the sw_is_inside
// propagation, so the result can answer point and segment membership. An open
// way is skipped, and its position in ways is simply never a reference of the
// result. A reference is the position in ways.
func Areas(ways []datatypes.WaySkeleton, txn store.Transaction) *geo.TileIndex {
	tiles := geo.NewTileIndex()
	for i, w := range ways {
		if IsClosedWay(w) {
			tiles.Add(i, quadCoords(w, txn))
		}
	}
	tiles.Propagate()
	return tiles
}

// Ways cuts every way of ways into tiles, open ones included, and does not
// propagate: these are the ways being tested, not the polygons they are
// tested against.
func Ways(ways []datatypes.WaySkeleton, txn store.Transaction) *geo.TileIndex {
	tiles := geo.NewTileIndex()
	for i, w := range ways {
		tiles.Add(i, quadCoords(w, txn))
	}
	return tiles
}

// quadCoords is Way_Geometry_Store::get_geometry as the tile machinery wants
// it. Polyline's own divergence carries over: a node the store does not hold
// is left out rather than written as Quad_Coord(0, 0), which joins its two
// neighbours into one segment.
func quadCoords(w datatypes.WaySkeleton, txn store.Transaction) []geo.QuadCoord {
	points := Polyline(w, txn)
	result := make([]geo.QuadCoord, 0, len(points))
	for _, p := range points {
		result = append(result, geo.QuadCoordOf(p.Lat, p.Lon))
	}
	return result
}

// PointIndex is the index and the offset of one coordinate, the pair the tile
// machinery identifies a point by. It is Uint32_Index plus ll_lower, which is
// how the C++ node store holds a node.
func PointIndex(lat, lon float64) (idx, lower uint32) {
	ilat, ilon := geo.ILat(lat), geo.ILon(lon)
	return geo.LLUpper(ilat, ilon), geo.LLLower(ilat, ilon)
}
