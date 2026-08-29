---
id: 002
title: "What is /api/interpreter's wire contract?"
labels: [wayfinder:research]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: []
---

## Question

Pin the exact wire contract of `/api/interpreter`, from the C++ source first
and from observed responses second, so that no later ticket has to guess it.

Answer at least:

- **Request forms.** `GET ?data=<query>`, POST with
  `application/x-www-form-urlencoded` and a `data` field, and POST with the
  query as the raw body. Which other parameters exist and are honoured
  (`bbox`, `info`, `redirect`, `debug`)? What happens when `data` is missing
  or empty?
- **Response status codes.** Which failure gives 400, which gives 429, which
  gives 504, and which errors come back **200 with an error document**. This
  is the detail most likely to be guessed wrong.
- **Content types**, one per `[out:]` format, and the encoding.
- **Error framing mid-stream.** The engine writes a payload header, then
  executes. When a hard error happens after the header is out, the C++ has
  already sent 200 and a partial document. What does the rest of the document
  look like, and what does a client see? `engine.Run` already reports a hard
  error as a remark — is that the same shape?
- **Headers** beyond content type that a client depends on.

Sources, verified to exist: `../Overpass-API/src/overpass_api/dispatch/web_query.cc`
(the CGI entry point), `.../dispatch/osm3s_query.cc`, `.../dispatch/scripting_core.cc`,
`.../frontend/cgi-helper.cc`, `.../frontend/web_output.cc` if present else
`.../frontend/output.cc`, and `.../frontend/output_handler_parser.cc` for how
the settings header picks a format. `.../dispatch/public_status.cc` is
`/api/status`, which is out of scope but shows the status conventions. The
wiki is corroboration, not authority.

Record the answer as a table a later ticket can implement from directly.

## Resolution

Resolved by a separate Herdr research agent.

# Resolution: `/api/interpreter` wire contract

## Scope and authority

This report uses sibling checkout commit `a0db4f392f744d5e1304331edbf542ef6d6ce2fa` as the authority. I read all sources named by ticket 002. I also traced request decoding and each registered output handler because the named CGI entry point delegates those parts. Live checks used `https://overpass-api.de/api/interpreter` on 2026-08-29; that instance identified itself as Overpass API `0.7.62.11 87bfad18`. Live behavior is corroboration, not authority.

The key distinction is **before versus after the payload header**. Parse and admission failures occur before the selected output starts and can set a non-200 status. Query execution starts only after the payload header; an execution failure therefore keeps status 200 and is framed inside the selected format (`../Overpass-API/src/overpass_api/dispatch/web_query.cc:60-68,93-110,138-193`).

## 1. Request contract

| Request or parameter | Contract | Authority |
|---|---|---|
| `GET ?data=<query>` | Supported. The complete query string is read, split on `&`, and values are form-decoded (`%HH`, `+` to space). Parameter names are not decoded. A later duplicate key wins because decoding writes into a map. | `../Overpass-API/src/overpass_api/frontend/cgi-helper.cc:50-61,75-104,107-134` |
| POST form, `application/x-www-form-urlencoded`, `data=<query>` | Supported. If the GET query string is empty or whitespace, stdin is read and decoded in the same way. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:127-187,194-203` |
| POST raw query body | Supported. A raw XML body whose first non-space byte is `<` is used verbatim. Other raw text works through a deliberate fallback: if decoding finds no nonempty `data`, `data` becomes the complete raw body. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:194-244`; `../Overpass-API/src/overpass_api/frontend/cgi-helper.cc:107-134` |
| Request `Content-Type` | Ignored. No request-header or media-type test exists in the decoder. Therefore form and raw POST handling are selected by body contents, not by `Content-Type`. | Full decoder: `../Overpass-API/src/overpass_api/frontend/user_interface.cc:109-245` |
| GET plus POST body | A non-whitespace query string wins and the POST body is not read, even if the query string contains only an auxiliary parameter. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:127-162,188-192` |
| Raw XML convenience | XML fragments are wrapped in `<osm-script>` and given an XML declaration. A document that already contains `<osm-script` only gets the declaration. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:37-105` |
| Maximum request | 16 MiB. A larger input is an encoding error and gets 400. | `../Overpass-API/src/overpass_api/dispatch/web_query.cc:56-61`; `../Overpass-API/src/overpass_api/frontend/user_interface.cc:63-72` |
| `bbox=west,south,east,north` | Honoured only as textual placeholder substitution in a non-XML/form-decoded query. Four values are reordered to `south,west,north,east`; every `(bbox)` is replaced and only the first `[bbox]` is replaced. A value count other than four is silently ignored. It is not itself a global bbox setting. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:205-235` |
| `info` | Ignored by this interpreter revision. It remains in the decoded parameter map, but no interpreter or output-handler code reads it. | Decoded-map flow: `../Overpass-API/src/overpass_api/frontend/user_interface.cc:194-245`; map is passed only to format factories by `../Overpass-API/src/overpass_api/core/parsed_query.h:53-59` |
| `debug` | Ignored, for the same reason as `info`. Debug command-line modes belong to `osm3s_query`, not the CGI interpreter. | `../Overpass-API/src/overpass_api/dispatch/osm3s_query.cc:55-95`; decoded-map flow above |
| `redirect` | Ignored for XML, JSON, CSV, and popup. It is honoured only by `[out:custom]`: default is redirect enabled; exactly `redirect=no` disables it. One result can produce `302` plus `Location`; zero or multiple results produce HTML. | `../Overpass-API/src/overpass_api/output_formats/output_custom_factory.cc:38-58`; `../Overpass-API/src/overpass_api/output_formats/output_custom.cc:537-558` |
| `jsonp` | Honoured only by `[out:json]`. The callback may contain alphanumerics, `_`, and `.`; invalid text records an encoding error. JSONP still has `Content-Type: application/json`. | `../Overpass-API/src/overpass_api/output_formats/output_json_factory.cc:38-54`; `../Overpass-API/src/overpass_api/output_formats/output_json.cc:25-49,53-56` |
| `url`, `template` | Honoured only by `[out:custom]`; `template` must not contain `/`. These formats are outside map 001's destination. | `../Overpass-API/src/overpass_api/output_formats/output_custom_factory.cc:43-58` |

### Missing and empty `data`

These cases are not identical:

| Input | Result |
|---|---|
| No query string and no body | 400 HTML encoding-error page. Because the CGI line reader appends a newline, the observed text is `encoding error: Your input contains only whitespace.`; the decoder also has an empty-input branch with `Your input is empty.` (`cgi-helper.cc:64-72`; `user_interface.cc:172-185`). |
| Whitespace only | 400 HTML: `encoding error: Your input contains only whitespace.` (`user_interface.cc:172-185`). |
| Explicit `?data=` | The decoder sees an empty `data` value and replaces it with the complete raw string `data=`. It then parses that text as QL and returns a 400 HTML parse-error page, rather than the empty-input encoding error (`cgi-helper.cc:118-133`). |
| Missing `data`, but another nonempty parameter exists | The same fallback makes the entire raw query string/body the query. It normally produces 400 parse errors. It does not silently run an empty query (`cgi-helper.cc:131-133`). |

Live checks confirmed 200 for all three requested forms, 400 for a missing request, and the distinct parse-error response for `?data=`.

## 2. Status and failure table

| Failure | HTTP status | Response framing | Authority |
|---|---:|---|---|
| Empty/whitespace input, over 16 MiB input, invalid external encoding parameter | 400 | XHTML error document, `text/html; charset=utf-8` | `../Overpass-API/src/overpass_api/frontend/web_output.cc:30-39`; `../Overpass-API/src/overpass_api/frontend/basic_formats.cc:36-60` |
| QL/XML parse error or statement static error, including unknown output format | 400 | XHTML error document; execution does not start | `../Overpass-API/src/overpass_api/frontend/web_output.cc:42-63`; `../Overpass-API/src/overpass_api/dispatch/scripting_core.cc:145-232`; `../Overpass-API/src/overpass_api/dispatch/web_query.cc:63-66` |
| Dispatcher admission wait/open timeout (`File_Error` origin ending `::timeout`) | 504 | XHTML runtime-error document | `../Overpass-API/src/overpass_api/dispatch/web_query.cc:138-148`; status phrase at `../Overpass-API/src/overpass_api/frontend/basic_formats.cc:38-49` |
| Dispatcher unavailable (`Dispatcher_Client::1`) | 504 | XHTML runtime-error document | `../Overpass-API/src/overpass_api/dispatch/web_query.cc:158-162` |
| Dispatcher rejects the client as rate limited (`::rate_limited`) | 429 | XHTML runtime-error document, with advice to inspect `/api/status` | `../Overpass-API/src/overpass_api/dispatch/web_query.cc:149-157` |
| Query `[timeout:]` expires during execution | **200** | Selected-format document with a runtime error, then footer | Resource catch: `../Overpass-API/src/overpass_api/dispatch/web_query.cc:171-180`; runtime errors explicitly request 200 at `../Overpass-API/src/overpass_api/frontend/web_output.cc:99-106` |
| Query `[maxsize:]` is exceeded | **200** | Same selected-format error framing | Same lines as query timeout |
| Soft runtime error, execution-time `File_Error`, `bad_alloc`, or ordinary exception after output began | **200** | Selected-format error framing; execution stops only for the hard exception cases | `../Overpass-API/src/overpass_api/dispatch/web_query.cc:112-121,163-193`; `../Overpass-API/src/overpass_api/frontend/web_output.cc:99-106,296-305` |
| Successful query | 200 | Selected output document | Payload is written before execution at `../Overpass-API/src/overpass_api/dispatch/web_query.cc:102-110` |
| `[out:custom]`, one result, redirect enabled | 302 | `Location` header and no normal payload | `../Overpass-API/src/overpass_api/output_formats/output_custom.cc:545-550` |

Thus **504 does not mean a query's own `[timeout:]` expired**. It means the dispatcher could not admit/connect to the request. Query timeout and maxsize exhaustion are 200 error documents. This is the main compatibility rule.

The live checks corroborated:

- malformed query: 400 XHTML;
- `[maxsize:1]` in XML and JSON: 200 in both cases;
- rate rejection after several checks: 429 XHTML, with no `Retry-After` header;
- a 504 was not induced, so its observed deployment behavior remains unverified. Its source contract is clear.

## 3. Output formats, content types, and encoding

The settings header chooses a self-registered format by exact name. Unknown names are parse/static errors. QL selects during `[out:...]` parsing; XML root attributes select in `osm-script` (`../Overpass-API/src/overpass_api/frontend/output_handler_parser.cc:22-42`; `../Overpass-API/src/overpass_api/frontend/map_ql_parser.cc:388-416`; `../Overpass-API/src/overpass_api/statements/osm_script.cc:67-113`).

| `[out:]` | Success `Content-Type` | Encoding/framing | Destination? |
|---|---|---|---|
| `xml` | `application/osm3s+xml` | Body declares `<?xml version="1.0" encoding="UTF-8"?>`; the HTTP media type has no `charset` parameter. | Yes. `../Overpass-API/src/overpass_api/output_formats/output_xml.cc:25-49` |
| `json` | `application/json` | JSON text; no `charset` parameter. Optional `jsonp` wraps it but does not change the media type. | Yes. `../Overpass-API/src/overpass_api/output_formats/output_json.cc:25-56` |
| `csv` | `text/csv` | No `charset` parameter; separator/configuration comes from the `[out:csv(...)]` setup. | No. `../Overpass-API/src/overpass_api/output_formats/output_csv.cc:23-27,59-78` |
| `popup` | `text/html; charset=utf-8` | XHTML-shaped HTML. | No. `../Overpass-API/src/overpass_api/output_formats/output_popup.cc:204-244` |
| `custom` | Usually `text/html; charset=utf-8`; or 302 with `Location` | Handler defers all HTTP output until its footer so it can decide whether to redirect. | No. `../Overpass-API/src/overpass_api/output_formats/output_custom.cc:27-39,537-558` |
| Any pre-output error | `text/html; charset=utf-8` | XHTML 1.0 Strict error page with XML declaration. This applies even if the query requested JSON, because format output has not started. | `../Overpass-API/src/overpass_api/frontend/basic_formats.cc:32-60`; `../Overpass-API/src/overpass_api/frontend/web_output.cc:121-153` |

Live responses matched XML, JSON, CSV, and error media types exactly.

## 4. Mid-stream hard errors

The C++ writes the format header before it executes statements (`web_query.cc:102-110`). A hard query error is caught later and sent through `runtime_error`, which cannot replace an already-written HTTP status and therefore remains 200 (`web_query.cc:171-193`; `web_output.cc:99-106,121-125,296-305`). `Web_Output`'s destructor writes the footer (`web_output.h:33-36`; `web_output.cc:272-280`). The format-specific result is:

| Format | What the client receives after a hard execution error |
|---|---|
| XML | Any elements already printed, then `<remark> runtime error: … </remark>`, then `</osm>`. The payload handler writes diagnostic text without XML escaping, so ordinary engine messages are well formed but a message containing XML metacharacters can break the document. The intended result is a well-formed, partial XML document (`output_xml.cc:47-61`; payload dispatch bypasses the HTML escaping branch at `web_output.cc:296-305`). |
| JSON | Any complete elements already printed; the error text is accumulated and the footer emits `"remark": "runtime error: …"` after the `elements` array. The intended result is valid, partial JSON (`output_json.cc:53-68`). Multiple messages are concatenated without a separator. |
| CSV | Partial CSV only. `display_error` and `display_remark` are no-ops and there is no footer (`output_csv.cc:76-78,81-91`). |
| popup/custom | Partial or final HTML with no error message because both handlers' diagnostic methods are TODO/no-ops (`output_popup.cc:227-244`; `output_custom.cc:71-79`). |

This framing can only repair errors raised between complete output operations. If an I/O/process failure cuts a token itself, no source mechanism can make the bytes valid. That case is separate from the caught Overpass hard-error path.

### Comparison with current `overpass-go`

`engine.Run` already has the same **XML structure**: it writes the header, executes, calls `DisplayError` for a hard error, and writes the footer (`engine/engine.go:194-217`). `output.XML.DisplayError` emits the same `<remark> … </remark>` shape (`output/xml.go:61-72`).

It is not exact wire parity yet:

1. C++ `Web_Output::runtime_error` prepends `runtime error: ` (`web_output.cc:99-106`); `engine.Run` sends `err.Error()` directly (`engine/engine.go:199-205`).
2. Go's dispatcher rewrites resource failures as `Query run out of resources: …`, not the C++ timeout/memory sentences (`dispatch/run.go:30-39` versus `web_query.cc:171-180`).
3. The repository has no JSON handler yet. `engine.RunQL` and `RunXML` always install XML (`engine/engine.go:130-142,162-169`).
4. Static errors currently return in `Result.Errors` with no serialized document (`engine/engine.go:180-187`). The future HTTP adapter must frame those as the 400 XHTML response if exact C++ compatibility is required.

So the answer is: **same XML placement and completion strategy, but not yet the same text or complete HTTP contract**.

## 5. Other response headers

| Header/behavior | Contract | Authority |
|---|---|---|
| CORS on ordinary GET/POST | If the request has a nonempty `Origin`, add `Access-Control-Allow-Origin: *` and `Access-Control-Max-Age: 600`. Without `Origin`, the C++ emits neither. | `../Overpass-API/src/overpass_api/frontend/web_output.cc:136-142,163-169` |
| Requested CORS headers | Echo `Access-Control-Request-Headers` as `Access-Control-Allow-Headers`, when nonempty. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:122-125`; `../Overpass-API/src/overpass_api/frontend/web_output.cc:136-139,163-166` |
| OPTIONS | Add `Access-Control-Allow-Methods: GET, POST, OPTIONS` and source-level `Content-Length: 0`; use a dummy `out;` query so parsing succeeds. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:140-147`; `../Overpass-API/src/overpass_api/frontend/web_output.cc:143-149,170-176` |
| HEAD | Parse/select the requested format and emit headers but suppress the normal payload path. | `../Overpass-API/src/overpass_api/frontend/user_interface.cc:113-121`; `../Overpass-API/src/overpass_api/dispatch/web_query.cc:88-90`; `../Overpass-API/src/overpass_api/frontend/web_output.cc:175-176` |
| Redirect | Only custom output's 302 has `Location`. | `../Overpass-API/src/overpass_api/output_formats/output_custom.cc:545-550` |
| `Retry-After`, cache headers, content disposition | Not emitted by the C++ interpreter. Public frontends can add deployment headers such as `Date`, `Server`, `Vary`, `Transfer-Encoding`, or `Content-Length`; these are not engine contract. | Complete source header paths: `web_output.cc:128-180`; format `write_http_headers` methods cited above |

Source quirk: `Web_Output` still calls the selected handler footer from its destructor after HEAD/OPTIONS. On the observed public instance, HEAD and OPTIONS therefore reported `Content-Length: 8`, corresponding to `\n</osm>\n`; OPTIONS also returned those eight bytes despite the source attempting `Content-Length: 0`. This conflicts with the intended no-body branch. A new server should preserve the useful HEAD/OPTIONS and CORS semantics, not depend on this CGI/destructor artifact, unless a differential test proves a client requires it.

## Verified facts versus unknowns

### Verified

- All status, request-decoding, output-selection, error-framing, and CORS facts above are verified against the named C++ source with line citations.
- GET form, POST form, raw POST, missing input, empty `data`, malformed input, XML, JSON, CSV, JSONP, ignored `info`/`debug`/`redirect` under JSON, CORS, maxsize failure, and 429 were also checked against the public endpoint.
- The public 429 had no `Retry-After`.

### Unknown or deployment-dependent

- A live 504 was not induced. Apache/proxy handling can add headers and can alter HEAD/OPTIONS body accounting.
- Source search proves `info` and `debug` are unused by this revision. An installation-specific wrapper in front of the CGI could give them meaning; that is not `/api/interpreter`'s C++ contract.
- The C++ does not state an input charset and performs byte-level form decoding. UTF-8 is explicit for XML and HTML output; JSON is emitted as `application/json` without a charset.
- Map 001 excludes public-instance fairness. The source tells us that dispatcher rate limiting returns 429 and dispatcher wait timeout returns 504, but it does not decide whether this project's simpler bounded-concurrency adapter should reject immediately or queue briefly.

## Decisions and follow-up tickets now possible

1. **HTTP adapter contract:** parse and validate before writing a success header; return 400 XHTML for input/parse/static failures. Open/admit the query before writing the format header so admission rejection can return 429 or 504.
2. **Execution contract:** after the selected header is written, timeout, maxsize, and other caught engine hard errors remain 200 and must close XML/JSON with an in-document remark.
3. **Request decoder:** support all three requested forms without using request `Content-Type` as the discriminator. Preserve GET-over-body precedence. Implement `bbox` placeholder substitution and JSON `jsonp`; ignore `info` and `debug`. `redirect` is irrelevant while custom output stays out of scope.
4. **Output work:** add a JSON `output.Handler` with the C++ header/footer/`remark` shape before the server can satisfy the map destination. Keep XML as `application/osm3s+xml` and JSON as `application/json`.
5. **Error-text parity follow-up:** align Go hard-error sentences and the `runtime error: ` prefix with `web_query.cc` before byte-for-byte HTTP differential tests.
6. **Concurrency-policy follow-up:** decide and test one bounded-concurrency rule. Recommended mapping: immediate capacity rejection is 429; an admitted request that cannot acquire its execution resource before a server wait deadline is 504. Do not map query `[timeout:]` to 504.
7. **HTTP tests:** table-drive GET/form/raw POST, absent versus empty `data`, 400/429/504/200-runtime-error, XML/JSON content types, CORS, HEAD, OPTIONS, and mid-stream XML/JSON closure. Treat server/proxy headers and the eight-byte CGI HEAD/OPTIONS artifact as non-contract unless a selected real client requires them.
