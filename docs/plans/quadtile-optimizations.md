# Quadtile optimization plan

## Purpose

Improve C++-compatible quadtile node selection after ticket 032 without
changing exact spatial results or the public `store.Selection` seam.

This plan records measurements and candidate work. It does not record a final
storage decision. Update the measurements after each implemented slice.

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

These are local warm-cache measurements, not portable performance promises.
Keep the database files and query set fixed when comparing an optimization.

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

## Optimization slices

### 1. Reuse one posting cursor across ordered ranges

`collectPostingIDs` currently calls `Cursor.Seek` for every normalized range.
Keep the first key at or after the previous range end. Reuse that key when it
is also at or after the next range start. Seek again only when the retained key
is before the next range start.

This is especially useful for many ranges over sparse regions. It keeps range
semantics, ID ordering, and fallback behavior private to the Bolt adapter.

Acceptance:

- indexed and forced-full-scan results remain equal;
- range boundaries do not duplicate or omit postings;
- an exhausted cursor does not restart for later ranges;
- the empty-ocean real-data median improves materially from 128 us;
- populated city medians do not regress;
- `./ci.sh` passes.

### 2. Add deterministic prefix counts for early fallback

Store posting counts for coarse Morton prefixes during ingestion. Before
posting traversal, sum a conservative count estimate for the requested ranges.
Use it with calibrated seek, posting, primary-lookup, and sequential-scan costs
to select the index or a full scan.

The estimate may be too high, but it must never be too low in a way that breaks
the temporary-memory budget. The decision must not depend on wall-clock time.
Keep the count format and costing private to `boltstore`.

Acceptance:

- broad NZ selection chooses a full scan before it reads millions of postings;
- selective city queries still choose the index;
- estimates cover partial prefix cells conservatively;
- missing or incomplete count metadata causes a safe full scan or uses the
  existing bounded traversal;
- malformed metadata fails clearly;
- ingestion time, peak RSS, and database growth are measured;
- `./ci.sh` passes.

### 3. Decode coordinates before tags

Add a Bolt-private decode path that reads the node ID, latitude, and longitude
before it allocates user and tag strings. Apply the exact bbox predicate before
full decoding where the statement path permits it. Fully decode only accepted
nodes.

Do not move exact geometry into the public store interface. If the current
statement execution shape cannot use this path without duplicating exact
predicate rules, stop and design a private candidate iterator instead of
adding geometry rules to `boltstore`.

Acceptance:

- exact predicates remain owned by statement or geometry packages;
- rejected boundary-tile candidates allocate no tag map or tag strings;
- all accepted `NodeSkeleton` values are unchanged;
- allocation profiles improve on a case with many border-tile false positives;
- `./ci.sh` passes.

### 4. Evaluate records in the node posting bucket

Prototype this node-only layout:

```text
nodes_by_quadtile: quadtile(4) || node ID(8) -> encoded node record
```

Keep the ID-keyed `nodes` bucket for `NodeByID`. Traverse spatial records
sequentially, restore ascending ID order, and then decode or yield without a
primary bucket lookup.

This duplicates node records, but each node has exactly one quadtile posting.
Do not apply this design automatically to ways or relations, which can have
different posting and geometry costs.

This is a format change. Record a new ADR only if measurements select it.

Acceptance for the prototype:

- compare city query medians, ingestion time, database size, and peak RSS with
  format 3;
- confirm ascending IDs and no duplicates;
- confirm interrupted and incomplete-index fallback behavior;
- estimate the performance ceiling from a CPU profile, not only wall time;
- reject the layout if its measured gain does not justify record duplication.

A 1.5 to 2 times city-query improvement is a hypothesis, not an acceptance
threshold.

### 5. Consider lower-priority CPU work

Only after the preceding slices are measured:

- preallocate candidate and result storage where a private count is available;
- test interning common tag keys if retained memory stays bounded;
- compare radix sorting with `slices.Sort` for large candidate ID lists.

ID sorting is about 3% of the current selective profile. Do not optimize it
before primary lookups, garbage collection, or broad-query fallback.

## Implementation order

1. Reuse the posting cursor across ranges.
2. Add prefix counts and calibrate broad-query fallback on NZ.
3. Measure coordinate-first decoding with a boundary-heavy query.
4. Prototype record-valued node postings in a separate database format.
5. Reprofile before any sorting or tag-interning work.

Each slice must preserve candidate soundness, deterministic ascending-ID
iteration, exact post-filtering, and full-scan fallback. Keep the public store
interface small; optimization complexity belongs inside the Bolt adapter.
