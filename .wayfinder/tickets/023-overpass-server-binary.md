---
id: 023
title: "Build the overpass server binary"
labels: [wayfinder:build]
parent: 001
status: open
assignee:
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

## Blocked by

- Ticket 022 - Build the interpreter HTTP handler.
