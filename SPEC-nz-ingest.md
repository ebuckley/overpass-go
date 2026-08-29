# Spec: the New Zealand slice — streaming ingest of a country-sized extract

Status: ready to build. Written 2026-08-29 out of a grilling session, whose
measurements are quoted below. Sequenced after
`TASK-storage-seam-followup.md` (done) and beside `.wayfinder/map-001`,
which plans the query server and which says ingestion is planned elsewhere.
This is that elsewhere.

Broken into tickets on `.wayfinder/map-010-nz-ingest.md` (011–016). The
global bbox defect, which this spec puts out of its own scope, is ticket 017
on map-001.

Read `CLAUDE.md` first. Write in ASD-STE100 Simplified Technical English.

## Problem Statement

A person who wants to try this engine on real data has one path today, and
that path stops at a city block. `cmd/overpass` reads an OSM XML extract into
`store.MemTransaction`, and `-index` writes a `store/boltstore` database from
that same in-memory store. Both hold the whole extract in memory before they
write one byte.

The New Zealand extract is 60,684,387 elements. Measured with
`runtime.ReadMemStats`, `MemTransaction` wants **12.4 GB** for it. On a
30 GB machine that store fits and nothing else does; on a smaller machine
the command is killed. So the answer to "can I query my own country?" is no,
and the cause is the shape of the ingest path and not the shape of the
engine.

The second half of the problem is that nobody knows what a country-sized
store costs to *read*. There is no tile index, so every statement does a
full scan (`CLAUDE.md`, the simplifications that apply everywhere). The only
read measurements that exist are over 200,000 nodes in a file that fits in
the page cache. Extrapolation gives about 2.1 s for one full node scan of
New Zealand, but that number comes from conditions which do not hold at
7.6 GB, and it could be ten times worse. A person must not be told to
download 402 MB to find that out.

## Solution

Two deliverables, in this order.

**First, a measurement.** Build the streaming writer, fill a synthetic store
of the size of New Zealand with it, and measure five costs against the same
five costs at 200,000 nodes. Report the table. The table says whether a
country-sized store is usable at all, and no further work is done until it
is read.

**Second, the ingest itself.** A person downloads
`new-zealand-latest.osm.pbf` from Geofabrik, runs one command, and gets a
database. Memory grows with one element, not with the file. Then the person
queries that database with the same `cmd/overpass` they already use, and
gets the same document the engine would give from any other data source.

```sh
overpass -data new-zealand-latest.osm.pbf -index nz.db
overpass -data nz.db 'node[amenity=cafe](-41.30,174.76,-41.28,174.79); out;'
```

## User Stories

**The measurement**

1. As a maintainer, I want the streaming writer built first, so that the
   scale question can be answered before more code depends on the answer.
2. As a maintainer, I want a synthetic source of 56 million nodes and 4.7
   million ways, so that the scale of New Zealand can be reached with no
   download and no network.
3. As a maintainer, I want the ingest cost of that source reported as wall
   time, peak memory and file size, so that the batching and the index
   buffers are shown to work at scale.
4. As a maintainer, I want the cost of one full node scan reported, so that
   I know the floor under every statement.
5. As a maintainer, I want the cost of a city-sized bbox scan reported, so
   that I know the cell index does its job at country scale.
6. As a maintainer, I want the cost of a geometry read over ways reported,
   so that I know what one tree descent per node reference costs in a file
   which is much bigger than the last one measured.
7. As a maintainer, I want the cost of an upward recursion reported, so that
   I know the `way_by_node` index is better than the full scan it replaces.
8. As a maintainer, I want each of the five costs shown beside the same cost
   at 200,000 nodes, so that the table shows the shape of the growth and not
   only an absolute time.
9. As a maintainer, I want the measurement to stay in the repository as a
   test, so that a later change which puts a cliff back is caught.
10. As a maintainer, I want that test to be skipped by `go test -short`, so
    that a routine test run stays fast.
11. As a maintainer, I want the table written into `PLAN.md`, so that the
    next person does not measure it again.

**The writer**

12. As a maintainer, I want a writer which takes one element at a time, so
    that a source which cannot be held in memory can still be written.
13. As a maintainer, I want the writer to commit at intervals, so that
    memory does not grow with the number of elements written.
14. As a maintainer, I want the writer to make the same database as the
    existing bulk load, so that no reader can tell which one wrote it.
15. As a maintainer, I want ascending order to be a hint and not a
    requirement, so that a hand-written fixture in a test is not an error.
16. As a maintainer, I want an unsorted source to give a correct database,
    so that only the size and the speed change and never the answer.
17. As a maintainer, I want the existing bulk-load entry point kept, so that
    the many test call sites which use it do not change.
18. As a maintainer, I want a write fault reported at the end and not at
    each element, so that the write methods stay simple.

**The reader**

19. As a user, I want to ingest a `.osm.pbf` file, so that I download 402 MB
    instead of about 8 GB of the same data as XML.
20. As a user, I want the ingest to add no third-party dependency, so that
    the engine keeps the one direct dependency it has today.
21. As a user, I want the extract's own replication timestamp used as the
    `<meta osm_base>` stamp, so that my document can be compared with a
    public instance's document.
22. As a user, I want a PBF file to be detected by its content, so that I do
    not have to say which format it is.
23. As a user, I want the same four fields dropped as the XML loader drops,
    so that the two readers agree about what this data model can hold.
24. As a maintainer, I want the PBF reader tested against the XML reader
    over the same data, so that a wrong dense-node decode is caught by an
    equality and not by an eye.

**The command**

25. As a user, I want `-index` to work for every input form without holding
    the data in memory, so that the size of my extract is limited by my disk
    and not by my memory.
26. As a user, I want to convert an extract without giving a query, so that
    ingest is a job of its own, as it is today.
27. As a user, I want to query the database I made with the same command and
    the same flags, so that nothing new must be learned.
28. As a user, I want the element counts and the elapsed time on stderr with
    `-v`, so that I can see the progress of a long ingest.
29. As a user, I want a failed ingest to leave no half-written database, so
    that a later query does not read a part of a country and call it a
    country.

**The record**

30. As a maintainer, I want the real counts of the extract written down, so
    that the next measurement has a baseline.
31. As a maintainer, I want the absences which a country-sized store reaches
    first written down, so that a surprise is a record and not a bug report.
32. As a maintainer, I want each divergence from the C++ engine written in
    the package doc comment as well as in `PLAN.md`, as the conventions
    require.

## Implementation Decisions

### The order of the work

1. The scale spike. It can invalidate the rest, so it goes first.
2. The global bbox fix. A separate task; see Out of Scope.
3. The ingest.

The spike ends at a table. The table is reported and read before step 3
starts. If a full node scan is much worse than the extrapolation, the
conclusion is that the next work is spatial indexing and not ingest.

### The streaming writer

A new entry point in `store/boltstore` writes a database one element at a
time. The existing `Create` stays, and becomes a thin caller of it: `Create`
is the convenient form when the data is in memory, which is every test in
the repository.

**It commits at intervals.** One bbolt write transaction holds every dirty
page until it commits, and the cost is superlinear. Measured on a 30 GB
machine, one transaction of *n* keys:

| keys | time | peak memory |
|---|---|---|
| 1 M | 0.97 s | 0.24 GB |
| 4 M | 4.1 s | 0.90 GB |
| 8 M | 16.4 s | 2.17 GB |

New Zealand is about 180 million keys across the six buckets, so one
transaction is impossible. Periodic commits are better in both directions —
8 million keys throughout:

| commit every | time | peak memory |
|---|---|---|
| 500 k | 5.0 s | 0.19 GB |
| 1 M | 8.1 s | 0.35 GB |
| 2 M | 8.9 s | 0.78 GB |

A smaller batch is faster *and* smaller. The batch size is a measured
constant of the package and not a caller's option: it is not exposed,
because a caller who changes it can put the cliff back.

**Ascending order is a hint, not a requirement.** This is the same rule as
`store.Selection`, from the other side: with `Selection`, "read too much" is
always correct; here, "insert out of order" is always correct. Only the file
size and the write time depend on the order. The doc comment must say this
in those words, and must keep the performance claim and the correctness
claim in different sentences, so that each one can be tested alone.

The rule is load-bearing because `FillPercent = 1.0`, which the package
already sets, only pays when keys ascend *across* batches. An OSM file
carries `Sort.Type_then_ID` in its header and does ascend. A fixture written
by hand in a test may not, and must not be an error.

**The three scattered indexes are buffered and sorted once.** The element
buckets are keyed by id and arrive in id order, so they are free. The three
index buckets are keyed by something else and arrive scattered:

| bucket | key | entries for New Zealand | buffer |
|---|---|---|---|
| `nodes_by_cell` | cell(4)‖id(8) | 56.0 M | 0.63 GB |
| `way_by_node` | node id(8)‖way id(8) | 63.3 M | 0.94 GB |
| `rel_by_member` | type(1)‖ref(8)‖rel id(8) | ~0.5 M | 0.01 GB |

A scattered insert was measured against an ascending one, 8 million 16-byte
keys, batched at 1 million and sorted within each batch: **14.5 s and 1.01
GB of file, against 4.0 s and 0.26 GB**. That is 3.6 times the time and 3.9
times the file, because a scattered insert splits pages and `FillPercent`
stops helping. Extrapolated to 63.3 million keys, the scattered insert costs
about 8 GB of file for one index.

So each index is collected in memory and sorted before it is written. The
buffer is one flat `[]byte` seen as fixed-size records, sorted in place —
not a slice of slices, which for 63 million rows costs about 3 GB of slice
headers before any key byte. Measured, the flat form uses exactly the size
of the data and nothing more:

| buffer | records | fill | sort | peak memory |
|---|---|---|---|---|
| `nodes_by_cell` | 56.0 M × 12 B | 0.35 s | 19.7 s | 0.63 GB |
| `way_by_node` | 63.3 M × 16 B | 0.65 s | 28.2 s | 0.95 GB |

About 1.6 GB and 48 s of sorting for the country. A radix pass would cut the
sort, and is not done now.

The doc comment must give the memory ceiling of the writer, because a buffer
which grows with the input is the same fault as `MemTransaction` in a
smaller coat.

**Faults are deferred.** The three write methods do not return an error. The
first fault is kept and is reported when the writer closes. The precedent is
in the package already: `boltstore.Tx` keeps a decode fault and reports it
at `Err`, for the same reason — the interface has nowhere to put an error.

### The sink

`store` gains an interface of the three `Put` methods. It is not a new idea:
`MemTransaction` has exactly those three methods today, and both existing
loaders call only those three. The interface names a seam which is already
there.

It is the write counterpart of `store.Transaction`, and it sits above the
backend and below the readers. Three readers — OSM XML, OSM PBF, the
snapshot — write to two sinks — `MemTransaction` and the streaming writer —
with no special case. `LoadOSMXML` and `store.Load` keep their signatures
and become one-line callers of the streaming form, so that the many test
call sites do not change.

The name is `Sink` and not `Writer`, because `io.Writer` is already in scope
and because the backend's writer is a thing which satisfies this interface,
not the interface itself.

### The PBF reader

A new package reads the OSM PBF interchange format. It is written by hand
and adds no dependency: `compress/zlib` is in the standard library, and the
wire format needs only a varint reader, length-delimited fields and packed
repeated integers. This follows the precedent of the hand-written codec of
`store/boltstore`, which `PLAN.md` priced at about 300 lines for the same
reason — the C++ engine writes its own codec too.

The dependency rule of the storage seam holds: the new package is the only
place which knows the format, as `store/boltstore` is the only place which
imports bbolt.

The header of the New Zealand file was decoded during the grilling session,
and two of its fields are used:

| field | value | use |
|---|---|---|
| 5 | `Sort.Type_then_ID` | the file's own claim that it ascends |
| 32 | 1787862066 → `2026-08-27T20:21:06Z` | the `<meta osm_base>` stamp |

Field 32 is the `osmosis_replication_timestamp`. Reading it is the exact
analogue of `peekOSMBase`, which the XML path already uses to take the
extract's own stamp, and for the same stated reason: a document made here
and a document made by a public instance are then comparable.

The reader drops `uid`, `changeset`, `visible` and `action`, which is what
`LoadOSMXML` drops, and for the reason its doc comment gives: this data
model has nowhere to put them.

The dense-node encoding is the risk. Ids, latitudes, longitudes and
timestamps are all delta-coded against the previous node, and the tags of
every node in a block are one flat array with a zero after each node's
pairs. An error of one in that walk moves the tags of every node after it,
with no error raised. That is the same failure mode which `PLAN.md` already
names for the bbolt codec: silent corruption and not a panic. The test in
the next section is arranged against it.

### The command

`-index` streams for every input form. The current shape of `cmd/overpass` —
read everything into memory, then perhaps write it, then perhaps query it —
is the thing which does not scale, and a bypass beside it would leave it in
place. With the sink, every input form is one reader and one sink, and the
sink is either an in-memory store (to query at once) or the streaming writer
(for `-index`).

A PBF input is detected by its content, as the snapshot and the database
forms already are. A PBF file cannot arrive on stdin, because its blob
structure is read as a stream but its header must be read first; a stream is
acceptable and is decided when the reader is written.

`-index` keeps the guarantee it has now: a failed run leaves the old
database or the new one, and never a half of either.

## Testing Decisions

A good test here asserts external behavior. For this work the external
behavior is: the document a query gives, the elements a `store.Transaction`
yields, and the shape of a cost curve. It is not the number of commits, the
size of a batch, or the layout of a bucket.

The repository's rule about serialized text holds and is not widened: only
`output`, `statements/print` and `engine` may assert on bytes. None of the
new code is in those three.

**Through `engine` — the highest seam, and no new code.** The 503 cases of
the corpus run a third time, over a database built by the streaming writer.
`engine/boltstore_test.go` already runs them a second time over a database
built by `Create`, and is the prior art to copy exactly. Not one expected
file may move. This is the whole-pipeline proof, and it says "a document
differs" without saying which method is wrong.

**Through `storetest.Run` — the localization.** The conformance suite is
pointed at a store which the streaming writer built. This is what the suite
exists for, as its package doc says: it names which of the six read methods
is wrong, which the corpus cannot.

**The ordering hint.** The same small extract is loaded twice, once sorted
and once shuffled, and the two databases must give identical answers through
the conformance suite. The size and the time may differ. Not one element may
differ. This is the test which pins the sentence "ascending order is a
hint".

**The PBF reader against the XML reader.** A small `.pbf` is encoded by
hand in the test, and the same data is written as OSM XML. The two are read
into two in-memory stores, and the two stores must be equal, element by
element and tag by tag. The fixture is encoded by the test and not checked
in as bytes, because that is the only way to make a *dense* node block on
purpose, and the dense block is the encoding which is most likely to be
decoded wrongly. The fixture must contain: a dense block of several nodes,
a node with tags and a node without, a way which names one node twice, and a
relation with a member of each of the three types.

**The scale test.** A new test file in `store/boltstore`, beside the
existing `selectivity_test.go`, which is its prior art in every way: the
subject is the cost, the timed half is skipped by `-short`, and the
tolerance is a ratio against a baseline measured in the same run and never
an absolute time. It has a deterministic half which does not need the big
store.

The measurement list is fixed, and the spike does not grow past it:

| # | measures | why it is on the list |
|---|---|---|
| 1 | ingest: wall time, peak memory, file size | proves the batching and the index buffers |
| 2 | full node scan of 56 M | the floor under every statement |
| 3 | a city-sized bbox | the cell index doing its job |
| 4 | a geometry read over ways | one tree descent per node reference, the likeliest cliff |
| 5 | an upward recursion | the `way_by_node` seek against the full scan it replaces |

Each is reported beside the same measurement at 200,000 nodes.

There is deliberately **no threshold**. A bar which is invented before the
measurement is a bar which is argued past after it. The spike ends at the
table, and the table is read before the next step starts.

One caveat belongs in the file: a synthetic store has uniform-random ids and
coordinates, so its locality is *worse* than real OSM data, where nearby
elements were made at the same time and have nearby ids. A good number is
therefore a lower bound on the real thing, and a bad number is not
automatically a real failure.

**Not tested, on purpose.** The real 402 MB extract is never downloaded by a
test. It changes every week, it needs the network, and the acceptance it
would give is the one which `PLAN.md` gives better as a record.

## Out of Scope

**The global bbox.** A `[bbox:…]` settings header is parsed and then
silently ignored, so a query which carries one answers over the whole
extract. This is a wrong answer and not an error, and a country-sized store
is what makes it reachable — the extract and the query region are no longer
the same by construction. It is a separate task, sequenced between the spike
and the ingest, because it touches five packages (`statement`,
`statements/osmscript`, `statements/query`, `ql`, `xmlquery`) and no storage
code at all. Its shape is `query.cc:86-89`: the settings gain a bbox, the
root statement parses its attribute into them, and `query` builds a
`bbox-query` constraint from it. It limits `query` alone, as the C++ does,
and it prints no top-level `<bounds>`.

**A tile index, and any change to how a statement scans.** Every statement
still does a full scan and writes under `datatypes.UnindexedBucket`. If the
spike says a country is too slow, the *next* work is here, and it is not
this spec.

**A better wide-bbox read path.** `store/boltstore` gives up on the cell
index when it names more than a quarter of the nodes. The better fix — walk
the bucket with a cursor and skip the ids which are not wanted — is recorded
in `PLAN.md` as work for whoever needs it, and stays there.

**A `Selection.Bbox` for ways or relations.** A way's coordinates are its
nodes', so a way index is the C++'s parent-tile computation, which this
rewrite does not have.

**Every other reader.** O5M, GeoJSON, a direct download inside the command.
One new format, and it is the one Geofabrik publishes.

**The four absences a real extract reaches.** No `uid` or `changeset`, no
version history, no prepared area database, no JSON or CSV output. Each is
recorded already. This work records what a country-sized store adds to that
list; it closes none of them.

**Updates.** The store is written once and then only read, which is the
assumption the whole storage seam is built on. Minute diffs and a write path
beside readers are a different destination.

## Further Notes

**The measured facts, in one place.** New Zealand from Geofabrik, the
2026-08-27 build, 402,091,726 bytes, counted over all 7,588 data blocks and
not sampled:

| | count |
|---|---|
| nodes | 55,977,205 |
| ways | 4,657,659 |
| relations | 49,523 |
| **total** | **60,684,387** |

7.5 % of nodes carry tags, 3.4 tags each. A way has 13.6 node references and
3.2 tags. Against the 6,400-node fixture which the corpus runs on, this is
9,500 times more elements.

Cost per element in `MemTransaction`: an untagged node 167 bytes, a node
with three or four tags 453 to 457 bytes, a way with 14 references and 3
tags 575 bytes. For the country, **12.4 GB**.

Throughput of the two current paths, over 300,000 synthetic elements:
`LoadOSMXML` 439,000 elements/s (21.6 MB/s of XML, so about 2m18s for the
country), and the bulk load 515,000 elements/s (about 1m58s). Ingest speed
is not the problem. Holding the data is.

The bbolt file for the country is estimated at 7.6 GB for the elements, plus
1.5 to 2 GB for the reverse-membership indexes if they are written in
ascending order.

**Why the reverse indexes are not dropped.** `Open` permits every index
bucket to be absent, and every reader falls back to a full scan, so dropping
them would be legal and simple. It is refused: an upward recursion over a
56 million node store is the exact scan the index exists to remove, and
`PLAN.md`'s own analysis of the storage candidates says reverse membership
is the access pattern which "no storage *format* fixes — only a built index
does".

**What is likely to be found.** The `[bbox:…]` defect first, which is why it
is sequenced before the ingest. Then the four recorded absences, of which
the prepared area database will be the most visible, because `area[name=…]`
is the most common Overpass idiom and it finds nothing here. Then, probably,
that the floor under every statement is the thing which decides whether this
engine is usable at country scale — which is the question the spike exists
to ask early instead of late.
