# Quadtile storage benchmarks

Measurements from September 2026 comparing database formats 2, 3 and 4.

## Real-data baseline

Dataset: `nz.osm.pbf`, indexed as both the old format-2 coarse-cell database
and the format-3 quadtile database. The extract contains:

- 55,977,205 nodes;
- 4,657,659 ways;
- 49,523 relations.

The format-3 build took 4 minutes 34 seconds, used about 6.1 GB peak RSS, and
produced a database of about 7.0 GB.

Each query used one open read transaction and one prepared query. The harness
discarded output, ran two warm-up iterations, and reported the median of ten
timed runs. Result counts matched between database formats.

| Query | Format 2 coarse cells | Format 3 quadtile | Result |
|---|---:|---:|---:|
| Wellington CBD | 611 ms | 118 ms | quadtile 5.2 times faster |
| Wellington metro | 1.97 s | 1.62 s | quadtile 1.2 times faster |
| Christchurch | 2.28 s | 1.22 s | quadtile 1.9 times faster |
| Auckland | 7.69 s | 7.11 s | quadtile 1.1 times faster |
| Empty ocean | 6.7 us | 128 us | quadtile 19 times slower, with small absolute cost |
| New Zealand | 27.0 s | 35.8 s | quadtile 1.3 times slower |

These local warm-cache measurements describe the host and dataset used at
the time. Keep the database files and query set fixed for comparisons.

## Profile findings

A CPU profile of 30 Wellington CBD runs shows this path:

1. Compile the bbox to quadtile ranges.
2. Traverse postings and collect candidate IDs.
3. Sort and compact IDs.
4. Perform one primary `nodes` bucket lookup for each ID.
5. Decode each node.
6. Apply the exact bbox predicate.

Approximate cumulative profile costs were:

| Work | CPU |
|---|---:|
| Candidate retrieval through `byIDs` | 65% |
| Individual `bbolt.Bucket.Get` searches | 36% |
| Allocation and garbage collection | 20-25% |
| Node decoding | 10% |
| Posting collection | 6% |
| ID sorting | 3% |

The Wellington CBD answer contains about 144,000 nodes. Separate primary
B-tree searches dominate this populated selective case. Quadtile arithmetic
does not.

The empty-ocean query compiles to 382 ranges. Fresh cursor seeks for those
ranges use about 73% of its CPU; `quadtile.CalcRanges` uses about 14%. The New
Zealand bbox compiles to 5,570 ranges and can traverse millions of postings
before the current work budget selects a full scan.

## Format-3 optimization results (2026-09-04)

The following changes were measured with format 3:

1. Posting traversal carries one cursor position across ordered ranges. It
   seeks only when the retained key is before the next range and does not
   restart after cursor exhaustion.
2. Indexed node reads reuse one primary-bucket cursor instead of creating one
   bbolt cursor for each ID.
3. The Bolt-private indexed path decodes the coordinate prefix first and calls
   `geo.BboxMatches` before it decodes allocating user and tag fields. The
   exact rule stays in `geo`; the store interface did not change.
4. The private path consumes the already sorted, compacted posting IDs without
   cloning and sorting them again.

The fixed real-data harness used one open transaction and one prepared query,
discarded output, ran two warm-ups, and took the median of ten runs. With the
same database and query in each before/after pair:

| Query | Before | After | Result |
|---|---:|---:|---:|
| Empty ocean | 81.2 us | 38.9 us | 2.1 times faster |
| Wellington CBD | 99.7 ms | 70.7 ms | 1.4 times faster |

These supplemental values use the implementation harness without output
serialization, so they must not replace the original baseline table. The
synthetic boundary-heavy `BenchmarkNodesSmallBox` median improved from 208 us,
88,608 B, and 325 allocations to 48.8 us, 71,464 B, and 34 allocations. The
coordinate-prefix decoder itself has zero allocations.

At this stage, prefix counts and record-valued postings were not implemented
because both change the persisted database structure. Tag interning and a
replacement sort were not attempted: the profile gives sorting only about 3
percent, while interning adds retained-memory risk. Reprofile before doing
more CPU work.

## Format-4 record-valued node postings

Format 4 implements this node-only layout:

```text
nodes_by_quadtile: quadtile(4) || node ID(8) -> encoded node record
```

The ID-keyed `nodes` bucket remains the source for `NodeByID` and ascending
full scans. Spatial reads collect record references from the quadtile bucket,
restore ascending ID order, remove duplicate IDs, and decode directly from
those records without a primary-bucket lookup. The writer buffers only the
fixed 12-byte posting keys. After it sorts those keys, it copies each value
from the ID-keyed bucket into the quadtile bucket. Thus, ingestion does not
retain a second variable-size node record in heap memory.

This duplicates node records, but each node has exactly one quadtile posting.
The design does not apply to ways or relations, which can have different
posting and geometry costs. Format 4 has a new ADR because the persisted
record duplication and rebuild requirement are durable trade-offs.

### Format-4 record-posting result (2026-09-05)

The format-3 and format-4 databases were rebuilt from the same `nz.osm.pbf`
on the same machine. `/usr/bin/time -v` measured the complete ingestion:

| Format | Ingestion | Peak RSS | Database size |
|---|---:|---:|---:|
| 3, empty postings | 2m43.7s | 5,963,992 KiB | 7,515,893,760 bytes |
| 4, encoded-node postings | 4m15.9s | 6,547,816 KiB | 9,217,372,160 bytes |
| Change | 56.3% slower | 9.8% larger | 22.6% larger |

The query harness used one open read transaction per database. It streamed
nodes without retaining or serializing the result, applied the exact
`geo.BboxMatches` predicate, ran two warm-ups, and reported the upper median
of ten timed runs. Format 3 used the optimized reader described above. Both formats returned the same result count for every box.

| Query and bbox `(south,west,north,east)` | Result | Format 3 | Format 4 | Change |
|---|---:|---:|---:|---:|
| Wellington CBD `(-41.31,174.75,-41.27,174.81)` | 261,863 | 82.0 ms | 67.0 ms | 1.22 times faster |
| Wellington metro `(-41.45,174.60,-41.10,175.00)` | 2,345,272 | 578 ms | 489 ms | 1.18 times faster |
| Christchurch `(-43.65,172.45,-43.40,172.80)` | 3,500,572 | 896 ms | 717 ms | 1.25 times faster |
| Auckland `(-37.10,174.50,-36.65,175.00)` | 7,427,326 | 1.890 s | 1.527 s | 1.24 times faster |
| Empty ocean `(-10,100,-9,101)` | 0 | 21.4 us | 21.7 us | no material change |
| New Zealand `(-47.5,166,-34,179.5)` | 55,646,234 | 3.912 s | 4.708 s | 20.4% slower |

Record-valued postings give populated city queries a 15-20% wall-time
reduction. This is below the 1.5 to 2 times hypothesis. The broad full-scan
case was 20.4% slower even though it reads the ID-keyed bucket; a second
format-3-then-format-4 run confirmed an 18.5% regression. These measurements
leave its cause open. Selective queries improved at the cost of ingestion time
and storage.

Prospective work from the original plan includes conservative prefix counts for
early full-scan fallback, a format-4 CPU profile, and later evaluation of
preallocation, tag interning and radix sorting. The profile above measured
sorting at only 3% of selective-query CPU time.

See [ADR 0001](adr/0001-node-quadtile-postings.md) and
[ADR 0002](adr/0002-record-valued-node-quadtile-postings.md) for the
database format decisions, and [the ingestion benchmark](ingest-sort-benchmark.md)
for subsequent changes to index sorting.
