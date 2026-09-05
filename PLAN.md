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
  (believed mathematically equivalent to `check_area_block`), not the tile-indexed
  `Aligned_Segment`/`Area_Block` machinery, which was read as existing purely for
  performance at production data scale.
  **Phase 15 overturned this.** The tile walk is not an optimization: it is where a
  border point and a date-line edge get their answer. `geo/areablock.go` now holds the
  whole of it and `polygon-query` uses nothing else. `geo.PointInPolygon` stays, for
  `area-query` and `coord-query`, and is still the approximation described above.
- Way membership in `bbox-query`/`polygon-query`/`around` is approximated as "any member
  node matches" rather than true segment/geometry intersection (`Bbox_Double::intersects`,
  `intersects_inner`). Relations aren't geometry-filtered at all yet (no member resolution).
  **Phases 13b, 13c and 15 lifted both, for `around`, `bbox-query` and `polygon-query` in
  that order**: each statement's own corpus has a case the approximation cannot pass, and
  each now uses the C++'s own segment test and its own relation-member test. Nothing is
  left of this simplification in the three spatial filters.
  `id-query`'s `type="area"` is accepted but yields no results — no area-DB backend exists
  (tracked for Phase 6).
- `around`'s cheap prefilter uses a direct expanded-bbox test per center/segment instead of
  bucketing into tiles (`radius_lat_lons`) — same purpose, no tile index to bucket into.

All packages have unit tests, including a cross-package factory-registration smoke test
(`statements/statements_test.go`); `go build ./...` / `go vet ./...` / `go test ./...` clean.

**Correction (2026-07-11, while starting Phase 4):** the six two-frame scoping primitives
(`CopyOutward`/`MoveOutward`/`UnionInward`/`CopyInward`/`SubtractFromInward`/`MoveAllInward`)
had the direction backwards relative to the real `Runtime_Stack_Frame` methods they port —
verified against `resource_manager.cc` and every real call site in `union.cc`/`difference.cc`/
`complete.cc` while researching Phase 4. The original pass moved data current-frame→parent for
all six and collapsed each to a single shared name; the real contract is parent→current for
`CopyOutward`/`MoveOutward` and current→parent for the other four, and every real call site
needs two independent names (e.g. `copy_inward(child_result_name, own_result_name)`) since a
substatement's own `into` and the enclosing statement's `into` legitimately differ.
`UnionInward` also gained its C++ `bool` return (did the union add anything new?), since
`complete`'s fixed-point loop needs it to detect convergence. `GetSet` was also fixed to walk
the full enclosing-frame chain (`Runtime_Stack_Frame::get_set` recurses to parent), not just
the current frame — nothing before Phase 4 exercised multi-frame lookups, so this was latent
until now. No Phase 2/3 statement used these primitives, so the fix was contained to
`resource/manager.go` + its tests. Kept simplification: the six primitives resolve their
outward-facing operand against the *immediate* parent only, not C++'s full ancestor-chain
walk — sufficient for every statement this rewrite ports, since each pushes exactly one frame
per block.

### Phase 3 — `query` itself — done (2026-07-11)

`query` and `has-kv` (`statements/query`). Highest-complexity, highest-coverage statement in
the C++ suite (178 golden cases) — the constraint interface and its cheap/expensive filter
split (§1.4) proven out by Phase 2 carried over cleanly.

- `datatypes`: added an additive `Tags map[string]string` field to `NodeSkeleton`/
  `WaySkeleton`/`RelationSkeleton` — nothing in Phase 1/2 populated or read tags, so this was
  a prerequisite for `has-kv` to mean anything.
- `statements/query`: `has-kv` ports `Has_Kv_Statement`'s attribute set (`k`/`regk`/`v`/`regv`/
  `modv`/`case`) and validation faithfully, including its literal error strings. `query` ports
  `Query_Statement`'s type-bitmask parsing (node/way/relation/nwr/nw/wr/nr/area) and the
  `AddStatement` dispatch that special-cases `has-kv` children (building an AND'd tag-predicate
  set) from everything else (routed through `QueryConstraint()`, same attachment point Phase 2
  statements already implement). `Execute` runs a per-type (node/way/relation) pipeline:
  constraint-collect hook (wired, currently inert — no Phase 2 constraint overrides it) → id
  list intersected across every constraint that offers one, else full scan via
  `store.Transaction` → `FilterCheap` → tag predicate → `FilterExpensive` → merge into the
  result set.

**Documented simplifications** (deliberate, see `statements/query`'s package doc comment):
- No global-bbox injection (`<osm-script bbox="...">`) — no `GlobalSettings` field for it yet;
  revisit alongside Phase 8's `osm-script`.
- has-kv clauses are strict AND-of-all-children, not C++'s `key_union` OR-merge-per-key
  optimization quirk (query.cc:474-483) — simpler and matches ordinary user expectation of
  `[k1=v1][k2=v2]`; the merge behavior was judged an internal tile-scan optimization detail,
  not a documented contract.
- Bare key + `modv="not"` means "key must be absent", the sensible reading — not C++'s
  apparent fallthrough where it's silently treated identically to plain key-presence
  (query.cc's `add_statement`, final `else` branch never consults `straight`). Judged an
  engine oversight rather than load-bearing behavior; not reproduced.
- No "Filters too weak" runtime soft error — exists in C++ to protect a production server from
  an unbounded full-table scan; moot on this rewrite's full-scan test-only `store.Transaction`.
  Revisit once a real indexed backend exists and unbounded scans become a real cost.
- No closed-way filtering (`QUERY_CLOSED_WAY`) and no `type="area"`/`type="derived"` result
  production — both moot until the area subsystem (Phase 6) exists; `type="area"` is accepted
  and validated but yields zero results, mirroring `id-query`'s existing Phase 2 precedent.
- No multi-chunk streaming/progress reporting — irrelevant without a real indexed backend.

All packages have unit tests, including has-kv static-error/matching cases, AND semantics
across multiple has-kv children (including same-key clauses, pinning the `key_union`
divergence above), and integration tests nesting each Phase 2 constraint
(`id-query`/`bbox-query`/`polygon-query`/`around`) inside `query` alongside tag filters;
`go build ./...` / `go vet ./...` / `go test ./...` clean. Implemented by an independent
subagent and reviewed by a second subagent with no shared context before commit (found no
correctness bugs; two test-coverage gaps it flagged — way/relation tag-filter coverage and a
same-key AND regression test — were added afterward).

### Phase 4a — Control-flow statements without an Evaluator dependency — done (2026-07-11)

`union`, `foreach`, `complete`, `difference` (`statements/union`, `statements/foreach`,
`statements/complete`, `statements/difference`). Ported line-for-line onto the corrected
`Resource_Manager` scoping primitives (see Phase 1's correction note above) — exact attribute
defaults, exact static-error wording, exact `AddStatement` branching per statement (`union`/
`difference` reject-and-drop a bad child, `complete` appends unconditionally after recording
the `"newer"` error), and `complete`'s exact off-by-one do-while loop condition
(`++cnt <= max_loop_num`, checked only after the body runs at least once).

**Scope split from the original phase list:** `for`, `if`/`else`, and `retro` are deferred out
of Phase 4 — all three fundamentally depend on the C++ `Evaluator` expression sub-language
(`for` groups by an evaluator's value; `if`/`else` branches on an evaluator; `retro` resolves
its timestamp via an evaluator), and no evaluator subsystem exists yet in this rewrite. The
spec document itself flags the evaluator sub-language as out of scope "unless the rewrite's
scope grows to include them" (§2, closing section) and doesn't analyze it. This isn't only a
Phase 4 concern — `make`/`convert`'s `Set_Prop_Statement`s (Phase 5) and `changed`/`compare`
(Phase 7) also need it — so building a minimal evaluator subsystem is now its own prerequisite
phase rather than something to smuggle into Phase 4. See Phase 4b below.

Each package has unit tests, including a `complete` test pinning the exact number of body
executions for a small `maxnum`, and a `difference` test proving a pre-existing `into` binding
survives untouched when zero substatements are given (the documented zero-substatement quirk).
Implemented by an independent subagent and reviewed by a second subagent with no shared
context before commit; the review found no correctness bugs.
`go build ./...` / `go vet ./...` / `go test ./...` clean.

### Phase 4b — Minimal Evaluator sub-language, `if`/`else`, `retro` — done (2026-07-11)

`evaluator` (new top-level package, not under `statements/` since it's a shared sub-language
rather than a statement), `statements/ifelse`, `statements/retro`.

- `evaluator`: a deliberately minimal `Evaluator` interface (`statement.Statement` +
  `EvalString(rman) string`, collapsing the real engine's two-phase
  `Prepare_Task_Context`/`Eval_Task` design to one direct call — nothing here yet needs the
  query-planning benefit that split exists for) and three concrete evaluators: `Literal`
  (fixed string), `TagValue` (reads a tag from the first element — by sorted index, for
  determinism — of a named set, standing in for the real per-current-element evaluation
  context; exactly right for the only currently-supported shape, a `foreach` body's
  single-element-per-iteration set), `BinaryOp` (`==`/`!=` string comparison only, out of the
  full `binary_operators.h` surface). None of these correspond 1:1 to single C++ classes;
  said explicitly in the package doc comment.
- `statements/ifelse`: `If`/`Else` (bundled in one file, matching if.cc/if.h) ported
  line-for-line — the criterion/else/newer `AddStatement` state machine and `evals_to_true`'s
  exact truthiness rule (empty string is false; a string that parses as float 0 is false;
  everything else, including non-numeric text, is true).
- `statements/retro`: ported line-for-line, substituting `time.Parse(time.RFC3339, ...)` for
  the real engine's bespoke `Timestamp` grammar. Deliberately does **not** add a
  desired-timestamp concept to `resource.Manager` — nothing in this rewrite yet reads one (no
  attic-data-aware statement exists), so `retro`'s only currently-observable effect is the
  documented silent no-op on a missing/empty/unparseable timestamp evaluator, else running its
  substatement block once inside a pushed-then-popped frame. Add real desired-timestamp
  propagation once Phase 6/7 lands a consumer.

**Still deferred:** `for` (grouping-by-evaluator-value is materially more complex than a single
required child, and nothing yet needs it) and the rest of the C++ evaluator surface
(aggregators, string/geometry endomorphisms, ternary, per-member) — extend `evaluator` op by op
as later phases (`make`/`convert`'s prop evaluators in Phase 5, `changed`/`compare` in Phase 7)
need specific pieces, rather than trying to land the full ~3700-line C++ subsystem at once.

> **Superseded by Phase 11.** `for`, the operators (including the ternary), the element-property
> evaluators and the string endomorphisms all landed there; the aggregators, the geometry
> evaluators and the per-member evaluators are still deferred, with current reasons in Phase 11f.
> Phase 11 also replaced this sub-phase's `EvalString(rman)` signature with a per-element one, so
> `evaluator` is no longer the "minimal stand-in" described above — its package doc comment is the
> current map.

All three packages have unit tests, including quirk-pinning tests (non-numeric-truthy-string
for `if`, silent-no-op-on-falsy-timestamp for `retro`) and a determinism test proving
`TagValue`'s sorted-index rule actually matters (added after independent review flagged it as
an untested-but-correct latent gap). Implemented by an independent subagent and reviewed by a
second subagent with no shared context before commit; review found no correctness bugs.
`go build ./...` / `go vet ./...` / `go test ./...` clean.

### Phase 5 — Synthesis statements — done (2026-07-11)

`statements/setprop`, `statements/make`, `statements/convert`.

- `datatypes`: added an additive `Tags map[string]string` field to `Derived` (no geometry
  field — see below).
- `resource`: added `Manager.DispenseDerivedID()`, a per-Manager monotonically increasing
  counter (starts at 1) standing in for `dispense_derived_id()`; doesn't replicate whatever
  id-space-collision-avoidance offset the real engine uses, since nothing here shares an
  id-space between derived and real elements yet.
- `statements/setprop`: a from-scratch reinterpretation of `Set_Prop_Statement`'s observable
  contract (four `keytype` modes: tag/id/geometry/generic; the `!key` delete-key form is "tag"
  mode with no attached evaluator) using `evaluator.Evaluator` instead of the real engine's
  `Set_Prop_Task`/`Element_With_Context` machinery — `Apply(...)` is the processing step
  `make`/`convert` call once per derived element being built, not a port of `get_task()`.
- `statements/make`: one derived element total, per make.cc's exact `AddStatement`
  uniqueness rules (at most one id/geometry/generic prop, no duplicate explicit key, always
  append despite recording an error) and id-dispensing fallback.
- `statements/convert`: **one derived element per source element** — the central quirk this
  phase exists to get right. Per-element evaluator context (so a prop's evaluator sees "the
  current element") is implemented by temporarily `SwapSet`-shadowing `convert`'s own `from`
  binding with a single-element scratch set for the duration of each element's prop
  evaluation, then restoring the true original afterward — a deliberate design, not a port,
  documented in the package doc comment; callers wanting per-element tag access must point
  their evaluator's `from` at the same name as `convert`'s own `from`.

**Documented simplifications** (deliberate, see each package's doc comment):
- No geometry support anywhere in this phase — `datatypes.Derived` has no geometry field,
  `keytype="geometry"` set-props are accepted but `Apply` is a complete no-op for them.
- `ModeID`'s `Apply` silently ignores a non-numeric evaluator result (ParseUint failure) —
  this rewrite's evaluator language has no numeric type, so there's no equivalent of the real
  engine's `Eval_Task` numeric-coercion failure mode to reproduce.
- `ModeGeneric`'s tag-copying is a from-scratch design (source = `From()` if set, else the
  caller's current-element set name; copies every tag not in `declaredKeys`), not a port of
  `Set_Prop_Generic_Task`.
- `convert`'s known C++ copy-paste bug is preserved verbatim, not fixed: its
  geometry-uniqueness static error says `"A make statement can have at most one set-prop
  statement of subtype setting the geometry."` (says "make", not "convert" — matches
  convert.cc:80 exactly), continuing this rewrite's practice (see Phase 3's has-kv section)
  of preserving observable C++ text quirks rather than silently correcting them.
- `for`'s prop-language style grouping and the rest of the evaluator surface remain out of
  scope (Phase 4b's boundary still holds).

Independent review (subagent, no shared context with the implementer) found two real bugs
before commit, both fixed: `setprop.Apply`'s `ModeID` branch had no first-wins guard (a
second id-mode prop would silently overwrite the first's id, unlike
`Set_Prop_Plain_Task::process`'s `if (!id_set)` guard); and `Key()` reported a key-bearing
statement even when the required `k` attribute was left empty, misrouting a
already-erroring set-prop into the key-collision uniqueness check instead of the
id/geometry/generic checks C++'s null `get_key()` would produce. Both are covered by
regression tests. `go build ./...` / `go vet ./...` / `go test ./...` clean.

### Phase 6 — Area subsystem — done (2026-07-11)

`statements/makearea`, `statements/pivot`, `statements/maptoarea`, `statements/areaquery`,
`statements/coordquery`.

**Top-level design decision for the whole phase:** the real engine has a persistent, by-id
area database (`area_transaction`) independent of any named `Set`; this rewrite doesn't build
one. Areas exist only as contents of an ordinary named `Set` (`datatypes.Area` gained `Tags`
and `Rings [][]geo.Point`), exactly like nodes/ways/relations — `make-area` publishes into a
named set via `into`, and `area-query`/`coord-query` take an (invented, not in the real C++)
`areas` attribute naming which set of candidate areas to test membership against, rather than
doing an implicit global lookup. `id-query`'s and `query`'s existing `type="area"` handling
stay exactly as inert as already documented (Phases 2/3) — they need a by-id index this
rewrite still doesn't have.

> **Amended by Phase 19 (2026-08-14).** This phase read the area database as the *only* way
> the C++ answers an area question, and it is the second one. The C++'s own primary route
> needs no area database at all: a closed way is an area (an "implicit area"), and that is
> what its whole 34-case area corpus tests. Phase 19 ports it, and with it this phase's
> `areas` attribute on `area-query` becomes the C++'s own `from`, `query`'s `type="area"`
> answers with closed ways, `pivot` gains its constraint, and the way/relation membership
> approximations below are gone. What stays true: there is still no by-id area index, so
> `(area:<ref>)` and `id-query type="area"` still find nothing, and `make-area` still
> publishes a `datatypes.Area` into a named set. Read Phase 19's entry for the whole list.

- `geo`: added `PointInRings` (even-odd across multiple rings, reusing the existing
  `PointInPolygon` ray-cast — no new geometry primitives needed).
- `statements/makearea`: a from-scratch (not ported) single-ring way-chaining algorithm —
  greedily extends a chain from any starting way by repeatedly finding an unused way sharing
  the chain's open end, re-scanning all remaining ways every step (so input order doesn't
  matter). Tags/id come from a `pivot` named set's first element (way/relation only, via the
  `+2.4e9`/`+3.6e9` id-offset convention below); a failure to close the ring, an unresolvable
  node, or **leftover unattached ways** all produce a non-fatal `RuntimeRemark` and a
  zero-ring Area, mirroring the C++ engine's silent-failure quirk rather than a hard error.
- `statements/pivot` / `statements/maptoarea`: the inverse id-offset mapping (way ids
  `+2_400_000_000`, relation ids `+3_600_000_000`) matching pivot.cc's exact boundary checks
  (including its own shared gap at id exactly `3_600_000_000`, preserved not "fixed").
  `map-to-area`'s synthesized Areas are id-placeholders only (no Tags/Rings) — building real
  geometry there would just duplicate `make-area`'s ring-chaining for no benefit.
- `statements/areaquery` / `statements/coordquery`: `geo.PointInRings`-based membership
  tests, OR semantics across multiple candidate areas. `area-query` mirrors `bbox-query`'s
  standalone-nodes-only / `FilterCheap`+`FilterExpensive`-via-`QueryConstraint` shape exactly.

**Documented simplifications:** no multipolygon/multi-ring `make-area`, no node-pivot id
convention (only way/relation pivots produce offset ids — pivot ids `≤ 2.4e9` are silently
skipped by both `makearea` and `pivot`, a deliberately shared, matching gap), no `ref`
(explicit single-area-id) attribute on `area-query` (needs a by-id index), no true
segment/polygon intersection for way membership (same "any member node inside" approximation
Phase 2's bbox-query/around/polygon-query already established — those three have since
dropped it, in Phases 13b, 13c and 15; `area-query` and `coord-query` still hold it,
because no corpus of theirs has yet asked otherwise).
*(Phase 19 dropped the last of these too, and `area-query` now accepts `ref` and validates
it with the C++'s own message, though it still finds nothing without a by-id index.)*

Independent review (subagent, no shared context with the implementer) hand-traced the
ring-chaining algorithm against a scrambled-input-order case (found correct) and the id-offset
boundary arithmetic (found correct, including the intentionally-matched C++ gap), then caught
two real issues before commit: `makearea`'s ring-closing check didn't verify every way in
`from` was actually consumed, so a valid ring plus one unrelated leftover way was silently
accepted as a success instead of a chaining failure (fixed, now checked, regression test
added); `area-query` had a dead, misleadingly-documented `from` attribute that nothing ever
read (removed — `areas` already covers the same "which named set to test against" role the
real C++ `input` attribute plays). `go build ./...` / `go vet ./...` / `go test ./...` clean.

### Phase 7 — Metadata/temporal statements — done (2026-07-11)

`statements/newer`, `statements/changed`, `statements/user`.

**Prerequisite data-model extension:** `datatypes.NodeSkeleton`/`WaySkeleton`/`RelationSkeleton`
gained `User string` and `Timestamp int64` (Unix seconds, 0 = unset) fields. Their doc
comments spell out the resulting simplification: this rewrite's store only ever holds one
(current) version per element, not the real engine's full per-version metadata history
(`OSM_Element_Metadata_Skeleton` records via a changelog/attic index) — so these fields
reflect only "the current version's metadata."

- `statements/newer`: filters by `Timestamp >= than`; standalone `Execute` is a literal
  no-op (matches the spec's documented quirk), only usable as a `Query_Constraint`. An
  empty/unparseable `than` is a static error, matching newer.cc exactly.
- `statements/changed`: filters by a `(since, until]` range — **exclusive since, inclusive
  until**, which looks backwards next to the usual half-open convention but is what
  changed.cc's own two-argument case does (`get_since`/`get_until` both add 1 to the raw
  attribute value). Deliberately does not port the "auto" keyword, `behave_trivial`, or any
  diff/attic-mode branching — changed.cc is the most branch-heavy statement in the C++ suite
  precisely because of that branching, none of which has a counterpart in this rewrite's
  data model.
- `statements/user`: `uid`/`uid_N`/`name`/`name_N` (arbitrary arity, mirroring id-query's
  `ref_N` pattern) matched as raw strings against the `User` field — no separate
  numeric-uid-vs-username distinction. Exactly one of the uid*/name* attribute families must
  be given (an XOR, matching user.cc's own validation). `criterion="touched"` is accepted but
  behaves identically to `"last"` — a direct, documented consequence of the single-version
  data model (no history to distinguish "currently authored by" from "ever touched by").

**Deferred, not attempted:** `timeline` (one derived element per known version) and `compare`
(diff/adiff-mode-only delta computation) both fundamentally need per-element version history
this rewrite doesn't store — building that is a much larger undertaking (effectively an attic/
versioning subsystem) than this phase's scope, and neither has any existing C++ test coverage
to pin behavior against either.

Independent review (subagent, no shared context with the implementer) caught two real bugs,
both fixed and covered by regression tests before commit: `changed`'s since/until boundary
direction was backwards (an earlier draft had inclusive-since/exclusive-until, the more
intuitive-looking convention, rather than the C++'s actual exclusive-since/inclusive-until);
`user` only required "at least one" of uid/name rather than "exactly one" (looser than both
the C++ contract and this spec's own quirk-preservation goal). `go build ./...` /
`go vet ./...` / `go test ./...` clean.

### Phase 8 — Root container and output layer — done (2026-07-11)

`statements/osmscript`, `statements/print`.

**Top-level scope decision:** neither statement's real job — `osm-script` selecting/configuring
an `Output_Handler` and injecting a global bbox limitation; `print` serializing a `Set` to
XML/JSON/CSV through one — has any infrastructure to plug into in this rewrite. There is no
output/serialization layer anywhere in the codebase; every statement built across all eight
phases has been tested by asserting on `Set` contents directly, never on serialized text (the
spec's own recommended test strategy, §3.3 item 1). Building a real output layer now would be
a substantial new subsystem outside "rewrite the query-execution engine," the scope this whole
project has targeted. `local`/`ll`/`llb` (`Localize_Statement`, a third output-formatting
statement) is skipped entirely rather than stubbed — it has zero existing C++ test coverage
and the same "no output layer" gap.

- `resource`: added `Manager.SetLimits`, a small additive seam — `osm-script` is the one
  statement in the whole engine that doesn't fit the usual "operates on an already-constructed
  Manager" shape, since in the real engine it's the thing that owns setting the timeout/
  element-limit quota in the first place (`rman.set_limits(...)` is the first line of its
  `execute()`). `SetLimits` lets it do the same here without restructuring how every other
  statement's tests construct their `resource.Manager`.
- `statements/osmscript`: ports `eval_number_with_suffix`'s `timeout`/`element-limit` parsing
  faithfully (base-0 leading integer, then `ki`/`Mi`/`Gi`/`k`/`M`/`G` suffix multipliers,
  matching whitespace-before-suffix variants) — genuinely useful, testable logic, not deferred.
  `bbox`/`output`/`output-config`/`date`/`from`/`augmented` are accepted as plain strings with
  no behavioral wiring (each needs infrastructure — global-bbox injection, output-handler
  selection, diff-mode — that earlier phases already documented as absent).
- `statements/print`: attribute parsing/validation only (`from`/`mode`/`limit`/`order`/bbox),
  plus the one genuinely observable in-memory effect worth implementing: `mode="count"` counts
  elements per category into an exported `LastCounts` field — a from-scratch design standing
  in for "print something," not a port. Every other `mode` value is a real `Execute` no-op
  beyond its already-validated construction (nothing to print without an output channel).
  `order="qt"` is accepted but behaves identically to `"asc"` — no quadtile spatial index
  exists to sort by.

Independent review (subagent, no shared context with the implementer) hand-traced the
suffix-number parser against several C++ edge cases (unrecognized suffix, non-numeric input,
hex/negative/overflow inputs) and the `SetLimits`/`HealthCheck` interaction, finding no
correctness bugs — only one weak test assertion (a bbox-validation test that checked
`HasStaticError()` without pinning the exact message), tightened afterward. `go build ./...` /
`go vet ./...` / `go test ./...` clean.

## Status: all eight planned phases complete (2026-07-11)

Every phase in this plan has been implemented, independently reviewed, and committed. What's
deliberately NOT here, by design, tracked above at the point each was deferred rather than
silently dropped:

- **`for`** (Phase 4b) — needs grouping-by-evaluator-value; nothing downstream needed it yet.
  *(Done in Phase 11e.)*
- **`timeline`/`compare`** (Phase 7) — need full per-element version history (an attic/
  versioning subsystem) this rewrite's single-current-version data model doesn't have.
- **`local`/`ll`/`llb`** (Phase 8) — output-formatting statements with no serialization layer
  to plug into, and zero existing C++ test coverage to pin behavior against.
- **The full C++ evaluator expression sub-language** (aggregators, string/geometry
  endomorphisms, ternary, per-member) — `evaluator`'s three types (`Literal`/`TagValue`/
  `BinaryOp`) cover exactly what `if`/`retro`/`set-prop` needed; extend op-by-op if a later
  consumer needs more, rather than front-loading the whole ~3700-line C++ subsystem.
  *(Phase 11 did most of this: the operators, ternary, element properties and string
  endomorphisms are in, `BinaryOp` is gone. Aggregators, geometry and per-member remain — see
  Phase 11f.)*
  Front-end parsing (XML/QL text → statement tree) was out of scope from the start (§1.1's
  contract is the `Statement` tree API itself; every test in this rewrite constructs
  statements directly via their Go `New` functions, matching the spec's §3.3 item 1 unit-test
  strategy) — a real front-end would need its own pass.
- **Real tile-indexed storage** (`Block_Backend`, `Uint32_Index`/`Uint31_Index` computation) —
  every statement built across all eight phases operates against `store.Transaction`'s
  full-scan interface instead; this is the single most consistent simplification running
  through the whole rewrite, documented starting in Phase 1.
- **A persistent, by-id area database** (Phase 6) — areas exist only as contents of ordinary
  named `Set`s.
  *(Phase 19 established the other kind, which is the C++'s own primary one: a closed way is
  an area, with no area database anywhere. What is still missing is only the by-id index —
  `(area:<ref>)` and `id-query type="area"` — and `make-area` committing to a database.)*
- **Any output/serialization layer** (Phase 8) — no XML/JSON/CSV writer exists; every
  statement is tested by asserting on `Set` contents directly.
  *(Superseded by Phase 12: the `output` package supplies the XML writer and the
  `Handler` seam, `print` serializes through it, and `engine` runs a whole query text
  end to end. JSON and CSV are still absent, now as one more implementation of an
  interface that exists rather than as a missing subsystem.)*

Every phase's implementation was done by an independent subagent from a brief informed by
direct C++ source reading, then reviewed by a second subagent with no shared context, with any
findings fixed (and regression-tested) before committing. Two cross-cutting bugs were caught
this way and are worth remembering for anyone extending this codebase: Phase 1's scoping
primitives had their direction backwards for several phases before Phase 4 caught it (fixed
before any statement depended on them), and Phase 7's `changed`/`user` both had subtly wrong
boundary/validation logic relative to the real C++ contract that only surfaced under
independent review, not the implementer's own testing.

## Phase 9 — `recurse` (prerequisite for the QL parser) — done (2026-07-12)

`statements/recurse`, ported from `recurse.h`/`.cc` (`recurse.test.cc`'s 36 golden cases are
integration-level, requiring a real generated grid DB fixture the C++ suite builds at test time —
not reproducible as fixed unit-test data — so this package's own tests instead pin the same
*behavioral* categories those golden cases exercise, per the spec's §3.3 unit-test strategy, over
a small hand-built graph). Covers all 19 `RECURSE_*` type constants from recurse.cc — not just the
~15 that have a standalone QL criterion form (`Criterion_Maker_1`: `w`/`way_link`/`way_cnt`/`r`/
`bn`/`bw`/`br`), but also `down`/`down-rel`/`up`/`up-rel` (`Criterion_Maker_2`'s `<`/`<<`/`>`/`>>`,
never standalone in QL) — both are ordinary `type=` attribute values at the statement-tree level
this phase operates at, and `>` (`rel(1);>;out;`) is one of the most common real-world query
shapes, so leaving them out would have been a real gap for Phase 10 to inherit. XML `type=`
attribute parsing, role restriction (`role`/`role-restricted`), position restrictions (`pos`), and
member-index bounds (`lower`/`upper`) all match recurse.cc's constructor exactly, including two
verbatim-preserved C++ error-message bugs (the `type` error lists only 12 of 19 accepted values;
the role error is missing a space before "or") and the spec's documented quirk that an unknown
`type` is a static error the constructor doesn't bail on, silently yielding an empty `Execute`
result instead of erroring at run time. Exposes a `QueryConstraint` like every other leaf
statement — `CollectNodes`/`Collect` are the first real implementation of `query`'s step-1
"constraint-provided collection" hook (wired since Phase 3 but dead code until now).
`CollectNodes` for `type="down"`/`"down-rel"` uses a separate node computation
(`constraintDownNodes`, porting `recurse_down_nodes`) from the one `Execute` uses (`computeDown`/
`computeDownRel`, porting `add_nw_member_objects`) — the two genuinely differ in the real engine
(only `Execute`'s path unions the input's own ways into the node computation), a distinction the
independent review below caught was being collapsed into one shared code path.

Chosen as a prerequisite phase (not folded into Phase 10) because it's an execution-engine gap,
not a parsing concern — the spec's own catalog (§2) documents it and `recurse.test.cc` has real
coverage, it just never got ported. Real-world QL is close to unusable without it (`rel(1);>;
out;` is one of the most common query shapes), so the QL parser (Phase 10) needs it to exist
first rather than parsing syntax it can't execute.

**Documented simplifications** (deliberate, see the package doc comment):
- No tile-indexed `Ranges<Uint31_Index>`/`Ranges<Uint32_Index>` prefetch machinery
  (`get_node_ranges`/`get_way_ranges`/`get_relation_ranges`) — every traversal is one full scan of
  `store.Transaction`, the same simplification every prior phase carries.
- No role-string-to-id dictionary (`determine_role_id`): role matching is direct string equality
  against `datatypes.RelationMember.Role`, so there's no "role never used anywhere, so its id is
  undefined" failure mode to reproduce — an unrecognized role naturally yields an empty result
  through ordinary filtering instead, the same observable outcome.
- `CollectNodes`/`Collect` always return `true` ("handled") whenever the `from` input set exists,
  even for a type/element combination that produces nothing — this matches
  `Recurse_Constraint::get_data`'s node overload (which has no final `else` and always returns
  `true`) but deliberately does not reproduce its way+relation overload's narrower `false` case for
  a few genuinely-unhandled type/element combinations (including `type="node-wr"`, which
  recurse.cc's own `get_data` never special-cases at all — a real, if narrow, upstream gap). Every
  type this package supports produces a deterministic, possibly-empty result, so there's no
  meaningful "not handled, please full-scan instead" case worth bug-for-bug preserving.
- `statement.QueryConstraint.Collect`'s `ids` parameter is typed `[]datatypes.Index` (a
  spatial-bucket key) rather than `[]datatypes.ObjectID` (an element id) — a pre-existing mismatch
  in `statement/constraint.go` inherited from Phase 1, invisible until now since no earlier
  statement implemented `Collect`. It can't express an id restriction, so this package's `Collect`
  ignores it (every current caller passes nil anyway); left as-is rather than widening shared
  infrastructure beyond this phase's scope — flagged here for whoever touches it next.

Implemented by an independent subagent from a brief informed by direct C++ source reading
(`recurse.h`/`.cc`, the spec's recurse catalog entry, and `recurse.test.cc` for the type/behavior
catalog). Independent review (second subagent, no shared context with the implementer, verified
by hand-tracing against `recurse.cc`/`collect_members.cc` and one throwaway empirical repro)
caught one real bug before commit: `computeDownRel` (`down-rel`/`>>`) published the union of
input's own ways and the relation-derived ways as the *way* result, when `recurse.cc`'s
`RECURSE_DOWN_REL` branch of `execute()` (and `Recurse_Constraint::get_data`'s
`RECURSE_DOWN_REL`/`QUERY_WAY` branch) only ever publish relation-derived ways — input's own
ways are unioned into a throwaway set solely to seed node computation, never the way result
itself (fixed, regression test added: `TestDownRelWayInputDoesNotLeakIntoWayResult`). Review also
caught that `CollectNodes` shared one node-computation code path for `type="down"`/`"down-rel"`
between the `Execute` and `QueryConstraint` entry points, when the real engine's `get_data` (used
only by the `QueryConstraint` path) deliberately omits the input's-own-ways union that
`execute()`'s path includes (fixed by adding `constraintDownNodes`, a port of
`recurse_down_nodes`; regression test added: `TestDownQueryConstraintNodesExcludeInputOwnWayNodes`).
A third finding — the role-restriction error message's claimed verbatim-preserved bug list
included dropping `"way-relation"` from the value list, but the real C++ string does include it;
that omission was a transcription error introduced during the port, not a real quirk — was also
fixed (message and its pinning test corrected). `go build ./...` / `go vet ./...` /
`go test ./...` clean.

## Phase 10 — Overpass QL text parser (new top-level `ql` package) — done (2026-07-12)

Scope: QL text → the existing `Statement` tree via `statement.Create`/`AddStatement`, matching
spec §1.7's "one factory, one tree" contract. The XML front-end (`expat`/SAX → `Statement` tree)
is explicitly out of scope for this plan — deferred as a separately-scoped phase if ever needed;
QL is what "type a query into it" means in practice (Overpass Turbo, ad-hoc queries).

### 10a — Lexer — done (2026-07-12)

`ql.Lexer` (`ql/lexer.go`), a new top-level package (not under `statements/` — a shared
front-end subsystem, like `evaluator` is a shared sub-language subsystem). Ports the combined
character-level semantics of `Comment_Replacer`+`Whitespace_Compressor`+`Tokenizer`
(`expat/map_ql_input.cc`) as a single rune-by-rune state machine — a deliberate shape change
from the C++'s three composed streaming layers (which exist there to support a single-pass
`std::istream`; this rewrite always has the whole QL source as an in-memory string, so there's
no reason to keep that architecture) rather than a change in observable behavior. Preserves:
`//`/`/* */` comment stripping respecting quote state (a comment marker inside a string literal
is left alone, and vice versa — verified this holds under independent review, including for
adversarial constructions like a comment containing what looks like a string quote), whitespace
collapsing, identifiers `[A-Za-z_]\w*`, numbers (digit-leading or `-`+digit/`.`, `.` and `e-?`
exponent parts, with a bare `-` not followed by a digit/`.` correctly falling through to the
`->` two-char probe instead), single/double-quoted strings with backslash escapes kept raw
(unescaping is 10b/10c's concern, matching the C++ split between `Tokenizer::get`'s raw output
and `get_text_token`'s decoding), two-char operator probes (`::`, `==`, `!=`, `||`, `&&`,
`<<`/`<=`, `>>`/`>=`, `->`) with correct fallback to the 1-char form, and one token per Unicode
codepoint for everything else — including matching the C++'s own leading-byte-only UTF-8 length
detection (`cppUTF8Len`) rather than Go's fully-validating `utf8.DecodeRuneInString`, so
malformed (not merely truncated) UTF-8 groups into the same token boundaries C++ would produce.
An unterminated `/* ...` block comment or unterminated quoted string consumes to EOF without
error, matching the C++'s own lack of an unterminated-comment/-string error path.

**Documented simplifications** (two obscure C++ line/col bookkeeping quirks, deliberately not
reproduced — see the package doc comment and `Lexer`'s in-code comments for the exact spots):
a `//` comment that hits EOF without a trailing newline still double-counts a line in C++, with
no observable effect since no token follows it to carry the miscounted position; and C++'s
`Comment_Replacer` undercounts the column (and, for an escaped literal newline, skips a line
increment) for the character immediately following a `\` inside a quoted string, a genuine C++
bookkeeping bug rather than an intentional quirk, not worth reproducing since no golden fixture
in this rewrite compares diagnostic column numbers.

Implemented by an independent subagent from a brief informed by direct C++ source reading
(`map_ql_input.cc`, `tokenizer_utils.h`). Independent review (second subagent, no shared
context, verified by hand-tracing plus a throwaway empirical repro against the compiled C++
branch in question) caught one real divergence before commit: the lexer's "everything else"
token branch used Go's fully-validating `utf8.DecodeRuneInString` for malformed UTF-8, which
rejects bad continuation bytes and disagrees with C++'s byte-count-only leading-byte check on
where token boundaries fall for genuinely malformed (not just truncated) input — fixed by adding
`cppUTF8Len`/`advanceCppBytes`, an exact port of the C++'s leading-byte-and-remaining-length
logic (regression test added: `TestMalformedUTF8MatchesCppByteCountNotFullValidation`). Review
also flagged the escaped-character line/col undercount above (a real, if narrow, additional
divergence beyond the already-documented `//`-at-EOF one) as worth documenting explicitly rather
than leaving implicit, and a missing regression test pinning that `/* */` doesn't nest (no bug
found there — added `TestBlockCommentsDoNotNest` as coverage for a property a future refactor
could easily break). `go build ./...` / `go vet ./...` / `go test ./...` clean; `ql` package
coverage 99%+.

### 10b — Token-tree expression parser — done (2026-07-12)

`ql.Tree`/`ql.NodePtr` (`ql/tree.go`, same package as the 10a lexer), ported from
`Token_Tree`/`Token_Node_Ptr` (`frontend/tokenizer_utils.cc` lines 200-543) — a generic,
statement-agnostic precedence-climbing (shunting-yard-style) expression-tree builder consumed
by later sub-phases for both criterion argument lists (`(around:100)`, `(id:1,2,3)`) and,
eventually, the evaluator expression language (`if`, set-prop values). Produces a parse-time
tree distinct from `evaluator.Evaluator` (runtime evaluation vs. pure syntax). Array-based tree
representation ported faithfully (not just its behavior): index 0 is a permanent sentinel root,
and a `Lhs`/`Rhs` of 0 means "no child" throughout, matching the C++'s `std::vector<Token_Node>`
+ index-as-pointer shape exactly, since later phases need to walk this tree structurally.

Ported exactly, including several easy-to-get-backwards quirks verified correct by independent
review's hand-tracing: the operator-priority table (`,`=1 lowest through `::`=15 highest) and
its stack-pop-while-`>=`-priority precedence-climbing loop; the "any open-bracket-type on the
stack satisfies any closer" quirk (`(a]` closes cleanly, no type-checking, matching the C++'s
lack of it); `parenthesisExpected`'s early-return-without-consuming behavior for an unmatched
closer (vs. recording `"Unmatched X"` and continuing when not expected); the split-leading-minus
quirk, where a lexer token like `"-5"` (Phase 10a's lexer always folds a leading `-` into a
number when a digit/`.` follows, regardless of context) gets re-split into a binary `-` node
plus its numeric remainder whenever a left operand already exists at the attachment point —
verified `3-5` and `3 - 5` produce structurally identical trees; and the splice-copy second
constructor (`NewSplicedTree`, ports `Token_Tree(root, exclude)` + `add_tree_node`), which
recursively copies a subtree while promoting one excluded node's own `Rhs`-subtree into its
place. The four `Assert*`/`FunctionName` accessor methods and `FindLeftmostToken`/
`FindLeftmostButOne` free functions are ported with exact C++ error-message text, including the
`"Operator expected, but \"X\"found."` missing-space typo.

**Documented simplification:** this rewrite's `diagnostics.ErrorOutput.AddStaticError` (the
established error-recording convention throughout every prior phase) is message-only — no line
number parameter exists in that channel yet, unlike the C++'s `add_parse_error(msg, line)`. Every
parse error's exact message text is preserved, but not threaded with a line number; each `Node`
still carries its source `Token`'s `Line`/`Col`, so the information isn't lost, just not yet
plumbed into `diagnostics`. Revisit if/when a later sub-phase's error reporting needs it.

Implemented by an independent subagent from a brief informed by direct C++ source reading
(`tokenizer_utils.cc`/`.h`) that included a full hand-trace of the precedence-climbing algorithm
and every quirk above, since this is exactly the kind of fiddly stack/index logic where a small
mistake produces a plausible-but-wrong tree for some inputs and not others. Independent review
(second subagent, no shared context, verified via its own hand-traces plus throwaway empirical
tests against the real package, all removed afterward) found no correctness bugs — every
scenario it specifically targeted (precedence nesting, the split-minus quirk, bracket-type
mismatch, the `.`-vs-`(` branch difference in `AssertHasArguments`/`AssertHasInputSet`, the two
claimed-dead-code branches) checked out. Only a minor test-coverage gap was flagged (the
splice constructor's "excluded node absent from the subtree → faithful full copy" path had no
dedicated test) and was closed afterward (`TestNewSplicedTreeExcludeNotPresentYieldsFaithfulCopy`).
`go build ./...` / `go vet ./...` / `go test ./...` clean; `ql` package coverage 97%+.

### 10c-1 — `parse_statement`/`parse_query` core + criterion registry — done (2026-07-12)

`ql.ParseStatement` (`ql/parser.go`, ported from `map_ql_parser.cc`'s `parse_statement`/
`parse_query`/`parse_full_recurse`/`probe_into`/`probe_from`) plus the criterion-maker registry
(`ql/criterion.go`, ported from `Statement::Criterion_Maker` + `Factory::create_criterion`).
Covers the type-keyword + filter-chain grammar: `node`/`way`/`relation`(+`rel` alias)/`nwr`/
`nw`/`wr`/`nr`/`derived`/`area`, both `.from` word orders (`.foo node[...]` and `node.foo[...]`,
which are two independent checks in the C++, not one), all six bracket-filter shapes
(`[k]`/`[!k]`/`[k=v]`/`[k!=v]`/`[k~re]`/`[~kre~vre]`, each with the optional `,i`) → the
corresponding `has-kv` attribute combination, `(...)` criterion clauses dispatched through the
registry (including the numeric-override rule that infers `bbox` for a bare comma-rooted number
list and `id` for a bare single number), `->.into` naming, the bare recurse operators
`<`/`<<`/`>`/`>>` → Phase 9's `recurse`, and all five of `parse_query`'s result shapes (empty /
single-clause collapse / standalone-criterion / wrapped-criterion / general wrapped-substatement
case). Quirks preserved: `[k=]`'s clause is silently dropped rather than matching the empty
string (so `node[amenity=];` degrades into the "An empty query is not allowed" error), and
`create_query_substatement`'s item branch hard-codes `into="_"` regardless of the `into` handed
to it.

The registry lives in package `ql` (not `statement`) because leaf-statement packages must import
it to self-register their QL keyword, and the `statement*` packages must never depend on `ql`.
Only `id` is wired this sub-phase (`statements/idquery/criterion.go`, porting
`Id_Query_Statement::Criterion_Maker`), as an end-to-end proof of the mechanism — a criterion
resolving to any other keyword records `"Unknown query clause"`, which is itself what pins that
dispatch picked the right keyword (see `TestBareNumberListYieldsBboxNotID`).

**New statement:** `statements/item` (`Item_Statement`, `item.h`/`.cc`) — not previously ported,
but both a bare `.foo;` and a `type.from[...]` query's implicit set restriction resolve to it, so
it was a prerequisite rather than a Phase 10d concern. Its `QueryConstraint` is the first one that
delivers `query`'s candidate elements out of a *named set* rather than out of the store, which
makes one long-standing design difference observable for the first time: the C++'s Sets hold
tagless skeletons and `query.cc` re-reads tags from the DB (`Tag_Store`) at filter time, whereas
here tags live in the skeleton and travel with the set (PLAN's Phase 3 note). Every set built by
a real statement holds store-fetched skeletons, so the two agree in any actual pipeline — they
differ only for a set whose skeletons never came from the store, which is unreachable from QL and
was only reachable via a hand-built test fixture (one such fixture existed, and was the one
failing test this sub-phase closed out with). Documented on `item.Statement.QueryConstraint`.

**Documented simplifications** (all in `ql/parser.go`'s doc comments): `readRawIdentifier` skips
`get_identifier_token`'s `[A-Za-z_]`-leading validation (nothing in this grammar depends on
rejecting a malformed set name); `expectAfter` is a single-target port of `clear_until_after`
rather than its full 5-arity overload family (only the always-consume shape this grammar needs);
`readTextToken` decodes `\n`/`\t` and takes every other backslash escape literally, but doesn't
decode `\uXXXX` (`decode_to_utf8`'s job, deferred until something needs it); and the five
`Statement_Text` has-kv shapes are collapsed into one Go `clause` type since all five build the
same `has-kv` statement. Statements this phase doesn't implement (union/foreach/if/make/out/…)
aren't special-cased at all, so their leading keyword falls through to type validation and
records `Unknown type "…"` — the same thing the real `parse_statement` does with a keyword it
doesn't recognize, since it has no syntax-error catch-all.

`go build ./...` / `go vet ./...` / `go test ./...` clean; `ql` package coverage 96.8%
(remaining uncovered lines are unreachable defensive branches), `statements/item` 100%.

### 10c-2 — remaining criterion makers — done (2026-07-12)

Every other already-ported leaf statement now registers its QL criterion form against 10c-1's
registry, each as a `criterion.go` alongside the statement it builds (the file layout
`statements/idquery/criterion.go` established): `around` (around.cc:392-448), `bbox`
(bbox_query.cc:99-139), `poly` (polygon_query.cc:228-243), `newer` (newer.cc:134-148), `changed`
(changed.cc:37-80), `user`/`uid`/`user_touched`/`uid_touched` — one maker, four keywords
(user.cc:269-319) — and recurse's two makers (recurse.cc:61-209 and 212-250): `w`/`way_link`/
`way_cnt`/`r`/`bn`/`bw`/`br` plus the four operators as criteria. With this, every criterion
keyword the C++ registers outside the area subsystem (10f's `area`/`pivot`) is wired.

`decode_json` (frontend/decode_text.cc:65-95) is now `ql.DecodeJSON`, exported because the makers
live outside package `ql` and need it for exactly the tokens the C++ decodes (around's radius,
poly's bounds, the timestamps, user's names, recurse's role) — `readTextToken`'s previously
private version was the same function.

Quirks and divergences preserved (each with an in-code comment at the spot):
- Argument lists come off the comma spine right-to-left, and the makers differ in whether they
  reverse them: id-query, user and around's coordinates do, recurse's role/position list does
  not — so `(w:2,3)` produces `pos="3,2"`. Order carries no meaning downstream, but the
  attribute map is observable, so it's reproduced rather than tidied.
- `user`'s emit loop never advances past the first user before numbering, so `users[0]` lands in
  both the unnumbered attribute and the `_1` one (`name="Alice"`, `name_1="Alice"`,
  `name_2="Bob"`). Harmless — both implementations collect into a set — but preserved.
- `poly` and `newer` answer malformed input with a bare `return 0` and no diagnostic at all;
  `(newer);` therefore parses to no statement and no error, exactly as in the C++.
- Two `roles.back()` reads in recurse's maker are unguarded in the C++ and reachable with an
  empty vector (`rel(r.s:1-2)` takes the numeric-range branch, which pushes no role) — undefined
  behavior rather than intent, so this port substitutes an empty role, which recurse's own
  role validation then handles.
- The C++'s "A recursion of type 'way_cnt' or 'way_link' must have a parameter." error sits
  inside a branch that re-tests an already-true condition, making it unreachable; it has no
  counterpart here.
- Recurse's `Criterion_Maker_2` input-set branch is ported but unreachable through this grammar
  in either implementation: a criterion clause opening with an operator has no left operand, so
  `(>.foo)` parses the operator as unary with `.foo` as its *right* child, and `(.foo>)`
  dispatches on a leftmost `.` registered under no keyword ("Unknown query clause"). The
  statement form `.foo >;` is how a non-default input set is written. Kept, since silently
  dropping a dead C++ branch is exactly the sort of divergence this port avoids.
- `(changed)` passes `since=until="auto"` straight through as the C++ does, and this rewrite's
  `changed` deliberately doesn't implement `auto` (PLAN Phase 7 / the package doc), so
  `node(changed);` surfaces changed's own invalid-timestamp error. That's the documented gap
  reporting itself, not a parser bug — special-casing it in the maker would only relabel it.

Tests: `ql/criterion_makers_test.go`, one QL snippet per keyword parsed *and executed* against a
fixture store, plus each maker's error paths pinned to their exact C++ message text. Phase
10c-1's `TestBareNumberListYieldsBboxNotID` (which pinned the numeric-override rule indirectly,
via "Unknown query clause", because bbox had no maker yet) is superseded by
`TestBboxCriterionFromBareNumberList`, which asserts on the resulting bbox-query directly.
`gofmt`/`go build ./...` / `go vet ./...` / `go test ./...` clean; every criterion maker at 100%
line coverage except three unreachable defensive branches (two `default: return nil`s and the
dead input-set branch above).

### 10d-1 — Control-flow blocks without an evaluator condition — done (2026-07-12)

`ql/blocks.go`, porting `collect_substatements` (map_ql_parser.cc:71-92),
`collect_substatements_and_probe` (94-140), `parse_union` (467-490), `parse_foreach` (493-513)
and `parse_complete` (557-584): union `(a;b;)`, difference `(a; - b;)` (the same grammar, probed
for a `-` between the first two operands), `foreach.from->.into{...}` and
`complete(maxnum).from->.into{...}`. Both block spellings (`{...}` and `(...)`) are accepted
wherever the C++ accepts them, with the closer chosen from whichever opener turned up.
`parse_statement` gained the depth parameter it needs for the C++'s own 1024-level nesting limit
(`parseStatementAt`; `ParseStatement` is now its depth-0 entry point), including the C++'s
non-uniform increments — `parse_complete` passes `depth` where `parse_foreach` passes `depth+1`,
reproduced as-is since it is only observable at the limit.

`expectAfter` grew into `expectOneOf`, covering `clear_until_after`'s 1- and 2-target forms with
an explicit consume/don't-consume flag (the block-opener probe must not consume, so that the
matching closer can be chosen). The 3- and 4-target overloads still aren't ported — nothing in
the grammar reaches them.

**Deliberate divergence (a hang the C++ has):** both C++ `collect_substatements` loops re-test
only the closing token, so when `parse_statement` returns without consuming anything — which is
exactly what its own nesting-depth bail-out does — the C++ spins forever. Every loop here goes
through `parseSubstatement`, which reports whether the call consumed input, and breaks if it
didn't. `TestNestingDepthLimit` pins both the message and that the parse terminates.

Also documented: this rewrite still has no top-level script loop
(`generic_parse_and_validate_map_ql`), so a *sequence* of statements (`node[x]; out;`) is not yet
parseable — `ParseStatement` parses exactly one. That driver belongs with 10g's settings header.
The earlier note under "Each sub-phase gets unit tests" claiming 10c+10d would make a realistic
multi-statement query parseable was therefore too optimistic by one sub-phase; a realistic
*single* statement (union of filtered queries with criteria, into a named set) does work now, and
is pinned as `TestIntegrationUnionOfFilteredQueries`.

`gofmt`/`go build ./...` / `go vet ./...` / `go test ./...` clean; `ql` package coverage 97.1%.

### 10d-2 — `if`/`else`/`retro` — done (2026-07-12)

`parseIf`/`parseRetro` in `ql/blocks.go`, porting parse_if (map_ql_parser.cc:586-621) and
parse_retro (624-648). Structurally the same as 10d-1's blocks; what unblocked them was the
evaluator-expression parser (10e-1 below), which their `(<expr>)` condition goes through. The
`else` half is attached the way the C++ attaches it — a marker `else` statement followed by the
else block's own statements, all flat children of the same `if`, which is exactly the shape
statements/ifelse's `AddStatement` already switched on. Preserved: the C++ emits that marker only
for a *non-empty* else block, so `if (...) {...} else {}` produces the same tree as no else at
all.

One consequence worth pinning (and pinned): `parse_if` attaches its condition only if one was
built, so an empty condition (`if () {...}`) lets the block's first statement land in the
criterion slot, where `if` reports "An If statement must have an Evaluator as first sub-statement."
That is the C++'s behavior too, not a gap in the port.

### 10e-1 — QL evaluator-expression parser — done (2026-07-12)

`ql/value.go` (`ParseValueTree` + the `createEvaluator` dispatch and its `RegisterEvaluator`
registry — the third registry in this rewrite, after statement names and QL criteria), plus the
makers that populate it: `evaluator/ql.go` (fixed value, `t["key"]` tag lookup, `==`/`!=`) and
`statements/setprop/ql.go` (the `=`/`!` property assignments, which are *evaluators* in the C++
grammar, not a statement form). Ports parse_value_tree (map_ql_parser.cc:146-156), the dispatch
half of `Statement::Factory::create_evaluator` (statement.cc:218-312), and the individual makers
at tag_value.cc:28-50 / 137-172, evaluator.h:400-420 + binary_operators.cc:41-63, and
set_prop.cc:28-113.

**This is a small port of a small subsystem, on purpose.** The `evaluator` package is itself a
documented stand-in (PLAN's Phase 4b) for the C++'s ~20-file expression sub-language, so this
parser reaches exactly the three evaluators that exist. Not ported, each with its reason in
`ql/value.go`'s doc comment:

- `Return_Type_Checker` — every evaluator here is string-valued, so the check always passes.
- `QL_Context`'s element-context half (`assert_element_in_context`, evaluator.cc:31-45). The C++
  rejects an evaluator that reads "the current element" where there is no current element; this
  rewrite's tag lookup reads the first element of a *named set* instead (evaluator's package doc),
  so there is no context in which it is meaningless. `EvalContext` keeps only the distinction that
  does change behavior — make's property list vs. convert's vs. everything else — which is what
  set-prop's own maker gates on.
- The maker-*list* per token and `stmt_from_tree_node`'s ambiguity detection: with one maker per
  token there is nothing to disambiguate.
- `maker_by_func_name` (the `func(args)` form) and the `.`-rooted member/runtime-value forms: no
  such evaluator exists here to register.

**Two divergences that are visible to a user**, both reported rather than silently mis-handled:
a computed tag key (`t[t["ref"]]`) is a static error, since this rewrite's `tag-value` takes its
key as an attribute rather than as a child evaluator; and `::=::`'s right-hand `::` (the C++'s
Evaluator_Generic, "the element's whole tag set") is accepted as a token by set-prop's maker
rather than sent to a maker that would reject it, because generic mode reads its source set
directly inside set-prop's own Apply.

### 10e-2 — `make`/`convert` — done (2026-07-12)

`ql/synthesis.go`, porting parse_make (map_ql_parser.cc:823-872). The property list is not a
grammar construct of its own: it is one comma-rooted expression walked down its comma spine, with
each element handed to 10e-1's evaluator dispatch, where set-prop's maker claims `=` and `!`.
That indirection is the C++'s design, and it is why `make` needs no knowledge of property syntax.
All six property spellings work end to end (`k=v`, `!k`, `::id=`, `::geom=`, `::=` and
`src::=` — note the named-source form puts the set name to the *left* of the `::`, since
set_prop.cc reads it from that node's own left child).

`readIdentifierToken` (an exact port of get_identifier_token, tokenizer_utils.cc:72-93 — validates
the `[A-Za-z_]` lead, records "kind expected - 'X' found.", and does *not* consume on failure) was
added for make's element class name, and `probe_into`/`probe_from` were switched onto it too,
retiring 10c-1's documented "no identifier validation" simplification.

### 10f — Area subsystem QL syntax — done (2026-07-12)

`ql/area.go` (parse_coord_query, map_ql_parser.cc:989-1014, and parse_map_to_area, 1016-1028) for
the `is_in;` / `is_in(lat,lon);` / `map_to_area;` statement forms, plus two criterion makers
against 10c-1's registry: `statements/areaquery/criterion.go` (area_query.cc:404-427) and
`statements/pivot/criterion.go` (pivot.cc:34-47).

Both makers surface a pre-existing engine gap rather than papering over it, and both gaps are
pinned by a test:

- `node(area:3600000001)` builds the `ref` attribute exactly as the C++ does, and area-query
  rejects it — `ref` needs the by-id area database this rewrite deliberately doesn't have
  (Phase 6). The C++'s `from` maps onto this rewrite's `areas` attribute.
- `way(pivot.zone)` parses, and then `query` rejects the pivot statement as a sub-element:
  statements/pivot doesn't port `Pivot_Constraint`, so pivot can't yet be used as a filter.
  Porting that constraint is an execution-engine change, out of scope for a parser phase. The
  criterion is registered anyway, so the failure reads as the engine gap it is rather than as an
  unknown query clause.

### 10g — Root/output — done (2026-07-12)

`ql/script.go`: `ParseScript` (generic_parse_and_validate_map_ql, map_ql_parser.cc:1362-1404) —
the entry point an actual caller wants, turning a whole query text into one `osm-script` root with
every top-level statement attached — plus the `[key:value]` settings header (parse_setup, 388-463,
including its key rewriting: `maxsize`→`element-limit`, `out`→`output`, `diff`/`adiff`→`from` plus
`date` and, for `adiff`, `augmented="deletions"`) and the `out` statement (parse_output, 725-809).

Two divergences, both forced by the missing serialization layer and both reported:

- `[out:<format>]` is accepted as given. The C++ resolves the format through
  `Output_Handler_Parser::get_format_parser`, errors on an unknown one, and stores the handler's
  `dump_config()` as an `output-config` attribute; there are no output handlers here, so nothing
  could tell json from qwerty.
- `out geom` / `bb` / `center` / `noids` record a static error naming the missing layer, rather
  than being silently accepted. They configure output shaping that cannot happen (statements/print's
  package doc). The C++'s modifier→attribute mapping is otherwise the identity here, since this
  rewrite's print takes the QL spellings (`ids`, `skel`, …) as its own mode values; `quirks` is
  passed through unchanged and rejected by print's own validation.

`TestIntegrationRealisticQuery` is the end-to-end proof of the whole phase — settings header, a
union of a bbox-filtered tag query and a way query into a named set, a recurse off that set, and
`out count` — parsed from text and executed against a fixture store.

## Status: Phase 10 complete (2026-07-12)

QL text now parses to a `Statement` tree end to end. `gofmt`/`go build ./...` / `go vet ./...` /
`go test ./...` clean; `ql` package coverage 97.1%, with every criterion and evaluator maker at or
near 100% — what remains uncovered is unreachable defensive branches.

**What a QL query can use today:** the settings header; `node`/`way`/`relation`(+`rel`)/`nwr`/
`nw`/`wr`/`nr`/`derived`/`area` with all six bracket-filter shapes; every criterion keyword the
C++ registers except `if` (`id`, `bbox`, `poly`, `around`, `user`/`uid`(+`_touched`), `newer`,
`changed`, recurse's seven named forms and four operators, `area`, `pivot`); both `.from` word
orders and `->.into`; union, difference, `foreach`, `complete`, `if`/`else`, `retro`; `make`/
`convert` with all property spellings; `is_in`/`map_to_area`; and `out` with its mode/order/limit/
bbox modifiers.

**What it cannot, and why** (all pre-existing engine gaps this phase reports rather than hides):
`for` (needs grouping-by-evaluator-value), `timeline`/`compare` (need version history), `local`
(needs the localization layer), the `(if: …)` query filter (no `filter` statement was ported),
`out geom`/`bb`/`center`/`noids` and output formats (no serialization layer), `(area:<ref>)` (no
by-id area database), `(pivot)` as a filter (no `Pivot_Constraint`), `changed`'s bare/`auto` form
(no diff-mode timestamps), and evaluator expressions beyond a literal, `t["k"]`, `==` and `!=`.

The XML front-end (`expat`/SAX → `Statement` tree) remains explicitly out of scope, as stated at
the top of Phase 10.

Each sub-phase got unit tests parsing QL snippets and asserting on the resulting `Statement` tree
(mirrors this project's existing per-statement test style), and — from 10c onward — executing it
against a fixture store, since the tree shape alone doesn't prove the attribute mapping is right.
The two integration tests worth knowing about are `TestIntegrationUnionOfFilteredQueries` (10d-1,
one realistic statement) and `TestIntegrationRealisticQuery` (10g, a whole query text).

## Phase 11 — Evaluator sub-language, `filter`, `for` — done (2026-08-10)

Chosen as the next phase because it was the largest remaining *behavioral* gap with no
infrastructure blocker: unlike the output layer, version history, tile-indexed storage or the
by-id area database, nothing here needed a subsystem this rewrite lacks. It closes three gaps
Phase 10 had to report as unavailable — the `(if: …)` query filter, `for`, and "evaluator
expressions beyond a literal, `t["k"]`, `==` and `!=`".

The `evaluator` package is no longer the "deliberately minimal stand-in" of Phase 4b. Its package
doc comment is now the map of what is and is not there; read it first.

### 11a — Per-element evaluation context + the coercion rules

`evaluator/context.go` and `evaluator/number.go`.

`Evaluator.EvalString(rman)` became `EvalString(rman, ctx *EvalContext)`. This is the change
everything else in the phase rests on: `filter` and `for` both mean "evaluate this expression once
per element", which the old signature could not express.

- `EvalContext` ports `Element_With_Context` (evaluator.h:35-51). The C++ struct carries five
  pointers (object, tags, geometry, meta, user_name) because a Set there holds bare skeletons and
  the rest is fetched separately at filter time; here tags and metadata are skeleton fields that
  travel with the set, and there is no geometry, so it collapses to "which element, under which
  Index". A nil `*EvalContext` means "no current element", matching if.cc:67 / retro.cc:62 calling
  `Eval_Task::eval(0)`; every accessor is nil-receiver-safe for the same reason the C++ overloads
  fall back to the no-element form. Deliberately absent: any attic/current distinction (no version
  history) and any member position (the four `eval(pos, …)` overloads driving per_member/per_vertex
  are not ported).
- `number.go` ports data/utils.h:46-127 — `try_int64`, `try_double`,
  `string_represents_boolean_true` and `to_string`. Each is a real port rather than a delegation to
  `strconv`, because Go and C disagree in ways that would silently change every comparison and
  arithmetic operator built on them. **Every expectation was verified against a compiled C
  program, not read off the standard.** The divergences corrected, each named at the spot: Go
  accepts `_` digit separators at base 0 and C does not; Go accepts the `0o` octal prefix and C
  does not (`0b` is *not* excluded — glibc's strtoll takes it as a GNU extension, so Go and the
  real engine already agree); C99 strtod reads a hex significand with no binary exponent (`0x10`
  is 16.0) where Go's ParseFloat needs the `p`; and C++ ignores errno, so an out-of-range literal
  succeeds with the clamped value (`1e999` is `+Inf`), which means `ErrRange` has to be treated as
  success. `to_string` matches `setprecision(14)` exactly for every finite value; the non-finite
  spellings are C's (`inf`/`-inf`/`nan`/`-nan`, including glibc printing the sign bit of a
  hardware NaN) rather than Go's `+Inf`/`NaN`.
- The base-0 rule is preserved rather than tidied, and it reaches into user-visible arithmetic:
  `"0x10" + "0"` is `16` and `"010" + "0"` is `8`.

**Two things this sub-phase fixed rather than added:**

- `statements/ifelse`'s `evalsToTrue` used `strconv.ParseFloat` directly, which disagrees with
  `try_double` on leading whitespace — so `" 0"` was truthy here and falsy in the real engine. It
  now routes through the ported `StringRepresentsBooleanTrue`.
- `statements/convert` no longer shadows its own `from`-named set with a single-element scratch set
  to give a prop's evaluator access to "the current element". That was a documented Phase 5 hack
  which forced callers to point an evaluator's `from` at convert's own `from`; `setprop.Apply` now
  takes an `EvalContext` and convert builds one per source element, which is what convert.cc does
  via `Set_With_Context::get_context`. The requirement it imposed is gone with it.

`TagValue` is now a deliberate hybrid, documented on the type: given a context it reads that
element's tags (the C++ behavior exactly), and with no context it falls back to the Phase 4b
named-set rule, which `if`, `retro` and `convert` still depend on.

### 11b — The operator evaluators

`evaluator/operators.go`, replacing the minimal `BinaryOp` (`eval-binary-op`) with the real
family: the twelve infix operators of binary_operators.h/.cc (`&&`, `||`, `==`, `!=`, `<`, `<=`,
`>`, `>=`, `+`, `-`, `*`, `/`), the two prefix operators of unary_operators.h/.cc (`!`, unary `-`),
and ternary_operator.h/.cc's `?:`.

Shape difference, deliberate: C++ generates each operator as its own class from one template
family, each supplying a `stmt_name`, a `stmt_operator` and a `process()`. Go has no such
template, so each family is one struct driven by a table, with all fifteen C++ statement names
registered against it. The observable contract — one distinct statement name per operator, each
with its own semantics — is unchanged.

Ported exactly, including the parts that are easy to get wrong:

- The **coercion ladder** every comparison and arithmetic operator walks: try both operands as
  int64, then as double, and only then as strings. Which rung is used is observable — `"1" == "1.0"`
  is true (double rung), `"10" < "9"` is false (int rung) while `"10a" < "9a"` is true (string
  rung).
- A **NaN operand** compares false under every relational operator and must not fall through to
  the string rung, where `"nan" < "nan"` would be answerable.
- `+` is the only arithmetic operator with a string fallback (it concatenates); `-`, `*` and `/`
  answer `"NaN"`. `/` carries the C++'s own comment "On purpose no int64 detection", so `7/2` is
  `3.5` and `1/0` is `"inf"`.
- False is the string `"0"`, not the empty string the old `BinaryOp` returned. Both are falsy, so
  an `if` branched the same either way, but the valuation itself is observable — `t["x"] == "y"`
  used as a `make` property now writes `"0"`.
- Only the ternary's *selected* branch is evaluated; both operands of `&&`/`||` are always
  evaluated, which the C++ doc comments call out explicitly. A ternary with no condition at all is
  `"0"`, not `""` (ternary_operator.cc:112-113).

**Retired simplification:** ql/value.go's registry held one maker per token, on the stated grounds
that "with one maker per token there is nothing to disambiguate". That stopped being true here —
`-` is claimed by both binary minus and unary negate, and `!` by both logical not and set-prop's
delete-key property form. The registry is now a maker list per token and `stmtFromTreeNode` ports
`stmt_from_tree_node`'s real selection rule (statement.cc:163-190): first maker that accepts wins,
and if a later one also accepts, both results are discarded for an ambiguity error. The two shared
tokens resolve by different means — `-` by subtree structure (`applicable_by_subtree_structure`),
`!` by context — and both paths are pinned by a test. The ambiguity branch itself is unreachable
for these operators and is ported anyway, including that its message names the node's *left
child's* token (which reads correctly only for the function-call form it was written for) and that
a node with no left child resolves to the tree's sentinel, so it says `Function name ""` rather
than crashing.

**One grammar property, found while testing and confirmed against the C++ tree builder:** two
adjacent bare `-` tokens cannot spell double negation. `tokenizer_utils.cc:272` always gives `-`
binary priority and "unary" only ever means "this node ended up with no left child", so in
`"5" - -"3"` the second `-` claims the first as its left child and the first is left with no right
operand. The spellings that work are `"5" - (-"3")` and `5 - -3` (where the lexer folds the minus
into the numeric literal). This is the real grammar, not a gap in the port; pinned as
`TestAdjacentBareMinusTokensCannotNest`.

### 11c — Element-property evaluators

`evaluator/properties.go`, porting tag_value.h/.cc's element-dependent evaluators (`id`, `type`,
`version`, `timestamp`, `changeset`, `uid`, `user`, `is_tag`, and the whole `eval-prop-count`
family) and item_geometry.h's `is_closed`, `lat`, `lon`.

**Retired simplification:** these are all spelled as function calls, so this sub-phase added
`maker_by_func_name` — the `func(args)` form — to ql/value.go's dispatch, which was previously in
that file's not-ported list. `Function "X" not known` is its diagnostic.

- `count_tags`, `count_members`, `count_distinct_members`, `count_by_role` and
  `count_distinct_by_role` are one statement (`eval-prop-count`) with a `type` attribute, exactly
  as in the C++, where the type value is literally the function name minus its `count_` prefix.
  The per-element-type rules are ported as they are: a way's members are its node references and
  only the unrestricted modes count them, so every `members_type`- or role-restricted count over a
  way is `0`; `"rels"` is an accepted alias for `"relations"`.
- `is_closed()` answers the literal `"NaW"` for anything that is not a way — and `"NaW"` is a
  non-empty non-numeric string, therefore *truthy*, so `(if: is_closed())` keeps every node and
  relation it sees. Preserved and pinned at both the unit and the QL level.

**Structurally inert, and pinned as such so the gap cannot go unnoticed:** `uid()` and
`changeset()` always return `""`. That is the same answer the C++ gives for an element whose
metadata was not fetched, and here there is genuinely nothing to report — the skeletons carry a
user *name* and a timestamp but no numeric user id and no changeset id. Adding those two fields is
a data-model change that wants doing together with `statements/user`'s documented
uid-matched-as-a-string simplification (Phase 7) rather than piecemeal.

**Not a divergence, though it looks like one:** `lat()`/`lon()` answer for a node and are `"NaN"`
for every other element type. The C++ reads the element's *geometry* center and returns exactly
`"NaN"` when there is no geometry; there is no geometry subsystem here, and a node is the one
element whose coordinates are part of its skeleton. The C++'s seven-fixed-decimal formatting is
kept.

**Documented divergence:** the C++ dedupes `distinct_members` with `std::unique` after sorting by
`(type, ref)` only, so its notion of "distinct" is whatever `Relation_Entry`'s own equality
compares; this dedupes by `(type, ref)`, which is what the sort implies and what the name means.

### 11d — `filter` and the `(if: …)` query criterion

`statements/filter` (new package), porting filter.cc/filter.h and its `Criterion_Maker`. This is
the sub-phase the rest exists for: `(if: t["x"] == "y")` is common real QL, and it was reported as
unavailable at the end of Phase 10.

It was done ahead of 11c because 11b already made it work — a tag comparison needs nothing from
the element-property evaluators.

- The constraint is expensive-filter-only (`delivers_data` is always `ids_required`: an evaluator
  says nothing about *which* elements to fetch), and evaluates the criterion once per element of
  every container.
- `can_standalone()` is false, so even a single `(if: …)` clause is wrapped in a `query` rather
  than emitted as the whole statement.
- `Filter_Statement` is an `Output_Statement` whose output name is always `"_"`: its constructor
  accepts no attributes at all and never calls `set_output`. Ported as-is, which is why a
  standalone `filter` publishes an empty set under `"_"` — filter.cc:167-176 filters an *empty*
  Set through the cheap (no-op) phase and transfers that.
- The maker's second, non-obvious shape is ported and tested: when the expression's root operator
  binds looser than `:` (only `,`, `=` and `?` do), the subtree root is that operator rather than
  the `:`, and the criterion comes from a spliced copy with the leftmost-but-one node removed.
  `(if: a ? b : c)` is the realistic case.

**Documented divergence:** the C++ leaves behind a map entry whose element vector became empty
(`eval_elems` swaps the filtered vector into place); this drops such an index, following
`datatypes.FilterMap`, which every other constraint in this rewrite already uses. It is visible
only as "does this Set report itself empty", and dropping empties is the more useful answer.

Also not ported: the `Requested_Context`/`Prepare_Task_Context` prefetch (the C++ asks the
criterion which of tags/geometry/metadata it needs and fetches exactly that for the whole set
before looping). Element data travels with the set here, so there is nothing to prefetch — this is
the same reason 11a collapsed the two-phase task design to one call.

### 11e — `for`

`statements/forstmt` (named that way because `for` is a Go keyword, as `ifelse` is for `if`), plus
`parseFor` in ql/blocks.go. `for` was deferred in Phase 4b and has been on the deferred list ever
since; `for` is no longer an `Unknown type`.

Runs its body once per *distinct value* of an evaluator over the input set, with each group bound
under `into` — contrast `foreach`'s per-element. Groups run in **sorted key order**, because the
C++ collects them into a `std::map< std::string, Set >`; that is the only ordering the statement
offers. The `from`/`into` and base-set selection (including the `from == into` case) follow
`foreach`'s already-ported shape.

Quirks preserved: a first child that is not an evaluator is dropped and the slot stays *open*, so
the next child is offered it and can produce the same error again; the non-first branch is guarded
by `else if (statement)`, so a nil child there is silently ignored; and with no evaluator at all
`execute` returns before touching any set, so a pre-existing `into` binding survives. That nil
case is real rather than theoretical — `parse_for` calls `add_statement` unconditionally even when
its condition failed to parse, which is how `for () {...}` produces for's own "must have an
Evaluator as first sub-statement" error.

**Documented divergence, and the one thing to know about this port:** the C++ also publishes each
group's key as a per-set runtime value (`rman.set_value(get_result_name(), "val", …)`), which a
body reads back as `.into.val`. That is not ported, because neither the runtime-value evaluators
nor the `.`-rooted QL form that spells them exists here. So the grouping is faithful — the right
elements are grouped, and the body runs once per group in sorted order — but the body cannot yet
ask *which* group it is in. Adding it needs a per-set key-value store on `resource.Manager` plus a
runtime-value evaluator.

Also not ported: `collect_for_targets_by_container` (for.cc:89-108), the variant driven by a
container-valued evaluator such as `keys()`, which groups one element into several groups at once.
No container-valued evaluator exists here — `Evaluator` has only a string form.

### 11f — String endomorphisms (aggregators deferred)

`evaluator/endomorphisms.go`, porting string_endomorphisms.h/.cc's six single-argument functions:
`number()`, `is_number()`, `suffix()`, `abs()`, `date()` and `is_date()`. They share
`PrefixOperator`'s one-evaluator-child structure (the C++ shares `Evaluator_Unary_Function` for
the same reason), so only their `process()` differs.

They needed two more utils.h helpers, both ported with a `strtod`-grammar prefix scanner and both
verified against a compiled C program: `try_starts_with_double` (a leading numeric *prefix*, and —
unlike `try_double` — a range error is a *failure*, so `"1e999"` is not a number here) and
`double_suffix`. The scanner reproduces strtod's back-off behavior: an exponent marker with no
digits is not consumed, so `"1e"` is the number 1 with suffix `"e"`, and `"0x"` is the number 0
with suffix `"x"`.

The prefix rule is what makes these useful and is worth knowing: `"5km"` *is* a number to
`number()` and `is_number()`, which is not the question `try_double` asks. `suffix("30 mph")` is
`"mph"`.

`date()` returns the C++'s own packed fraction, not a timestamp —
`year + month/16 + day/512 + hour/16384 + minute/1048576 + second/67108864` — preserved verbatim,
with the expected values in the test taken from running the C++ formula at its own
`setprecision(14)`. It is monotonic in the date, which is all the comparison operators need. Its
scan is deliberately lenient (up to six integers, skipping any run of non-digits between them, so
a bare `"2020"` is a valid date), and its invalid answer is `"NaD"` — which, like `is_closed()`'s
`"NaW"`, is truthy.

**Deferred, not attempted** — this is the part of the phase that was scoped down:

- **The aggregators** (`count`, `min`, `max`, `sum`, `set`, `u`, `gcat`; aggregators.h/.cc). These
  evaluate an inner evaluator over every element of a *named set* and combine the results, so they
  need per-set iteration inside an evaluator plus the `.`-rooted QL dispatch that spells
  `.setname.count(…)` — which ql/value.go still does not port. `gcat` additionally needs geometry.
  *(Phase 14 landed all of these but `gcat`, which still needs geometry.)*
- **The geometry evaluators** (`geom`, `center`, `hull`, `length`, the `lrs_*` family, `pt`/`lstr`/
  `poly`, `per_vertex`; geometry_endomorphisms.h, explicit_geometry.h, item_geometry.h) — blocked
  on the same missing geometry subsystem this rewrite has documented since Phase 5.
- **The per-member evaluators** (`per_member`, `pos`, `role`, `mtype`, `ref`; per_member.h) — need
  the member-position context `EvalContext` deliberately omits.
- **`keys()`** — container-valued, and `Evaluator` has only a string form.
- **The `::` generic evaluator** (`Evaluator_Generic`) — `set-prop`'s generic mode reads its source
  set directly inside its own `Apply`, which is the Phase 10e-1 decision this inherits. `"::"` is
  therefore still the token used to reach ql/value.go's "cannot be used as binary operator"
  fallback in tests.

### Cross-cutting fix: `substatement_error`'s message text

Found while porting the operator evaluators, which use it. Every C++ statement that rejects a
child routes through `Statement::substatement_error` (statement.cc:88-93), whose text is:

```
Element "X" cannot be subelement of element "Y".
```

This rewrite had been recording `Element <X> cannot appear as sub-element of <Y>.` — a message
that **appears nowhere in the C++ source** — in all nine places that reject a child (`union`,
`difference`, `query`, `make`, `convert`, `set-prop`, the old `BinaryOp`, and `statement.Base`'s
default `AddStatement`), plus seven tests pinning it. Against this project's first stated
convention ("Keep the exact error message text of the C++ engine") that is a systematic fidelity
bug, and it was a fork in the road for 11b: a faithful operator port and the existing codebase
disagreed. Fixed repo-wide instead — `statement.SubstatementError(parent, child)` is now the one
place the text lives, and every call site and pinning test was updated.

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `ql` package coverage 97.0%,
`evaluator` 75.9% in its own run (the remainder is `ql.go`, exercised from the `ql` package's tests
and so not counted, plus trivial accessors), `statements/filter` 75.0% (same reason —
`criterion.go` is driven from `ql`), `statements/forstmt` 91.9%.

**What Phase 10's closing "what it cannot, and why" list no longer contains:** the `(if: …)` query
filter, `for`, and evaluator expressions beyond a literal/`t["k"]`/`==`/`!=`. A QL query can now
use every operator (arithmetic, comparison, boolean, ternary), the element-property functions
(`id`, `type`, `version`, `timestamp`, `user`, `is_tag`, `is_closed`, `lat`, `lon`, the five
`count_*` forms), and the six string endomorphisms — in `if`/`retro` conditions, in `make`/
`convert` property values, in `(if: …)` filters, and as `for`'s grouping expression.

**What it still cannot, unchanged from Phase 10 except where noted:** `timeline`/`compare` (need
version history), `local` (needs the localization layer), `out geom`/`bb`/`center`/`noids` and
output formats (no serialization layer), `(area:<ref>)` (no by-id area database), `(pivot)` as a
filter (no `Pivot_Constraint`), `changed`'s bare/`auto` form (no diff-mode timestamps), the
aggregators and geometry/per-member evaluators (11f above), `for`'s group key as `.into.val`
(11e above), and `uid()`/`changeset()` returning anything (11c above).

## Phase 12 — Output layer + end-to-end comparison against the C++ — done (2026-08-10)

`output` (new top-level package), `engine` (new top-level package),
`store.LoadOSMXML`, and a real `statements/print`.

Chosen because it was the one remaining gap that blocked *verification* rather than
features. Every phase up to here was checked by reading the C++ and asserting on `Set`
contents. That catches a misread contract; it cannot catch a misunderstanding shared
between the port and its test, and it says nothing about whether a whole pipeline —
parse, execute, serialize — produces the document the real engine produces. It does now:
21 queries are compared byte for byte against the C++ engine's own checked-in output.

### 12a — `output`

`output/output.go` (the `Mode` bitmask, `Tag`, the `Handler` interface), `output/xml.go`
(`XML`, porting output_formats/output_xml.cc), `output/escape.go` (`EscapeXML`, porting
expat/escape_xml.cc, and `ISOString`, porting frontend/basic_formats.cc's `iso_string`).

`Handler` is the seam, the analogue of the abstract `Output_Handler`
(frontend/output_handler.h). `resource.Manager` carries one (`SetOutputHandler`/
`OutputHandler`, standing in for `rman.get_global_settings().get_output_handler()`, since
this rewrite has no `Parsed_Query`); a nil handler means "discard", which is what every
test written before this phase leaves it as.

The print methods take an already-ordered `[]Tag` rather than reading tags off the
skeleton, which is the C++ signature and not an accident: real elements arrive sorted by
key (`Tag_Store`'s order, and therefore every fixture's order), while `out count`'s
synthetic element arrives in `make_count_tags`' fixed order. A `map[string]string` cannot
express that difference, so the ordering stays the caller's business.

`Output_Mode`'s bit values are ported verbatim, `GEOMETRY`/`BOUNDS`/`CENTER` included even
though nothing sets them — they are what ql/script.go's remaining gap report refers to.

**Deliberately absent:** every geometry-bearing branch of output_xml.cc (`<bounds>`,
`<center>`, `<vertex>`, `<linestring>`, `<point>`, `<group>`, per-nd and per-member
coordinates, and the nested `<nd>` form a way member takes when the relation has faithful
geometry) — blocked on the geometry subsystem missing since Phase 5; the whole
diff/augmented-diff surface (`Feature_Action`, `<action>`, `<old>`, `<new>`,
`visible="false"`) — blocked on the version history missing since Phase 7; the JSON, CSV,
custom and popup formats — additive work behind the same interface, and XML is the format
the C++ fixtures are written in, so it is the one that can be compared against;
`write_http_headers` — nothing here speaks CGI.

**Documented divergence:** `print_meta_xml` writes version, timestamp, changeset, uid and
user. This rewrite's skeletons carry the first two and a user *name*, but no changeset id
and no numeric uid — the same data-model gap `evaluator`'s `uid()`/`changeset()` report
(11c). Three attributes are written and two are omitted rather than invented as zeroes, so
a golden diff of `out meta` shows exactly what is missing.
`TestMetaOmitsChangesetAndUID` is the test that should fail when those fields are added.

### 12b — `print` becomes a serializer

`statements/print` was attribute validation plus a `LastCounts` field. It now ports
`Print_Statement::execute`'s non-diff path: the mode→bitmask mapping, `collect_items_by_id`'s
"gather from every index bucket, then sort by id alone", the container order
nodes→ways→relations→areas→deriveds, `limit`'s single counter shared across all of them
(the C++ passes `element_count` by reference to each per-container call, so a limit reached
among the nodes stops the ways too), and `mode="count"`'s synthetic `Derived_Structure`.
Areas print through the derived printer under the fixed type name `"area"`, as in
print.cc:318-323.

The id sort is load-bearing here in a way it is not in the C++: `std::map` iterates in key
order and Go randomizes map iteration, so without it the output order would be
nondeterministic rather than merely different. `TestOrderIsByIDAcrossIndexBuckets` repeats
twenty times for that reason.

`ids="no"` was added (print.cc:127-136 — it *clears* the ID bit rather than being a mode of
its own), which is what let ql/script.go stop rejecting `out noids`. `hasLimit` was added
so an explicit `limit="0"` stays distinguishable from no limit, which the C++ gets for free
by defaulting the field to `uint32`'s maximum.

**Divergences, each forced by a missing subsystem:** `order="qt"` still behaves as
`order="asc"` (no tile index to order by — every result sits in
`datatypes.UnindexedBucket`); the `s`/`w`/`n`/`e` bbox restriction is still validated but
inert (in the C++ it clips a way's *geometry*, and there is no geometry to clip); the
`FLUSH_SIZE` chunking is absent (it bounds a tag/metadata prefetch, and tags travel with
the skeleton here); `mode="count"` counts areas unconditionally where the C++ gates them on
having an area transaction, since areas here live in ordinary Sets. `make_count_tags`'
own quirk of never counting deriveds is preserved, and pinned.

**Retired gap:** ql/script.go rejected `geom`/`bb`/`center`/`noids` as "needs a
serialization layer". `noids` now works; the other three are reported as needing a
*geometry* subsystem, which is the gap that actually remains.

### 12c — `engine`, and the C++ comparison

`engine` is the front door: QL text in, serialized document out. It is the analogue of
dispatch/osm3s_query.cc's `main`, minus databases, dispatchers, shared memory and CGI —
parse, refuse to execute if the parse recorded a static error, write the header, execute,
report a hard error through the handler as a `<remark>` so a truncated document is still
well formed, write the footer. It also owns the blank imports of every `statements/*`
package, which until now each test file collected by hand.

`store.LoadOSMXML` reads the OSM interchange format into a `MemTransaction`. This is a
*data* loader; the XML *query* front-end stays out of scope, as Phase 10 said.

**The comparison corpus** (`engine/golden_test.go`), and why it is a real one:

- `engine/testdata/generate_test_file_40.osm.gz` is the verbatim output of the C++ suite's
  own `src/overpass_api/osm-backend/generate_test_file.cc` at `DATA_SIZE=40` — 6400 nodes,
  2454 ways, 33 relations. That program includes nothing but the C++ standard library, so
  it compiles standalone with `g++` and needs none of Overpass's build system, which is
  what makes this reproducible here (the sibling checkout has no `configure`, and this
  machine has no autotools and no lz4, so building the engine itself is not an option).
- `engine/testdata/expected/osm3s_query_N.xml` are copied unmodified from
  `osm-3s_testing/expected/osm3s_query_N/stdout.log` — the files the C++ suite's own
  `run_testsuite_osm3s_query.sh` diffs against. They are the C++ engine's answers, blank
  lines and two-space indent included. Confirmed to belong to `DATA_SIZE=40`: node 2310 is
  at 29.3750000/73.5000000 in both the generated data and fixture 21.
- The fixtures' *inputs* are in the XML query front-end this rewrite does not have, so each
  case carries a hand-written QL translation with the original XML quoted beside it. The
  output side is untranslated.

21 cases pass byte for byte: id-query, `query` with has-kv over all three element types,
bbox-query standalone and nested, all seven recurse directions, union, `->.into` naming,
and the `ids_only`/`body` print modes. They passed on the first run, which is a real
result: it says the tag-sort order, the coordinate formatting, the element ordering, the
recursion semantics and the has-kv AND semantics all already agreed with the C++.

**Excluded, with the reason.** Four groups, and the list is complete:

- Fixtures 26/32/35/38/41/44/47/50/53/56 and every `timeout="1"` case expect an empty or
  truncated payload because the C++ hit its element-limit partway through. That limit
  counts bytes of a storage layout this rewrite does not have, so those fixtures pin C++
  memory accounting rather than query semantics. **Do not "fix" these by loosening the
  harness.**
- The map_ql fixtures (70-137) compare a dump of the parsed statement tree, not results.
- Fixtures 1, 2, 4 and 5 are verbatim duplicates of the included fixture 3.
- Fixtures 6-9 differ from included cases only by an `<osm-script timeout="5">` wrapper,
  and 10-17 expect empty stdout. Both groups are translatable and add nothing that the
  included cases do not already pin; they are omissions of convenience, not of principle.

**The identified next step, verified but not built:** the per-statement suites
(`run_unittests_statements.sh`) are a far larger corpus — 178 `query` cases, 133 `make`,
36 `recurse`, 19 `around`, 15 `convert`, 8 `bbox_query`, 6 each of `union`/`difference`/`if`.
Their expected outputs are not checked in; they are generated on demand by the same
standalone generator with a test name, which was confirmed to work here
(`./gentest 40 query_2 0` yields 4587 lines of expected elements, `recurse_1` 77). What
that corpus needs is the *queries*, which live as hand-built C++ statement trees inside
the `.test.cc` drivers and would each need translating to QL — a phase of its own, and the
obvious one to do next. Note also that those expected files carry a bare `<osm>` root with
no `<note>`/`<meta>`, so they compare element payloads rather than whole documents.

### 12d — the review pass

Phase 12 was reviewed on three axes before it was committed (standards, spec, and a
bug-focused pass), the convention every earlier phase followed. Eleven findings, all
fixed. Six changed behavior:

- **`out count` now obeys `limit`.** The C++ puts the count element into
  `count_set.deriveds` and prints it through the same limited walk as everything else
  (print.cc:794-803), so `out count 0;` prints nothing there. `printCount` had bypassed
  the shared counter. `LastCounts` is still recorded either way — it is this rewrite's own
  accessor and no C++ behavior depends on it.
- **`print` calls `HealthCheck` again at the end of `Execute`**, the
  `rman.health_check(*this)` that closes `Print_Statement::execute` (print.cc:906). `out`
  is usually the last statement of a query and its loop can be long, so a query such as
  `[timeout:1]; node[...]; foreach { out; }` had no deadline check at all. The early
  return for an absent input set (print.cc:805) skips it in the C++ too, and still does.
- **A soft runtime error or remark reaches the document.** `diagnostics.ErrorOutput` grew
  an optional `Sink`, which `resource.Manager.SetOutputHandler` installs, so a remark goes
  to `DisplayRemark` as it is raised — the C++ `Error_Output` shape. `Handler.DisplayRemark`
  had been dead code, and `make-area`'s four remarks reached nobody. Their text is this
  rewrite's own, not the C++'s, since `make-area` is not reachable from QL here.
- **A write failure is returned rather than swallowed.** `Handler` gained `Err() error`
  and `engine.Run` returns it. The handler skips every write after the first failure, so a
  dropped connection or a full disk had produced a truncated document with no `</osm>`
  and a nil error. A hard runtime error keeps precedence over it.
- **`engine.Options.Limits` is a ceiling and now applies.** It had been dead: `osm-script`
  calls `SetLimits` unconditionally at the first instruction of every run, so the caller's
  budget was overwritten before it ever bound anything. `resource.Manager.SetLimitCeiling`
  is the new seam. **Divergence designed here, not ported:** the C++ has no such thing,
  because there the query text is the only source of a budget. This rewrite is a library
  whose caller may be running a query it does not trust.
- **`[out:<format>]` is validated.** A format the C++ does not know either gets its exact
  `"Unknown output format: X"` text (map_ql_parser.cc:404); one the C++ knows but this
  rewrite has not implemented (`json`, `csv`, `custom`, `popup`) is reported as that gap.
  Accepting the name silently was harmless while nothing was serialized, and became wrong
  the moment `output` landed: `[out:json]` had returned a full XML document with no
  complaint.

The other five were documentation and test hygiene: the divergences above and the
`Generator`/`LoadOSMXML` ones written into their package docs, `escape_xml`'s citation
corrected (it is `src/expat/escape_xml.cc:24-55`, the one cited port outside
`src/overpass_api/`), a self-disabling `t.Skip` in the runtime-error test turned into
`t.Fatal`, a hand-rolled `itoa` replaced by `strconv.Itoa`, and `CLAUDE.md`'s
serialized-text rule corrected — it said "two places" and listed three, and it now names
the `engine` package rather than `engine/golden_test.go` alone.

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. Coverage after 12d:
`output` 100%, `engine` 100%, `ql` 97.0%, `store` 94.1%, `statements/print` 91.3%.

**What the closing "what it cannot" lists of Phases 10 and 11 no longer contain:** output
formats and `out noids`. What they still do, unchanged: `timeline`/`compare` (version
history), `local` (localization layer), `out geom`/`bb`/`center` (geometry subsystem),
`(area:<ref>)` (by-id area database), `(pivot)` as a filter (no `Pivot_Constraint`),
`changed`'s bare/`auto` form, the aggregators and the geometry/per-member evaluators,
`for`'s group key as `.into.val`, and `uid()`/`changeset()`. JSON and CSV output are new to
this list and sit behind the `output.Handler` interface whenever they are wanted; until
then a query that asks for one is refused with a static error (12d) rather than quietly
served XML.

## Test strategy

Per statement: unit tests against a fixed `attributes` map + fake in-memory
`resource.Manager`, asserting on resulting `Set` contents directly (not serialized text) —
see spec §3.3 item 1. Static-error/attribute-validation tests and quirk-pinning tests (spec
§3.3 items 2-3) are written before/alongside each phase's implementation, not after. Golden-file
parity against the existing C++ `expected/` fixtures (spec §3.3 item 4) is the integration-level
backstop once a phase's statements are wired to real data access.

## Phase 13 — The C++ per-statement test corpus — 13a-13c done (2026-08-13)

`engine/unittests_test.go` (the harness) and one file for each driver
translated so far. No engine code changed: this phase is verification only.

Phase 12 named this as the next step. The 21 golden cases it compares against
are the C++ suite's *checked-in* fixtures, which is all that the C++ keeps in
its repository. Its larger corpus, the per-statement unit tests
(`src/test-bin/run_unittests_statements.sh`), keeps no expected files at all:
it calls its own data generator a second time with a case name, and the
generator writes the elements the case must find. That generator builds here
with one `g++` command, so this corpus is reproducible without the Overpass
build system, the same way Phase 12's dataset was.

### What was built

`unittests_test.go` holds `unitCase` (case number, a summary of what the C++
driver builds, the QL translation), `runUnitCases`, and the two reductions
that a comparison uses. Each driver has its own file:
`unittests_recurse_test.go` (36 cases), `unittests_union_test.go` (union 6,
difference 6, foreach 4), `unittests_geo_test.go` (bbox_query 8),
`unittests_print_test.go` (complete 7, print 5). 72 cases, all passing.
`engine/testdata/expected_statements/` holds the generated expected files,
in plain text: git compresses a blob anyway, so a `.gz` would save nothing
and would cost the ability to read and diff a fixture.

**Generated with a node-id offset of 0**, not the suite's 10000000000. The
offset shifts every node id in the data and in the expected files together,
and 0 is what Phase 12's dataset used, so both corpora share one dataset.

**The payload is compared, not the document.** These drivers write a bare
`<osm>` root with no `<note>` and no `<meta>`, because they call the print
statement directly. `payloadOf` keeps the indented lines, which is the C++
suite's own `grep "^  <"` rule. One case (print_5, quadtile order) is
compared sorted, because the suite compares that one sorted too.

### What a translation costs, and the four kinds of it

The queries are hand-built C++ statement trees, not query text, so every case
is translated by hand. Four shapes recur:

- **A loop that fills one Set** (recurse 1 and 5, print, foreach, complete)
  becomes an id list or a union. recurse_5's nested loop is 400 node ids,
  built in Go rather than written out.
- **`swap_set` bookkeeping** that reads as if it drops a result but does not:
  `perform_id_query(rman, …)` then `Set total; rman.swap_set("_", total)`
  moves the result *into* `total`. Those cases are a union of ids.
- **An id-query with `lower`/`upper`** (difference 4 and 5) has no QL form.
  The ids are written out; the results are the same.
- **An input set** is written inside the criterion (`rel(bn.B)`), not before
  the statement.

### The three findings

**`polygon_query` is excluded because it fails, and the failure is this
rewrite's.** All five cases were translated. Two independent differences:
a node lying exactly on the polygon boundary is excluded here and included by
the C++ (case 1 wants 37 nodes and gets 31 — the six missing ones all sit on
an edge or a corner), and a polygon that crosses the date line covers a
different area (case 2 wants 2 nodes and gets 157). Neither is a translation
artifact. Fixing them is geometry work, not corpus work, so the cases are
named in `unittests_geo_test.go`'s doc comment and left out until then.
(Phase 15 did that geometry work; all five pass now.)

**`if` cannot be translated at all.** All six of its cases build
`Evaluator_Min_Value`, and the aggregators are the part of the evaluator
sub-language Phase 11f deferred. This is the first time a deferred feature
has blocked a whole corpus.

**Id 0 shows a real contract difference, in this rewrite's favor.** difference
1-2 and complete 3-4 want an empty set and get it from `ref="0"`. The C++
constructor refuses id 0 as well (id_query.cc:302-310), but a C++ test driver
never checks `has_static_error`, so it executes the broken statement and gets
an empty result. `engine.RunQL` executes nothing after a static error, which
is the contract in CLAUDE.md. Those four cases use an absent id (999999)
instead, and what they test is unchanged.

### What is left after 13a, with counts

`query` 178, `make` 133, `around` 19, `convert` 15 — translatable as far as is
known, and not started. `polygon_query` 5 and `if` 6 are blocked, above. The
`map_ql` suites are a dump of the parsed statement tree rather than results,
and belong to the parser.

### Status of 13a

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs 93 comparisons against C++ output: 21 whole documents and 72 payloads.

## Phase 13b — around and convert — done (2026-08-13)

`engine/unittests_around_test.go` (19 cases, all of around.test.cc) and
`engine/unittests_convert_test.go` (3 of convert.test.cc's 15). 22 new cases,
115 comparisons in `engine` altogether. Unlike 13a this phase did change
engine code: the around corpus found three defects, and each is fixed here
rather than written down as a difference, because each is a plain misport
rather than a missing subsystem.

### The three defects the around corpus found

**Standalone `around` produced ways as well as nodes.** around.cc:969-983
reads `Node_Skeleton` alone; a way is reachable only through the query
constraint. `Execute` dropped its way loop (`statements/around/around.go`).
Cases 1-16 all failed on this before the fix, since each is a bare
`Around_Statement` over a node.

**`around` did not filter relations at all.** The constraint filtered nodes
and ways and left the relations of the input untouched, so case 18
(`rel(around:...)`) returned every relation the id filter allowed, 9881 lines
against the C++'s 3270. `relationInside` ports
filter_relations_expensive (around.cc:265-311): a member node inside, or a
member way inside. A member relation is not looked at, as in the C++.

**Way membership was the documented "any member node is inside"
approximation, and that is not enough for `around`.** Case 19 has a radius of
0 and a polyline that crosses a way *between* its two nodes, so no member node
is within any distance of it. `geo.SegmentsIntersect` ports the C++'s
cartesian `intersect` (around.cc:646-661) and `segmentInside` ports the
segment overload of `is_inside` (around.cc:906-933), so around now uses the
C++'s own test. `bbox-query` and `polygon-query` still use the approximation;
their own corpora have no way or relation case, and the simplification stays
recorded for them. (Wrong about the corpora, as it turned out: `query`'s cases
took it off `bbox-query` in 13c, and `polygon_query` 4 and 5 took it off the
last one in Phase 15.)

### What the convert corpus cost, and why it is 3 cases and not 15

Twelve of the fifteen cases have a type name that Overpass QL cannot spell.
The driver passes `type` as a C++ string, so it uses "just-copy",
"count-from-default", "is-tag", "lat-lon", "per-member"; the QL tokenizer
builds an identifier out of a letter or underscore followed by letters,
digits and underscores (map_ql_input.cc:391-396), and quoting does not help
because get_identifier_token refuses a token that does not begin with a
letter or an underscore. The element name is what the expected file holds, so
it cannot be renamed either.

This is a fifth kind of gap for this corpus, beside 13a's four translation
shapes: a statement tree the C++'s own query language cannot express. The C++
suite reaches it only because its drivers bypass the parser. Several of the
twelve are blocked a second time over by Evaluator_Set_Count (the aggregator
shape 11f deferred), by the geometry evaluators, or by the per-member
evaluators — but the name alone is enough to stop them.

### Derived tags became an ordered list

`datatypes.Derived.Tags` was a `map[string]string` and is now
`datatypes.TagList`, a slice of pairs with `Get`/`Set`/`Delete`/`Map`. The C++
stores them the same way and for the same reason (`Derived_Structure::tags` is
a `std::vector< std::pair< std::string, std::string > >`, datatypes.h:274): a
derived element's tags have no natural order, so the order the query wrote
them in is the only one there is, and it is the order the output shows. Every
other element's tags come out of the database sorted by key and stay a map.

convert case 6 is what forced it — a generic copy, then `extra_key`, then two
deletions, and the C++ prints `way_key, way_key_7, extra_key`, where sorting
would print `extra_key` first. `set-prop`'s `Apply` takes a `*TagList`,
`make`/`convert` accumulate one, `print` hands a derived element's tags to the
output handler in stored order (`output.OrderedTags`) instead of sorting them,
and a generic copy starts from `NewTagList`, which sorts the source map — the
order the database yields an ordinary element's tags in.

### What is left after 13b

`query` 178 and `make` 133, neither started. `polygon_query` 5 and `if` 6 are
blocked as 13a describes, and 12 of `convert`'s 15 by the name rule above.

### Status of 13b

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs 115 comparisons against C++ output: 21 whole documents and 94
payloads.

## Phase 13c — query and make — done (2026-08-13)

`engine/unittests_query_test.go` (175 of query.test.cc's 178 cases) and
`engine/unittests_make_test.go` (3 of make.test.cc's 133). 178 new cases, 293
comparisons in `engine` altogether. `query` is the driver that exercises the
statement this whole rewrite is named after, and it is the corpus that was
worth the most: it found four defects, listed below, and every one of them is
fixed here.

### Why `make` is 3 cases and `query` is 175

`make` fails the same way `convert` did in 13b, and worse. Its type name is
its element name in the output, and the driver names each case after what it
tests: "with-tags", "test-and", "test-less-equal", "min-value",
"count-from-default", "make-polygon". A hyphen ends an identifier in the QL
tokenizer, so none of those statements can be written. Exactly 24 of the 133
have a spellable name, and 21 of those are the geometry cases ("hull",
"trace", "center", "geometry"), which need the geometry subsystem. Three are
left, and they are here.

The loss is smaller than 130 cases sounds. The bulk of that corpus is the
operator table, one Evaluator_Fixed pair per case, which `ql/operators_test.go`
and the evaluator package's own tests already pin against the same C++ sources.

`query` has no such problem: it names its element types `node`, `way`,
`relation` and the four combined ones, so every case can be written. The three
that are not translated (157-159) compare a tag against Evaluator_Union_Value,
the `u()` aggregator Phase 11f deferred.

### The four defects the query corpus found

**`bbox-query` used the "any member node is inside" approximation for ways,
and did not filter relations at all.** The same pair of defects 13b fixed in
`around`, now demanded by cases 28 and 152 (the diagonal ways that cross a box
between two nodes) and 30, 31 and 153 (which returned every relation the tag
filter allowed, 6626 lines against 3213). `geo.BboxIntersectsSegment` ports
Bbox_Double::intersects (core/geometry.cc:60-114) and the way and relation
tests port Bbox_Filter (data/bbox_filter.cc:106-198). Only `polygon-query`
still holds the approximation, and Phase 15 took it off that one too.

**`recurse` had no query-constraint filter.** A query with two criteria
intersects them: the ones that did not supply the candidates cut them down.
`recurse` supplied only the collection half, so `node(w)(w.elem2)` returned
the first recursion's result rather than the intersection — case 55 wants 1
node and got 38. `FilterCheap` ports Recurse_Constraint::filter
(recurse.cc:686-820), including its two exceptions: "down"/"down-rel" filter
nothing, and "up"/"up-rel" filter the ways but leave the relations alone.

**`around` read only nodes out of its input set.** calc_lat_lons
(around.cc:826-869) reads the set's nodes *and* its ways, as polylines, and
the node and way members of its relations. Cases 41-44 give it an input set of
ways or relations and got nothing back. The fix replaced `centers()` with
`geometry()`, which returns points and segments together, so the whole
statement now works off one `source` value rather than a point list plus the
statement's own fixed segments.

**`id-query` rejected an empty type.** id_query.cc:64-65 accepts it (`type =
0`), and the criterion maker produces exactly that for the four combined
element types, where the enclosing query says what to fetch and the id-query
only contributes its ids. Cases 171-174 (`nwr(id:10)`) stopped at the static
error. The unknown-type message was also this rewrite's own wording rather
than the C++'s, and is now verbatim.

### What the translation cost

Four shapes on top of 13a's four. An id-query with lower/upper again has no QL
form, so ids are enumerated (`node(id:1596,1597,1598,1599)`). Each helper runs
its query a second way and prints a diagnostic only when the two disagree —
that is the C++ engine checking itself, not a second result, and the expected
file holds the first print alone. The radii of the `around` cases are the
C++'s own six-significant-digit strings ("32826.9", "164135", "393923"),
because a radius is a threshold and the sixth digit can move an element across
it. And the recurse cases pick both the input id and the query's element type
from the recurse type, so all 56 are written out with the id the arithmetic
gives for pattern_size = 40.

### What is left

`polygon_query` 5, `if` 6, `convert` 12, `make` 130 and `query` 3, each
blocked for a reason recorded above. No driver of the C++ suite is now
untranslated for want of effort.

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
now runs 293 comparisons against C++ output: 21 whole documents and 272
payloads.

## Phase 14 — The aggregators — done (2026-08-13)

`evaluator/aggregators.go` ports aggregators.h/.cc, and `ql/value.go` grew the
"." branch of `create_evaluator` that the aggregators need. Six of the seven
are here: `u()`, `set()`, `min()`, `max()`, `sum()` and `count()`. This is the
last part of the C++ expression sub-language that does not need geometry, and
Phase 11f deferred it for one concrete reason — an aggregator reads a *named
set* rather than the current element, which needs both per-set iteration inside
an evaluator and a QL dispatch form no other evaluator uses.

### What an aggregator is

`Evaluator_Aggregator` runs its one child evaluator once per element of its
input set and folds the results into a single string. `min(id())` is the
smallest id in the default set; `foo.u(t["ref"])` is the one value of "ref" in
set `foo`, or "< multiple values found >" if the elements disagree. `count()`
is the odd one out in the C++ too (`Evaluator_Set_Count` is not an
`Evaluator_Aggregator`): it has no child evaluator, only a bare type word, and
counts elements rather than folding values.

### The one behavior difference, which is a cost difference

The C++ computes the aggregate once. `get_string_task` walks the set, folds it
and returns a `Const_Eval_Task` holding the answer, which the enclosing
expression then reads once per element. This rewrite has no task-building
phase — `EvalString` is the whole contract, by the Phase 4b decision recorded
in the `evaluator` package doc — so the set is walked again on every call. The
answer is identical, because evaluating an expression never writes a set. The
cost is not: an aggregator inside a filter is O(filtered elements x aggregated
elements) rather than the sum of the two. Nothing in the corpus notices, since
every case aggregates over a set of one, and the fix if something ever does is
a per-run cache keyed by the statement, not a change of shape.

### The three quirks worth knowing

**max's statement name is "eval-umax", not "eval-max"** (aggregators.h:290).
Preserved, like every other C++ name.

**min and max degrade their type gracefully, and the three folds run in
parallel.** While the fold is still on the int64 rung, each value updates the
integer, the double *and* the string result. So the first value that is not an
integer demotes the fold to double and there is already a complete double fold
waiting; the first that is not a number at all demotes it to string, with a
complete string fold waiting. That is why `min("10", "a")` is `"10"` — a
lexicographic minimum, not a numeric one — and why the ladder only ever climbs.
The comparison is written as `std::min`'s own `v < running` and `std::max`'s own
`running < v`, not as one negated test, because the two differ exactly where
neither holds: `"NaN"` does parse as a double, loses both comparisons, and
therefore leaves the running result standing rather than replacing it.

**sum starts on the int64 rung rather than on "no type yet", and has no string
rung at all.** The sum of an empty set is therefore `"0"` where the minimum of
one is `""`, and one non-numeric value makes the whole sum `"NaN"`.

### The QL side

`try_parse_input_set` (aggregators.cc:151-189) and the "." branch of
`Statement::Factory::create_evaluator` (statement.cc:241-262). The
`setname.func(...)` form parses as a "." node whose left child is the set name
and whose right child is the "(" node — a shape `ql/tree.go` has built since
Phase 10b, and `Token_Node_Ptr`'s Assert* helpers have always assumed, but
which nothing dispatched on until now. `count`'s type word is read straight off
the tree rather than parsed as an evaluator, which is what the C++ does too.

`gcat()` is not ported: it folds geometries, not strings, and needs the
geometry subsystem. It is the only member of aggregators.h left out.

### What the corpus gained

Nine cases, and one whole driver. `engine/unittests_if_test.go` is new — all 6
cases of if.test.cc, which Phase 13a could not start because every one of them
builds an `Evaluator_Min_Value` — and `query` 157-159 (the `u()` filter) close
the last gap in that driver, so query is now 178 of 178. `make` and `convert`
gain nothing: their aggregator cases are named "min-value", "union-value",
"count-from-default" and friends, and a hyphen still cannot be written in a
type name (13b).

### What is left of the C++ suite

`polygon_query` 5 (the geometry disagreement), `convert` 12 and `make` 130 (the
type-name rule). The aggregator gap is closed. (Phase 15 closed the geometry
one as well, so only the type-name rule is left.)

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
now runs 302 comparisons against C++ output: 21 whole documents and 281
payloads.

## Phase 15 — polygon-query — done (2026-08-13)

`geo/areablock.go` (new) and a rewritten `statements/polygonquery`, plus the
5 cases of polygon_query.test.cc in `engine/unittests_geo_test.go`. 5 new
cases, 307 comparisons in `engine` altogether. This is the last of the three
spatial filters to shed the Phase 2 approximations, and the only one whose
corpus proved that a piece Phase 2 called "purely a performance structure" is
in fact the thing that decides the answer.

### What was wrong

Phase 13a translated all five cases and left them out because two of them
failed. Phase 2's `polygon-query` was 137 lines against `polygon_query.cc`'s
565, and it replaced the whole tile walk with `geo.PointInPolygon`, an
even-odd ray cast over the raw edge list.

**A node exactly on the border was outside.** Case 1 wants 37 nodes and got
31; the six missing ones all sat on an edge or a corner. There is no epsilon
that fixes this: the C++ answer comes from `check_area_block`, which reports
a distinct HIT state for a point on the chain, and from the `add_border` flag
its callers pass.

**A polygon that crosses the date line covered a different area.** Case 2
wants 2 nodes and got 157. The edge from 49.75N 119.25W to 78.875N 103.5E is
cut at +-180 degrees by `Area::calc_aligned_segments`, not drawn the long way
round, and the ray cast knew nothing about that.

**Way membership was still "any member node is inside", and relations were
not filtered at all.** Known since Phase 2 and never measured. Cases 4 and 5
measure it: 492 and 3215 lines of expected output, of ways and relations that
the wedge polygon cuts between their nodes.

### What was ported

All of it, bit for bit, because the arithmetic is the specification:

- the quadtile index computations (index_computations.h:59-107, 1218-1330):
  `ILat`, `ILon`, `LLUpper`, `LLLower`, `ILatOf`, `ILonOf`;
- `Area::calc_aligned_segments` and its two helpers (type_area.h:34-215),
  which cut each polygon edge at every tile border and handle the date line;
- `add_segment_blocks` (polygon_query.cc:161-221), which closes each tile row
  to the north so that a tile the border never touches still knows whether it
  is inside;
- `Coord_Query_Statement::check_area_block` (coord_query.cc:87-181), the point
  test, with its HIT and its two toggle bits;
- `add_way_to_area_blocks` (collect_members.cc:796-836), which cuts a way into
  the same tiles;
- `intersects_inner` and `has_inner_points` (area_query.cc:649-819), the
  way-segment against area-segment tests;
- `collect_nodes` with its `add_border` flag (polygon_query.cc:342-407) and
  `collect_ways` with its `ways_inside` map (polygon_query.cc:410-541);
- the constraint's relation half (polygon_query.cc:104-127) over
  `filter_relations_expensive` (collect_members.h:692-730).

The C++ does filter relations here, and the answer to "check for yourself" is
that it filters them differently from `bbox-query`: it does not test a member
against the polygon directly, it filters the member nodes and the member ways
with **add_border off** and keeps the relation when one of them survives. A
member relation is not looked at, as everywhere else.

### The three quirks kept on purpose

**`calc_aligned_segments` overflows an int32 on every date-line edge.** It
adds 3,600,000,000 to a negative longitude, giving a `uint64` above 2^31, and
hands it to an `int32` parameter. The value wraps and the split point of the
edge moves, so the polygon covers an area no correct formula would give. Case
2's two expected nodes are that area, not the correct one. `wrapToInt32` makes
the wrap explicit rather than accidental.

**`ordered_intersects_inner` subtracts one unsigned latitude from another
before it makes a double of the difference**, so a negative difference wraps
to a value near 2^32. Kept.

**A way point exactly on the polygon border does not put the way in.** The
node loop of `collect_ways` tests `state & (TOGGLE_EAST | TOGGLE_WEST)`,
which a HIT never sets, and `add_border` does not reach that loop at all —
unlike the node loop of `collect_nodes`, where it decides everything.

Two more things that look like quirks are not, and are written down in
`geo/areablock.go` so that nobody re-derives them: `ILonOf` called with only
the low 8 bits of an index returns a longitude carrying a 0x80000000 bias,
which is why `intersects_inner` compares `uint32` longitudes and why
`has_inner_points` adds the bias back after halving; and `AddSegmentBlocks`
inserts into the map it is walking, which is safe in the C++ because a more
northern tile always has a bigger index. The Go port keeps a sorted key slice
and advances the cursor when a key lands behind it, which is what the
`std::map` iterator does.

### What the corpus cost

Almost nothing, and one detail that is not cosmetic. The five cases are two
polygons and three statements, translated the same way `bbox_query`'s eight
were: the driver's own arithmetic, repeated with `pattern_size = 40` and
formatted with `%.7f`. The detail is the trailing space. The C++ driver ends
its bounds string with one, and its own constructor then reports "an even
number of float values must be provided" — an `istringstream` loop that always
tries one pair too many. The C++ test driver never asks `has_static_error`, so
it runs anyway; `engine.RunQL` executes nothing after a static error, which is
the contract in CLAUDE.md. The translated bounds have no trailing space and
describe the same polygon. This is the same shape of contract difference that
13a found with id 0, and again in this rewrite's favor.

### What is left

`polygon-query` still has no tile index to read ranges from, so `calc_ranges`,
`filter_ways_by_ranges` and `filter_relations_by_ranges` are absent: they are
prefilters, and the exact test that follows them gives the same answer without
them. Areas are absent because the C++ marks its own area filtering "TODO" in
both halves of the constraint. Attic data is absent as everywhere.

`geo.PointInPolygon` stays where it is. `area-query` and `coord-query` still
use it through `PointInRings`, and they still hold the Phase 2 approximation
it embodies — no tile walk, no north-closing, no border case. Their corpora
have not asked otherwise. `geo.go`'s doc comment says so at the function.

Of the C++ suite, only the type-name rule is left: `convert` 12 and `make`
130, blocked because a hyphen cannot be written in a QL element type.

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
now runs 307 comparisons against C++ output: 21 whole documents and 286
payloads.
## Phase 16a — the geometry subsystem: values and the print side — done (2026-08-13)

`geometry` (new top-level package), the geometry branches of `output.XML`, the
`geometry` attribute of `statements/print`, and the `geom`/`bb`/`center`
modifiers of `ql`. `out geom`, `out bb` and `out center` work for nodes, ways
and relations. They were the last thing the QL front-end refused outright.

This is half of a phase. The geometry *evaluators* (`geom`, `center`, `hull`,
`trace`, `length`, the `lrs_*` family), explicit geometry (`pt`/`lstr`/`poly`),
the `gcat` aggregator, and the rendering of geometry on *derived* elements
(`<point>`, `<linestring>`, `<polygon>`, `<group>`) are 16b. 16a stops at OSM
elements.

### The four decisions, and their reasons

**Geometry is computed on demand and never stored on a skeleton.** A way's
geometry is its nodes' coordinates, which is derived data. As a field of
`datatypes.WaySkeleton` it would have to be kept correct by every statement
that makes or changes a set — some twenty-five statement packages, for a field
that only `print` and (from 16b) a few evaluators read. The C++ agrees:
`Way_Geometry_Store` is built per use from the ways plus the resource manager,
and nothing is cached on `Way_Skeleton`.

**The value type was designed, not ported.** `Opaque_Geometry` has twenty-five
pure virtual methods and ten subclasses; most of the methods are
`has_line_geometry()`/`has_multiline_geometry()`/`has_components()` predicates
paired with per-position accessors, so `output_xml.cc` reads a geometry by
asking which subclass it really is, and the taxonomy leaks into the serializer.
This rewrite has collapsed three C++ template families the same way before (the
operator classes into one struct in `evaluator/operators.go`, the eight
`eval()` overloads into one `EvalContext`, the two-phase `Eval_Task` into one
call). `geometry.Geometry` is one struct with a `Kind`, its `Positions` or its
`Components`, and a `Bbox`/`Center` accessor pair. `Kind` maps onto the C++
classes one for one:

| C++ class | Kind |
|---|---|
| `Null_Geometry` | `KindNull` |
| `Point_Geometry` | `KindPoint` |
| `Bbox_Geometry` | `KindBbox` |
| `Linestring_Geometry` | `KindWay`, every `Position` known |
| `Partial_Way_Geometry` | `KindWay`, some `Position` not known |
| `Compound_Geometry` | `KindRelation` |
| `Partial_Relation_Geometry` | `KindRelation` |

The one distinction that had to survive the collapse is
`Partial_Way_Geometry`'s: a way whose nodes are not all in the store prints
`<nd ref="..."/>` with no coordinates for the missing ones. "Position present,
coordinate not known" is a real state, and `Position.Known` is it — an explicit
flag rather than the C++'s out-of-range sentinel `Point_Double(100., 200.)`,
which the C++ tests for with `lat < 100.` and which can escape into arithmetic
(see the second divergence below, where it does).

The `Compound`/`Partial_Relation` pair needs no distinction at all. Everything
the serializer asks of them — `has_faithful_relation_geometry()`,
`relation_pos_is_valid()`, `relation_way_size()` — they answer identically, and
their two bbox rules (`bounds->valid()` against `has_coords && bounds->valid()`)
agree on every input, because a relation with no known position anywhere folds
to an invalid box either way.

**The package is beside `geo`, not inside it.** `geo` is pure math and imports
nothing but `math`; the builders need `datatypes` and `store`, and `datatypes`
imports `geo`, so `geo` can never import `datatypes`. Putting the builders
there is not possible and putting only the value type there would split one
subject in two. `geo` keeps the math and `geometry` calls it —
`geo.BboxIntersectsSegment` is the one call.

**Three test layers, and the reason is CLAUDE.md's rule.** `geometry` is tested
on values ("these positions give this bbox"), `output` on bytes, `print` on
which geometry each mode asks the builders for. Building geometry inline inside
`print` would have forced text assertions into a package where the rule forbids
them, because there would be no other way to see what was built.

### What was built

- `geometry/geometry.go` — `Kind`, `Position`, `Bbox` (the port of
  `Bbox_Double`, `valid`/`center_lat`/`center_lon` included), `Geometry` and
  its accessors, and the two `calc_bounds` overloads: the point-list one
  (core/geometry.cc:118-160) and the component-list one (1686-1736). They are
  not the same rule, and the second is not the first applied to more points —
  it folds each component's own box, so one component that already crosses the
  date line forces the wrapped pass with no span test at all.
- `geometry/build.go` — `ForNode`, `ForWay`, `ForRelation` (the port of
  `Geometry_From_Quad_Coords`, data/geometry_from_quad_coords.cc), the
  `Way_Geometry_Store`/`Relation_Geometry_Store` lookups, the `Detail` a caller
  asks with, and the two s/w/n/e clipping rules.
- `output` — `print_bounds` (output_xml.cc:160-188), the per-nd coordinates of
  `print_members`' way overload (287-306), and the per-member coordinates and
  the nested `<nd>` form of its relation overload (309-365).
  `Handler.PrintWay` and `PrintRelation` grew a `geometry.Geometry` argument.
- `statements/print` — the `geometry` attribute and its four values with
  print.cc's own static-error text, the `GEOMETRY|BOUNDS`/`BOUNDS`/`CENTER` bit
  mapping (print.cc:115-122), and the mode → `Detail` read-back.
- `ql/script.go` — `geom` → `"full"`, `bb` → `"bounds"`, `center` →
  `"center"`, as map_ql_parser.cc:761-766 does.

### The antimeridian convention, end to end

core/geometry.h:80-84 states it for `has_bbox()`: west is usually smaller than
east; an object that passes through every line of longitude has west -180 and
east 180; an object that crosses the date line without doing that has east
*smaller* than west; a single point has south == north and west == east. It is
preserved through `calc_bounds`, through `Bbox_Double::center_lon`'s two
correcting branches, and through serialization, which has no repair step —
`TestBoundsCrossingTheDateLine` in `output` is what pins that last part.

### Divergences from the C++, and quirks preserved

**Preserved, each pinned by a test:**

- `out geom` sets `GEOMETRY` *and* `BOUNDS` (print.cc:117-118), so a way or a
  relation printed with it carries a `<bounds>` element as well as its
  coordinates. That is not obvious from the modifier's name.
- `out bb` on a **way** has no antimeridian rule at all: the min/max fold at
  geometry_from_quad_coords.cc:60-84 never re-reads the longitudes, so a way
  crossing the date line gets a box spanning the globe the wrong way — while
  `out geom` gives the *same way* a correctly wrapped box through `calc_bounds`.
  `out bb` on a **relation** does have the rule (190-256), and its trigger is a
  span of >= 180 degrees where `calc_bounds`' is > 180. Three folds, three
  answers, all preserved.
- A way member of a relation that has exactly **one** node reference prints as
  a plain `<member/>` with no nested `<nd>`. `make_verbatim_rel_geom` is handed
  a `vector< vector< Quad_Coord > >`, in which a node member and a one-node way
  member are both a one-element inner vector, so the way is read as a node and
  becomes a `Point_Geometry`, whose `way_size()` is 0. This rewrite keeps the
  member type and could tell them apart; it chooses not to.
- The two clipping rules disagree, and both are ported as they are.
  `Way_Bbox_Geometry_Store` (way_geometry_store.cc:155-213) keeps a position
  whose *segment* crosses the box; `Relation_Geometry_Store`
  (relation_geometry_store.cc:170-201) has no segment test, so the same way
  loses both ends of that segment when it is a relation member.
- `print_members` writes per-nd and per-member coordinates with **no mode test
  of its own** — it asks only `has_faithful_way_geometry()`. The mode bit is
  honored one layer earlier, in the builder. Easy to get wrong by symmetry with
  `<bounds>`; `TestPerNdCoordinatesHaveNoModeGateOfTheirOwn` is the pin.

**Divergences, three:**

- **An empty way (no node references) has no bbox and no center here.** The C++
  disagrees with itself about this one. Standing alone such a way becomes a
  `Linestring_Geometry`, whose `has_bbox()` is a hard-coded `true`, so `out
  geom` prints `<bounds minlat="100.0000000" minlon="200.0000000" .../>` — the
  invalid-bbox sentinel, printed as if it were data. As a relation member the
  same way answers `false`, through `Null_Geometry` or an empty
  `Partial_Way_Geometry`. This package gives the second answer in both places,
  because one rule is needed and the sentinel-as-data one would poison a
  relation's whole box.
- **A position whose coordinate is not known takes no part in a bbox.** In the
  C++'s `out bb`/`out center` fold it does: that fold never tests for the
  missing-node sentinel `Quad_Coord(0, 0)`, which decodes to lat -91.0000000
  and lon -214.7483648 and then wins every min and every max. This rewrite has
  no coordinate encoding and therefore no sentinel that decodes to a
  coordinate, so there is nothing to fold in. The `out geom` fold skips missing
  positions in both engines (`calc_bounds` tests `lat < 100.`).
- **Clipping compares degrees**, where the C++ compares the 1e-7-degree
  integers it stores coordinates in. The two can differ only for a point within
  half a unit in the last place of a box edge.

**Cost, not behavior:** the C++ builds one geometry store for a whole Set
before printing anything, so every node a way needs comes out of one indexed
range scan. There is no tile index here, so `ForWay` and `ForRelation` look
each node up by id as they meet it. The coordinates are the same.

### One divergence retired, one gap closed

`statements/print`'s doc said the s/w/n/e attributes were "parsed and validated
but do not restrict anything… there is no geometry here to clip". There is now,
and they clip it. They are still not an output filter in either engine: the way
is printed whole and only the positions the box cannot see lose their
coordinates.

`statements/around`'s private `wayGeometry` (added in 13c) is now
`geometry.Polyline`, which is the other lookup a way's nodes are wanted for:
the geo-filtering statements want the known coordinates as a polyline, with a
missing node dropped rather than marked. Two callers, one function.

### The verification limit — read this before trusting the numbers

**Nothing in this phase is checked against C++ output.** Every other phase since
12 has had a corpus; this one has none, and the reason is not that one was
skipped:

- All 137 whole-document golden fixtures of the C++ suite contain zero geometry
  output. Not one `<bounds>`, not one `<center>`, not one per-nd coordinate.
- The C++ suite does test `out geom`, but only in its `area` suite, against an
  area database this rewrite does not have (Phase 6).
  *(Phase 19 found that suite needs no area database — it runs against empty
  area files — and its 34 cases now run here, so `out geom` is checked against
  C++ output after all.)*
- The per-statement corpus cases that exercise geometry are all on the
  *evaluator* side — `make`'s `hull`, `trace`, `center` and `gcat` cases — and
  belong to 16b.

So every claim above rests on reading `output_xml.cc`,
`geometry_from_quad_coords.cc`, `geometry.cc` and the two geometry stores line
by line, and on tests written here: value assertions in `geometry`, byte
assertions in `output`, handler-level assertions in `statements/print`, and
seven end-to-end cases in `engine/engine_test.go`. **No case was added to the
generated corpora and no comparison count changed** — `engine` still runs every
comparison against C++ output that it ran before this phase (302 at the time
16a was written, 307 once Phase 15 merged), and they still pass, which is the
check that the non-geometry output is untouched.

**Correction, made when 16a was reviewed: two comparisons against C++ geometry
output are possible after all, and `engine/geometry_cpp_test.go` now makes
them.** The C++ suite's *area* group prints geometry, and although its queries
need the area database this rewrite does not have, its *output* does not: each
fixture shows a way or a relation rendered with `out geom`, which depends only
on the elements and their coordinates. A store built by hand from the
coordinates the fixture itself prints reproduces it exactly.
`osm-3s_testing/expected/area/area_bbox.out` (one way) and `way_101_r.out`
(five relations, with node members, way members and the bounds that fold them)
both reproduce byte for byte, unchanged, on the first run. A third test pins
the shape of `<center>` from `attic_updater/diff_clone_query.out`, whose own
data does need the attic database. What these three pin is exactly what a
hand-written expectation cannot: the attribute order and the seven-decimal
formatting, that `<bounds>` comes before the node references and the tags come
after, that a way member's `<nd>` carries no `ref` attribute where a way's own
`<nd>` does, and that a relation's bounds fold every member.

The tests most likely to be wrong, in order, are the two clipping ports (the
`i += 2` skip of `Way_Bbox_Geometry_Store` is subtle, and an end-to-end case
here corrected a hand-written expectation before it was committed), the
component-list `calc_bounds` wrap rule, and the one-node-way-member quirk.

### What Phase 16b needs from this

- `Kind` gains the shapes only an evaluator can build: a free polygon
  (`Free_Polygon_Geometry`), its right-hand-rule form (`RHR_Polygon_Geometry`),
  and a nested `Compound_Geometry` whose components are themselves compounds —
  the `<group>` case. `Geometry.Components` is already recursive, so a nested
  compound needs no new field.
- `datatypes.Derived` gains a geometry, and `output.Handler.PrintDerived` gains
  the argument this phase deliberately did not add to it. `print.cc:326-332`
  passes `skel.get_geometry()` when there is one and a `Null_Geometry`
  otherwise.
- `output` gains `print_geometry` (output_xml.cc:191-284) and its `<group>`,
  `<linestring>`, `<vertex>` and `<point>` elements. Note that it is a
  different function from `print_bounds` with a different element vocabulary
  and its own indent argument, and that it is reached only from the
  `Derived_Skeleton` overload of `print_item`.
- `evaluator` gains the geometry evaluators, `length` and the `lrs_*` family;
  `core/geometry.cc` holds `length`, `make_trace` and `make_hull`, and
  `Great_Circle` (core/geometry.h:600-660) is what the interpolating ones need.
- `aggregators.go` gains `gcat`.
- And 16b **does** have a corpus: `make`'s geometry cases, which 13c counted as
  21 of the 24 spellable ones. It is the first real check any of this geometry
  code will get.

### Status of 16a

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs the same 307 comparisons against C++ output as before this phase, plus
seven hand-written end-to-end geometry cases. Coverage: `geometry` 93.8%, `output`
95.9%, `statements/print` 92.2%, `engine` 100%. What `geometry` leaves
uncovered is the backward-neighbour half of `clipWay`, which the C++'s own
forward skip appears to make unreachable — it is ported anyway rather than
dropped, since "appears" is not "is".

**What the closing "what it cannot" list of Phase 12 no longer contains:** `out
geom`/`bb`/`center`. What it still does, unchanged: `timeline`/`compare`
(version history), `local` (localization layer), `(area:<ref>)` (by-id area
database), `(pivot)` as a filter, `changed`'s bare/`auto` form, the geometry and
per-member evaluators, `for`'s group key as `.into.val`, `uid()`/`changeset()`,
and JSON and CSV output.

## Phase 15b — the leaf filters' static-error texts — done (2026-08-14)

`bbox-query`, `around` and `polygon-query` reported their attribute faults in
this rewrite's own words, which broke the convention CLAUDE.md states first:
keep the exact error message text of the C++ engine. Phase 15 named the gap and
left it, on the ground that fixing one statement alone would be inconsistent.
This fixes all three together.

It is not only wording. Each statement read its numbers with
`strconv.ParseFloat`, and the C++ reads two of the three with `atof` and the
third with `istringstream >>`. Both are looser than ParseFloat in ways that
change what is an error, so `statement.Atof` and `statement.ScanFloat` port the
C grammar (a prefix is enough, and an exponent marker with no digits is not
consumed). `evaluator/number.go` keeps its own separate port of the same
grammar, which is not a duplicate: that one fails on a range error, because the
C++ function it ports checks errno, and this one ignores it as atof does.

### What changed behind each message

**`bbox-query`** (bbox_query.cc:156-194) now has one message per attribute
covering both "missing" and "out of range", where this rewrite had two. A value
that is not a number at all is 0.0 and raises nothing, so `s="abc"` is the
equator. The n-versus-s comparison runs on the read values whatever the range
checks said.

**`around`** (around.cc:469-527) keeps two C++ typos, both now pinned by tests:
the longitude message gives the range as **"-1800.0 and 180.0"**, and the
polyline longitude message says **"For a latitude entry"**. Three behaviors
came with them. There is no "even number of values" check on a polyline at all,
so a trailing unpaired value is dropped in silence. Only the *last* point of a
polyline is range-checked. And the C++ reads `points.back()` without checking
that any point was found, which this guards.

**`polygon-query`** (polygon_query.cc:281-310) now reads its bounds the way the
C++ does, with a loop that mirrors `istringstream >>` rather than
`strings.Fields`. Anything after the last complete pair that is not another
number gives the even-number error, **a trailing space included** — which is
why the Phase 15 corpus translations write no trailing space where the C++
driver does, and that translation note is now backed by the parser itself. A
value that is not a number stops the read where it stands. The range check
walks every edge, unlike `around`'s, which looks at the last point alone.

### What this cost, and what it found

Three package doc comments lost a "divergence with a reason" paragraph.
`bboxquery_test.go` had no assertion on any of its message texts, which is why
the rewrite could pass with its own wording — the tests now check the exact
text, and every quirk above has a test that pins it.

One expectation of mine was wrong before the tests were written, and the code
was right: `"0 0 0 1 1"` gives *two* errors, not one, because dropping the odd
value leaves two pairs and two is also fewer than three.

`coord-query` still has its own wording for the one message that is genuinely
this rewrite's (the "exactly one of lat/lon or from" rule has no C++
counterpart). The other leaf filters are done.

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. No
comparison count changed: the corpus exercises valid input, so it neither
caught this nor moved.
## Phase 16b — the geometry evaluators — done (2026-08-14)

The other half of Phase 16. 16a made geometry visible for OSM elements; this
makes it. `geom`, `pt`, `lstr`, `poly`, `center`, `trace`, `hull`, `length`,
`gcat` and the `lrs_*` family are the last evaluators of the C++'s expression
sub-language that this rewrite's data model can reach, and `<point>`,
`<vertex>`, `<linestring>` and `<group>` are the last elements of its XML
output.

**It has a corpus, and that is the point of the phase.** 21 of `make`'s 133
cases and 2 of `convert`'s 15 are spellable in QL and were blocked by nothing
but geometry. All 23 pass, byte for byte, and `engine` now runs **330**
comparisons against C++ output: 21 whole documents and 309 payloads.

### What the corpus found in 16a's work: nothing

This is worth saying plainly, because 16a said its four judgment calls were
untested and named the two clipping ports as the likeliest to be wrong. The 23
cases exercise `geometry`'s value type, its two `calc_bounds` rules, the
component fold, the `Linestring`/`Partial_Way` distinction and the whole of
`geomstore.ForWay`/`ForRelation` at `DetailFull` — make_110 folds a real node,
way and relation together, and convert_11 does each of them separately. Every
one reproduced on the first run. Not one line of 16a's code changed in this
phase.

The four judgment calls are still not *reached* by the corpus, which is a
different statement from "checked and right": the empty-way bbox needs a way
with no node references, and the unknown-position fold and the two clipping
rules need `out bb` or `out geom` with an s/w/n/e box, which no case of `make`
or `convert` has. They stand as 16a left them.

### The package division, which was forced

`datatypes.Derived` carries a `geometry.Geometry`, because a derived element's
geometry is data that `make` wrote rather than something derived from
coordinates — `Derived_Structure::get_geometry` in the C++. That makes
`datatypes` import `geometry`, and `geometry` held builders that read a
`datatypes` skeleton through a `store.Transaction`.

So `geometry` was divided in two. The value type and the algorithms stayed,
and now import nothing but `geo`; the builders moved to a new top-level
package, **`geomstore`** (`ForNode`/`ForWay`/`ForRelation`/`Polyline`,
`Detail`, and the two clipping rules). `statements/print` and
`statements/around` are the only callers and changed one import each. Nothing
about the builders themselves changed.

### How a geometry-valued evaluator fits an interface built for strings

The C++ splits the two in its type system: `return_type()` answers `string` or
`geometry`, `get_string_task()` and `get_geometry_task()` build different
tasks, and a `Return_Type_Checker` refuses an evaluator of the wrong kind
while parsing. This rewrite has never ported `Return_Type_Checker`, and until
this phase the reason was that every evaluator was string-valued and the check
could not fail.

The choice made here is the smallest one available: **an optional second
interface.**

```go
type GeometryEvaluator interface {
    Evaluator
    EvalGeometry(rman *resource.Manager, ctx *EvalContext) (geometry.Geometry, bool)
}
```

An evaluator with a geometry valuation implements both; every other evaluator
implements only `Evaluator`; a caller that needs geometry finds out with a type
assertion. `set-prop` in geometry mode does that, and `gcat`, `center`,
`hull`, `trace`, `lstr` and `poly` do it to their children. The `bool` is the
C++'s null `Opaque_Geometry*`, which is not the same as a `Null_Geometry`: a
null pointer means "no answer" and every caller that folds several skips it,
where a `Null_Geometry` is an answer that happens to be empty. `gcat` over an
empty set gives the first, and `hull` of nothing gives the second.

**The cost, stated plainly: a wrong-typed expression is a run-time silence
rather than a parse error.** `make x(::geom=t["ref"])` records no static error
here and simply sets no geometry, where the C++ refuses the query. In the
other direction `make x(a=gcat(geom()))` gives an empty tag, and that half
agrees with the C++, whose null `Eval_Task` reads as `""` too. Porting the
checker would mean giving all forty-odd evaluators a return type and threading
a checker through every maker, which is a change to a subsystem this phase
does not otherwise touch. The one place the C++ tests a return type outside
the checker — `lstr`'s and `poly`'s argument list, which reports "Every
argument of lstr(...) must be a geometry evaluator" itself — *is* ported,
because there the type assertion says exactly what `return_type() ==
Statement::geometry` says.

The string valuations of the geometry evaluators are the C++'s own and are odd
on purpose. `geom()` reads as the fixed text `<Opaque_Geometry>`, `pt()` as
`<Point_Geometry>`, `lstr()` as `<Linestring_Geometry>` and `poly()` as
`<Polygon_Geometry>`; `center`, `trace`, `hull` and `gcat` have no string task
at all, which reads as `""`.

### What was built

- `geometry/algorithms.go` — `Length` (core/geometry.cc:2118-2143), `Trace`
  (2221-2285) and `Hull` (2482-2533), with the two `collect_components`
  helpers and `Proto_Hull`, the spherical convex-hull walk.
- `geometry/interpolate.go` — `interpolate_segment` (759-822) and the
  `Interpolation_Collector` behind it (658-751): the step that replaces an
  edge by the chain of points that follows the great circle. It is not
  cosmetic. make_129 has a vertex at longitude 180 that no input had, and
  make_130, whose edges are all a little shorter, has none.
- `geometry/rhr.go` — `RHR_Polygon_Geometry`'s constructor (1482-1583) and
  everything under it: `add_segment`, `replace_segment`, `try_intersect`,
  `split_segments`, `collect_divertions`, `assemble_linestrings`,
  `toggle_if_inside` and `RHR_Polygon_Area_Oracle`. Cut every ring at every
  crossing, join the pieces back into closed rings, and turn each ring the way
  the right-hand rule wants it.
- `geometry/fourfield.go` — `core/four_field_index.{h,cc}`, the quadtree that
  answers "is this point inside?" for the last of those steps. Its
  `add_segment` and `to_string` are not ported: neither has a caller outside
  the C++'s own test for the structure.
- `geometry/geometry.go` — `KindFreePolygon` and `KindRHRPolygon`, the
  `has_line_geometry`/`has_multiline_geometry`/`has_components` predicate
  group with its accessors, `Partial_Way_Geometry`'s `valid_segments`, and the
  point-list-of-lists `calc_bounds` (371-425).
- `evaluator/geometry.go` — `GeometryEvaluator` and the nine evaluators, plus
  `ElementGeometry`, which is `Set_With_Context`'s prefetched geometry pointer
  computed on demand instead.
- `evaluator/setlist.go` — the `lrs_*` family, which is not geometry at all
  and arrives here only because 16a's handoff listed it as the last unported
  evaluator file.
- `output` — `print_geometry` (output_xml.cc:191-284) and its five branches.
  `Handler.PrintDerived` grew the geometry argument 16a deliberately left off.
- `statements/setprop` — `ModeGeometry`'s `Apply` is no longer a no-op. Its
  signature became the C++'s: `Set_Prop_Task::process` takes a
  `Derived_Structure&` and a `bool& id_set`, so `Apply` takes a
  `*datatypes.Derived` and a `*bool` rather than a tag list, an id and a flag.

### One divergence retired

`lat()` and `lon()` answered for a node and "NaN" for everything else, because
there was no geometry to read for anything else. Phase 11c wrote that down as
"not a divergence"; with a geometry subsystem it became one. They now read the
element's geometry center as `Lat_Eval_Task` does, so a way and a relation
answer with their bounding box's center and a derived element with its own
geometry's. The change is small — `propertyDefs` grew a `*resource.Manager`
argument that only these two read — and it is untested against C++ output:
`convert`'s "lat-lon" case is one of the nine whose name QL cannot spell.

### Quirks preserved, each pinned by a test

- `print_geometry`'s branches are exclusive and in an order that matters. A
  compound never reaches the `<bounds>` branch however wide it is; a partial
  way answers true to *both* line predicates and takes the `<vertex>` branch,
  never the `<linestring>` one; and a `Bbox_Geometry` under `GEOMETRY` prints
  a `<point>` at its center, because the fourth branch asks only
  `has_center()`.
- Its indent grows two spaces per nesting level — except the `<bounds>`
  branch, which writes a fixed four spaces whatever the nesting is. The C++
  reuses `print_bounds`' literal there.
- An *empty* compound is not the same as no geometry. `gcat` over a set with
  no geometry in it, and `trace` of an element that has none, both give a
  compound of zero components, which prints as an element with a body and
  nothing in it. The C++'s own convert_12 shows exactly that, and it is why
  `HasComponents` is a separate question from `len(Components())`.
- `Partial_Way_Geometry` opens its run list with an empty run whenever it has
  any coordinate at all, so a way whose *first* position is missing answers
  `has_line_geometry()` false even when everything after it is one unbroken
  line.
- `length()` answers "0" for a node, an area and a derived element without
  looking at any geometry, so a derived element carrying a line still has
  length "0". Its third branch skips a pair whose two ends are not both known,
  so a gap contributes nothing rather than a jump across it.
- `lstr` takes each child's *center*, and `poly` each child's *line*; a child
  that has neither is dropped silently while the task list is built, so
  `lstr(pt(1,2), t["ref"])` is a line of one point.
- `pt` answers with a `Null_Geometry` for a coordinate out of range or not a
  number, rather than with an error.
- `trim` in `set_list_operators.cc:23-38` takes `to+1` characters where it
  means `to-from+1`. When there is no leading whitespace the two agree; when
  there is, `std::string` clamps the count at the end and the *trailing*
  whitespace survives. `lrs_in("b", "a; b ;c")` is therefore "0".
- `gcat` shares `aggregators.go`'s cost difference: the fold runs again on
  each call, because this rewrite has no task-building phase to hold it.

### The one case translated and left out

`convert.test.cc` case 13 converts four relations. `convert` emits one derived
element per source element in the order the source set yields them, which in
the C++ is the tile index: relations 2, 6, 9 and 10 come out as 9, 6, 10, 2.
This rewrite has no tile index (Phase 1) and yields them by id, so the same
four elements come out in the other order and carry derived ids 1 to 4 in that
other order. **Every one of the four traces is byte for byte what the C++
produced** — only the order and therefore the ids differ. Comparing it would
need a reduction that drops the ids and sorts the elements, which no case of
this corpus uses and which would stop the case checking the one thing the
corpus is for. It is not a geometry difference.

The other 109 cases of `make` and 9 of `convert` are still out for the reason
Phase 13a gave: their type names carry hyphens, which the QL tokenizer cannot
spell, and the type name is the element name in the expected file.

### Divergences from the C++

- **The return-type check**, above. It is the one real divergence of this
  phase.
- **`poly` is unchecked against C++ output.** Every `make` case that builds
  one is named "make-polygon" or "polygon-intersection", which QL cannot
  spell. `hull` reaches the same right-hand-rule construction and is checked
  by nine corpus cases, so what is unchecked is `poly`'s own argument handling
  and the self-intersection splitting that a convex hull ring never triggers.
  `TestRHRPolygonSplitsASelfIntersection` is the one test of that path: a bow
  tie splits into two closed triangles that meet at a computed crossing.
- `Four_Field_Index::add_segment` and `to_string` are not ported (above).

### Status of 16b

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs 330 comparisons against C++ output, up from 307. Coverage: `geometry`
79.2%, `geomstore` 92.3%, `output` 96.6%, `evaluator` 75.2%, `engine` 100%.
What `geometry` leaves uncovered is mostly `try_intersect`'s collinear branch
and `replace_segment`'s four-tile case, which need a self-intersection that
also crosses a tile boundary.

**What the closing "what it cannot" list of Phase 12 no longer contains:** the
geometry evaluators. What it still does, unchanged: `timeline`/`compare`
(version history), `local` (localization layer), `(area:<ref>)` (by-id area
database), `(pivot)` as a filter, `changed`'s bare/`auto` form, the
per-*member* evaluators (`per_member`, `per_vertex`, `pos`, `role`, `mtype`,
`ref`), `for`'s group key as `.into.val`, `uid()`/`changeset()`, and JSON and
CSV output.

## Phase 17 — the XML query front-end — done (2026-08-14)

New top-level package **`xmlquery`** (`ParseScript`, ~200 lines), a second
entry point in `engine` (`RunXML`, `RunXMLWith`), and the 111 corpus cases the
two of them unlock. This is the phase Phase 13a's blockage asked for.

### Why an XML front-end at all

A statement's *type name* is its element name in the output. The C++'s
per-statement drivers name each case after what it tests — "with-tags",
"min-value", "count-from-default", "make-polygon" — and a hyphen ends an
identifier in the QL tokenizer (`map_ql_input.cc:391-396`;
`get_identifier_token`, `tokenizer_utils.cc:72-93`, refuses a quoted one). So
`make type="min-value"` has no QL spelling, and 118 cases of `make` and
`convert` were unreachable from this repository. In XML a type name is an
attribute value, and the C++ has accepted both languages all along.

### What was built

`xmlquery.ParseScript` is `dispatch/scripting_core.cc:108-140` — `start`
creates a statement from the element name, the line number and the attributes
through `statement.Create`, pushes it on a stack and saves the text seen so
far; `end` pops it, gives it its final text and hands it to its parent with
`AddStatement(child, text)` — over Go's `encoding/xml` in place of expat. An
unknown name leaves a `nil` on the stack, exactly as `create_statement` leaves
a null pointer, so the shape of the document survives the error.

It also ports the XML half of **`autocomplete`** (`user_interface.cc:36-105`),
which is what answers "where does the root tag come from": a fragment that
does not mention `<osm-script` is wrapped in one and given a declaration line,
a document that does mention it gets the declaration line alone, and both
remarks are the C++'s own text. Porting the *added lines* matters, not just
the wrapping: they shift every line number the parser reports. The C++ suite's
own `interpreter_4`, `_8`, `_9` and `_10` expect `Unknown tag "foo" in line 3.`
and `... in line 4.` for one- and two-line fragments, and
`xmlquery_test.go` pins all four.

`engine.Run` and `engine.RunXMLWith` now share everything after the root
statement exists; only the parser call differs, which is also all that differs
between `parse_and_validate`'s two branches.

### The corpus, which is the point

| driver | before | after | of |
|---|---|---|---|
| `make` | 24 | **128** | 133 |
| `convert` | 5 | **13** | 15 |

`engine` runs **463** comparisons against C++ output, up from 330: 42 whole
documents and 421 payloads.

**The 21 golden cases now run twice.** `TestGoldenAgainstCppFixturesInXML`
feeds each fixture's *own input file*, verbatim — the same bytes the C++ suite
fed its own engine — and compares against the same expected document. Nothing
is translated on either side. All 21 passed on the first run, including
`osm3s_query_3`, whose input has no root tag at all and so is the check on
`autocomplete`.

**`poly` agreed with the C++ on the first run.** Phase 16b reported it as the
one geometry evaluator with no C++ check, because every case that builds one
is named "make-polygon" or "polygon-intersection". Cases 100 to 109 are those
cases: seven polygon shapes, the date-line one, eleven polygons whose edges
touch or cross, and the same two-line polygon under all 24 orderings of its
four longitudes — 46 polygons in all, every one byte for byte.

### What the corpus caught, and what it did not

**The ternary operator had no geometry valuation** (make 131 and 132).
`Ternary_Evaluator` is geometry-valued when its branches are
(`ternary_operator.cc:240-320`), and `Ternary` here implemented `Evaluator`
only, so `::geom=cond ? pt(..) : pt(..)` set nothing. `EvalGeometry` is added.
It is the one evaluator in this rewrite whose kind depends on its children, so
it implements `GeometryEvaluator` always and answers "no geometry" when the
selected branch has none — which is what the C++'s null `Eval_Geometry_Task`
does, and what `set-prop` reads as "leave the field alone".

Nothing else. Every other one of the 111 new cases passed on its first run.

### Two things the front-end itself caught in existing code

**`print` took the QL spelling of `mode` and `order`.** `mode="ids"` and
`order="asc"` were this rewrite's attribute values; the C++ statement's are
`mode="ids_only"` and `order="id"`, and `parse_output`
(`map_ql_parser.cc:742-755`) is what translates the QL modifier words into
them. Nothing could tell the difference while QL was the only front-end — the
bitmask was right either way — and the XML one can, because there the value is
written by hand: `<print mode="ids_only"/>`, which is in 12 of the 21 golden
fixtures, was refused. `statements/print` now takes the C++ values,
`ql/script.go` does the translation the C++ does, and the two static-error
messages are the C++'s exact text again, the double space in `"tags",  "count"`
included.

**`statement.Create`'s unknown-name message** was `Unknown element "foo".`
where `create_statement` (`statement.cc:139-144`) writes
`Unknown tag "foo" in line 3.`. Until this phase no caller could reach it with
a name a *user* wrote, since `ql` only ever creates names it chose itself.

### The evaluator names, and the one alias that was added

**`eval-fixed` is registered as a second name for `Literal`.** The C++'s
`Evaluator_Fixed` (`tag_value.h:45-70`) is a constructor that reads one string
attribute and an eval that answers with it — which is exactly `eval-literal`,
this rewrite's Phase 4b invention, under another name and with the attribute
called `v` instead of `value`. The alias costs one maker and buys the ability
to write the C++'s own XML, so every corpus case below writes
`<eval-fixed v="..."/>`.

**`eval-value` is not registered, and `tag-value` is used in its place.**
`Evaluator_Value` takes the key it reads as a *child evaluator*, so `t[a + b]`
is a legal expression in the C++; `tag-value` takes a key attribute and cannot
represent that at all. Registering the name would be a claim to something this
rewrite does not have. Every use of it in the two drivers has a constant key,
which is what `tag-value` does, so the seven cases that need it are translated
rather than aliased. (The doc comment on `TagValue` also said "tag-value, the
real C++ name", which was wrong; corrected.)

### The seven cases that are still out, with the reason for each

- **`make` 87 to 90 (generic-key) — this rewrite cannot answer them.**
  `keytype="generic"` is a documented from-scratch design here, not a port
  (see `statements/setprop`): it copies the tags of *one* element. The C++
  builds the union of every key in the set and evaluates the prop's value
  evaluator once per key, so case 87 wants one tag per key of a four-element
  set carrying the *set-wide* value of that key. That is the aggregating shape
  of `Evaluator_Generic`, and giving it to `setprop` is a phase of its own.
  Note that `convert`'s generic cases (1 to 6) *do* pass: there the value is
  the source element's own tag, which is what this design computes.
- **`make` 76 — the expected file is wrong at a node-id offset of 0.** It
  wants `set(id())` over node 1, way 1, relation 1 and node 2 to be `1;1;2`,
  and the generator writes it as `1;<offset+1>;<offset+2>`. `Evaluator_Set_Value`
  aggregates into a `std::set< std::string >` (`aggregators.cc:349-368`), so
  the three are distinct only when the offset is not 0. At the offset this
  corpus uses the C++ would print `1;2`, which is what this rewrite prints.
  The case is translated and left out.
- **`convert` 15 — the per-member evaluators.** `per_member`, `per_vertex`,
  `pos`, `role`, `mtype` and `ref` need the member-position context
  `evaluator.EvalContext` deliberately omits. No front-end reaches them.
- **`convert` 13 — element order.** Unchanged from Phase 16b: four relations
  come out in tile-index order in the C++ and by id here, so the derived ids
  differ while every trace is byte for byte the C++'s.

### Divergences from the C++, all of them in `xmlquery`

- **A parse error is a static error**, and its message is Go's `encoding/xml`
  text rather than expat's `XML_ErrorString`. The C++ has three
  construction-time channels (encoding, parse, static) and stops execution if
  any is not empty; `diagnostics.ErrorOutput` has one, and `ql` already folds
  its own parse errors into it. An encoding error and an encoding remark map
  the same way, onto a static error and a static remark.
- **Text that is not XML at all is refused, not run as QL.**
  `parse_and_validate` (`scripting_core.cc:148-153`) reads the first
  non-whitespace character and hands the whole text to the map-QL parser when
  it is not `<`. Here the two front doors are separate calls, so `xmlquery`
  records a static error of its own wording instead of quietly parsing
  something else.
- **The text around a child is carried but almost never read.** Both engines
  hand a child's leading text to its parent's `AddStatement`. In the C++
  nearly every parent then calls `assure_no_text` on it; no statement in this
  rewrite looks at the argument, because until now nothing could put text
  there — QL always passes `""`. `Base.AddFinalText` does check, so
  `<print>x</print>` is a static error here as it is there, but
  `<union>x<item/></union>` is one only there. The gap is in the statements,
  not in the parser, and the parser is what exposes it.
- **Only the front of the statement stack is executed.** The C++ executes
  every statement left on it (`osm3s_query.cc:253-255`). After `autocomplete`
  there is exactly one, unless a query supplies its own declaration and then
  several root elements — which is not a well-formed document, and which the
  ported stack rule turns into the C++'s own "cannot be subelement" static
  error anyway.

### Status of 17

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs 463 comparisons against C++ output, up from 330. Coverage: `xmlquery`
96.7%, `engine` 100%, `ql` 96.7%, `statements/print` unchanged.

**What the closing "what it cannot" list of Phase 12 no longer contains:**
nothing — this phase adds a front-end rather than a statement. What it still
holds, unchanged: `timeline`/`compare` (version history), `local`
(localization layer), `(area:<ref>)` (by-id area database), `(pivot)` as a
filter, `changed`'s bare/`auto` form, the per-*member* evaluators
(`per_member`, `per_vertex`, `pos`, `role`, `mtype`, `ref`), `for`'s group key
as `.into.val`, `uid()`/`changeset()`, and JSON and CSV output. To it this
phase adds one more: **`set-prop keytype="generic"` does not aggregate**, which
is the whole of what the four `generic-key` cases want.

## Phase 18 — the last two evaluator gaps — done (2026-08-14)

`evaluator/permember.go`, `evaluator/ql_permember.go`, `eval-generic` in
`evaluator/evaluator.go`, and a rewritten generic mode in
`statements/setprop`. 5 new cases (`make` 87-90, `convert` 15), 468
comparisons in `engine` altogether.

These two were the only cases left in the whole C++ suite that this rewrite
could not answer because it lacked a *capability*, rather than because of a
spelling the QL tokenizer refuses or a documented simplification. Both are now
ported.

### Gap 1: eval-generic, and what a generic set-prop really is

`keytype="generic"` was a from-scratch design here, written in Phase 10e-1 when
there was no evaluator to speak of: it copied one element's tags directly
inside `set-prop`'s own `Apply`. That gives the right answer for `convert`,
where the value of a key *is* the source element's own tag, and the wrong one
for `make`, which has no source element and takes its keys from a whole set.

The C++ shape is two tasks, and the port is now both. With a `from`, it is
`Set_Prop_Generic_Task` (set_prop.cc:283-311, 428-449): the keys are every key
of any element of that named set, less the ones a sibling tag-mode set-prop
claimed. Without one it is the generic branch of `Set_Prop_Plain_Task::process`
(set_prop.cc:341-361): the keys are the current element's own. In both, the
*value* of each key is the attached evaluator, evaluated once with that key in
scope — and `Evaluator_Generic` (`::`, tag_value.h:406-440) is the evaluator
that reads it back.

The key travels as a new `Key` field on `EvalContext` rather than as a second
parameter of `EvalString`, because in the C++ it reaches every leaf of the
expression: `eval(data, key)` carries it through every operator to whatever
reads it. A field reproduces that; a parameter would have to be threaded by
hand through every operator, which is the same work with more places to forget
it.

This retires a documented divergence rather than adding one: `make` 87-90
("generic-key") now pass, and `convert`'s generic cases still do.

### Gap 2: the per-member evaluators

per_member.h/.cc's seven: `per_member` and `per_vertex`, which run their one
child once per member (per vertex) and join the answers with ";", and `pos`,
`mtype`, `ref`, `role` and `angle`, which each say something about the member
the enclosing aggregator is on.

The design question was where the member position lives, and the C++ answers
it in a way worth copying exactly. The position is a third parameter of
`Eval_Task::eval`, in four overloads that have a **default**:
`{ return eval(data, key); }` (evaluator.h:250-257). A task that does not
declare them drops the position silently. That default is the whole design —
it is why `per_member(pos())` answers per member and `per_member(number(pos()))`
answers "" per member, because `number()` has no position overload to pass one
through.

So the position is *not* a field of `EvalContext` the way the iterated key is.
It is `MemberEvaluator`, an optional interface beside `Evaluator`, exactly as
Phase 16b made `GeometryEvaluator` — and `EvalAt` is the one place that type-
asserts and falls back to `EvalString`, which is the C++'s default written
once. Four C++ headers declare the overloads, and the port covers the same
ground with three types: `MemberFunction` (the five member functions),
`PairOperator` and `Ternary` (binary_operators.h:119-122,
ternary_operator.h:75-78), and `PrefixOperator`, which is what unary_functions.h's
two tasks cover — both prefix operators, all six string endomorphisms and the
whole `lrs_*` family, since every one of those derives from
`Evaluator_Unary_Function` or `Evaluator_Binary_Function`.

**The cost, stated plainly: forgetting to implement `MemberEvaluator` on an
evaluator that should forward the position is a silent wrong answer, not a
compile error.** That is the C++'s own failure mode — forgetting to declare
the four overloads there does the same — so the port inherits the original's
weakness rather than inventing a new one.

That cost was paid immediately, and the review caught it. The first draft left
`PrefixOperator` out, on the reading that unary_functions.h declares no
position overloads. It declares them and forwards through them
(unary_functions.cc:106-127), so `per_member(number(pos()))` answered
"NaN;NaN" here where the C++ answers "1;2" — and a test had been written to
assert the wrong answer. Both are fixed, and the test now says which C++ lines
it is pinning.

Two things this rewrite's data model makes simpler, both recorded in the file:
`role()` needs no role-id map, because a `datatypes.RelationMember` carries the
role string where the C++ carries an id into a `map< uint32, string >`; and
`mtype()` needs no `member_type_name` for the same reason.

### What remains untranslated in the whole C++ suite

Three cases, none of them a missing capability. `convert` 13 wants the element
order of a tile index, which this rewrite does not have (Phase 1). `make` 76's
expected file is only correct at a non-zero node-id offset — at offset 0 the
C++ itself would print what this rewrite prints. And `convert` 15's sibling
cases that need attic data need version history (Phase 7).

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs 468 comparisons against C++ output: 21 whole documents run twice, and 426
payloads.

## Phase 19 — the area subsystem, and the implicit-area corpus — done (2026-08-14)

`geo/tilewise.go`, `geomstore/implicitarea.go`, `statements/areaquery`,
`statements/coordquery`, `statements/pivot`, `statements/query`,
`engine/area_test.go`, `engine/unittests_makearea_test.go`.

### Where an area lives, and why that was the decision

**An area is a closed way of the element store.** No area seam was added beside
`store.Transaction`, and `resource.Manager` reaches nothing new.

That is not a shortcut around the C++; it is the C++'s own second answer. Its
area database (`AREAS`, `AREA_BLOCKS`, `AREA_TAGS_LOCAL`/`GLOBAL`, reached
through `rman.get_area_transaction()`) is *derived* data that the area updater
writes from ways and relations. A query against a database whose area files
were never written still answers area questions, out of the closed ways of the
element database, and the suite's own name for that is "implicit areas". The
corpus this phase adds is exactly that configuration:
`src/test-bin/run_unittests_implicit_areas.sh:99-100` creates the two area
files empty (`touch area_tags_local.bin`, `touch area_blocks.bin`), never runs
the updater, and then expects 34 whole documents full of answers.

The corpus decided it. Every one of its 34 cases is answered by one of four C++
lines that never touch the area transaction:

- `area_query.cc:131` and `:189` build a `Tilewise_Const_Area_Iterator` out of
  `input->ways` — the closed ways of the input set are the polygons;
- `coord_query.cc:343` reads the closed ways of the element database with a
  `Closedness_Predicate` and asks the same iterator which of them cover the
  point;
- `query.cc:74` makes `type="area"` mean `QUERY_AREA | QUERY_WAY |
  QUERY_CLOSED_WAY`, so `area[foo=bar]` is a way query with a closedness
  filter;
- `pivot.cc:229` and `:317` union the input set's own ways into the result, so
  a closed way used as an area pivots back to itself.

Building an area seam would have bought only the fourth index the C++ has and
this rewrite still lacks: the by-id one. See "What this does not retire".

### The port: `geo/tilewise.go`

A bit-for-bit port of `data/tilewise_geometry.h`, the one header with no `.cc`
file. `geo/areablock.go` (Phase 15) was no help beyond its integer primitives:
it holds the *other* polygon machinery, the one that reads prepared
`Area_Block` rows on a 0x100000-wide tile grid. This one cuts a way into
0x10000-wide tiles at query time. Both were needed and both are now in `geo`.

What is ported, with the C++ line numbers in the file: `Segment` (149-185),
`touched_index` (117-146), `make_entries` (188-215),
`calculate_auxiliary_points` (218-330), `calculate_south_north_sequence`
(333-371), `eastern_sw_is_inside` (631-648), `northern_sw_is_inside`
(651-662), `rel_pos_ilat_ilon` (665-810), `rel_position(idx, segment, block)`
(813-880), `Tilewise_Const_Area_Iterator` and `Tilewise_Way_Iterator`, plus
`Great_Circle` (core/geometry.h:603-658), which
`calculate_auxiliary_points` needs and nothing in this rewrite had.

The algorithm is a crossing count along an L-shaped path from the tile's
south-west corner — east along the tile's southern edge to the point's
longitude, then north to the point — with the parity at that corner carried in
from the tile to the west (`sw_is_inside`). That is why the tiles must be
walked in ascending index order, and why a tile holding no segment at all can
still report "inside".

**Three divergences, all in the file's doc comment.** (1) The C++ classes are
streaming iterators whose `refill()` reads only as many ways as the current
tile needs; `TileIndex` builds every tile up front, because nothing in this
rewrite streams and `refill`'s own contract is that every way touching a tile
is loaded before that tile is answered. (2) `set_limits`
(tilewise_geometry.h:438-442), the latitude band `coord_query.cc:349` and
`:372` install, is not ported: it suppresses propagation outside the band of
the points being asked about, and propagation only writes east (same row) or
north (only from the column west of -180 degrees, which the guard lets
through). It changes how much work happens, not what any point in the band is
told. (3) Blocks inside one tile are ordered by the caller's reference number
rather than by the address of a `Way_Skeleton` (`Full_Way_Ref::operator<`);
the order is not observable, because every caller either takes the first
"inside" answer or asks each block separately.

`geomstore/implicitarea.go` is the bridge: `Areas` is
`Tilewise_Const_Area_Iterator::refill` (closed ways only, then propagate),
`Ways` is `Tilewise_Way_Iterator::refill` (every way, no propagation).

### What each statement gained

- **`statements/areaquery`** now filters against the closed ways of its input
  set. The invented `areas` attribute is gone: it named the same thing the
  C++'s own `from` names, so it *became* `from`, and the criterion maker now
  emits the C++'s own three attributes. `ref` is accepted and validated with
  area_query.cc:447-453's own message, turns the implicit path off
  (`areas_from_input`, area_query.h:82), and then finds nothing. Nodes are
  tested with the border counted as inside; ways with
  `Tilewise_Const_Area_Iterator::rel_position`; relations by their member
  nodes and member ways with the border counted as outside
  (`filter_relations_expensive`). The node filter moved from `FilterCheap` to
  `FilterExpensive`, where `Area_Constraint` has it — its cheap half is range
  prefiltering only.
- **`statements/coordquery`** answers with the closed ways of the store that
  cover the point, border counted as covered (`move_covering_ways`). Its
  constructor is now a faithful port of coord_query.cc:42-83, which replaced
  three invented static-error texts and an invented "exactly one of lat/lon or
  from" rule: the C++ validates lat and lon only once either was given, and a
  lat still equal to 100.0 means "read the input set". The invented `areas`
  attribute stays, now defaulting to empty, so that an area `make-area` built
  is still reachable; QL's `is_in` never sets it.
- **`statements/pivot`** gained `Pivot_Constraint` (`get_data` and `filter`,
  pivot.cc:146-288) and the `indexed_set_union(into.ways, input_set->ways)`
  line its `execute` was missing.
- **`statements/query`** stopped masking `Way | ClosedWay` out of
  `type="area"` and gained the closed-way filter
  (`filter_elems_for_closed_ways`, collect_members.h:864-877).

### What of Phase 6 this retires, one by one

Retired:

- **"no true segment/polygon intersection for way membership"** in
  `area-query` and `coord-query` — both now use the C++'s own tile machinery,
  which is stricter than the segment test Phases 13b/13c gave `around` and
  `bbox-query`.
- **"relations are not geometry-filtered at all"** in `area-query` — ported.
- **`type="area"` in `query` gives no results** — it now gives closed ways,
  which is the whole of what the C++ gives with no area database prepared.
- **`pivot` works as a statement but not as a filter** — the constraint is in,
  and its four corpus cases pass.
- **the invented `areas` attribute of `area-query`** — it is the C++'s `from`.

### What this does not retire, and why

- **`(area:<ref>)` cannot resolve a reference**, and **`id-query type="area"`
  gives no results.** Both need the by-id `AREAS` index, which only a
  *prepared* area database has. A closed way has no area id. The C++ finds
  nothing for either in this same configuration, so the two agree here — what
  is missing is the prepared database, not a code path.
- **`make-area` still publishes a `datatypes.Area` into a named set** rather
  than committing to a database through an `Area_Updater`. Nothing in the
  corpus asks otherwise, and `datatypes.Area` with its `Rings` remains the
  stand-in for an `AREA_BLOCKS` lookup in `area-query`'s input-areas source
  and in `coord-query`'s invented `areas` attribute.
- **The tile index**, as everywhere. `get_ranges`, `calc_parents` and the
  range prefilters drop candidates before the exact test; every scan here is
  still a full scan. Same answers, more work.

### The two corpora

**`engine/area_test.go` — 34 whole documents, all passing.**
`testdata/area/` is the C++ suite's own `input/area/init.osm` (uncompressed,
64 KB — small enough to read), its 34 `.ql` files and its 34 `.out` expected
documents, all verbatim. The driver normalizes the generator string out of
each document with a `sed`; this rewrite's `output.XML` already writes the bare
name, so nothing is normalized on either side — confirmed, not assumed. The
corpus is deliberately a stress test of the border cases: `way_311` through
`way_324` are triangles with an edge a few units either side of a
tile-boundary point, `way_204`/`way_205` and `is_in_204_205` cross the
antimeridian, and `is_in(51.2501,180.0)` probes the date line itself. All 34
passed with no adjustment to any expected file.

**`engine/unittests_makearea_test.go` — 1 of `make_area.test.cc`'s 5 cases.**
The dataset is a second standalone generator,
`osm-backend/generate_test_file_areas.cc` (checked in gzipped, 21 KB against
219 KB). Four cases are not comparisons this rewrite can make, and the file
says so:

- `create` (make_area.test.cc:112-153) writes areas into the area database
  through an `Area_Updater` and prints nothing.
- 1, 2 and 3 print a grid of area counts that the driver's own `evaluate_grid`
  (:41-89) formats, interleaved with `<area>` dumps out of the `AREAS` index.
  Both halves need what `create` prepared, and the count grid is the test
  binary's output format rather than the engine's, so there would be no engine
  answer to compare even with an area database.
- 4 (`<area-query ref="2400000121"/><print/>`, :195-207) is here. Area
  2400000121 is way 121 pivoted, so the polygon is way 121's own geometry;
  the translation `way(121); node(area); out;` reaches the same polygon by the
  implicit route instead of by id. The expected file is
  `./gentest_areas 40 result`, the generator's own answer with no engine
  involved, so the comparison still says whether the tile machinery agrees
  about which 381 nodes are inside a twelve-corner staircase. It does, and it
  did on the first run.

### What the corpus caught in existing code

Nothing, which is worth saying plainly: every one of the 468 comparisons that
passed before this phase still passes, and no case of either new corpus needed
an expected file adjusted. The four Phase 6 gaps the corpus exposed were all
gaps of absence — code that was never written — rather than code that was
written wrong.

### Status

`gofmt` / `go build ./...` / `go vet ./...` / `go test ./...` clean. `engine`
runs 503 comparisons against C++ output: 21 whole documents run twice (42), the
34 whole documents of the implicit-area corpus, and 427 payloads.

## The real-data slice — `cmd/overpass` — done (2026-08-26)

`cmd/overpass/main.go`, the repository's only `main` package. It is not a
phase: no library code changed, and no test's answer moved. It exists so that
a query can run over an extract of the live planet instead of over a checked-in
fixture.

The pipeline is one line. `curl` the map call of a public instance into a
file (or into stdin), and give the query as the argument:

```sh
curl -o area.osm 'https://overpass.kumi.systems/api/map?bbox=13.40,52.515,13.41,52.52'
overpass -data area.osm 'node[amenity=cafe]; out;'
```

The command is flag parsing, `store.LoadOSMXML` and `engine.RunQL`. It is the
analogue of `dispatch/osm3s_query.cc`'s `main` with the whole database,
dispatcher and CGI half absent, and it adds no behavior of its own on purpose:
a difference between its document and a live instance's document is then a
difference in the engine and nowhere else.

Two small decisions are worth recording. The `<meta osm_base>` stamp defaults
to the one the extract itself carries, read with a `bufio.Reader.Peek` over the
head of the stream before `LoadOSMXML` (which ignores the element) sees it —
an extract a live instance served knows the stamp of the database it came from,
and reusing it is what makes the two documents comparable. And a static error
is reported on stderr with exit status 2, because the contract is that nothing
executed, and an empty document otherwise reads as "no element matched".

### What the first real query found

A `[bbox:...]` settings header is parsed and then silently ignored, so a query
that carries one answers over the whole extract and prints no top-level
`<bounds>`. That is the global-bbox-injection seam `statements/query` and
`ql/parser.go:257` already record as missing; what is new is knowing its
failure mode is a wrong answer rather than an error, which matters now that
the extract and the bbox are no longer the same region by construction.

Against a live instance, `node[amenity=cafe]` over one Berlin block agreed
element for element and tag for tag, with two lines of difference: the
`<bounds>` above, and one tag whose value had changed between the mirror the
extract came from and the instance answering live.

### The costs, which decide the size of the box

Every statement scans the whole extract and `MemTransaction` holds it all in
memory, because there is no tile index (Phase 1). Both grow with the extract
and not with the answer. 8,500 nodes load in 0.2 s and query in 1 ms; a few
hundred thousand elements are comfortable; ten million will not fit. The next
step, when the extract size is what hurts, is a second implementation of
`store.Transaction` — the seam exists for exactly this, and no statement
changes when it is replaced.

Real data also reaches three documented absences quickly: `uid` and
`changeset` are dropped by the loader, so `out meta` differs from a live
answer on those two attributes; there is no version history, so `newer` and
`changed` differ; and with no prepared area database the common
`area[name="…"]` idiom finds nothing, though closed ways still work as
implicit areas.

## The storage seam — `Selection`, `iter.Seq`, and the conformance suite — done (2026-08-27)

Not a phase either: no statement's answer moved, and all 554 `engine` cases
pass unchanged. It is the preparation for a second `store.Transaction`, which
`cmd/overpass` made urgent — every statement scans the whole extract and
`MemTransaction` holds it all in memory, so both costs grow with the extract
and not with the answer.

### What changed in the interface

`AllNodes()`, `AllWays()` and `AllRelations()` are gone. In their place:

```go
Nodes(sel Selection) iter.Seq[datatypes.NodeSkeleton]
Ways(sel Selection) iter.Seq[datatypes.WaySkeleton]
Relations(sel Selection) iter.Seq[datatypes.RelationSkeleton]
```

Three things follow from that one change.

**A scan no longer materializes.** `AllNodes` built a slice of the whole
store on every call, so `cmd/overpass` held the extract twice for a moment
and a file-backed backend could not have honored the method at all. The two
call sites that genuinely want a slice (`query.fullScan`, `coordquery`, which
indexes its candidates by position) say `slices.Collect` and are explicit
about it. The rest — `around`, `bboxquery`, `polygonquery`, `areaquery`,
`changed`, `user`, `recurse` — became `for n := range txn.Nodes(store.All())`
and now stop the scan when they break out of it.

**A caller can say what it wants.** `Selection` carries an id list and a
bounding box, and its zero value is "everything". The load-bearing rule is
written into the package doc: *a backend may return more than a Selection
asks for, but never less*. That is what lets `MemTransaction` ignore
`Selection.Bbox` entirely and stay correct, and what let `bbox-query` fill
one in today (`selection()`, the stand-in for `get_ranges_32`,
`bbox_query.cc:211-217`) with no test's answer moving.

**Order is now a contract.** A scan yields ascending id order. Before this,
`AllNodes` returned Go map order, so every statement that keeps first-match
order was silently run-to-run unstable — `print` sorts, which hid it. The
C++ delivers in (index, id) order for free from its block layout;
`MemTransaction` sorts its key list once per load and caches it, and each
`Put` drops the cache.

### What was deliberately left out: `Ranges< Index >`

The C++'s `template_db/ranges.h` is a sorted list of tile-index intervals,
and it is the argument its range iterator takes. It is tempting to put it in
`Selection`, and wrong: `Ranges` is the *encoded* form of a spatial
restriction and `Bbox` is the semantic one, so carrying both puts the same
fact in two places and only a quadtile backend can read one of them.

The encoding belongs to the backend. `core/index_computations.h:1074`
(`calc_ranges`) and `:1022` (`calc_parents`) are where the C++ does it; only
four statements ever feed it (`bbox-query`, `around`, `polygon-query`,
`area-query`, via `Statement::get_ranges`, which defaults to
`Ranges::global()`); and `query.cc:1074-1095` is the only consumer, which
intersects what each attached constraint gives, per element type. In Go that
intersection becomes a bbox intersection in `query`, and the backend encodes
the result once. The `store` package doc records this, with those line
numbers.

The one thing it gives up is `around`'s shape: a union of disks is not a
rectangle, and the C++ reads less than a bounding box would. That is a cost
of reading too much, not a wrong answer, and it is recoverable by widening
`Bbox *geometry.Bbox` to a small region interface later.

### The conformance suite — `store/storetest`

A package, not a `_test.go` file, because a backend lives in its own package
and must import it. `storetest.Run(t, loader)` is one table of assertions
that any `Transaction` must satisfy; `store/conformance_test.go` runs it
against `MemTransaction`, and a second backend adds a file just like it.

It exists for localization. Without it the only check on a new backend is the
554 `engine` cases, which say "the document differs" and never say which of
the six methods is wrong. It pins nine things, of which four are the ones
likely to break first: a by-id miss is `ok=false` and not an error (including
the id of an element of *another type*, which catches a backend that keys one
bucket by id alone); a scan is ascending; `Selection.IDs` yields every named
and present element, tolerating an absent id, a repeat and an unsorted list;
and a `Selection.Bbox` scan loses nothing a full scan returns, which is the
failure mode — silently dropping an element at a tile border — that would
otherwise show up as three mysterious diffs in the engine corpus.

It also pins two things the current implementation could not have failed but
a file-backed one can: a scan is repeatable, and two scans may be live at
once (`query` runs one per element type, `recurse` nests one inside another).

### The intended backend: bbolt

Recorded here so the next step is not re-argued. The workload is unusual —
**the store is written once and then only read** — which removes most of what
a general database is for.

Four access patterns, from the call sites: point lookup by id (hottest —
`geomstore` does one per node reference of every way it draws); ordered scan
of one type; tile-restricted scan, once `Selection.Bbox` is honored; and
reverse membership (`recurse.parentWays`, `parentRelations`), which is a full
scan today and which no storage *format* fixes — only a built index does.

The candidates weighed were gob+gzip, BadgerDB, SQLite, Parquet/Avro on S3,
and bbolt.

- **gob+gzip** is a snapshot format, not a backend: neither seekable nor
  random-access, so it can only rebuild `MemTransaction`. Worth having anyway
  as a load-time cache and a fixture format, since parsing OSM XML dominates
  `cmd/overpass`'s startup.
- **BadgerDB** has the right data model (sorted keys, range iterators) and
  the wrong write model: an LSM pays compaction, write amplification and a
  value log for a workload that writes once.
- **SQLite** (`modernc.org/sqlite`, pure Go) is the pragmatic choice, and its
  real advantages are the reverse-membership index for free (`CREATE INDEX`
  on `way_nodes(node_id)`), an optimizer, and being inspectable when an
  answer is wrong. Its cost is per-row `Scan` through `database/sql` in the
  innermost loop, which is exactly `geomstore`'s hot path.
- **Parquet/Avro on S3** matches write-once perfectly and matches the C++'s
  compressed blocks closely (row groups ≈ blocks, column chunks ≈ the
  per-file split of `NODES` and `NODE_TAGS_LOCAL`), and is useless for the
  point lookup — tens of milliseconds per node reference. It serves a
  different goal: a remote planet-sized corpus, not a bigger local extract.
- **bbolt** is a memory-mapped copy-on-write B+tree. Bulk load in one write
  transaction with `FillPercent = 1.0` and ascending keys; reads are a tree
  descent into a page the kernel already holds, with no row decode; a read
  transaction *is* a snapshot, which is `Nonsynced_Transaction` plus the
  dispatcher's copy-on-write read token in one call; and a cursor `Seek` over
  big-endian keys is the C++'s range iterator, spelled in Go. One module, one
  transitive import.

**bbolt is the choice**, because it is the honest analogue of `template_db`
and because the per-node-reference lookup is the hot path of every `out geom`.
The schema follows the C++'s own file list: buckets `nodes`, `ways`,
`relations` keyed by 8-byte big-endian id; `nodes_by_tile` &c. keyed
`tile(4)‖id(8)`; plus two buckets with no C++ analogue, `way_by_node`
(`node id‖way id`) and `rel_by_member` (`type(1)‖ref(8)‖rel id(8)`), which
turn `recurse`'s parent lookups from a full scan into a prefix seek.

Its three costs are named now so they are not a surprise. You write the
codec, by hand, about 300 lines — which is what the C++ does too. A value
from bbolt is only valid inside its transaction and our skeletons outlive
every call, so **every decode must copy**, and getting that wrong gives
silent corruption rather than a panic. And it forces the `Open`/`Begin`/
`Close` lifecycle that `store.Transaction` does not have yet — probably
`engine.RunQL` owning one transaction for the length of one query, which is
right anyway.

### The remaining steps

1. `store.Save`/`store.Load`, a gob snapshot beside `LoadOSMXML`, to cut
   `cmd/overpass`'s startup and to pin the encoding of the data model before
   anything harder depends on it.
2. Fill `Selection` in at the remaining spatial filters and the id paths.
   Still no behavior change, which is what the engine corpus proves.
3. `store/boltstore`, with the reverse-membership buckets from the start.
   Its acceptance test is `storetest.Run` plus the whole `engine` corpus,
   unchanged.
4. Parquet, only when the goal changes from "a bigger extract" to "a remote
   corpus".

The dependency rule for step 3: the bbolt import goes in `store/boltstore`
alone, so `go build ./...` of the engine proper stays dependency-free and the
repository still has no `go.sum` for anything the engine itself needs.

## The storage seam, steps 1-3 — snapshot, `Selection`, `store/boltstore` — done (2026-08-28)

The three remaining steps of the entry above, carried out. No statement's
answer moved: all 554 `engine` cases pass unchanged, and 536 of them now run
a second time against the new backend as well.

### Step 1 — `store.Save`/`store.Load`

A gzip-compressed gob stream beside `LoadOSMXML` (`store/snapshot.go`): a
header (magic, version, the three counts, the `osm_base` stamp) and then one
gob value per element. The wire types are *not* the `datatypes` structs but a
separate declaration, so that adding a field to a skeleton is a decision
about the file format rather than a silent change of it, and a tag list is a
sorted flat slice because a map has no order.

`Load` sniffs the gzip magic, so an uncompressed snapshot loads too, and it
checks the header counts, because a truncated file is the failure this format
is most likely to meet and would otherwise load as a smaller extract and give
a wrong answer quietly. `store/conformance_test.go` runs `storetest.Run` a
second time over a store that came back from a round trip — a snapshot is not
a backend, so that suite cannot fail on its own; it fails when the format
loses something.

`cmd/overpass` gained `-save`, and the query became optional with it.

### Step 2 — filling `Selection` in

`store.WithinBbox(south, west, north, east)` is now the only sanctioned way
to build a `Selection.Bbox`, and it holds the whole refusal rule in one
place: NaN or an infinity, an empty box, a box across the antimeridian or one
whose longitude left the valid range all give `All()`. Latitude is clamped
rather than refused, because that is what an expansion near a pole produces
and clamping only widens. The direction is the load-bearing part — reading
too much is always correct, and a hint that is wrong loses elements silently.

Filled in at `around` (the radius expansion, with cos-latitude scaling capped
at 89.9°), `polygon-query` (`geo.BoundsOf` of its edges) and `area-query`
(the bounding box of every coordinate its areas are built from, the Go
stand-in for `get_ranges`, `area_query.cc:503-535`), beside `bbox-query`,
which had it already.

The id paths went through `store.NodesByIDs`/`WaysByIDs`/`RelationsByIDs`,
which are one id-restricted scan rather than one lookup per id — the discrete
range read the C++ does — and which re-check the ids, because a backend may
return more than a `Selection` asks for and a caller that forgets publishes
elements the query never asked for. `id-query`, `query.fetchByIDs`, `pivot`
and `recurse`'s three accumulator helpers now use them.

The remaining `store.All()` call sites are genuine full scans: `changed`,
`user`, `query.fullScan` and `coordquery`.

### Step 3 — `store/boltstore`

647 lines of backend, 351 of codec, both with the C++'s own file list as the
schema: buckets `nodes`, `ways`, `relations` keyed by 8-byte big-endian id
(so bbolt's byte order over keys *is* numeric order over ids, which is what
makes a bucket scan satisfy the ascending-id contract without sorting),
`nodes_by_cell`, and the two reverse-membership buckets `way_by_node` and
`rel_by_member` that PLAN.md asked for from the start.

The lifecycle `store.Transaction` does not have lives on two new types:
`DB` (`Create`, `Open`, `Read`, `View`, `Close`) and `Tx`, which is the
`store.Transaction`. One read transaction for the length of one query is the
intended shape, and it is what `cmd/overpass -data <db>` does.

**The must-copy rule bit twice, and only one of the two was the one PLAN.md
named.** The read side is handled structurally rather than by care: the
decoder never returns a sub-slice of its input, only numbers and strings
built by conversion, and there is no `unsafe` anywhere in the package — so
the rule is checkable by reading the imports. The write side was the surprise.
bbolt does not copy what `Put` is given either, so the scratch buffer an
earlier draft reused across elements wrote the last element's bytes under
every key. It failed loudly here only because the conformance suite and the
round-trip test were written first; against the engine corpus alone it would
have looked like nonsense coordinates. `writeAll` now allocates per element
and says why.

Two things are new beside the six interface methods:

- **`store.ParentIndex`**, an optional interface: `WaysByNode` and
  `RelationsByMember`. It is separate from `Transaction` because it is the
  one capability no storage *format* gives — only an index built at load time
  does. `store.WaysByNode`/`RelationsByMember` are the type assertion written
  once, with the full scan as the fallback, and `recurse.parentWays` and
  `parentRelations` call them. The role test and the position test stay in
  `recurse`: they are not part of the index, and a backend may deliver more.
- **`Tx.Err`**, because a corrupt value has nowhere to go. `store.Transaction`
  has no error anywhere in it, by design — a missing element is ordinary — so
  a value that does not decode is dropped as a deleted one would be, and the
  fault is kept for a caller that asks. `cmd/overpass` asks.

`nodes_by_cell` is deliberately *not* the C++'s quadtile: a 0.1-degree grid,
read whole at the border. The quadtile machinery is in `geo/areablock.go`
already, but it encodes a *polygon's* tiles, and using it here would put the
border arithmetic of the answer in two places. The cost is read amplification
within about 11 km of the border; the alternative risks losing an element
silently, which is what the whole seam is arranged against.

`Selection.Bbox` is not answered for ways or relations: a way's coordinates
are its nodes', so a way index would be the C++'s parent-tile computation,
which this rewrite does not have.

### The acceptance test, both halves

`store/boltstore/boltstore_test.go` runs `storetest.Run` plus 25 cases of its
own for what the interface cannot see: the round trip field by field
(including a closed way's repeated ref, a negative timestamp, and exact
coordinates — every lossy encoding moves an answer somewhere), the
Create/Open/Read lifecycle, the cell index at the poles and the antimeridian,
and the parent index checked twice — against what it should find, and against
what a full scan of the same data finds.

`engine/boltstore_test.go` is the other half: 536 cases, every one of the
three corpora run again with the data in a bbolt file and nothing else
changed. Not one expected file differs, which is the point — the backend is
not supposed to be visible from `engine` at all. The import is in a `_test.go`
file, so `go build ./...` of the engine proper is still dependency-free,
which is the dependency rule the entry above sets.

`cmd/overpass` gained `-index` beside `-save`, and `-data` now reads all
three forms. Over the C++ generator's 6400-node extract, startup goes from
14–27 ms to nothing measurable, and seventeen queries — spatial, recursive,
geometric, by id — give byte-identical documents from all three.

## The storage-seam follow-up — the index bail-out and five records — done (2026-08-29)

Six items out of the review of the two entries above. One is a performance
cliff; the rest are correctness of the *record* and not of the answer. No
expected file moved, and no statement gives a different answer.

**Item 1 — the cell index made a broad query slower than no index at all.**
`boltstore.nodesInBbox` returned an id per node for a wide box, and `byIDs`
then paid a root-to-leaf tree descent for each of them, where a scan is one
cursor walk that takes every element of a leaf page from the leaf it is
already on. Measured over 200 000 nodes in one file, walked to exhaustion:

| selection | elements | before | after |
|---|---|---|---|
| `All()` | 200 000 | 7.6 ms | 7.6 ms |
| bbox, the whole world | 200 000 | 58 ms | 12 ms |
| bbox, 20 by 20 degrees | 0 | 0.004 ms | 0.004 ms |

The crossover is near 30 percent of the store, so `nodesInBbox` now gives up
when the id list is more than a quarter of the node count — one quarter is on
the safe side of it — and `ok=false` means "read everything", which is always
permitted. What is left of the 12 ms is the walk of the cell index that the
bail-out then throws away.

The node count comes out of the `meta` bucket, written by `writeAll` and read
by `Open`, and *not* out of `Bucket.Stats()`, which walks the whole bucket and
would put back the cost this removes. The store is written once and then only
read, so the count cannot go stale. That is a format-version bump, 1 to 2, and
the bump is the point: an older database now fails at `Open` as itself.

The better fix is not taken: let the wide case walk the `nodes` bucket with a
cursor and skip the ids it does not want, instead of one seek per id. It gets
back the 4 ms the index walk still costs, but it is a second read path with
its own correctness argument and its own measurement, and the four-line
bail-out gets almost all of the win. It is work for whoever needs it.

`store/boltstore/selectivity_test.go` is the acceptance test, and it is the
package's only internal test, because the thing it pins is invisible through
`store.Transaction`: "the index gave up" and "the index answered" are the same
answer from outside, and only the cost is different. It asserts no absolute
time — that a whole-world box is not more than three times the cost of `All()`
over the same data, which fails at about eight times if the cliff comes back.

**Item 2 — `areaquery` computed a hint the filter path never read.**
`testerFor` built `tester.sel` for both of its callers, which is one
`geomstore.Polyline` per source way — one `NodeByID`, and therefore one tree
descent, per node reference — while `FilterExpensive` reads only the tiles and
the rings. `tester.sel` is now the method `tester.selection()`, which only
`Execute` calls, and the doc comment says which path builds it and which does
not. `TestFilterExpensiveReadsEachCoordinateOnce` counts the by-id node reads
through a counting `store.Transaction` and fails if the second read comes
back.

**Item 3 — `boltstore.Tx` promises one goroutine at a time.** `fail` writes
`t.err` with no synchronization from inside three iterators, and `Err` reads
it with none. A bbolt read transaction is itself safe for several goroutines,
so the silence read as though this type were too. The doc comment now says it,
and `engine/boltstore_test.go`'s shared fixture — the caller that depends on
it — says that no case there may call `t.Parallel` while it shares one `Tx`.
No mutex: no caller needs one, and the promise is what was missing.

**Item 4 — `Create` still syncs, because turning it off changed nothing.**
`bbolt.Options{NoSync: true}` with one `tx.DB().Sync()` at the end, measured
over a 200 000-node store, three runs each: 421-479 ms with syncing, 459-672
ms without. The difference is under the noise, so the change was not made.
The cost of a bulk load here is the tree build and not the fsync.

**Item 5 — three comments.** `around.selection`'s doc comment said the box is
expanded "the same way `expandedBBoxContains` expands one", which is wrong and
which a reader who stopped there would believe: the two scale the longitude at
opposite latitudes of the box, and that is what makes the hint at least as
wide as the filter. `store.WithinBbox` said it is "the only way this
repository builds one", which `store/storetest` contradicts; both comments now
name each other, and the code stays as it is, because a conformance suite has
to hand a backend a box the constructor would have refused. `boltstore.Open`
says why it checks the three element buckets and not the three index buckets.

**Item 6 — `pivot`'s order change is written down.** `collectPivots` on
`store.WaysByIDs`/`RelationsByIDs` gives ascending id order where before it
followed the iteration of `base.Areas`, a Go map and therefore a different
order on every run. The answer does not move, because `print` sorts by id.
`recurse.fetchWays` already carried this note; `pivot.collectPivots` has it
now. The other two call sites that moved, `idquery.Execute` and
`query.fetchByIDs`, already say that their id lists were sorted before they
arrived, so no order changed there.

## The streaming writer — `store.Sink` and `boltstore.Writer` — done (2026-08-29)

Ticket 011 of `.wayfinder/map-010-nz-ingest.md`, "A store can be written one
element at a time". A store could be built one way only: `boltstore.Create`
over a `store.Transaction`, and the only `Transaction` a loader can build is
`MemTransaction`, which holds every element in memory. For a country-sized
extract that is about 12 GB before one byte is written. The whole point of
this entry is to remove the source from memory, and nothing else: no expected
file moved, and no statement gives a different answer.

**`store.Sink` names a seam which was already there.** Three methods —
`PutNode`, `PutWay`, `PutRelation` — which `MemTransaction` has had since the
first phase and which both readers of the package already called. It is the
write counterpart of `store.Transaction`, so a reader writes into memory or
into a database with no special case. The name is `Sink` and not `Writer`
because `io.Writer` is already in scope.

**A `Put` reports nothing, and the first fault is reported at `Close`.** The
precedent is `boltstore.Tx`, which keeps a decode fault and reports it at
`Err`, for the same reason: the interface has nowhere to put an error, and a
reader which checked one per element would make three checks per element for
a fault which is the same fault every time. After the first fault the writer
puts nothing more.

**Ascending order is a hint and not a requirement.** This is the rule of
`store.Selection` from the other side: with a `Selection`, "read too much" is
always correct; here, "insert out of order" is always correct. Only the size
of the file and the time of the write depend on the order, because
`FillPercent = 1.0` only fills a page when the keys ascend *across* batches.
An OSM file carries `Sort.Type_then_ID` and does ascend; a fixture written by
hand in a test may not, and must not be an error.

**Each of the two rules is tested alone**, which is why the doc comment
states them in two sentences. `TestOrderIsAHintAndNotARequirement` writes the
same elements sorted and shuffled and compares the two databases element for
element and tag for tag; `TestOrderIsAHintForTheIndexesToo` does it through
the three index buckets, which are the ones the order of the source
scatters. `TestAWriteFaultIsReportedAtClose` is internal, and has to be: every
key this package writes is 8 to 17 bytes and every value is an encoded
element, so no fault of bbolt's `Put` is reachable from outside. The faults
which are real — a full disk, a read-only file system, an I/O error — are
faults of a commit, so the test reaches the same path by ending the writer's
own transaction under it.

**Three call sites kept their signatures**, so no existing test call site
changed. `Create` is a `Writer` filled from a source already in memory, which
is what every test in this repository has. `LoadOSMXML` is the new
`ReadOSMXML` into a `MemTransaction`, and `store.Load` is the new
`ReadSnapshot` into one. The streaming form of each is what a caller which
cannot hold its extract uses.

**The corpus runs a third time.** `engine/writer_test.go` is
`engine/boltstore_test.go` with one thing changed, and the one thing is the
point: the fixture goes from the gzipped XML file into `store.ReadOSMXML`,
one element at a time, into a `boltstore.Writer`, and no `MemTransaction`
exists anywhere in the chain. All 503 cases and the implicit-area corpus give
the same documents the C++ engine gave. The per-driver list which both files
walk is now `unitDrivers()` in `engine/unittests_test.go`, so that the two
backends cannot drift apart by holding two copies of it.

### What the review of this work found

**`recBuf.add` accepted a record of the wrong size, and corrupted the buffer
silently.** A flat buffer of fixed-size records has no delimiters, so a short
record moves the boundary of every record after it, and each one then reads
as the bytes of two different keys — a whole index of wrong keys, which
answers a query with the wrong elements and reports nothing. `add` now panics,
which is right because the three callers all hand it a fixed-size array and a
wrong size is therefore a programming error and never input.
`writer.go`'s comment claimed that "writeIndex checks that they do", which was
not true of any code; it now names the check which exists.

**A second `Close` worded the same fault differently.** The first wrapped it
with the file name and the second returned it bare, so a caller which logs
the error of every `Close` saw two sentences for one fault. Both are wrapped
now, and the test compares the two strings.

## The writer at scale, and the synthetic country — done (2026-08-30)

Tickets 012 and 013 of `.wayfinder/map-010-nz-ingest.md`. Ticket 012 makes the
streaming writer survive 180 million keys, and ticket 013 gives it a source of
that size which needs no download and no network. Neither changes one element
of any database: no expected file moved, and the 503 `engine` cases give the
same documents.

**The writer commits at a measured interval, and the interval is not a
caller's option.** `commitInterval = 500_000`, unexported. One bbolt write
transaction holds every dirty page until it commits, and the cost is
superlinear — 1 M keys 0.97 s and 0.24 GB, 8 M keys 16.4 s and 2.17 GB — so
New Zealand's 180 million keys across six buckets cannot be one transaction. A
smaller batch is faster *and* smaller: at 8 M keys throughout, every 500 k
costs 5.0 s and 0.19 GB against every 2 M at 8.9 s and 0.78 GB. It is not
exposed because a caller who raised it could put the cliff back.

**The three scattered indexes are buffered flat and sorted once.**
`nodes_by_cell`, `way_by_node` and `rel_by_member` are keyed by something
which is not an element id, so their keys arrive scattered however well the
source ascends. Measured over 8 M 16-byte keys, a scattered insert cost 14.5 s
and 1.01 GB of file against 4.0 s and 0.26 GB ascending, because it splits
pages and `FillPercent = 1.0` stops helping. The buffer is one `[]byte` seen
as fixed-size records (`recbuf.go`), not a slice of slices, which for 63
million rows would cost about 3 GB of slice header before one key byte. Each
buffer is freed as its index is written, so the peak is the sum: about 1.6 GB
for the country.

**`store/synth` is the country-sized source.** It fills a `store.Sink` one
element at a time and holds nothing, at the measured proportions of the
2026-08-27 New Zealand build — 55,977,205 nodes, 4,657,659 ways, 49,523
relations, 7.5 % of nodes tagged with 3.4 tags, a way with 13.6 references and
3.2 tags. `Country` is `Scaled` at the country's own node count and not a
second literal, so the 200,000-node baseline and the country come out of one
piece of code. Its doc comment carries the locality caveat, which decides how
every number from it is read: uniform-random ids and coordinates give *worse*
locality than real OSM data, where nearby elements were made at the same time
and have nearby ids, so a good number here is a lower bound on the real thing
and a bad one is not automatically a real failure.

**`membersPerRelation = 10` is invented, and it is load-bearing.** The
extract's relation membership was not counted. The constant is what sizes
`rel_by_member`, and `boltstore.Writer`'s documented ceiling quotes "about
0.5 M relation members" for the country, which is this constant times the
relation count. Both files now say so, so that the next person to change it
knows they are moving the writer's stated ceiling.

### What the review of this work found

**The memory case could not fail for the reason it gave.** It compared
`largeHeap/smallHeap` against three times the ratio of the two sizes, which is
scale invariant: *any* cost linear in the element count passes it, including a
writer which kept every element as `MemTransaction` does — ten times the
elements, ten times the heap, ratio ten, pass. The fault the ceiling exists to
catch is exactly a linear one. The case now measures the *marginal* cost, the
extra live heap between two sizes over the extra index bytes the ceiling
predicts between them, which prices the line instead of its shape. An honest
writer pays 0.70 bytes per predicted byte and one which keeps its nodes pays
6.17; the allowance is 2.5. Both numbers were confirmed by mutation — a writer
which appends each node to a slice fails at 6.17 — and both are stable to two
decimal places over three runs.

Three things had to be true before that number meant anything, and each is
written down in the file:

- **The measurement lands on a commit boundary.** A single size is dominated
  by a transient which is not growth: the open transaction holds up to
  `commitInterval` keys of dirty pages. `fillNodes` fails if it is left
  mid-batch, so the step cancels between the two sizes.
- **The fill is nodes only.** The measure separates the two writers by the
  ratio of an element's size to its index entries: about 14 for a node (170
  bytes against 12), under 3 for a way with 14 references (575 against 224).
  A four-to-one mix — the shape of a real extract — is dominated by the way
  term, and was measured to let a node-keeping writer *pass*.
- **The first fill of a process is thrown away.** It reads 31 MB where the
  same fill repeated reads 17 MB, because the heap has not reached the size
  the collector settles at. Charging that to the smaller size makes the
  difference negative, which passes the bar for the wrong reason.

The difference is also taken in `float64` and not `uint64`, because a writer
which used less memory at the larger size would underflow an unsigned
subtraction into an enormous positive number and then pass or fail at random.

**`fillWriter` said "peak" and reported the live heap.** It reads `HeapAlloc`
after a garbage collection, which is what survives, not the maximum. The claim
under test is about what the writer *keeps*, so the live heap is the right
instrument — but the word was wrong, and it is now the word.

**`store/synth` had no test at all**, which is the criterion that keeps the
others honest: nothing checked the 7.5 %, the 3.4, the 13.6, or that one seed
makes one store. Eight cases now do, through a counting sink at a small scale,
and they quote the measured figures rather than reading the constants — a test
which read the constants would pass however wrong they were.

**The way tag mix was the node's.** `randomTags` held the probability 0.4
inside itself, so a way averaged 3.4 tags where the extract measures 3.2. The
share is now a parameter beside its low/high pair, and a named constant per
kind of element, because one literal shared by two averages is how this went
wrong. The new mix case fails at 3.40 if the constant is put back.

## The five costs of a country-sized store — done (2026-08-30)

Ticket 014 of `.wayfinder/map-010-nz-ingest.md`, and the gate of that map. It
adds no engine code and changes no answer: it fills a synthetic store of the
size of New Zealand, measures the five costs which decide whether such a store
is usable, and writes the table down here so that nobody measures it again.

The measurement is `store/boltstore/scale_test.go`, beside
`selectivity_test.go`, which is its prior art in every way — the subject is the
cost, the timed half is skipped by `-short`, the tolerance is a ratio against a
baseline measured in the same run and never an absolute time, and there is a
deterministic half which needs no big store.

### The table

56.0 M nodes, 4.66 M ways, 49.5 k relations from `store/synth`, against the
200,000-node baseline of `selectivity_test.go`. 2026-08-30, 12th Gen Intel
Core i7-1260P, 16 threads, 30 GB of memory, NVMe, Go 1.25.5, Linux 7.0.
Reproduced with:

```sh
OVERPASS_SCALE_NODES=55977205 OVERPASS_SCALE_DIR=/var/tmp/overpass-scale \
    go test ./store/boltstore/ -run TestTheFiveCosts -timeout 4h -v
```

| cost | 200,000 nodes | 55,977,205 nodes | growth |
|---|---|---|---|
| 1 ingest, wall time | 0.626 s | 221.0 s | 353x |
| 1 ingest, peak heap | 109 MB | 5,635 MB | 51.6x |
| 1 file size | 36 MB | 6,976 MB | 193x |
| 2 full node scan | 0.014 s | 12.894 s | 901x |
| 2 per node | 72 ns | 230 ns | 3.2x |
| 3 city-sized bbox | 0.4 ms, 381 nodes | 126 ms, 112,419 nodes | 318x |
| 4 geometry, 2,000 ways | 0.016 s | 0.051 s | 3.1x |
| 4 per node reference | 596 ns | 1,873 ns | 3.1x |
| 5 recursion, 2,000 nodes, index | 0.003 s | 0.018 s | 6.4x |
| 5 recursion, the full scan it replaces | 0.010 s | 4.440 s | 432x |
| 5 index against scan | 3.6x | 242x | |

**Read every number of that table with the locality caveat of `store/synth`.**
A synthetic store has uniform-random ids and coordinates; real OSM data does
not, because elements which are near each other were made at the same time and
have nearby ids, and every read path here is a B+tree which rewards exactly
that. So each figure is *pessimistic*: a good one is a lower bound on the real
thing, and a bad one is not automatically a real failure.

### What the table says

**The two indexes both pay, and by a lot.** The city-sized box reads 112,419
nodes in 126 ms where the full scan of the same store takes 12.9 s — 100 times
better, and the cell index is the reason. The upward recursion is 242 times
better than the scan of every way which it replaces, against 3.6 times at the
baseline: the advantage of `way_by_node` *grows* with the store, which is what
an index is for. Neither had been measured above 200,000 nodes before.

**Random access has no cliff in it.** A geometry read is one tree descent per
node reference, which was named the likeliest cliff. It is 1.87 µs per
reference against 0.60 µs at the baseline — a factor of 3.1 for 280 times the
data, which is the shape of a logarithm and not of a cliff. A way of 13.6
references costs about 25 µs.

**The full scan is the one number which is worse than the extrapolation, and
it is the floor under every statement.** 12.9 s, where the extrapolation from
the baseline gave about 2.1 s. The per-node cost is 230 ns against 72 ns, so
it is not linear: at 7.0 GB the file no longer fits the page cache the
baseline sat in, and a scan pays for the faults. Every statement full-scans
and writes under `datatypes.UnindexedBucket`, so 12.9 s is the price of
`node[amenity=cafe]` over a country with no bounding box.

**The ingest costs more memory than the writer's stated ceiling.**
`boltstore.Writer` prices its three index buffers at about 1.6 GB for New
Zealand, plus one batch of dirty pages. The peak live heap measured is 5.6 GB.
The buffers are the floor and not the total: `recBuf` grows by a quarter, so a
0.95 GB buffer is 2.1 GB across a growth step, and the sampler sees encoded
elements which are allocated faster than they are collected. It fits on a
30 GB machine and it is nowhere near the 12 GB a `MemTransaction` of the same
extract would need, which is what the streaming writer was for — but the
ceiling in `writer.go` describes the buffers and not the process, and whoever
reads it should know the difference. Measuring the gap and closing it is not
on this map.

**The file is 7.0 GB from a 402 MB extract**, about 17 times. Two thirds of it
is the three index buckets, whose keys have no values: 56 M × 12 B, 63 M × 16 B
and 0.5 M × 17 B are 1.6 GB of key bytes before bbolt's own page overhead.

### The gate

The table is what the map said it would end at, and it decides one thing:
whether the next work is the ingest of ticket 015 or spatial indexing instead.

Nothing here is a cliff. The four costs which have an index behind them are
all within a small factor of the baseline per element, and both indexes beat
the scans they replace by more at the country than at the baseline. The one
bad number, the 12.9 s full scan, is the cost this rewrite already knew it had
and wrote down as a simplification — there is no tile index, so a statement
scans — and it is 6 times the extrapolation and not 100 times.

### The shape of the measurement, and why each part of it is like that

**The peak heap is sampled and not read twice.** The writer frees each index
buffer as it writes it, so a reading taken at the end misses the moment all
three were live. `heapSampler` reads `MemStats` every 100 ms in a goroutine and
keeps the largest. It is a coarse interval on purpose: `ReadMemStats` stops
the world, so a fine one would change what it measures. This is the one place
in the repository where "peak" means the peak — `writer_memory_test.go`
measures the *live* heap after a collection, because its subject is what the
writer keeps and not what it touches.

**The big size is an environment variable, and the default is 4 M nodes.**
`OVERPASS_SCALE_NODES` names it and `OVERPASS_SCALE_DIR` says where the
database goes. The country takes 4 minutes and 7 GB of disk, which is not
something `go test ./...` may cost, so the default run is twenty times the
baseline and takes 15 s. The country is the same code with a bigger number,
which is the point of `synth.Scaled`. `OVERPASS_SCALE_DIR` exists because the
default temporary directory is often a memory-backed filesystem, which
measures the wrong thing and then fills up.

**Costs 4 and 5 touch a fixed 2,000 elements at both sizes.** They are costs
*per operation*, so the work must not grow with the store or the two columns
are not comparable. Cost 5 runs the recursion twice in the same run over the
same data — once through `boltstore.Tx`'s own `ParentIndex`, once through a
wrapper which hides that interface so that `store.WaysByNode` takes its
full-scan fallback — and fails if the two disagree on the count. A comparison
against a scan measured on another machine or another day would be worthless.

**The city-sized box is a share of the store and not a number of degrees.**
`store/synth` spreads its nodes uniformly over the whole world, where real
data is inside a country, so a box of Wellington's *degrees* names two nodes
and measures nothing. The box is sized to name about 0.2 % of the store, which
is about what a city is of a country extract, and it is slid west until it
fits inside the valid longitude range — `store.WithinBbox` answers a box which
crosses the antimeridian with `All()`, and a full scan reported under the name
of a bbox would show the cell index as free while it did nothing at all.
`TestTheCitySelectionIsSelective` is the deterministic half and pins exactly
that, at both ends: the box must survive `WithinBbox`, and it must stay on the
selective side of `nodesInBbox`'s bail-out.

**The bars are loose and are on per-element costs.** The spike ends at a
table, not at a threshold — a bar invented before the measurement is a bar
argued past after it. What the three bars catch is a later change which puts a
cliff back: the scan's cost per node may not grow by more than 6, the
geometry read's cost per node reference by more than 10, and the `way_by_node`
seek must beat the full scan it replaces at the big size. The measured figures
are 3.2, 3.1 and 242 times better, so each bar has room on both sides.

## The OSM PBF reader — done (2026-08-30)

Ticket 015 of `.wayfinder/map-010-nz-ingest.md`. Package `store/pbf` reads the
OSM PBF interchange format into a `store.Sink`, one primitive block at a time.
It is a hand-written protobuf wire reader and adds no dependency: framing,
varints, zigzag values, length-delimited fields and packed arrays are local,
and `compress/zlib` supplies the compression used by Geofabrik files.

`pbf.Read` returns the HeaderBlock's `osmosis_replication_timestamp` as an
RFC 3339 `<meta osm_base>` stamp. This is the PBF analogue of `peekOSMBase` on
the XML path. The command starts using it in ticket 016; this ticket keeps the
format behind its own package and stops at the `store.Sink` seam.

The reader handles raw and zlib blobs, dense and non-dense nodes, ways and
relations. It applies block coordinate and date granularities even when those
protobuf fields follow the primitive groups. Dense ids, coordinates,
timestamps and user string ids, way node refs, and relation member ids take
their specified delta walks. A hand-encoded fixture makes each risky shape on
purpose and compares the result with `ReadOSMXML`, element by element and tag
by tag. It also has a non-dense node, a repeated way node reference, every
relation member type, non-default granularities after the groups, and corrupt
and truncated inputs. A smoke read of the first 64 MB of the local
Australia-Oceania PBF decoded 9,248,000 real dense nodes before the intentional
limit returned `unexpected EOF`.

### Divergences and drops

- As `ReadOSMXML` does, the reader keeps version, timestamp and user, and drops
  `uid`, `changeset`, `visible` and `action`: the current-version data model
  has nowhere to put them. A PBF ChangeSet group is also ignored.
- LZMA, obsolete bzip2, LZ4 and Zstandard blobs are not decoded. Geofabrik's
  OSM PBF path uses zlib, which is the format this map names; another
  compression data field gives an error instead of a partial successful read.
- The optional per-reference coordinates of `LocationsOnWays` are ignored.
  This engine builds a way geometry from its referenced nodes, and a
  `WaySkeleton` has nowhere to keep a second copy of those coordinates.
- A reader cannot undo calls already made to an arbitrary `store.Sink`. A
  corrupt file therefore returns an error and can have written earlier
  blocks. The all-or-nothing database guarantee belongs to the command: ticket
  016 writes to a temporary path and renames it only after `Read` and the
  sink's `Close` both succeed.

The package holds the compressed blob and its decoded primitive block only for
that block. It releases them before it reads the next one, so source memory
never grows with the file. `go build ./...`, `go vet ./...`, and
`go test ./...` are clean, including the 503 C++ engine cases.

## The country extract is one command — done (2026-08-30)

Ticket 016 of `.wayfinder/map-010-nz-ingest.md`. `cmd/overpass` now detects
XML, snapshot and PBF extracts by content and sends each format's streaming
reader to one sink. With `-index`, that sink is a `boltstore.Writer` on a
temporary path, so no `MemTransaction` holds the extract; the completed file
replaces the destination only after the reader and writer both succeed. With
an immediate query, the same readers instead fill one in-memory transaction.
A query over the completed database still uses `-data` and the same query
argument. `-v` reports the three element counts and the elapsed ingest time.

The real baseline remains the complete 2026-08-27 Geofabrik New Zealand
extract, not an estimate: **55,977,205 nodes, 4,657,659 ways and 49,523
relations, 60,684,387 elements total**. It is 402,091,726 PBF bytes over 7,588
data blocks.

A country-sized store reaches the known absences in this order. Before ticket
017, a settings `[bbox:...]` was ignored and could give a country-wide wrong
answer. The prepared area database is now the most visible missing feature
because `area[name=...]` finds nothing; the full scan under every statement is
the floor that decides broad-query usability. The four data and output
absences also remain: no `uid` or `changeset`, no version history, no prepared
area database, and no JSON or CSV output. This ingest closes none of them.

## Global settings bbox — done (2026-08-30)

Ticket 017 of `.wayfinder/map-001-query-server.md`. `GlobalSettings` now carries
the bbox that `osm-script` parses from either a QL settings header or the XML
root attribute. Each `query` constructor adds the equivalent `bbox-query`
constraint, as `query.cc:86-89` does. The bbox therefore limits `query`
statements only. It does not execute as a top-level statement and does not
print a top-level `<bounds>` element.

The parser keeps the C++ root validation messages and its `atof` reading rule.
A QL element query with no tag or explicit criterion is valid when the global
bbox supplies its constraint. Tests run the same store with and without the
setting through both front ends and prove that the setting returns fewer
elements. The 503 C++ engine cases keep their existing expected files.

## Output formats — JSON — done (2026-08-14)

`output.Format` now owns the closed XML/JSON names, exact content types,
format-option validation, and fresh handler construction. `output.JSON` ports
`output_json.cc:25-404`: field order, seven-decimal coordinates, OSM and
derived geometry, ordered tags, delayed remarks, valid empty closure, and
JSONP framing. QL and XML root settings share format lookup; unavailable QL
formats are parse diagnostics and unavailable XML formats are static
diagnostics. The existing direct engine entry points select the parsed format;
`PreparedQuery` remains ticket 019 work.

## Immutable prepared queries — done (2026-08-30)

Ticket 019 of `.wayfinder/map-001-query-server.md`. `engine.PrepareQL` and
`engine.PrepareXML` parse once into an immutable `PreparedQuery`. It exposes
snapshot diagnostics and the query-selected closed `output.Format` without
exposing a parser or statement root. Normal `PreparedQuery.Run` creates a new
selected XML or JSON handler for each execution. `RunWithHandler` is the
explicit low-level override for tests and embedding; `RunQL` and `RunXML` now
prepare then use normal selected execution. A failed preparation writes and
executes nothing. There are no new deliberate behavior differences.

Known data-model differences remain deliberate: JSON metadata omits changeset
and uid, and count always includes areas, as XML already does.

## Engine cancellation and checked transactions — done (2026-08-30)

Ticket 020 of `.wayfinder/map-001-query-server.md`. `engine.Options.Context`
now controls each request-local manager. A nil context uses
`context.Background`; each `HealthCheck` tests context cancellation before the
query timeout and element limit. `diagnostics.CancellationError` preserves the
context cause for `errors.Is` and has stable cancellation and deadline text.

`store.CheckedTransaction` checks every scan yield and ID lookup. It retains a
transaction's optional `ParentIndex` and corruption-error capabilities without
making either capability appear on a backend that does not provide it. Engine
runs release checked transaction and output references on normal completion
and every recovered hard-error path, while keeping root results available for
inspection. Query, changed, user, recurse, evaluator, geometry-length and trace,
sorting, filtering, unindexed parent-membership fallbacks, and XML/JSON
serialization loops now check at the defined 256-iteration interval. Query,
changed, user, recurse, and convert charge retained results incrementally. Query applies its tag predicate while scanning,
so discarded scan candidates do not consume the retained-result quota.
Existing query timeout and maxsize failures remain resource errors.

## Engine streamed finalization and error parity — done (2026-08-30)

Ticket 021 of `.wayfinder/map-001-query-server.md`. Engine now checks a
transaction's optional `store.ErrorTransaction` after query work and before
the selected XML or JSON footer. A deferred decode fault now returns as a
selected-format `runtime error: ` remark and the document closes. Execution
errors take precedence over a deferred decode fault, which takes precedence
over an output write error. `dispatch` now preserves the resource-error text;
the engine adds the C++ `runtime error: ` framing when selected output has
already started.

**Deliberate C++ difference:** `resource.Manager` has element-count limits,
not byte-based memory accounting, and its checks do not receive the executing
statement. Its quota remarks therefore use `"resource_manager"` at line 0 and
say how many elements are needed. C++ `web_query.cc:171-180` names the actual
statement and line and reports required MB of RAM. Timeout remarks otherwise
keep the C++ sentence form and report elapsed whole seconds.

## Interpreter HTTP handler — done (2026-08-30)

Ticket 022 of `.wayfinder/map-001-query-server.md`. The new `interpreter`
package supplies `New(*boltstore.DB, Options) http.Handler` for one mounted
interpreter endpoint. It bounds request preparation at `MaxConcurrent +
MaxQueued`, decodes GET, form, and raw QL/XML input with the C++ GET-over-body
rule, prepares once, and streams the query-selected XML or JSON document from
one read transaction per admitted request. Its execution gate gives full
queues 429 and queue waits 504; invalid input remains 400 and transaction
start failures remain 500. Query failures after selected output begins remain
200 with the engine's closed selected document.

The handler sets exact selected content types, conditional CORS headers, HEAD,
OPTIONS, JSONP validation (from either query string or form body), and a
refreshed write deadline when the underlying HTTP writer supports it.
Pre-output errors use the C++ XHTML document shape from `basic_formats.cc`,
including its doctype, language attributes, meta element, and error framing.
A small OSM XML fixture and handler tests cover all decoding forms and
precedence, selected formats, diagnostics, admission status, transaction
lifecycle and corruption, selected-document runtime closure, streaming, and
write failures. There are no new deliberate behavior differences.

## Overpass server binary — done (2026-08-30)

Ticket 023 of `.wayfinder/map-001-query-server.md`. The new
`cmd/overpass-server` opens one existing read-only bbolt database before it
listens, mounts only `/api/interpreter`, and configures request-read,
keep-alive, and refreshable write-idle limits from command flags. It holds one
database handle until normal shutdown and does not reload a replaced path.

The command uses the interpreter admission and execution policy unchanged. On
the first termination signal it stops new connections and drains work. After
the graceful period it cancels query contexts, then forces connections closed
after the cancellation period. A second signal cancels and closes connections
immediately. Database close waits after normal and cooperative shutdown,
after request transactions close. Only a non-cooperative forced-close path leaves a blocked
close for process exit, which reclaims the read-only mapping.
`http.Server.WriteTimeout` remains unset: interpreter refreshes its write-idle
deadline for each write, so response progress has no total deadline.

## Overpass live differential command — done (2026-08-30)

Ticket 024 of `.wayfinder/map-001-query-server.md`. `cmd/overpass-diff` is an
explicit manual gate. It reads a checked-in frozen-data and query manifest,
checks PBF bytes, SHA-256, exact header bounding box, header timestamp, local
`osm_base`, and streamed sentinel presence before it sends any request to the
public interpreter. It
runs cases in order, compares status and content type before structural XML or
JSON values, checks all remaining fields after it ignores each exact approved
path, and writes raw, normalized, machine-readable, and human-readable
artifacts for the first strict difference and every known absence. Public
network and admission faults are `INFRASTRUCTURE_FAILURE`; failed identity is
`DATA_MISMATCH`; unmatched strict documents are `IMPLEMENTATION_DIFFERENCE`;
exact field paths and named result-level probes are visible `KNOWN_ABSENCE`
warnings. The manifest records `data` as the required local-PBF path parameter
and includes downward recursion from both ways and relations. The command is
not a Go test and no ordinary build or test starts network work.

## Quadtile range core — done (2026-08-30)

Ticket 031 of `.wayfinder/map-027-quadtile-spatial-selection.md`. The new
`quadtile` package ports C++ node indexes, way/relation parent indexes,
bounding-box node ranges, parent candidate ranges, range coalescing, and the
low-31-bits-first `Uint31_Index` storage ordinal. Its typed indexes and wide
half-open endpoints keep node indexes, parent indexes, and storage order
separate. It is not connected to a store path yet. The documented no-index
simplification remains in force until an adapter uses this package.

## Bolt node quadtile postings — done (2026-09-04)

Ticket 032 of `.wayfinder/map-027-quadtile-spatial-selection.md` replaces the
coarse `nodes_by_cell` bucket with `nodes_by_quadtile`: four big-endian C++
node-index bytes followed by an eight-byte node ID and an empty value. Bolt
compiles conservative bbox hints into normalized half-open ranges, gathers,
sorts, and deduplicates posting IDs before primary lookup. A fixed work budget
falls back to full node scans for broad, wrapped, polar, invalid, absent, or
incomplete indexes. Format version 3 requires a fresh database; the final
metadata transaction writes the node completion marker and count. Ways and
relations still scan because parent postings are deferred. ADR 0001 records
the storage decision.

## Format-3 quadtile read optimizations — done (2026-09-04)

The no-schema slices in `docs/plans/quadtile-optimizations.md` now reuse one
posting cursor across ordered ranges, reuse one primary cursor across indexed
node IDs, decode coordinates before allocating user and tag fields, reject
border-tile false positives with the exact predicate owned by package `geo`,
and avoid a second candidate-ID clone and sort. The public `store.Selection`
seam and format version 3 are unchanged. Fixed before/after real-data runs
improved an empty-ocean query 2.1 times and a Wellington CBD query 1.4 times.
Prefix counts remained deferred because they change the persisted format.

## Format-4 record-valued node postings — implemented (2026-09-04)

The Bolt `nodes_by_quadtile` bucket now stores the encoded node as its value,
not an empty posting. Spatial reads sort record references by node ID and
decode them directly, so they do not perform one ID-keyed bucket lookup per
candidate. The ID-keyed `nodes` bucket remains the source for `NodeByID` and
ascending full scans. The writer still buffers only fixed 12-byte posting
keys, then copies values from the primary bucket while it writes the sorted
index. Format version 4 requires a rebuild. Unit, store conformance, and engine
tests pass.

Fixed NZ measurements found 15-20% lower populated-city query time, 18-20%
higher broad-NZ query time, 56.3% higher ingestion time, 9.8% higher peak RSS,
and 22.6% larger storage than format 3. The gain is below the plan's 1.5 to 2
times hypothesis and is not uniform. A format-4 CPU profile remains pending.

## Pinned Overpy acceptance runner — done (2026-08-30)

Ticket 025 of `.wayfinder/map-001-query-server.md`. The explicit
`acceptance/overpy/run.py` manual gate uses exactly `overpy==0.7` against a
separately started local `overpass-server`. It queries a database built from
the checked-in interpreter fixture. The JSON case checks a selected bounded
way, its tags, ordered node references, and node coordinates after Overpy
parsing, including downward recursion. The XML case checks a selected node
through the same client. Normal Go build and test commands do not install
Python or run this gate.

## Disk-backed ingestion sorting and benchmarks — done (2026-09-05)

Tickets 034 and 035 of `.wayfinder/map-033-bounded-ingest.md`. `boltstore.Writer`
sorts fixed node-quadtile, way-member, and relation-member keys in bounded,
shared-memory chunks, spills sorted deduplicated runs to disk, and merges with
a 32-run fan-in. It keeps node values in the primary bucket and retains merge
keys through bbolt commits. `WriterOptions` and the `-index-memory` and
`-index-temp` command flags select the shared byte budget and run directory;
zero selects the 512 MiB default.

The three active key buffers reserve their capacity from one shared pool. Each
gets about one third of the budget, so larger budgets make larger runs and can
remove merge passes. A run generation is a temporary directory. Merge passes
enumerate that directory in 32-name batches, so run-path bookkeeping and open
descriptors remain bounded even when input produces many runs. Runs are
removed on Close, Abort, and sort faults. This changes no database format or
query behavior. Tests compare all primary and secondary raw bucket contents
for tiny spilled runs against an unspilled write, and pin aggregate sort-buffer
capacity against the shared budget.

`docs/ingest-sort-benchmark.md` records one compiled-binary baseline and final
64 MiB and 512 MiB real-NZ runs. It includes sampled temporary disk for all
indexes and intermediate generations, plus a logical digest over all primary
and secondary buckets. The bound covers sort-key capacity only; bbolt mappings,
dirty pages, merge readers, and other allocations can still raise heap and RSS.
