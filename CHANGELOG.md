# Changelog

## v0.1.0 — Unreleased

First release of `overpass-go`, an independent Go implementation of the
Overpass API query execution engine for OpenStreetMap data. It provides an
embeddable library, a local query command, and an HTTP interpreter service.

### Query engine

- Execute Overpass QL and Overpass XML queries with XML or JSON output,
  including JSONP, geometry, bounds, and center output.
- Select nodes, ways, and relations by ID, tags, bounding box, polygon, or
  proximity. Global query bounding boxes are applied during execution.
- Traverse element membership with recursion; combine and process sets with
  union, difference, loops, and conditional statements.
- Evaluate expressions, aggregators, and geometry operations; construct
  derived elements with `make` and `convert`; work with query-local areas
  and implicit areas from closed ways.
- Embed the engine through `RunQL` and `RunXML`, or parse once with
  `PrepareQL` and `PrepareXML` and run the prepared query repeatedly.
- Cancel queries through Go contexts and enforce query timeouts and
  element-count limits. Streamed XML and JSON documents close with runtime
  error remarks when execution fails and the output writer remains usable.

### Data loading and storage

- Read OSM XML and PBF extracts, query them in memory, or build a persistent
  bbolt database. Save and load snapshots for repeated in-memory use.
- Stream extract ingestion into persistent storage, with reverse-membership
  indexes for parent lookups and node quadtile postings for spatial selection.
- Build indexes with disk-backed merge sorting and a shared sort-memory
  budget. Configure the budget and temporary directory with `-index-memory`
  and `-index-temp`; the default sort budget is 512 MiB. This budget limits
  index-key buffers, not total process memory.

### Commands and HTTP service

- `overpass`: load extracts, build databases, and execute local queries.
- `overpass-server`: serve an existing database at `/api/interpreter`, with
  GET, form POST, and raw QL/XML requests, CORS support, and JSONP validation.
  Includes bounded concurrency and queueing, request and write timeouts,
  cancellation, and graceful shutdown.
- `overpass-diff`: compare a local server with a public Overpass service using
  a pinned New Zealand extract and query manifest, retaining failure artifacts.

### Distribution and validation

- Release packaging for Linux, macOS, and Windows on amd64 and arm64, with all
  three commands, SHA-256 checksums, license notices, and a source archive
  containing vendored Go dependencies and build scripts.
- GitHub Actions and a shared local `./ci.sh` gate for builds, vet, lint, tests,
  and a minimum of 85% repository-wide statement coverage.
- Compatibility tests based on upstream C++ output fixtures, shared storage
  conformance tests, and a separate pinned Overpy acceptance runner.
- AGPL-3.0-or-later licensing for the library and commands, with attribution
  to the original Overpass API project.

### Requirements and compatibility

- Source builds require Go 1.26.7 or later. Packaged binaries do not require
  a Go installation.
- The persistent database uses format version 4. Rebuild databases from
  earlier development builds that use older formats from the source extract;
  there is no in-place migration.
- This release does not provide full upstream Overpass API compatibility.
  Storage holds one current version per element, without historical versions
  or a prepared-area database. Historical comparisons and `timeline` are
  unavailable; metadata output omits `uid` and `changeset`.
- CSV, custom, and popup output formats are unavailable. Resource limits use
  element counts rather than upstream byte-based memory accounting.
- The HTTP command serves `/api/interpreter` only. It opens a fixed database
  and does not reload it when the file at that path is replaced.

See [PLAN.md](PLAN.md) for detailed implementation status and deliberate
compatibility differences, and the [ingestion benchmark](docs/ingest-sort-benchmark.md)
for measured memory, disk, and loading-time trade-offs.
