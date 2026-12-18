# CLAUDE.md

Guidance for agents that change this repository.

Use ASD-STE100 Simplified Technical English in comments and user-facing answers.

## Purpose and sources

`overpass-go` is a from-scratch Go rewrite of the Overpass API query-execution
engine. It provides a library and the `cmd/overpass` command.

Read these sources before you change behavior:

- `PLAN.md` is the status record and lists intentional simplifications. Add a
  status entry when you complete planned work.
- Add user-visible changes to the newest unreleased section in `CHANGELOG.md`.
  The website and release artifacts use this file. Follow the release steps in
  `README.md` before creating a version tag.
- `../Overpass-API/doc/statements_rewrite_spec.md` defines the contracts,
  statement behavior, and source-test analysis. The reference C++ source is in
  `../Overpass-API/src/overpass_api/`. If the sibling checkout is absent, do not
  guess about compatibility behavior.
- Use the `domain-modeling` skill when domain terms or durable decisions need
  documentation. Keep `CONTEXT.md` as a glossary only. Record an ADR only for a
  hard-to-reverse and surprising trade-off.

## Commands

```sh
./ci.sh
go test ./ql/ -run TestColonShape
go test ./engine/
```

Use targeted tests while you work. Finish each phase with `./ci.sh` clean. The
script runs build, vet, golangci-lint, all tests, and the repository-wide
coverage gate. On a failure, read the reported log in `.ci/` if the printed log
tail is not enough.

## Architecture

Data flows in one direction:

`ql` or `xmlquery` -> `statement` tree -> `dispatch.RunTopLevel` -> statement
`Execute` methods -> named sets in `resource.Manager` -> `output.Handler`.
Statements read element data through `store.Transaction`.

- `engine` provides `RunQL` and `RunXML` for the complete pipeline.
- `cmd/overpass` is the CLI. It adds input, flag, and storage selection.
- `datatypes` contains element skeletons and named-set values.
- `statement` defines statements, constraints, base behavior, and the factory.
- `resource` owns named sets, stack frames, output, and quota checks.
- `store` defines selection, transaction, and ingestion seams. `MemTransaction`
  is the in-memory implementation. `store/boltstore` is the persistent backend.
  `store/pbf`, OSM XML readers, snapshots, and streaming writers stay behind
  these seams.
- `geo` contains spatial math. `geometry` contains geometry values and pure
  algorithms. `geomstore` builds geometry from stored elements.
- `evaluator` implements the expression language.
- `statements/*` implements statements and registers them in `init()`.
- `ql` and `xmlquery` are the two query-language front ends.
- `output` serializes results. XML is the supported format.

The dependency direction is strict: statement packages can import `ql`, but
`ql` and `statement` must not import statement packages. `engine` blank-imports
all statement packages to register them.

## Behavioral rules

- Port with high fidelity. Preserve C++ behavior, error text, typos, and quirks
  unless `PLAN.md` records a deliberate difference.
- Cite the C++ file and line numbers in the doc comment for ported behavior.
- Record every new difference in the package doc and in `PLAN.md`.
- A statement constructor records invalid input with `AddStaticError` and still
  returns a usable statement. It must not fail loudly.
- Runtime hard errors use the established panic types. Only
  `dispatch.RunTopLevel` recovers them.
- A concrete statement embeds `statement.Base` and calls `Init` with itself.
- Statement packages own their registry entries. Do not add central switches.
- There is no spatial tile index or element history. Output is XML only. Read
  `PLAN.md` before code depends on any of these limits.

## Tests

- Keep unit tests at the lowest package that owns the behavior.
- Test statements by inspecting `datatypes.Set`, not serialized output.
- Serialized-text tests belong only in `output`, `statements/print`, and
  `engine`, where serialization or the complete pipeline is the subject.
- Pin each preserved quirk and each static-error message with a test.
- After a statement output change, run `go test ./engine/` against the C++
  golden corpora.
- After a storage change, run the shared `store/storetest` conformance tests and
  the engine tests that use bbolt and streaming ingestion.
- When you add a statement, update `statements/statements_test.go` so the
  registration and collision checks include it.
