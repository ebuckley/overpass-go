# Wayfinder Work

A project-local Pi extension that resolves one supported wayfinder frontier
ticket in fresh Herdr-managed Pi agents.

| Ticket label | Flow |
|---|---|
| `wayfinder:build` | Implement in one agent, review in a second agent, close only on `VERDICT: PASS`. |
| `wayfinder:research` | Run one AFK research agent, record its report, and close on successful completion. |
| `wayfinder:grilling` | Run one interactive grilling agent, let the person answer in its Herdr tab, record the agreed result, and close on successful completion. |

Other wayfinder ticket types are not supported yet.

## Models

By default, grilling and research agents use `openai-codex/gpt-5.6-sol`.
Implementation and review agents use `openai-codex/gpt-5.6-terra`. The
provider-qualified names prevent Pi from selecting an OpenRouter model with
the same model ID. The `model` field on the `wayfinder_work` tool overrides the
default for every agent in that one flow.

## Requirements

Run the parent Pi session inside Herdr. The extension creates tabs in the
parent agent's Herdr workspace. It returns an error if the Herdr environment or
workspace ID is not available.

## Use

Restart Pi or run `/reload`, then use either form:

```text
/wayfinder-work @.wayfinder/map-001-query-server.md
/wayfinder-work 002
```

The map form selects the first supported, unclaimed, unblocked ticket on that
map's frontier. The ticket form accepts an ID, ID prefix, title substring, or
filename substring. With no argument, the command shows all supported tickets
on the frontier.

An agent can use the same flow through `wayfinder_work`:

```text
wayfinder_work({ map: "@.wayfinder/map-001-query-server.md" })
wayfinder_work({ ticket: "002" })
```

The command asks before it changes files. The tool does not ask because its
caller already has an explicit instruction.

## Herdr agents

Each stage gets a new Herdr tab in the current workspace. Tabs have labels such
as `WF 002 research`, `WF 004 grilling`, `WF 015 implement`, and
`WF 015 review`. The extension starts a named, interactive Pi agent in each tab. Build and
research flows finish when their agent reaches `idle` or `done`. A grilling
flow finishes only when its agent has written its final private report and
then reaches `idle` or `done`; an idle grilling agent without that report is
waiting for the person's next reply. While it waits, the extension reports
progress every minute so a long grilling session stays active.

For a grilling ticket, when the agent asks a question or requests approval,
the extension focuses its Herdr tab. Answer there and let it continue. It
refocuses the tab for each later question until the agent completes. A build or
research agent that becomes blocked also needs attention in its tab.

The tabs stay open after the run. This lets a person inspect the full agent
transcript, session, and tool calls. Close the tabs in Herdr when they are no
longer needed.

When a grilling flow finishes, its report is returned through the still-active
`wayfinder_work` tool call. This continues the parent Pi agent with the
recorded resolution; no manual chat handoff is required.

If the parent tool call is aborted, the extension sends `ctrl+c` to the active
agent. It leaves the tab open for inspection.

## What it writes

1. It sets `assignee` before it starts. This is the local-markdown tracker
   claim, so another session will not take the ticket.
2. Each agent writes its final report to a private temporary file. This avoids
   scraping text from the interactive terminal.
3. A successful flow adds the report under `## Resolution`, sets
   `status: closed`, and adds a short linked decision to the parent map.
4. A build flow includes both reports and succeeds only when the independent
   review returns `VERDICT: PASS`.
5. It does **not** commit. The normal project workflow can inspect the result,
   stage the intended files, and commit them.

On a failed or aborted agent, or a failed build review, it leaves the ticket
open and claimed. This preserves the work and makes the incomplete state
visible. Clear `assignee` to return the ticket to the frontier after the failure
is handled.

## Isolation contract

Every stage gets a separate interactive Pi session in a separate Herdr tab.
Agents share the repository working tree but do not share session history or
context. The build reviewer reads the ticket and current diff independently and
does not receive the implementer's reasoning as prompt context. Research and
grilling agents receive only their map, ticket, repository guidance, and normal
Pi resources.
