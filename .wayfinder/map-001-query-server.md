---
id: 001
title: "Map: the queryable server"
labels: [wayfinder:map]
status: open
---

# Map: the queryable server

## Destination

An `/api/interpreter` endpoint that a real Overpass client can use: a Go
package plus `cmd/overpass-server`, serving a static, offline-built database,
answering in XML and in JSON, honouring `[timeout:]` and `[maxsize:]` and a
bounded number of queries at once, at one-machine scale.

Reached when a real client library runs its own queries against the binary and
gets what it expects, and when the same query gives the same document here and
at the public instance over the same data.

## Notes

- **Domain**: a from-scratch Go rewrite of the Overpass API query engine. Read
  `CLAUDE.md` first, then the phase list of `PLAN.md`. The C++ sources are in
  `../Overpass-API/src/overpass_api/`; the HTTP layer of the C++ is
  `src/overpass_api/frontend/` (`web_output.cc`, `cgi-helper.cc`) and
  `src/overpass_api/dispatch/` (`osm3s_query.cc`, `dispatcher.cc`).
- **Skills every session should consult**: `grilling` and `domain-modeling`
  by default; `codebase-design` when the question is where a seam goes;
  `research` for a ticket labelled `wayfinder:research`.
- **This map plans, it does not build.** Each ticket resolves a decision. The
  build is a hand-off, and it follows `PLAN.md`'s own convention: a status
  entry per phase, and every divergence from the C++ written down.
- **The engine below is finished and must stay finished.** 503+ `engine`
  cases compare byte-for-byte against C++ output. No decision on this map may
  move one of them without saying so out loud.
- **Answer with the C++ when you can.** Where a contract is in doubt, the C++
  source and its fixtures are the authority, not a reading of the wiki.

## Decisions so far

<!-- one line per closed ticket, then zoom the link -->

- [Name the destination](map-001-query-server.md): the queryable server, not
  the library and not the whole deployment. `/api/interpreter` only, XML and
  JSON, in-process limits and concurrency, static data, library plus binary.
  The charting session's five scoping answers, kept here because they have no
  ticket of their own:
  - **Data** is static, built offline; ingestion is being planned elsewhere.
  - **Endpoints**: `/api/interpreter` alone.
  - **Formats**: XML and JSON; CSV is out.
  - **Limits**: `[timeout:]`, `[maxsize:]` and bounded concurrency in
    process; no per-IP slots or rate limiting.
  - **Acceptance**: `httptest` cases, an opt-in live differential against the
    public instance, and a real client working against the binary.

- [The settings bbox is parsed and then ignored](tickets/017-global-bbox.md):
  settings now hold a validated bbox from either QL or XML, and each `query`
  adds the matching `bbox-query` constraint. The bbox limits only `query`, as
  in C++, and does not add top-level `<bounds>` output.

- [What is /api/interpreter's wire contract?](tickets/002-interpreter-http-contract.md): This report uses sibling checkout commit `a0db4f392f744d5e1304331edbf542ef6d6ce2fa` as the authority. I read all sources named by ticket 002. I also traced request decoding and each registered output handler because the named CGI entry point delegates those parts. Live checks used `https://overpass-api.de/api/interpreter` on 2026-08-29; that instance identified itself as Overpass API `0.7.62.11 87bfad18`. Live behavior is corroboration, not authority.

- [What does the C++ JSON output format actually emit?](tickets/003-json-output-format.md): This report uses sibling checkout commit `a0db4f392f744d5e1304331edbf542ef6d6ce2fa`. The C++ source is the authority. I read all files named by ticket 003, the linked ticket 002, the JSON escaping helper, the output interface, `print.cc`, and the interpreter suite generator and runner. I also inspected the current Go `Handler`, XML port, print path, and data-model divergences. I did not change the repository.

- [Where does the HTTP seam go?](tickets/005-http-seam.md): add a top-level
  `interpreter` package whose `New` function returns an `http.Handler`. The
  binary owns one database, and each admitted request owns one read
  transaction. Add an immutable prepared-query seam to `engine` and a request
  context to `engine.Options`. Validate before admission, then stream the
  selected format without buffering the complete response.

- [How does a running query get stopped, and how many run at once?](tickets/004-cancellation-and-concurrency.md):
  use cooperative cancellation with bounded checkpoints through
  `resource.Manager`, a checked transaction adapter, and incremental
  retained-space charging. The HTTP layer uses bounded preparation and
  execution gates, a bounded queue, request and shutdown cancellation, idle
  write deadlines, and staged drain-then-cancel shutdown. The binary defaults
  to 2 active queries, 8 queued queries, and 30-second queue, write-idle, and
  graceful-drain periods, followed by a 5-second cancellation drain.

- [Who chooses the output format, and when?](tickets/006-format-negotiation.md):
  query preparation selects XML or JSON once and exposes an `output.Format`
  before success headers. Unsupported formats and invalid JSONP return 400
  XHTML; HTTP `Accept` does not select or override the format.

- [How is the server tested, and how is the live differential gated?](tickets/007-acceptance-harness.md): This resolution defines two separate acceptance instruments:

- [Which real client is the bar, and what does it demand?](tickets/008-real-client-bar.md): The real-client acceptance bar is **`overpy==0.7`**. The dependency must use this exact PyPI version. The corresponding upstream tag is commit `1f10a27f3fff20b5bf4d34c99a394f1db7229da2`.

- [What shape is cmd/overpass-server?](tickets/009-server-binary.md): This resolution uses the decisions in tickets 004 and 005 as constraints. It also uses the current `cmd/overpass`, `engine.Options`, `resource.Manager.SetLimitCeiling`, and `boltstore.Open` behavior. No repository files were changed.

- [Build output formats and JSON serialization](tickets/018-output-formats-json.md):
  added closed XML and JSON formats, C++-compatible JSON and JSONP handlers,
  shared format selection, and typed pre-output diagnostics.

- [Build immutable prepared queries](tickets/019-prepared-query.md): Implemented immutable prepared QL and XML queries. Preparation parses once, snapshots diagnostics, records the selected XML or JSON format, and normal execution creates a fresh selected handler. Prepared execution no longer exposes the shared statement tree; caller-supplied handlers remain available through `RunWithHandler`.

- [Build engine cancellation and checked transactions](tickets/020-engine-cancellation-and-checked-transactions.md): Added bounded cancellation checkpoints to geometry trace evaluation and unindexed parent-membership fallback loops. Added focused cancellation and cleanup tests, and updated the plan status.

- [Finalize streamed engine output before its footer](tickets/021-engine-streaming-finalization-and-error-parity.md): Added pre-footer transaction error checking for streamed XML and JSON output. Caught execution errors now use C++ `runtime error: ` framing. Resource quota remarks use the C++ sentence structure, with tests for error precedence and document closure.

- [Build the interpreter HTTP handler](tickets/022-interpreter-http-handler.md): Implemented the `interpreter` HTTP handler with bounded preparation and execution admission, request decoding, streamed selected XML/JSON output, XHTML pre-output errors, CORS, HEAD, OPTIONS, JSONP, and transaction lifecycle handling. Fixed empty POST diagnostics and added post-output cancellation and deadline closure tests.

- [Build the overpass server binary](tickets/023-overpass-server-binary.md): Implemented the `overpass-server` command lifecycle and corrected database shutdown ownership. Normal and cooperative shutdown now wait for request transactions before database close; only forced shutdown leaves a blocked close in the background.

- [Build the Overpass live differential command](tickets/024-overpass-live-differential.md): Added the manual `overpass-diff` gate with frozen-data preflight, sequential local and public comparisons, strict structural checks, narrow known-absence rules, and complete failure artifacts.

- [Build the pinned Overpy acceptance runner](tickets/025-overpy-acceptance-runner.md): Added an explicit, pinned Overpy 0.7 acceptance runner. It checks the fixture way JSON response, recursion node order and coordinates, plus an XML node response through a separately started local server.

## Not yet specified

- **`/api/status`, `/api/kill_my_queries`, `/api/timestamp`, `/api/map`.**
  Out of the destination for now, but `/api/status` may be pulled back in:
  Overpass Turbo and `osmtogeojson` poll it, so the real-client ticket can
  promote it if the client it picks demands it. `/api/map` is one query
  behind a different contract, and it closes the loop that `cmd/overpass`'s
  own doc comment opens by telling people to curl the public instance.
- **Scale: a region-sized database.** Every statement full-scans and there is
  no tile index, so "ten million will not fit" (`PLAN.md`, the real-data
  slice). A server that answers correctly over a `map?bbox=` extract may be
  unusable over a country. What that costs is now asked on
  [Map: the New Zealand slice](map-010-nz-ingest.md), whose spike measures
  it. Whether a tile index or a better `Selection` hint is the answer stays
  unticketed until that table is read.
- **The engine absences a real client will meet.** No `uid`/`changeset` in
  the loader, no version history, no prepared area database. A country-sized
  store reaches them first, and map-010 records what it adds to the list.
  Each one is a
  visible difference from a live answer, and the live differential harness
  will find them. Whether any of them has to be closed for the destination is
  a question for after the first diff, not before.
- **Operability.** Structured logs, metrics, a health endpoint, a container
  image. Graceful shutdown is the exception and is inside the destination,
  because it is entangled with cancellation and the worker pool.

## Out of scope

- **The write path**: minute diffs, `update_from_dir`, attic storage, area
  generation. The data is static and is built offline, and the ingestion of
  it is planned on [Map: the New Zealand slice](map-010-nz-ingest.md). A
  writer beside readers is the dispatcher's shared-memory problem, which is
  a different destination.
- **CSV output.** `[out:csv(...)]` changes what `out` means — fields, a
  header row, separators — so it reaches into the statement layer rather than
  sitting behind `output.Handler`. It is a rounding error in real traffic.
- **The dispatcher's fairness policy**: per-IP slots, rate limiting, the
  two-tier slot-and-seconds accounting, killing a query by id. That is policy
  for a public instance under hostile traffic, and `/api/status` is its
  report. In-process limits are correctness and stay in scope; fairness is a
  deployment concern with its own shape.
- **A local C++ instance as an acceptance gate.** Considered and refused
  while charting: standing one up is real work, and the live differential
  plus a real client covers the contract details it would have proved.
