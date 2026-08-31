/**
 * Work one wayfinder frontier ticket in a fresh Herdr-managed Pi agent.
 *
 * Build tickets use an implementer and an independent reviewer. Research
 * tickets use one AFK research agent. Grilling tickets use one interactive
 * agent in a visible Herdr tab, where the person can answer its questions.
 * A successful flow records the resolution and closes the ticket.
 *
 * The command is HITL by default (`/wayfinder-work <ticket>` prints what it
 * is about to do and asks for confirmation before writing anything). The
 * `wayfinder_work` tool exposes the same flow to an agent.
 */

import * as os from "node:os";
import * as path from "node:path";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { runHerdrPi, type AgentRole } from "./runner.ts";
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

const RESEARCH_SYSTEM_PROMPT = `You are resolving one AFK research ticket on a wayfinder map.
You have a fresh context and must establish the facts that the ticket asks for.

Read the map and ticket in full. Read every source named by the ticket. Follow
repo-root guidance, including source-authority and compatibility rules. Inspect
local code and sibling checkouts directly instead of guessing. Use the research
skill if it is available. Do not ask the person questions and do not implement
the destination. Do not edit the ticket or map; the calling process records the
resolution.

Before you finish, write a concise but complete resolution report. Answer every
part of the ticket's Question. Use tables when the ticket asks for one. Cite
source paths and line numbers for each contract fact. Separate verified facts
from unknowns. End with any decisions or follow-up tickets that the findings
make possible.`;

const GRILLING_SYSTEM_PROMPT = `You are resolving one HITL grilling ticket on a wayfinder map in a visible
Herdr agent tab. The person can open this tab and answer you directly.

Read the map and ticket in full. Use the grill-me and domain-modeling skills.
Inspect the codebase yourself for questions that code can answer. Interview the
person one question at a time for decisions only they can make. Give your
recommended answer with each question. Do not answer for the person, and do not
finish until you reach shared understanding across every branch in the ticket.
Do not edit the ticket or map; the calling process records the resolution.

When the discussion is complete, write a concise resolution report that states
each decision, its reason, rejected alternatives, and any newly visible
follow-up tickets or fog. The report must stand alone for later sessions.`;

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

type TicketKind = "build" | "research" | "grilling";

const defaultModelByRole: Record<AgentRole, string> = {
	implement: "openai-codex/gpt-5.6-terra",
	review: "openai-codex/gpt-5.6-terra",
	research: "openai-codex/gpt-5.6-sol",
	grilling: "openai-codex/gpt-5.6-sol",
};

function modelForRole(role: AgentRole, override?: string): string {
	return override ?? defaultModelByRole[role];
}

interface StepRecord {
	label: AgentRole;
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
	ticketKind: TicketKind;
	mapTitle: string;
	steps: StepRecord[];
	verdict: "pass" | "fail" | "incomplete";
	resolved: boolean;
}

function parseVerdict(finalText: string): "pass" | "fail" {
	const firstLine = finalText.split("\n").find((line) => line.trim().length > 0)?.trim() ?? "";
	return /^VERDICT:\s*PASS$/i.test(firstLine) ? "pass" : "fail";
}

function getTicketKind(ticket: Ticket): TicketKind | null {
	if (ticket.labels.includes("wayfinder:build")) return "build";
	if (ticket.labels.includes("wayfinder:research")) return "research";
	if (ticket.labels.includes("wayfinder:grilling")) return "grilling";
	return null;
}

function isSupportedTicket(ticket: Ticket): boolean {
	return getTicketKind(ticket) !== null;
}

function reportGist(report: string, fallback: string): string {
	return report.split("\n").find((line) => {
		const text = line.trim();
		return text.length > 0 && !text.startsWith("#") && !/^VERDICT:/i.test(text);
	})?.trim() ?? fallback;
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

async function claim(cwd: string, ticket: Ticket, assignee: string): Promise<string> {
	const fs = await import("node:fs/promises");
	const claimed = claimTicket(ticket.raw, assignee);
	await fs.writeFile(ticket.path, claimed, "utf-8");
	ticket.raw = claimed;
	ticket.assignee = assignee;
	return path.relative(cwd, ticket.path);
}

async function recordResolution(
	ticket: Ticket,
	map: WayfinderMap | undefined,
	resolutionBody: string,
	gist: string,
): Promise<void> {
	const fs = await import("node:fs/promises");
	let ticketRaw = appendResolution(ticket.raw, resolutionBody);
	ticketRaw = closeTicket(ticketRaw);
	await fs.writeFile(ticket.path, ticketRaw, "utf-8");
	ticket.raw = ticketRaw;

	if (map) {
		const bullet = `[${ticket.title}](tickets/${path.basename(ticket.path)}): ${gist.trim()}`;
		const mapRaw = appendMapDecision(map.raw, bullet);
		await fs.writeFile(map.path, mapRaw, "utf-8");
		map.raw = mapRaw;
	}
}

async function runBuildTicket(
	cwd: string,
	ticket: Ticket,
	map: WayfinderMap | undefined,
	options: { model?: string; assignee: string },
	signal: AbortSignal | undefined,
	onProgress: (label: AgentRole, text: string) => void,
): Promise<WayfinderWorkDetails> {
	const steps: StepRecord[] = [];
	const details: WayfinderWorkDetails = {
		ticketId: ticket.id,
		ticketTitle: ticket.title,
		ticketKind: "build",
		mapTitle: map?.title ?? "(map not found)",
		steps,
		verdict: "incomplete",
		resolved: false,
	};

	const relTicketPath = await claim(cwd, ticket, options.assignee);

	const implementResult = await runHerdrPi(
		`Implement the ticket at ${relTicketPath} (title: "${ticket.title}").`,
		{
			cwd,
			label: "implement",
			ticketId: ticket.id,
			systemPrompt: IMPLEMENT_SYSTEM_PROMPT,
			model: modelForRole("implement", options.model),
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
			model: modelForRole("review", options.model),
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

	const resolutionBody = `Implemented and reviewed by \`wayfinder-work\` in separate Herdr agents.\n\n### Implementer report\n\n${implementResult.finalText.trim()}\n\n### Reviewer verdict\n\n${reviewResult.finalText.trim()}`;
	const gist = reportGist(implementResult.finalText, ticket.title);
	await recordResolution(ticket, map, resolutionBody, gist);
	details.resolved = true;
	return details;
}

async function runDecisionTicket(
	cwd: string,
	ticket: Ticket,
	map: WayfinderMap | undefined,
	kind: "research" | "grilling",
	options: { model?: string; assignee: string },
	signal: AbortSignal | undefined,
	onProgress: (label: AgentRole, text: string) => void,
): Promise<WayfinderWorkDetails> {
	const steps: StepRecord[] = [];
	const details: WayfinderWorkDetails = {
		ticketId: ticket.id,
		ticketTitle: ticket.title,
		ticketKind: kind,
		mapTitle: map?.title ?? "(map not found)",
		steps,
		verdict: "incomplete",
		resolved: false,
	};
	const relTicketPath = await claim(cwd, ticket, options.assignee);
	const systemPrompt = kind === "research" ? RESEARCH_SYSTEM_PROMPT : GRILLING_SYSTEM_PROMPT;
	const relMapPath = map ? path.relative(cwd, map.path) : "the parent map named in the ticket";
	const task = kind === "research"
		? `Research and resolve the ticket at ${relTicketPath} (title: "${ticket.title}"). Read its map at ${relMapPath}.`
		: `Grill the person and resolve the ticket at ${relTicketPath} (title: "${ticket.title}"). Read its map at ${relMapPath}.`;
	const result = await runHerdrPi(task, {
		cwd,
		label: kind,
		ticketId: ticket.id,
		systemPrompt,
		model: modelForRole(kind, options.model),
		signal,
		redirectOnBlocked: kind === "grilling",
		onProgress: (text) => onProgress(kind, text),
	});
	steps.push({
		label: kind,
		exitCode: result.exitCode,
		finalText: result.finalText,
		aborted: result.aborted,
		stderr: result.stderr,
		agentName: result.agentName,
		paneId: result.paneId,
		tabId: result.tabId,
	});
	if (result.exitCode !== 0 || result.aborted) return details;

	const resolutionBody = `Resolved by a separate Herdr ${kind} agent.\n\n${result.finalText.trim()}`;
	const gist = reportGist(result.finalText, ticket.title);
	await recordResolution(ticket, map, resolutionBody, gist);
	details.verdict = "pass";
	details.resolved = true;
	return details;
}

async function runTicket(
	cwd: string,
	ticket: Ticket,
	map: WayfinderMap | undefined,
	options: { model?: string; assignee: string },
	signal: AbortSignal | undefined,
	onProgress: (label: AgentRole, text: string) => void,
): Promise<WayfinderWorkDetails> {
	const kind = getTicketKind(ticket);
	if (kind === "build") return runBuildTicket(cwd, ticket, map, options, signal, onProgress);
	if (kind === "research" || kind === "grilling") {
		return runDecisionTicket(cwd, ticket, map, kind, options, signal, onProgress);
	}
	throw new Error(`Ticket ${ticket.id} (${ticket.title}) has no supported wayfinder ticket label.`);
}

const WayfinderWorkParams = Type.Object({
	ticket: Type.Optional(
		Type.String({ description: "Ticket reference: an id, an id prefix, or a substring of the ticket title or filename." }),
	),
	map: Type.Optional(
		Type.String({ description: "Map reference or path, such as @.wayfinder/map-010-nz-ingest.md. Use it alone to select its frontier ticket." }),
	),
	model: Type.Optional(Type.String({ description: "Provider-qualified model to use for every Herdr agent in this ticket flow. By default: OpenAI Codex Sol for grilling and research; OpenAI Codex Terra for implementation and review." })),
});

export default function (pi: ExtensionAPI) {
	pi.registerTool({
		name: "wayfinder_work",
		label: "Wayfinder Work",
		description:
			"Claim and resolve one wayfinder build, research, or grilling ticket in fresh Herdr-managed Pi agents. " +
			"Build tickets get an independent review. Grilling tickets continue interactively in their Herdr tab.",
		promptSnippet: "Resolve one wayfinder build, research, or grilling frontier ticket in Herdr",
		promptGuidelines: [
			"Use wayfinder_work to resolve supported wayfinder frontier tickets in separate Herdr agents instead of working them inline.",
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
					(ticket) => ticket.parent === map!.id && isSupportedTicket(ticket),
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
			if (!isSupportedTicket(ticket)) {
				throw new Error(
					`Ticket ${ticket.id} (${ticket.title}) is not a supported wayfinder:build, wayfinder:research, or wayfinder:grilling ticket.`,
				);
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

			const summary = details.resolved
				? details.ticketKind === "build"
					? `Ticket ${details.ticketId} (${details.ticketTitle}) implemented, reviewed, and closed.`
					: `Ticket ${details.ticketId} (${details.ticketTitle}) resolved by a ${details.ticketKind} agent and closed.`
				: details.steps.some((step) => step.exitCode !== 0 || step.aborted)
					? `Ticket ${details.ticketId} (${details.ticketTitle}) stopped early: an agent failed or was aborted.`
					: `Ticket ${details.ticketId} (${details.ticketTitle}) failed review. Left open and claimed for a human to inspect.`;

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
		description: "Resolve one wayfinder build, research, or grilling ticket in fresh Herdr agents",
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
						(ticket) => ticket.parent === resolvedMap.id && isSupportedTicket(ticket),
					);
					if (candidates.length === 0) {
						ctx.ui.notify(`No supported, unclaimed, unblocked tickets on ${resolvedMap.title}'s frontier.`, "info");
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
				const open = frontier(tracker.tickets).filter(isSupportedTicket);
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
			if (!isUnblocked(ticket, new Map(tracker.tickets.map((candidate) => [candidate.id, candidate])))) {
				ctx.ui.notify(`Ticket ${ticket.id} (${ticket.title}) is blocked by an open prerequisite.`, "error");
				return;
			}
			const kind = getTicketKind(ticket);
			if (!kind) {
				ctx.ui.notify(
					`Ticket ${ticket.id} (${ticket.title}) is not a supported build, research, or grilling ticket.`,
					"error",
				);
				return;
			}

			const map = tracker.maps.find((m) => m.id === ticket.parent);
			const flow = kind === "build"
				? "This claims the ticket, opens an implementer, then opens an independent reviewer."
				: kind === "research"
					? "This claims the ticket and opens an AFK research agent in a fresh Herdr tab."
					: "This claims the ticket and opens an interactive grilling agent. Answer its questions in the new Herdr tab.";
			const ok = await ctx.ui.confirm(
				`Work ticket ${ticket.id}?`,
				`${ticket.title}\n\n${flow} The ticket closes only after the agent completes successfully.`,
			);
			if (!ok) return;

			ctx.ui.setStatus("wayfinder-work", `Starting ${kind} ticket ${ticket.id}...`);
			try {
				const details = await runTicket(
					ctx.cwd,
					ticket,
					map,
					{ assignee: os.userInfo().username },
					undefined,
					(label) => {
						const action = label === "implement"
							? "Implementing"
							: label === "review"
								? "Reviewing"
								: label === "research"
									? "Researching"
									: "Grilling";
						ctx.ui.setStatus("wayfinder-work", `${action} ticket ${ticket.id}...`);
					},
				);
				if (details.resolved) {
					const action = details.ticketKind === "build" ? "implemented, reviewed" : `resolved by ${details.ticketKind}`;
					ctx.ui.notify(`Ticket ${ticket.id} (${ticket.title}) ${action}, and closed.`, "info");
				} else if (details.steps.some((step) => step.exitCode !== 0 || step.aborted)) {
					ctx.ui.notify(`Ticket ${ticket.id}: an agent failed or was aborted. Left claimed and open.`, "error");
				} else {
					ctx.ui.notify(`Ticket ${ticket.id}: review returned FAIL. Changes remain; ticket is open and claimed.`, "warning");
				}
			} finally {
				ctx.ui.setStatus("wayfinder-work", undefined);
			}
		},
	});
}
