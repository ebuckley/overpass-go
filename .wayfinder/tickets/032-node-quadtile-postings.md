---
id: 032
title: "Use quadtile postings for Bolt node selection"
labels: [wayfinder:build]
parent: 027
status: closed
assignee: wayfinder-work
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

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Replaced Bolt's coarse node-cell selection with C++-compatible quadtile postings. Added deterministic fallback, completion metadata, format version 3, focused tests, benchmarks, ADR, and plan status. Ways and relations still use full scans.

## Files Changed
- docs/adr/0001-node-quadtile-postings.md - records the storage decision.
- PLAN.md - records ticket completion and deferred way/relation postings.
- engine/boltstore_test.go - compares all four spatial statement families with forced full scans.
- statements/areaquery/areaquery.go - documents conservative bbox hints.
- statements/around/around.go - documents bbox hint use.
- statements/bboxquery/bboxquery.go - documents Bolt quadtile hint use.
- statements/polygonquery/polygonquery.go - documents conservative bbox hints.
- store/boltstore/boltstore.go - adds quadtile posting reads, ordering, deduplication, fallback, and marker checks.
- store/boltstore/codec.go - encodes quadtile posting keys.
- store/boltstore/writer.go - writes fresh format-3 quadtile postings and final completion metadata.
- store/boltstore/recbuf.go - compacts duplicate sorted posting keys.
- store/boltstore/quadtile_test.go - tests selection, fallback, ordering, and completion states.
- store/boltstore/selectivity_test.go - adds the old coarse-cell benchmark baseline.
- store/boltstore/boltstore_test.go - updates Bolt index coverage text.
- store/boltstore/writer_internal_test.go - tests posting-key compaction.
- store/boltstore/writer_memory_test.go - updates posting buffer accounting.

## Acceptance Criteria
- [x] Indexed and forced-full-scan node results match for selective, broad, boundary, antimeridian, and polar boxes and for all four statement families.
- [x] Iteration stays ascending by ID and contains no duplicates.
- [x] Empty complete, absent incomplete, interrupted write, and malformed marker cases are tested.
- [x] Existing Bolt conformance and engine bbolt/streaming tests pass.
- [x] Add focused benchmarks against the old coarse-cell baseline where it can be retained in test code without preserving the old schema.
- [x] Record the implemented storage decision in an ADR, the package docs, and PLAN.md. State clearly that way and relation selection still scans.
- [x] ./ci.sh passes.

## Notes
`./ci.sh` passed: build, vet, lint, tests, and coverage. No commit was made.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied.

## Standards
No standards violations found.

## Build and Test
`./ci.sh` passed: build, vet, golangci-lint, all tests, coverage report, and the 85% coverage gate (87.3%). Also ran `go test ./store/boltstore ./engine/`; passed.
