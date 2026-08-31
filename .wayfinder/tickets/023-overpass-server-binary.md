---
id: 023
title: "Build the overpass server binary"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [022]
---

## Goal

Build `cmd/overpass-server`: a behavior-free process boundary that opens one
existing read-only database, mounts the interpreter handler, configures the
HTTP server, and translates process signals into the staged shutdown decided
by ticket 009.

## Contracts

Use the complete resolution in ticket 009 and the cancellation and admission
contracts in ticket 004. Read `CLAUDE.md`, `PLAN.md`, and the cited sources
before changing behavior.

Requirements:

- implement validated flags and the documented defaults for database path,
  listener, limits, admission, and timeouts;
- open the database once at startup, fail before listening when it is invalid,
  and close it on listener-creation failure and shutdown;
- mount only `/api/interpreter` through `interpreter.New` without duplicating
  HTTP request behavior;
- implement first-signal graceful drain, cancellation drain, forced connection
  close, and second-signal immediate escalation;
- preserve one database handle and one transaction per handler request; do not
  add hot reload, ingestion, migration, or another query-execution path;
- add command and lifecycle tests required by ticket 009.

## Acceptance criteria

- [ ] Flag validation and defaults, startup database failures, and bind-failure
      cleanup are tested.
- [ ] Tests prove one process-lifetime database, no path-based hot reload, and
      transaction and permit cleanup through shutdown paths.
- [ ] First and second signal behavior, graceful completion, forced
      cancellation, connection close, and bounded process exit are tested.
- [ ] Network read, idle, and refreshed write-idle deadlines are tested without
      making write idle a total response deadline.
- [ ] `gofmt`, `go build ./...`, `go vet ./...`, `go test ./...`, and required
      race-enabled concurrency tests pass.

## Failed review finding

The bind-failure cleanup test must observe that `run` closed its database.
Opening the same database read-only does not prove closure because bbolt permits
concurrent read-only opens. Use an effective closure assertion.

Normal and cooperative shutdown must wait for `DB.Close` after request
transactions close. Only the non-cooperative forced-close path may abandon a
blocked close to keep process exit bounded. Test both behaviors.

## Blocked by

- Ticket 022 - Build the interpreter HTTP handler.

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Implemented the `overpass-server` command lifecycle and corrected database shutdown ownership. Normal and cooperative shutdown now wait for request transactions before database close; only forced shutdown leaves a blocked close in the background.

## Files Changed
- cmd/overpass-server/main.go - server flags, database/listener lifecycle, endpoint mounting, and staged signal shutdown.
- cmd/overpass-server/main_test.go - lifecycle, cleanup, deadline, and signal tests.
- PLAN.md - recorded the server binary status and database-close behavior.

## Acceptance Criteria
- [x] Flag validation and defaults, startup database failures, and bind-failure cleanup are tested.
- [x] Tests prove one process-lifetime database, no path-based hot reload, and transaction and permit cleanup through shutdown paths.
- [x] First and second signal behavior, graceful completion, forced cancellation, connection close, and bounded process exit are tested.
- [x] Network read, idle, and refreshed write-idle deadlines are tested without making write idle a total response deadline.
- [x] `gofmt`, `go build ./...`, `go vet ./...`, `go test ./...`, and required race-enabled concurrency tests pass.

## Notes
Passed: `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, `go test ./engine/`, and `go test -race ./...`.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied.

## Standards
No standards violations found.

## Build and Test
Passed: `gofmt -d` on changed Go files, `git diff --check`, `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./ql/ -run TestColonShape`, `go test ./engine/`, `go test -race ./...`, and `go test -count=20 ./cmd/overpass-server ./interpreter`.
