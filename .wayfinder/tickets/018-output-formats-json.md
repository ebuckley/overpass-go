---
id: 018
title: "Build output formats and JSON serialization"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [003, 006]
---

## Goal

Implement step 1 of the query-server hand-off as one coherent output-layer
change:

- add the closed `output.Format` values XML and JSON;
- keep format name, exact content type, validated format options, and fresh
  handler construction together behind that interface;
- add C++-compatible JSON serialization and JSONP framing;
- add enough diagnostic structure to distinguish parse, static, and encoding
  errors before execution;
- keep `output.Handler` as the statement serialization seam;
- replace QL's rewrite-specific JSON error with shared format lookup, but do
  not yet add `engine.PreparedQuery` (ticket 019 owns that seam).

## Contracts

Use the complete resolutions in tickets 003 and 006. Read `CLAUDE.md`, the
output section of `PLAN.md`, and the cited sibling C++ sources before changing
behavior. Preserve exact media types and established rewrite differences.

Requirements include:

- XML defaults to `application/osm3s+xml`; JSON uses `application/json`.
- JSON matches `output_json.cc`: field order and formatting, seven-decimal
  coordinates, geometry branches, metadata omissions, tags, count/derived
  values, delayed top-level remark, and valid document closure.
- JSONP accepts only letters, digits, `_`, and `.`, wraps JSON, and keeps the
  JSON media type. Invalid JSONP is a typed encoding diagnostic found before
  handler output.
- Unknown QL formats are parse diagnostics with exact text
  `Unknown output format: <name>`; unknown XML root formats are static
  diagnostics with that text. Consume unavailable QL setup through `]`
  without cascading errors.
- Missing format defaults to XML. Names are exact and case-sensitive. Extra
  setup tokens for XML and JSON are ignored as C++ does.
- No requested JSON format may silently produce XML.
- Existing XML bytes and engine golden cases must not move.

Add focused lowest-package tests, including ordinary node/way/relation JSON,
geometry, derived values, count, metadata, empty output, remarks, JSONP,
format lookup/configuration, and diagnostic classes. Cite C++ file and line
numbers in doc comments for ported behavior.

Update `PLAN.md` with a status entry and any deliberate differences. Run
`gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...`.

## Resolution

Implemented closed XML and JSON formats, C++-compatible JSON and JSONP
serialization, shared parsed format selection, and typed parse and encoding
diagnostics. QL and XML now select JSON without an XML fallback. Added focused
output, parser, statement-root, and engine tests. Build, vet, and all tests
passed in the implementation agent; focused package tests also passed after
the review-agent reporting failure.
