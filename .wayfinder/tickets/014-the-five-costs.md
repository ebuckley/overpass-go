---
id: 014
title: "The five costs of a country-sized store"
labels: [wayfinder:build]
parent: 010
status: closed
assignee:
blocked-by: [013]
---

## What to build

The gate of this map. Fill a synthetic store of the size of New Zealand and
measure five costs, each one reported beside the same cost at 200,000 nodes.
Report the table. **No further work on this map starts until the table is
read.**

Nobody knows what a country-sized store costs to read. There is no tile
index, so every statement full-scans. The only read measurements which exist
are over 200,000 nodes in a file which fits in the page cache.
Extrapolation gives about 2.1 s for one full node scan of New Zealand, but
that number comes from conditions which do not hold at 7.6 GB, and it could
be ten times worse.

The list is fixed and the spike does not grow past it:

| # | measures | why it is on the list |
|---|---|---|
| 1 | ingest: wall time, peak memory, file size | proves the batching and the index buffers |
| 2 | full node scan of 56 M | the floor under every statement |
| 3 | a city-sized bbox | the cell index doing its job |
| 4 | a geometry read over ways | one tree descent per node reference, the likeliest cliff |
| 5 | an upward recursion | the `way_by_node` seek against the full scan it replaces |

The measurement stays in the repository as a test, so that a later change
which puts a cliff back is caught. Its prior art is
`store/boltstore/selectivity_test.go` in every way: the subject is the cost,
the timed half is skipped by `-short`, the tolerance is a ratio against a
baseline measured in the same run and never an absolute time, and there is a
deterministic half which needs no big store.

There is deliberately **no threshold**. A bar invented before the
measurement is a bar argued past after it. The spike ends at the table.

The table goes into `PLAN.md`, so that the next person does not measure it
again. Then the table is read, and it decides one thing: whether the next
work is the ingest of ticket 015, or spatial indexing instead.

Source: `SPEC-nz-ingest.md`, "The scale test". User stories 1, 3–11.

## Acceptance criteria

- [x] All five costs measured at country scale and at 200,000 nodes —
      56.0 M nodes through `synth.Country`, 221 s of ingest
- [x] The five reported as one table, growth ratio and absolute figure both —
      `report`, and the table is in `PLAN.md`
- [x] The measurement lives in `store/boltstore` beside `selectivity_test.go` —
      `scale_test.go`
- [x] The timed half is skipped by `go test -short`
- [x] Tolerances are ratios against a baseline measured in the same run. Cost
      5 goes further and measures the scan it replaces in the same run too,
      through a wrapper which hides `ParentIndex`
- [x] A deterministic half runs without the big store —
      `TestTheCitySelectionIsSelective`, which pins that the box of cost 3 is
      neither refused by `store.WithinBbox` nor past the bail-out of
      `nodesInBbox`. Either fault would report the cell index as free while
      it did nothing
- [x] The table is written into `PLAN.md` with the date and the machine
- [x] The locality caveat of ticket 013 is repeated where the table is read —
      in `PLAN.md`, in the file comment, and printed under the table itself
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean

## What the table said

No cliff. The four costs with an index behind them are within a small factor
of the baseline per element, and both indexes beat the scans they replace by
*more* at the country than at the baseline — the city box by 100 times, the
upward recursion by 242. The one bad number is the full node scan, 12.9 s
against an extrapolation of 2.1 s, and it is the simplification this rewrite
already records: there is no tile index, so every statement scans.

Two things the spike found which were not on the list:

- The ingest's peak heap is 5.6 GB, where `boltstore.Writer` prices its index
  buffers at about 1.6 GB. The buffers are the floor and not the total —
  `recBuf` grows by a quarter, and encoded elements are allocated faster than
  they are collected. `writer.go` now says so.
- The database is 7.0 GB from a 402 MB extract, about 17 times, two thirds of
  it the three index buckets.

**The gate opens.** The next work is the ingest of ticket 015 and not spatial
indexing.

## Blocked by

- [A country-sized source with no download and no network](013-synthetic-country.md)

## Status

Closed 2026-08-30. `PLAN.md`, "The five costs of a country-sized store".
