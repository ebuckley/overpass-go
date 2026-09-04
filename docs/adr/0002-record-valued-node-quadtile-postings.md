# Record-valued node quadtile postings

## Status

Accepted, 2026-09-04.

## Context and decision

Selective node queries spend most of their CPU time on one ID-keyed bbolt
lookup per quadtile candidate. Bolt format version 4 therefore stores the
encoded node as the value of each `quadtile || node ID` posting. Spatial reads
restore ascending node-ID order and decode these values directly. The
ID-keyed `nodes` bucket remains for `NodeByID` and ascending full scans.

## Consequences

Node records exist in two buckets and old databases require a rebuild. The
writer avoids a second variable-size heap buffer: it sorts fixed-size posting
keys, then copies values from the ID-keyed bucket while it writes the spatial
index. Interrupted or incomplete indexes still use the primary full scan.
Ways and relations keep their existing layouts. Fixed NZ measurements found
15-20% faster populated-city reads, but 20% slower broad reads, 56% slower
ingestion, 10% higher peak RSS, and a 23% larger file. The trade-off is less
favorable than the original 1.5 to 2 times city-speed hypothesis.
