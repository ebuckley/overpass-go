# Wayfinder Work

A project-local Pi extension for a **"this map builds"** wayfinder map. It
claims one `wayfinder:build` ticket, opens a fresh Pi implementer as a Herdr
agent, and then opens a different Pi agent to review the result. It closes the
ticket only when the review returns `VERDICT: PASS`.

## Requirements

Run the parent Pi session inside Herdr. The extension creates tabs in the
parent agent's Herdr workspace. It returns an error if the Herdr environment or
workspace ID is not available.

## Use

Restart Pi or run `/reload`, then use either form:

```text
/wayfinder-work @.wayfinder/map-010-nz-ingest.md
/wayfinder-work 015
```

The map form selects the first unclaimed, unblocked build ticket on that map's
frontier. The ticket form accepts an ID, ID prefix, title substring, or filename
substring. With no argument, the command shows all available build tickets on
the frontier.

An agent can use the same flow through `wayfinder_work`:

```text
wayfinder_work({ map: "@.wayfinder/map-010-nz-ingest.md" })
wayfinder_work({ ticket: "015" })
```

The command asks before it changes files. The tool does not ask because its
caller already has an explicit instruction.

## Herdr agents

Each stage gets a new Herdr tab in the current workspace. The tabs have labels
such as `WF 015 implement` and `WF 015 review`. The extension starts a named,
interactive Pi agent in each tab and waits for Herdr to report `idle` or `done`.

The wait does not accept `blocked`. If an agent asks a question or requests
approval, it stays blocked and the extension keeps waiting. Open its tab in
Herdr, respond to it, and let it continue.

The tabs stay open after the run. This lets a person inspect the full agent
transcript, session, and tool calls. Close the tabs in Herdr when they are no
longer needed.

If the parent tool call is aborted, the extension sends `ctrl+c` to the active
agent. It leaves the tab open for inspection.

## What it writes

1. It sets `assignee` before it starts. This is the local-markdown tracker
   claim, so another session will not take the ticket.
2. Each agent writes its final report to a private temporary file. This avoids
   scraping text from the interactive terminal.
3. On a passing review, the extension adds both reports under `## Resolution`,
   sets `status: closed`, and adds a short linked decision to the parent map.
4. It does **not** commit. The normal project workflow can inspect the review,
   stage the intended files, and commit them.

On a failed or aborted agent, or a failed review, it leaves the ticket open and
claimed. This preserves the work and makes the incomplete state visible. Clear
`assignee` to return the ticket to the frontier after the failure is handled.

## Isolation contract

The implementer and reviewer use separate interactive Pi sessions in separate
Herdr tabs. They share the repository working tree but do not share session
history or context. The reviewer reads the ticket and current diff independently
and does not receive the implementer's reasoning as prompt context.
