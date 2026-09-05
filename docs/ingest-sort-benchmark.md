# Disk-backed index-sort benchmark

This report measures the final ticket 035 implementation on 2026-09-05. The
input was `/home/ersin/src/overpass-go/nz.osm.pbf`, 402,091,726 bytes, with
55,977,205 nodes, 4,657,659 ways, and 49,523 relations. It is a real New
Zealand extract, not synthetic input.

Host: 12th Gen Intel Core i7-1260P, Linux 7.0.0-31-generic, Go 1.26.7. The
input, output databases, and temporary run files used ext4 on
`/dev/mapper/ubuntu--vg-ubuntu--lv`; no run files used tmpfs. Each row has one
repetition. Results can vary with page cache state, background activity, and
bbolt file allocation. `/usr/bin/time -v` measured the full process. Heap was
not sampled, so the Go heap column is unavailable. RSS includes Go heap, bbolt
mappings, dirty pages, and other process memory.

| loader | sort memory | elapsed | peak RSS | Go heap | database bytes | temporary disk peak |
| --- | ---: | ---: | ---: | --- | ---: | ---: |
| captured pre-sort format-4 binary | whole input | 3:28.89 | 6,389,804 KiB | unavailable | 9,217,372,160 | 0 |
| final external sort | 64 MiB | 5:04.25 | 2,094,060 KiB | unavailable | 9,217,372,160 | 1,914,166,144 bytes |
| final external sort | 512 MiB | 4:45.22 | 2,725,832 KiB | unavailable | 9,217,372,160 | 1,520,055,292 bytes |

The temporary peaks are sampled measurements, not asserted bounds. A sampler
ran `du -sb` every 0.2 seconds over the complete per-run temporary directory,
so it includes all three indexes and both input and output generations during
an intermediate merge. Short-lived changes between samples can be missed; the
reported resolution is 0.2 seconds. The implementation removes the directory
when the writer closes or aborts.

The shared sort budget now sets each active index chunk to about one third of
that budget. Thus 64 MiB makes about 21 MiB chunks and 512 MiB makes about
170 MiB chunks. The way index has about 63.3 million 16-byte keys (about
966 MiB before run-local deduplication). At 64 MiB it makes more than 32 runs
and needs an intermediate merge pass. At 512 MiB it makes about six runs and
merges directly. The larger budget therefore reduces temporary disk and time;
it is not an idle 512 MiB reservation. It also raises measured RSS, as expected.
The sort budget bounds aggregate in-memory index-key capacity only. It does
not bound bbolt pages, merge readers, Go runtime memory, or RSS.

Commands, with one repetition each:

```sh
go build -o /tmp/overpass-external-sort ./cmd/overpass
/usr/bin/time -v -o /tmp/baseline.time /tmp/overpass-baseline \
  -data /home/ersin/src/overpass-go/nz.osm.pbf \
  -index /var/tmp/nz-baseline-final.db
/usr/bin/time -v -o /tmp/external64.time /tmp/overpass-external-sort \
  -data /home/ersin/src/overpass-go/nz.osm.pbf \
  -index /var/tmp/nz-external64-final.db -index-memory 64MiB \
  -index-temp /var/tmp/overpass-sort-bench-final/external64
/usr/bin/time -v -o /tmp/external512.time /tmp/overpass-external-sort \
  -data /home/ersin/src/overpass-go/nz.osm.pbf \
  -index /var/tmp/nz-external512-final.db -index-memory 512MiB \
  -index-temp /var/tmp/overpass-sort-bench-final/external512
```

The original `/tmp/overpass-baseline` binary was captured before the sort
change from the format-4 working tree. Both loaders were compiled binaries;
`go run` was not used for a measured loader.

Data equivalence was checked with a streaming logical SHA-256 over every key
and value in all primary and secondary buckets (`nodes`, `ways`, `relations`,
`nodes_by_quadtile`, `way_by_node`, and `rel_by_member`). Each database had
177,113,192 records and this digest:

```text
294e84d88d914d4e71e0c83f2a32c3bc345dcc29377094f460f48630cbc3c0de
```

This checks logical stored data rather than bbolt file bytes.
