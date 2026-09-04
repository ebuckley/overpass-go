---
id: 028
title: "What is the C++ quadtile range contract?"
labels: [wayfinder:research]
parent: 027
status: closed
assignee: wayfinder-work
blocked-by: []
---

## Question

What exact C++ concepts, functions, range invariants, coordinate edge cases,
and tests define the quadtile candidate-selection contract that a bbolt
adapter must reproduce?

Research the original range computation and its callers, especially the
calculations identified by `store/store.go` as `calc_ranges` and
`calc_parents`. Distinguish all of the following explicitly:

- range generation for a latitude/longitude bbox;
- range generation or expansion for `around`, polygon, and area constraints;
- antimeridian and pole behaviour;
- the relationship between a quadtile index, a parent index, and an exact
  geometry predicate;
- result ordering and duplicate expectations;
- the authoritative C++ tests that can become Go conformance cases.

The resolution must name the minimum C++ source files and tests to pin in Go
doc comments and must say which behaviours are candidate supersets rather
than exact answers. It must not choose bbolt keys or implement a port; those
depend on this result.

## Blocked by

None - can start immediately.

## Resolution

Resolved by a separate Herdr research agent.

# Resolution: C++ quadtile range contract

## Scope and source revision

I verified the sibling C++ checkout at commit `a0db4f392f744d5e1304331edbf542ef6d6ce2fa` and the Go checkout at `dbe8afe50e6c0a4bac9d8039decdb389a15de5a9`. I did not change either repository.

The key result is that the C++ range is **candidate selection**, not the geometry answer. A compatible Go backend can return a wider candidate set, but it must not omit a possible match. The existing Go seam states this rule directly and requires every scan to use ascending object ID order (`store/store.go:78-104`). Therefore, exact C++ interval identity is useful for selectivity and differential tests, but no-false-negative selection, exact post-filtering, ascending IDs, and no duplicate objects are the backend contract.

## 1. Core concepts and invariants

| Concept | Verified contract | Authority |
|---|---|---|
| Node quadtile index | A node stores `ll_upper_(lat, lon)` as its primary `Uint32_Index`; the low coordinate bits are stored separately. Latitude is encoded as `(lat+91)*1e7`, longitude as `lon*1e7`, then the high 16 bits of each coordinate are Morton-interleaved. Longitude's sign bit is flipped so index order runs west to east. | `core/type_node.h:32-47`; `core/index_computations.h:59-87,1218-1266` |
| Cell resolution | `ll_upper` discards each coordinate's low 16 integer bits. One leaf cell is therefore 65,536 units, or 0.0065536 degrees on each encoded axis. `ll_lower` holds the discarded bits for the exact coordinate. | `core/index_computations.h:59-81,1237-1253` |
| `Ranges<Index>` | Each interval is half-open `[lower, upper)`. Consumers test `lower <= idx < upper`. `sort()` orders intervals and merges overlaps **and touching intervals**. | `template_db/ranges.h:26-66`; `template_db/ranges.def.h:112-153`; `template_db/block_backend.h:402-414` |
| Range-list precondition | Intersection and the backend range assessor walk both inputs forward, so lower bounds must be nondecreasing. A list is not always canonical: `union_()` merges two ordered lists but does not coalesce overlaps, and polygon range construction can repeat one tile interval. Code must not treat “sorted” as “always disjoint.” | `template_db/ranges.def.h:27-58,61-95`; `statements/polygon_query.cc:333-338` |
| Parent index | Ways and relations use `Uint31_Index`. Its order is by low 31 bits first, then the high bit; it is not raw unsigned order. `inc()` moves from a plain index to its compound form before it advances the low 31-bit value. | `core/basic_types.h:120-162` |
| Parent encoding | `calc_index` returns a plain leaf index when all members share one leaf. Otherwise it returns a compound index with bit 31 set and one size flag (`0x01, 0x02, 0x04, 0x08, 0x10, 0x20, 0x40`), or global `0x80000080`. The levels cover progressively larger member-index bounding squares. | `core/index_computations.h:117-182,272-310` |
| How parents are assigned | A way calculates its index from its member-node upper indexes. A relation calculates its index from direct node indexes and way parent indexes. | `osm-backend/way_updater.cc:90-99`; `osm-backend/relation_updater.cc:185-205`; wrappers in `core/type_way.h:56-59` and `core/type_relation.h:73-76` |
| `calc_parents` | It decomposes every node interval into aligned power-of-four Morton blocks, includes the plain node intervals, emits possible compound parents at every size, and always includes global `0x80000080`. `blur_index` also checks adjacent possible parent anchors. It then sorts and coalesces the result. | `core/index_computations.h:947-1018,1021-1066` |

`calc_parents` is an overlap lookup, not a direct ancestry chain for one leaf. Its result means “all way/relation primary indexes whose represented member-index bounding square can touch this node-cell set.” This is why it includes nearby anchors and the global parent. A range-selected way or relation can still be geometrically unrelated.

A useful edge case is empty input: `calc_parents(empty)` still contains the global parent interval because that interval is inserted before input is examined (`core/index_computations.h:1024-1030`). Exact filtering must still run.

## 2. Range generation by query family

| Query family | Candidate range generation | Exact answer stage | Classification |
|---|---|---|---|
| Latitude/longitude bbox | `calc_ranges(south,north,west,east)` rounds coordinates to 1e-7 degrees, masks them down to leaf-cell boundaries, recursively decomposes the **closed endpoint-cell rectangle** into Morton intervals, then sorts/coalesces them. Node ranges use this result. Way/relation ranges use `calc_parents(nodeRanges)`. | Nodes use inclusive integer coordinate comparisons. Ways use segment-versus-bbox intersection. Relations match a direct node or way member; relation members are not recursively inspected. | Both node and parent ranges are candidate supersets. See `core/index_computations.h:1072-1211`, `data/bbox_filter.cc:38-61,106-125,150-198`. |
| `around` | A fixed point starts as one leaf index. A fixed polyline first gets one synthetic way parent and expands its child cells. A named source unions source-node ranges with child cells of source ways and relations. `expand` splits Morton ranges into aligned blocks, converts each block to geographic bounds, expands latitude by `radius*9e-6` degrees and longitude by that value divided by a cosine factor, then merges the per-block `calc_ranges` outputs. Parent candidates again use `calc_parents`. | Great-circle point distance, point-to-segment distance, and segment intersection decide nodes, ways, and direct relation members. | Expanded ranges are only a candidate superset. See `statements/around.cc:35-120,146-163,669-695,880-965`. |
| `polygon-query` | It does **not** call bbox `calc_ranges`. Polygon edges are cut into aligned area segments. `add_segment_blocks` carries parity north and creates interior tile rows. `calc_ranges` emits `[segment.ll_upper_, segment.ll_upper_+0x100)` for each resulting area tile. Parent candidates use `calc_parents`. | `check_area_block` parity and border rules decide nodes. Area-block point/segment intersection decides ways. Relations match direct node/way members. | Tile ranges are candidate supersets for elements. The tile construction is part of polygon semantics, not only an optimization. See `statements/polygon_query.cc:61-72,161-220,333-407,410-540`; existing Go port notes at `geo/areablock.go:1-20`. |
| `area-query` | Prepared areas contribute their `Area_Skeleton.used_indices`; each used index becomes `[idx,idx+0x100)`. Input areas do the same. Closed input ways additionally contribute `way_covered_indices`. These lists are unioned for node candidates; `calc_parents` makes way/relation candidates. No latitude/longitude bbox is computed in this C++ path. | Prepared `Area_Block` parity/segment tests and implicit closed-way tilewise tests decide the answer. | Used-index and parent ranges are candidate supersets. See `statements/area_query.cc:59-100,262-329,475-535,982-996`. |
| Multiple constraints in `query` | Start with a global range for each element type. Intersect every constraint's node, way, or relation ranges before collection. | Cheap filters, tag/id filters, and expensive geometry filters run after collection. | Range intersection narrows candidates only. See `statements/query.cc:1066-1095,1101-1130`. |

The map should correct one wording from `store/store.go:41-44`: bbox and `around` call geographic `calc_ranges`; polygon and area generate `Ranges<Uint32_Index>` from their own tile structures, then all four use `calc_parents` for way/relation candidates.

## 3. Antimeridian, poles, and coordinate boundaries

### Verified

- A bbox with `west > east` means an antimeridian-crossing box. `calc_ranges` splits it into the part from west to +180 and the part from -180 to east. It also splits a non-wrapping box at longitude zero because the signed longitude encoding changes there (`core/index_computations.h:1083-1129`). The exact bbox predicate uses `(lon >= west || lon <= east)` for the wrapped case (`data/bbox_filter.cc:52-57`).
- The bbox constructor accepts latitude endpoints in `[-90,90]` and longitude endpoints in `[-180,180]`; it permits `east < west` and permits zero-width lines and points (`statements/bbox_query.cc:146-190`; exercised by `bbox_query.test.cc:69-102`).
- `calc_ranges` includes both endpoint cells. Thus a point or line bbox still has candidate cells, and exact comparisons remain inclusive (`core/index_computations.h:1078-1081,1141-1156`; `data/bbox_filter.cc:52-57`).
- Polygon and implicit-area antimeridian behavior comes from aligned-segment/tilewise construction, not bbox range splitting. The existing Go bit-for-bit port identifies the date-line arithmetic and preserved wrap quirk (`geo/areablock.go:6-19,26-37`; `geo/tilewise.go:24-33`).
- There is no special pole branch in `calc_ranges`. Valid bbox endpoints at ±90 go through the same integer conversion and cell decomposition as all other latitudes (`core/index_computations.h:1074-1081`). Longitude restrictions still apply at a pole.

### Unknown or not safe to pin as a C++ contract

- `around::expand` does not clamp latitude and does not normalize or split longitude after radius expansion. Its cosine can approach zero near a pole, and the resulting coordinates can leave the normal latitude/longitude domain (`statements/around.cc:103-118`). A second helper used to build the expensive-filter point buckets clamps only its cosine scale latitude to 89.9 degrees (`statements/around.cc:698-716`).
- None of `bbox_query.test.cc`, `around.test.cc`, or `polygon_query.test.cc` has a true polar case. `around.test.cc` also has no antimeridian case. There is no direct `calc_ranges` case in `index_computations.test.cc`, and no shell test invokes that binary.
- Floating-to-integer conversion outside the representable range is not a portable C++ behavior. Therefore, out-of-domain `around` expansions must not be copied as a bit-level compatibility rule. For the Go backend, full-scan fallback or safely clamped/split **wider** candidates is valid and preserves answers. The current Go seam already uses this policy: it rejects wrapped or out-of-range longitude hints and clamps latitude (`store/store.go:205-240`).

## 4. Candidate index versus exact geometry

The complete pipeline is:

1. Encode each node in one leaf quadtile.
2. Encode each way/relation once under a plain or compound parent index derived from member indexes.
3. Generate node-cell candidates for bbox, `around`, polygon, or area.
4. Use `calc_parents` to find possible way/relation primary indexes.
5. Read candidates.
6. Run the existing exact predicate.

Steps 3 and 4 must never be treated as an answer. Important false-positive sources are the whole leaf cells at bbox edges, the rectangular/cell approximation around geometry, every element sharing a polygon/area tile, compound parents whose bounding square overlaps the request, and global parents. C++ itself applies range prefilters before its exact way/relation filters (`data/bbox_filter.cc:82-125,201-227`; `statements/polygon_query.cc:76-126`; `statements/area_query.cc:104-119,262-329`). The destination should keep the current Go exact predicates; their source authority is already documented in `geo/areablock.go:1-20`, `geo/tilewise.go:9-33`, and the statement filters.

## 5. Ordering and duplicates

Two orders must not be confused:

- C++ storage/range order is `(Uint32/Uint31 index order, object order)`. `Uint31_Index` uses its special low-31-bits-first comparator (`core/basic_types.h:126-156`). This is the order required while walking ranges and tile parity.
- The public Go `store.Transaction` contract is ascending object ID for each scan, independent of the backend index (`store/store.go:96-104`). The bbolt adapter must therefore collect or merge postings into global ascending ID order.

Duplicate rules:

- `Ranges::sort` removes overlap and adjacency at the interval level (`template_db/ranges.def.h:138-153`). `calc_parents` always calls it (`core/index_computations.h:1064-1066`).
- Some caller-built lists can still contain repeated or overlapping intervals because `union_` does not coalesce and polygon emits one interval per segment (`template_db/ranges.def.h:61-95`; `statements/polygon_query.cc:333-338`). This is an internal range-list property, not permission to emit an object twice.
- Each primary C++ element is stored under one current primary index. The Go contract is stronger and explicit: scans return elements, not postings, in ascending ID order. Existing conformance also says repeated requested IDs must not double-yield (`store/storetest/storetest.go:56-68,201-220`). A future quadtile adapter must deduplicate by `(element type, ID)` before yielding.

## 6. Tests to pin

### Authoritative existing tests

| Test | What to import as Go conformance | Strength / gap |
|---|---|---|
| `core/index_computations.test.cc` cases 1-3 | Morton packing/unpacking and `calc_index` level transitions. | Source vectors are useful (`:112-140` and the case-3 block), but this is a print program, not an assertion test. |
| `core/index_computations.test.cc` cases 6-7 | Parent candidates for individual leaves and aligned ranges, including all compound levels and boundary decompositions (`:494-574,576-750`). | This is the closest direct parent contract. It is built by `src/test-bin/Makefile.am:110-111`, but no repository shell runner invokes it and no expected output is checked in. Generate and commit Go expected vectors from the pinned C++ revision. |
| `bbox_query.test.cc` cases 1-8 | Cross-zero, negative, positive, wrapped longitude, east-west line, north-south line, and point behavior (`:69-102`). | Strong end-to-end no-false-negative cases; the statement runner executes all eight (`src/test-bin/run_unittests_statements.sh:172-175`). No poles. |
| `around.test.cc` cases 1-19 | Source node/set unions, fixed coordinate, multiple radii, polyline ranges, way/relation collection, and radius-zero segment crossing (`:153-221`). | All 19 run in the statement harness (`run_unittests_statements.sh:177-180`). No date-line or pole case. |
| `polygon_query.test.cc` cases 1-5 | Node, way, relation, broad polygon, and crossing geometry (`:95-173`). | All five run (`run_unittests_statements.sh:207-210`). It does not isolate range output. |
| `query.test.cc` | Range intersection with tags and spatial constraints: especially cases 26-31 and 37-44 (`:1296-1375`), plus later around cases 127-132 (`:1715-1735`). | End-to-end authority that intersecting constraints does not lose candidates. |
| Implicit-area corpus | All 34 `.ql` files over `input/area/init.osm`, especially `way_204`, `way_205`, `is_in_204_205`, and their node forms for antimeridian geometry. | Active shell corpus: it builds the DB, runs every area query, and diffs outputs (`src/test-bin/run_unittests_implicit_areas.sh:97-122`). Go already imports all 34 with no skips (`engine/area_test.go:1-23,42-68`). |
| `area_query.test.cc` | None as an active test. | Its test body is commented out through line 462 and `main` only returns (`:181-464`). The rewrite spec also records zero active cases (`doc/statements_rewrite_spec.md:277-305`). Do not cite it as tested authority. |

### Required new low-level Go cases

There is no authoritative direct C++ `calc_ranges` test. Add a differential range suite generated from the pinned C++ revision for:

1. one point inside a leaf and exactly on a leaf boundary;
2. a rectangle inside one leaf and across Morton boundaries at each decomposition level;
3. longitude wholly negative, wholly positive, and crossing zero;
4. wrapped bboxes near `+180/-180`, including endpoints exactly ±180;
5. zero-height, zero-width, and point boxes;
6. valid endpoints at ±90;
7. `calc_parents` for empty, one leaf, touching intervals, each compound level, and global;
8. overlap/adjacency normalization and `Uint31_Index` comparator order;
9. candidate soundness: for generated nodes, ways, and relations, every exact match is present in node ranges or parent ranges;
10. adapter output is ascending by ID and contains each element once even when intervals/postings overlap.

Add explicit `around` cases at the antimeridian and near both poles. These are **new safety conformance cases**, not claims about tested upstream bit output. Compare final answers with a full scan; permit the indexed path to fall back to all candidates.

## 7. Minimum source set for Go doc comments

The minimum files to cite for a range module and its adapters are:

1. `src/overpass_api/core/index_computations.h:59-114,117-310,947-1211,1218-1328` — coordinate encoding, parent encoding, `calc_parents`, bbox ranges, and inverse coordinates.
2. `src/overpass_api/core/basic_types.h:38-116,120-162` — `Uint32_Index` and the non-numeric `Uint31_Index` order.
3. `src/template_db/ranges.h:26-66` and `src/template_db/ranges.def.h:27-58,61-95,112-153` — half-open intervals, intersection, union, sorting, and coalescing.
4. `src/overpass_api/statements/around.cc:35-120,669-716` — `around` source-range expansion and its polar limitation.
5. `src/overpass_api/statements/polygon_query.cc:61-72,161-220,333-338` plus `src/overpass_api/core/type_area.h:34-215` — polygon tile ranges and date-line segment construction.
6. `src/overpass_api/statements/area_query.cc:59-100,475-535` — prepared/implicit area range sources.
7. `src/overpass_api/statements/query.cc:1066-1095` — intersection of independent constraints.
8. For comments that claim candidate-versus-exact behavior, also cite `src/overpass_api/data/bbox_filter.cc:38-61,82-125,201-227` and the existing exact polygon/area sources already named in `geo/areablock.go:1-20` and `geo/tilewise.go:9-33`.

Pin the direct test references to `index_computations.test.cc` cases 1-3 and 6-7, plus the active bbox, around, polygon, query, and implicit-area corpora listed above. Do not pin `area_query.test.cc` as active coverage.

## Decisions and follow-up tickets now possible

1. **Physical-layout ticket 029 can proceed.** It can choose keys and postings while preserving the `Uint31_Index` comparator, half-open range semantics, ascending-ID API output, and deduplication. This report intentionally does not choose that layout.
2. **Posting-coverage ticket 030 can proceed.** It now has the rule: nodes need leaf indexes; ways and relations need candidate access by their `calc_index` parent class, with global-parent coverage. Exact geometry remains outside postings.
3. Add one implementation ticket for a pure quadtile/range package with differential vectors from the pinned C++ commit.
4. Add one test ticket for missing polar and antimeridian `around` coverage and direct `calc_ranges` vectors. Safe full-scan fallback is acceptable for out-of-domain expansion.
5. Keep polygon and area tile generation separate from geographic bbox generation. Replacing their tile lists with only a polygon bounding box is correct only as a wider Go candidate hint, not as a faithful C++ range port.
