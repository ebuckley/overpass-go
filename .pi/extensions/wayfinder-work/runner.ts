/**
 * Run one wayfinder step in a separate Pi agent managed by Herdr.
 *
 * Herdr gives the agent its own visible tab, terminal, session, and context
 * window. The parent can wait for lifecycle state without reading terminal
 * escape sequences. The agent writes its final report to a temporary file so
 * this module does not need to scrape the Pi TUI.
 */

import { type ChildProcess, spawn } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";

export type AgentRole = "implement" | "review" | "research" | "grilling";

export interface RunOptions {
	cwd: string;
	label: AgentRole;
	ticketId: string;
	systemPrompt?: string;
	model?: string;
	signal?: AbortSignal;
	/** Called when Herdr completes an orchestration step. */
	onProgress?: (line: string) => void;
	/** Focus the agent tab whenever it stops at a question or approval. */
	redirectOnBlocked?: boolean;
}

export interface RunResult {
	exitCode: number;
	/** The report that the agent wrote before it finished. */
	finalText: string;
	transcript: string[];
	stderr: string;
	aborted: boolean;
	agentName?: string;
	paneId?: string;
	tabId?: string;
}

type CommandResult = {
	exitCode: number;
	stdout: string;
	stderr: string;
	aborted: boolean;
};

const herdrBin = process.env.HERDR_BIN_PATH || "herdr";
const grillingPollMs = 1_000;
const grillingHeartbeatMs = 60_000;

async function writePrivateFile(dir: string, name: string, content: string): Promise<string> {
	const file = path.join(dir, name);
	await fs.promises.writeFile(file, content, { encoding: "utf-8", mode: 0o600 });
	return file;
}

function runCommand(command: string, args: string[], cwd: string, signal?: AbortSignal): Promise<CommandResult> {
	return new Promise((resolve, reject) => {
		let stdout = "";
		let stderr = "";
		let aborted = false;
		const proc: ChildProcess = spawn(command, args, {
			cwd,
			shell: false,
			stdio: ["ignore", "pipe", "pipe"],
		});

		proc.stdout?.on("data", (data) => {
			stdout += data.toString();
		});
		proc.stderr?.on("data", (data) => {
			stderr += data.toString();
		});

		const abort = () => {
			aborted = true;
			proc.kill("SIGTERM");
		};
		if (signal) {
			if (signal.aborted) abort();
			else signal.addEventListener("abort", abort, { once: true });
		}

		proc.on("close", (code) => {
			signal?.removeEventListener("abort", abort);
			resolve({ exitCode: code ?? (aborted ? 1 : 0), stdout, stderr, aborted });
		});
		proc.on("error", (error) => {
			signal?.removeEventListener("abort", abort);
			reject(error);
		});
	});
}

function parseResult(stdout: string): any {
	const lines = stdout.split("\n").filter((line) => line.trim() !== "");
	for (let i = lines.length - 1; i >= 0; i--) {
		try {
			return JSON.parse(lines[i]);
		} catch {
			// Try an earlier line. Herdr commands normally print one JSON line.
		}
	}
	throw new Error(`Herdr returned no JSON result: ${stdout.trim() || "(no output)"}`);
}

function safeAgentName(ticketId: string, label: string): string {
	const suffix = Math.random().toString(36).slice(2, 8);
	return `wf-${ticketId}-${label.slice(0, 4)}-${suffix}`
		.toLowerCase()
		.replace(/[^a-z0-9_-]/g, "-")
		.slice(0, 32);
}

function stopAgent(agentName: string, cwd: string): void {
	const proc = spawn(herdrBin, ["agent", "send-keys", agentName, "ctrl+c"], {
		cwd,
		shell: false,
		stdio: "ignore",
	});
	proc.unref();
}

async function getAgentState(agentName: string, cwd: string, signal?: AbortSignal): Promise<string> {
	const result = await runCommand(herdrBin, ["agent", "get", agentName], cwd, signal);
	if (result.exitCode !== 0 || result.aborted) {
		throw new Error(`Could not get Herdr agent state: ${result.stderr.trim() || "command failed"}`);
	}
	const payload = parseResult(result.stdout);
	const state = payload?.result?.agent?.agent_status ?? payload?.result?.agent?.state ?? payload?.result?.state;
	if (typeof state !== "string") throw new Error("Herdr did not return an agent state.");
	return state;
}

/**
 * Keep a grilling agent visible whenever it needs the person. Pi becomes
 * idle after both a chat question and its final response, so the final report
 * file, not the lifecycle state alone, is the completion contract.
 */
async function waitForGrillingCompletion(
	agentName: string,
	reportFile: string,
	cwd: string,
	signal: AbortSignal | undefined,
	onProgress?: (line: string) => void,
): Promise<CommandResult> {
	let focusedForInput = false;
	let nextHeartbeat = Date.now() + grillingHeartbeatMs;
	while (true) {
		const state = await getAgentState(agentName, cwd, signal);
		if (Date.now() >= nextHeartbeat) {
			onProgress?.(`Grilling agent ${agentName} is still ${state}.`);
			nextHeartbeat = Date.now() + grillingHeartbeatMs;
		}
		const reportReady = await fs.promises.stat(reportFile).then((info) => info.size > 0).catch(() => false);
		if (reportReady && (state === "idle" || state === "done")) {
			return { exitCode: 0, stdout: "", stderr: "", aborted: false };
		}

		// Pi normally becomes idle after it asks a chat question. `blocked` is
		// also possible for an approval dialog. Neither state completes a grill
		// until the final report exists.
		if (state === "blocked" || state === "idle" || state === "done") {
			if (!focusedForInput) {
				const focused = await runCommand(herdrBin, ["agent", "focus", agentName], cwd, signal);
				if (focused.exitCode !== 0 || focused.aborted) return focused;
				onProgress?.("The grilling agent needs your input. Its Herdr tab is now focused.");
				focusedForInput = true;
			}
			await new Promise((resolve) => setTimeout(resolve, grillingPollMs));
			continue;
		}

		focusedForInput = false;
		const waited = await runCommand(herdrBin, ["agent", "wait", agentName], cwd, signal);
		if (waited.exitCode !== 0 || waited.aborted) return waited;
	}
}

/**
 * Create a Herdr tab, start an interactive Pi agent, submit one task, and
 * wait until the agent is idle or done. The tab stays open so a person can
 * inspect the agent during and after the run.
 */
export async function runHerdrPi(task: string, opts: RunOptions): Promise<RunResult> {
	if (process.env.HERDR_ENV !== "1") {
		throw new Error("wayfinder-work must run inside Herdr.");
	}
	const workspaceId = process.env.HERDR_WORKSPACE_ID;
	if (!workspaceId) {
		throw new Error("Herdr did not provide HERDR_WORKSPACE_ID.");
	}

	const tempDir = await fs.promises.mkdtemp(path.join(os.tmpdir(), `pi-wayfinder-${opts.label}-`));
	const reportFile = path.join(tempDir, "report.md");
	let promptFile: string | undefined;
	let agentName: string | undefined;
	let paneId: string | undefined;
	let tabId: string | undefined;
	let stderr = "";

	try {
		if (opts.systemPrompt?.trim()) {
			promptFile = await writePrivateFile(tempDir, "system-prompt.md", opts.systemPrompt);
		}

		const created = await runCommand(
			herdrBin,
			[
				"tab",
				"create",
				"--workspace",
				workspaceId,
				"--cwd",
				opts.cwd,
				"--label",
				`WF ${opts.ticketId} ${opts.label}`,
				"--no-focus",
			],
			opts.cwd,
			opts.signal,
		);
		stderr += created.stderr;
		if (created.exitCode !== 0 || created.aborted) {
			return { exitCode: created.exitCode || 1, finalText: "", transcript: [], stderr, aborted: created.aborted };
		}
		const creation = parseResult(created.stdout);
		paneId = creation?.result?.root_pane?.pane_id;
		tabId = creation?.result?.tab?.tab_id;
		if (!paneId) throw new Error("Herdr did not return a root pane ID for the new tab.");
		opts.onProgress?.(`Created Herdr tab ${tabId ?? "(unknown)"}.`);

		agentName = safeAgentName(opts.ticketId, opts.label);
		const piArgs = ["--name", `Wayfinder ${opts.ticketId} ${opts.label}`, "--exclude-tools", "wayfinder_work"];
		if (opts.model) piArgs.push("--model", opts.model);
		if (promptFile) piArgs.push("--append-system-prompt", promptFile);
		const started = await runCommand(
			herdrBin,
			["agent", "start", agentName, "--kind", "pi", "--pane", paneId, "--timeout", "300000", "--", ...piArgs],
			opts.cwd,
			opts.signal,
		);
		stderr += started.stderr;
		if (started.exitCode !== 0 || started.aborted) {
			return {
				exitCode: started.exitCode || 1,
				finalText: "",
				transcript: [],
				stderr,
				aborted: started.aborted,
				agentName,
				paneId,
				tabId,
			};
		}
		opts.onProgress?.(`Started Herdr agent ${agentName}.`);

		const prompt = `${task}\n\nBefore you finish, write your complete final report to this exact file with the write tool:\n${reportFile}\n\nThe report file is the result contract. Create it only after you complete all work and checks.`;
		const promptArgs = ["agent", "prompt", agentName, prompt, "--wait"];
		if (!opts.redirectOnBlocked) promptArgs.push("--until", "idle", "--until", "done");
		let completed = await runCommand(herdrBin, promptArgs, opts.cwd, opts.signal);
		stderr += completed.stderr;
		if (completed.aborted) stopAgent(agentName, opts.cwd);
		if (completed.exitCode !== 0 || completed.aborted) {
			return {
				exitCode: completed.exitCode || 1,
				finalText: "",
				transcript: [],
				stderr,
				aborted: completed.aborted,
				agentName,
				paneId,
				tabId,
			};
		}
		if (opts.redirectOnBlocked) {
			completed = await waitForGrillingCompletion(agentName, reportFile, opts.cwd, opts.signal, opts.onProgress);
			stderr += completed.stderr;
			if (completed.aborted) stopAgent(agentName, opts.cwd);
			if (completed.exitCode !== 0 || completed.aborted) {
				return {
					exitCode: completed.exitCode || 1,
					finalText: "",
					transcript: [],
					stderr,
					aborted: completed.aborted,
					agentName,
					paneId,
					tabId,
				};
			}
		}

		let finalText = "";
		try {
			finalText = await fs.promises.readFile(reportFile, "utf-8");
		} catch (error) {
			stderr += `\nHerdr agent ${agentName} finished without writing ${reportFile}: ${String(error)}`;
			return { exitCode: 1, finalText: "", transcript: [], stderr, aborted: false, agentName, paneId, tabId };
		}
		opts.onProgress?.(`Herdr agent ${agentName} finished.`);
		return { exitCode: 0, finalText, transcript: [finalText], stderr, aborted: false, agentName, paneId, tabId };
	} finally {
		await fs.promises.rm(tempDir, { recursive: true, force: true });
	}
}
