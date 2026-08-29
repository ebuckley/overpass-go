---
id: 007
title: "How is the server tested, and how is the live differential gated?"
labels: [wayfinder:grilling]
parent: 001
status: open
assignee:
blocked-by: [005]
---

## Question

Every phase of this rewrite has had a strong answer to "how do you know it is
right", and it has always been C++ output. Above the engine there is none, so
the answer has to be designed. The charting session chose three instruments;
this ticket makes them concrete.

Decide:

- **The routine tests.** `httptest` cases over the handler: which request
  forms, which failures, which headers. Where do they live, and what fixture
  data do they run over? Note the repository's own rule — only `output`,
  `statements/print` and `engine` may assert on serialized text — and say
  whether the HTTP package is a fourth exception, and why.
- **The live differential.** Same query to `overpass-api.de` and to this
  server over the same extract, documents diffed. Decide: how the extract and
  the public instance are made to agree at all (a `map?bbox=` download is a
  snapshot of data that keeps moving), what a legitimate difference looks
  like against the known absences — no `uid`, no `changeset`, no history, no
  prepared area database — and above all **how it is gated**, because it must
  never run inside `go test ./...`: a build tag, an environment variable, or
  its own command.
- **The queries.** A differential is only as good as its query list. Which
  queries, and what makes the list representative rather than convenient?
- **What a difference means.** When the two documents differ, what is the
  procedure? Some differences are engine bugs, some are known absences, and
  some are the public instance having different data. A harness that cannot
  tell them apart will be ignored within a week.

Blocked by the seam, because there is nothing to point a test at until the
handler has a shape.
