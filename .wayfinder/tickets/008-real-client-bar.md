---
id: 008
title: "Which real client is the bar, and what does it demand?"
labels: [wayfinder:grilling]
parent: 001
status: open
assignee:
blocked-by: [005, 006]
---

## Question

The destination is reached when a real client works against the binary. This
ticket names the client and finds out what it needs, before the server is
built rather than after.

Decide:

- **Which client.** `overpy` talks to `/api/interpreter` alone and is
  scriptable, which makes it a test. Overpass Turbo and `osmtogeojson` are
  what a person would actually use, and they poll `/api/status`, which is
  currently fog. A CLI like `osmtogeojson` sits between. Pick one as the bar
  and say why the others are not.
- **What it sends.** Which request form, which headers, which settings, and
  whether it depends on anything ticket
  [What is /api/interpreter's wire contract?](002-interpreter-http-contract.md)
  found that this map had not planned to serve.
- **Whether `/api/status` gets promoted.** This is the one ticket allowed to
  pull it out of the fog and into the destination, and only if the chosen
  client cannot work without it. If it does get promoted, say what a truthful
  status document contains given that there are no slots and no per-IP
  accounting — an honest answer here is a small document, not a fake one.
- **The engine absences the client will meet.** No `uid`/`changeset`, no
  history, no prepared area database, so the common `area[name="…"]` idiom
  finds nothing. Which of these does the chosen client hit on its first
  realistic query, and does any of them have to be closed before the
  destination counts as reached?
