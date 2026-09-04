---
id: 029
title: "What bbolt layout makes quadtile selection cheap and deterministic?"
labels: [wayfinder:grilling]
parent: 027
status: closed
assignee: wayfinder-work
blocked-by: [028]
---

## Question

Given the resolved C++ quadtile range contract, what physical bbolt layout
lets the Bolt spatial adapter scan those ranges efficiently while preserving
the store interface's deterministic iteration and never losing a candidate?

Decide:

- whether spatial keys point to encoded records or to object IDs;
- how bbolt byte order represents quadtile order and interval endpoints;
- how one object in multiple tiles is deduplicated;
- how the adapter preserves or explicitly restores the current iteration
  order;
- how the broad-query fallback is costed and triggered;
- whether a database-format migration requires a parallel bucket, a rebuild,
  or both.

The resolution is an interface and storage decision, not an implementation.
It must state the read/write costs of the rejected layouts and identify the
smallest private seam between range compilation and cursor traversal.

## Blocked by

- [What is the C++ quadtile range contract?](028-cpp-quadtile-range-contract.md)

## Resolution

Resolved by a separate Herdr grilling agent.

# Resolution: bbolt quadtile layout

## Scope

This report resolves ticket 029 against Go commit `dbe8afe50e6c0a4bac9d8039decdb389a15de5a9` and the C++ quadtile contract recorded by ticket 028. The spatial index selects candidates only. Exact geometry filters still decide query results. A spatial path may return extra elements, but it must never omit a possible match. Every `store.Transaction` scan must yield each element once in ascending element-ID order.

## Decisions

### 1. Store small ID postings, not records

Use one spatial posting key per tile membership:

`ordered-quadtile(4) || element-ID(8) -> empty`

Keep each encoded element only in its existing ID-keyed primary bucket. Use separate `nodes_by_quadtile`, `ways_by_quadtile`, and `relations_by_quadtile` buckets. Add `areas_by_quadtile` later only if ticket 030 requires it.

Reason: one posting has a fixed 12-byte payload before bbolt overhead. Several tiles can name one element without duplicating its variable-size record. Primary buckets continue to support ID lookup and full scans.

Rejected alternatives:

- `tile || ID -> encoded record` removes the selective path's primary lookup, but duplicates every variable-size record for every posting. Primary records are still required for ID lookup and full scans. It also creates consistency and corruption risks between copies.
- `tile -> packed ID list` reduces B-tree key count and needs about 8 bytes per uncompressed ID, but requires grouping and chunking, copies whole values during decoding, creates large-value hot spots, and complicates bounded ingestion.
- `ID || tile` uses the same 12 key bytes but makes a spatial interval require a full index scan.
- One combined type-prefixed bucket costs 13 key bytes per posting, mixes node and parent order encodings, and gives no useful cross-type scan. The public interface scans each type separately.
- One nested bbolt bucket per tile creates many buckets and makes interval traversal expensive.

### 2. Encode C++ index order directly in big-endian bytes

For nodes, encode the raw `Uint32_Index` as four big-endian bytes.

For way and relation parents, convert the raw `Uint31_Index` to this storage ordinal before big-endian encoding:

`ordinal = 2*(raw & 0x7fffffff) + (raw >> 31)`

This puts each plain parent immediately before its compound form and reproduces the C++ low-31-bits-first comparator. Raw big-endian parent values are rejected because they place every compound value after every plain value.

Represent compiled ranges as half-open ordinal intervals `[lower, upper)`. Use 64-bit endpoint fields so that `upper` can equal `2^32`. Treat that endpoint as an unbounded cursor stop. Do not truncate it to four bytes. Inclusive endpoints are rejected because they conflict with the C++ range contract and add overflow risk.

Sort incoming intervals and merge overlap and adjacency before cursor traversal. This makes repeated or noncanonical caller ranges safe and avoids repeated posting reads.

### 3. Restore ID order after range traversal

Quadtile cursor order is not the public iteration order. Collect raw candidate IDs from all selected intervals, sort them, and compact equal IDs. Deduplication is per element type and ID. It covers overlapping ranges and elements posted in several tiles.

After compaction, use one cursor on the type's primary bucket and `Seek` each ascending candidate ID. Decode only exact key matches. If `P` is the raw posting count and `U` is the unique candidate count, the selective read costs:

- range traversal: `O(R + P)` cursor work for `R` normalized ranges;
- ordering: `O(P log P)` comparisons and `O(P)` temporary memory;
- records: `U` primary seeks and `U` decodes.

Rejected alternatives:

- Emitting spatial cursor order is cheaper but violates ascending-ID order and can emit duplicates.
- Hash-set iteration is nondeterministic. A hash set followed by a sort still needs ordering work and more memory.
- A streaming merge is not suitable because IDs are sorted only within one tile. A multi-tile interval is tile-major, not globally ID-sorted, and would need one stream or cursor per tile.
- Walking the whole primary bucket while testing candidate membership costs `O(N)` for selective queries. When that is cheaper, the adapter must use the full-scan fallback instead.

### 4. Use a deterministic broad-query work budget

Store total element counts per type in metadata. Price an indexed scan with fixed package constants:

`range count * seek cost + raw posting count * posting cost + raw posting count * primary-lookup cost`

Compare that value with `element count * sequential-scan cost`. The raw posting count is a conservative upper bound for unique primary lookups. It also charges overlap and multi-tile duplication and bounds temporary memory.

Start with work equivalent to 25% of the type count. This is the conservative side of the current measured node-index crossover near 30%. The country-scale benchmark ticket must calibrate and pin the seek, posting, lookup, and sequential-scan constants for each required type.

Reject the index before traversal if range-seek cost alone exceeds the budget. During traversal, stop when raw postings exhaust the budget, discard collected IDs, and scan the full primary bucket. Never choose a path from elapsed wall time, quadtile-width density guesses, or exact geometry results.

Rejected alternatives:

- Unique-candidate selectivity is known only after paying traversal and deduplication costs.
- Key-space coverage does not represent data density.
- Wall-clock decisions are not deterministic across runs.
- No fallback makes broad indexed reads pay many random primary seeks when one sequential scan is cheaper.

### 5. Keep the range-to-cursor seam private and small

The bbolt-private seam is equivalent to:

```go
type postingRange struct {
    lower uint64 // inclusive storage ordinal
    upper uint64 // exclusive; may be 1<<32
}

func collectPostingIDs(
    bucket *bbolt.Bucket,
    ranges []postingRange,
    budget workBudget,
) (ids []datatypes.ObjectID, useIndex bool)
```

The pure quadtile module owns C++ range compilation and typed node or parent indexes. A small boltstore adapter converts those indexes to storage ordinals. `collectPostingIDs` owns interval normalization, prefix encoding, bbolt `Seek`/`Next`, budget enforcement, ID collection, sorting, and compaction.

Do not add encoded quadtile ranges to `store.Selection` or expose range scanning on `store.Transaction`. Do not pass geometry into the cursor layer.

Ticket 029 keeps `store.Selection` unchanged. The first adapter can compile C++ bbox quadtile ranges from the conservative bbox hints that bbox, around, polygon, and area statements already provide. This path is sound for all four families, but the latter three hints can be wider than their exact C++ family-specific tile ranges. They are candidate supersets, not claims of interval identity.

### 6. Preserve ordered bulk ingestion

For each spatial bucket, buffer fixed 12-byte posting keys, sort them by bytes, compact exact duplicate `(tile, ID)` keys, and insert them in ascending order. Free each completed spatial buffer before sorting the next one.

For `P` postings, the selected path retains about `12P` bytes before `recBuf` growth overhead, performs `O(P log P)` comparisons, and makes `P` ordered bbolt puts. It preserves the existing bounded-growth `recBuf` design.

Scattered insertion is rejected because this repository measured similar writes at about 3.6 times the time and 3.9 times the file size. Map- or slice-grouped posting lists add substantial allocation overhead. External sorting is deferred unless country-scale memory measurements require it.

### 7. Rebuild for the new database format

Bump the database format version and rebuild into a new temporary file. Atomically rename the file only after a successful close. Do not retain `nodes_by_cell` in the completed new format. Compare old and new performance with separate database files.

Do not perform an in-place conversion. An interruption would require a migration recovery protocol, deleted bbolt pages would not shrink the file, and the current write-once lifecycle already supports safe replacement. A future rebuild tool may use old primary buckets as its source, but the target is still a fresh database.

### 8. Mark each optional index complete

A quadtile bucket is usable only when metadata has a per-type completion marker written after that bucket is complete. The same completed metadata holds that type's element count.

- Bucket and marker present: use the index.
- Bucket or marker absent: full-scan that element type.
- Marker present but bucket absent: fail `Open` as malformed.

Write completion markers in the final committed transaction. Bucket existence alone is not enough because an interrupted writer can leave a present but partial bucket. This rule also distinguishes a valid empty index from an incomplete one.

## Follow-up tickets and fog

1. Ticket 030 must decide the required postings and import-time inputs for nodes, ways, relations, global parents, and possible areas. It must also define safe behavior when parent computation cannot resolve a member. A global posting or disabling that type's incomplete index is safe; silently omitting the element is not.
2. Add the pure quadtile/range implementation and the C++ differential vectors listed by ticket 028, including the `Uint31_Index` rank transform and the `2^32` endpoint.
3. Add country-scale benchmarks for selective, broad, antimeridian, polar, polygon, and area cases. Calibrate the deterministic work constants and test whether one 25% starting budget is suitable for all element types.
4. Add a schema-v3 rebuild and completion-marker implementation ticket, including interruption and malformed-marker tests.
5. Add a later interface-design ticket only if benchmarks require exact family-specific `around`, polygon, or area tile ranges. It must not expose encoded quadtile intervals through the public store API.
6. Measure writer peak memory after ticket 030 fixes posting multiplicity. Use external sorting only if fixed-record buffers exceed the country ingest budget.
7. Record an ADR when the format is implemented. The rank encoding, ID-posting indirection, rebuild-only migration, and deterministic fallback are hard-to-reverse storage choices with rejected alternatives.

## Checks

No repository files were changed. Targeted checks passed:

`go test -short ./store/boltstore ./store`
