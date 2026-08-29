---
id: 004
title: "How does a running query get stopped, and how many run at once?"
labels: [wayfinder:grilling]
parent: 001
status: open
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
