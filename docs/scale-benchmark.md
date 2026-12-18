# Country-scale synthetic storage benchmark

Historical measurement from 2026-08-30 using the coarse-cell index.

56.0 M nodes, 4.66 M ways, 49.5 k relations from `store/synth`, against the
200,000-node baseline of `selectivity_test.go`. 2026-08-30, 12th Gen Intel
Core i7-1260P, 16 threads, 30 GB of memory, NVMe, Go 1.25.5, Linux 7.0.
Command used for the historical measurement (the current test uses the newer
store implementation):

```sh
OVERPASS_SCALE_NODES=55977205 OVERPASS_SCALE_DIR=/var/tmp/overpass-scale \
    go test ./store/boltstore/ -run TestTheFiveCosts -timeout 4h -v
```

| cost | 200,000 nodes | 55,977,205 nodes | growth |
|---|---|---|---|
| 1 ingest, wall time | 0.626 s | 221.0 s | 353x |
| 1 ingest, peak heap | 109 MB | 5,635 MB | 51.6x |
| 1 file size | 36 MB | 6,976 MB | 193x |
| 2 full node scan | 0.014 s | 12.894 s | 901x |
| 2 per node | 72 ns | 230 ns | 3.2x |
| 3 city-sized bbox | 0.4 ms, 381 nodes | 126 ms, 112,419 nodes | 318x |
| 4 geometry, 2,000 ways | 0.016 s | 0.051 s | 3.1x |
| 4 per node reference | 596 ns | 1,873 ns | 3.1x |
| 5 recursion, 2,000 nodes, index | 0.003 s | 0.018 s | 6.4x |
| 5 recursion, the full scan it replaces | 0.010 s | 4.440 s | 432x |
| 5 index against scan | 3.6x | 242x | |

The synthetic generator uses uniform-random IDs and coordinates. Real OSM data
has spatial and ID locality, so these values do not predict real-data costs.
These measurements predate quadtile postings and the disk-backed index sort.

The test compares both sizes in one run and checks relative costs for the full
scan, geometry reads, and reverse-membership index. Its default large dataset
has four million nodes. The country-sized run requires several gigabytes of
disk. Create the directory selected by `OVERPASS_SCALE_DIR` on a disk-backed
filesystem before running it. `-short` skips the timed test.

See the [original analysis](https://github.com/ebuckley/overpass-go/blob/d34afa224df3ec50a83292dd5c787436ef351b19/PLAN.md#L3552-L3695) for the historical interpretation.
