---
id: 020
title: "Build engine cancellation and checked transactions"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: []
---

## Goal

Implement the engine and store execution controls decided by ticket 004. A
request context must stop query execution at bounded cooperative checkpoints,
and every store scan and lookup must participate without relying on each
statement author to remember a check.

## Contracts

Use the complete resolution in ticket 004. Read `CLAUDE.md`, `PLAN.md`, and
the cited C++ sources before changing behavior.

Requirements:

- add `Context context.Context` to `engine.Options`; nil means
  `context.Background()`;
- store the context in the request-local `resource.Manager` and make
  `HealthCheck` apply the precedence defined by ticket 004;
- add `diagnostics.CancellationError` with the specified stable messages and
  cause unwrapping, and recover it through `dispatch.RunTopLevel`;
- add a transaction adapter that checks each store scan and ID lookup while
  preserving optional transaction capabilities such as `store.ParentIndex`;
- add bounded checkpoints to the CPU-heavy statement, evaluator, geometry,
  sorting, filtering, serialization, and store paths identified in ticket 004;
- preserve query `[timeout:]` and `[maxsize:]` behavior and their resource
  errors;
- make cancellation, timeout, panic, and normal completion release all
  request-local execution resources.

Do not add the HTTP package, admission gates, server binary, or output-format
selection in this ticket.

## Acceptance criteria

- [ ] A canceled or deadline-expired context stops a running query through a
      bounded checkpoint and callers can identify its cause with `errors.Is`.
- [ ] Store scans and lookups check health without changing optional store
      interface behavior.
- [ ] Focused tests pin cancellation precedence, cancellation messages,
      bounded checks in representative long-running paths, and cleanup on all
      hard-error paths.
- [ ] Existing engine golden output remains unchanged for queries without
      cancellation.
- [ ] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Remediation

The prior review found unbounded paths that this implementation must close:

- Add checked `geometry.Trace` (and every related geometry path named by the
  review record) and call it from `evaluator.GeometryEndomorphism`.
- Check the nested reference/member loops in the unindexed `store.WaysByNode`
  and `store.RelationsByMember` fallbacks at the defined 256-iteration bound.
- Add focused cancellation tests for these paths. Retain the cleanup tests for
  resource errors and unexpected panics required by the original review.

## Blocked by

None - can start immediately.

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Added bounded cancellation checkpoints to geometry trace evaluation and unindexed parent-membership fallback loops. Added focused cancellation and cleanup tests, and updated the plan status.

## Files Changed
- engine/cancellation_test.go - test cleanup after hard errors and unexpected panics
- evaluator/geometry.go - pass manager checkpoints into geometry endomorphisms
- evaluator/cancellation_test.go - test checked trace cancellation
- geometry/algorithms.go - add checked trace processing
- store/checked.go - expose private adapter checkpoints to store fallback helpers
- store/store.go - checkpoint nested node-reference and relation-member scans
- store/checked_test.go - test 256-iteration fallback checkpoints
- PLAN.md - record trace and fallback checkpoint coverage

## Acceptance Criteria
- [x] A canceled or deadline-expired context stops a running query through a bounded checkpoint and callers can identify its cause with `errors.Is`.
- [x] Store scans and lookups check health without changing optional store interface behavior.
- [x] Focused tests pin cancellation precedence, cancellation messages, bounded checks in representative long-running paths, and cleanup on all hard-error paths.
- [x] Existing engine golden output remains unchanged for queries without cancellation.
- [x] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Notes
Also ran `go test ./ql/ -run TestColonShape` and `go test ./engine/`. Pre-existing unrelated working-tree changes were left untouched.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied. The checked trace and unindexed parent-membership loops now checkpoint at the 256-iteration bound, preserve normal trace results, and have focused cancellation tests. Existing cancellation, cause, precedence, checked-transaction, cleanup, and golden coverage remains in place.

## Standards
`.wayfinder/tickets/020-engine-cancellation-and-checked-transactions.md` remains `status: open`, has no `## Resolution`, and leaves its acceptance boxes unchecked. `.wayfinder/README.md` says: “A ticket is resolved by appending a `## Resolution` section to its file, setting `status: closed`, and adding one line to the map's Decisions so far.” This is tracking-process work, not a correctness defect.

## Build and Test
Passed: `gofmt -d` on changed Go files, `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, `go test ./engine/`, and `go test -race ./engine ./evaluator ./geometry ./store`.
