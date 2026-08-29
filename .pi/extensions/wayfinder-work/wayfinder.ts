/**
 * Read and edit the local-markdown wayfinder tracker.
 *
 * The tracker's format is fixed by `.wayfinder/README.md`: a map file and a
 * ticket file both start with a YAML frontmatter block, then a markdown
 * body. This module reads that block with the real YAML parser the host
 * package ships (`parseFrontmatter`), but it edits with plain regex against
 * the frontmatter *text*, one field at a time. A full re-serialize would
 * reflow quoting, key order and array style the human author chose; a
 * regex edit changes only the one line it means to change.
 */

import * as fs from "node:fs";
import * as path from "node:path";
import { parseFrontmatter } from "@earendil-works/pi-coding-agent";

export interface Ticket {
	/** Absolute path of the ticket file. */
	path: string;
	/** Zero-padded id, e.g. "014". Read from the filename, not the YAML
	 * scalar: YAML parses a bare `014` as a number and drops the padding. */
	id: string;
	title: string;
	labels: string[];
	parent?: string;
	status: string;
	assignee: string;
	blockedBy: string[];
	raw: string;
}

export interface WayfinderMap {
	path: string;
	id: string;
	title: string;
	raw: string;
}

type TicketFrontmatter = {
	id?: unknown;
	title?: unknown;
	labels?: unknown;
	parent?: unknown;
	status?: unknown;
	assignee?: unknown;
	"blocked-by"?: unknown;
};

/**
 * Normalize a ticket id read from YAML or from a filename. A purely numeric
 * id is zero-padded to three digits, matching the filenames this tracker
 * already uses (`014-the-five-costs.md`), so an id read from frontmatter
 * (`14`) and one read from a filename (`014`) compare equal.
 */
function normalizeId(value: unknown): string {
	const s = String(value ?? "").trim();
	return /^\d+$/.test(s) ? s.padStart(3, "0") : s;
}

function idFromFilename(filePath: string): string {
	const base = path.basename(filePath);
	const m = base.match(/^(\d+)-/);
	return m ? m[1] : base.replace(/\.md$/, "");
}

function toStringArray(value: unknown): string[] {
	if (Array.isArray(value)) return value.map((v) => normalizeId(v)).filter((v) => v !== "");
	if (typeof value === "string" && value.trim() !== "") return [normalizeId(value)];
	return [];
}

/** Walk up from `startDir` looking for a `.wayfinder` directory. */
export function findWayfinderRoot(startDir: string): string | null {
	let dir = startDir;
	while (true) {
		const candidate = path.join(dir, ".wayfinder");
		if (fs.existsSync(candidate) && fs.statSync(candidate).isDirectory()) return candidate;
		const parent = path.dirname(dir);
		if (parent === dir) return null;
		dir = parent;
	}
}

export function loadMaps(root: string): WayfinderMap[] {
	const entries = fs.readdirSync(root, { withFileTypes: true });
	const maps: WayfinderMap[] = [];
	for (const entry of entries) {
		if (!entry.isFile() || !entry.name.startsWith("map-") || !entry.name.endsWith(".md")) continue;
		const filePath = path.join(root, entry.name);
		const raw = fs.readFileSync(filePath, "utf-8");
		const { frontmatter } = parseFrontmatter<{ id?: unknown; title?: unknown }>(raw);
		maps.push({
			path: filePath,
			id: normalizeId(frontmatter.id ?? idFromFilename(filePath)),
			title: typeof frontmatter.title === "string" ? frontmatter.title : entry.name,
			raw,
		});
	}
	return maps;
}

export function resolveMapRef(ref: string, maps: WayfinderMap[]): WayfinderMap | WayfinderMap[] | null {
	const needle = ref.trim().replace(/^@/, "").toLowerCase();
	const byId = maps.find((m) => m.id === normalizeId(needle));
	if (byId) return byId;
	const matches = maps.filter(
		(m) =>
			m.title.toLowerCase().includes(needle) ||
			path.basename(m.path).toLowerCase().includes(path.basename(needle)),
	);
	if (matches.length === 0) return null;
	if (matches.length === 1) return matches[0];
	return matches;
}

export function loadTickets(root: string): Ticket[] {
	const ticketsDir = path.join(root, "tickets");
	if (!fs.existsSync(ticketsDir)) return [];
	const entries = fs.readdirSync(ticketsDir, { withFileTypes: true });
	const tickets: Ticket[] = [];
	for (const entry of entries) {
		if (!entry.isFile() || !entry.name.endsWith(".md")) continue;
		const filePath = path.join(ticketsDir, entry.name);
		const raw = fs.readFileSync(filePath, "utf-8");
		const { frontmatter } = parseFrontmatter<TicketFrontmatter>(raw);
		tickets.push({
			path: filePath,
			id: normalizeId(frontmatter.id ?? idFromFilename(filePath)),
			title: typeof frontmatter.title === "string" ? frontmatter.title : entry.name,
			labels: toStringArray(frontmatter.labels).length
				? Array.isArray(frontmatter.labels)
					? frontmatter.labels.map(String)
					: [String(frontmatter.labels)]
				: [],
			parent: frontmatter.parent !== undefined ? normalizeId(frontmatter.parent) : undefined,
			status: typeof frontmatter.status === "string" ? frontmatter.status.trim() : "open",
			assignee: typeof frontmatter.assignee === "string" ? frontmatter.assignee.trim() : "",
			blockedBy: toStringArray(frontmatter["blocked-by"]),
			raw,
		});
	}
	return tickets.sort((a, b) => a.id.localeCompare(b.id));
}

/** A ticket is unblocked when every ticket it names in `blocked-by` is closed. */
export function isUnblocked(ticket: Ticket, byId: Map<string, Ticket>): boolean {
	return ticket.blockedBy.every((id) => byId.get(id)?.status === "closed");
}

/** The frontier: open, unassigned, unblocked tickets, in id order. */
export function frontier(tickets: Ticket[]): Ticket[] {
	const byId = new Map(tickets.map((t) => [t.id, t]));
	return tickets.filter((t) => t.status === "open" && t.assignee === "" && isUnblocked(t, byId));
}

/**
 * Resolve a user-supplied ticket reference (an id, an id prefix, or a
 * substring of the title or filename) to exactly one ticket. Returns `null`
 * when nothing matches and the full candidate list when more than one does,
 * so the caller can report ambiguity instead of guessing.
 */
export function resolveTicketRef(ref: string, tickets: Ticket[]): Ticket | Ticket[] | null {
	const needle = ref.trim().toLowerCase();
	const byId = tickets.find((t) => t.id === normalizeId(needle));
	if (byId) return byId;
	const matches = tickets.filter(
		(t) =>
			t.id.includes(needle) ||
			t.title.toLowerCase().includes(needle) ||
			path.basename(t.path).toLowerCase().includes(needle),
	);
	if (matches.length === 0) return null;
	if (matches.length === 1) return matches[0];
	return matches;
}

/**
 * Replace one scalar field's line inside a frontmatter block. Adds the
 * field before the closing `---` if it was not present. Leaves every other
 * line, including array-valued fields, untouched.
 */
export function replaceFrontmatterField(raw: string, field: string, value: string): string {
	const m = raw.match(/^---\n([\s\S]*?)\n---\n?/);
	if (!m) throw new Error(`No frontmatter block found (field: ${field})`);
	const block = m[0];
	const body = m[1];
	const lineRe = new RegExp(`^${field}:.*$`, "m");
	const newBody = lineRe.test(body) ? body.replace(lineRe, `${field}: ${value}`) : `${body}\n${field}: ${value}`;
	const newBlock = `---\n${newBody}\n---\n`;
	return newBlock + raw.slice(block.length);
}

export function claimTicket(raw: string, assignee: string): string {
	return replaceFrontmatterField(raw, "assignee", assignee);
}

export function closeTicket(raw: string): string {
	return replaceFrontmatterField(raw, "status", "closed");
}

/** Append a `## Resolution` section at the end of a ticket body. */
export function appendResolution(raw: string, resolutionMarkdown: string): string {
	const trimmed = raw.replace(/\s+$/, "");
	return `${trimmed}\n\n## Resolution\n\n${resolutionMarkdown.trim()}\n`;
}

/**
 * Append one bullet to the map's "Decisions so far" section, just before
 * "## Not yet specified" — the same place a human closing a ticket by hand
 * would add it, per `.wayfinder/README.md`.
 */
export function appendMapDecision(mapRaw: string, bullet: string): string {
	const marker = "## Not yet specified";
	const idx = mapRaw.indexOf(marker);
	const line = `- ${bullet}\n`;
	let out: string;
	if (idx === -1) {
		// No fog section (unusual, but do not lose the decision): append at the end.
		out = `${mapRaw.replace(/\s+$/, "")}\n\n${line}`;
	} else {
		out = mapRaw.slice(0, idx) + line + "\n" + mapRaw.slice(idx);
	}
	return out.replace(/\n{3,}/g, "\n\n");
}
