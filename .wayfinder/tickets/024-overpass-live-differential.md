---
id: 024
title: "Build the Overpass live differential command"
labels: [wayfinder:build]
parent: 001
status: closed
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

## Failed review findings

- Classify malformed public sentinel responses as
  `INFRASTRUCTURE_FAILURE`, not `DATA_MISMATCH`.
- Validate the manifest boundary exactly against the frozen PBF header bbox,
  not only by checking that one sentinel lies inside it. A different box that
  contains the sentinel must still produce `DATA_MISMATCH`.
- XML normalization must compare every top-level node or reject multiple root
  elements. It must not silently ignore a second top-level element.
- Rewrite `README.md` in Simplified Technical English. Remove the authorship
  and “loved” prose, and use valid `#` shell comments instead of `//`.
- Quote RFC3339 values in every QL `[date:"..."]` setting. Unquoted values
  stop at the first hyphen and cause parser errors. Add validation or tests
  that prepare every manifest query so invalid exact query text cannot pass.
- The named history probe must be a valid query that both endpoints accept and
  whose successful result differs because the local store has only current
  versions. Do not use unsupported `timeline(...)`, which makes the local
  endpoint return 400 and becomes an implementation difference.
- On successful review, close the ticket with a `## Resolution` and add its
  decision line to the map.

## Blocked by

- Ticket 016 - One command turns an extract into a database.
- Ticket 023 - Build the overpass server binary.

## Resolution

Built `cmd/overpass-diff` as an explicit manual release gate. It validates the
frozen PBF header, hash, timestamp, boundary, local database identity, and
sentinels before it sends semantic queries. It then compares local and public
XML or JSON responses in sequence, applies only exact known-absence rules, and
writes complete artifacts for each warning or failure. Routine builds and
tests do not contact the network.
