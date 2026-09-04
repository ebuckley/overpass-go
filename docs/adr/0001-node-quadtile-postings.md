# ADR 0001: Node quadtile postings

## Status

Superseded by ADR 0002, 2026-09-04.

## Context

The old coarse-cell node index cannot use the C++ quadtile range contract.
Spatial selection is only a candidate step. It must not omit a node, and it
must keep ascending ID iteration after it selects candidates.

## Decision

Bolt format version 3 stores one empty-value posting per valid node:

`quadtile(4, big-endian) || node-id(8, big-endian)`

The primary node record stays in the ID-keyed `nodes` bucket. Readers compile
conservative bbox hints to normalized half-open quadtile ranges. They collect
posting IDs, sort them, remove duplicates, then read primary records in
ascending ID order.

A fixed work budget uses a full node scan for broad, wrapped, polar, invalid,
absent, or incomplete indexes. The writer creates a fresh database. It writes
the node count and the completion marker in its final committed metadata
transaction. A present marker without its posting bucket is malformed. An
absent marker makes the index incomplete and causes a full scan.

Ways and relations still scan. Their C++ parent postings are deferred.

## Consequences

Posting keys do not duplicate variable-size primary records. A read pays range
cursor work, ID sorting, and primary seeks. Broad queries can fall back to a
sequential scan with deterministic behavior. Format version 2 databases need
a fresh rebuild; `nodes_by_cell` is not retained.
