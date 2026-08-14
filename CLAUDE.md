# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Always use ASD-STE100 Simplified Technical English, in code comments and in
answers to the user.

## What this repository is

`overpass-go` is a from-scratch Go rewrite of the query-execution engine of the
Overpass API (`src/overpass_api/statements/` of the C++ codebase).

Two documents control the work. Read both before you change code:

- `PLAN.md` — the phase list, the status of each phase, and each documented
  simplification. It is the primary status record. Add a status entry to it
  when you complete work.
- `../Overpass-API/doc/statements_rewrite_spec.md` — the external spec in the
  sibling C++ checkout. It holds the contract list (§1), the per-statement
  behavior catalog (§2), and the test analysis (§3). `PLAN.md` refers to these
  section numbers and does not repeat them. The C++ sources are in
  `../Overpass-API/src/overpass_api/`.

The engine has no `main` package. It is a library, and its tests are the only
user. Since Phase 12 it does have an output layer (`output`) and a front door
that runs a whole query text end to end (`engine`), which is what makes the
byte-for-byte comparison against the C++ engine's own golden fixtures
possible. Since Phase 17 it reads both query languages: Overpass QL (`ql`) and
the XML query language (`xmlquery`), which is what lets those fixtures run
verbatim.

## Commands

```sh
go build ./...                       # build all packages
go vet ./...                         # vet all packages
go test ./...                        # run all tests
go test ./ql/                        # test one package
go test ./ql/ -run TestColonShape    # run one test
go test ./ql/ -cover                 # coverage of one package
```

Each phase must end with `go build ./...`, `go vet ./...`, and `go test ./...`
clean. There is no linter configuration and no build script.

## Architecture

Data moves in one direction through these layers:

`ql` (QL text) or `xmlquery` (XML text) → `statement.Create`/`AddStatement`
(statement tree) → `dispatch.RunTopLevel` → each statement's `Execute` →
named sets in `resource.Manager`, with element data read through
`store.Transaction` → `print` serializing through the `output.Handler` on the
`Manager`.

`engine.RunQL` is that whole chain in one call, and `engine.RunXML` is the
same chain with the other parser at the front.

### Core packages

- `datatypes` — the data model: `Set`, `NodeSkeleton`, `WaySkeleton`,
  `RelationSkeleton`, `Area`, `Derived`. Tags are part of the skeleton and
  travel with the set (the C++ engine reads tags from the DB again at filter
  time).
- `statement` — the `Statement` interface, the embeddable `Base` with the
  default behavior, the `QueryConstraint` filter interface, and the
  name-keyed `Factory` (`Register`/`Create`).
- `resource` — `Manager`: the named sets, the stack of frames, the six
  scoping primitives that control-flow statements use, and `HealthCheck`
  quota control.
- `diagnostics` — `ErrorOutput` for static errors and remarks, plus the
  hard-error types that code raises with `panic`.
- `store` — `Transaction`, the data-access seam, and `MemTransaction`, its
  full-scan in-memory implementation, plus `LoadOSMXML`, which reads OSM
  interchange XML into one (fixture data only — it is not a query front-end).
- `dispatch` — `RunTopLevel`, the root driver. It is the only place that
  recovers a hard-error panic.
- `geo` — the geometry math, with the formulas and the constants of the C++
  engine. Pure functions: it imports nothing but `math` and `sort`. Two of its
  files are whole ported subsystems: `areablock.go`, the tile machinery of a
  *prepared* area (`polygon-query`), and `tilewise.go`, the tile machinery of
  a closed way used as an area at query time (`area-query`, `coord-query`).
- `geometry` — the geometry *value type* (`Geometry`, `Kind`, `Position`,
  `Bbox`), the collapse of the `Opaque_Geometry` hierarchy into one struct
  with a kind, plus the algorithms that make a geometry out of other
  geometries: `Length`, `Trace`, `Hull` and the right-hand-rule polygon
  construction (`rhr.go`, `fourfield.go`, `interpolate.go`). It imports
  nothing but `geo`.
- `geomstore` — the store-backed builders: a way's or a relation's geometry,
  read out of a `store.Transaction`, plus (`implicitarea.go`) the tile
  decomposition of a group of ways that `geo.TileIndex` answers from. It was
  part of `geometry` until Phase 16b, which had to divide the two because
  `datatypes.Derived` now carries a `geometry.Geometry`. Geometry is computed
  on demand and never stored on an OSM skeleton; read both package docs for
  why, and for the divergences.
- `evaluator` — the expression sub-language that `if`, `retro`, `set-prop`,
  `filter`, and `for` use: `context.go` (the per-element evaluation context),
  `number.go` (the string/number/boolean coercion rules everything else is
  built on), `operators.go` (the infix, prefix, and ternary operators),
  `properties.go` (`id()`, `type()`, the `count_*` family, and friends),
  `endomorphisms.go` (`number()`, `abs()`, `date()`, and friends),
  `aggregators.go` (`min()`, `max()`, `sum()`, `set()`, `u()`, `count()` — the
  evaluators that read a named set instead of the current element),
  `setlist.go` (the `lrs_*` family), `geometry.go` (the evaluators whose value
  is a *geometry*: `geom()`, `pt()`, `lstr()`, `poly()`, `center()`,
  `trace()`, `hull()` and `gcat()`, plus `length()`), `permember.go` (the
  seven evaluators that read one *member*: `per_member()`, `per_vertex()`,
  `pos()`, `mtype()`, `ref()`, `role()` and `angle()`), `ql.go`,
  `ql_geometry.go` and `ql_permember.go` (the QL makers). Two capabilities sit
  in optional interfaces beside `Evaluator`: `GeometryEvaluator` for an
  evaluator whose value is a geometry, and `MemberEvaluator` for one that
  reads the position of the member it is on. Read each file's doc comment for
  the choice and its cost.
- `statements/*` — one package for each statement. Each package registers
  itself in `init()`.
- `ql` — the QL text front-end: `lexer.go` (tokens), `tree.go` (the
  expression tree), `parser.go` (the grammar), `criterion.go` (the
  criterion registry), `value.go` (the evaluator-expression parser and its
  two registries).
- `xmlquery` — the XML query front-end, the other way to write a query:
  `ParseScript` over Go's `encoding/xml`, plus the C++'s `autocomplete`, which
  supplies the `<osm-script>` root a fragment leaves out. It is small because
  an XML query is the statement tree written out — the parser is the tokenizer
  plus `statement.Create` and `AddStatement`. It exists because a type name
  with a hyphen in it (`make type="min-value"`) has no QL spelling, which
  blocked 118 cases of the C++'s own corpus. Read its package doc for the four
  divergences.
- `output` — the serialization layer: the `Handler` interface (the
  `Output_Handler` seam), the `Mode` bitmask, and `XML`, the one format that
  exists. `resource.Manager` carries the installed handler; a nil one means
  "discard".
- `engine` — the front door: `RunQL(text, txn, w, opts)` parses, executes and
  serializes in one call, `RunXML` is the same for an XML query, and the
  package blank-imports every `statements/*` package so they register. This is
  where the comparison against the C++ engine lives.

### The statement contract

A constructor must never fail loudly. It records bad input on
`gs.Errors` with `AddStaticError` and returns a usable statement. The caller
checks `HasStaticError()` one time after it builds the full tree, and calls
`Execute` only if there is no static error. A run-time problem is either a
soft error or remark on `ErrorOutput`, or a hard error that the code raises
with `panic` and that only `dispatch.RunTopLevel` recovers.

Each concrete statement embeds `statement.Base` and calls `Init(...)` with
itself, so that the default error messages can give its name. `Base` supplies
the defaults: no query constraint, refuse all children, refuse non-whitespace
text.

### The four registries

- `statement.Register(name, maker)` — keyed by element name (`"around"`,
  `"has-kv"`). Each statement package calls it in `init()`. This is also the
  whole vocabulary of the XML front-end, which is why a name here must be the
  C++'s own.
- `ql.RegisterCriterion(keyword, maker)` — keyed by QL keyword (`"id"`,
  `"around"`). A statement package calls it from its own `criterion.go`.
- `ql.RegisterEvaluator(token, maker)` — keyed by the token an evaluator's
  tree node carries (`"=="`, `"["`, `"-"`), plus `""` as the catch-all.
- `ql.RegisterEvaluatorFunction(name, maker)` — keyed by the function name of
  a `name(args)` expression (`"id"`, `"count_tags"`, `"abs"`).

The last two hold a *list* per key, not one maker: a token can be claimed
twice and the makers sort themselves out by subtree structure or by context
(`"-"` is both binary minus and unary negate; `"!"` is both logical not and
set-prop's delete-key form). `ql.stmtFromTreeNode` is the selection rule.

The direction of the dependency is important: a statement package imports
`ql`, but `ql` and `statement` must never import a statement package. This is
why these registries are in package `ql` and not in package `statement`.

### The query constraint interface

`query` uses `QueryConstraint` to run filter statements as sub-elements. A
constraint gives a cheap filter, an expensive filter, an optional id list, and
an optional collection hook. `BaseConstraint` supplies "not supported" for
each optional part. A statement that can be a filter returns a constraint
from `QueryConstraint()`; all others return `nil` (the `Base` default).

## Conventions

**Port with high fidelity, and preserve the quirks.** Keep the exact error
message text of the C++ engine, including its known typos and its wrong
words. Keep behavior that looks like a bug (for example the exclusive-since
boundary of `changed`, or the id gap of `pivot`) unless `PLAN.md` says why you
do not. Give the C++ file and the line numbers in the doc comment of each
port.

**Write the differences down.** If you do not port something, or if you design
something from scratch instead, say so in the package doc comment and in the
`PLAN.md` status entry for that phase. Do not remove a difference quietly.

**Know the simplifications that apply everywhere.** They are the cause of most
surprises:

- There is no tile index. Statements do full scans and write results under
  `datatypes.UnindexedBucket`.
- The store holds only the current version of an element. There is no history,
  and thus no attic data, no `timeline`, and no `compare`.
- The output layer writes XML only. JSON and CSV are absent; they are additive
  work behind the same `output.Handler`. The whole of the geometry-bearing
  XML is present since Phase 16b: `<bounds>`, `<center>` and the per-nd and
  per-member coordinates of `out geom` for an OSM element (16a), and
  `<point>`, `<vertex>`, `<linestring>` and `<group>` for a derived element
  that a geometry evaluator gave a geometry to (16b).
- An area is usually a closed way, read straight out of the element store —
  the C++'s own "implicit area", which needs no area database and which
  `area-query`, `coord-query`, `pivot` and `query type="area"` all answer from
  (`geo/tilewise.go`, `geomstore.Areas`). `make-area` also still publishes a
  `datatypes.Area` into a named set, and `area-query` still tests those rings.
  What is absent is the *by-id* index of a prepared area database, so
  `(area:<ref>)` and `type="area"` in `id-query` give no results — which is
  what the C++ gives too when its area files were never written.
- The three spatial filters — `around`, `bbox-query` and `polygon-query` —
  all began as "a way is inside when any member node is inside, and a relation
  is never filtered". Each corpus caught it in turn (Phases 13b, 13c and 15),
  and all three now use the C++'s own segment tests for ways and its own
  member test for relations. `polygon-query` goes further: since Phase 15 it
  carries the whole quadtile machinery of the C++ (`geo/areablock.go`),
  because a border point and a date-line edge have no right answer without it.

**Test style.** Each package tests itself with a fixed attribute map, an
in-memory `resource.Manager`, and assertions on the contents of the `Set` —
not on serialized text. Write a test that pins each preserved quirk and each
static-error message. Tests build statements directly with their Go `New`
functions or with `statement.Create`.

Three packages do assert on serialized text, and only these three: `output`
and `statements/print`, whose subject *is* the bytes, and `engine`, which runs
a whole query end to end — `golden_test.go` and `area_test.go` against the C++
engine's own output, `unittests_*_test.go` against the output of the C++
suite's own per-statement corpus, `engine_test.go` against documents short
enough to read in the test.
Do not push serialized-text assertions into any other package. The reason is
localization, not the bytes themselves: a statement test that checks XML is
testing the statement and the serializer at once, and tells you neither one
failed. In `engine` the whole pipeline *is* the subject, so the rule does not
apply.

**When you change what a statement produces**, run `go test ./engine/`. Those
503 cases are the only check that a change still agrees with the real Overpass
API, and every one of them compares against output the C++ itself produced,
not against anything this repository generated. They come from three corpora:
21 whole-document cases against the C++ suite's checked-in fixtures, run twice
each — once as a QL translation and once as the fixture's own XML, verbatim
(`golden_test.go`, 42); 34 whole-document cases of the C++'s implicit-area
suite, run as its own query files against its own expected documents
(`area_test.go`); and 427 payload cases against the expected files of the
C++'s own per-statement unit tests (`unittests_test.go` and its per-driver
files). Each file's doc comment says where its fixtures came from and how to
regenerate them.

**When you add a statement**, add its name and a minimal attribute map to the
lists in `statements/statements_test.go`. That test is the only check that all
packages register together without a collision.
