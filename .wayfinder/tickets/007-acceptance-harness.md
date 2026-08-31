---
id: 007
title: "How is the server tested, and how is the live differential gated?"
labels: [wayfinder:grilling]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [005]
---

## Question

Every phase of this rewrite has had a strong answer to "how do you know it is
right", and it has always been C++ output. Above the engine there is none, so
the answer has to be designed. The charting session chose three instruments;
this ticket makes them concrete.

Decide:

- **The routine tests.** `httptest` cases over the handler: which request
  forms, which failures, which headers. Where do they live, and what fixture
  data do they run over? Note the repository's own rule — only `output`,
  `statements/print` and `engine` may assert on serialized text — and say
  whether the HTTP package is a fourth exception, and why.
- **The live differential.** Same query to `overpass-api.de` and to this
  server over the same extract, documents diffed. Decide: how the extract and
  the public instance are made to agree at all (a `map?bbox=` download is a
  snapshot of data that keeps moving), what a legitimate difference looks
  like against the known absences — no `uid`, no `changeset`, no history, no
  prepared area database — and above all **how it is gated**, because it must
  never run inside `go test ./...`: a build tag, an environment variable, or
  its own command.
- **The queries.** A differential is only as good as its query list. Which
  queries, and what makes the list representative rather than convenient?
- **What a difference means.** When the two documents differ, what is the
  procedure? Some differences are engine bugs, some are known absences, and
  some are the public instance having different data. A harness that cannot
  tell them apart will be ignored within a week.

Blocked by the seam, because there is nothing to point a test at until the
handler has a shape.

## Resolution

Resolved by a separate Herdr grilling agent.

# Resolution: Server acceptance harness

## Scope

This resolution defines two separate acceptance instruments:

1. Routine `httptest` tests for the `interpreter` HTTP handler.
2. A manual live differential command against `overpass-api.de`.

The existing engine corpus remains the byte oracle below the HTTP layer. The live differential does not run from `go test ./...`.

## 1. Routine HTTP tests

Put the routine tests in the future top-level `interpreter` package. Use `httptest` against the `http.Handler` returned by `interpreter.New`.

Use a small, checked-in OSM XML fixture under `interpreter/testdata`. It must contain at least one node, way, and relation, with tags, metadata, member references, and geometry. Build a temporary bbolt database from it for the tests. Do not reuse the 6,400-node engine fixture. The HTTP fixture must stay small enough that a person can understand it.

The tests must cover:

- GET with `data`;
- form POST with `data`;
- raw QL POST and raw XML POST;
- ignored request `Content-Type` and ignored `Accept`;
- GET query-string precedence over a POST body;
- duplicate parameters and `bbox` placeholder substitution;
- missing input, whitespace input, explicit empty `data`, and input over 16 MiB;
- malformed QL and XML, statement static errors, unsupported formats, and invalid JSONP;
- XML and JSON success, valid JSONP, and exact selected content types;
- conditional CORS headers, echoed requested CORS headers, HEAD, and OPTIONS;
- preparation and queue rejection as 429;
- queue timeout as 504;
- transaction-open failure as 500;
- query timeout, maxsize failure, and cancellation after output starts as status 200 with a closed selected-format document;
- transaction corruption before the footer;
- response write failure;
- one transaction per admitted request;
- deterministic execution-gate and bounded-queue behavior.

Assert handler-owned headers exactly: selected `Content-Type`, CORS headers, OPTIONS method headers, and intended HEAD/OPTIONS body behavior. Do not assert proxy or transport headers such as `Date`, `Server`, or transfer encoding. Pin the absence of headers that the handler must not add, such as `Retry-After`, cache policy, and content disposition.

### Serialized-text exception

`interpreter` is a narrow fourth exception to the repository rule about serialized-text assertions. Exact body assertions are allowed only where the HTTP package owns the complete representation:

- XHTML error pages;
- small XML or JSON responses where status, headers, and framing form one wire contract;
- mid-stream runtime remarks and footer closure.

Do not duplicate element-serialization golden coverage from `output`, `statements/print`, or `engine`. Ordinary success cases should inspect status, headers, document validity, and a small stable element identity.

Reason: the HTTP contract includes framing and pre-output versus post-output failure timing. Those facts cannot be tested by inspecting a `datatypes.Set`.

Rejected alternatives:

- Forbid all body assertions in `interpreter`: this cannot pin XHTML errors or valid mid-stream completion.
- Reuse the large C++ engine fixture: it makes handler tests slow and hard to understand.
- Move handler tests to `engine`: HTTP status, decoding, headers, admission, and CORS do not belong to the engine.

## 2. Live differential gate

Implement the live differential as its own command. It is not a Go test, a build-tagged test, or an environment-enabled test. A normal build or `go test ./...` must never contact the network.

The command takes explicit inputs similar to:

```sh
go run ./cmd/overpass-diff \
  -data /local/path/new-zealand-<timestamp>.osm.pbf \
  -local-url http://127.0.0.1:8080/api/interpreter \
  -public-url https://overpass-api.de/api/interpreter
```

It compares a separately running local server with the public endpoint. This tests the real handler and database path rather than calling the engine directly.

The command is a manual release gate. Run it before a server release and after material engine, output, HTTP, or ingest changes. It is not a per-merge CI job because it needs a large local artifact and a public service. Save its report and response artifacts as release evidence.

Rejected alternatives:

- Environment variable on an ordinary test: it is easy to enable accidentally and hides network behavior in `go test`.
- Build-tagged live test: it still presents network acceptance as part of the test suite and gives no useful command interface for artifacts and URLs.
- Advisory-only command: an ignored differential does not establish release acceptance.

## 3. Frozen data identity

Use the fixed New Zealand PBF path established by the map-010 ingest work. The PBF header supplies its replication timestamp as `osm_base`.

A checked-in manifest must record:

- local PBF path or path parameter name;
- byte size;
- SHA-256;
- replication timestamp;
- extract boundary;
- fixed interior sentinel IDs;
- exact query cases and comparison rules.

For now, the PBF is a required local file. Do not use `new-zealand-latest.osm.pbf` without first freezing and hashing its bytes. A timestamp alone does not preserve an artifact.

Every differential query includes the same `[date:<osm_base>]` setting on both servers. The local engine can ignore the date because its database is already the snapshot at that instant. Sending the setting to both sides keeps query bodies identical. Use bboxes well inside the extract boundary. Upward-recursion cases must use fixed interior IDs whose closure is verified during preflight.

### Data preflight

Before semantic queries:

1. Verify PBF size, SHA-256, and replication timestamp against the manifest.
2. Verify that the local response reports the same `osm_base`.
3. Query fixed interior node, way, and relation sentinels by ID from both servers at the pinned date.
4. Compare versions, coordinates, tags, node references, and relation members with the PBF.
5. Verify the parent closure needed by each upward-recursion sentinel.

Stop on failure and classify it as `DATA_MISMATCH`. Do not call a semantic difference an engine defect when the inputs are not the same.

Rejected alternatives:

- Fresh `map?bbox=` on every run: data changes while the comparison runs.
- Trust only the timestamp: the wrong or truncated PBF can carry an expected-looking stamp.
- Continue after failed identity checks: this mixes data drift with implementation defects.

## 4. Representative query manifest

Check in a manifest with exact query text, query language, feature labels, expected format, comparison mode, and known-difference rules. The list is selected from a coverage matrix, not from queries that happen to pass.

The mandatory cases are:

1. Node tag and bbox selection.
2. Way tag selection with regex and negation.
3. Relation tag selection.
4. Mixed `nwr` union with global `[bbox:]`.
5. Downward recursion from ways and relations.
6. Upward recursion from fixed interior sentinel IDs.
7. `around` spatial selection.
8. `poly` spatial selection.
9. Union, difference, and at least one block/evaluator or synthesis case.
10. `out body`, `ids`, `count`, `geom`, `bb`, and `center`, distributed across the cases.
11. Equivalent QL and XML cases.
12. XML and JSON runs of the same ordinary result.
13. A metadata probe.
14. A history probe.
15. A prepared-area probe.

Keep strict results small and deterministic. The manifest must show coverage of node, way, and relation selection; recursion; spatial behavior; control flow or evaluation; both parsers; both output formats; output detail modes; and each known absence.

The history and prepared-area probes are intentional warnings. They prevent those gaps from becoming invisible. They do not weaken strict ordinary queries.

Rejected alternatives:

- Only common happy-path tag queries: they do not represent the engine or output surface.
- Only queries expected to match: known absences would remain unmeasured.
- A large unlabelled query list: it cannot show why the list is sufficient.

## 5. Comparison and difference procedure

Run public cases sequentially. Do not create parallel load on the public instance. Save raw local and public responses before normalization.

First compare HTTP status and selected content type. Do not compare deployment headers such as `Date` or `Server`.

Parse XML or JSON and remove only declared volatile envelope values, such as a public server version in `generator` and deployment-specific copyright text. Preserve element order, IDs, coordinates, tags, members, geometry, output values, and remarks.

Apply known-difference rules only at exact structural paths or to exact named probes. There is no broad “ignore metadata, history, or areas” mode.

Legitimate known differences are:

- missing element `uid` and `changeset` fields in metadata output;
- missing prepared-area timestamp envelope field (`areas` in XML or its JSON equivalent);
- the named history probe's result-level difference because the local store has only current versions;
- the named prepared-area probe's result-level difference because there is no prepared area database.

No other difference is legitimate without a new explicit decision.

Classify results as:

- `DATA_MISMATCH`: PBF, timestamp, sentinel, boundary, or local database identity failed;
- `INFRASTRUCTURE_FAILURE`: public 429/504, network failure, timeout outside query execution, or malformed proxy response;
- `IMPLEMENTATION_DIFFERENCE`: any unmatched status, content type, field, element, order, geometry, value, or remark difference;
- `KNOWN_ABSENCE`: an exact allowlisted field or named probe difference.

`DATA_MISMATCH`, `INFRASTRUCTURE_FAILURE`, and `IMPLEMENTATION_DIFFERENCE` make the command exit nonzero. A run with strict matches and visible `KNOWN_ABSENCE` warnings exits zero.

For every failure or known absence, write a timestamped artifact directory containing:

- raw local and public responses;
- normalized responses;
- query text and manifest case name;
- status and content type;
- a machine-readable diff;
- a human report with the first structural path that differs and nearby context.

Do not retry semantic failures. A small bounded retry policy for public transport or admission failures may collect diagnostics, but the final result remains `INFRASTRUCTURE_FAILURE` if the public service does not produce a comparable response.

Do not update expected values or allowlists automatically. A person must classify every new difference:

1. If it is an engine, output, HTTP, or ingest defect, add a focused lower-level regression test and fix it.
2. If it is a deliberate unsupported feature, record the divergence and create or update a follow-up ticket before adding a narrow rule.
3. If it is data identity or public infrastructure, repair the bundle or rerun later; do not change compatibility expectations.

## Follow-up tickets and fog

1. **Immutable PBF hosting:** the fixed 402 MB PBF is local-only for now. Later, publish it under a timestamped immutable name in release or object storage. Add URL, byte size, and SHA-256 to the manifest. Download must remain explicit.
2. **Choose concrete NZ sentinels and query coordinates:** derive and review the exact interior node, way, relation, bboxes, polygon, tags, and expected parent closure from the frozen local PBF.
3. **Implement `cmd/overpass-diff`:** manifest parsing, PBF identity checks, sequential HTTP execution, structural XML/JSON comparison, result classes, and artifact writing.
4. **Implement the `interpreter` test fixture and matrix:** the package does not exist yet, so these tests land with the handler.
5. **Error-text parity:** the HTTP research already found that Go lacks the C++ `runtime error: ` prefix and exact resource-error sentences. Close this before strict mid-stream comparisons.
6. **Prepared area database and history:** remain product gaps. The probes make them visible but do not implement them.
7. **Public historical retention:** a public instance may eventually stop serving the pinned timestamp. That is an infrastructure limitation, not permission to move the manifest to current data. Refreshing to a newer frozen bundle requires an explicit reviewed update.

No ADR is needed. The dedicated command is easy to replace and follows the explicit requirement that live network work stay outside routine tests. No glossary change is needed; the existing terms Query, OSM Element, Element Version, Prepared Area, and Named Set are sufficient.
