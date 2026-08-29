---
id: 015
title: "An OSM PBF file can be read into a sink"
labels: [wayfinder:build]
parent: 010
status: closed
assignee:
blocked-by: [014]
---

## What to build

A new package which reads the OSM PBF interchange format into a
`store.Sink`. A person then downloads 402 MB instead of about 8 GB of the
same data as XML.

It is written by hand and adds no dependency: `compress/zlib` is in the
standard library, and the wire format needs only a varint reader,
length-delimited fields and packed repeated integers. This follows the
precedent of the hand-written codec of `store/boltstore`, which `PLAN.md`
priced at about 300 lines for the same reason — the C++ engine writes its
own codec too. The dependency rule of the storage seam holds: this package
is the only place which knows the format, as `store/boltstore` is the only
place which imports bbolt.

Two header fields are used. Field 5 is `Sort.Type_then_ID`, the file's own
claim that it ascends, which is what makes the writer's ordering hint pay.
Field 32 is `osmosis_replication_timestamp` — 1787862066, that is
`2026-08-27T20:21:06Z`, in the file which was decoded during the grilling
session. It becomes the `<meta osm_base>` stamp. Reading it is the exact
analogue of `peekOSMBase` on the XML path, and for the same stated reason: a
document made here and a document made by a public instance are then
comparable.

The reader drops `uid`, `changeset`, `visible` and `action`, which is what
`LoadOSMXML` drops, and for the reason its doc comment gives: this data
model has nowhere to put them.

**The dense-node encoding is the risk.** Ids, latitudes, longitudes and
timestamps are all delta-coded against the previous node, and the tags of
every node in a block are one flat array with a zero after each node's
pairs. An error of one in that walk moves the tags of every node after it
with no error raised. That is the failure mode `PLAN.md` already names for
the bbolt codec: silent corruption and not a panic. The test is arranged
against it — a small `.pbf` encoded by the test itself, and the same data as
OSM XML, read into two in-memory stores which must be equal element by
element and tag by tag. The fixture is encoded by the test and not checked
in as bytes, because that is the only way to make a *dense* node block on
purpose.

Source: `SPEC-nz-ingest.md`, "The PBF reader". User stories 19, 20, 21, 23,
24.

## Acceptance criteria

- [x] The package reads blobs, dense nodes, non-dense nodes, ways and
      relations into a `store.Sink`
- [x] No third-party dependency is added; `go.mod` gains nothing
- [x] It holds no more than one block
- [x] The replication timestamp of the header becomes the `<meta osm_base>`
      stamp, as `peekOSMBase` does on the XML path
- [x] `uid`, `changeset`, `visible` and `action` are dropped, and the doc
      comment says so
- [x] A hand-encoded fixture and the same data as OSM XML give two equal
      in-memory stores. The fixture contains: a dense block of several
      nodes, a node with tags and a node without, a way which names one node
      twice, and a relation with a member of each of the three types
- [x] A truncated or corrupt file gives an error and not a partial store
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [x] A `PLAN.md` status entry, with every divergence written down

## Blocked by

- [The five costs of a country-sized store](014-the-five-costs.md)
