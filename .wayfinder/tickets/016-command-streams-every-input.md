---
id: 016
title: "One command turns an extract into a database"
labels: [wayfinder:build]
parent: 010
status: closed
blocked-by: [015]
assignee: ersin
---

## What to build

The destination of this map, from the user's side:

```sh
overpass -data new-zealand-latest.osm.pbf -index nz.db
overpass -data nz.db 'node[amenity=cafe](-41.30,174.76,-41.28,174.79); out;'
```

`-index` streams for every input form. The current shape of `cmd/overpass` —
read everything into memory, then perhaps write it, then perhaps query it —
is the thing which does not scale, and a bypass beside it would leave it in
place. With the sink, every input form is one reader and one sink, and the
sink is either an in-memory store, to query at once, or the streaming
writer, for `-index`. So the size of an extract is limited by disk and not by
memory.

A PBF input is detected by its content, as the snapshot and the database
forms already are: a person does not say which format it is. A PBF file
cannot arrive on stdin, because its blob structure is read as a stream but
its header must be read first; whether a stream is acceptable is decided
when the reader is written.

With `-v`, the element counts and the elapsed time go to stderr, so that the
progress of a long ingest can be seen.

`-index` keeps the guarantee it has now: a failed run leaves the old
database or the new one, and never half of either. A later query must not
read a part of a country and call it a country.

Nothing new is learned to query the result: the same command, the same
flags.

Source: `SPEC-nz-ingest.md`, "The command". User stories 22, 25, 26, 27, 28,
29.

## Acceptance criteria

- [ ] Every input form goes through one reader and one sink; the
      read-everything-then-write path is gone and not bypassed
- [ ] `-index` never holds the extract in memory, for XML, PBF and snapshot
      input alike
- [ ] A PBF file is detected by its content, with no flag
- [ ] An extract is converted with no query given
- [ ] The database is queried by the same command and the same flags
- [ ] `-v` reports element counts and elapsed time on stderr
- [ ] A failed ingest leaves no half-written database, and a test pins it by
      failing part-way through
- [ ] The `cmd/overpass` doc comment shows the two commands of the
      destination
- [ ] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [ ] A `PLAN.md` status entry which records the real counts of the extract
      as a baseline, and the absences a country-sized store reaches first

## Blocked by

- [An OSM PBF file can be read into a sink](015-pbf-reader.md)

## Resolution

Implemented and reviewed by `wayfinder-work` in isolated subprocesses.

### Implementer report

## Completed

Implemented content-detected streaming ingest for XML, PBF, and snapshot inputs. `-index` now writes through a temporary database and atomically replaces the destination. Added verbose counts, elapsed time, and command integration tests.

## Files Changed

- `cmd/overpass/main.go` - Added unified reader/sink ingest, PBF detection, streaming indexing, and atomic replacement.
- `cmd/overpass/main_test.go` - Added command-level ingest, query, verbose output, and partial-failure tests.
- `store/pbf/pbf.go` - Added non-consuming PBF content detection.
- `store/pbf/pbf_test.go` - Tested PBF detection.
- `store/boltstore/writer.go` - Added late metadata updates and writer abort support.
- `store/boltstore/writer_test.go` - Tested late `osm_base` updates.
- `PLAN.md` - Recorded completion, real New Zealand counts, and known country-scale absences.

## Acceptance Criteria

- [x] Every input form goes through one reader and one sink; the read-everything-then-write path is gone and not bypassed
- [x] `-index` never holds the extract in memory, for XML, PBF and snapshot input alike
- [x] A PBF file is detected by its content, with no flag
- [x] An extract is converted with no query given
- [x] The database is queried by the same command and the same flags
- [x] `-v` reports element counts and elapsed time on stderr
- [x] A failed ingest leaves no half-written database, and a test pins it by failing part-way through
- [x] The `cmd/overpass` doc comment shows the two commands of the destination
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [x] A `PLAN.md` status entry which records the real counts of the extract as a baseline, and the absences a country-sized store reaches first

## Notes

PBF input requires a file named by `-data`; stdin PBF input returns an error. Existing tracker and `.pi` worktree changes were not modified as part of the implementation.

### Reviewer verdict

VERDICT: PASS

## Spec
All criteria satisfied.

## Standards
No standards violations found.

## Build and Test
Passed:

- `go build ./...`
- `go vet ./...`
- `go test -count=1 ./...`
- `go test ./ql/ -run TestColonShape`
- `go test ./engine/`
- `git diff --check`
