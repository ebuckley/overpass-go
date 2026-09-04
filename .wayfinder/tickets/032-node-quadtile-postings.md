---
id: 032
title: "Use quadtile postings for Bolt node selection"
labels: [wayfinder:build]
parent: 027
status: open
assignee:
blocked-by: [029, 030, 031]
---

## Goal

Replace the Bolt store's coarse `nodes_by_cell` candidate path with one
C++-compatible quadtile posting per node. Use the existing conservative bbox
hint for node selection in bbox, around, polygon, and area statements. Keep all
exact predicates unchanged and keep ways and relations on full scans.

Apply the layout and completeness decisions from tickets 029 and 030:

- `nodes_by_quadtile` keys are four-byte big-endian node indexes followed by
  eight-byte IDs and have empty values;
- compile bbox hints into normalized half-open ranges;
- collect posting IDs, restore ascending ID order, and remove duplicates before
  primary-record lookup;
- use a deterministic work budget and fall back to a full scan for broad,
  wrapped, unsupported, absent, or incomplete indexes;
- bump the database format, build a fresh database, and mark the node index
  complete only in the final committed metadata transaction;
- do not retain `nodes_by_cell` in the new format.

## Acceptance

- Indexed and forced-full-scan node results match for selective, broad,
  boundary, antimeridian, and polar boxes and for all four statement families.
- Iteration stays ascending by ID and contains no duplicates.
- Empty complete, absent incomplete, interrupted write, and malformed marker
  cases are tested.
- Existing Bolt conformance and engine bbolt/streaming tests pass.
- Add focused benchmarks against the old coarse-cell baseline where it can be
  retained in test code without preserving the old schema.
- Record the implemented storage decision in an ADR, the package docs, and
  `PLAN.md`. State clearly that way and relation selection still scans.
- `./ci.sh` passes.

## Blocked by

- [What bbolt layout makes quadtile selection cheap and deterministic?](029-physical-quadtile-bbolt-layout.md)
- [Which OSM elements need quadtile postings?](030-which-osm-elements-need-quadtile-postings.md)
- [Implement the C++ quadtile range core](031-quadtile-range-core.md)
