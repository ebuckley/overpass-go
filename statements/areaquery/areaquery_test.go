package areaquery

import (
	"iter"
	"testing"

	"github.com/ebuckley/overpass-go/geomstore"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/diagnostics"
	"github.com/ebuckley/overpass-go/geo"
	"github.com/ebuckley/overpass-go/resource"
	"github.com/ebuckley/overpass-go/statement"
	"github.com/ebuckley/overpass-go/statements/query"
	"github.com/ebuckley/overpass-go/store"
)

func newGS() *statement.GlobalSettings {
	return &statement.GlobalSettings{Errors: diagnostics.NewErrorOutput()}
}

// squareRing returns a closed square ring spanning [minLat,maxLat] x
// [minLon,maxLon].
func squareRing(minLat, maxLat, minLon, maxLon float64) []geo.Point {
	return []geo.Point{
		{Lat: minLat, Lon: minLon},
		{Lat: minLat, Lon: maxLon},
		{Lat: maxLat, Lon: maxLon},
		{Lat: maxLat, Lon: minLon},
	}
}

func TestExecuteKeepsOnlyNodesInsideArea(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})   // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50}) // outside

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}}}
	rman.SwapSet("_", areaSet)

	s := New(1, map[string]string{"from": "_"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	nodes := got.Nodes[datatypes.UnindexedBucket]
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("expected only node 1 to survive, got %+v", nodes)
	}
}

func TestExecuteORSemanticsAcrossMultipleAreas(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 25, Lon: 25}) // inside area B only

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{
		{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}},   // area A
		{ID: 2, Rings: [][]geo.Point{squareRing(20, 30, 20, 30)}}, // area B
	}
	rman.SwapSet("candidates", areaSet)

	s := New(1, map[string]string{"from": "candidates"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	nodes := got.Nodes[datatypes.UnindexedBucket]
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("expected node 1 to be matched via area B (OR semantics), got %+v", nodes)
	}
}

func TestStandaloneExecuteOnlyTouchesNodes(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}}}
	rman.SwapSet("_", areaSet)

	s := New(1, map[string]string{"from": "_"}, gs)
	s.Execute(rman)

	got := rman.GetSet("_")
	if len(got.Ways) != 0 {
		t.Fatalf("expected area-query's own Execute to leave ways untouched, got %+v", got.Ways)
	}
}

func TestQueryConstraintFilterExpensiveKeepsWaysWithNodeInside(t *testing.T) {
	tx := store.NewMemTransaction()
	tx.PutNode(datatypes.NodeSkeleton{ID: 1, Lat: 5, Lon: 5})                    // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 2, Lat: 50, Lon: 50})                  // outside
	tx.PutWay(datatypes.WaySkeleton{ID: 100, NodeRefs: []datatypes.ObjectID{1}}) // has a member node inside
	tx.PutWay(datatypes.WaySkeleton{ID: 200, NodeRefs: []datatypes.ObjectID{2}}) // has no member node inside

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	areaSet := datatypes.NewSet()
	areaSet.Areas[datatypes.UnindexedBucket] = []datatypes.Area{{ID: 1, Rings: [][]geo.Point{squareRing(0, 10, 0, 10)}}}
	rman.SwapSet("candidates", areaSet)

	qs := query.New(1, map[string]string{"type": "way"}, gs)
	aq := New(1, map[string]string{"from": "candidates"}, gs)
	qs.AddStatement(aq, "")
	if gs.Errors.HasStaticError() {
		t.Fatalf("unexpected static errors: %v", gs.Errors.StaticErrors())
	}

	qs.Execute(rman)
	got := rman.GetSet("_")
	ways := got.Ways[datatypes.UnindexedBucket]
	if len(ways) != 1 || ways[0].ID != 100 {
		t.Fatalf("expected only way 100 to survive, got %+v", ways)
	}
}

// --- the implicit-area path (Phase 19) ------------------------------------

// putSquare writes a closed square way of id `id` with corners at the four
// combinations of (minLat|maxLat, minLon|maxLon), and returns it.
func putSquare(tx *store.MemTransaction, id datatypes.ObjectID, minLat, maxLat, minLon, maxLon float64) datatypes.WaySkeleton {
	corners := [][2]float64{{minLat, minLon}, {minLat, maxLon}, {maxLat, maxLon}, {maxLat, minLon}}
	refs := make([]datatypes.ObjectID, 0, 5)
	for i, c := range corners {
		nodeID := id*100 + datatypes.ObjectID(i)
		tx.PutNode(datatypes.NodeSkeleton{ID: nodeID, Lat: c[0], Lon: c[1]})
		refs = append(refs, nodeID)
	}
	refs = append(refs, refs[0])
	w := datatypes.WaySkeleton{ID: id, NodeRefs: refs}
	tx.PutWay(w)
	return w
}

// TestClosedWayOfTheInputSetIsAnArea pins the whole point of Phase 19: no
// datatypes.Area anywhere, only a closed way in the input set.
func TestClosedWayOfTheInputSetIsAnArea(t *testing.T) {
	tx := store.NewMemTransaction()
	square := putSquare(tx, 1, 50.5, 50.5001, 7.5, 7.5001)
	tx.PutNode(datatypes.NodeSkeleton{ID: 9, Lat: 50.50005, Lon: 7.50005}) // inside
	tx.PutNode(datatypes.NodeSkeleton{ID: 10, Lat: 50.6, Lon: 7.6})        // outside

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	input := datatypes.NewSet()
	input.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{square}
	rman.SwapSet("zone", input)

	s := New(1, map[string]string{"from": "zone", "into": "result"}, gs)
	s.Execute(rman)

	// The way's own four corner nodes are on the border, and the border counts
	// as inside here (accept_border true at area_query.cc:277), so they are
	// expected beside the probe node.
	found := map[datatypes.ObjectID]bool{}
	for _, n := range rman.GetSet("result").Nodes[datatypes.UnindexedBucket] {
		found[n.ID] = true
	}
	if !found[9] || found[10] || len(found) != 5 {
		t.Fatalf("expected the probe node inside and the four corners, and nothing else, got %+v", found)
	}
}

// TestAnOpenWayOfTheInputSetIsNotAnArea pins refill's own closedness test
// (tilewise_geometry.h:604).
func TestAnOpenWayOfTheInputSetIsNotAnArea(t *testing.T) {
	tx := store.NewMemTransaction()
	square := putSquare(tx, 1, 50.5, 50.5001, 7.5, 7.5001)
	square.NodeRefs = square.NodeRefs[:len(square.NodeRefs)-1] // open it
	tx.PutNode(datatypes.NodeSkeleton{ID: 9, Lat: 50.50005, Lon: 7.50005})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	input := datatypes.NewSet()
	input.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{square}
	rman.SwapSet("zone", input)

	s := New(1, map[string]string{"from": "zone", "into": "result"}, gs)
	s.Execute(rman)

	if nodes := rman.GetSet("result").Nodes[datatypes.UnindexedBucket]; len(nodes) != 0 {
		t.Fatalf("expected an open way to be no area at all, got %+v", nodes)
	}
}

// TestRefTurnsTheImplicitPathOff pins areas_from_input (area_query.h:82)
// together with the gap the C++'s own empty-area-database configuration has:
// a "ref" names an area of an index this rewrite does not hold.
func TestRefTurnsTheImplicitPathOff(t *testing.T) {
	tx := store.NewMemTransaction()
	square := putSquare(tx, 1, 50.5, 50.5001, 7.5, 7.5001)
	tx.PutNode(datatypes.NodeSkeleton{ID: 9, Lat: 50.50005, Lon: 7.50005})

	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, tx)
	input := datatypes.NewSet()
	input.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{square}
	rman.SwapSet("zone", input)

	s := New(1, map[string]string{"from": "zone", "into": "result", "ref": "2400000001"}, gs)
	if gs.Errors.HasStaticError() {
		t.Fatalf("a positive ref must not be a static error: %v", gs.Errors.StaticErrors())
	}
	s.Execute(rman)

	if nodes := rman.GetSet("result").Nodes[datatypes.UnindexedBucket]; len(nodes) != 0 {
		t.Fatalf("expected a ref to find nothing here, got %+v", nodes)
	}
}

// TestRefMustBePositive pins area_query.cc:447-453's own message.
func TestRefMustBePositive(t *testing.T) {
	gs := newGS()
	New(1, map[string]string{"ref": "-3"}, gs)

	want := `For the attribute "ref" of the element "area-query" the only allowed values are positive integers.`
	for _, e := range gs.Errors.StaticErrors() {
		if e == want {
			return
		}
	}
	t.Fatalf("expected %q, got %v", want, gs.Errors.StaticErrors())
}

// --- the cost of the constraint path (the storage-seam follow-up) ---------

// countingTxn counts the by-id node reads that go through it. It is a
// store.Transaction and nothing else: it delegates every method.
type countingTxn struct {
	inner store.Transaction
	nodes int
}

func (c *countingTxn) NodeByID(id datatypes.ObjectID) (datatypes.NodeSkeleton, bool) {
	c.nodes++
	return c.inner.NodeByID(id)
}

func (c *countingTxn) WayByID(id datatypes.ObjectID) (datatypes.WaySkeleton, bool) {
	return c.inner.WayByID(id)
}

func (c *countingTxn) RelationByID(id datatypes.ObjectID) (datatypes.RelationSkeleton, bool) {
	return c.inner.RelationByID(id)
}

func (c *countingTxn) Nodes(sel store.Selection) iter.Seq[datatypes.NodeSkeleton] {
	return c.inner.Nodes(sel)
}

func (c *countingTxn) Ways(sel store.Selection) iter.Seq[datatypes.WaySkeleton] {
	return c.inner.Ways(sel)
}

func (c *countingTxn) Relations(sel store.Selection) iter.Seq[datatypes.RelationSkeleton] {
	return c.inner.Relations(sel)
}

// TestFilterExpensiveReadsEachCoordinateOnce pins that the constraint path
// does not build the store-level hint box, which it never reads: an earlier
// draft built it in testerFor, which read every coordinate of every source
// way a second time, one NodeByID each. Against a file-backed store that is
// one tree descent per node reference, paid for a value that is dropped.
func TestFilterExpensiveReadsEachCoordinateOnce(t *testing.T) {
	tx := store.NewMemTransaction()
	source := putSquare(tx, 1, 50.5, 50.6, 7.5, 7.6)
	candidate := putSquare(tx, 2, 50.51, 50.52, 7.51, 7.52)

	// What the two tile builds cost on their own, measured the same way.
	areaCounter := &countingTxn{inner: tx}
	geomstore.Areas([]datatypes.WaySkeleton{source}, areaCounter)
	wayCounter := &countingTxn{inner: tx}
	geomstore.Ways([]datatypes.WaySkeleton{candidate}, wayCounter)
	want := areaCounter.nodes + wayCounter.nodes

	counter := &countingTxn{inner: tx}
	gs := newGS()
	rman := resource.NewManager(resource.Limits{}, gs.Errors, counter)
	zone := datatypes.NewSet()
	zone.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{source}
	rman.SwapSet("zone", zone)

	s := New(1, map[string]string{"from": "zone"}, gs).(*Statement)
	set := datatypes.NewSet()
	set.Ways[datatypes.UnindexedBucket] = []datatypes.WaySkeleton{candidate}
	s.QueryConstraint().FilterExpensive(s, rman, set)

	if ways := set.Ways[datatypes.UnindexedBucket]; len(ways) != 1 {
		t.Fatalf("the candidate way is inside the source square, got %+v", ways)
	}
	if counter.nodes > want {
		t.Errorf("FilterExpensive read %d nodes by id, want no more than %d: it is reading the source coordinates twice", counter.nodes, want)
	}
}
