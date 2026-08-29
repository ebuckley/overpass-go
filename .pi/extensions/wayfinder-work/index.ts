/**
 * Work a wayfinder build ticket end to end: claim it, implement it in a
 * fresh Herdr-managed Pi agent, review that implementation in a second
 * Herdr-managed Pi agent, and resolve the ticket only when review passes.
 *
 * This extension is for the map-010 kind of wayfinder map, the one whose
 * `## Notes` says "this map builds" (see `.wayfinder/README.md`). Its
 * tickets carry `wayfinder:build` and their body is a spec to implement,
 * not a question to answer, so "work the ticket" here means write code, not
 * hold a conversation.
 *
 * Why two agents and not one agent with two turns: a worker that also
 * reviews its own diff marks its own homework. A fresh agent has no memory
 * of the decisions the implementer made under time pressure. Each agent has
 * a separate Herdr tab and Pi session, so a person can inspect and interact
 * with it while the extension waits for the work to finish.
 *
 * The command is HITL by default (`/wayfinder-work <ticket>` prints what it
 * is about to do and asks for confirmation before writing anything), and
 * the whole flow is also exposed as a tool (`wayfinder_work`) so an agent
 * already in a wayfinder session can drive it without a slash command.
 */

import * as os from "node:os";
import * as path from "node:path";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { runHerdrPi } from "./runner.ts";
import {
	appendMapDecision,
	appendResolution,
	claimTicket,
	closeTicket,
	findWayfinderRoot,
	frontier,
	loadMaps,
	loadTickets,
	resolveMapRef,
	resolveTicketRef,
	isUnblocked,
	type Ticket,
	type WayfinderMap,
} from "./wayfinder.ts";

const IMPLEMENT_SYSTEM_PROMPT = `You are implementing one wayfinder ticket from a "this map builds" wayfinder
map (see .wayfinder/README.md for the tracker format). You have a fresh
context: you have not seen any prior discussion of this ticket.

Read the ticket file given to you in full. It names the spec sections it is
built from — read those sections too before writing code. Follow every
project convention in CLAUDE.md and any other repo-root guidance files.

Implement the ticket's "What to build" section completely, satisfying every
line of its "Acceptance criteria" checklist. Run the project's build, vet,
and test commands and leave them clean. Do not touch the ticket file or the
map file — the calling process records the resolution separately. Update
PLAN.md when the ticket or the project's standing instructions require it.

When you finish, reply with a concise report in this shape:

## Completed
What was done, in a few sentences.

## Files Changed
- path/to/file.ts - what changed

## Acceptance Criteria
- [x] or [ ] for each criterion in the ticket, in the ticket's own words

## Notes
Anything the reviewer or the human should know: risks, deviations from the
ticket text and why, follow-up work you spotted but did not do.

Do not commit. The calling process commits after review passes.`;

const REVIEW_SYSTEM_PROMPT = `You are reviewing one wayfinder ticket's implementation, done by another
agent in a separate Pi session. You have a fresh context: you have not seen
the implementer's reasoning, only what it changed and what it reports.

Read the ticket file in full (its "What to build" and "Acceptance criteria"),
read the actual diff with git, and read the changed files as needed. Judge
two things:

1. **Spec**: does the diff satisfy every acceptance criterion, faithfully,
   not just in appearance? Quote the criterion for each finding.
2. **Standards**: does the diff follow this repo's documented conventions
   (CLAUDE.md and any other repo-root guidance)? Cite the rule for each
   finding.

Also confirm the project still builds, vets, and tests clean after the
change (run the commands yourself; do not trust the implementer's report).

Reply in this exact shape, with the first line being exactly "VERDICT: PASS"
or "VERDICT: FAIL":

VERDICT: PASS
or
VERDICT: FAIL

## Spec
Findings against the acceptance criteria, or "All criteria satisfied."

## Standards
Findings against repo conventions, or "No standards violations found."

## Build and Test
Result of running the build/vet/test commands yourself.

FAIL if any acceptance criterion is unmet, any check fails, or you find a
correctness bug. Judgement-call style nits alone do not need to FAIL the
review; say so under Standards but still return PASS if nothing else is
wrong.`;

interface StepRecord {
	label: "implement" | "review";
	exitCode: number;
	finalText: string;
	aborted: boolean;
	stderr: string;
	agentName?: string;
	paneId?: string;
	tabId?: string;
}

interface WayfinderWorkDetails {
	ticketId: string;
	ticketTitle: string;
	mapTitle: string;
	steps: StepRecord[];
	verdict: "pass" | "fail" | "incomplete";
	resolved: boolean;
}

function parseVerdict(finalText: string): "pass" | "fail" {
	const firstLine = finalText.split("\n").find((line) => line.trim().length > 0)?.trim() ?? "";
	return /^VERDICT:\s*PASS$/i.test(firstLine) ? "pass" : "fail";
}

function formatStep(step: StepRecord): string {
	const location = [step.agentName && `agent ${step.agentName}`, step.tabId && `tab ${step.tabId}`].filter(Boolean).join(", ");
	const report = step.finalText.trim() || "(no report)";
	const error = step.stderr.trim() ? `\n\n#### Orchestration error\n\n${step.stderr.trim()}` : "";
	return `### ${step.label}${location ? ` (${location})` : ""}\n\n${report}${error}`;
}

function loadTracker(cwd: string): { root: string; maps: WayfinderMap[]; tickets: Ticket[] } | null {
	const root = findWayfinderRoot(cwd);
	if (!root) return null;
	return { root, maps: loadMaps(root), tickets: loadTickets(root) };
}

async function runTicket(
	cwd: string,
	ticket: Ticket,
	map: WayfinderMap | undefined,
	options: { model?: string; assignee: string },
	signal: AbortSignal | undefined,
	onProgress: (label: "implement" | "review", text: string) => void,
): Promise<WayfinderWorkDetails> {
	const steps: StepRecord[] = [];
	const details: WayfinderWorkDetails = {
		ticketId: ticket.id,
		ticketTitle: ticket.title,
		mapTitle: map?.title ?? "(map not found)",
		steps,
		verdict: "incomplete",
		resolved: false,
	};

	// Claim first, before any work, so a concurrent session skips it.
	const fs = await import("node:fs/promises");
	const claimed = claimTicket(ticket.raw, options.assignee);
	await fs.writeFile(ticket.path, claimed, "utf-8");
	ticket.raw = claimed;
	ticket.assignee = options.assignee;

	const relTicketPath = path.relative(cwd, ticket.path);

	const implementResult = await runHerdrPi(
		`Implement the ticket at ${relTicketPath} (title: "${ticket.title}").`,
		{
			cwd,
			label: "implement",
			ticketId: ticket.id,
			systemPrompt: IMPLEMENT_SYSTEM_PROMPT,
			model: options.model,
			signal,
			onProgress: (t) => onProgress("implement", t),
		},
	);
	steps.push({
		label: "implement",
		exitCode: implementResult.exitCode,
		finalText: implementResult.finalText,
		aborted: implementResult.aborted,
		stderr: implementResult.stderr,
		agentName: implementResult.agentName,
		paneId: implementResult.paneId,
		tabId: implementResult.tabId,
	});
	if (implementResult.exitCode !== 0 || implementResult.aborted) {
		return details;
	}

	const reviewResult = await runHerdrPi(
		`Review the implementation of the ticket at ${relTicketPath} (title: "${ticket.title}"). Run "git diff" and "git status" first to see what changed.`,
		{
			cwd,
			label: "review",
			ticketId: ticket.id,
			systemPrompt: REVIEW_SYSTEM_PROMPT,
			model: options.model,
			signal,
			onProgress: (t) => onProgress("review", t),
		},
	);
	steps.push({
		label: "review",
		exitCode: reviewResult.exitCode,
		finalText: reviewResult.finalText,
		aborted: reviewResult.aborted,
		stderr: reviewResult.stderr,
		agentName: reviewResult.agentName,
		paneId: reviewResult.paneId,
		tabId: reviewResult.tabId,
	});
	if (reviewResult.exitCode !== 0 || reviewResult.aborted) {
		return details;
	}

	const verdict = parseVerdict(reviewResult.finalText);
	details.verdict = verdict;
	if (verdict !== "pass") {
		return details;
	}

	// Resolve: append the review's report as the resolution, close the
	// ticket, and gist it on the map's Decisions so far.
	const resolutionBody = `Implemented and reviewed by \`wayfinder-work\` in separate Herdr agents.\n\n### Implementer report\n\n${implementResult.finalText.trim()}\n\n### Reviewer verdict\n\n${reviewResult.finalText.trim()}`;
	let ticketRaw = appendResolution(ticket.raw, resolutionBody);
	ticketRaw = closeTicket(ticketRaw);
	await fs.writeFile(ticket.path, ticketRaw, "utf-8");
	ticket.raw = ticketRaw;

	if (map) {
		const gist = implementResult.finalText.split("\n").find((l) => l.trim().length > 0) ?? ticket.title;
		const bullet = `[${ticket.title}](tickets/${path.basename(ticket.path)}): ${gist.trim()}`;
		const mapRaw = appendMapDecision(map.raw, bullet);
		await fs.writeFile(map.path, mapRaw, "utf-8");
		map.raw = mapRaw;
	}

	details.resolved = true;

	return details;
}

const WayfinderWorkParams = Type.Object({
	ticket: Type.Optional(
		Type.String({ description: "Ticket reference: an id, an id prefix, or a substring of the ticket title or filename." }),
	),
	map: Type.Optional(
		Type.String({ description: "Map reference or path, such as @.wayfinder/map-010-nz-ingest.md. Use it alone to select its frontier ticket." }),
	),
	model: Type.Optional(Type.String({ description: "Model to use for both the implement and review agents." })),
});

export default function (pi: ExtensionAPI) {
	pi.registerTool({
		name: "wayfinder_work",
		label: "Wayfinder Work",
		description:
			"Claim a wayfinder build ticket, implement it in a fresh Herdr-managed Pi agent, " +
			"review that implementation in a second Herdr agent, and close the ticket only if review passes.",
		promptSnippet: "Implement and review one wayfinder build ticket end to end",
		promptGuidelines: [
			'Use wayfinder_work to drive a "this map builds" wayfinder ticket through implementation and review, instead of implementing it inline.',
		],
		parameters: WayfinderWorkParams,
		async execute(_toolCallId, params, signal, onUpdate, ctx) {
			const tracker = loadTracker(ctx.cwd);
			if (!tracker) {
				throw new Error("No .wayfinder directory found above the current working directory.");
			}
			let map: WayfinderMap | undefined;
			if (params.map) {
				const resolvedMap = resolveMapRef(params.map, tracker.maps);
				if (resolvedMap === null) throw new Error(`No map matches "${params.map}".`);
				if (Array.isArray(resolvedMap)) throw new Error(`"${params.map}" matches more than one map.`);
				map = resolvedMap;
			}

			let ticket: Ticket;
			if (params.ticket) {
				const resolved = resolveTicketRef(params.ticket, tracker.tickets);
				if (resolved === null) throw new Error(`No ticket matches "${params.ticket}".`);
				if (Array.isArray(resolved)) {
					const names = resolved.map((t) => `${t.id} (${t.title})`).join(", ");
					throw new Error(`"${params.ticket}" matches more than one ticket: ${names}.`);
				}
				ticket = resolved;
				if (map && ticket.parent !== map.id) throw new Error(`Ticket ${ticket.id} does not belong to ${map.title}.`);
			} else {
				if (!map) throw new Error("Provide a ticket, a map, or both.");
				const candidates = frontier(tracker.tickets).filter(
					(t) => t.parent === map!.id && t.labels.includes("wayfinder:build"),
				);
				if (candidates.length === 0) throw new Error(`No unclaimed, unblocked tickets on ${map.title}'s frontier.`);
				ticket = candidates[0];
			}
			if (ticket.status !== "open") {
				throw new Error(`Ticket ${ticket.id} (${ticket.title}) is not open (status: ${ticket.status}).`);
			}
			if (ticket.assignee !== "") {
				throw new Error(`Ticket ${ticket.id} (${ticket.title}) is already claimed by ${ticket.assignee}.`);
			}
			if (!isUnblocked(ticket, new Map(tracker.tickets.map((t) => [t.id, t])))) {
				throw new Error(`Ticket ${ticket.id} (${ticket.title}) is blocked by an open prerequisite.`);
			}
			if (!ticket.labels.includes("wayfinder:build")) {
				throw new Error(`Ticket ${ticket.id} (${ticket.title}) is not a wayfinder:build ticket.`);
			}
			map ??= tracker.maps.find((m) => m.id === ticket.parent);

			const details = await runTicket(
				ctx.cwd,
				ticket,
				map,
				{ model: params.model, assignee: "wayfinder-work" },
				signal,
				(label, text) => onUpdate?.({ content: [{ type: "text", text: `[${label}] ${text}` }], details: undefined }),
			);

			const summary =
				details.verdict === "pass"
					? `Ticket ${details.ticketId} (${details.ticketTitle}) implemented, reviewed, and closed.`
					: details.steps.some((s) => s.exitCode !== 0 || s.aborted)
						? `Ticket ${details.ticketId} (${details.ticketTitle}) stopped early: an agent failed or was aborted.`
						: `Ticket ${details.ticketId} (${details.ticketTitle}) implemented but review returned FAIL. Left open and claimed for a human to look at.`;

			return {
				content: [
					{
						type: "text",
						text: `${summary}\n\n${details.steps.map(formatStep).join("\n\n---\n\n")}`,
					},
				],
				details,
			};
		},
	});

	pi.registerCommand("wayfinder-work", {
		description: "Implement and review one wayfinder build ticket in fresh Herdr agents (claim -> implement -> review -> resolve)",
		handler: async (args, ctx) => {
			const tracker = loadTracker(ctx.cwd);
			if (!tracker) {
				ctx.ui.notify("No .wayfinder directory found above the current working directory.", "error");
				return;
			}

			let ticket: Ticket;
			if (args.trim()) {
				const resolvedMap = resolveMapRef(args.trim(), tracker.maps);
				if (resolvedMap && !Array.isArray(resolvedMap)) {
					const candidates = frontier(tracker.tickets).filter(
						(t) => t.parent === resolvedMap.id && t.labels.includes("wayfinder:build"),
					);
					if (candidates.length === 0) {
						ctx.ui.notify(`No unclaimed, unblocked build tickets on ${resolvedMap.title}'s frontier.`, "info");
						return;
					}
					ticket = candidates[0];
				} else {
				const resolved = resolveTicketRef(args.trim(), tracker.tickets);
				if (resolved === null) {
					ctx.ui.notify(`No ticket matches "${args.trim()}".`, "error");
					return;
				}
				if (Array.isArray(resolved)) {
					const choice = await ctx.ui.select(
						`"${args.trim()}" matches more than one ticket:`,
						resolved.map((t) => `${t.id} — ${t.title}`),
					);
					if (!choice) return;
					const id = choice.split(" — ")[0];
					ticket = resolved.find((t) => t.id === id)!;
				} else {
					ticket = resolved;
				}
				}
			} else {
				const open = frontier(tracker.tickets).filter((t) => t.labels.includes("wayfinder:build"));
				if (open.length === 0) {
					ctx.ui.notify("No unclaimed, unblocked tickets on the frontier.", "info");
					return;
				}
				const choice = await ctx.ui.select(
					"Pick a frontier ticket to work:",
					open.map((t) => `${t.id} — ${t.title}`),
				);
				if (!choice) return;
				const id = choice.split(" — ")[0];
				ticket = open.find((t) => t.id === id)!;
			}

			if (ticket.status !== "open") {
				ctx.ui.notify(`Ticket ${ticket.id} (${ticket.title}) is not open (status: ${ticket.status}).`, "error");
				return;
			}
			if (ticket.assignee !== "") {
				ctx.ui.notify(`Ticket ${ticket.id} (${ticket.title}) is already claimed by ${ticket.assignee}.`, "error");
				return;
			}
			if (!ticket.labels.includes("wayfinder:build")) {
				ctx.ui.notify(`Ticket ${ticket.id} (${ticket.title}) is not a wayfinder:build ticket.`, "error");
				return;
			}

			const map = tracker.maps.find((m) => m.id === ticket.parent);
			const ok = await ctx.ui.confirm(
				`Work ticket ${ticket.id}?`,
				`${ticket.title}\n\nThis claims the ticket, opens an implementer in a fresh Herdr tab, ` +
					`then opens a reviewer in a second tab. The ticket closes only if review passes.`,
			);
			if (!ok) return;

			ctx.ui.setStatus("wayfinder-work", `Implementing ticket ${ticket.id}...`);
			try {
				const details = await runTicket(
					ctx.cwd,
					ticket,
					map,
					{ assignee: os.userInfo().username },
					undefined,
					(label) => ctx.ui.setStatus("wayfinder-work", `${label === "implement" ? "Implementing" : "Reviewing"} ticket ${ticket.id}...`),
				);
				if (details.verdict === "pass") {
					ctx.ui.notify(`Ticket ${ticket.id} (${ticket.title}) implemented, reviewed, and closed.`, "info");
				} else if (details.steps.some((s) => s.exitCode !== 0 || s.aborted)) {
					ctx.ui.notify(`Ticket ${ticket.id}: an agent failed or was aborted. Left claimed and open.`, "error");
				} else {
					ctx.ui.notify(`Ticket ${ticket.id}: review returned FAIL. Implementation kept, ticket left open and claimed.`, "warning");
				}
			} finally {
				ctx.ui.setStatus("wayfinder-work", undefined);
			}
		},
	});
}
