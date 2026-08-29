/**
 * Run one wayfinder step — implement or review — as a separate `pi`
 * process with a fresh context window.
 *
 * A subprocess is the isolation this module buys: the parent session's
 * history, its half-explored dead ends, and its token budget do not leak
 * into the child. The child sees only the prompt this module writes and the
 * repository on disk. `--mode json` gives one JSON event per line on
 * stdout, which this module folds down to the assistant's final text.
 */

import { type ChildProcess, spawn } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { withFileMutationQueue } from "\u0040earendil-works/pi-coding-agent";

export interface RunOptions {
	cwd: string;
	systemPrompt?: string;
	model?: string;
	tools?: string[];
	signal?: AbortSignal;
	/** Called with each streamed assistant-text chunk, for progress display. */
	onProgress?: (line: string) => void;
}

export interface RunResult {
	exitCode: number;
	/** The last assistant text message, i.e. the child's final answer. */
	finalText: string;
	/** Every assistant text chunk, in order — the full narration. */
	transcript: string[];
	stderr: string;
	aborted: boolean;
}

async function writePromptFile(label: string, prompt: string): Promise<{ dir: string; file: string }> {
	const dir = await fs.promises.mkdtemp(path.join(os.tmpdir(), `pi-wayfinder-${label}-`));
	const file = path.join(dir, "prompt.md");
	await withFileMutationQueue(file, async () => {
		await fs.promises.writeFile(file, prompt, { encoding: "utf-8", mode: 0o600 });
	});
	return { dir, file };
}

/**
 * Spawn a fresh `pi -p --mode json --no-session` process, feed it `task`,
 * and collect its output. The child never touches the parent's session
 * file: `--no-session` is what makes the isolation real, not just the new
 * process.
 */
export function runFreshPi(task: string, opts: RunOptions): Promise<RunResult> {
	return new Promise((resolve, reject) => {
		const args = ["--mode", "json", "-p", "--no-session"];
		if (opts.model) args.push("--model", opts.model);
		if (opts.tools && opts.tools.length > 0) args.push("--tools", opts.tools.join(","));

		let promptDir: string | null = null;
		let promptFile: string | null = null;

		const cleanup = () => {
			if (promptFile) {
				try {
					fs.unlinkSync(promptFile);
				} catch {
					/* ignore */
				}
			}
			if (promptDir) {
				try {
					fs.rmdirSync(promptDir);
				} catch {
					/* ignore */
				}
			}
		};

		const start = async () => {
			if (opts.systemPrompt && opts.systemPrompt.trim()) {
				const p = await writePromptFile("sys", opts.systemPrompt);
				promptDir = p.dir;
				promptFile = p.file;
				args.push("--append-system-prompt", promptFile);
			}
			args.push(task);

			let stderr = "";
			const transcript: string[] = [];
			let finalText = "";
			let aborted = false;
			let buffer = "";

			const proc: ChildProcess = spawn("pi", args, {
				cwd: opts.cwd,
				shell: false,
				stdio: ["ignore", "pipe", "pipe"],
			});

			const processLine = (line: string) => {
				if (!line.trim()) return;
				let event: any;
				try {
					event = JSON.parse(line);
				} catch {
					return;
				}
				if (event.type === "message_end" && event.message?.role === "assistant") {
					for (const part of event.message.content ?? []) {
						if (part.type === "text" && part.text) {
							transcript.push(part.text);
							finalText = part.text;
							opts.onProgress?.(part.text);
						}
					}
				}
			};

			proc.stdout?.on("data", (data) => {
				buffer += data.toString();
				const lines = buffer.split("\n");
				buffer = lines.pop() ?? "";
				for (const line of lines) processLine(line);
			});
			proc.stderr?.on("data", (data) => {
				stderr += data.toString();
			});

			const killProc = () => {
				aborted = true;
				proc.kill("SIGTERM");
				setTimeout(() => {
					if (!proc.killed) proc.kill("SIGKILL");
				}, 5000);
			};
			if (opts.signal) {
				if (opts.signal.aborted) killProc();
				else opts.signal.addEventListener("abort", killProc, { once: true });
			}

			proc.on("close", (code) => {
				if (buffer.trim()) processLine(buffer);
				cleanup();
				resolve({ exitCode: code ?? 0, finalText, transcript, stderr, aborted });
			});
			proc.on("error", (err) => {
				cleanup();
				reject(err);
			});
		};

		start().catch((err) => {
			cleanup();
			reject(err);
		});
	});
}
