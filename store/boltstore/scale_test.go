// This file is the scale spike: it fills a synthetic store and measures the
// five costs which decide whether a country-sized database is usable, each
// one beside the same cost at 200,000 nodes.
//
// Its prior art is selectivity_test.go in every way. The subject is the
// cost, the timed half is skipped by -short, the tolerance is a ratio
// against a baseline measured in the same run and never an absolute time,
// and there is a deterministic half which needs no big store.
//
// # The five costs
//
//	1  ingest: wall time, peak heap, file size   the batching and the index buffers
//	2  a full node scan                          the floor under every statement
//	3  a city-sized bbox                         the cell index doing its job
//	4  a geometry read over ways                 one tree descent per node reference
//	5  an upward recursion                       way_by_node against the scan it replaces
//
// # The locality caveat, which decides how every number here is read
//
// store/synth has uniform-random ids and coordinates. Real OSM data does
// not: elements which are near each other were made at the same time, so
// they have nearby ids, and the ways of one region name nodes which are also
// near each other in id order. Every read path of this package is a B+tree,
// and a B+tree rewards exactly that locality. So a number measured here is
// *pessimistic*: a good one is a lower bound on the real thing, and a bad
// one is not automatically a real failure.
//
// # How the country was measured
//
// The default big size is a few million nodes, which is what a test may cost
// on a laptop. The country itself is the same code with a bigger number:
//
//	OVERPASS_SCALE_NODES=55977205 OVERPASS_SCALE_DIR=/var/tmp \
//	    go test ./store/boltstore/ -run TestTheFiveCosts -timeout 4h -v
//
// The table that run printed is in PLAN.md, with its date and its machine,
// so that the next person does not measure it again. OVERPASS_SCALE_DIR is
// there because the country's database is several gigabytes and the default
// temporary directory is often a memory-backed filesystem, which measures
// the wrong thing and then fills up.
package boltstore

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/geomstore"
	"github.com/ebuckley/overpass-go/store"
	"github.com/ebuckley/overpass-go/store/synth"
)

// baselineNodes is the size every big number is reported beside. It is the
// 200,000 of selectivity_test.go, so that the two files quote one baseline.
const baselineNodes = 200_000

// defaultBigNodes is the big size when the environment names none. It is
// twenty times the baseline, which is enough for a per-element cost to
// separate from the fixed cost of opening a file and small enough that the
// case runs in about a minute.
const defaultBigNodes = 4_000_000

// sampleWays and sampleNodes are how many elements the two random-access
// costs touch. They are the same at both sizes on purpose: cost 4 and cost 5
// are *per operation*, so the work must not grow with the store or the two
// columns are not comparable.
const (
	sampleWays  = 2_000
	sampleNodes = 2_000
)

// citySharePerMille is how much of the store the city-sized box names, in
// parts per thousand. A city inside a country extract is about this
// selective: Wellington is roughly 0.2 % of the New Zealand extract's nodes.
//
// It is a share and not a number of degrees because store/synth spreads its
// nodes uniformly over the whole world, where real data is in a country. A
// box of a city's *degrees* over a uniform world names two nodes and
// measures nothing. A box of a city's *share* measures what the cell index
// costs when it answers with that many elements, which is the subject.
const citySharePerMille = 2

// costs is one row of the table: the five costs of one store.
type costs struct {
	nodes int
	ways  int

	ingest   time.Duration
	peakHeap uint64
	fileSize int64

	fullScan  time.Duration
	scanCount int

	cityBbox  time.Duration
	cityCount int

	geometry      time.Duration
	geometryPos   int
	recurseIndex  time.Duration
	recurseScan   time.Duration
	recurseParent int
}

// scaleDir is where a measured database is written. The default is the
// test's own temporary directory; OVERPASS_SCALE_DIR overrides it, because a
// country-sized database is several gigabytes and the default temporary
// directory is often in memory.
func scaleDir(tb testing.TB) string {
	if dir := os.Getenv("OVERPASS_SCALE_DIR"); dir != "" {
		path, err := os.MkdirTemp(dir, "overpass-scale-")
		if err != nil {
			tb.Fatalf("making a directory under OVERPASS_SCALE_DIR: %v", err)
		}
		tb.Cleanup(func() { os.RemoveAll(path) })
		return path
	}
	return tb.TempDir()
}

// bigNodes is the size of the big column. OVERPASS_SCALE_NODES names it, and
// the country is that variable set to store/synth's own NZNodes.
func bigNodes(tb testing.TB) int {
	value := os.Getenv("OVERPASS_SCALE_NODES")
	if value == "" {
		return defaultBigNodes
	}
	n, err := strconv.Atoi(strings.ReplaceAll(value, "_", ""))
	if err != nil || n < 1 {
		tb.Fatalf("OVERPASS_SCALE_NODES=%q is not a node count", value)
	}
	return n
}

// heapSampler watches the live heap while something runs, and reports the
// largest value it saw.
//
// It is a sampler and not a pair of readings because the subject is the
// *peak*: the writer frees each index buffer as it writes it, so a reading
// taken at the end misses the moment the buffers were all live. The interval
// is a compromise — ReadMemStats stops the world, so a fine one would change
// what it measures.
type heapSampler struct {
	peak atomic.Uint64
	stop chan struct{}
	done chan struct{}
}

func startHeapSampler() *heapSampler {
	s := &heapSampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		var m runtime.MemStats
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > s.peak.Load() {
					s.peak.Store(m.HeapAlloc)
				}
			}
		}
	}()
	return s
}

func (s *heapSampler) finish() uint64 {
	close(s.stop)
	<-s.done
	return s.peak.Load()
}

// measure fills a store of the given size and measures the five costs of it.
// It returns with the database closed and its file removed.
func measure(tb testing.TB, nodes int) costs {
	tb.Helper()

	src := synth.Scaled(nodes, 20260830)
	c := costs{nodes: src.Nodes, ways: src.Ways}
	path := filepath.Join(scaleDir(tb), "scale.db")

	// Cost 1: the ingest.
	sampler := startHeapSampler()
	start := time.Now()
	w, err := NewWriter(path, "")
	if err != nil {
		tb.Fatalf("NewWriter: %v", err)
	}
	src.Fill(w)
	if err := w.Close(); err != nil {
		tb.Fatalf("Close: %v", err)
	}
	c.ingest = time.Since(start)
	c.peakHeap = sampler.finish()

	info, err := os.Stat(path)
	if err != nil {
		tb.Fatalf("Stat: %v", err)
	}
	c.fileSize = info.Size()

	db, err := Open(path)
	if err != nil {
		tb.Fatalf("Open: %v", err)
	}
	defer db.Close()
	tx, err := db.Read()
	if err != nil {
		tb.Fatalf("Read: %v", err)
	}
	defer tx.Close()

	// Cost 2: the full node scan, which is the floor under every
	// statement. It is measured cold, before anything else has touched
	// the file, because that is the state a query starts in.
	start = time.Now()
	for range tx.Nodes(store.All()) {
		c.scanCount++
	}
	c.fullScan = time.Since(start)
	if c.scanCount != src.Nodes {
		tb.Fatalf("the full scan gave %d nodes, want %d", c.scanCount, src.Nodes)
	}

	// Cost 3: the city-sized box.
	start = time.Now()
	for range tx.Nodes(citySelection()) {
		c.cityCount++
	}
	c.cityBbox = time.Since(start)

	// Cost 4: a geometry read over ways — one tree descent per node
	// reference, which is the likeliest cliff.
	rng := rand.New(rand.NewSource(7))
	wayIDs := make([]datatypes.ObjectID, 0, sampleWays)
	for range sampleWays {
		wayIDs = append(wayIDs, datatypes.ObjectID(rng.Intn(src.Ways)+1))
	}
	start = time.Now()
	for _, id := range wayIDs {
		way, ok := tx.WayByID(id)
		if !ok {
			tb.Fatalf("way %d is missing from a store of %d ways", id, src.Ways)
		}
		g := geomstore.ForWay(way, tx, nil, geomstore.DetailFull)
		c.geometryPos += len(g.Positions())
	}
	c.geometry = time.Since(start)

	// Cost 5: an upward recursion, both ways round — the way_by_node seek
	// and the full scan of every way which it replaces.
	nodeIDs := make([]datatypes.ObjectID, 0, sampleNodes)
	for range sampleNodes {
		nodeIDs = append(nodeIDs, datatypes.ObjectID(rng.Intn(src.Nodes)+1))
	}
	start = time.Now()
	for range store.WaysByNode(tx, nodeIDs) {
		c.recurseParent++
	}
	c.recurseIndex = time.Since(start)

	start = time.Now()
	scanned := 0
	for range store.WaysByNode(withoutParentIndex{tx}, nodeIDs) {
		scanned++
	}
	c.recurseScan = time.Since(start)
	if scanned != c.recurseParent {
		tb.Errorf("the index found %d parent ways and the scan found %d: they must agree",
			c.recurseParent, scanned)
	}

	if err := tx.Err(); err != nil {
		tb.Fatalf("the read transaction reported %v", err)
	}
	return c
}

// citySelection is the box of cost 3: one which names about
// citySharePerMille of a uniformly filled store. See that constant.
//
// The box is square in degrees and is kept inside the valid range of both
// coordinates, because store.WithinBbox refuses a box which crosses the
// antimeridian and answers such a box with a full scan — which would report
// the cell index as free while it did nothing at all.
func citySelection() store.Selection {
	const worldArea = 360.0 * 180.0
	side := 0.0
	area := worldArea * float64(citySharePerMille) / 1000
	for side*side < area {
		side += 0.01
	}
	// Near Wellington, which is only a nicety — the generator's nodes are
	// uniform, so one box is as good as another — and then slid west and
	// north until it fits, because at this share the box is about eleven
	// degrees across and Wellington is close to the antimeridian.
	south, west := -41.3-side/2, 174.8-side/2
	if west+side > 180 {
		west = 180 - side
	}
	if south < -90 {
		south = -90
	}
	return store.WithinBbox(south, west, south+side, west+side)
}

// withoutParentIndex hides a backend's ParentIndex, so that
// store.WaysByNode takes the full-scan fallback. It is how cost 5 measures
// the scan the index replaces, in the same run and over the same data.
type withoutParentIndex struct{ store.Transaction }

// report prints the two columns and the growth between them. It is the
// output of the spike, and the thing which goes into PLAN.md.
func report(tb testing.TB, small, big costs) {
	tb.Helper()

	ratio := func(a, b float64) string {
		if a == 0 {
			return "n/a"
		}
		return fmt.Sprintf("%.1fx", b/a)
	}
	dur := func(d time.Duration) string { return fmt.Sprintf("%.3f s", d.Seconds()) }
	mb := func(n uint64) string { return fmt.Sprintf("%.0f MB", float64(n)/(1<<20)) }

	var b strings.Builder
	fmt.Fprintf(&b, "\nthe five costs, %d nodes against %d\n\n", small.nodes, big.nodes)
	fmt.Fprintf(&b, "| cost | %d nodes | %d nodes | growth |\n", small.nodes, big.nodes)
	fmt.Fprintf(&b, "|---|---|---|---|\n")
	row := func(name, a, c, g string) { fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", name, a, c, g) }

	row("1 ingest, wall time", dur(small.ingest), dur(big.ingest),
		ratio(small.ingest.Seconds(), big.ingest.Seconds()))
	row("1 ingest, peak heap", mb(small.peakHeap), mb(big.peakHeap),
		ratio(float64(small.peakHeap), float64(big.peakHeap)))
	row("1 file size", mb(uint64(small.fileSize)), mb(uint64(big.fileSize)),
		ratio(float64(small.fileSize), float64(big.fileSize)))
	row("2 full node scan", dur(small.fullScan), dur(big.fullScan),
		ratio(small.fullScan.Seconds(), big.fullScan.Seconds()))
	row("2 per node", fmt.Sprintf("%.0f ns", perOp(small.fullScan, small.scanCount)),
		fmt.Sprintf("%.0f ns", perOp(big.fullScan, big.scanCount)),
		ratio(perOp(small.fullScan, small.scanCount), perOp(big.fullScan, big.scanCount)))
	row("3 city-sized bbox",
		fmt.Sprintf("%s, %d nodes", dur(small.cityBbox), small.cityCount),
		fmt.Sprintf("%s, %d nodes", dur(big.cityBbox), big.cityCount),
		ratio(small.cityBbox.Seconds(), big.cityBbox.Seconds()))
	row("4 geometry, "+strconv.Itoa(sampleWays)+" ways", dur(small.geometry), dur(big.geometry),
		ratio(small.geometry.Seconds(), big.geometry.Seconds()))
	row("4 per node reference",
		fmt.Sprintf("%.0f ns", perOp(small.geometry, small.geometryPos)),
		fmt.Sprintf("%.0f ns", perOp(big.geometry, big.geometryPos)),
		ratio(perOp(small.geometry, small.geometryPos), perOp(big.geometry, big.geometryPos)))
	row("5 recursion, index", dur(small.recurseIndex), dur(big.recurseIndex),
		ratio(small.recurseIndex.Seconds(), big.recurseIndex.Seconds()))
	row("5 recursion, full scan", dur(small.recurseScan), dur(big.recurseScan),
		ratio(small.recurseScan.Seconds(), big.recurseScan.Seconds()))
	row("5 index against scan",
		ratio(small.recurseIndex.Seconds(), small.recurseScan.Seconds()),
		ratio(big.recurseIndex.Seconds(), big.recurseScan.Seconds()), "")

	fmt.Fprintf(&b, "\nread every number with the locality caveat of store/synth: uniform-random\n")
	fmt.Fprintf(&b, "ids and coordinates give worse locality than real OSM data, so a good\n")
	fmt.Fprintf(&b, "number here is a lower bound and a bad one is not automatically a real\n")
	fmt.Fprintf(&b, "failure.\n")
	tb.Log(b.String())
}

// perOp is a cost in nanoseconds for one element of a total.
func perOp(d time.Duration, count int) float64 {
	if count == 0 {
		return 0
	}
	return float64(d.Nanoseconds()) / float64(count)
}

// TestTheFiveCosts is the spike. It measures the five costs at the baseline
// and at the big size, prints the table, and fails only if a per-element
// cost has grown far more than the store did.
//
// The bars are on per-element costs and are ratios against the baseline of
// the same run, never absolute times: an absolute bar is a bar which fails
// on somebody else's machine. They are also deliberately loose. The spike
// ends at a table, not at a threshold — what these bars catch is a later
// change which puts a *cliff* back, where the cost per element grows by an
// order of magnitude with the store.
func TestTheFiveCosts(t *testing.T) {
	if testing.Short() {
		t.Skip("this case builds two stores big enough to time")
	}

	small := measure(t, baselineNodes)
	big := measure(t, bigNodes(t))
	report(t, small, big)

	if big.nodes <= small.nodes {
		t.Skipf("the big size %d is not bigger than the baseline %d: nothing to compare",
			big.nodes, small.nodes)
	}

	// A scan reads one element after another out of a page it is already
	// on, so its cost per node must be about flat however big the store
	// is. Measured at 4 M against 200 k it grows by well under two.
	if got := perOp(big.fullScan, big.scanCount) / perOp(small.fullScan, small.scanCount); got > 6 {
		t.Errorf("a full node scan costs %.1f times as much per node at %d nodes as at %d: the scan is no longer linear",
			got, big.nodes, small.nodes)
	}

	// A geometry read is one tree descent per node reference, so its cost
	// per reference grows with the depth of the tree, which is a
	// logarithm. Twenty times the elements is about one more level.
	if got := perOp(big.geometry, big.geometryPos) / perOp(small.geometry, small.geometryPos); got > 10 {
		t.Errorf("a geometry read costs %.1f times as much per node reference at %d nodes as at %d: the by-id path has a cliff in it",
			got, big.nodes, small.nodes)
	}

	// The whole point of way_by_node is that a recursion does not read
	// every way. At the big size the seek must beat the scan it replaces.
	if big.recurseIndex >= big.recurseScan {
		t.Errorf("at %d nodes the way_by_node seek took %v against %v for the full scan it replaces: the index is not paying",
			big.nodes, big.recurseIndex, big.recurseScan)
	}
}

// TestTheCitySelectionIsSelective is the deterministic half, and it needs no
// big store: it pins the box cost 3 uses, which is the one part of the
// measurement which can be silently wrong.
//
// A box which the seam refuses becomes All(), and a measurement of All()
// under the name of a bbox would report the cell index as free while it did
// nothing at all. A box past the bail-out of nodeRecordsInBbox would do the same
// the other way round.
func TestTheCitySelectionIsSelective(t *testing.T) {
	sel := citySelection()
	if sel.Bbox == nil {
		t.Fatal("the city box was refused by store.WithinBbox and became a full scan: cost 3 would measure the scan")
	}

	// The share it should name, checked against the store the spike
	// actually reads: a small one of the same generator.
	tx := worldStore(t, 20000)
	records, ok := tx.nodeRecordsInBbox(*sel.Bbox)
	if !ok {
		t.Fatal("the city box gave up on the cell index: cost 3 would measure a full scan")
	}
	if len(records)*4 > tx.nodeCount {
		t.Errorf("the city box named %d of %d nodes, which is past the bail-out", len(records), tx.nodeCount)
	}
}
