---
id: 017
title: "The settings bbox is parsed and then ignored"
labels: [wayfinder:build]
parent: 001
status: open
assignee: ersin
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
