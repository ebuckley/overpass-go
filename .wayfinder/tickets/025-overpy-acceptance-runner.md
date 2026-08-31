---
id: 025
title: "Build the pinned Overpy acceptance runner"
labels: [wayfinder:build]
parent: 001
status: open
assignee:
blocked-by: [022, 023]
---

## Goal

Build the explicit real-client acceptance runner for `overpy==0.7`. It must
query a separately started `cmd/overpass-server` against the checked-in
interpreter fixture database and prove that Overpy can reconstruct a realistic
way geometry response.

## Contracts

Use the complete resolution in ticket 008. Read `CLAUDE.md`, `PLAN.md`, and
the ticket's inspected client behavior before changing implementation.

Requirements:

- check in an exact `overpy==0.7` dependency pin and a Python acceptance
  script with an explicit command to run it;
- configure `overpy.Overpass` with the local `/api/interpreter` URL of a
  separately started server; Go tests must not install, run, or manage Python;
- use fixture-derived exact IDs, bbox, node order, and coordinates once the
  interpreter fixture exists;
- run the required raw-POST JSON way-and-recursion query and verify the
  expected way, ordered node IDs, and node coordinates;
- run the XML node smoke query through the same client;
- verify only the required element identities and data, not unavailable `uid`
  or `changeset` fields.

Do not add `/api/status`, broaden the acceptance bar to a browser client, or
turn this runner into an ordinary test-suite dependency.

## Acceptance criteria

- [ ] The runner uses exactly `overpy==0.7` and passes against a separately
      started local server and its checked-in fixture database.
- [ ] The JSON case proves tag selection, bbox selection, settings, way
      output, and downward recursion through actual Overpy parsing.
- [ ] The XML case proves a selected node through actual Overpy parsing.
- [ ] The runner is explicit and offline except for the local server; normal
      Go build and test commands neither install Python nor run the script.
- [ ] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Blocked by

- Ticket 022 - Build the interpreter HTTP handler.
- Ticket 023 - Build the overpass server binary.
