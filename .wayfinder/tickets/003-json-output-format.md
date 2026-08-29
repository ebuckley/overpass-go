---
id: 003
title: "What does the C++ JSON output format actually emit?"
labels: [wayfinder:research]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: []
---

## Question

`output/output.go` names the JSON format as deliberately absent and additive
behind the same `Handler`. Before that can be built, establish what it emits,
to the same standard of fidelity the XML side was held to.

Answer at least:

- **The document shape**: the `version`/`generator`/`osm3s` preamble, the
  `elements` array, and the per-element objects for a node, a way and a
  relation.
- **The geometry-bearing branches.** Phase 16a and 16b are the work this has
  to match: `out geom`, `out bb`, `out center`, and a derived element with a
  geometry from a geometry evaluator. Where XML has `<bounds>`, `<center>`,
  per-nd coordinates, `<point>`, `<vertex>`, `<linestring>` and `<group>`,
  what does JSON have? This is the part that is not mechanical.
- **`out meta`**: which attributes, and what this rewrite's missing
  `changeset` and `uid` do to the object.
- **Remarks and errors**, and where they sit in a JSON document, including
  the mid-stream case of ticket
  [What is /api/interpreter's wire contract?](002-interpreter-http-contract.md).
- **`out count`**, and derived structures generally.
- **Are there checked-in expected JSON files in the C++ test suite?** This
  decides whether the JSON handler can be accepted the same way every other
  phase was — byte-for-byte against C++ output — or whether it needs a
  weaker bar. Say which, and name the files.

Source, verified to exist:
`../Overpass-API/src/overpass_api/output_formats/output_json.cc` and
`output_json.h`, with `output_xml.cc` beside them as the known-good
comparison — this rewrite's `output/xml.go` is a port of that file, so the
diff between the two C++ files is close to the work itself.
`output_json_factory.cc` is how the format is selected. Then the suite's
expected files.

## Resolution

Resolved by a separate Herdr research agent.

# Resolution: C++ JSON output contract

## Scope and authority

This report uses sibling checkout commit `a0db4f392f744d5e1304331edbf542ef6d6ce2fa`. The C++ source is the authority. I read all files named by ticket 003, the linked ticket 002, the JSON escaping helper, the output interface, `print.cc`, and the interpreter suite generator and runner. I also inspected the current Go `Handler`, XML port, print path, and data-model divergences. I did not change the repository.

## 1. Document shape

The HTTP media type is `application/json`, with no charset parameter (`../Overpass-API/src/overpass_api/output_formats/output_json.cc:25-29`). The payload is this JSON shape:

```json
{
  "version": 0.6,
  "generator": "Overpass API <version> <first-8-source-hash>",
  "osm3s": {
    "timestamp_osm_base": "<timestamp>",
    "timestamp_areas_base": "<area timestamp, only when nonempty>",
    "copyright": "The data included in this document is from www.openstreetmap.org. The data is made available under ODbL."
  },
  "elements": [
    { "type": "node", "id": 1, "lat": 1.0000000, "lon": 2.0000000 },
    { "type": "way", "id": 2, "nodes": [1, 3] },
    { "type": "relation", "id": 3,
      "members": [{ "type": "node", "ref": 1, "role": "label" }] }
  ]
}
```

The preamble, optional area timestamp, copyright, and opening array are emitted at `output_json.cc:32-50`. The footer closes the array and object at `output_json.cc:53-57`. Coordinates use fixed seven-decimal formatting throughout (`output_json.cc:126-128,141-149,193-196,249-262,317-318,335-347`).

Fields are conditional on the output mode:

| Object | Fields and order | Authority |
|---|---|---|
| Node | `type`; optional `id`; `lat`,`lon` when any of coords/geometry/bounds/center is requested; metadata; optional nonempty `tags` object. A node never gets a nested `bounds`, `center`, or OSM-style `geometry` field. | `output_json.cc:108-134` |
| Way | `type`; optional `id`; metadata; `bounds` or `center`; optional `nodes` ID array; optional parallel `geometry` array; optional `tags`. Empty `nodes` is omitted. | `output_json.cc:154-208` |
| Relation | `type`; optional `id`; metadata; `bounds` or `center`; optional `members`; optional `tags`. Each member has `type`, `ref`, and `role`; an unknown role ID prints `"???"`. Empty members are omitted. | `output_json.cc:211-279` |
| Derived/area/count | `type` is the derived type name; optional `id`; optional derived `geometry`; optional `tags`. There is no metadata. Areas and count use this same overload. | `output_json.cc:389-404`; current routing seam `output/output.go:151-156` |

Tags are a JSON object. They are omitted when absent or empty. Keys and values retain the order supplied by the caller (`output_json.cc:94-105`). In this rewrite, real-element tags are sorted by key and derived tags retain query order (`output/output.go:108-115,163-193`). JSON strings use the C++ `escape_cstr` behavior: escape quote, backslash, newline, tab, and carriage return; replace other bytes below 0x20 with `?`; leave other bytes unchanged (`../Overpass-API/src/expat/escape_json.cc:24-45`).

JSONP is additive framing, not a different document: a valid `jsonp` parameter produces `<callback>(` before `{` and `);\n` after `}`. Allowed callback characters are alphanumeric, `_`, and `.` (`output_json_factory.cc:38-54`; `output_json.cc:35-36,55-56`). The factory registers the exact format name `json` (`output_json_factory.cc:23-35`).

`print_global_bbox` is a no-op for JSON. Thus the XML top-level `<bounds>` has no JSON equivalent (`output_json.h:36-43`).

## 2. Geometry-bearing branches

`out geom` sets both GEOMETRY and BOUNDS; `out bb` sets BOUNDS; `out center` sets CENTER (`../Overpass-API/src/overpass_api/statements/print.cc:115-122`). This rewrite already uses the same mode combination (`statements/print/print.go:127-136`).

### OSM elements

| XML concept | JSON contract | Authority |
|---|---|---|
| Node coordinates for geom/bb/center | Top-level node `lat` and `lon` in all three modes. No nested geometry object. | `output_json.cc:126-128` |
| Way/relation `<bounds>` | Top-level `"bounds":{"minlat", "minlon", "maxlat", "maxlon"}`. | `output_json.cc:137-145,175,233` |
| Way/relation `<center>` | Top-level `"center":{"lat", "lon"}`. BOUNDS is tested first, so it wins if both bits are set and a bbox exists. | `output_json.cc:137-150` |
| Way `<nd ref>` | IDs are in `nodes`. | `output_json.cc:177-185` |
| Way per-`nd` coordinates | A separate, position-aligned `geometry` array. Each entry is `{ "lat": ..., "lon": ... }` or `null` when that node position is unknown. The array is emitted only for GEOMETRY and faithful way geometry. | `output_json.cc:187-204` |
| Relation node-member coordinates | `lat` and `lon` are added directly to that member object when its position is valid. | `output_json.cc:247-250` |
| Relation way-member nested `<nd>` values | The member gets a `geometry` array of coordinate objects and `null` gaps. With faithful relation geometry, the array is present even when every position is `null`. | `output_json.cc:252-270`; checked generator example `../Overpass-API/src/overpass_api/osm-backend/generate_test_file_interpreter.cc:529-565` |
| Relation-member relation | No geometry field. | `output_json.cc:247-270` |

The checked interpreter geometry case confirms clipped ways retain `null` placeholders and relation way members use the same array form (`generate_test_file_interpreter.cc:447-572`).

### Derived geometry from a geometry evaluator

Derived geometry is GeoJSON-like and always sits in the derived object's `geometry` field. Coordinates are **longitude first, then latitude**, unlike the OSM way/member coordinate objects (`output_json.cc:282-349,389-403`).

| C++ geometry / XML vocabulary | JSON value of `geometry` | Authority |
|---|---|---|
| Point / `<point>` | `{ "type":"Point", "coordinates":[lon, lat] }` | `output_json.cc:342-348` |
| Line / repeated `<vertex>` | `{ "type":"LineString", "coordinates":[[lon,lat], ...] }` | `output_json.cc:308-320` |
| Multiline / `<linestring>` groups | `{ "type":"Polygon", "coordinates":[[[lon,lat], ...], ...] }`. The type is `Polygon`, not `MultiLineString`. | `output_json.cc:322-340` |
| Compound / `<group>` | `{ "type":"GeometryCollection", "geometries":[...] }`, recursively. Only non-null components that report a center are included. | `output_json.cc:284-307` |
| `out bb` derived bounds | A `geometry` object with type `Polygon` and a closed five-position bbox ring in west/south → east/south → east/north → west/north → west/south order. Exact quirk: `coordinates` directly contains the five positions; it does not add the extra ring array that standard GeoJSON Polygon normally requires. | `output_json.cc:359-378` |
| `out center` derived center | A `geometry` object with type `Point` and `[lon,lat]`. | `output_json.cc:379-385` |

Derived branch precedence is: GEOMETRY when the geometry has a center; else BOUNDS when it has a bbox; else CENTER when it has a center (`output_json.cc:352-386`). Inside full geometry, precedence is components, line, multiline, point (`output_json.cc:282-349`). This is not the same representation as an OSM way or relation.

The current Go seam already carries the needed `geometry.Geometry` to `PrintDerived`, and `print` passes evaluator-derived geometry through unchanged (`output/output.go:151-156`; `statements/print/print.go:369-374`). The XML implementation shows the matching Phase 16b source branches that JSON must replace (`output/xml.go:229-290`).

## 3. `out meta`

C++ metadata fields, in output order, are:

1. `timestamp` as an ISO string;
2. `version` as a number;
3. `changeset` as a number;
4. optional `user` when the user ID resolves in the users map;
5. `uid` as a number, always when metadata is present.

This is the complete helper at `output_json.cc:80-91`; node, way, and relation call it when their metadata pointer is non-null (`output_json.cc:129-130,172-173,230-231`). The generated metadata oracle shows all five fields on all three OSM element types (`generate_test_file_interpreter.cc:1140-1180`; the query is interpreter case 46 at `run_testsuite_interpreter.sh:196-217`).

This rewrite has version, timestamp, and user name, but it has no changeset ID or numeric UID. Its established XML compatibility rule is to omit `changeset` and `uid`, not emit fabricated zeroes (`output/output.go:64-70`; `output/xml.go:303-317`). The JSON handler must use the same deliberate divergence: emit `timestamp`, `version`, and nonempty `user` when metadata exists; omit `changeset` and `uid`. A C++ byte diff for `out meta` will therefore have those two known differences.

## 4. Remarks, errors, and mid-stream completion

`DisplayRemark` and `DisplayError` do not write at the call site. Both append text to one `messages` string, with **no separator** (`output_json.cc:60-69`). At footer time, a nonempty string adds this top-level sibling after `elements`:

```json
  ],
"remark": "<escaped concatenated messages>"
}
```

There is no `remark` key when no message exists (`output_json.cc:53-57`). The key has no leading indentation in the exact C++ bytes.

For the HTTP path, the format header and JSON preamble are written before execution (`../Overpass-API/src/overpass_api/dispatch/web_query.cc:102-110`). A caught execution resource error is converted to `runtime error: ...` and sent with status 200 (`web_query.cc:171-192`; `../Overpass-API/src/overpass_api/frontend/web_output.cc:99-106,296-305`). The output footer then closes the current `elements` array and adds the top-level `remark` (`web_output.cc:272-279`; `output_json.cc:53-57`). Thus a timeout or maxsize failure after complete elements produces valid partial JSON with those elements plus `remark`, and HTTP 200. Multiple diagnostics concatenate without punctuation unless their supplied text contains it.

Parse, encoding, and static errors happen before the selected payload starts. They are HTTP 400 XHTML, not JSON; this is the linked ticket 002 contract and follows from execution starting only after `write_payload_header` (`web_query.cc:95-110`). An abrupt I/O failure in the middle of one object cannot be repaired by this footer logic.

The current Go engine has the same ordering—header, execute, error, footer—but passes `err.Error()` without the C++ `runtime error: ` prefix (`engine/engine.go:194-217`). A JSON handler can provide the correct placement, but exact server error text still depends on the separate error-text parity work identified by ticket 002.

## 5. `out count` and derived structures

`out count` does not have a JSON-specific special case. `print` builds one derived element with type `count`, ID 0, forces TAGS, and sends it through the derived printer (`print.cc:758-773,792-802`). Therefore the JSON object is:

```json
{
  "type": "count",
  "id": 0,
  "tags": {
    "nodes": "<n>",
    "ways": "<n>",
    "relations": "<n>",
    "areas": "<n, only with an area transaction in C++>",
    "total": "<n>"
  }
}
```

Counts are strings, not JSON numbers. Derived elements are not counted. C++ includes `areas` and its contribution to `total` only when an area transaction exists (`print.cc:758-773`). This rewrite already records a deliberate difference: it always includes `areas`, because areas are ordinary set values and there is no area database (`statements/print/print.go:31-37,301-327`). The JSON handler must preserve that current rewrite rule.

All other derived structures use their query-defined type name, optional ID, evaluator geometry as specified above, and ordered tags (`output_json.cc:389-404`; `output/output.go:151-156,163-175`). Areas use type `area` and null geometry in this rewrite; derived evaluator results carry their stored geometry (`statements/print/print.go:361-374`).

## 6. C++ JSON expected files and acceptance bar

**There are no checked-in expected JSON files.** `git ls-files` finds no `.json` files and no checked-in `osm-3s_testing/expected/interpreter_*` output. The expected tree explicitly ignores `interpreter_?/` and `interpreter_??/` (`../Overpass-API/osm-3s_testing/expected/.gitignore:10-11`).

The C++ suite does still have a byte-for-byte JSON oracle, but it generates it at test time:

- `src/test-bin/run_testsuite_interpreter.sh` creates `expected/interpreter_<case>/stdout.log` with `test-bin/generate_test_file_interpreter`, then runs the interpreter and uses `diff -q` (`run_testsuite_interpreter.sh:36-64,67-104`).
- JSON queries are cases **11–23**, JSONP case **38**, geometry case **45**, and metadata case **46** (`run_testsuite_interpreter.sh:143-155,172,180,196-217`).
- The expected JSON bytes are coded in `src/overpass_api/osm-backend/generate_test_file_interpreter.cc`: ordinary JSON cases at lines 364-699, geometry at 447-572, and metadata at 1140-1184.
- The generated runtime file names are `osm-3s_testing/expected/interpreter_11/stdout.log` through `_23/stdout.log`, `_38/stdout.log`, `_45/stdout.log`, and `_46/stdout.log`, each with a sibling `stderr.log`. They are not repository files.

Therefore the JSON handler does **not** need a weaker semantic-only acceptance bar. Byte-for-byte acceptance is possible by generating and freezing these authoritative C++ outputs, or by running the C++ generator/interpreter corpus in a controlled fixture step. However, the existing cases do not cover derived evaluator geometry, `out bb`, `out center`, `out count`, remarks/errors, or the optional area timestamp. Add focused C++-generated goldens for those branches. Keep the two known rewrite differences explicit in expected diffs: omitted `changeset`/`uid`, and always-present count `areas`.

## Verified facts and unknowns

### Verified

- All document, OSM element, geometry, metadata, count, JSONP, and diagnostic shapes above are direct from sibling C++ source at the stated commit.
- The absence of checked-in JSON outputs was verified with both filesystem and tracked-file searches.
- The current Go `Handler` has every method and geometry value needed for an additive JSON implementation (`output/output.go:118-160`).

### Unknown or not covered by checked tests

- There is no checked C++ fixture for derived geometry, bbox-only, center-only, count, or in-document remarks. Their source contract is clear, but a new golden must pin exact whitespace and edge cases.
- The C++ JSON handler ignores `Feature_Action` and all `new_*` arguments, and reports no diff support through the base interface (`output_json.cc:108-118,154-164,211-222,389-403`; `../Overpass-API/src/overpass_api/frontend/output_handler.h:54-65`). Version-history diff output remains outside this rewrite.

## Decisions and follow-up tickets enabled

1. Implement JSON as a new `output.Handler`; do not change the statement or geometry seams.
2. Match C++ bytes, including seven decimals, field order, blank lines, top-level unindented `remark`, `null` geometry gaps, longitude-first derived coordinates, `Polygon` for multiline geometry, and the bbox Polygon nesting quirk.
3. Preserve documented rewrite differences: omit missing `changeset` and `uid`; always include the count `areas` tag.
4. Add generated/frozen C++ goldens for ordinary objects, geom/bb/center, derived point/line/polygon/collection, count, metadata, empty output, area timestamp, JSONP, and mid-stream error completion.
5. Keep HTTP selection and `runtime error: ` text alignment in the server/error-parity ticket; the JSON handler owns only JSON framing and serialization.
