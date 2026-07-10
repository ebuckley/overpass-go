# overpass-go rewrite plan

Rewriting Overpass API's query-execution engine
(`src/overpass_api/statements/` in the C++ codebase) in Go.

**Source of truth for contracts and behavior** is the external spec at
[`../Overpass-API/doc/statements_rewrite_spec.md`](../Overpass-API/doc/statements_rewrite_spec.md)
in the sibling `Overpass-API` checkout — the contracts-to-preserve list (§1), the
per-statement behavioral catalog (§2), and the existing-test/gap analysis (§3.1-3.2) live
there and aren't duplicated here. This file tracks *our* phasing and status against that
spec, adapted to a from-scratch Go implementation rather than a line-by-line C++ port.

The phase order below follows the spec's own recommended phasing (§3.4) — that dependency
reasoning (nothing is testable in isolation until the foundation exists; `query` needs the
constraint interface solid first; the area subsystem is the least-tested cluster and should
wait for real tests) still holds regardless of implementation language.

## Status

### Phase 1 — Foundation — done (2026-07-11)

- `datatypes`: `Set` aggregate, `Swap`/`Clear`/`Empty`, `Union`/`Subtract` ((index,id) dedup)
- `diagnostics`: `ErrorOutput` (static errors/remarks, runtime soft errors/remarks) +
  hard-error panic types (`ResourceError`, `FileError`, `ContextError`, `ExitError`)
- `resource`: `Manager` — stack-frame scoping (`PushStackFrame`/`PopStackFrame` +
  `CopyOutward`/`MoveOutward`/`UnionInward`/`CopyInward`/`SubtractFromInward`/`MoveAllInward`)
  and `HealthCheck` cooperative quota enforcement
- `statement`: `Statement` interface, embeddable `Base` defaults, `QueryConstraint` interface
  + `BaseConstraint`, `EvalAttributesArray`, self-registering `Factory`
- `dispatch`: `RunTopLevel` — root driver, recovers hard-error panics exactly once

All packages have unit tests; `go build ./...` / `go vet ./...` / `go test ./...` clean.

### Phase 2 — Leaf filter/data statements — done (2026-07-11)

`bbox-query`, `polygon-query`, `around`, `id-query`. Chosen first per spec §3.4 step 2:
`query.test.cc`'s 178 golden-file cases exercise these combinatorially, so regressions
surface immediately once `query` (Phase 3) lands.

- `datatypes`: `Skeleton` split into typed `NodeSkeleton` (with lat/lon), `WaySkeleton`
  (node refs), `RelationSkeleton` (members); `Union`/`Subtract` generalized via Go generics
  keyed on element id. Added `FilterMap`, the shared building block every leaf statement's
  filter uses instead of duplicating the same map-of-slices walk per element type.
- `geo`: great-circle distance, cartesian conversion, cross-track line distance, bbox
  matching (with antimeridian handling), ray-casting point-in-polygon — formulas and
  constants taken verbatim from `geometry.cc`/`bbox_query.h`/`coord_query.cc` so distances
  and areas match the C++ engine's numbers exactly.
- `store`: `Transaction` interface + in-memory `MemTransaction` — this is the first real
  shape for the `Request_Context`/data-access indirection (spec §1.6), wired into
  `resource.Manager` via a `Transaction()` accessor. Deliberately a full-scan interface, not
  the real engine's tile-indexed `Block_Backend` — that indexed storage subsystem doesn't
  exist yet.
- `statements/idquery`, `statements/bboxquery`, `statements/polygonquery`,
  `statements/around`: each ported with its constructor's exact attribute defaults and
  validation rules, and each exposing a `Query_Constraint` for later use inside `query`.

**Documented simplifications** (deliberate, not accidental — see each package's doc comment):
- No real tile-index (`Uint32_Index`/`Uint31_Index`) computation yet. Statements deposit
  results under `datatypes.UnindexedBucket` rather than a real spatial bucket key.
- `polygon-query`'s point-in-polygon is a direct ray-cast over the raw edge list
  (mathematically equivalent to `check_area_block`), not the tile-indexed
  `Aligned_Segment`/`Area_Block` machinery, which exists purely for performance at
  production data scale.
- Way membership in `bbox-query`/`polygon-query`/`around` is approximated as "any member
  node matches" rather than true segment/geometry intersection (`Bbox_Double::intersects`,
  `intersects_inner`). Relations aren't geometry-filtered at all yet (no member resolution).
  `id-query`'s `type="area"` is accepted but yields no results — no area-DB backend exists
  (tracked for Phase 6).
- `around`'s cheap prefilter uses a direct expanded-bbox test per center/segment instead of
  bucketing into tiles (`radius_lat_lons`) — same purpose, no tile index to bucket into.

All packages have unit tests, including a cross-package factory-registration smoke test
(`statements/statements_test.go`); `go build ./...` / `go vet ./...` / `go test ./...` clean.

### Phase 3 — `query` itself — next

Highest-complexity, highest-coverage statement (178 golden cases). Do once the constraint
interface and its cheap/expensive filter split (§1.4) are proven by Phase 2.

### Phase 4 — Control-flow statements

`union`, `foreach`, `for`, `if`/`else`, `complete`, `retro`, `difference`. Depend on
`Resource_Manager` scoping being correct; individually low complexity.

### Phase 5 — Synthesis statements

`make`, `convert`, `set-prop`. Largest existing C++ test file (`make.test.cc`, 133 cases) —
get the make-vs-convert cardinality distinction (one-total vs one-per-element) right early.

### Phase 6 — Area subsystem

`make-area`, `area-query`, `coord-query`, `pivot`, `map-to-area`. Do this after writing
tests that pin down current (quirky, sometimes silent-failure) C++ behavior — this cluster
has the least live test coverage today (`area_query.test.cc`'s `main()` is commented out).

### Phase 7 — Metadata/temporal statements

`changed`, `user`, `newer`, `timeline`, `compare`. `changed` is the most branch-heavy
statement in the engine and has zero existing tests — write tests pinning current behavior
before implementing.

### Phase 8 — Root container and output layer

`osm-script`, `print`/`out`, `local`/`ll`/`llb`. Last, since they're exercised indirectly by
every other phase's tests already and carry the least standalone risk.

## Test strategy

Per statement: unit tests against a fixed `attributes` map + fake in-memory
`resource.Manager`, asserting on resulting `Set` contents directly (not serialized text) —
see spec §3.3 item 1. Static-error/attribute-validation tests and quirk-pinning tests (spec
§3.3 items 2-3) are written before/alongside each phase's implementation, not after. Golden-file
parity against the existing C++ `expected/` fixtures (spec §3.3 item 4) is the integration-level
backstop once a phase's statements are wired to real data access.
