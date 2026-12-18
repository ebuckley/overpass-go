# Overpass API compatibility

`overpass-go` implements the Overpass query engine for a current-version
OpenStreetMap or imported Overture Maps extract. The engine accepts Overpass QL and XML and produces
XML or JSON, including JSONP. The upstream C++ golden corpus, storage
conformance tests, and package tests define the supported behavior.

This page records the principal implementation limits and deliberate
behavior differences. Package documentation records details of individual
statements and evaluators. See the [historical rewrite plan](../PLAN.md) for
the original decisions, test results and source references.

## Data and history

- A database stores one current version per element. `timeline`, `compare`,
  historical snapshots, augmented diffs, and incremental replication updates
  are unavailable. `retro` runs its body against the current data when its
  timestamp is valid. Historical `date` and `from` settings do not select a
  historical snapshot.
- `newer` and `changed` compare the current element timestamp. `changed` with
  `auto` or no timestamp requires the missing history subsystem.
- OSM XML and PBF retain version, timestamp and user name. They discard `uid`,
  `changeset`, `visible` and `action`. `out meta` omits numeric user and
  changeset IDs. `uid()` and `changeset()` return empty strings. User filters
  compare user names and UID arguments against the stored user string, and
  `touched` has the same behavior as `last`.
- The PBF reader supports raw and zlib blobs, dense and ordinary nodes, ways
  and relations. Other compression formats are unsupported. Way geometry
  uses referenced nodes. Optional `LocationsOnWays` coordinates are ignored.
- Overture data is mapped into OSM-shaped elements and tags. Use the imported
  source tags to query features, and `overture:id` for the source identity. See
  the [README](../README.md) for import and query examples.

## Areas and geometry

- Implicit areas are closed ways in the element store. `area` tag queries can
  select those closed ways, and area filters and `is_in` use implicit geometry.
  There is no prepared-area database for relation-derived areas or area-ID
  lookups. `(area:<ref>)` and `id-query type="area"` return no results.
- `make-area` constructs a single closed ring from input ways and stores the
  result in a named set. It does not persist an area. Its simple ring builder
  cannot construct arbitrary multipolygons or self-intersecting areas.
  `return-area="no"` produces an empty result set.
- `map_to_area` and `pivot` support the way and relation area ID conventions.
  `map_to_area` produces area identifiers without tags or rings. The C++
  node-pivot ID convention is absent.
- Geometry evaluation and output have focused tests. Upstream fixtures cover
  only part of geometry behavior, particularly geometry output serialization
  and `poly` with self-intersections. See `engine`, `geometry`, and `geomstore`
  tests for coverage.

## Query language and output

- `local`, `ll` and `llb` are unavailable. `for` groups elements by a value,
  but the runtime-value expression `.into.val` is unavailable.
- The QL evaluator parser lacks the C++ return-type checker and some static
  element-context checks. A query with the wrong evaluator kind can produce a
  runtime result instead of a static error. A tag lookup without a current
  element can use the first element of its named input set.
- The QL lexer does not decode `\uXXXX` escapes. XML syntax errors use Go's XML
  parser messages, and some text between child elements is accepted where
  upstream rejects it. See the `ql` and `xmlquery` package documentation for
  the exact differences.
- Multiple positive tag predicates on one key use independent AND conditions.
  A negated bare-key predicate selects elements without that key. The
  upstream `Filters too weak` diagnostic and chunk progress reporting are
  absent.
- Result sets use a single unindexed bucket, so `out qt` has ID order. Count
  output includes areas even without a prepared-area database. CSV, custom
  and popup output formats are unavailable.
- Query resource limits count elements rather than measuring allocated bytes.

## Storage and execution contracts

- Each `store.Transaction` scan yields elements in ascending ID order. A
  `store.Selection` is a conservative candidate hint. The store can return
  extra elements, but it must include every possible match. Statements apply
  the final query predicates. Spatial range encoding belongs to the backend.
- The in-memory transaction can scan all elements. The bbolt backend supports
  ID lookups, reverse-membership indexes, and node quadtile postings. Bbox
  selection for ways and relations still scans. The node index falls back to
  a full scan when its work budget or index validity requires it.
- The current database format is version 4. A rebuild from the source extract
  is required for older formats. See [ADR 0002](adr/0002-record-valued-node-quadtile-postings.md).
- A bbolt read transaction covers one query and is used by one goroutine at a
  time. Close it after execution. Returned element data must outlive that
  transaction, including strings decoded from memory-mapped pages.
- Ingestion streams elements into a writer. The CLI builds a temporary
  database and replaces the destination only after the reader and writer
  succeed. The sort-memory budget bounds index-key buffers. It does not bound
  total process memory. See the [ingestion benchmark](ingest-sort-benchmark.md).
- Prepared queries can run repeatedly and concurrently with separate
  transactions and resource managers. Cancellation and deferred store errors
  reach the caller. The engine closes streamed output with an error remark
  when execution fails and the output writer is still usable.

## HTTP service

`overpass-server` exposes `/api/interpreter`. It selects the output format
from the query, supports bounded admission and execution, and opens one
database for its lifetime. The Explorer, changelog, license and agent guide
are served separately from the interpreter API. Replacing the database file
on disk requires a server restart. `/api/status`, `/api/kill_my_queries`, `/api/timestamp`, and `/api/map` are
unavailable, as are the upstream per-IP fairness and slot accounting policy.

The [README](../README.md) describes the live differential and pinned Overpy
acceptance tests. Use [GitHub issues](https://github.com/ebuckley/overpass-go/issues)
for proposed changes to these limits and new compatibility findings.
