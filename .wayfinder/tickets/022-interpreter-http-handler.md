---
id: 022
title: "Build the interpreter HTTP handler"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [018, 019, 020, 021]
---

## Goal

Build the top-level `interpreter` package and its `New` HTTP-handler seam.
The handler serves the `/api/interpreter` wire contract over one read-only
boltstore database, with bounded preparation and execution admission and
streamed selected-format responses.

## Contracts

Use the complete resolutions in tickets 002 and 004 through 007. Read
`CLAUDE.md`, `PLAN.md`, and the cited C++ sources before changing behavior.

Requirements:

- decode all specified GET and POST request forms with GET precedence, request
  bounds, placeholder substitution, and the documented ignored parameters;
- prepare and statically validate once through `engine.PreparedQuery`, then
  use its selected format before success headers;
- implement ticket 004's preparation gate, execution gate, bounded queue,
  cancellation composition, and write-idle behavior;
- open exactly one read transaction per admitted request and close it after
  selected output, pre-footer transaction checking, footer flush, and all
  hard-error paths;
- stream rather than buffer complete responses;
- implement the 400, 429, 504, 500, and pre-output 200 classifications, plus
  the specified post-output in-document runtime-error behavior;
- implement the selected media types, CORS, HEAD, OPTIONS, and write-failure
  behavior from the wire-contract resolution;
- add the small checked-in `interpreter/testdata` fixture and the routine
  `httptest` matrix defined by ticket 007.

`interpreter` owns endpoint behavior only. Do not create a listener, parse
server flags, or implement staged process shutdown here.

## Acceptance criteria

- [ ] Handler tests cover every decoding form, prepared-query validation,
      admission result, transaction-start failure, one transaction per
      admitted request, pre-footer transaction corruption, streaming
      completion, and response write failure.
- [ ] Handler tests pin the 400, 429, 504, 500, and 200 classifications and
      valid selected-format closure after post-output failures.
- [ ] Tests cover selected XML, JSON, and valid JSONP content types, CORS,
      HEAD, and OPTIONS without duplicating lower-level serialization goldens.
- [ ] No request can create unbounded concurrent body parsing or query
      execution work under the configured limits.
- [ ] `gofmt`, `go build ./...`, `go vet ./...`, `go test ./...`, and required
      race-enabled concurrency tests pass.

## Remediation

The first review requires these corrections before closure:

- Honor form-body `jsonp` for JSON output, not only URL query parameters.
- Add the full handler matrix: all decoding forms and precedence, admission
  saturation outcomes, transaction lifecycle and corruption, streaming and
  write failures, status classification, selected XML/JSON/JSONP, CORS, HEAD,
  and OPTIONS.
- Port the pre-output XHTML error document faithfully from
  `basic_formats.cc:32-75` and `web_output.cc:224-240`, including doctype,
  language attributes, meta element, and error framing.
- Cite C++ file and line ranges in ported-behavior doc comments. Record any
  remaining deliberate wire difference in `PLAN.md`.
- Cover malformed QL/XML, static errors, invalid JSONP, and ignored `info`,
  `debug`, and `redirect` parameters. Emit one C++-framed diagnostic paragraph
  per parse/static error. Log response write failures while canceling work, and
  add the missing CORS and write-idle source citations.
- Suppress all malformed-HEAD error payloads and give OPTIONS the XML selected
  content type. Add a real preparation-gate saturation test that proves 429,
  and log the underlying read-transaction start failure.
- Flush every response write through `http.ResponseController` while its
  write-idle deadline is active. Test blocked-output deadline release, plus
  timeout and cancellation after selected output starts, each with a 200 and
  a closed selected-format document.
- For an empty POST, emit the ticket-002 whitespace-only diagnostic. Apply the
  idle deadline and flush to XHTML error writes too. Add the missing timeout
  and post-output context-cancellation closure tests.

The current review is `/tmp/pi-wayfinder-review-Gx92LN/report.md`; read it
before implementation. It still finds the empty-POST diagnostic, unflushed
pre-output XHTML writes, and missing post-output timeout/cancellation tests.

## Blocked by

- Ticket 018 - Build output formats and JSON serialization.
- Ticket 019 - Build immutable prepared queries.
- Ticket 020 - Build engine cancellation and checked transactions.
- Ticket 021 - Finalize streamed engine output before its footer.

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Implemented the `interpreter` HTTP handler with bounded preparation and execution admission, request decoding, streamed selected XML/JSON output, XHTML pre-output errors, CORS, HEAD, OPTIONS, JSONP, and transaction lifecycle handling. Fixed empty POST diagnostics and added post-output cancellation and deadline closure tests.

## Files Changed
- interpreter/interpreter.go - HTTP handler, decoding, admission, streaming, error framing, and write-idle behavior.
- interpreter/interpreter_test.go - HTTP request, response, and error contract tests.
- interpreter/interpreter_internal_test.go - lifecycle, admission, write, and cancellation/deadline tests.
- interpreter/testdata/small.osm - small OSM handler test fixture.
- PLAN.md - interpreter implementation status.

## Acceptance Criteria
- [x] Handler tests cover every decoding form, prepared-query validation, admission result, transaction-start failure, one transaction per admitted request, pre-footer transaction corruption, streaming completion, and response write failure.
- [x] Handler tests pin the 400, 429, 504, 500, and 200 classifications and valid selected-format closure after post-output failures.
- [x] Tests cover selected XML, JSON, and valid JSONP content types, CORS, HEAD, and OPTIONS without duplicating lower-level serialization goldens.
- [x] No request can create unbounded concurrent body parsing or query execution work under the configured limits.
- [x] `gofmt`, `go build ./...`, `go vet ./...`, `go test ./...`, and required race-enabled concurrency tests pass.

## Notes
Checks passed: `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, `go test ./engine/`, and `go test -race ./interpreter`.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied. The handler has bounded preparation and execution gates, parses once through `PreparedQuery`, uses one transaction for an admitted execution, streams selected XML/JSON output, and covers the required decoding, admission, transaction, write-failure, post-output closure, CORS, HEAD, and OPTIONS cases. This satisfies: “No request can create unbounded concurrent body parsing or query execution work under the configured limits.”

## Standards
No standards violations found.

## Build and Test
Passed locally: `gofmt -d interpreter`, `git diff --check`, `go build ./...`, `go vet ./...`, `go test ./...`, `go test -race ./...`, `go test ./ql/ -run TestColonShape`, and `go test ./engine/`.
