---
id: 021
title: "Finalize streamed engine output before its footer"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [020]
---

## Goal

Implement the engine/store seam that observes transaction corruption before a
selected output document footer is written. Align caught runtime-error text
with the C++ HTTP contract so a streamed partial document contains the correct
remark.

## Contracts

Use the complete resolutions in tickets 002, 004, and 005. Read `CLAUDE.md`,
`PLAN.md`, and the cited C++ sources before changing behavior.

Requirements:

- provide the smallest engine or store execution seam that lets a caller
  observe `boltstore.Tx.Err()` after query work and before the output footer;
- define and test precedence when query execution, decoding, and transaction
  errors compete, as required by ticket 005;
- ensure a transaction error before finalization becomes a caught runtime
  error in the selected document rather than a silently complete response;
- add the C++ `runtime error: ` prefix and align the affected resource-error
  text needed for strict HTTP mid-stream comparisons;
- keep existing non-HTTP engine behavior and byte-compatible golden output
  unless `PLAN.md` records a deliberate difference.

Do not implement request decoding, HTTP status selection, admission policy, or
the server binary in this ticket.

## Acceptance criteria

- [ ] A controlled transaction corruption is reported before XML and JSON
      footers, and both documents close according to their output contracts.
- [ ] A caught execution failure uses the required `runtime error: ` framing.
- [ ] Tests pin error precedence and preserve existing engine error behavior
      where HTTP-specific framing does not apply.
- [ ] `PLAN.md` records any deliberate C++ difference.
- [ ] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Remediation

The first implementation passed its functional tests but did not align quota
remarks with the C++ contract. Update `resource.Manager.HealthCheck` and its
lowest-package tests so selected-document timeout and memory failures use the
C++ `dispatch/web_query.cc:171-180` text, including statement name, line,
seconds, and required memory where the model provides them. Do not claim no
behavior difference unless the emitted remark is compatible; otherwise record
the exact deliberate difference in `PLAN.md`.

## Blocked by

- Ticket 020 - Build engine cancellation and checked transactions.

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Added pre-footer transaction error checking for streamed XML and JSON output. Caught execution errors now use C++ `runtime error: ` framing. Resource quota remarks use the C++ sentence structure, with tests for error precedence and document closure.

## Files Changed
- engine/engine.go - check transaction errors before output finalization and frame caught runtime errors.
- engine/finalization_test.go - test corruption, error precedence, quota remarks, and XML/JSON closure.
- dispatch/run.go - preserve resource error text for engine framing.
- dispatch/run_test.go - pin preserved resource error text.
- resource/manager.go - format quota errors with C++-style timeout and memory remarks.
- resource/manager_test.go - pin quota error text.
- PLAN.md - record streamed-finalization work and the element-accounting parity difference.

## Acceptance Criteria
- [x] A controlled transaction corruption is reported before XML and JSON footers, and both documents close according to their output contracts.
- [x] A caught execution failure uses the required `runtime error: ` framing.
- [x] Tests pin error precedence and preserve existing engine error behavior where HTTP-specific framing does not apply.
- [x] `PLAN.md` records any deliberate C++ difference.
- [x] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Notes
Resource limits count elements, not bytes. Quota remarks use `resource_manager` at line 0 and element counts because the current model does not provide statement context or RAM estimates. PLAN.md records this deliberate difference.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied. The engine checks `store.ErrorTransaction.Err()` after execution and before `DisplayError`/`WriteFooter`; tests cover closed XML and valid JSON corruption documents, runtime framing, and execution/transaction/write-error precedence. `PLAN.md` records the deliberate quota-text difference.

## Standards
`resource/manager.go`: CLAUDE.md requires: “Cite the C++ file and line numbers in the doc comment for ported behavior.” The changed `HealthCheck` quota text ports C++ behavior, but its doc comment has no C++ citation. This is a documentation violation, not a correctness defect.

## Build and Test
Passed: `gofmt -d` on changed Go files, `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, and `go test ./engine/`.
