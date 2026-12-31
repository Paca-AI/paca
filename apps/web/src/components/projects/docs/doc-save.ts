import { BlockNoteEditor } from "@blocknote/core";
import { blocksToYDoc, yDocToBlocks } from "@blocknote/core/yjs";
import type * as Y from "yjs";
import { customSchema } from "@/components/shared/blocknote-schema";
import { getHttpStatus } from "@/lib/api-error";
import { COLLAB_FRAGMENT } from "@/lib/collab-session";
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

let canonEditor: ReturnType<typeof makeEditor> | undefined;
const makeEditor = () => BlockNoteEditor.create({ schema: customSchema });

/** One key per block, ids ignored and defaults filled in as the editor does
 *  (a REST write may leave them out), in document order. Nested blocks follow
 *  their parent, and the depth is part of the key: with the order, it fixes
 *  where every block sits. Empty plain paragraphs are spacing and are left out. */
function blockKeys(blocks: Blocks | undefined): string[] {
	if (!Array.isArray(blocks) || blocks.length === 0) return [];
	canonEditor ??= makeEditor();
	const doc = blocksToYDoc(canonEditor, blocks as never, "canon");
	try {
		const keys: string[] = [];
		const walk = (list: Record<string, unknown>[], depth: number) => {
			for (const b of list) {
				const empty =
					b.type === "paragraph" &&
					(!Array.isArray(b.content) || b.content.length === 0) &&
					(b.children as unknown[]).length === 0;
				if (!empty) {
					keys.push(JSON.stringify([depth, b.type, b.props, b.content]));
				}
				walk(b.children as Record<string, unknown>[], depth + 1);
			}
		};
		walk(yDocToBlocks(canonEditor, doc, "canon") as never, 0);
		return keys;
	} finally {
		doc.destroy();
	}
}

/** Whether a live room holds just the stored content, that is, nothing that
 *  is not saved. False when either cannot be read. */
export function roomIsSaved(room: Y.Doc, stored: Blocks): boolean {
	try {
		canonEditor ??= makeEditor();
		const live = yDocToBlocks(canonEditor, room, COLLAB_FRAGMENT);
		return blockKeys(live).join("\n") === blockKeys(stored).join("\n");
	} catch {
		return false;
	}
}

const counts = (keys: string[]) =>
	keys.reduce(
		(m, k) => m.set(k, (m.get(k) ?? 0) + 1),
		new Map<string, number>(),
	);

/** The block type and plain text of a key. */
function typeAndText(key: string): [string, string] {
	const [, type, , content] = JSON.parse(key);
	const text = Array.isArray(content)
		? content.map((c: { text?: string }) => c.text ?? "").join("")
		: "";
	return [type, text];
}

/** Whether two keys look like one block before and after an edit: the same
 *  type, and the text shares at least half of the shorter one at its start or
 *  end. A guess (ids are not reliable); a miss means a silent save. */
function looksEdited(a: string, b: string) {
	const [ta, xa] = typeAndText(a);
	const [tb, xb] = typeAndText(b);
	const n = Math.min(xa.length, xb.length);
	if (ta !== tb || n === 0) return false;
	let p = 0;
	while (p < n && xa[p] === xb[p]) p++;
	let q = 0;
	while (q < n && xa[xa.length - 1 - q] === xb[xb.length - 1 - q]) q++;
	return Math.max(p, q) * 2 >= n;
}

/**
 * Whether saving `mine` would undo the outside change from `base` to
 * `theirs`. Per block key: a key the outside write added must be in `mine` as
 * often as in `theirs`, and one it removed must not be in `mine` more often
 * than in `theirs`. And among the keys all three share, `mine` must not order
 * them differently from a write that reordered them (the realtime merge does
 * not merge moves). Nesting is in the key, so a re-parenting is an add and a
 * remove. A block the outside write deleted, with an edited look-alike in
 * `mine` and no look-alike added by the outside write, is a deletion of a block
 * the person edited. A false conflict is acceptable, a silent loss is not.
 */
function undoesOutsideChange(base: Blocks, theirs: Blocks, mine: Blocks) {
	let kb: string[], kt: string[], km: string[];
	try {
		[kb, kt, km] = [base, theirs, mine].map(blockKeys);
	} catch {
		// Content the schema cannot read cannot be compared: assume the worst.
		return true;
	}
	const [cb, ct, cm] = [kb, kt, km].map(counts);
	for (const k of new Set([...cb.keys(), ...ct.keys()])) {
		const d = (ct.get(k) ?? 0) - (cb.get(k) ?? 0);
		const m = cm.get(k) ?? 0;
		if ((d > 0 && m < (ct.get(k) ?? 0)) || (d < 0 && m > (ct.get(k) ?? 0))) {
			return true;
		}
	}
	const added = [...ct]
		.filter(([k, n]) => n > (cb.get(k) ?? 0))
		.map(([k]) => k);
	const extra = [...cm]
		.filter(([k, n]) => n > Math.max(cb.get(k) ?? 0, ct.get(k) ?? 0))
		.map(([k]) => k);
	for (const [k, n] of cb) {
		if (
			(ct.get(k) ?? 0) < n &&
			(cm.get(k) ?? 0) < n &&
			extra.some((e) => looksEdited(k, e)) &&
			!added.some((a) => looksEdited(k, a))
		) {
			return true;
		}
	}
	const common = (k: string) => cb.has(k) && ct.has(k) && cm.has(k);
	const order = (keys: string[]) => keys.filter(common).join("\n");
	return order(kb) !== order(kt) && order(km) !== order(kt);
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

	// Whether saving would undo the outside write, judged on what the editor
	// holds now (the room's merge included).
	const lost = (server: Document, sent: Blocks) =>
		undoesOutsideChange(
			base.content,
			server.content as Blocks,
			deps.editorBlocks() ?? sent,
		);

	// A room peer's save, or an outside write the editor already reflects.
	// The peer's announcement can trail its PATCH, so the wait re-checks both.
	const adoptable = async (server: Document, sent: Blocks) => {
		const ok = () =>
			(!!server.content_hash && deps.isPeerSave(server.content_hash)) ||
			!lost(server, sent);
		if (ok()) return true;
		await deps.wait(MERGE_WAIT_MS);
		return ok();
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
		/** The person chose their version over `shown`, the outside change the
		 *  warning was about. The save builds on that version, so a later outside
		 *  write is a 412 and goes through the usual rules, not overwritten. */
		keepMine: (content: Blocks, shown: Document) =>
			queue(() => {
				base = { hash: shown.content_hash, content: shown.content };
				return run(deps.editorBlocks() ?? content);
			}),
	};
}
