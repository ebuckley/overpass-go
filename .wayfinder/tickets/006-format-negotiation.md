---
id: 006
title: "Who chooses the output format, and when?"
labels: [wayfinder:grilling]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [003, 005]
---

## Question

The format is chosen *inside the query text* — `[out:json]` is a setting that
`ql/script.go` parses and `osm-script` carries — but the `Content-Type` is an
HTTP header that must be written before the first byte of the body. The two
facts are in tension, and this ticket resolves it.

Decide:

- **Where the format is known.** Is it read off the parsed root statement
  before execution, sniffed out of the query text at the HTTP layer, or
  decided by the caller and imposed on the query? The C++ answer is in
  `web_output.cc`; follow it unless there is a reason not to.
- **What `[out:json]` does today.** `ql/script.go` handles the settings
  header, but `output` has one implementation. Is `[out:json]` currently a
  static error, silently ignored, or something else? Whatever it is, a
  client will meet it.
- **How the `Handler` is selected**, and whether `output.Handler` needs
  anything new — a content type, a name — or whether the selection belongs
  wholly to the HTTP layer.
- **The unsupported formats.** `[out:csv]` and `[out:custom]`/`[out:popup]`
  are out of scope, so a query that asks for one must fail in a way a client
  understands. Which error, in which format, with which status code?

Blocked by the JSON research and by the seam, because the answer is a
division of work between the two.

# Resolution: Who chooses the output format, and when?

## Decision

The query chooses its output format during preparation. The HTTP adapter does not inspect raw query text and does not impose a format.

The preparation flow is:

1. Decode the request.
2. Parse the query once.
3. Validate all parse and static diagnostics.
4. Read the selected format from prepared-query metadata.
5. Validate format-specific request options.
6. Complete admission and open the read transaction.
7. Set the selected `Content-Type` and status 200.
8. Create the selected `output.Handler` and stream execution.

A query with no output setting selects XML. HTTP `Accept` does not affect this choice.

This follows the C++ design. QL selects the output handler while it parses the settings header (`map_ql_parser.cc:388-416`). XML selects it when it constructs `osm-script` (`osm_script.cc:67-113`). The selected handler exists before `Web_Output::write_payload_header` writes the success response (`web_output.cc:153-180`).

## Prepared-query seam

Store the selected format in per-query parsed metadata. Do not read it by type-asserting the concrete root statement. Do not parse or search the source again in `interpreter`.

`engine.PrepareQL` and `engine.PrepareXML` return an immutable, request-local `PreparedQuery`. Its format method returns a closed `output.Format` value:

```go
type Format uint8

const (
    FormatXML Format = iota
    FormatJSON
)

func (f Format) Name() string
func (f Format) ContentType() string
func (f Format) NewHandler(w io.Writer, cfg HandlerConfig) Handler
```

The exact names can change during implementation, but these responsibilities must stay together. `PreparedQuery.OutputFormat()` returns the selected `output.Format` after successful preparation.

The media types are exact:

| Format | Content-Type |
|---|---|
| XML | `application/osm3s+xml` |
| JSON | `application/json` |
| Any pre-output error | `text/html; charset=utf-8` |

Do not add `Name` or `ContentType` methods to `output.Handler`. The handler interface remains the serialization seam used by `print`. Format description and handler construction belong to `output.Format`. This keeps HTTP facts out of statement execution while giving the HTTP adapter the metadata it needs before body output.

Each request gets a new handler. Handlers contain request-local write and document state and must not be shared.

## Format-specific request options

The `output` package owns validation of format-specific options because it owns the format contract. The interpreter supplies decoded options and converts a configuration failure into a pre-output HTTP error.

The first option is `jsonp`:

- Only JSON uses it.
- Valid characters are letters, digits, `_`, and `.`.
- Valid JSONP adds callback framing but keeps `application/json`.
- Invalid JSONP returns status 400 with the C++ encoding-error XHTML document.
- XML ignores `jsonp`, as C++ does.
- Validation must finish before admission and before status 200.
- `NewHandler` receives only validated configuration. It must not discover a JSONP error in `WriteHeader`.

A small configuration step can have this conceptual form:

```go
cfg, err := format.Configure(output.HandlerOptions{JSONP: value})
```

## Query and caller ownership

Normal execution is query-owned:

- `PrepareQL` and `PrepareXML` select from query text.
- `PreparedQuery.Run` uses the selected format.
- `RunQL` and `RunXML` must honor the query format.
- A missing setting defaults to XML.
- The HTTP adapter must use this path.

Keep the current caller-supplied handler seam as an explicit low-level override for tests and embedding. Name or document it as `RunWithHandler` when compatibility permits. This override can intentionally disagree with the query. The HTTP adapter must never use it.

Operator policy can cap timeout and size, but it cannot silently replace the query format.

## Current Go behavior

The two front ends currently disagree:

- QL `[out:json]` records this static error and does not execute:

  `The output format "json" is not implemented in this rewrite; only "xml" is.`

  This behavior is in `ql/script.go:62-95`.

- XML `<osm-script output="json">` is accepted and silently emits XML. `statements/osmscript.New` accepts `output` but does not validate or use it, and `engine.RunXML` always creates an XML handler.

Neither behavior is the destination contract. Land JSON serialization and format negotiation atomically:

- Before that atomic change, JSON must not be silently accepted.
- After it, both QL and XML select JSON correctly.
- At no point may a JSON request silently produce XML.

Both front ends must use the same format registry and prepared metadata.

## Defaults and exact names

Match C++ behavior:

- No QL `[out:]`: XML.
- No XML `output` attribute: XML.
- Explicit `[out:]` or XML `output=""`: invalid empty format name.
- Names are exact and case-sensitive. `JSON` is not `json`.
- Repeated QL settings are processed from left to right.
- The last valid setting selects the format.
- Any invalid occurrence still records an error and prevents execution.
- XML and JSON factories ignore extra setup tokens. For compatibility, `[out:json(foo)]` still selects JSON and parsing skips to `]`.

The last rule is an upstream quirk. The C++ XML and JSON factories do not consume setup tokens; the QL parser then clears input through the closing bracket.

## Unsupported formats

Only XML and JSON are registered. CSV, custom, and popup remain out of scope.

Treat an out-of-scope name as an unavailable C++ output factory:

| Input | Diagnostic class | Message | HTTP result |
|---|---|---|---|
| QL `[out:csv]` | Parse error | `Unknown output format: csv` | 400 XHTML |
| QL `[out:custom]` | Parse error | `Unknown output format: custom` | 400 XHTML |
| QL `[out:popup]` | Parse error | `Unknown output format: popup` | 400 XHTML |
| XML `output="csv"` and equivalents | Static error | `Unknown output format: <name>` | 400 XHTML |
| Any other unknown name | Parse error for QL; static error for XML | `Unknown output format: <name>` | 400 XHTML |

The response is always `text/html; charset=utf-8`. It is not an XML or JSON payload because selected-format output has not started.

For QL, consume the complete settings clause after this error, including a CSV configuration such as `[out:csv(...)]`. Do not add misleading follow-on errors only because CSV is unavailable.

Replace the current rewrite-specific “not implemented” message with the C++ `Unknown output format: X` message.

## Diagnostics requirement

The current `diagnostics.ErrorOutput` merges parser failures and statement-construction failures into one static-error list. The HTTP contract needs the C++ distinction between:

- encoding errors;
- parse errors;
- static errors.

Add enough pre-execution diagnostic structure to preserve these labels in the XHTML error document. Statement constructors continue to use `AddStaticError`; they do not need a new failure model.

Any parse, configuration, or static error prevents execution. The interpreter checks diagnostics before it reads `OutputFormat` for success handling.

## Failure timing

Format choice and option validation happen before output. Therefore:

- unsupported format: 400 XHTML;
- invalid JSONP: 400 XHTML encoding error;
- other parse or static error: 400 XHTML;
- admission rejection or transaction-open failure: the status selected by the HTTP seam, still XHTML;
- timeout, maxsize, cancellation, or another caught execution failure after output starts: status 200, with an XML or JSON in-document runtime remark and the selected footer.

The handler is selected before success headers, but the body remains streamed. Do not buffer the complete response to recover a later status code.

## Rejected alternatives

- **Inspect raw query text in HTTP:** duplicates parser rules and can disagree with execution.
- **Use the `Accept` header:** creates a second format authority and differs from C++.
- **Let HTTP impose XML or JSON:** contradicts the query-owned `[out:]` contract.
- **Parse twice:** wastes work and risks different header and execution choices.
- **Read a concrete `osm-script` field through a type assertion:** couples `engine` to one statement implementation and does not fit both parser paths cleanly.
- **Put media type methods on `output.Handler`:** mixes format description with the serialization seam.
- **Return unsupported-format errors in the requested format:** output selection failed, so no requested-format document exists.
- **Accept JSON and emit XML until JSON is complete:** a silent protocol violation.
- **Buffer output before selecting headers:** unnecessary; preparation already provides the format before execution.

## Acceptance tests

Add tests for all of these cases:

1. QL and XML with omitted format select XML.
2. QL and XML with explicit XML select XML.
3. QL and XML with explicit JSON select JSON.
4. XML and JSON success responses use their exact media types.
5. Unknown, unsupported, empty, and case-mismatched names fail with exact messages.
6. QL format failures are parse errors; XML root format failures are static errors.
7. All pre-output failures return 400 XHTML and contain no XML/JSON payload preamble.
8. Repeated QL settings follow the last-valid rule, while any invalid setting prevents execution.
9. Extra XML/JSON setup tokens are ignored through the closing bracket.
10. CSV configuration is consumed without cascading parser errors, then fails as unavailable.
11. Valid JSONP wraps JSON and keeps `application/json`.
12. Invalid JSONP returns a 400 XHTML encoding error before admission.
13. JSONP is ignored for XML.
14. `Accept` is ignored.
15. `RunQL` and `RunXML` honor the query-selected format.
16. The explicit caller-handler seam still overrides format for tests and embedding.
17. The HTTP request is parsed once between decode and execution.
18. A selected-format runtime failure keeps status 200 and closes the XML or JSON document correctly.

Use byte-for-byte XML and JSON fixtures where available. Ticket 003 established that C++ JSON byte oracles can be generated even though expected JSON files are not checked in.

## Documentation decision

No ADR is needed. The choice follows the C++ contract and the prepared-query seam, and it is not a surprising trade-off.

No glossary change is required. “Output format” is a query setting with its ordinary Overpass meaning; the implementation types do not add a new domain concept.

## Implementation hand-off

This resolution enables these changes:

1. Add `output.Format`, format configuration, and the JSON adapter.
2. Add format and diagnostic metadata to query preparation.
3. Make QL and XML use one format lookup path.
4. Add `engine.PrepareQL` and `engine.PrepareXML` and query-owned execution.
5. Keep an explicit caller-handler override outside the HTTP path.
6. Make `interpreter` set `Content-Type` from the prepared format before streaming.
7. Add the acceptance matrix above.

No repository implementation was changed during this grilling ticket. Source-presence checks passed for the C++ files used as authority. The working tree only shows the Wayfinder claim on ticket 006.