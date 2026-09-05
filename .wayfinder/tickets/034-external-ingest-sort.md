---
id: 034
title: "Disk-backed ingestion sorting and benchmarks"
labels: [wayfinder:build]
parent: 033
status: closed
assignee:
blocked-by: []
---

## User request

Implement external merge sorting for loading data, and benchmark it. Current
NZ ingestion approaches 6 GB RSS for a 9 GB database.

## Work

Read repository instructions and behavior sources. Preserve ALL existing dirty
changes: the current working tree already contains format-4 record-valued node
postings, docs, tests, and PLAN entries. Baseline must be this working tree,
not HEAD (which has a different database format). Capture a baseline binary
before edits. Do not revert or commit unrelated user changes.

Replace the three whole-input index key buffers in store/boltstore.Writer with
bounded external sorting. Sort/deduplicate fixed-record chunks, spill runs to
disk, then merge in ascending order directly into index buckets. Deduplicate
across runs. Continue fetching node values from the primary bucket; do not
buffer all variable-size node records. Preserve arbitrary input order, schema,
commit batching, error reporting, and atomic CLI replacement.

Expose a documented WriterOptions/NewWriterWithOptions (or equally small
interface) with sort memory bytes and temporary directory, and CLI flags
-index-memory and -index-temp. Keep NewWriter source-compatible. Prefer a
bounded default (512 MiB is a starting point). Define zero/invalid options and
unit parsing. Budget must be shared across ALL three index buffers, not applied
independently. Bound merge fan-in, descriptors, and run bookkeeping for large
inputs. Avoid whole-buffer growth copies. Keep merge buffers valid through
bbolt Put/commit according to actual bbolt ownership rules. Include cleanup on
Close, Abort, spill/merge failures; preserve first-error behavior. Use actual
disk for benchmarks, not tmpfs. Document memory budget versus total heap/RSS.

## Acceptance and measurement

- Tests force small budgets and multiple merge passes, compare all primary and
  secondary contents against a large-budget/no-spill path, with shuffled input,
  duplicates, empty indexes, and keys at record/run boundaries.
- Test invalid options, file I/O failure, truncated runs, cleanup, repeated
  Close/Abort, and CLI failure preserving the old destination where practical.
- Pin bounded sort allocations deterministically; the existing marginal-memory
  test does not prove bounded memory after this change.
- Run store conformance, engine integration/golden tests, and ./ci.sh clean.
- Benchmark current baseline against new loader on identical data and hardware.
  Find a local NZ PBF if available and run country-scale ingestion if feasible;
  otherwise clearly label synthetic data and limits. Include at least two
  memory budgets, elapsed time, peak RSS, heap where available, database bytes,
  and temporary disk peak or a clearly identified measured/derived substitute.
  Validate resulting data, not binary file equality. Do not promise a particular
  RSS reduction without measurement. Record commands, input, repetitions, and
  observed costs in a benchmark report under docs/ and summarize in PLAN.md.
- No database format change or unrelated query optimization.

## Design caution

External sorting removes whole-input key retention, but bbolt mmap resident
pages and transaction allocations remain. GOMEMLIMIT is not an RSS cap.
Bounded fan-in can require extra passes and extra temporary disk; report this
rather than assuming one write/read per record for all configurations.

## Resolution

Implemented and corrected through ticket 035. The final independent review
confirmed bounded run enumeration, shared key capacity, raw-bucket tests, and
identical logical data across all three real NZ databases. CI passed at 87.3%
coverage. Measurements and commands are in docs/ingest-sort-benchmark.md.

The review's remaining tracker findings are resolved here and in the map.
Unrelated module-path and release edits are present in the shared working tree;
these are not part of this ticket and were not reverted or committed here.
