import { getHttpStatus } from "@/lib/api-error";
import type { Document } from "@/lib/doc-api";

/** Saves of one change to try before reporting a conflict. */
const MAX_ATTEMPTS = 3;
/** How long the room gets to merge an outside write before it is judged. */
const MERGE_WAIT_MS = 1500;

type Blocks = unknown[] | null;

/** The stored document holds an outside change that saving would overwrite. */
export class DocConflictError extends Error {
	readonly server: Document;
	constructor(server: Document) {
		super("The document changed while it was being edited");
		this.server = server;
	}
}

export interface DocSaverDeps {
	/** PATCH the content; ifMatch is the content hash it builds on. */
	save(content: Blocks, ifMatch?: string): Promise<Document>;
	load(): Promise<Document>;
	/** What the editor holds now (the live room, merged), in saved form;
	 *  undefined once the editor is gone. */
	editorBlocks(): Blocks | undefined;
	/** Whether a browser in the same room saved this content hash. */
	isPeerSave(hash: string): boolean;
	onSaved(doc: Document): void;
	wait(ms: number): Promise<void>;
}

/** Text a block carries, and its image or file link: what saving could lose. */
function signatures(blocks: unknown, out = new Set<string>()): Set<string> {
	if (!Array.isArray(blocks)) return out;
	const text = (n: unknown): string =>
		Array.isArray(n)
			? n.map(text).join("")
			: n && typeof n === "object"
				? Object.entries(n)
						.map(([k, v]) =>
							k === "text" && typeof v === "string" ? v : text(v),
						)
						.join("")
				: "";
	for (const b of blocks as Record<string, unknown>[]) {
		if (!b || typeof b !== "object") continue;
		const url = (b.props as { url?: unknown } | undefined)?.url;
		const sig = `${b.type}|${text(b.content)}|${typeof url === "string" ? url : ""}`;
		if (!/^[^|]*\|\|$/.test(sig)) out.add(sig);
		signatures(b.children, out);
	}
	return out;
}

/**
 * Saves a document's content with If-Match, so a write made by someone else
 * (an agent, a script) is never silently overwritten. Saves run one at a time,
 * each on the hash the last one returned.
 *
 * A 412 means the stored content moved on. The saver reloads it and adopts its
 * hash when saving the editor's content cannot lose anything: a browser in the
 * same room wrote it (the room already holds that text), or the editor already
 * reflects the outside write (the realtime service merged it). Otherwise it
 * throws DocConflictError and saves nothing; keepMine saves the person's
 * version on purpose.
 */
export function createDocSaver(initial: Document, deps: DocSaverDeps) {
	let base = { hash: initial.content_hash, content: initial.content as Blocks };
	let tail: Promise<unknown> = Promise.resolve();

	const commit = (doc: Document, sent: Blocks) => {
		base = { hash: doc.content_hash, content: sent };
		deps.onSaved(doc);
		return doc;
	};

	// What saving would undo of the outside write: blocks it added that the
	// editor lacks, and blocks it deleted that the editor still shows.
	const lost = (server: Document, sent: Blocks) => {
		const known = signatures(base.content);
		const mine = signatures(deps.editorBlocks() ?? sent);
		const theirs = signatures(server.content);
		return [
			...[...theirs].filter((s) => !known.has(s) && !mine.has(s)),
			...[...known].filter((s) => !theirs.has(s) && mine.has(s)),
		];
	};

	const adoptable = async (server: Document, sent: Blocks) => {
		if (server.content_hash && deps.isPeerSave(server.content_hash))
			return true;
		if (lost(server, sent).length === 0) return true;
		await deps.wait(MERGE_WAIT_MS);
		return lost(server, sent).length === 0;
	};

	async function run(content: Blocks): Promise<Document> {
		let body = content;
		let server: Document | undefined;
		for (let i = 0; i < MAX_ATTEMPTS; i++) {
			try {
				return commit(await deps.save(body, base.hash), body);
			} catch (err) {
				if (getHttpStatus(err) !== 412 || !base.hash) throw err;
				server = await deps.load();
				if (!(await adoptable(server, body)))
					throw new DocConflictError(server);
				base = { hash: server.content_hash, content: server.content };
				// The room merged the outside write: save what it holds now.
				body = deps.editorBlocks() ?? body;
			}
		}
		throw new DocConflictError(server as Document);
	}

	const queue = <T>(job: () => Promise<T>) => {
		const next = tail.then(job);
		tail = next.catch(() => {});
		return next;
	};

	return {
		save: (content: Blocks) => queue(() => run(content)),
		/** The person chose their version over the outside change. */
		keepMine: (content: Blocks) =>
			queue(async () => {
				const server = await deps.load();
				base = { hash: server.content_hash, content: server.content };
				const body = deps.editorBlocks() ?? content;
				try {
					return commit(await deps.save(body, base.hash), body);
				} catch (err) {
					if (getHttpStatus(err) !== 412) throw err;
					throw new DocConflictError(await deps.load());
				}
			}),
	};
}
