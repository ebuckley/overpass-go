---
id: 030
title: "Which OSM elements need quadtile postings?"
labels: [wayfinder:research]
parent: 027
status: closed
assignee: wayfinder-work
blocked-by: []
---

## Question

Which node, way, relation, and area postings are necessary to make
quadtile-based candidate selection useful for `bbox`, `around`, polygon, and
area queries without changing the existing exact-predicate semantics?

Compare the C++ parent-tile model with the current Bolt schema, where only
nodes have a spatial `nodes_by_cell` index and ways/relations are selected by
scan. Establish, per query family:

- which OSM element kinds must be spatially selected;
- whether the posting is a node tile, a way parent tile, a relation parent
  tile, or an area tile;
- what import-time geometry or membership information is required;
- where a safe candidate superset can deliberately be wider than the exact
  result;
- which postings can be deferred without making the destination misleading.

The resolution must recommend a minimum first implementation and list the
follow-up postings it deliberately leaves for later build tickets. It must
not choose their bbolt encoding; that decision belongs to the physical-layout
ticket.

## Blocked by

None - can start immediately.

## Resolution

Resolved by a separate Herdr research agent.

# Resolution: Which OSM elements need quadtile postings?

## Scope and revisions

I verified `overpass-go` at `dbe8afe50e6c0a4bac9d8039decdb389a15de5a9` and the sibling C++ checkout at `a0db4f392f744d5e1304331edbf542ef6d6ce2fa`. I did not change either checkout. This report decides logical posting coverage only. It does not choose bbolt bucket names, key bytes, or endpoint encoding.

## Answer

The full destination needs spatial postings for all three stored OSM result kinds:

1. **Every node:** one posting under its node quadtile (`ll_upper`).
2. **Every way:** one posting under the C++ `calc_index` parent computed from the quadtile indexes of its known member nodes.
3. **Every relation:** one posting under the C++ `calc_index` parent computed from its known direct node-member tiles and direct way-member parent indexes. Relation members of type relation do not contribute.

This is one logical primary spatial index value per node, way, or relation. It is not one way posting per crossed leaf tile. Query node ranges select node postings directly; `calc_parents(nodeRanges)` selects the one parent posting of each possible way or relation. `calc_parents` includes plain indexes, all compound levels, nearby anchors, and the global parent, then sorts the ranges (`../Overpass-API/src/overpass_api/core/index_computations.h:947-1066`). The parent itself is a bounding-square classification and can be a wide candidate superset; exact predicates must still run.

**No area posting is required for the present map destination.** A closed OSM way used as an implicit area remains a way and uses its way-parent posting. A `datatypes.Area` exists only in a named set and has no persistent by-ID store (`datatypes/set.go:90-110`). C++ prepared areas carry a list of `used_indices` (`../Overpass-API/src/overpass_api/core/type_area.h:220-268`), but spatial constraints explicitly do not filter area outputs (`../Overpass-API/src/overpass_api/data/bbox_filter.cc:101-102`, `../Overpass-API/src/overpass_api/statements/polygon_query.cc:90-95`, `../Overpass-API/src/overpass_api/statements/area_query.cc:104-119`). Prepared-area storage is a separate future feature, not a prerequisite for this map.

## Posting needs by query family

“Node/way/relation” below means the type requested by a surrounding `query`. Each standalone spatial statement selects nodes only: C++ does so for bbox (`bbox_query.cc:227-240`), around (`around.cc:969-982`), polygon (`polygon_query.cc:544-557`), and area (`area_query.cc:982-996`); Go follows this rule, for example at `statements/bboxquery/bboxquery.go:105-119` and `statements/areaquery/areaquery.go:142-156`.

| Query family | Spatial result kinds and posting used | Range/source information needed at query time | Safe deliberate widening |
|---|---|---|---|
| `bbox` | Node → node tile. Way → way parent. Relation → relation parent. No area output posting. | The bbox makes node ranges; the same ranges go through `calc_parents` for ways and relations (`../Overpass-API/src/overpass_api/statements/bbox_query.cc:211-223`). | Whole border tiles and all parent bounding squares can be read. The exact node comparison, way segment/bbox intersection, and direct node/way relation tests remain authoritative (`../Overpass-API/src/overpass_api/data/bbox_filter.cc:38-61,106-125,150-198`; Go: `statements/bboxquery/bboxquery.go:88-89,156-200`). |
| `around` | Node → node tile. Way → way parent. Relation → relation parent. No area output posting. | Fixed point/polyline or named-set geometry makes expanded node ranges; parent ranges come from `calc_parents` (`../Overpass-API/src/overpass_api/statements/around.cc:146-163,669-695`). Named source relations contribute only direct node and way geometry (`../Overpass-API/src/overpass_api/statements/around.cc:826-869`). | The current Go union-of-geometry expansion is one bounding rectangle and is intentionally wider than C++ tile expansion (`statements/around/around.go:270-303`). Full scan is safe at the date line or for unusable polar expansion. Great-circle point/segment and direct relation-member tests still decide (`statements/around/around.go:220-240,344-409,464-480`). |
| polygon | Node → node tile. Way → way parent. Relation → relation parent. No area output posting. | Polygon area-block tiles make node ranges; the same ranges go through `calc_parents` (`../Overpass-API/src/overpass_api/statements/polygon_query.cc:61-72,310-338`). | A plain polygon bounding box is a valid wider candidate hint, and current Go uses it (`statements/polygonquery/polygonquery.go:363-379`). The tilewise border/date-line point rule and exact way segment tests must remain (`statements/polygonquery/polygonquery.go:1-28,183-204,224-303`). Full scan is safe for an antimeridian polygon. |
| area | Node → node tile. Way result → way parent. Relation result → relation parent. A closed source way is still a way; no separate area posting. | For implicit areas, derive covered node tiles from source closed-way geometry/parents. C++ uses `way_covered_indices`, unions prepared-area used tiles, then calls `calc_parents` (`../Overpass-API/src/overpass_api/statements/area_query.cc:59-100`; `../Overpass-API/src/overpass_api/data/collect_members.cc:540-555`). Go builds implicit-area tiles from closed source ways at query time (`geomstore/implicitarea.go:35-55`; `statements/areaquery/areaquery.go:258-281`). | Current Go uses the bounding box of all source coordinates, which is wider than covered tiles (`statements/areaquery/areaquery.go:226-255`). Exact tilewise node, way, and direct relation-member tests remain (`statements/areaquery/areaquery.go:284-338,341-345`). |

All four families therefore use the **same three result posting classes**. The family changes how it compiles the requested node-tile set, not how imported OSM elements are posted.

## Import-time requirements

| Element | Required imported information | Logical posting rule | Failure/completeness rule |
|---|---|---|---|
| Node | Its latitude and longitude, already present in `NodeSkeleton`. | Compute its C++ node quadtile and post `(tile, node ID)` once. The current writer already computes a coarser spatial key from the same values (`store/boltstore/writer.go:289-306`). | Invalid source coordinates must fail ingest or make the node spatial index incomplete; silently omitting a stored, exactly matchable node is not safe. |
| Way | Ordered `NodeRefs` plus lookup of every stored referenced node’s quadtile. Full low coordinate bits are not needed to compute the parent. | Collect known member node upper indexes and call `calc_index` once. C++ does this at import (`../Overpass-API/src/overpass_api/osm-backend/way_updater.cc:75-99`); `calc_index` chooses a plain, compound, or global parent (`../Overpass-API/src/overpass_api/core/index_computations.h:117-120,274-310`). | An actually absent node may be skipped: current Go bbox/around/implicit-area geometry also skips absent nodes and joins the known neighbors (`statements/bboxquery/bboxquery.go:156-180`; `geomstore/geomstore.go:120-127`), while polygon rejects such geometry (`statements/polygonquery/polygonquery.go:207-221`). This cannot create a match outside the parent of the known geometry. However, a node that exists but cannot be looked up because of ingest order, I/O, or corruption is not “absent”; use a conservative global parent or do not mark the way index complete. |
| Relation | Ordered members, lookup of each stored direct node member’s node tile, and lookup/recomputation of each stored direct way member’s parent. | Call `calc_index` once over direct node indexes and direct way parents. Ignore direct relation members. This is the C++ rule (`../Overpass-API/src/overpass_api/osm-backend/relation_updater.cc:185-205`). | An absent direct node or way can be skipped because all four exact predicates skip absent members and do not recurse into relation members; bbox shows the common rule at `statements/bboxquery/bboxquery.go:183-200`, around at `statements/around/around.go:387-409`, and area at `statements/areaquery/areaquery.go:341-345`. If an existing member’s index is unavailable, use a global parent or leave the relation index incomplete and scan relations. Never publish a completion marker after silently omitting such a relation. |
| Prepared area (future, not an OSM element posting for this destination) | Derived area geometry/blocks and every used area tile. | Store or derive the `used_indices` list; C++ expands each used tile to a node candidate interval (`../Overpass-API/src/overpass_api/statements/area_query.cc:475-535`). | Defer with the whole prepared-area/by-ID subsystem. Current behavior already has no such persistent source (`statements/areaquery/areaquery.go:14-31`). |

The dependency order is nodes → ways → relations. The current `Create` path already ingests in this order (`store/boltstore/writer.go:485-505`), but the streaming writer currently buffers no geometry state for ways or relations: `PutWay` only builds reverse node membership and `PutRelation` only builds reverse member membership (`store/boltstore/writer.go:309-349`). A build ticket must add a bounded lookup/staging strategy. That strategy and its bbolt encoding belong to the physical implementation, not this decision.

## Why exact semantics do not move

The store contract permits extra candidates but forbids missing candidates (`store/store.go:28-35,78-104`). The current Bolt implementation honors bbox only for nodes and scans every way and relation (`store/boltstore/boltstore.go:305-332`). Its node index already reads complete boundary cells and then relies on caller filtering (`store/boltstore/boltstore.go:490-505`). Quadtile postings replace only this candidate step.

The following wider choices are safe:

- use a family’s conservative bounding box instead of its exact C++ tile list;
- read complete quadtile cells at borders;
- include all parents returned by `calc_parents`, including global parents;
- return duplicate/overlapping postings internally if the adapter deduplicates before the public scan;
- stop an indexed path and full-scan when the query is broad, wrapped, polar, or the index is absent/incomplete.

The unsafe direction is any omission. In particular, a way cannot be posted only at one arbitrary member-node leaf, and a relation cannot be posted only at a direct node while ignoring its way members. Exact ways can cross a query with no vertex inside, and exact relations can match through a member way (`../Overpass-API/src/overpass_api/data/bbox_filter.cc:106-125,182-193`).

## Minimum first implementation

The minimum useful first build is **node quadtile postings only**, with explicit node-only acceptance scope:

1. Replace the coarse `nodes_by_cell` candidate path with one C++ node-quadtile posting per node.
2. Use it for the existing conservative `Selection.Bbox` hints from standalone bbox, around, polygon, and area statements.
3. Keep every current exact predicate unchanged.
4. Keep full-scan fallback for unsupported/wrapped/out-of-domain ranges and incomplete indexes.
5. Do not claim the map destination complete. Call this “node candidate selection for the four families,” not “spatial selection for all OSM kinds.”

This slice is useful because every standalone form reads nodes only, and all four already pass a safe bbox hint. It is also independently testable against the existing node behavior. It does **not** accelerate a spatial criterion inside Go `query`: `query.processType` currently reaches `fullScan`, and `fullScan` calls `Nodes/Ways/Relations(store.All())` (`statements/query/query.go:488-523,629-652`). Posting work alone cannot fix that planner path.

## Deliberately deferred build tickets

1. **Way-parent postings and spatial query collection.** Compute one parent per way from known node tiles, add the complete-index/fallback policy, and make node and way query types pass compiled spatial candidates before exact filtering. This is required before claiming spatial selection for way, `nw`, `wr`, `nwr`, or closed-way `type=area` results.
2. **Relation-parent postings.** After way parents exist, compute one relation parent from direct node tiles and way parents, and use it for relation query types. This is required before claiming spatial selection for relation, `nr`, `wr`, or `nwr` results.
3. **Family-specific range compilers, if benchmarks justify them.** Around expanded-tile unions, polygon block tiles, and area covered/used tiles are more selective than the current safe bounding boxes. This is range-plumbing work, not another element posting class.
4. **Prepared-area storage and area-tile metadata.** Only open this if the project adds the persistent by-ID area database and area blocks. It is not needed for implicit closed-way areas or named in-memory `datatypes.Area` rings, and C++ has no spatial area-output filtering to copy.
5. **Incomplete-reference conformance.** Test absent members separately from failed lookup/index construction. Pin global-parent or per-type full-scan fallback so a partial index can never suppress a stored exact match.

Way and relation postings may be deferred from the first node slice without misleading users only if the feature and benchmarks say “nodes” and the map stays open. They cannot be deferred from the final destination.

## Verified facts versus unknowns

### Verified

- C++ gives each way one parent from member-node upper indexes and each relation one parent from direct node indexes plus way parents (`way_updater.cc:90-99`; `relation_updater.cc:185-205`).
- All four families use node ranges directly and `calc_parents` for way/relation candidates (family citations in the table).
- Exact relation geometry for these filters is direct node/way membership only; relation-of-relation recursion does not apply (for example `bbox_filter.cc:164-194` and `polygonquery.go:306-310`).
- Current Go has no persistent area index, and current Bolt scans ways and relations (`datatypes/set.go:97-106`; `store/boltstore/boltstore.go:317-332`).
- Current Go’s public scan order remains ascending ID and candidate selection may over-deliver (`store/store.go:78-104`).

### Unknown or intentionally undecided

- The bbolt physical encoding, bucket layout, range endpoint representation, and writer buffering method are outside this ticket.
- Country-scale posting selectivity and the broad-query threshold remain benchmark questions. The current coarse node path measured a crossover near 30% and falls back at 25%, but that does not prove the same constants for quadtile way or relation postings (`store/boltstore/boltstore.go:507-529`).
- Upstream C++ does not define useful recovery semantics for damaged imports; it diagnoses missing way nodes as “something has gone wrong seriously” while skipping them (`way_updater.cc:75-87`). The safe Go rule is therefore based on the verified current exact predicates: absent primary members may be skipped, but failed lookup of an existing primary member must force a global candidate or incomplete-index fallback.
- Whether exact family-specific ranges need a private planner seam is not decided here. The current public `Selection` must remain geometry-neutral, and its current `Bbox` is only a hint (`store/store.go:82-94`).

## Checks

Passed:

```text
go test -short ./store/... ./statements/bboxquery ./statements/around ./statements/polygonquery ./statements/areaquery
```

The only `git status` entries were pre-existing untracked wayfinder/spec files; this research changed no repository file.

## Decisions now possible

- Build the node-only quadtile slice now with honest node-only acceptance criteria.
- Create dependent way-parent and relation-parent build tickets in that order.
- Keep area postings out of this map unless a separate prepared-area database project starts.
- Keep exact geometry code unchanged and compare every indexed result with full-scan results, especially segment crossings, direct relation way members, antimeridian cases, poles, and incomplete extracts.
