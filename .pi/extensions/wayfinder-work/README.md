# Wayfinder Work

A project-local Pi extension for a **"this map builds"** wayfinder map. It
claims one `wayfinder:build` ticket, sends its implementation to a fresh Pi
process, then sends the result to a different fresh Pi process for review.
It closes the ticket only when that review returns `VERDICT: PASS`.

## Use

Restart Pi or run `/reload`, then use either form:

```text
/wayfinder-work @.wayfinder/map-010-nz-ingest.md
/wayfinder-work 015
```

The map form selects the first unclaimed, unblocked build ticket on that
map's frontier. The ticket form accepts an id, id prefix, title substring, or
filename substring. With no argument, the command shows all available build
tickets on the frontier.

An agent can use the same flow through `wayfinder_work`:

```text
wayfinder_work({ map: "@.wayfinder/map-010-nz-ingest.md" })
wayfinder_work({ ticket: "015" })
```

The command asks before it changes files. The tool does not ask, because its
caller is already an agent with an explicit instruction.

## What it writes

1. It sets `assignee` before it starts. This is the local-markdown tracker
   claim, so another session will not take the ticket.
2. On a passing review, it adds the reviewer and implementation reports under
   `## Resolution`, sets `status: closed`, and adds a short linked decision to
   the parent map.
3. It does **not** commit. The normal project workflow can inspect the review,
   stage exactly the intended files, and commit them.

On a failed or aborted subprocess, or a failed review, it leaves the ticket
open and claimed. This preserves the work and makes the incomplete state
visible. A person can clear `assignee` to return it to the frontier after
handling the failure.

## Isolation contract

The two stages run as `pi --mode json -p --no-session`. They share the
repository working tree, but not their Pi session or context window. The
reviewer reads the ticket and current diff independently; it does not receive
the implementer's reasoning as prompt context.
