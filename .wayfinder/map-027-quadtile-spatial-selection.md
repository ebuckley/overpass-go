---
id: 027
title: "Map: C++-compatible quadtile spatial selection"
labels: [wayfinder:map]
status: open
---

# Map: C++-compatible quadtile spatial selection

## Destination

`boltstore` selects spatial candidates through C++-compatible quadtile ranges
for `bbox`, `around`, polygon, and area queries, then retains the existing
exact geometry predicates. The resulting database stays correct under the
engine corpus and has measured country-scale behaviour that improves on the
current fixed 0.1-degree node-cell index.

## Notes

- This map **builds** after its decisions are closed. The core source of
  truth is the original C++ range computation and its tests; the existing Go
  tilewise and area-block ports remain the exact-predicate authority.
- Keep the public `store.Selection` seam geometry-neutral. Quadtile ranges
  are encoded storage detail, as its package documentation already intends.
- Preserve the store contract: a spatial restriction may return more elements
  than requested but never fewer, and iteration remains deterministic.
- Benchmark selective, broad, antimeridian, polar, polygon, and area cases.
  The current 0.1-degree cell index and its selectivity bailout are the
  baseline, not an implementation template.
- This map does not replace the existing area/tilewise machinery. It changes
  candidate selection only.

## Decisions so far

<!-- one line per closed ticket, then zoom the link -->

- [What is the C++ quadtile range contract?](tickets/028-cpp-quadtile-range-contract.md): I verified the sibling C++ checkout at commit `a0db4f392f744d5e1304331edbf542ef6d6ce2fa` and the Go checkout at `dbe8afe50e6c0a4bac9d8039decdb389a15de5a9`. I did not change either repository.

- [What bbolt layout makes quadtile selection cheap and deterministic?](tickets/029-physical-quadtile-bbolt-layout.md): This report resolves ticket 029 against Go commit `dbe8afe50e6c0a4bac9d8039decdb389a15de5a9` and the C++ quadtile contract recorded by ticket 028. The spatial index selects candidates only. Exact geometry filters still decide query results. A spatial path may return extra elements, but it must never omit a possible match. Every `store.Transaction` scan must yield each element once in ascending element-ID order.

- [Which OSM elements need quadtile postings?](tickets/030-which-osm-elements-need-quadtile-postings.md): I verified `overpass-go` at `dbe8afe50e6c0a4bac9d8039decdb389a15de5a9` and the sibling C++ checkout at `a0db4f392f744d5e1304331edbf542ef6d6ce2fa`. I did not change either checkout. This report decides logical posting coverage only. It does not choose bbolt bucket names, key bytes, or endpoint encoding.

- [Implement the C++ quadtile range core](tickets/031-quadtile-range-core.md): Completed the pure Go quadtile range core. Corrected parent candidate range generation, added typed mixed node/parent member input, and expanded C++ differential coverage for parent ranges, poles, and antimeridian boxes.

- [Use quadtile postings for Bolt node selection](tickets/032-node-quadtile-postings.md): Replaced Bolt's coarse node-cell selection with C++-compatible quadtile postings. Added deterministic fallback, completion metadata, format version 3, focused tests, benchmarks, ADR, and plan status. Ways and relations still use full scans.

## Not yet specified

- The exact quadtile-key encoding and range representation after the C++
  contract is researched.
- Whether the spatial bucket stores records directly or postings followed by
  batched primary-record reads, after the bbolt ordering decision.
- Which way and relation postings are necessary for the four query families,
  after their C++ parent-tile contract is researched.
- The migration/rebuild and database-format-version strategy.
- The country-scale benchmark matrix and the threshold at which a broad
  spatial query deliberately falls back to a scan.
- The implementation slices and their acceptance corpus once the frontier
  resolves the storage and C++-contract decisions.

## Out of scope

- **S2 adoption or contributions to `golang/geo`.** This map adopts neither
  S2 cells nor an in-memory S2 index; those are independent efforts with a
  different storage and contribution boundary.
- **Nearest-neighbor search.** Quadtile range selection does not itself
  provide a correct nearest-neighbor algorithm. A bbolt best-first cell
  search is a later effort.
- **Replacing exact area geometry.** The current tilewise and area-block
  predicates remain in place.
- Updates, history, and a prepared-area database.

