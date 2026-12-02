// `push` of a file that `pull` wrote: the edited file becomes an edit of the
// document it was pulled from. Only the blocks the edit reaches change; the
// rest are sent as they were read, so their stored JSON stays the same.

import fs from "node:fs/promises";
import path from "node:path";
import {
	type PacaAPIDocClient,
	PacaAPIError,
	type PatchDocumentInput,
} from "../api/doc-client.js";
import { type Block, SpliceError, spliceMarkdown } from "../tools/doc-edit.js";
import type { DocSource } from "../types/index.js";
import {
	type DocAssets,
	imageBlocks,
	localizeImages,
} from "../utils/doc-files.js";
import { blocknoteToMarkdown, formatFileSize } from "../utils/index.js";
import { fencedLines } from "../utils/md-normalise.js";
import {
	type LocalImage,
	LocalImageError,
	readLocalImages,
	uploadImages,
	withDocFileUris,
} from "./doc-images.js";
import { isPullMarker } from "./merge.js";
import { nameKey } from "./mirror-paths.js";
import { releaseLock, takeLock } from "./pull.js";
import type { PushOptions } from "./push.js";
import {
	BASE_DIR,
	type CliIO,
	call,
	EXIT,
	fileSha256,
	PULL_STATE_FILE,
	type PullDocState,
	type PullState,
	readJSON,
	removeRemoteCopy,
	sha256,
	TOO_OLD,
	writeFileAtomic,
	writeJSON,
} from "./state.js";

export type MirrorPushClient = Pick<
	PacaAPIDocClient,
	"batchGet" | "patchDocument" | "uploadDocFile"
>;

/** Ids pull accepts (they name the base copies). */
const SAFE_ID = /^[A-Za-z0-9][A-Za-z0-9-]{0,63}$/;
/** A line git merge-file writes around a conflict. "=======" alone is not
 *  taken for one: it is also a heading underline in Markdown. */
const CONFLICT_MARKER = /^(?:<{7}|>{7}|\|{7})(?:\s|$)/;
/** The first line of `text` (from 1) that git merge-file writes around a
 *  conflict and that is not already in the base copy; 0 if none. Any such
 *  line counts outside fenced code; inside it, only the marker lines pull's
 *  merge writes (with its labels), since a conflict can fall inside code,
 *  or on a fence line and leave the fences unmatched. */
export function conflictLine(text: string, base: string): number {
	const known = new Set(
		base.split(/\r?\n/).filter((l) => CONFLICT_MARKER.test(l)),
	);
	const lines = text.split(/\r?\n/);
	const fenced = fencedLines(lines);
	const k = lines.findIndex(
		(l, i) =>
			((!fenced[i] && CONFLICT_MARKER.test(l)) || isPullMarker(l)) &&
			!known.has(l),
	);
	return k + 1;
}

const AGAIN = "the document changed in Paca; pull, then push again";

function managedMessage(source: DocSource | null | undefined): string {
	return source
		? `this document is a copy of ${source.path} in ${source.repository}; edit that file and push it`
		: "this document is a managed copy of a repository file; edit that file in its repository and push it";
}

function reportConflict(
	io: CliIO,
	label: string,
	who: {
		updated_by?: string | null;
		updated_at?: string | null;
		note?: string;
		client?: string;
		task?: string;
	},
): number {
	io.err(`conflict: the document changed in Paca since ${label} was pulled`);
	if (who.updated_by || who.updated_at)
		io.err(
			`  written by ${who.updated_by || "someone"}${who.updated_at ? ` at ${who.updated_at}` : ""}`,
		);
	if (who.note) io.err(`  note: ${who.note}`);
	if (who.client) io.err(`  client: ${who.client}`);
	if (who.task) io.err(`  task: ${who.task}`);
	io.err(AGAIN);
	return EXIT.conflict;
}

/**
 * Pushes `file` (absolute), a file in the mirror folder `mirror.root`, to
 * the document pull wrote it from. Holds the mirror's lock throughout, so a
 * pull of the same mirror never runs in between. Refusals write nothing
 * and send nothing. Returns the exit code:
 *   0  written, or unchanged
 *   1  refused or error: not a pulled document, a managed copy, an empty
 *      file, conflict markers, an edit that cannot be applied, a missing or
 *      damaged state file, a failed request
 *   2  nothing was sent because a pull, or the user, has to settle the file
 *      first: the document changed or was deleted in Paca; an interrupted
 *      pull left the file unfinished (`reserved`, `merge_pending`,
 *      `pending_sha256`); the version it was edited from is not known
 *      (`unmerged`, or the base copy is gone or is not what was recorded)
 */
export async function pushMirrorFile(
	opts: PushOptions,
	client: MirrorPushClient,
	io: CliIO,
	mirror: { root: string; rel: string },
	file: string,
	cwd: string,
): Promise<number> {
	const label = opts.file;
	const refused: Array<[boolean, string]> = [
		[
			!!opts.path,
			`--path cannot be used with a pulled document (${label}): it is pushed to the document it was pulled from`,
		],
		[
			opts.lock,
			`--lock cannot be used with a pulled document (${label}): only repository files are pushed as locked copies`,
		],
		[
			opts.force,
			`--force cannot be used with a pulled document (${label}): it would overwrite changes made in Paca; pull, then push again`,
		],
	];
	for (const [on, why] of refused) {
		if (on) {
			io.err(why);
			return EXIT.error;
		}
	}
	const token = await takeLock(
		mirror.root,
		path.relative(cwd, mirror.root) || ".",
		io,
	);
	if (!token) return EXIT.error;
	try {
		return await pushLocked(opts, client, io, mirror, file, label);
	} finally {
		await releaseLock(mirror.root, token);
	}
}

async function pushLocked(
	opts: PushOptions,
	client: MirrorPushClient,
	io: CliIO,
	{ root, rel }: { root: string; rel: string },
	file: string,
	label: string,
): Promise<number> {
	const statePath = path.join(root, PULL_STATE_FILE);
	const state = await readJSON<PullState>(statePath);
	if (!state?.docs) {
		io.err(
			`${label}: the mirror folder's ${PULL_STATE_FILE} is gone; pull again`,
		);
		return EXIT.error;
	}
	if (state.project !== opts.projectId) {
		io.err(
			`${label} is in a mirror of project ${state.project}; push it with --project ${state.project}`,
		);
		return EXIT.error;
	}
	const entries = Object.entries(state.docs).filter(
		([, d]) => d && typeof d.file === "string",
	);
	let found = entries.find(([, d]) => d.file === rel);
	if (!found) {
		// A name that only folds to a pulled file's (case, Unicode form) is
		// that file only where the file system says so: the same device and
		// inode.
		const me = await fs.stat(file);
		for (const e of entries) {
			if (nameKey(e[1].file) !== nameKey(rel)) continue;
			const st = await fs.stat(path.join(root, e[1].file)).catch(() => null);
			if (st && st.dev === me.dev && st.ino === me.ino) {
				found = e;
				break;
			}
		}
	}
	if (!found) {
		const where = label.endsWith(rel)
			? label.slice(0, label.length - rel.length).replace(/\/$/, "") || "."
			: root;
		io.err(
			`${label}: not a pulled document; it is in the pull mirror ${where} (the folder that holds ${PULL_STATE_FILE}), where only the files pull wrote are pushed. To push it as a repository file, keep it outside that folder: move it out, or keep the mirror in a folder of its own (pull --dir <folder>)`,
		);
		return EXIT.error;
	}
	const [id, entry] = found;
	if (!SAFE_ID.test(id)) {
		io.err(`${label}: its state entry has an unusable id; pull again`);
		return EXIT.error;
	}
	if (entry.orphan) {
		io.err(
			`${label}: the document was removed in Paca (or you can no longer read it), so there is nothing to push it to`,
		);
		return EXIT.error;
	}
	// Any in-flight marker an interrupted pull left (see the invariant in
	// pull.ts): only pull can tell its text from a user's edit, so push
	// never decides that and sends nothing until a pull has settled it.
	if (entry.reserved) {
		io.err(
			`${label}: an interrupted pull has not recorded this document yet; run pull first`,
		);
		return EXIT.conflict;
	}
	if (entry.merge_pending) {
		io.err(
			`${label}: an interrupted pull left this file in the middle of a merge; run pull first`,
		);
		return EXIT.conflict;
	}
	if (entry.pending_sha256?.length) {
		io.err(
			`${label}: an interrupted pull left this file unfinished; run pull first`,
		);
		return EXIT.conflict;
	}
	if (entry.unmerged) {
		// Named only while it holds what pull wrote there: Paca's version.
		const copy =
			entry.remote_copy &&
			(await fileSha256(path.resolve(root, entry.remote_copy.file))) ===
				entry.remote_copy.sha256
				? path.join(path.dirname(label), path.basename(entry.remote_copy.file))
				: null;
		io.err(
			`${label}: the version it was edited from is not known (an interrupted pull may have written into it, or the version it was pulled at is gone), so it cannot be pushed${copy ? `; Paca's version is in ${copy} to compare with` : ""}. Save your edits elsewhere, then delete ${label} and pull, or run pull --force; either replaces it with Paca's version`,
		);
		return EXIT.conflict;
	}
	if (entry.managed) {
		// Read only to name the repository file.
		const res = await call(() => client.batchGet(opts.projectId, [id])).catch(
			() => null,
		);
		const doc =
			res?.status === "ok" ? res.items.find((d) => d.id === id) : undefined;
		io.err(managedMessage(doc?.source));
		return EXIT.error;
	}

	const bytes = await fs.readFile(file);
	const fileSha = sha256(bytes);
	const text = bytes.toString("utf8");
	if (fileSha === entry.file_sha256) {
		io.out("unchanged");
		return EXIT.ok;
	}
	const basePath = path.join(root, BASE_DIR, `${id}.md`);
	const baseText = await fs.readFile(basePath, "utf8").catch(() => "");
	const marker = conflictLine(text, baseText);
	if (marker > 0) {
		io.err(
			`${label} has conflict markers (line ${marker}); resolve them, then push`,
		);
		return EXIT.error;
	}
	// An empty base copy is an empty document: saving its file again with
	// only blank lines is no edit.
	if (text.trim() === "" && baseText.trim() !== "") {
		io.err(
			`${label} is empty; a document is deleted in Paca, not by emptying its file`,
		);
		return EXIT.error;
	}
	// Whether the document changed in Paca is asked of Paca below, never
	// taken from what the last pull saw (`remote_hash`): that goes stale
	// when the document goes back to the version pulled.
	const read = await call(() => client.batchGet(opts.projectId, [id]));
	if (read.status === "unsupported") {
		io.err(TOO_OLD);
		return EXIT.error;
	}
	const doc = read.items.find((d) => d.id === id);
	if (!doc) {
		io.err(
			`conflict: ${entry.title} is no longer in Paca (deleted, or you can no longer read it); pull to update the mirror`,
		);
		return EXIT.conflict;
	}
	if (doc.source || doc.source_locked) {
		io.err(managedMessage(doc.source));
		return EXIT.error;
	}

	// The stored blocks as the file shows them: an image the mirror keeps
	// as a local file is named by its path there, so it is compared as the
	// file has it. It goes back to its docfile URI in what is sent.
	const assets: DocAssets = state.assets?.[id] ?? {};
	const blocks = localizeImages((doc.content ?? []) as Block[], assets, id);
	const recorded = entry.content_hash;
	const moved = !recorded || doc.content_hash !== recorded;
	let spliced: ReturnType<typeof spliceMarkdown> | null = null;
	let refusal: SpliceError | null = null;
	try {
		spliced = spliceMarkdown(blocks, text);
	} catch (err) {
		if (!(err instanceof SpliceError)) throw err;
		refusal = err;
	}

	/** The base copy, then the state (with the sha256 of the render), then
	 *  the file, rewritten to the render when it differs only by the
	 *  normalising rules. A stop before the state is written leaves a state
	 *  that says "edited locally", and a stop before the file is rewritten
	 *  leaves a file that differs from the state: either way the next push
	 *  finds the server already holds the file, and records it again. */
	const record = async (
		hash: string | null,
		markdown: string,
		nextAssets: DocAssets = assets,
	) => {
		await writeFileAtomic(basePath, markdown);
		const next: PullDocState = {
			...entry,
			content_hash: hash,
			file_sha256: sha256(markdown),
		};
		delete next.remote_hash;
		delete next.pending_sha256;
		delete next.unmerged;
		delete next.conflict;
		delete next.remote_copy;
		state.docs[id] = next;
		if (nextAssets !== assets) {
			const all = { ...state.assets };
			if (Object.keys(nextAssets).length) all[id] = nextAssets;
			else delete all[id];
			if (Object.keys(all).length) state.assets = all;
			else delete state.assets;
		}
		await writeJSON(statePath, state);
		await removeRemoteCopy(root, entry.remote_copy);
		if (text !== markdown) {
			await writeFileAtomic(file, markdown);
			return true;
		}
		return false;
	};

	// Nothing to send only when the result is the stored array itself:
	// counts never decide it (a reorder can keep every block as read).
	if (spliced && spliced.blocks === blocks) {
		// Paca already holds what the file says (a save that changed only
		// what the normalising rules allow, or a push that stopped before
		// recording its write).
		io.out("unchanged");
		if (
			!opts.dryRun &&
			(await record(doc.content_hash ?? null, blocknoteToMarkdown(blocks)))
		)
			io.out(`normalised ${label}`);
		return EXIT.ok;
	}
	// The base copy is what the last pull or push wrote for the version
	// recorded; one that is gone or changed says the state no longer knows
	// what the file was edited from (see the invariant in pull.ts).
	const baseNow = await fs.readFile(basePath, "utf8").catch(() => null);
	if (baseNow === null || sha256(baseNow) !== entry.file_sha256) {
		io.err(
			`${label}: the version it was edited from is not known (its base copy, ${BASE_DIR}/${id}.md, is gone or is not the version the last pull or push wrote), so it cannot be pushed. Save your edits elsewhere, then delete ${label} and pull, or run pull --force; either replaces it with Paca's version`,
		);
		return EXIT.conflict;
	}
	if (moved)
		return reportConflict(io, label, {
			updated_by: doc.updated_by,
			updated_at: doc.updated_at,
		});
	if (refusal || !spliced) {
		io.err(
			`cannot push ${label}: ${(refusal as SpliceError).message.replaceAll("edit_doc", "push")}`,
		);
		return EXIT.error;
	}

	// The local image files the edited file shows: new ones are uploaded to
	// the document. One the mirror already knows may be gone from disk; it
	// is in Paca already.
	let images: LocalImage[];
	try {
		images = await readLocalImages(
			spliced.blocks,
			file,
			text,
			(url) => url in assets,
		);
	} catch (err) {
		if (!(err instanceof LocalImageError)) throw err;
		io.err(`${label}: ${err.message}`);
		return EXIT.error;
	}

	const n = spliced.changed;
	const blocksSaid = `${n} block${n === 1 ? "" : "s"}`;
	if (opts.dryRun) {
		io.out(
			`${label}: ${blocksSaid} would change in ${entry.title} (nothing sent)`,
		);
		for (const image of images)
			io.out(
				`  image ${image.url} (${formatFileSize(image.data.byteLength)}): ${assets[image.url]?.sha256 === image.sha256 ? "already uploaded, reused" : "would be uploaded"}`,
			);
		return EXIT.ok;
	}

	let nextAssets = assets;
	let content = spliced.blocks;
	let uploads = 0;
	const shown = new Set(
		imageBlocks(spliced.blocks).map((b) => b.props.url as string),
	);
	if (images.length || Object.keys(assets).some((url) => !shown.has(url))) {
		let records: DocAssets;
		try {
			const up = await call(() =>
				uploadImages(client, opts.projectId, id, images, assets, (i) => i.url),
			);
			records = up.records;
			uploads = up.uploaded.length;
		} catch (err) {
			if (!(err instanceof PacaAPIError)) throw err;
			if (err.status === 404) {
				io.err(
					`conflict: ${entry.title} is no longer in Paca (deleted, or you can no longer read it); pull to update the mirror`,
				);
				return EXIT.conflict;
			}
			io.err(`could not upload the images of ${label}: ${err.message}`);
			return EXIT.error;
		}
		// What the file still shows: its images, and the known ones whose
		// file is gone from disk.
		nextAssets = {};
		for (const [url, a] of Object.entries({ ...assets, ...records }))
			if (shown.has(url)) nextAssets[url] = a;
	}
	if (Object.keys(nextAssets).length)
		content = withDocFileUris(
			spliced.blocks,
			opts.projectId,
			id,
			nextAssets,
			(url) => url,
		);

	const input: PatchDocumentInput = { content };
	if (opts.note) input.note = opts.note;
	if (opts.client) input.client = opts.client.slice(0, 200);
	if (opts.task) input.task = opts.task;
	let written: Awaited<ReturnType<MirrorPushClient["patchDocument"]>>;
	try {
		written = await call(() =>
			client.patchDocument(opts.projectId, id, input, {
				ifMatch: recorded as string,
			}),
		);
	} catch (err) {
		if (!(err instanceof PacaAPIError)) throw err;
		if (err.status === 412) return reportConflict(io, label, err.details ?? {});
		if (err.status === 409 && err.code === "DOC_LOCKED") {
			const again = await call(() =>
				client.batchGet(opts.projectId, [id]),
			).catch(() => null);
			const cur =
				again?.status === "ok"
					? again.items.find((d) => d.id === id)
					: undefined;
			io.err(managedMessage(cur?.source));
			return EXIT.error;
		}
		if (err.status === 404) {
			io.err(
				`conflict: ${entry.title} is no longer in Paca (deleted, or you can no longer read it); pull to update the mirror`,
			);
			return EXIT.conflict;
		}
		io.err(err.message);
		return EXIT.error;
	}
	io.out(`updated ${entry.title} from ${label} (${blocksSaid} changed)`);
	if (uploads) io.out(`  uploaded ${uploads} image${uploads === 1 ? "" : "s"}`);
	if (
		await record(
			written.doc?.content_hash ?? null,
			blocknoteToMarkdown(spliced.blocks),
			nextAssets,
		)
	)
		io.out(`normalised ${label}`);
	return EXIT.ok;
}
