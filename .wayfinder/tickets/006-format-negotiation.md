---
id: 006
title: "Who chooses the output format, and when?"
labels: [wayfinder:grilling]
parent: 001
status: open
assignee:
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
