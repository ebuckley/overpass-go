---
id: 008
title: "Which real client is the bar, and what does it demand?"
labels: [wayfinder:grilling]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [005, 006]
---

## Question

The destination is reached when a real client works against the binary. This
ticket names the client and finds out what it needs, before the server is
built rather than after.

Decide:

- **Which client.** `overpy` talks to `/api/interpreter` alone and is
  scriptable, which makes it a test. Overpass Turbo and `osmtogeojson` are
  what a person would actually use, and they poll `/api/status`, which is
  currently fog. A CLI like `osmtogeojson` sits between. Pick one as the bar
  and say why the others are not.
- **What it sends.** Which request form, which headers, which settings, and
  whether it depends on anything ticket
  [What is /api/interpreter's wire contract?](002-interpreter-http-contract.md)
  found that this map had not planned to serve.
- **Whether `/api/status` gets promoted.** This is the one ticket allowed to
  pull it out of the fog and into the destination, and only if the chosen
  client cannot work without it. If it does get promoted, say what a truthful
  status document contains given that there are no slots and no per-IP
  accounting — an honest answer here is a small document, not a fake one.
- **The engine absences the client will meet.** No `uid`/`changeset`, no
  history, no prepared area database, so the common `area[name="…"]` idiom
  finds nothing. Which of these does the chosen client hit on its first
  realistic query, and does any of them have to be closed before the
  destination counts as reached?

## Resolution

Resolved by a separate Herdr grilling agent.

# Resolution: Which real client is the bar, and what does it demand?

## Decision

The real-client acceptance bar is **`overpy==0.7`**. The dependency must use this exact PyPI version. The corresponding upstream tag is commit `1f10a27f3fff20b5bf4d34c99a394f1db7229da2`.

`overpy` is a released client library, uses a configurable interpreter URL, and gives a small deterministic acceptance test. It tests the binary and HTTP contract without adding browser or UI concerns.

## Acceptance cases

Run a checked-in Python script against a separately started `cmd/overpass-server` and the checked-in HTTP fixture database. The script must configure:

```python
api = overpy.Overpass(url="http://127.0.0.1:<port>/api/interpreter")
```

The main case is a bounded query of this shape, with fixture coordinates substituted for the bbox:

```ql
[out:json][timeout:25][maxsize:1048576];
way["highway"](south,west,north,east);
out body;
>;
out skel qt;
```

The script passes only when `overpy` parses the response and finds the expected way. It must also verify the way's ordered node IDs and the node coordinates. This is a realistic geometry-reconstruction query and exercises tag selection, bbox selection, settings, way output, and downward recursion.

Add a small second call of this shape:

```ql
[out:xml];
node(<fixture-node-id>);
out body;
```

It must verify the expected node. This is an XML smoke case through the same real client. The main realistic case remains JSON.

Check in the script and an exact dependency pin for `overpy==0.7`. Run it through an explicit acceptance command. Do not run it from `go test ./...`, and do not make Go tests install or manage Python. A release cannot claim the map destination until this command passes against the binary.

## Wire demands

Source inspection of `overpy` establishes these requirements:

- It encodes the supplied QL as UTF-8 and sends the bytes as a raw POST body to the exact configured URL.
- Python `urllib` labels the byte body as `application/x-www-form-urlencoded`, although the body is not a `data=` form. The server must use the ticket-002 decoding rule and not use request `Content-Type` to distinguish raw and form bodies.
- It needs no special request header. Generated headers such as `Content-Length` and `User-Agent` are not compatibility requirements.
- On status 200, it compares response `Content-Type` exactly with `application/json` or `application/osm3s+xml`. Do not append a charset parameter.
- It recognizes status 400, 429, and 504. Other failure statuses become an unknown-status error.
- It recognizes in-document failures by `runtime error:` and `runtime remark:` prefixes. Correct XML and JSON remark framing and text remain part of the planned wire contract.
- The main acceptance case sends `out`, `timeout`, and `maxsize` settings. The XML smoke sends `out:xml`.
- It does not need GET, `Accept`, CORS, JSONP, external `bbox` substitution, HEAD, OPTIONS, or `/api/status` for these cases.

No new HTTP feature is required. Raw POST decoding, exact media types, JSON output, timeout and maxsize handling, and runtime remark framing are already planned by tickets 002 through 006.

## `/api/status`

Do **not** promote `/api/status` into this destination. `overpy` does not call it. A status endpoint is therefore not necessary for the selected acceptance bar.

If a later ticket adds status for operators or another client, it must report only facts this server has, such as active queries, queue use and capacity, and configured limits. It must not invent dispatcher slots, per-IP waits, or rate accounting.

## Engine absences

The main `out body` response meets the missing `uid` and `changeset` fields: a public response can contain them, but this store drops them. `overpy` treats these fields as optional and does not need them to parse ways or nodes. Their absence does not block the destination.

The accepted query does not request history and does not use a Prepared Area. The missing history store and Prepared Area database also do not block the destination.

The live differential must still report all of these as narrow, explicit `KNOWN_ABSENCE` results under ticket 007. The acceptance script must check IDs, tags, node order, and coordinates, but it must not require `uid` or `changeset`. The map's same-document goal is subject only to these already approved, explicit known-absence rules.

## Rejected alternatives

- **Overpass Turbo as the bar:** rejected because it adds browser, CORS, UI, external-asset, and public-instance-list behavior. It is wider and less deterministic than the server destination. It can remain an optional manual smoke test.
- **`osmtogeojson` as the bar:** rejected because it is a response converter, not an Overpass HTTP client. Its CLI reads XML, JSON, or PBF from a file or stdin, so it cannot prove that `/api/interpreter` works.
- **An unpinned `overpy`:** rejected because a dependency update could move the acceptance bar without project review.
- **An area-name query:** rejected for the destination bar because it would make the unrelated Prepared Area database a prerequisite. The bounded way query is common and still exercises a meaningful query path.
- **Only a trivial ID query:** rejected because it would prove parsing but not realistic way geometry reconstruction.
- **Running the Python client from ordinary Go tests:** rejected because Go tests must not install or manage a separate Python environment.
- **Adding `/api/status` for compatibility appearance:** rejected because the chosen client does not need it and the server has no truthful slot or per-IP accounting to report.

## Newly visible follow-up work and fog

1. Implement the checked-in `overpy==0.7` acceptance script, dependency pin, fixture values, and explicit runner when the server binary exists.
2. Select the exact fixture way, node, bbox, expected node order, and coordinates when the `interpreter/testdata` fixture from ticket 007 lands.
3. Overpass Turbo can have a separate optional manual smoke test after the server exists. It is not a release bar for this destination.
4. The ticket premise about status polling is stale for the inspected current sources. Current Overpass Turbo source has no `/api/status` call, and current `osmtogeojson` does not call an Overpass API at all. Do not promote status based on that premise. Recheck a specific client version before a future status decision.
5. Missing `uid`/`changeset`, history, and Prepared Areas remain visible product gaps. This decision does not implement or hide them.

## Verification performed

- Read map 001, ticket 008, and the complete resolutions of blocking tickets 002 and 006, plus acceptance ticket 007.
- Inspected current `overpy`, Overpass Turbo, and `osmtogeojson` source checkouts.
- Verified the upstream `overpy` 0.7 tag and commit.
- Verified `overpy` raw POST and exact response media-type checks.
- Verified that the inspected current Turbo source has no `/api/status` call and that `osmtogeojson` has no interpreter or status API call.
- Ran `git diff --check`; it passed. No project code, map, ticket, glossary, or ADR was changed.

No glossary change or ADR is needed. The decision uses existing domain terms and is easy to replace if a future client becomes a better acceptance bar.
