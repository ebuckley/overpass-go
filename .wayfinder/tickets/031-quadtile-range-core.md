---
id: 031
title: "Implement the C++ quadtile range core"
labels: [wayfinder:build]
parent: 027
status: closed
assignee: wayfinder-work
blocked-by: [028]
---

## Goal

Add a pure Go quadtile package that implements the C++ index and range
operations needed by the Bolt spatial adapter. This is the first executable
slice of map 027. Do not change storage behavior in this ticket.

Implement the contracts resolved in ticket 028, including:

- node `ll_upper` index computation from valid OSM latitude and longitude;
- parent `calc_index` computation for way and relation member indexes;
- `calc_ranges` for a bounding box, including antimeridian and polar edges;
- `calc_parents` for converting node ranges to parent-index ranges;
- the C++ `Uint31_Index` low-31-bits-first storage ordinal transform;
- half-open range endpoints represented wide enough for `2^32`.

Keep the package independent of bbolt and statement geometry. Use typed values
or otherwise prevent accidental mixing of node indexes, raw parent indexes,
and storage ordinals.

## Acceptance

- Differential vectors cover every level and mask listed in ticket 028,
  compound and global parents, adjacency/merge behavior, antimeridian boxes,
  poles, and the `2^32` upper endpoint.
- Randomized or exhaustive-small-domain tests compare the port with a
  test-local independent reference where practical.
- Export only the smallest API that the later Bolt adapter needs.
- Ported behavior has doc comments with C++ file and line references.
- Update `PLAN.md` with a status entry. Do not remove the documented no-index
  simplification yet because no store path uses this package.
- `./ci.sh` passes.

## Blocked by

- [What is the C++ quadtile range contract?](028-cpp-quadtile-range-contract.md)

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Completed the pure Go quadtile range core. Corrected parent candidate range generation, added typed mixed node/parent member input, and expanded C++ differential coverage for parent ranges, poles, and antimeridian boxes.

## Files Changed
- quadtile/quadtile.go - corrected C++ Morton parent-range behavior and added typed relation-member support.
- quadtile/quadtile_test.go - added C++ vectors and coverage for parent ranges, polar and antimeridian cases.

## Acceptance Criteria
- [x] Differential vectors cover every level and mask listed in ticket 028, compound and global parents, adjacency/merge behavior, antimeridian boxes, poles, and the `2^32` upper endpoint.
- [x] Randomized or exhaustive-small-domain tests compare the port with a test-local independent reference where practical.
- [x] Export only the smallest API that the later Bolt adapter needs.
- [x] Ported behavior has doc comments with C++ file and line references.
- [x] Update `PLAN.md` with a status entry. Do not remove the documented no-index simplification yet because no store path uses this package.
- [x] `./ci.sh` passes.

## Notes
`PLAN.md` already has the ticket 031 completion entry and retains the no-index simplification. No store behavior changed. `./ci.sh` passes.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied. The package implements the required index, parent, bbox-range, parent-range, storage-ordinal, and wide-endpoint operations without a storage-path change. Tests include C++ vectors for compound levels/masks, global and compound parents, normalization, antimeridian and polar inputs, and the `2^32` endpoint; they also include independent Morton and randomized candidate-soundness checks. `PLAN.md` records the completed work and preserves the no-index simplification.

## Standards
No standards violations found. Ported behavior is documented with C++ source and line references, the package remains independent of bbolt and geometry, and typed node, parent, member, and storage-ordinal values prevent accidental index mixing, as required by `CLAUDE.md`.

## Build and Test
Passed: `go test ./quadtile -count=1`, `go build ./...`, `go vet ./...`, and `./ci.sh` (build, vet, lint, all tests, coverage gate: 87.3% >= 85.0%).
