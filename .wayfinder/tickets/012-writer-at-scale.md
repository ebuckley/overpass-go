---
id: 012
title: "The writer holds a country in a bounded amount of memory"
labels: [wayfinder:build]
parent: 010
status: closed
assignee:
blocked-by: [011]
---

## What to build

Make the streaming writer survive 180 million keys. Two changes, both of
which may change only the size and the speed of the database and never one
element of its content.

**Commit at intervals.** One bbolt write transaction holds every dirty page
until it commits, and the cost is superlinear — 1 M keys 0.97 s and 0.24 GB,
4 M keys 4.1 s and 0.90 GB, 8 M keys 16.4 s and 2.17 GB. New Zealand is
about 180 million keys across the six buckets, so one transaction is
impossible. A smaller batch is faster *and* smaller: at 8 M keys throughout,
committing every 500 k costs 5.0 s and 0.19 GB, against every 2 M at 8.9 s
and 0.78 GB. The batch size is a measured constant of the package and is not
a caller's option, because a caller who changes it can put the cliff back.

**Buffer and sort the three scattered indexes.** The element buckets are
keyed by id and arrive in id order, so they are free. `nodes_by_cell`,
`way_by_node` and `rel_by_member` are keyed by something else and arrive
scattered. Measured over 8 M 16-byte keys, batched at 1 M and sorted within
each batch, a scattered insert cost 14.5 s and 1.01 GB of file against 4.0 s
and 0.26 GB ascending — 3.6 times the time and 3.9 times the file, because a
scattered insert splits pages and `FillPercent = 1.0` stops helping. At 63.3
million keys that is about 8 GB of file for one index.

So each index is collected and sorted before it is written. The buffer is
one flat `[]byte` seen as fixed-size records and sorted in place, not a
slice of slices: 63 million rows of slice header cost about 3 GB before one
key byte. For the country that is about 1.6 GB of buffer and about 48 s of
sorting. A radix pass would cut the sort and is not done now.

The doc comment must give the memory ceiling of the writer, because a buffer
which grows with the input is the fault of `MemTransaction` in a smaller
coat.

Source: `SPEC-nz-ingest.md`, "The streaming writer". User story 13.

## Acceptance criteria

- [x] The writer commits at a measured interval which is a package constant
      and is not exposed to a caller — `commitInterval = 500_000`, unexported,
      pinned by `TestTheCommitIntervalIsNotExposed`
- [x] The three index buckets are buffered as flat fixed-size records,
      sorted in place, and written in ascending order — `recbuf.go` and
      `Writer.writeIndex`
- [x] The doc comment states the memory ceiling of the writer in bytes per
      element of each kind — 12 per node, 16 per way node reference, 17 per
      relation member
- [x] Everything ticket 011 pinned still passes unchanged: `storetest.Run`,
      the 503 `engine` cases, the sorted-against-shuffled equality
- [x] A test pins that memory does not grow with the number of elements
      written, at two sizes — `TestWriterMemoryStaysUnderTheDocumentedCeiling`.
      It measures the *marginal* cost against the documented ceiling and not a
      ratio between the two sizes; a ratio is scale invariant and admits the
      linear fault the ceiling exists to catch. Confirmed by mutation: a writer
      which keeps its nodes fails at 6.17 against an allowance of 2.5, where
      the real one pays 0.70. The word "peak" is gone: the instrument is the
      live heap, which is what a writer *keeps*.
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [x] A `PLAN.md` status entry — "The writer at scale, and the synthetic
      country", 2026-08-30

## Blocked by

- [A store can be written one element at a time](011-sink-and-streaming-writer.md)
