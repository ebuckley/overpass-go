---
id: 005
title: "Where does the HTTP seam go?"
labels: [wayfinder:grilling]
parent: 001
status: open
assignee:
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
