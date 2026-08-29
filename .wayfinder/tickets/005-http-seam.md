---
id: 005
title: "Where does the HTTP seam go?"
labels: [wayfinder:grilling]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [002]
---

## Question

`engine.RunQL(src, txn, w, opts)` is the front door today: one query, one
store transaction, one writer. A server is many of those over one database,
and the shape of the package that sits between them is this ticket.

Decide:

- **The package and its interface.** A new top-level package beside `engine`
  — its name, and whether its product is an `http.Handler`, a
  `http.ServeMux`, or something narrower that a `main` wraps. The
  dependency direction matters as much here as it does at `ql`/`statement`.
- **Who owns the store.** `boltstore.DB` is opened once; a `Tx` is a read
  transaction, and `Tx.Err` exists because a corrupt value has nowhere else
  to go. One transaction per request, or one for the life of the process?
  Note the promise `boltstore.Tx` makes: one goroutine at a time. That
  promise decides this, and the follow-up entry in `PLAN.md` says why.
- **What `engine.Options` has to grow**, and what the handler decides versus
  what the query text decides.
- **Streaming or buffering.** `engine.Run` writes as it goes, which is what
  makes a mid-stream error possible at all. If the response streams, the
  status code is committed before the query can fail; if it buffers, a large
  answer is held in memory twice and `[maxsize:]` no longer bounds the
  server. The answer to ticket
  [What is /api/interpreter's wire contract?](002-interpreter-http-contract.md)
  constrains this, which is why that one blocks this one.

Consult `codebase-design`.

## Resolution

Resolved by a separate Herdr grilling agent.

# Resolution: Where the HTTP seam goes

## Decision

Create a top-level `interpreter` package beside `engine`.

Its public constructor is:

```go
func New(db *boltstore.DB, opts interpreter.Options) http.Handler
```

The returned handler implements the `/api/interpreter` wire contract. `cmd/overpass-server` mounts it at `/api/interpreter`, but the package does not create a listener or own unrelated routes. It does not return an `http.ServeMux`.

`cmd/overpass-server` opens one read-only `boltstore.DB` at startup and closes it during shutdown. The handler keeps a reference to that database but does not own its lifecycle.

For each admitted request, the handler starts one `boltstore.Tx`, uses it for the complete query, checks its error state, and closes it. A transaction is never shared between requests or goroutines. This preserves one snapshot for the complete query and follows `boltstore.Tx`'s one-goroutine contract.

## Engine seam

Add an immutable, request-local prepared-query seam to `engine`. Its conceptual use is:

```go
prepared := engine.PrepareQL(src)
if prepared.Errors().HasStaticError() {
    // Write the 400 XHTML error response.
}

format := prepared.OutputFormat()
result, err := prepared.Run(txn, handler, opts)
```

The exact output-format type and handler-selection method remain for ticket 006. Keep `engine.RunQL` as a convenience wrapper for current library and command callers.

This seam lets `interpreter` decode and parse once, report static errors before success output starts, and discover the requested format without importing `ql`, `statement`, or statement packages. The request order is:

1. Decode and bound the request.
2. Prepare and statically validate the query.
3. Apply admission policy.
4. Open the request transaction.
5. Set the selected success headers and commit status 200.
6. Stream execution.
7. Check the transaction error before writing the output footer.
8. Close the transaction.

The engine or store must provide a small error-reporting seam so an error from `boltstore.Tx.Err()` is observed before the footer. A decode fault must become a caught runtime error in the selected document. Checking `Tx.Err()` only after the current `engine.Run` returns is too late because `engine.Run` has already written the footer.

## Options and policy ownership

Add only this field to `engine.Options` for HTTP execution:

```go
Context context.Context // nil means context.Background()
```

`resource.Manager.HealthCheck` must observe this context. Request cancellation, client disconnect, server shutdown, and operator deadlines then use the same hard-error path as query resource failures. Ticket 004 still owns the required health-check coverage and cancellation implementation details.

Keep `interpreter.Options` separate from `engine.Options`. It contains operator policy only. Initially this includes the hard `resource.Limits` ceiling; ticket 004 can add concurrency and admission settings. For each request, `interpreter` constructs `engine.Options` as follows:

- `Timestamp`: `db.OSMBase()`.
- `Limits`: the operator ceiling from `interpreter.Options`.
- `Context`: the request context.
- `Generator`: the engine default unless a later server requirement adds an operator setting.
- `AreaTimestamp`: empty until a prepared area database exists.

The query text owns requested `[timeout:]`, `[maxsize:]`, and `[out:]`. Operator policy can cap query limits but cannot let a query raise a ceiling or silently override its output format. HTTP methods, paths, request decoding, response headers, status codes, and admission configuration do not belong in `engine.Options`.

## Streaming and failures

Stream the selected output to `http.ResponseWriter`. A fixed-size `bufio.Writer` is allowed to reduce small writes, but the complete response must not be buffered. Flush the transport buffer before the request returns.

Parsing, validation, admission, and transaction creation happen before status 200 is committed. After the selected payload starts, timeout, maxsize, cancellation, transaction corruption, and other caught execution errors keep status 200, add the selected-format runtime remark, and close the document. This preserves the C++ contract and prevents a complete large answer from being held in memory twice.

Use these pre-output classifications:

- Invalid input, parse errors, and statement static errors: 400 XHTML.
- Immediate admission rejection: 429 XHTML, subject to ticket 004's final admission rule.
- Admission wait timeout: 504 XHTML, subject to ticket 004's final admission rule.
- Failure to start a read transaction: 500 XHTML and a server log.
- Response write failure or client disconnect: cancel execution where possible, log the write error, and do not try to write a second HTTP error document.

A query's own `[timeout:]` or `[maxsize:]` failure is not a 504. It happens after payload start and remains a 200 response with an in-document runtime error.

## Reasons

- `http.Handler` is the standard Go composition and `httptest` seam. It is smaller and deeper than exposing a mux or a custom request interface.
- `interpreter` names the one domain endpoint. `server` would incorrectly suggest ownership of listeners, health routes, logs, and process shutdown.
- One database with one transaction per request supports concurrent snapshots without violating `boltstore.Tx`'s unsynchronized error state.
- A prepared query keeps parsing and statement registration inside `engine`, avoids duplicate parsing, and permits correct pre-output status and content-type decisions.
- A request context in `engine.Options` adds cancellation without threading `context.Context` through every statement interface.
- Streaming matches the researched C++ wire contract and keeps memory use bounded independently of response size.

## Rejected alternatives

- **Return `http.ServeMux`:** too broad and shallow for one endpoint; it also takes unrelated routing ownership from the binary.
- **Expose a custom function narrower than `http.Handler`:** duplicates the standard Go HTTP seam and weakens composition and testing.
- **Name the package `server`:** too broad for an interpreter-only module.
- **Open the database inside `interpreter.New`:** mixes process lifecycle and path configuration into request behavior and makes startup failure handling less clear.
- **Use one process-lifetime transaction:** violates the one-goroutine promise under concurrent requests, pins one snapshot, and holds the mmap for the process lifetime.
- **Share a transaction behind a mutex:** serializes all query execution and hides the wrong ownership model.
- **Accept `engine.Options` directly in `interpreter.New`:** leaks engine assembly details, permits a stale shared context, and permits metadata to differ from the database.
- **Inspect or sniff query text in the HTTP package:** duplicates parser behavior and breaks dependency locality.
- **Parse the query twice:** wastes work and risks disagreement between header selection and execution.
- **Buffer the complete response:** holds a large answer in memory again, weakens server resource bounds, and removes compatible mid-stream error behavior.
- **Map query timeout to 504:** contradicts the established `/api/interpreter` contract.
- **Report `Tx.Err()` only in logs after execution:** can return a silently incomplete but apparently successful document.

## Follow-up tickets and fog

1. **Ticket 004 — cancellation and concurrency:** identify long loops without adequate `HealthCheck` calls; make `HealthCheck` observe `engine.Options.Context`; decide worker capacity, queue behavior, 429 versus wait/504, client-disconnect handling, and shutdown drain or cancellation.
2. **Ticket 006 — format negotiation:** define the prepared query's output-format value, add JSON selection, select `output.Handler` before success headers, and return 400 XHTML for unsupported formats.
3. **Transaction error seam:** decide the smallest engine/store shape for checking `Tx.Err()` before the footer, including precedence when execution and decoding both fail.
4. **Error-text parity:** add the C++ `runtime error: ` prefix and align resource-error text before byte-for-byte HTTP differential tests.
5. **HTTP implementation tests:** cover request decoding, prepared-query validation, one transaction per request, transaction-start failure, transaction corruption before footer, streaming completion, write failure, and the 400/429/504/500/200 classifications.
6. **Admission ordering fog:** this resolution prepares and validates before admission to match the existing C++ flow. Ticket 004 must confirm that bounded request size and HTTP server controls are sufficient to prevent unbounded concurrent parse work, or add a separate parse-admission bound.
7. **No ADR or glossary change is required now:** this seam is explicit in the package interfaces and is not yet a hard-to-reverse, surprising domain trade-off. The implementation can add a glossary term for “Prepared Query” if it becomes query-visible project vocabulary rather than an engine implementation state.
