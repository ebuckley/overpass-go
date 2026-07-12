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
Phase 2's bbox-query/around/polygon-query already established).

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
- **`timeline`/`compare`** (Phase 7) — need full per-element version history (an attic/
  versioning subsystem) this rewrite's single-current-version data model doesn't have.
- **`local`/`ll`/`llb`** (Phase 8) — output-formatting statements with no serialization layer
  to plug into, and zero existing C++ test coverage to pin behavior against.
- **The full C++ evaluator expression sub-language** (aggregators, string/geometry
  endomorphisms, ternary, per-member) — `evaluator`'s three types (`Literal`/`TagValue`/
  `BinaryOp`) cover exactly what `if`/`retro`/`set-prop` needed; extend op-by-op if a later
  consumer needs more, rather than front-loading the whole ~3700-line C++ subsystem.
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
- **Any output/serialization layer** (Phase 8) — no XML/JSON/CSV writer exists; every
  statement is tested by asserting on `Set` contents directly.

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

## Phase 10 — Overpass QL text parser (new top-level `ql` package) — in progress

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

### 10c — `parse_statement`/`parse_query` core — planned

Type-keyword + filter-chain grammar: `node`/`way`/`relation`/`nwr`/`nw`/`wr`/`nr`/`derived`/
`area`, `.from` set references, `[k=v]`/`[k!=v]`/`[k~re]`/`[!k]` bracket filters → `has-kv`
variants, `(...)` criterion clauses dispatched to a Go `Criterion_Maker`-style registry keyed
by QL keyword (separate from `statement.Register`'s tag-name registry), `->.into` output
naming. Wires criteria for every already-ported leaf statement (id-query, around, user, newer,
changed, bbox/polygon) plus recurse's two criterion forms from Phase 9.

### 10d — Control-flow blocks — planned

`collect_substatements`/`collect_substatements_and_probe` → union `(...)`/`{...}`, difference
`(A - B)`, `foreach{...}`, `complete(maxnum){...}`, `if`/`else`, `retro` — statements already
exist (Phase 4a/4b), pure grammar wiring.

### 10e — Synthesis statements — planned

`make`/`convert` QL form (`make foo::=1, x=y;`) layered on the Phase 10b expression parser
feeding `evaluator`/`setprop`.

### 10f — Area subsystem QL syntax — planned

`is_in(lat,lon)` → coord-query, `map_to_area`, area criterion form for area-query.

### 10g — Root/output — planned

`[out:json][timeout:25];` settings header → osm-script attributes, `out` statement modifiers
(`body`/`geom`/`qt`/count/limit) → print.

Each sub-phase gets unit tests parsing QL snippets and asserting on the resulting `Statement`
tree shape (mirrors this project's existing per-statement test style); 10c+10d together are the
first point a realistic multi-statement query becomes parseable end-to-end, so integration tests
land there.

## Test strategy

Per statement: unit tests against a fixed `attributes` map + fake in-memory
`resource.Manager`, asserting on resulting `Set` contents directly (not serialized text) —
see spec §3.3 item 1. Static-error/attribute-validation tests and quirk-pinning tests (spec
§3.3 items 2-3) are written before/alongside each phase's implementation, not after. Golden-file
parity against the existing C++ `expected/` fixtures (spec §3.3 item 4) is the integration-level
backstop once a phase's statements are wired to real data access.
