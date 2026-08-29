---
id: 016
title: "One command turns an extract into a database"
labels: [wayfinder:build]
parent: 010
status: open
assignee:
blocked-by: [015]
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
