---
id: 004
title: "How does a running query get stopped, and how many run at once?"
labels: [wayfinder:grilling]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: []
---

## Question

The engine has a cooperative budget already: `resource.Limits`, `HealthCheck`
panicking with a `ResourceError`, `osm-script` installing `[timeout:]` and
`[maxsize:]`, and `Manager.SetLimitCeiling` so a hostile query cannot raise
its own. What it has is *time spent*, checked at the call sites that
remembered to check. What a server needs is different in kind.

Decide:

- **Is cooperative `HealthCheck` enough?** Find the loops that can run long
  without reaching one — a full scan in `query.fullScan`, `changed`, `user`,
  `coordquery`, a `boltstore` cursor walk, a big `recurse`. Is there a call
  site where a query can run past its deadline unbounded? If so, is the fix
  more `HealthCheck` calls, or something else?
- **Does `context.Context` reach the statement layer?** There is none in the
  engine today. Threading one through every `Execute` is invasive and would
  touch every statement package; extending `HealthCheck` to observe a
  cancelled context at the sites it already occupies is nearly free. The
  second is a divergence from a Go idiom, so it must be argued for, not
  assumed. Decide which, and say what it costs.
- **A client hanging up.** When the HTTP request is cancelled, what stops the
  query? The answer is the same mechanism as the deadline, or it is a second
  mechanism, and one of those is worse.
- **How many queries at once**: a bounded worker pool, a queue with a depth,
  or nothing. What does a request that arrives over the limit get — a wait, a
  429, or a slot? Note that the fairness half of this is out of scope; this
  is the correctness half, keeping one machine alive.
- **Shutdown.** A graceful shutdown has to drain or stop in-flight queries,
  which is the same problem again. It is inside the destination for exactly
  that reason.

Consult `codebase-design`: this is a seam question and the seam is inside
finished code.

## Resolution

Resolved by the Herdr grilling agent with user confirmation.

# Resolution: Cancellation and concurrency

## Scope and findings

The current cooperative checks are not sufficient for a server. Several paths can exceed a deadline by an arbitrarily large amount relative to the configured timeout because they call `HealthCheck` only after all work is complete. These paths include:

- `query.fullScan` and ID-restricted reads;
- the full scans in `changed` and `user`;
- `bbox-query`, `area-query`, `around`, and `polygon-query` scans;
- `coord-query` collection and area construction;
- `boltstore` cursor and index walks;
- `recurse` membership scans and transitive fixed-point loops;
- quadratic way chaining in `make-area`;
- evaluator, geometry, sorting, and set-filter loops; and
- `print` sorting, geometry construction, and serialization.

The C++ source also places several checks inside `query` and `recurse`, not only at statement completion. Go cannot safely terminate one in-process query goroutine. Strict preemption would require process isolation, which this destination does not use.

## Decisions

### 1. Use cooperative cancellation with bounded checkpoints

Keep query execution in process. Cancellation remains cooperative, but unchecked work must have a defined bound.

The checkpoint contract is:

- Check once for every element yielded by a store scan or ID lookup.
- Check once for every element written to output.
- Check at least once per 256 primitive iterations in nested member, node-reference, geometry, sorting, filtering, and fixed-point work.
- Check immediately before and after a potentially blocking operation.
- Split a large helper operation or give it a checkpoint callback if its caller cannot meet this bound.

A request-local transaction adapter must enforce scan and lookup checks so that each statement author does not have to remember them. The adapter must preserve optional store behavior such as `store.ParentIndex`; it must not make an unindexed transaction appear indexed or hide the transaction-error seam. CPU-heavy statement and helper loops still need explicit checks.

This gives bounded cancellation latency in units of work. It is not a hard real-time guarantee. An operating-system page fault or another non-interruptible operation can still delay a checkpoint.

Rejected alternatives:

- **Keep the current final checks:** a full database scan or large output can finish before cancellation is observed.
- **Use process isolation:** it gives hard termination but adds process, database, streaming, and error-propagation complexity that is not justified for this one-machine destination.

### 2. Carry context through `Manager`, not every statement interface

Add `Context context.Context` to `engine.Options`; nil means `context.Background()`. Store it in the request-local `resource.Manager`. `Manager.HealthCheck` observes it.

Do not add `context.Context` to `Statement.Execute` or every evaluator and constraint interface. Statements and internal helpers use the existing manager checkpoint seam. This keeps the finished statement interface small and avoids changes across every statement package.

At each checkpoint, use this precedence:

1. context cancellation or context deadline;
2. query or operator timeout;
3. element limit.

This makes client and shutdown cancellation deterministic while retaining timeout-before-space precedence when the context is active.

Rejected alternative:

- **Thread context through every `Execute` call:** this is idiomatic at a new Go seam, but here it creates a broad, shallow change through finished code without improving cancellation coverage. Checkpoint placement is still required.

### 3. Use a distinct cancellation hard error

Add `diagnostics.CancellationError`, and recover it in `dispatch.RunTopLevel` like the existing hard runtime errors. It must unwrap its cause so callers can use `errors.Is` with `context.Canceled` and `context.DeadlineExceeded`.

Stable messages are:

- canceled context: `Query cancelled.`
- expired context deadline: `Query timed out.`

Do not use `diagnostics.ContextError`; that term already means an invalid query execution context. Do not use `ResourceError`; its existing `Query run out of resources` framing is false for a disconnect or shutdown.

A query's own `[timeout:]` and `[maxsize:]` failures remain resource failures. As already decided by the HTTP contract, failures after output starts remain HTTP 200 with an in-document error and a closed document.

### 4. Use one mechanism for timeout, disconnect, and shutdown

The HTTP request context reaches `engine.Options.Context`. A client hangup cancels that context, and the next bounded checkpoint stops execution. A response write failure also cancels the request-local execution context.

A process-level context is combined with each request context. Use `context.WithCancelCause` and a private shutdown cause so the handler can distinguish server shutdown from a client disconnect.

There is no second query-stop mechanism.

Rejected alternatives:

- **Set a flag outside the manager:** this duplicates cancellation state and requires a second polling path.
- **Let a disconnected query finish:** it wastes a scarce execution permit and keeps its read transaction open.

### 5. Use a bounded semaphore-style execution gate and queue

The `interpreter` package owns admission policy. Do not create a worker pool. Each admitted HTTP request runs in its existing goroutine and owns one read transaction.

`interpreter.Options` has these operator settings:

- `MaxConcurrent`: maximum active queries;
- `MaxQueued`: maximum prepared queries waiting for a permit;
- `QueueTimeout`: maximum admission wait; and
- the separate write-idle timeout described below.

Admission behavior is:

- If a permit is free, run immediately.
- If no permit is free and queue space remains, wait.
- If the queue is full, return 429 XHTML.
- If `QueueTimeout` expires, return 504 XHTML.
- If the client context ends while queued, stop waiting and do not open a transaction or try to write a second response.

The gate does not promise FIFO order. Fairness and per-client policy remain out of scope.

Package zero-value rules are:

- `MaxConcurrent == 0`: use 1;
- `MaxQueued == 0`: do not queue; reject excess requests with 429;
- `QueueTimeout == 0`: use only request-context cancellation; and
- a negative value is invalid configuration and makes `interpreter.New` panic.

`cmd/overpass-server` defaults are:

- 2 active queries;
- 8 queued queries; and
- a 30-second queue timeout.

Rejected alternatives:

- **No bound:** concurrent scans and result construction can exhaust one machine.
- **A worker pool:** request contexts, response writers, and transactions would have to cross a job handoff without adding useful control beyond a semaphore.
- **Immediate rejection only:** supported by `MaxQueued == 0`, but not the binary default because a short bounded queue absorbs normal bursts.
- **An unbounded wait:** waiting requests retain request and prepared-query memory.

### 6. Bound preparation before decoding and parsing

A 16 MiB per-request limit does not bound the number of concurrent 16 MiB bodies and syntax trees. Add a separate, non-waiting preparation gate with capacity `MaxConcurrent + MaxQueued`.

Acquire it before reading the request body. If it is full, return 429 immediately. Release it after preparation, for both valid and invalid queries. A valid prepared query then enters the execution gate and its queue.

This explicitly changes ticket 005's normal decode, prepare, then admit order under overload. A malformed request can receive 429 instead of 400 when the preparation gate is full. Machine survival takes precedence in that case.

Rejected alternative:

- **Rely only on the execution gate:** hostile concurrent parsing remains unbounded even though execution is bounded.

### 7. Hold an execution permit through all query-owned work

Acquire the execution permit before the read transaction starts. Release it only after:

1. the transaction is open;
2. selected output has streamed and execution has ended;
3. transaction corruption has been checked before the footer;
4. the footer and fixed-size response buffer have been flushed; and
5. the transaction has been closed.

Use `defer` so cancellation and every hard-error path release the permit and close the transaction.

This definition of an active query includes storage and output work. It prevents slow output from escaping the concurrency limit.

### 8. Add an idle write deadline

A connected client that does not read can block `ResponseWriter.Write` without canceling its request context. Checkpoints cannot run during that blocked call.

Use an operator-configured write-idle timeout with a 30-second binary default. Refresh the deadline before every underlying response write, including buffer flushes. This is an idle deadline, not a total response deadline. A long query may continue while it makes output progress.

When a write fails, cancel the request-local execution context, close the transaction, release the permit, and log the write failure. Do not try to replace a partially written response with an XHTML error.

Rejected alternatives:

- **No write deadline:** one slow client can hold an execution permit forever.
- **One total response deadline:** it can terminate a valid long query even while output continues to make progress.

### 9. Drain, then cancel, during shutdown

Shutdown is staged:

1. Stop accepting new connections.
2. Let queued and active requests continue during the graceful-drain period. Queued requests may use permits released by completed requests.
3. When that period expires, cancel the process-level query context.
4. Queued requests stop without opening transactions. Active requests stop at bounded checkpoints.
5. Allow a short cooperative-cancellation drain, then call `http.Server.Close` and exit.

Binary defaults are:

- 30 seconds for graceful drain; and
- 5 seconds after cancellation before forced connection close.

Expose both as command flags. Zero graceful-drain time means cancel immediately. Zero cancellation-drain time means close connections immediately after cancellation.

`http.Server.Shutdown` alone is not sufficient because it waits for handlers but does not cancel their request contexts.

Shutdown response classification is:

- forced shutdown before execution starts: 503 XHTML, if the connection remains writable;
- queue timeout: 504 XHTML;
- queue-full or preparation-gate rejection: 429 XHTML;
- client disconnect while queued: no second response attempt; and
- forced shutdown after selected output starts: retain HTTP 200 and emit the selected-format cancellation error if writing is still possible.

Rejected alternatives:

- **Drain without a deadline:** one query or client can prevent process exit forever.
- **Cancel immediately on every shutdown:** routine deployments truncate queries that could finish within a short grace period.

### 10. Charge retained space incrementally

The same audit must fix the current peak-memory problem in element accounting. Many statements construct a complete result and only then charge it to `HealthCheck`.

Use `HealthCheck(0, 0)` for scan and CPU progress. Before a statement retains a new result element or substantial geometry item, use `HealthCheck(0, 1)` or the established equivalent. Remove or adjust final bulk charges so the same element is not counted twice. Do not charge a scanned element that is immediately discarded.

This keeps the existing approximate element-based `[maxsize:]` model but makes an oversized retained result fail before the complete result is allocated.

Rejected alternative:

- **Keep bulk charging at statement completion:** the query can already have caused the memory spike when the limit fires.

## Required verification

Implementation tests must cover:

- cancellation during each full store scan and each indexed scan;
- cancellation inside `query`, `changed`, `user`, `coord-query`, `recurse`, `make-area`, geometry, evaluator, sorting, and output loops;
- the 256-iteration inner-loop bound;
- cancellation during XML and JSON streaming;
- `errors.Is` for canceled and deadline causes;
- cancellation-versus-quota precedence;
- incremental space charging without double counting;
- no transaction or permit leaks after panic, cancellation, write failure, or corruption;
- active and queued capacity under concurrent requests;
- preparation-gate 429, queue-full 429, queue-timeout 504, and shutdown 503;
- client cancellation while queued and while active;
- graceful completion before the shutdown deadline and forced cancellation after it;
- blocked output released by the idle write deadline; and
- preservation of `store.ParentIndex` behavior through the checked transaction adapter.

Run race-enabled concurrency tests in addition to the repository's normal build, vet, and test commands.

## Follow-up tickets and remaining fog

1. **Checkpoint implementation audit:** this is cross-cutting work in `resource`, `engine`, store adapters, statements, evaluators, geometry helpers, and output. Keep a checklist of every potentially large loop.
2. **Admission implementation:** add the preparation gate, execution semaphore, bounded queue, status mappings, and leak tests to `interpreter`.
3. **Server lifecycle:** ticket 009 must expose the agreed concurrency, queue, queue-timeout, write-idle, graceful-drain, and cancellation-drain settings and implement staged shutdown.
4. **Read-side HTTP limits:** the preparation gate bounds active body reads, but the binary still needs header and body read deadlines and suitable connection controls for slow clients.
5. **Transaction error seam:** the checked transaction adapter must compose with the existing requirement to observe `boltstore.Tx.Err()` before the footer.
6. **Exact memory accounting remains fog:** `resource.Limits` counts elements, not bytes. Large tags, member arrays, geometry, parser trees, and temporary slices can use very different amounts of memory. Incremental charging reduces the peak but does not make `[maxsize:]` an exact heap limit.
7. **Checkpoint cost needs measurement:** benchmark full bbolt scans, recurse, geometry, and output after the audit. Keep the agreed bound unless measurements show that the adapter needs a cheaper checkpoint fast path.
8. **Capacity tuning needs real-data measurements:** the binary defaults are conservative. The New Zealand scale work should measure memory and throughput before deployment guidance recommends larger values.
9. **Error-text parity remains separate:** ticket 002 already identified differences in C++ runtime-error framing. Cancellation adds stable new text but does not resolve the existing resource-error prefix differences.

No glossary change is needed. These are execution and admission mechanisms, not new query-domain concepts. No ADR is needed because the decisions are visible in the package interfaces and remain locally reversible.
