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

### Phase 2 — Leaf filter/data statements — next

`bbox-query`, `polygon-query`, `around`, `id-query`. Chosen first per spec §3.4 step 2:
`query.test.cc`'s 178 golden-file cases exercise these combinatorially, so regressions
surface immediately. This phase also forces the first real shape for the
`Request_Context`/data-access indirection (spec §1.6), deliberately left unbuilt in Phase 1
rather than stubbed out ahead of need.

### Phase 3 — `query` itself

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
