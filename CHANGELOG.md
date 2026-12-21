# Changelog

## v0.1.0 — Unreleased

First release of `overpass-go`, an independent Go implementation of the
Overpass API query execution engine for OpenStreetMap and Overture Maps data.
It provides an embeddable library, a local query command, an HTTP interpreter
service, and an interactive map explorer.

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
- Import Overture Places from GeoJSON sequences or download and index all 15
  Overture feature types across six themes for New Zealand directly from
  GeoParquet. Source IDs and properties remain available in element tags.
- Optionally include OpenStreetMap bus routes and their dependencies in the
  New Zealand Overture database. Pin an Overture release for repeatable
  imports, resume downloads, and atomically replace the database after a
  successful build.

### Commands and HTTP service

- `overpass`: load extracts, build databases, and execute local queries.
- `overpass-server`: serve an existing database at `/api/interpreter`, with
  GET, form POST, and raw QL/XML requests, CORS support, and JSONP validation.
  Includes bounded concurrency and queueing, request and write timeouts,
  cancellation, and graceful shutdown.
- Explore the loaded database in a browser with an embedded map, query editor,
  saved query tabs, map-bound searches, examples, and map, table, and JSON
  views. Inspect element tags and geometry, follow members, download results,
  and share links that reproduce a query and map view.
- Use Show on map in table details to frame and highlight a mapped element.
- Load Explorer scripts and styles from versioned URLs so cached files
  from a previous deployment cannot break the page layout.
- Switch between saved queries at the top of Explorer. Use Query to edit
  beside a map preview. Run the query to return to Map, Table, or JSON.
  Select any table cell to see the same tags and attributes as on the map.
- Compare results in compact table rows. Search for tag columns, choose
  which ones to show, and share the selection in a link. Select an element
  to read its full tags. The results filter now searches names, IDs, and tags.
- Use offline map backgrounds or configure an OSM-compatible raster tile
  provider. The explorer also serves a query and link guide at `/llms.txt`.
- Open the changelog from the Explorer menu at `/changelog`. The page
  renders the release history embedded in the server binary, so it matches
  the deployed build.
- Open the GitHub repository and software license from the Explorer menu.
  The license page credits the original Overpass API and links to the source
  archive for published server releases.
- `overpass-diff`: compare a local server with a public Overpass service using
  a pinned New Zealand extract and query manifest, retaining failure artifacts.

### Distribution and validation

- Release packaging for Linux, macOS, and Windows on amd64 and arm64, with all
  three commands, SHA-256 checksums, license notices, the changelog, and a
  source archive containing vendored Go dependencies and build scripts.
- Include the changelog from the build's source snapshot in GitHub release
  notes and as a separate SHA-256-verified download.
- Deploy the server on an ARM64 Linux host with a systemd service. A Linux
  update script checks for new Overture releases and restarts the server
  after a successful database replacement.
- Deploy successful main releases automatically to the OCI host, with
  checksum verification, service health checks, and rollback on failure.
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
- The HTTP command opens a fixed database and needs a restart to open a
  replacement database.

See [compatibility](https://github.com/ebuckley/overpass-go/blob/main/docs/compatibility.md)
for current limitations and behavior differences, and the
[ingestion benchmark](https://github.com/ebuckley/overpass-go/blob/main/docs/ingest-sort-benchmark.md)
for measured memory, disk, and loading-time trade-offs.
