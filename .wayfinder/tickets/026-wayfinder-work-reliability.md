---
id: 026
title: "How should wayfinder-work become reliable and resumable?"
labels: [wayfinder:grilling]
parent: 001
status: open
assignee: wayfinder-work
blocked-by: []
---

## Question

Continue the implementation and improvement conversation for the project-local
`.pi/extensions/wayfinder-work` extension. Grill the person to decide the next
version's behavior and implementation order.

This session exposed these concrete failures and costs:

- a settled agent sometimes did not write its required temporary report;
- a grilling agent disappeared from Herdr after writing a report, and the
  orchestration treated `agent_not_found` as failure;
- failed reviews required a person to clear the claim, copy findings into the
  ticket, and restart the complete implement-and-review flow twice;
- finished agent tabs stayed open until the person asked to close them;
- temporary run evidence was deleted even on orchestration failure;
- the shared dirty worktree made it hard to identify one ticket's changes;
- map decisions can become large because the first report paragraph is used as
  the gist;
- repeated frontier work required repeated parent prompts.

Decide at least:

1. Whether child agents should submit a typed report through a dedicated tool,
   retain Markdown files with stronger recovery, or use both.
2. The review-repair loop: fresh fixer or original implementer, maximum rounds,
   and when human review is mandatory.
3. Durable run state and the exact `resume`, `release`, and `inspect` behavior.
4. Tab cleanup policy for passed, failed, blocked, aborted, and grilling runs.
5. Whether build isolation should use a dedicated git worktree, a recorded
   baseline in the shared tree, or staged adoption of both.
6. Recovery rules for `agent_not_found`, missing reports, cancellation, and a
   Herdr command failure.
7. Scope controls, concise map summaries, and whether map continuation mode is
   safe.
8. A prioritized implementation sequence with acceptance tests and any build
   tickets that should follow.

Read the complete Pi extension documentation and the current extension files
before recommending changes. Use the installed Herdr CLI as the authority for
lifecycle operations. Keep the extension interface small and put recovery
complexity behind it. Do not implement during this grilling ticket.
