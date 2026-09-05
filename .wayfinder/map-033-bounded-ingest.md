---
id: 033
title: "Bound ingestion sorting memory"
labels: [wayfinder:map]
status: closed
---

## Goal

Implement external merge sorting for database ingestion and measure its memory,
time, and disk costs against the current loader.

## Tickets

- Completed: [Disk-backed ingestion sorting and benchmarks](tickets/034-external-ingest-sort.md)
- Completed: [Review fixes and measurements](tickets/035-external-sort-review-fixes.md)

## Decisions so far

- Keep the database format and query results unchanged. The sort budget is not
  a process RSS limit.
- Implemented shared-budget external sorting with bounded merge fan-in and
  disk-backed run bookkeeping. Default key budget is 512 MiB.
- Real NZ single-run measurements: baseline 3:28.89 / 6.09 GiB RSS;
  64 MiB sort budget 5:04.25 / 2.00 GiB; 512 MiB 4:45.22 / 2.60 GiB.
  All six primary/secondary buckets have identical logical contents.
  See docs/ingest-sort-benchmark.md for commands and limits.
- Independent review confirmed external-sort fixes and clean CI. Its remaining
  tracker finding is resolved; unrelated shared-tree module/release changes
  remain outside this work and were not reverted or committed here.
