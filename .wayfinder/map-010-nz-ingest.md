---
id: 010
title: "Map: the New Zealand slice"
labels: [wayfinder:map]
status: closed
---

# Map: the New Zealand slice

## Destination

A person downloads `new-zealand-latest.osm.pbf` from Geofabrik, runs one
command, and gets a database. Memory grows with one element and not with the
file. The person then queries that database with the same `cmd/overpass` and
the same flags they use today, and gets the document the engine gives from
any other data source.

```sh
overpass -data new-zealand-latest.osm.pbf -index nz.db
overpass -data nz.db 'node[amenity=cafe](-41.30,174.76,-41.28,174.79); out;'
```

Reached when that pair of commands works on a machine which cannot hold the
extract in memory, and when the cost of reading the result is written down.

## Notes

- **The spec is `SPEC-nz-ingest.md`** in the repository root. It holds the
  measurements, the user stories and the decisions. These tickets do not
  repeat it; each one names the sections it is built from.
- **This map builds.** map-001 plans and hands off; this map is the other
  kind. Tickets carry `wayfinder:build`, which is new vocabulary here.
- **`PLAN.md` is the record.** Each ticket writes its own status entry when
  it closes. There is no separate documentation ticket.
- **The engine below is finished and must stay finished.** The 503 `engine`
  cases compare byte-for-byte against C++ output. Not one expected file may
  move.
- **The spike was the gate, and it is open.** Ticket
  [The five costs of a country-sized store](tickets/014-the-five-costs.md)
  ended at a table, which is in `PLAN.md`. It said no cliff, so the ingest
  tickets go ahead and spatial indexing stays off this map.

## Decisions so far

<!-- one line per closed ticket, then zoom the link -->

- [Name the destination](map-010-nz-ingest.md): ingest of a country-sized
  extract, which map-001 named as "planned elsewhere". One new format, the
  one Geofabrik publishes. The scale question is asked first and answered
  with a measurement, not with a threshold argued after the fact.
- [A store can be written one element at a time](tickets/011-sink-and-streaming-writer.md):
  `store.Sink` is the write counterpart of `store.Transaction`, and
  `boltstore.Writer` is its file-backed implementation. A `Put` reports
  nothing and the first fault arrives at `Close`; ascending order is a hint
  which changes only the size and the speed. `Create`, `LoadOSMXML` and
  `store.Load` are now the convenient in-memory form of the streaming one,
  so no call site moved, and the whole corpus runs a third time over a
  database no `MemTransaction` took part in.
- [The writer holds a country in a bounded amount of memory](tickets/012-writer-at-scale.md):
  a write transaction commits every 500,000 keys, which is a measured
  constant of the package and not a caller's option, and the three scattered
  indexes are collected as flat fixed-size records, sorted once, and written
  ascending. The ceiling is stated per element — 12 bytes per node, 16 per
  way node reference, 17 per relation member — and the case which pins it
  measures the *marginal* cost against that ceiling, because a ratio between
  two sizes is scale invariant and passes the very linear fault the ceiling
  exists to catch.
- [A country-sized source with no download and no network](tickets/013-synthetic-country.md):
  `store/synth` fills a `store.Sink` at the measured proportions of the
  extract and holds one element. `Country` is `Scaled` at the country's own
  node count, so one piece of code makes the baseline and the country. Every
  number it produces is read with its locality caveat: uniform-random ids
  give worse locality than real OSM data, so a good number is a lower bound
  and a bad one is not automatically a real failure.
- [The five costs of a country-sized store](tickets/014-the-five-costs.md):
  the gate, and it opens. No cliff — the four costs with an index behind
  them are within a small factor of the baseline per element, and both
  indexes beat the scans they replace by *more* at 56 M nodes than at
  200,000: the city-sized box by 100 times, the upward recursion by 242. The
  one bad number is the full node scan at 12.9 s, six times the
  extrapolation and not a hundred, and it is the simplification already on
  the record: no tile index, so every statement scans. The table is in
  `PLAN.md` with its date and its machine, and every number of it is read
  with the locality caveat above. The next work is the ingest of ticket 015
  and not spatial indexing.
- [An OSM PBF file can be read into a sink](tickets/015-pbf-reader.md):
  `store/pbf` is a hand-written protobuf wire reader with no new dependency.
  It reads raw and zlib blobs, dense and non-dense nodes, ways and relations,
  holds one primitive block, writes through `store.Sink`, and returns the
  header's replication timestamp as the `osm_base` stamp. Its hand-encoded
  dense fixture must equal the XML reader element by element and tag by tag;
  unsupported compression and the fields this data model cannot hold are
  recorded in `PLAN.md` and the package doc.

- [One command turns an extract into a database](tickets/016-command-streams-every-input.md):
  `cmd/overpass` detects XML, snapshot, database, and PBF input by content. An
  index build sends the reader directly to a temporary `boltstore.Writer` and
  atomically replaces the destination only after success, so ingest memory does
  not grow with the extract and a failed ingest cannot leave a partial store.
  `-v` reports counts and elapsed time, and the resulting database uses the
  existing query command and flags.

## Not yet specified

- **A tile index, and any change to how a statement scans.** Every statement
  full-scans and writes under `datatypes.UnindexedBucket`. This is the work
  which ticket 014 may promote to first place, and it is not on this map yet.
- **A better wide-bbox read path.** `store/boltstore` gives up on the cell
  index when it names more than a quarter of the nodes. The cursor-and-skip
  fix is recorded in `PLAN.md` for whoever needs it.
- **The prepared area database.** `area[name=…]` is the most common Overpass
  idiom and it finds nothing here. A country-sized store makes the absence
  visible; closing it is a different destination.

## Out of scope

- **The global `[bbox:…]` defect.** It is real, and a country-sized store is
  what makes it reachable, but it touches five statement-layer packages and
  no storage code. It is a ticket on map-001:
  [The settings bbox is parsed and then ignored](tickets/017-global-bbox.md).
- **Every other reader.** O5M, GeoJSON, a download inside the command.
- **Updates.** The store is written once and then only read, which is the
  assumption the whole storage seam is built on. Minute diffs and a write
  path beside readers are a different destination.
- **The real 402 MB extract as a test.** It changes every week and it needs
  the network. What it would prove, `PLAN.md` records better.
- **The four recorded absences**: no `uid` or `changeset`, no version
  history, no prepared area database, no JSON or CSV output. This work
  records what a country-sized store adds to the list; it closes none of
  them.
