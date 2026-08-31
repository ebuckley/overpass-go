---
id: 009
title: "What shape is cmd/overpass-server?"
labels: [wayfinder:grilling]
parent: 001
status: closed
assignee: wayfinder-work
blocked-by: [004, 005]
---

## Question

`cmd/overpass` is the repository's only `main`, and its doc comment says why
it adds no behavior: flag parsing, a load and one `engine.RunQL`, so that any
difference from the real instance's output is a difference in the engine and
nowhere else. The server binary should be able to say something as clean.

Decide:

- **One binary or two.** Does `cmd/overpass` grow a `-listen` flag, or is
  `cmd/overpass-server` a second `main`? The two have different lifecycles —
  one query and exit, versus a process that outlives every query — and the
  existing doc comment's promise is easier to keep with two.
- **Configuration.** Flags, environment, or a file: the database path, the
  listen address, the concurrency limit, the limit ceiling that
  `Manager.SetLimitCeiling` exists for, and the timeout defaults. Which of
  these are operator policy and which are per-query?
- **The database at startup.** It is opened read-only and built offline by
  something else. What happens when the file is missing, is an older format
  version — `boltstore.Open` now fails on that deliberately — or is being
  replaced under a running process?
- **Shutdown**, taking whatever ticket
  [How does a running query get stopped, and how many run at once?](004-cancellation-and-concurrency.md)
  decided and making it a signal handler and a drain.
- **What the binary must not do.** Say it in the doc comment, the way
  `cmd/overpass` does: the point is that the server adds no answer of its
  own.

## Resolution

Resolved by a separate Herdr grilling agent.

# Resolution: What shape is `cmd/overpass-server`?

## Scope and authority

This resolution uses the decisions in tickets 004 and 005 as constraints. It also uses the current `cmd/overpass`, `engine.Options`, `resource.Manager.SetLimitCeiling`, and `boltstore.Open` behavior. No repository files were changed.

## Decisions

### 1. Add a second binary

Add `cmd/overpass-server` as a second `main`. Do not add a server mode or `-listen` flag to `cmd/overpass`.

`cmd/overpass` remains the one-query-or-one-conversion command. The server has a different lifecycle: it opens one database, accepts many requests, handles signals, and outlives each query. Keeping separate binaries prevents server-only flags and lifecycle branches from weakening the existing command's statement that query behavior stays in the engine.

Rejected: one binary with a server mode. It would make existing query, stdin, `-save`, and `-index` combinations conditional or invalid and would mix two lifecycle models in one command.

### 2. Use flags only

Use Go command flags. Do not add environment-variable aliases or a configuration file. A service manager or container may construct flags from its own configuration or environment.

Use these flags and defaults:

| Flag | Default | Meaning |
|---|---:|---|
| `-data` | none; required | Existing overpass-go bbolt database |
| `-listen` | `127.0.0.1:8080` | HTTP listen address |
| `-max-query-time` | `3m` | Operator ceiling for one query's execution time |
| `-max-query-size` | `536870912` | Operator ceiling passed to `resource.Limits.ElementLimit` |
| `-max-concurrent` | `2` | Active queries |
| `-max-queued` | `8` | Prepared queries waiting for execution |
| `-queue-timeout` | `30s` | Maximum queue wait |
| `-write-idle-timeout` | `30s` | Maximum time without progress on an underlying response write |
| `-read-header-timeout` | `5s` | Maximum header-read time |
| `-read-timeout` | `30s` | Maximum total request-read time, including the body |
| `-idle-timeout` | `1m` | Keep-alive idle timeout |
| `-graceful-drain` | `30s` | Drain period before query cancellation |
| `-cancel-drain` | `5s` | Cooperative-cancellation period before forced connection close |

The preparation-gate capacity is derived as `max-concurrent + max-queued`; it is not another operator setting.

Negative counts or durations are invalid and stop startup. An empty `-data` or `-listen` is also invalid. The established special zero rules remain:

- `max-queued=0` disables queuing.
- `queue-timeout=0` waits until request cancellation.
- `max-query-time=0` or `max-query-size=0` removes that operator ceiling; the query language's own default still applies when the query omits the setting.
- Zero read, idle, or write-idle timeout disables that network deadline.
- `graceful-drain=0` cancels immediately on shutdown.
- `cancel-drain=0` closes connections immediately after cancellation.

Do not set `http.Server.WriteTimeout`: it is a total response deadline and would terminate a valid long query that continues to make progress. The interpreter's refreshable write-idle deadline is the correct bound.

Rejected: environment aliases and configuration files, because they create precedence rules without adding server behavior. Rejected: binding to all interfaces by default, because this server has no TLS, authentication, rate limiting, or hostile-client fairness. An operator can explicitly use `:8080` behind a proxy or on a controlled network.

### 3. Separate operator policy from query policy

The query owns `[timeout:]`, `[maxsize:]`, and `[out:]`. The operator ceilings can reduce the requested timeout and maxsize but cannot raise or silently replace them. Output selection is never a binary flag.

Concurrency, queue capacity, admission wait, network deadlines, database path, listen address, and shutdown periods are operator policy.

The default ceilings match the existing query defaults: 180 seconds and 536870912. This preserves ordinary query behavior while preventing a query from raising its limits above the configured policy. `-max-query-size` must be documented as the current approximate retained-element budget, not as an exact byte or heap limit.

Rejected: making timeout or output format only server-wide. That would contradict query-language behavior and the prepared-query/output-format decisions. Rejected: a timestamp override; the server uses `db.OSMBase()` so response metadata identifies the database actually queried.

### 4. Open one read-only database and fail fast

Parse and validate flags, then call `boltstore.Open(-data)` before starting the listener. Keep that one `*boltstore.DB` for the process lifetime. The interpreter opens one read transaction per admitted query, as ticket 005 requires.

If the path is missing, inaccessible, not an overpass-go store, damaged at startup, missing required buckets, or has an unsupported format version, print the wrapped `boltstore.Open` error to stderr and exit nonzero. Do not listen in a degraded state. Do not create an empty database, migrate it, fall back to in-memory data, or accept an older version.

If listener creation fails after the database opens, close the database and exit nonzero.

Rejected: delayed opening on the first request, because startup would appear successful without usable data. Rejected: automatic migration, because this process is read-only and the database is built offline.

### 5. Do not hot reload database replacements

The process does not watch the database path and does not reopen it. Every request during one process lifetime uses the database handle opened at startup.

On systems where an atomic pathname replacement is allowed, the running process continues to use the already-open old file; a newly started process opens the replacement. Operators must build a new database at a temporary path, replace the configured path atomically where the operating system permits it, and restart the server. They must not overwrite or mutate the open file in place. On systems that do not permit replacing an open mapped file, replacement must happen after the old process stops.

This gives a clear data identity for the process and avoids requests switching database generations without an explicit lifecycle event.

Rejected: file watching, periodic reopen, or per-request open. These add generation races, error states, and mmap lifecycle complexity to a destination explicitly scoped to static offline-built data.

### 6. Implement the staged shutdown from ticket 004

Handle `os.Interrupt` and `SIGTERM` where available.

On the first signal:

1. Stop accepting new connections.
2. Allow active and already queued requests to continue for `graceful-drain`. Queued requests may take permits released during this period.
3. At the deadline, cancel the process-level query context with the private shutdown cause.
4. Allow `cancel-drain` for queued requests to leave and active requests to stop at bounded checkpoints.
5. Call `http.Server.Close`, finish any handlers that have stopped, and exit.

A second termination signal skips the remaining grace period: cancel queries and close connections immediately.

Close the database after all request transactions have closed on the normal and cooperative shutdown paths. If a query does not stop by the forced-close deadline, process exit is the final bound and the operating system reclaims the read-only database mapping; shutdown must not wait forever in `DB.Close`.

Keep ticket 004's response classifications: shutdown before execution is 503 when writable; cancellation after selected output starts remains 200 with an in-document cancellation error when writing remains possible. `http.Server.Shutdown` alone is not sufficient because it does not cancel query execution contexts.

Rejected: immediate cancellation on every signal, because routine restarts would truncate work that can finish during the grace period. Rejected: unlimited drain, because one query or slow client could prevent process exit.

### 7. Keep the binary behavior-free

The command doc comment must state this boundary:

`cmd/overpass-server` opens one existing read-only database, creates the `/api/interpreter` handler, configures one HTTP server from flags, and translates process signals into staged shutdown. The `interpreter` package owns HTTP request behavior, and `engine` owns query preparation, execution, and output.

The binary must not:

- ingest, build, repair, migrate, or hot-reload data;
- parse queries or inspect query text;
- choose or override output format;
- alter result elements, error framing, status classification, or response documents;
- buffer a complete response;
- share one read transaction across requests;
- implement per-IP fairness, rate limiting, TLS, authentication, or unrelated endpoints; or
- add a second query execution path.

This is the server equivalent of `cmd/overpass`'s current promise: if an interpreter answer differs, the difference is in `interpreter`, `engine`, output, or storage behavior, not in `main`.

## Verification required during implementation

Implementation must test flag validation and defaults, fail-fast database errors including an old format version, bind failure cleanup, one process-lifetime database with one transaction per request, and no path-based hot reload. Lifecycle tests must cover first- and second-signal behavior, graceful completion, forced cancellation, forced connection close, permit and transaction cleanup, and a bounded process exit. Test network read, idle, and refreshable write-idle deadlines without turning the write-idle timeout into a total response timeout.

Run `go build ./...`, `go vet ./...`, `go test ./...`, and the race-enabled concurrency tests required by ticket 004.

## Follow-up tickets and remaining fog

1. Implement the `interpreter` prepared-query, cancellation, admission, streaming, and transaction-error seams decided by tickets 004-006 before or with this binary.
2. Add deployment documentation for offline build, atomic replacement where supported, and mandatory restart. Cross-platform replacement behavior differs because an open bbolt database is memory-mapped.
3. The maxsize ceiling is still approximate element accounting, not a heap-byte limit. Large tags, geometry, parser trees, and temporary slices remain memory-accounting fog.
4. Measure the conservative concurrency and timeout defaults with the New Zealand database before publishing production tuning guidance.
5. Structured logs, metrics, health/readiness endpoints, TLS, authentication, and container/service definitions remain outside this destination.

No glossary change is needed: these are process and operator mechanisms, not new query-domain terms. No ADR is needed because the decisions are explicit in command flags and package ownership, and remain locally reversible.
