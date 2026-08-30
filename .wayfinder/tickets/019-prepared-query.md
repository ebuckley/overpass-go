---
id: 019
title: "Build immutable prepared queries"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [018]
---

## Goal

Implement step 2 of the query-server hand-off: an immutable request-local
prepared-query seam in `engine` for QL and XML.

## Contracts

Use the complete resolutions in tickets 005 and 006. Read `CLAUDE.md`,
`PLAN.md`, and the cited sibling C++ parser/output-selection sources before
changing behavior. Consult `codebase-design` and keep the engine interface
deep.

Requirements:

- add `engine.PrepareQL` and `engine.PrepareXML` that parse once and return a
  `PreparedQuery` containing the statement tree, diagnostics, selected closed
  `output.Format`, and per-query settings needed for execution;
- expose pre-execution diagnostics without exposing concrete parser or root
  statement types;
- expose the selected output format before execution;
- let normal prepared execution create a fresh selected handler and honor the
  query's format;
- preserve an explicit low-level caller-supplied-handler execution seam for
  package tests and embedding;
- make convenience `engine.RunQL` and `engine.RunXML` honor query-selected XML
  or JSON while preserving existing XML callers and bytes;
- missing output defaults to XML; QL and XML use the same format registry;
- a failed preparation must not execute, and unsupported output must never
  silently fall back to XML;
- do not implement the HTTP `interpreter` package, admission, cancellation,
  or server binary in this ticket.

The prepared value must be safe to read after preparation and must not parse
again during execution. Keep mutable execution state request-local. In
particular, do not reuse or expose a mutable statement tree:
`print.Statement.LastCounts` caused the first implementation to race when one
prepared query ran twice, and returning the shared root through `Result.Root`
lets a caller mutate later runs. Prepared execution must not return or expose
the shared root. Add race-focused and post-run-mutation regression tests and
add the required C++ source-line citations to new engine doc comments. Add tests
for omitted/explicit XML, JSON, unknown/empty/case-mismatched formats, parser
and static failures, parse-once behavior, normal selected execution, and the
explicit handler override.

Update `PLAN.md` with a status entry and any deliberate differences. Run
`gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...`, including the
C++ engine golden corpus.

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Implemented immutable prepared QL and XML queries. Preparation parses once, snapshots diagnostics, records the selected XML or JSON format, and normal execution creates a fresh selected handler. Prepared execution no longer exposes the shared statement tree; caller-supplied handlers remain available through `RunWithHandler`.

## Files Changed
- engine/engine.go - added prepared-query preparation and execution, format-owned handlers, and removed parsed-root exposure from results.
- engine/prepared_test.go - added parse-once, format, failure, concurrent-run, and parsed-tree exposure regression coverage.
- resource/manager.go - keeps legacy statement execution state disabled for prepared runs.
- statements/print/print.go - keeps `LastCounts` off shared prepared statement trees.
- PLAN.md - recorded the completed prepared-query phase.

## Acceptance Criteria
- [x] Add `engine.PrepareQL` and `engine.PrepareXML` with immutable prepared metadata for diagnostics, output format, settings, and the private statement tree.
- [x] Expose pre-execution diagnostics and selected output format without exposing parser or root statement types.
- [x] Create a fresh selected XML or JSON handler for normal prepared execution, while retaining `RunWithHandler` as the explicit override.
- [x] Make `RunQL` and `RunXML` honor query-selected XML or JSON, default omitted output to XML, and use the shared format registry.
- [x] Prevent failed preparation and unsupported formats from executing or falling back to XML.
- [x] Keep mutable execution state request-local; concurrent prepared runs are race-tested and results do not expose the shared tree.
- [x] Update `PLAN.md` with the prepared-query status entry.
- [x] Run `gofmt`, `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, `go test ./engine/`, and `go test -race ./engine/`.

## Notes
The working tree already contained uncommitted changes for adjacent Wayfinder tickets. No ticket or map file was changed for this ticket.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied. `PrepareQL`/`PrepareXML` parse once, keep the root private, expose cloned diagnostics and `output.Format`, use a fresh selected handler per run, and retain `RunWithHandler`. `RunQL` and `RunXML` honor XML/JSON selection; failed preparation writes and executes nothing. The regression tests cover format defaults/errors, parse-once execution, handler override, root non-exposure, and concurrent prepared runs. C++ source-line citations are present in the new preparation and format comments.

## Standards
No standards violations found. The implementation preserves request-local manager/diagnostic/handler state, documents the JSON difference in `PLAN.md`, passes `gofmt`, and follows the required dependency direction.

## Build and Test
Passed: `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, `go test ./engine/`, and `go test -race ./...`.
