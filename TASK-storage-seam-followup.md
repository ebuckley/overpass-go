# Task: the storage-seam follow-up

Six changes that came out of the review of the storage-seam work (PLAN.md,
"The storage seam, steps 1-3", 2026-08-28). One of them is a performance
cliff; the rest are correctness of the *record*, not of the answer.

No expected file changes. No statement gives a different answer after this
task. Every item is a change to how fast the engine reads, to what a doc
comment promises, or to what PLAN.md records.

Read `CLAUDE.md` first. Read the doc comments of `store/boltstore`,
`store/store.go` and `statements/areaquery` before you touch them: each item
below argues against a sentence that is written there now, and you must
change the sentence as well as the code.

Write in ASD-STE100 Simplified Technical English.

---

## Background you need

`store.Transaction` is six read methods. A `Selection` is a *hint*: a backend
may return more than the hint asks for, and must never return less. That
direction is load-bearing everywhere below — reading too much is always
correct, and a hint that is wrong loses elements silently.

`store/boltstore` is the file-backed backend. `Tx.Nodes` answers a
`Selection.Bbox` from the `nodes_by_cell` bucket: `nodesInBbox` collects the
ids of every node in a cell the box touches, and `byIDs` then does one
`bbolt.Bucket.Get` per id. `ok=false` from `nodesInBbox` means "read
everything instead", which is always allowed.

---

## Item 1 — the cell index makes a broad query slower than no index

**This is the one that matters. Do it first.**

### The measurement

200 000 nodes spread over the world, in one bbolt file, one read transaction.
`Tx.Nodes` walked to exhaustion:

| selection | elements yielded | time |
|---|---|---|
| `store.All()` | 200 000 | 18 ms |
| bbox, whole world | 200 000 | 120–172 ms |
| bbox, half the world | 58 601 | 33 ms |
| bbox, 20°×20° | 0 | 0.17 ms |

The index wins by orders of magnitude when it is selective, and loses about
7–10× when it is not. The crossover is near 30% selectivity.

### The cause

`store/boltstore/boltstore.go`, `nodesInBbox` (about line 588) and `byIDs`
(about line 445). A wide box materializes an id per node, sorts and compacts
the slice, and then `byIDs` pays a root-to-leaf tree descent for each id. A
scan is one cursor walk, which gets every element of a leaf page from the
leaf it is already on.

The queries that land in the slow region are ordinary ones: `bbox-query` over
a whole city, `around` with a large radius or a spread-out `from` set,
`area-query` over a large area.

The engine corpus cannot see this. Every fixture is small enough that both
paths finish instantly, which is why the cliff survived 536 passing cases.

### What to do

Make `nodesInBbox` return `ok=false` when the id list it built is a large
fraction of the whole node count. Reading everything is the answer that
cannot be wrong, and it is also the fast one here.

```go
if len(ids)*4 > t.nodeCount {
    return nil, false   // an index this unselective is slower than the scan
}
```

Pick the ratio deliberately and say in the comment why: the measurement above
puts the crossover near 30%, and one quarter is the safe side of it.

The node count must be cheap. `bbolt.Bucket.Stats()` walks the whole bucket,
so do **not** call it per query. Two options, and the second is better:

1. Cache it on `Tx` in `newTx`. Still one walk per transaction.
2. Write it into the `meta` bucket in `writeAll`, beside `format_version` and
   `osm_base`, and read it in `Open`. The store is written once and then only
   read, so the count never goes stale. This costs a format-version bump, and
   the bump is the point: `formatVersion` exists so that an older database
   fails as itself.

Take option 2 unless you find a reason not to, and record the reason.

A better fix exists and is more work: let the wide case walk the `nodes`
bucket with a cursor and skip the ids it does not want, instead of seeking
per id. Do not do it in this task. The bail-out gets almost all of the win
for four lines, and the cursor-and-skip version needs its own measurement.

### Acceptance

- A benchmark in `store/boltstore/` that pins the shape: a store large enough
  to separate the two paths, and one case each for a selective box, a broad
  box, and `All()`. Assert nothing about absolute time — assert that the
  broad box is not much slower than `All()`. A benchmark that only prints is
  not enough; a later change must fail if it puts the cliff back.
- The `nodesInBbox` doc comment says the bail-out exists, gives the crossover
  measurement, and says that the answer stays correct because "read
  everything" is always allowed.
- `store/boltstore/boltstore_test.go` keeps passing, including its cell-index
  cases at the poles and the antimeridian. Those go through the selective
  path and must not change.

---

## Item 2 — `areaquery` computes a selection the filter path never uses

`statements/areaquery/areaquery.go`.

`testerFor` (about line 233) now calls `boundsOf` (about line 260), which
calls `geomstore.Polyline` for every input way. Under bbolt that is one
`NodeByID`, and therefore one tree descent, per node reference of every
source way.

`FilterExpensive` (about line 182) calls `testerFor` and then reads only
`tester.tiles` and `tester.rings`. `tester.sel` is dead on that path. So the
constraint path pays a full geometry read of every source way for nothing,
once per call.

Worse, `geomstore.Areas` reads exactly the same coordinates on the line
above.

### What to do

Pick one:

- Have `geomstore.Areas` hand back the bounds it already computed. This is
  the cleanest — the coordinates are read once — but it changes a signature
  in `geomstore`, so check every caller.
- Compute `tester.sel` lazily, behind a method on `tester`, so that only
  `Execute` pays for it.
- Split `testerFor` into what `Execute` needs and what `FilterExpensive`
  needs.

Whichever you take, the comment on `tester.sel` must say which path builds it
and which does not.

### Acceptance

- `go test ./statements/areaquery/` and `go test ./engine/` clean.
- No call of `geomstore.Polyline` on the `FilterExpensive` path. A test that
  counts `NodeByID` calls through a counting `store.Transaction` wrapper is
  the direct way to pin it.

---

## Item 3 — `Tx` is not safe for concurrent use, and does not say so

`store/boltstore/boltstore.go`, `Tx` (about line 293) and `fail` (about line
339).

`fail` writes `t.err` with no synchronization, and `scan`, `byIDs` and
`decodeAt` all call it from inside an iterator. A bbolt read transaction is
otherwise safe for several goroutines at once, so the whole type reads as
though it were.

`engine/boltstore_test.go` shares one `Tx` across every case. That is correct
today only because no case calls `t.Parallel`. A server that shared one `Tx`
across requests would have a data race on the first corrupt value.

### What to do

Either:

- Add one sentence to the doc comment on `Tx`: one goroutine at a time, and
  `Err` is not synchronized. This is enough for now, and the silence is what
  is wrong, not the choice.
- Or guard `t.err` with a mutex or a `sync.Once` and say in the comment that
  the type is safe for several goroutines.

Take the first unless a caller needs the second. If you take the first, add
the same sentence to the doc comment of `engine/boltstore_test.go`'s shared
fixture, which is the caller that depends on it.

### Acceptance

- `go test -race ./engine/ ./store/...` clean, as it is now.
- The promise the type makes about goroutines is written down, either way.

---

## Item 4 — `Create` does not turn off syncing

`store/boltstore/boltstore.go`, `Create` (about line 126).

A bulk load into a fresh file has nothing to lose from a crash: the file is
worthless until `Create` returns. `bbolt.Options{NoSync: true}` with one
`tx.DB().Sync()` at the end removes the per-commit fsync.

On the 6400-node extract this does not matter. On a real extract it will.

Measure before and after on a store large enough to see it — a synthetic
200 000-node store is enough — and put the number in the comment. If the
number is small, do not make the change, and record that you measured.

---

## Item 5 — three comments that are wrong or incomplete

None of these changes behavior. All three are the "write the differences
down" rule.

**5a. `around.expandBBox` and `expandedBBoxContains` scale at opposite
latitudes.** `statements/around/around.go`, about lines 250 and 303.
`expandBBox` uses `max(|south|, |north|)`, the latitude *furthest* from the
equator. `expandedBBoxContains` uses the one *nearest* to it. The direction
is safe — the hint is wider than the filter, which is what the rule asks —
and the body comment of `expandBBox` says so. But the doc comment three lines
above says the expansion happens "the same way `expandedBBoxContains` expands
one", and a reader who stops at that sentence will believe the two agree.
Reword the first sentence.

**5b. `storetest` builds `store.Selection{Bbox: ...}` by hand.**
`store/storetest/storetest.go`, lines about 238 and 253. `store.WithinBbox`
says it is "the only way this repository builds one". Both statements cannot
stand. It is right for a conformance suite to reach past the sanctioned
constructor — it tests the backend, not the constructor — so keep the code
and make the two comments acknowledge each other.

**5c. `Open` checks three buckets and not the other three.**
`store/boltstore/boltstore.go`, `Open` (about line 234). `nodes`, `ways` and
`relations` must exist; `nodes_by_cell`, `way_by_node` and `rel_by_member`
are allowed to be nil, and every reader falls back when they are. That is the
right choice — an index is optional by definition — but next to three
checked buckets it reads as an oversight. One line.

---

## Item 6 — a behavior change that PLAN.md does not name

`statements/pivot/pivot.go`, `collectPivots` (about line 87).

The rewrite of `collectPivots` onto `store.WaysByIDs`/`RelationsByIDs`
changed the order of the result: it is now ascending by element id, where
before it followed the iteration order of `base.Areas`, which is a Go map and
therefore not an order at all.

This is an improvement — the old order was different on every run — and the
answer does not move, because `print` sorts by id. But it is a change and it
is not written down. `recurse.fetchWays` got exactly this note in its doc
comment; `pivot` deserves the same sentence, and PLAN.md's storage-seam entry
deserves a line.

Check while you are there whether any other call site that moved to the
`*ByIDs` helpers has the same unrecorded order change. The ones that moved
are in `idquery`, `query`, `recurse` and `pivot`; `recurse` and `query`
already carry the note.

---

## The order to do them in

1. Item 1. It is the only one with a cost that grows, and the next phase will
   build on the index.
2. Item 2. Same reason, smaller.
3. Items 3, 5, 6 together — they are all comments and one small guard.
4. Item 4 last, and only if the measurement justifies it.

## Finishing

Each item ends with `go build ./...`, `go vet ./...` and `go test ./...`
clean, and item 1 and item 2 also with `go test ./engine/` explicitly — those
536 cases are the only check that a change still agrees with the real
Overpass API.

Add one status entry to PLAN.md for the whole task, under the storage-seam
entries. Say what each item changed, give the measurement for items 1 and 4,
and name the fix you did *not* take in item 1 (cursor-and-skip) and why.

## What the review already verified, so that you do not repeat it

- `go build`, `go vet`, `go test ./...`, and `go test -race ./store/...
  ./engine/` all clean before this task starts.
- The must-copy rule holds on the read side: no `unsafe` in
  `store/boltstore`, and no `reader` method returns a sub-slice of its input.
- `around` over the antimeridian gives identical documents from
  `MemTransaction` and from bbolt, because `store.WithinBbox` refuses the box
  and both back ends then read everything.
- Four `bbox-query` edge cases — the exact pole, the exact `-180` corner, a
  cell boundary at 0.1°, and a box inside one cell — give identical documents
  from the two back ends.
