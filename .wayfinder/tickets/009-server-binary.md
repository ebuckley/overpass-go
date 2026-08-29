---
id: 009
title: "What shape is cmd/overpass-server?"
labels: [wayfinder:grilling]
parent: 001
status: open
assignee:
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
