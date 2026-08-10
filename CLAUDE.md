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

The engine has no `main` package, no output layer, and no front-end for XML.
It is a library, and its tests are the only user.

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

`ql` (QL text) → `statement.Create`/`AddStatement` (statement tree) →
`dispatch.RunTopLevel` → each statement's `Execute` → named sets in
`resource.Manager`, with element data read through `store.Transaction`.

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
  full-scan in-memory implementation.
- `dispatch` — `RunTopLevel`, the root driver. It is the only place that
  recovers a hard-error panic.
- `geo` — the geometry math, with the formulas and the constants of the C++
  engine.
- `evaluator` — the expression sub-language that `if`, `retro`, `set-prop`,
  `filter`, and `for` use: `context.go` (the per-element evaluation context),
  `number.go` (the string/number/boolean coercion rules everything else is
  built on), `operators.go` (the infix, prefix, and ternary operators),
  `properties.go` (`id()`, `type()`, the `count_*` family, and friends),
  `endomorphisms.go` (`number()`, `abs()`, `date()`, and friends), `ql.go`
  (the QL makers). Read its package doc comment for what is deliberately
  absent.
- `statements/*` — one package for each statement. Each package registers
  itself in `init()`.
- `ql` — the QL text front-end: `lexer.go` (tokens), `tree.go` (the
  expression tree), `parser.go` (the grammar), `criterion.go` (the
  criterion registry), `value.go` (the evaluator-expression parser and its
  two registries).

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
  `"has-kv"`). Each statement package calls it in `init()`.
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
- There is no output or serialization layer. `print` counts elements only.
- Areas are the contents of a usual named set. There is no area database with
  an index by id, so `type="area"` in `id-query` and `query` gives no results.
- Membership of a way in a geographic filter is "any member node is inside",
  not a true geometry intersection.

**Test style.** Each package tests itself with a fixed attribute map, an
in-memory `resource.Manager`, and assertions on the contents of the `Set` —
never on serialized text. Write a test that pins each preserved quirk and each
static-error message. Tests build statements directly with their Go `New`
functions or with `statement.Create`.

**When you add a statement**, add its name and a minimal attribute map to the
lists in `statements/statements_test.go`. That test is the only check that all
packages register together without a collision.
