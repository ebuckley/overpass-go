---
id: 017
title: "The settings bbox is parsed and then ignored"
labels: [wayfinder:build]
parent: 001
status: closed
blocked-by: []
---

## What to build

A `[bbox:…]` settings header is parsed today and then silently ignored, so a
query which carries one answers over the whole extract. That is a wrong
answer and not an error, which is the worst kind.

It is invisible at the scale the corpus runs at, because the extract and the
query region are the same by construction there. A country-sized store is
what makes it reachable — see map-010, whose spec named this defect and put
it out of its own scope, because it touches five statement-layer packages
(`statement`, `statements/osmscript`, `statements/query`, `ql`, `xmlquery`)
and no storage code at all.

The shape is `query.cc:86-89`: the settings gain a bbox, the root statement
parses its attribute into them, and `query` builds a `bbox-query`
constraint from it. It limits `query` alone, as the C++ does, and it prints
no top-level `<bounds>`.

Source: `SPEC-nz-ingest.md`, "Out of scope", the global bbox.

## Acceptance criteria

- [ ] The settings carry a bbox, and the root statement parses its attribute
      into them, on both front ends — QL and XML
- [ ] `query` builds a `bbox-query` constraint from it
- [ ] It limits `query` alone, as `query.cc:86-89` does
- [ ] No top-level `<bounds>` is printed
- [ ] A test pins that a query with a settings bbox gives fewer elements
      than the same query without one, over the same store
- [ ] The C++ file and line numbers are in the doc comment of the port
- [ ] The 503 `engine` cases still pass; not one expected file moves
- [ ] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [ ] A `PLAN.md` status entry

## Blocked by

None - can start immediately.

## Resolution

Implemented and reviewed by `wayfinder-work` in isolated subprocesses.

### Implementer report

## Completed

Added global bbox parsing and query constraint injection for QL and XML. Added tests for filtering, statement scope, validation, and no top-level `<bounds>` output.

## Files Changed

- `statement/statement.go` - Added bbox settings model and validation.
- `statements/osmscript/osmscript.go` - Parsed and stored root bbox settings.
- `statements/osmscript/osmscript_test.go` - Added bbox parsing and validation tests.
- `statements/query/query.go` - Added the global `bbox-query` constraint.
- `ql/parser.go` - Allowed bbox-only element queries.
- `ql/script_test.go` - Tested QL bbox execution.
- `engine/engine_test.go` - Tested both front ends, statement scope, and output.
- `PLAN.md` - Added the completion status.

## Acceptance Criteria

- [x] The settings carry a bbox, and the root statement parses its attribute into them, on both front ends — QL and XML
- [x] `query` builds a `bbox-query` constraint from it
- [x] It limits `query` alone, as `query.cc:86-89` does
- [x] No top-level `<bounds>` is printed
- [x] A test pins that a query with a settings bbox gives fewer elements than the same query without one, over the same store
- [x] The C++ file and line numbers are in the doc comment of the port
- [x] The 503 `engine` cases still pass; not one expected file moves
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [x] A `PLAN.md` status entry

## Notes

No known deviations or follow-up work.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied.

## Standards
No standards violations found.

## Build and Test
All required commands passed:

- `go build ./...`
- `go vet ./...`
- `go test ./...`
- `go test ./ql/ -run TestColonShape`
- `go test ./engine/`

All 503 engine cases pass. No expected files changed.
