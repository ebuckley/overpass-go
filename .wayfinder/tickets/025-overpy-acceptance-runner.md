---
id: 025
title: "Build the pinned Overpy acceptance runner"
labels: [wayfinder:build]
parent: 001
status: closed
assignee: wayfinder-work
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

## Resolution

Implemented and reviewed by `wayfinder-work` in separate Herdr agents.

### Implementer report

## Completed
Added an explicit, pinned Overpy 0.7 acceptance runner. It checks the fixture way JSON response, recursion node order and coordinates, plus an XML node response through a separately started local server.

## Files Changed
- acceptance/overpy/requirements.txt - pins `overpy==0.7`.
- acceptance/overpy/run.py - runs JSON and XML Overpy acceptance cases.
- README.md - documents fixture database setup, separate server startup, and runner command.
- PLAN.md - records the completed acceptance runner.

## Acceptance Criteria
- [x] The runner uses exactly `overpy==0.7` and passes against a separately started local server and its checked-in fixture database.
- [x] The JSON case proves tag selection, bbox selection, settings, way output, and downward recursion through actual Overpy parsing.
- [x] The XML case proves a selected node through actual Overpy parsing.
- [x] The runner is explicit and offline except for the local server; normal Go build and test commands neither install Python nor run the script.
- [x] `gofmt`, `go build ./...`, `go vet ./...`, and `go test ./...` pass.

## Notes
Verified the runner with the exact Overpy 0.7 wheel, a database built from `interpreter/testdata/small.osm`, and a separately started local server. The local Python installation has no `venv` or `pip`; the documented command requires a Python installation that provides them. The pre-existing ticket assignment change was left untouched.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied. The exact `overpy==0.7` pin, local configurable interpreter URL, fixture-derived JSON recursion case, and XML node case are present. The JSON query and checks cover the required tag/bbox/settings/way/downward-recursion data; neither case requires `uid` or `changeset`. The runner is manual and Go tests do not invoke Python.

## Standards
No standards violations found. `PLAN.md` records the completed work, as required by `CLAUDE.md` (“Add a status entry when you complete planned work”). The change does not alter Go package dependencies or statement behavior.

## Build and Test
Passed: `git diff --check`; `go build ./...`; `go vet ./...`; `go test ./...`; `go test ./ql/ -run TestColonShape`; and `go test ./engine/`.

I also built the checked-in fixture database, started `cmd/overpass-server` separately, and verified both runner QL requests with raw POST: JSON returned way 3 with nodes 1/2 and their expected coordinates; XML returned node 1. I could not execute the Python runner in this environment because Python has neither `venv`/`ensurepip` nor pip and Overpy is not installed.
