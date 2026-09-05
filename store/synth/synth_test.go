// This file proves the three claims the package makes: the mix is the
// measured one, the same seed makes the same elements, and a fill holds one
// element and not a list of them.
//
// Every case runs at a small scale and needs no big store. That is the point
// of testing a generator through a counting sink: the proportions of 100,000
// nodes are the proportions of 56 million, and a case which needs a country
// is a case nobody runs.
package synth

import (
	"runtime"
	"testing"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

// counter is a store.Sink which keeps totals and never keeps an element. It
// is what makes a mix measurable without a store.
type counter struct {
	nodes, ways, relations int
	taggedNodes            int
	nodeTags               int
	wayRefs, wayTags       int
	members, relTags       int
}

func (c *counter) PutNode(n datatypes.NodeSkeleton) {
	c.nodes++
	if len(n.Tags) > 0 {
		c.taggedNodes++
		c.nodeTags += len(n.Tags)
	}
}

func (c *counter) PutWay(w datatypes.WaySkeleton) {
	c.ways++
	c.wayRefs += len(w.NodeRefs)
	c.wayTags += len(w.Tags)
}

func (c *counter) PutRelation(r datatypes.RelationSkeleton) {
	c.relations++
	c.members += len(r.Members)
	c.relTags += len(r.Tags)
}

var _ store.Sink = (*counter)(nil)

// mean reports the average of a total over a count, which is the form every
// measured figure of the extract is written in.
func mean(total, count int) float64 {
	if count == 0 {
		return 0
	}
	return float64(total) / float64(count)
}

// near reports whether got is within tol of want. The tolerance is wide,
// because the mix is a random draw and a bar which is tight is a bar which
// fails on one seed in ten.
func near(got, want, tol float64) bool {
	d := got - want
	if d < 0 {
		d = -d
	}
	return d <= tol
}

// TestTheMixMatchesTheExtract is the acceptance case of the proportions. The
// figures are the ones the package doc comment quotes, and they are quoted
// again here on purpose: a test which read the constants would pass however
// wrong they were.
func TestTheMixMatchesTheExtract(t *testing.T) {
	var c counter
	Scaled(100_000, 1).Fill(&c)

	if c.nodes != 100_000 {
		t.Errorf("wrote %d nodes, want 100000", c.nodes)
	}

	// The way and relation counts are the country's proportions, so they
	// are arithmetic and not a draw.
	wantWays := int(int64(100_000) * NZWays / NZNodes)
	wantRels := int(int64(100_000) * NZRelations / NZNodes)
	if c.ways != wantWays {
		t.Errorf("wrote %d ways, want %d", c.ways, wantWays)
	}
	if c.relations != wantRels {
		t.Errorf("wrote %d relations, want %d", c.relations, wantRels)
	}

	// 7.5 % of nodes carry tags, 3.4 tags each.
	if share := mean(c.taggedNodes, c.nodes) * 100; !near(share, 7.5, 0.5) {
		t.Errorf("%.2f %% of nodes carry tags, want about 7.5 %%", share)
	}
	if got := mean(c.nodeTags, c.taggedNodes); !near(got, 3.4, 0.1) {
		t.Errorf("a tagged node carries %.2f tags, want about 3.4", got)
	}

	// A way has 13.6 node references and 3.2 tags. The 3.2 is the figure
	// which was 3.4 before, because randomTags held one probability for
	// two different averages.
	if got := mean(c.wayRefs, c.ways); !near(got, 13.6, 0.15) {
		t.Errorf("a way has %.2f node references, want about 13.6", got)
	}
	if got := mean(c.wayTags, c.ways); !near(got, 3.2, 0.1) {
		t.Errorf("a way has %.2f tags, want about 3.2", got)
	}

	// Relation membership is this package's own choice, and it is exact.
	if got := mean(c.members, c.relations); got != membersPerRelation {
		t.Errorf("a relation has %.2f members, want exactly %d", got, membersPerRelation)
	}
}

// TestCountryIsTheMeasuredExtract pins that Country gives the three counts
// the extract was measured at, which is what makes Country written in terms
// of Scaled safe: the division of Scaled must give the country back exactly.
func TestCountryIsTheMeasuredExtract(t *testing.T) {
	got := Country(1)
	want := Source{Nodes: NZNodes, Ways: NZWays, Relations: NZRelations, Seed: 1}
	if got != want {
		t.Errorf("Country(1) = %+v, want %+v", got, want)
	}
	if total := got.Total(); total != 60_684_387 {
		t.Errorf("the country is %d elements, want the measured 60684387", total)
	}
}

// TestScaledKeepsAShapeAtEverySize pins that a source is never empty of a
// kind, however small it is asked to be. A measurement at a size which has
// no way is a measurement of a different store.
func TestScaledKeepsAShapeAtEverySize(t *testing.T) {
	for _, nodes := range []int{-5, 0, 1, 10, 1000} {
		s := Scaled(nodes, 7)
		if s.Nodes < 1 || s.Ways < 1 || s.Relations < 1 {
			t.Errorf("Scaled(%d) = %+v, which has no element of some kind", nodes, s)
		}
	}
}

// recorder is a store.Sink which keeps every element, so that two runs can
// be compared element for element. It is the one place in this package which
// holds a store, and it is why the case it serves is small.
type recorder struct {
	nodes     []datatypes.NodeSkeleton
	ways      []datatypes.WaySkeleton
	relations []datatypes.RelationSkeleton
}

func (r *recorder) PutNode(n datatypes.NodeSkeleton) { r.nodes = append(r.nodes, n) }
func (r *recorder) PutWay(w datatypes.WaySkeleton)   { r.ways = append(r.ways, w) }
func (r *recorder) PutRelation(x datatypes.RelationSkeleton) {
	r.relations = append(r.relations, x)
}

// TestTheSameSeedMakesTheSameElements is the determinism claim, which every
// measurement rests on: two runs of a benchmark must read one store.
func TestTheSameSeedMakesTheSameElements(t *testing.T) {
	var first, second recorder
	Scaled(2_000, 42).Fill(&first)
	Scaled(2_000, 42).Fill(&second)

	if len(first.nodes) != len(second.nodes) {
		t.Fatalf("two runs wrote %d and %d nodes", len(first.nodes), len(second.nodes))
	}
	for i := range first.nodes {
		a, b := first.nodes[i], second.nodes[i]
		if a.ID != b.ID || a.Lat != b.Lat || a.Lon != b.Lon || len(a.Tags) != len(b.Tags) {
			t.Fatalf("node %d differs between two runs: %+v and %+v", i, a, b)
		}
		for k, v := range a.Tags {
			if b.Tags[k] != v {
				t.Fatalf("node %d tag %q differs between two runs", i, k)
			}
		}
	}
	for i := range first.ways {
		a, b := first.ways[i], second.ways[i]
		if a.ID != b.ID || len(a.NodeRefs) != len(b.NodeRefs) {
			t.Fatalf("way %d differs between two runs", i)
		}
		for k := range a.NodeRefs {
			if a.NodeRefs[k] != b.NodeRefs[k] {
				t.Fatalf("way %d reference %d differs between two runs", i, k)
			}
		}
	}
	for i := range first.relations {
		if len(first.relations[i].Members) != len(second.relations[i].Members) {
			t.Fatalf("relation %d differs between two runs", i)
		}
	}
}

// TestADifferentSeedMakesDifferentElements is the other half of the same
// claim. A generator which ignored its seed would pass the case above.
func TestADifferentSeedMakesDifferentElements(t *testing.T) {
	var a, b recorder
	Scaled(2_000, 1).Fill(&a)
	Scaled(2_000, 2).Fill(&b)

	same := 0
	for i := range a.nodes {
		if a.nodes[i].Lat == b.nodes[i].Lat && a.nodes[i].Lon == b.nodes[i].Lon {
			same++
		}
	}
	if same == len(a.nodes) {
		t.Error("two seeds placed every node the same way: the seed is not used")
	}
}

// TestReferencesAreInRange pins that a way names a node which exists and a
// relation names a member which does. A generator which pointed past the end
// of the store would make every recursion measurement meaningless.
func TestReferencesAreInRange(t *testing.T) {
	var r recorder
	s := Scaled(5_000, 3)
	s.Fill(&r)

	for _, w := range r.ways {
		for _, ref := range w.NodeRefs {
			if ref < 1 || int(ref) > s.Nodes {
				t.Fatalf("way %d names node %d, which is outside 1..%d", w.ID, ref, s.Nodes)
			}
		}
	}
	for _, rel := range r.relations {
		for _, m := range rel.Members {
			limit := s.Nodes
			switch m.Type {
			case "way":
				limit = s.Ways
			case "relation":
				limit = s.Relations
			}
			if m.Ref < 1 || int(m.Ref) > limit {
				t.Fatalf("relation %d names %s %d, which is outside 1..%d", rel.ID, m.Type, m.Ref, limit)
			}
		}
	}
}

// TestIDsAscendWithinEachType pins the order Fill claims to write in. It is
// the hint boltstore.Writer's element buckets are free because of, so a
// generator which shuffled would measure a cost no real extract has.
func TestIDsAscendWithinEachType(t *testing.T) {
	var r recorder
	Scaled(3_000, 5).Fill(&r)

	for i := 1; i < len(r.nodes); i++ {
		if r.nodes[i].ID <= r.nodes[i-1].ID {
			t.Fatalf("node ids do not ascend at %d: %d after %d", i, r.nodes[i].ID, r.nodes[i-1].ID)
		}
	}
	for i := 1; i < len(r.ways); i++ {
		if r.ways[i].ID <= r.ways[i-1].ID {
			t.Fatalf("way ids do not ascend at %d", i)
		}
	}
	for i := 1; i < len(r.relations); i++ {
		if r.relations[i].ID <= r.relations[i-1].ID {
			t.Fatalf("relation ids do not ascend at %d", i)
		}
	}
}

// fillHeap fills a source of the given size into a sink which keeps nothing,
// and reports how much live heap the fill left behind.
//
// The counter sink is what makes the number mean anything: it holds no
// element, so whatever is still live after the fill is what Fill itself
// kept.
func fillHeap(tb testing.TB, nodes int) uint64 {
	tb.Helper()

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	var c counter
	Scaled(nodes, 11).Fill(&c)

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	// The sink is read after the measurement, so that the compiler cannot
	// decide the fill had no effect and remove it.
	if c.nodes != nodes {
		tb.Fatalf("filled %d nodes, want %d", c.nodes, nodes)
	}

	if after.HeapAlloc < before.HeapAlloc {
		return 0
	}
	return after.HeapAlloc - before.HeapAlloc
}

// TestFillHoldsOneElement is the memory claim. A generator which built its
// output first would allocate in proportion to the store; this one must not.
//
// The bar is a ratio between two sizes an order of magnitude apart, in the
// style of boltstore's own memory case, and not an absolute number of bytes:
// an absolute bar fails on a machine with a different garbage collector and
// says nothing about the shape of the growth, which is the whole subject.
func TestFillHoldsOneElement(t *testing.T) {
	if testing.Short() {
		t.Skip("this case fills two sources big enough to measure")
	}

	const small, large = 20_000, 200_000

	smallHeap := fillHeap(t, small)
	largeHeap := fillHeap(t, large)

	// A generator which held its output would be linear in the elements:
	// ten times the size, about ten times the heap. One which holds one
	// element is flat, so the two numbers are both near zero and their
	// difference is noise. The bar is therefore on the difference and not
	// on the ratio, because a ratio of two noisy small numbers is noise.
	const ceiling = 1 << 20 // one megabyte of slack for the allocator
	if largeHeap > smallHeap+ceiling {
		t.Errorf("filling %d elements held %d bytes and %d elements held %d bytes: the growth means Fill keeps its output",
			small, smallHeap, large, largeHeap)
	}
	t.Logf("%d elements: %d bytes live; %d elements: %d bytes live", small, smallHeap, large, largeHeap)
}
