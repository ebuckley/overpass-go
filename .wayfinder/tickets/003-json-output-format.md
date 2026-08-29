---
id: 003
title: "What does the C++ JSON output format actually emit?"
labels: [wayfinder:research]
parent: 001
status: open
assignee:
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
