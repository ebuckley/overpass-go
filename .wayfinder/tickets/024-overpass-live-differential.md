---
id: 024
title: "Build the Overpass live differential command"
labels: [wayfinder:build]
parent: 001
status: open
assignee:
blocked-by: [016, 023]
---

## Goal

Build `cmd/overpass-diff`, the explicit manual release gate that compares a
separately running local server with the public Overpass interpreter over a
frozen New Zealand extract.

## Contracts

Use the complete resolution in ticket 007. Read `CLAUDE.md`, `PLAN.md`, and
the cited C++ sources before changing behavior.

Requirements:

- accept explicit local PBF, local interpreter URL, and public interpreter URL
  inputs; never contact the network through ordinary builds or tests;
- check in the frozen-data manifest and representative query manifest required
  by ticket 007, including data identity, sentinels, exact query text, formats,
  comparison modes, and narrow known-absence rules;
- verify PBF size, SHA-256, replication timestamp, local `osm_base`, and
  sentinel identity before semantic comparison;
- run public cases sequentially, save raw responses, compare status and
  selected content type, structurally normalize XML and JSON only as allowed,
  and report the first meaningful difference;
- classify outcomes as `DATA_MISMATCH`, `INFRASTRUCTURE_FAILURE`,
  `IMPLEMENTATION_DIFFERENCE`, or `KNOWN_ABSENCE` and use the required exit
  behavior;
- write timestamped raw, normalized, machine-readable, and human-readable
  artifacts for every failure and known absence.

Do not make this command a Go test, use an unpinned latest extract, or update
expected values or allowlists automatically.

## Acceptance criteria

- [ ] The command performs all preflight checks before semantic queries and
      stops with `DATA_MISMATCH` on identity failure.
- [ ] XML and JSON comparison preserves all non-approved differences and
      reports structural paths with useful context.
- [ ] Network and public-service failures are distinct from local
      implementation differences.
- [ ] An ordinary `go build ./...` and `go test ./...` make no network call.
- [ ] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Blocked by

- Ticket 016 - One command turns an extract into a database.
- Ticket 023 - Build the overpass server binary.
