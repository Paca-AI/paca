// The invariant every path here keeps: a mirror file may hold text that
// came from Paca only if its state entry names the version that text came
// from (`content_hash`, with the base copy `.paca-base/<id>.md` holding that
// version's render, whose sha256 is `file_sha256`), or the entry says the
// version is not known (`unmerged`), or says a write is in flight
// (`pending_sha256`, `merge_pending`, `reserved`). No path removes an
// in-flight marker except by reaching one of the first two: when a stopped
// pull cannot be told apart from a user's edit, the entry becomes
// `unmerged`, never a plain local edit, so Paca going back to the recorded
// version can never make a push send text Paca took back.
import { randomBytes } from "node:crypto";
import type { Dirent } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import type { PacaAPIDocClient } from "../api/doc-client.js";
import type { Document } from "../types/index.js";
import {
	type DocAssets,
	fileNameFromUrl,
	imageBlocks,
	localizeImages,
	parseDocFileUri,
} from "../utils/doc-files.js";
import { blocknoteToMarkdown } from "../utils/index.js";
import { normaliseMarkdown } from "../utils/md-normalise.js";
import {
	BASE_LABEL,
	type GitRunner,
	LOCAL_LABEL,
	mergeFile,
	pullMarkerLine,
	remoteLabel,
} from "./merge.js";
import {
	folderDirs,
	isInside,
	type MirrorDoc,
	type MirrorFolder,
	mirrorCandidates,
	mirrorFileFor,
	nameKey,
} from "./mirror-paths.js";
import {
	BASE_DIR,
	type CliIO,
	call,
	EXIT,
	fileSha256,
	moveFile,
	PULL_STATE_FILE,
	type PullDocState,
	type PullState,
	removeRemoteCopy,
	sha256,
	TOO_OLD,
	UnreachableError,
	WRITE_TMP_RE,
	writeFileAtomic,
	writeJSON,
} from "./state.js";

export interface PullOptions {
	projectId: string;
	/** The mirror folder. */
	dir: string;
	/** Overwrite mirror files that were edited locally. */
	force: boolean;
	/** Download the images of the documents pulled next to their mirror
	 *  file, and name them by that local path in the Markdown. Off, an
	 *  image stays the `docfile://` URI Paca stores. */
	images?: boolean;
	/** Runs git for the merge (tests replace it). */
	git?: GitRunner;
}

export type PullClient = Pick<PacaAPIDocClient, "getChanges" | "batchGet"> &
	/** For a merge whose base copy is gone: the snapshot of the version the
	 *  file was pulled at. For `images`: the files of a document. */
	Partial<
		Pick<
			PacaAPIDocClient,
			| "listSnapshots"
			| "getSnapshot"
			| "getDocFileDownloadURL"
			| "downloadDocFile"
		>
	>;

/** The folder, next to a mirror file, pull keeps a document's images in. */
const ASSETS_DIR = ".paca-assets";

const BATCH = 100;
/** Ids are used as file names (base copies), so only plain ids are taken. */
const SAFE_ID = /^[A-Za-z0-9][A-Za-z0-9-]{0,63}$/;
/** A file mid-move: `<mirror>/.paca-tmp-move-<doc id>`. */
const MOVE_TMP = ".paca-tmp-move-";
/** Held for the length of a pull, so two pulls never share a mirror. */
const LOCK_FILE = ".paca-pull.lock";
/** An empty or unreadable lock file this old is left by a crash. */
const UNREADABLE_LOCK_STALE_MS = 10_000;

/** Whether `name` (in the mirror root) is a move temp this command made. */
function isMoveTmp(name: string): boolean {
	return name.startsWith(MOVE_TMP) && SAFE_ID.test(name.slice(MOVE_TMP.length));
}

interface DocMeta extends MirrorDoc {
	/** Content hash the server reported most recently. */
	remote_hash: string | null;
	managed?: true;
}

/** One file moved this run, so a failure can put it back. */
interface Moved {
	/** Where the file was before this run. */
	orig: string;
	/** Where it is now. */
	cur: string;
	/** Its temporary name in the mirror root. */
	tmp: string;
}

/**
 * Mirrors the project's documents to Markdown files under `opts.dir`.
 * Returns the exit code: 0 done, 1 error (nothing changed), 2 a file edited
 * here was kept (it could not be merged, its base is unknown, or it is a
 * managed copy or a removed document) or has conflict markers. Throws on a
 * failed file operation, after putting moved files back (the state file is then left unchanged), and
 * UnreachableError when the server cannot be reached.
 */
export async function runPull(
	opts: PullOptions,
	client: PullClient,
	io: CliIO,
): Promise<number> {
	await fs.mkdir(path.resolve(opts.dir), { recursive: true });
	// Every path below is under the real path of the mirror folder.
	const root = await fs.realpath(path.resolve(opts.dir));

	const link = await findSymlink(root);
	if (link) {
		io.err(
			`refusing to pull: ${link} in the mirror folder is a symlink; pull never writes through symlinks, so remove it`,
		);
		return EXIT.error;
	}

	const token = await takeLock(root, opts.dir, io);
	if (!token) return EXIT.error;
	try {
		return await pullLocked(root, opts, client, io);
	} finally {
		await releaseLock(root, token);
	}
}

async function pullLocked(
	root: string,
	opts: PullOptions,
	client: PullClient,
	io: CliIO,
): Promise<number> {
	const statePath = path.join(root, PULL_STATE_FILE);
	const stateText = await readText(statePath);
	const prev: PullState | null = stateText ? JSON.parse(stateText) : null;
	if (prev && prev.project !== opts.projectId) {
		io.err(
			`the mirror folder ${opts.dir} belongs to project ${prev.project}; use another --dir for project ${opts.projectId}`,
		);
		return EXIT.error;
	}
	const prevDocs: Record<string, PullDocState> = {};
	for (const [id, d] of Object.entries(prev?.docs ?? {})) {
		if (
			SAFE_ID.test(id) &&
			d &&
			typeof d.file === "string" &&
			isInside(root, path.resolve(root, d.file))
		)
			prevDocs[id] = d;
		else
			io.err(
				`ignored a state entry with an unusable id or file: ${JSON.stringify(id)}`,
			);
	}

	await recoverMoves(root, prevDocs, io);
	// Entries an interrupted pull left claiming a write it never recorded:
	// their file may hold that write, so their base is not what an edit of
	// the file started from.
	const hadPending = new Set(
		Object.entries(prevDocs)
			.filter(([, d]) => d.pending_sha256 !== undefined)
			.map(([id]) => id),
	);
	await settlePending(root, prevDocs);
	await settleMerges(root, prevDocs);
	await removeTempFiles(root);

	const feed = await call(() =>
		client.getChanges(opts.projectId, prev?.cursor || undefined),
	);
	if (feed.status === "unsupported") {
		io.err(TOO_OLD);
		return EXIT.error;
	}

	const folders: Record<string, MirrorFolder> = feed.folders
		? Object.fromEntries(
				feed.folders.map((f) => [
					f.id,
					{ parent_id: f.parent_id, name: f.name },
				]),
			)
		: (prev?.folders ?? {});

	// What the mirror should hold, starting from the last pull. Orphans (kept
	// files of gone documents) are not part of it unless the feed lists them.
	const meta = new Map<string, DocMeta>();
	for (const [id, d] of Object.entries(prevDocs)) {
		if (d.orphan) continue;
		meta.set(id, {
			id,
			title: d.title,
			folder_id: d.folder_id,
			remote_hash: d.remote_hash ?? d.content_hash,
			managed: d.managed,
		});
	}
	const removed = new Set<string>();
	if (feed.reset) {
		const listed = new Set(
			feed.docs.filter((d) => !d.deleted).map((d) => d.id),
		);
		for (const id of meta.keys()) if (!listed.has(id)) removed.add(id);
	}
	const listed: string[] = [];
	for (const c of feed.docs) {
		if (!SAFE_ID.test(c.id)) {
			io.err(`skipped a document with an unusable id: ${JSON.stringify(c.id)}`);
			continue;
		}
		if (c.deleted) {
			removed.add(c.id);
			continue;
		}
		removed.delete(c.id);
		listed.push(c.id);
		meta.set(c.id, {
			id: c.id,
			title: c.title,
			folder_id: c.folder_id,
			remote_hash: c.content_hash,
			managed: meta.get(c.id)?.managed,
		});
	}
	for (const id of removed) meta.delete(id);

	// Content is needed for docs that are new, changed, behind, or missing on
	// disk. Docs an incremental feed lists are fetched too, for their source
	// (a source or lock change bumps the feed but not the content hash). A
	// reset lists every doc, so it fetches only what changed.
	const needContent = new Set<string>();
	for (const [id, m] of meta) {
		const p = prevDocs[id];
		if (
			!p ||
			p.orphan ||
			p.reserved ||
			// The version its file was edited from is not known: Paca's
			// version is written next to it on every pull.
			p.unmerged ||
			// The file holds an earlier interrupted pull's write: write it
			// again so the state records what it holds.
			p.pending_sha256 ||
			m.remote_hash !== p.content_hash ||
			!(await exists(path.resolve(root, p.file))) ||
			// --force puts Paca's version over a file that still has pull's
			// conflict markers (its document has not changed since they were
			// written). A file whose markers are resolved is a local edit.
			(opts.force &&
				p.conflict &&
				(await markerLine(root, id, path.resolve(root, p.file))) > 0)
		)
			needContent.add(id);
	}
	const fetchIds = [...meta.keys()].filter(
		(id) => needContent.has(id) || (!feed.reset && listed.includes(id)),
	);
	const fetched = new Map<string, Document>();
	for (let i = 0; i < fetchIds.length; i += BATCH) {
		const chunk = fetchIds.slice(i, i + BATCH);
		const res = await call(() => client.batchGet(opts.projectId, chunk));
		if (res.status === "unsupported") {
			io.err(TOO_OLD);
			return EXIT.error;
		}
		for (const d of res.items) fetched.set(d.id, d);
	}
	for (const id of fetchIds) {
		const d = fetched.get(id);
		if (!d) {
			// Not readable any more (deleted or access lost since the feed).
			meta.delete(id);
			needContent.delete(id);
			removed.add(id);
			continue;
		}
		meta.set(id, {
			id,
			title: d.title,
			folder_id: d.folder_id ?? null,
			remote_hash: d.content_hash ?? meta.get(id)?.remote_hash ?? null,
			managed: d.source ? true : undefined,
		});
		if (d.content_hash && d.content_hash !== prevDocs[id]?.content_hash)
			needContent.add(id);
	}

	const lines: string[] = [];
	const next: Record<string, PullDocState> = {};
	let kept = 0;
	let merged = 0;
	let conflicted = 0;
	let modified = 0;

	// Gone documents (and earlier orphans): an edited file is kept and
	// reported on every pull until it is removed or --force removes it.
	const toRemove: string[] = [];
	const goneIds = new Set(removed);
	for (const [id, p] of Object.entries(prevDocs))
		if (p.orphan && !meta.has(id)) goneIds.add(id);
	for (const id of goneIds) {
		const p = prevDocs[id];
		if (!p) continue;
		const sha = await fileSha256(path.resolve(root, p.file));
		if (sha === null) continue;
		if (
			!p.reserved &&
			sha !== p.file_sha256 &&
			!p.pending_sha256?.includes(sha) &&
			!opts.force
		) {
			kept++;
			next[id] = { ...p, orphan: true };
			delete next[id].pending_sha256;
			lines.push(
				`kept ${p.file}: edited locally; the document was removed in Paca (delete the file, or pull --force to remove it)`,
			);
			continue;
		}
		toRemove.push(id);
	}

	// Layout. Names in use by files pull did not write are taken, and a
	// folder whose path is such a file gets another name.
	const owned = new Set<string>();
	for (const [id, p] of Object.entries(prevDocs))
		if (!next[id]?.orphan) owned.add(nameKey(p.file));
	const { files: foreignFiles, dirs: foreignDirs } = await scanMirror(
		root,
		owned,
	);
	const prevDirs: Record<string, string> = {};
	for (const [id, d] of Object.entries(prev?.dirs ?? {}))
		if (typeof d === "string") prevDirs[id] = d;
	const dirs = folderDirs(folders, foreignFiles, prevDirs);
	const taken = new Set([...foreignFiles, ...foreignDirs]);
	for (const d of Object.values(dirs)) if (d) taken.add(nameKey(d));
	const layout = new Map<string, string>();
	const ids = [...meta.keys()].sort();
	for (const id of ids) {
		const p = prevDocs[id];
		const m = meta.get(id) as DocMeta;
		if (
			p &&
			mirrorCandidates(m, folders, dirs).includes(p.file) &&
			!taken.has(nameKey(p.file))
		) {
			layout.set(id, p.file);
			taken.add(nameKey(p.file));
		}
	}
	for (const id of ids) {
		if (!layout.has(id))
			layout.set(
				id,
				mirrorFileFor(meta.get(id) as DocMeta, folders, taken, dirs),
			);
	}

	// Images the mirror keeps as local files (see PullState.assets); a
	// document that is gone takes its entry with it. With `images`, the
	// images of each fetched document that are not kept yet get a path.
	// (The images a document stopped showing are let go further down,
	// once its mirror file is in place.)
	const assets: Record<string, DocAssets> = {};
	for (const [id, a] of Object.entries(prev?.assets ?? {}))
		if (meta.has(id) && a && typeof a === "object") assets[id] = { ...a };
	if (opts.images) {
		for (const id of ids) {
			const d = fetched.get(id);
			if (!d || !needContent.has(id)) continue;
			const named = await nameNewAssets(
				client,
				opts.projectId,
				id,
				d.content as any[] | null,
				assets[id] ?? {},
				lines,
			);
			if (Object.keys(named).length) assets[id] = named;
		}
	}

	// The Markdown each fetched document will be written as. An image the
	// mirror keeps as a local file is named by its path, so the file, its
	// base copy and a merge all see the same text.
	const markdownOf = new Map<string, string>();
	for (const id of ids) {
		const d = fetched.get(id);
		if (d && needContent.has(id))
			markdownOf.set(
				id,
				blocknoteToMarkdown(
					Array.isArray(d.content)
						? localizeImages(d.content, assets[id], id)
						: (d.content as any[] | null),
				),
			);
	}

	const vacated: string[] = [];
	const journal: Moved[] = [];
	/** Files this run created where nothing was before. */
	const created: string[] = [];
	let removedCount = 0;
	let moved = 0;
	let updated = 0;
	/** Whether the state file was rewritten mid-run (to restore on failure). */
	let stateChanged = false;
	/** The state as last written mid-run; merges add their journal to it. */
	let interim: PullState | null = null;
	/** Merges journalled this run: kept if the state is restored. */
	const journalled: Record<
		string,
		NonNullable<PullDocState["merge_pending"]>
	> = {};
	try {
		// 1. Remove.
		for (const id of toRemove) {
			const p = prevDocs[id];
			const abs = await safePath(root, p.file);
			if (await exists(abs)) {
				await fs.rm(abs, { force: true });
				removedCount++;
				lines.push(`removed ${p.file}`);
			}
			vacated.push(abs);
		}
		for (const id of goneIds) {
			if (next[id]?.orphan) continue;
			await fs.rm(await safePath(root, `${BASE_DIR}/${id}.md`), {
				force: true,
			});
		}

		// Each file's hash before any moves (a moving file is under its
		// temporary name below), to tell pull's writes from local edits.
		const onDisk = new Map<string, string | null>();
		for (const id of ids) {
			const p = prevDocs[id];
			if (p) onDisk.set(id, await fileSha256(path.resolve(root, p.file)));
		}
		// 2. Move, through temporary names so two files can swap. A failure
		// puts every moved file back (catch below).
		const moves: Array<{ id: string; to: string; entry: Moved }> = [];
		for (const id of ids) {
			const p = prevDocs[id];
			const to = layout.get(id) as string;
			// A revived orphan's edited file moves with its document like any
			// other, and the write step below keeps it as edited locally.
			if (!p || p.file === to) continue;
			const from = await safePath(root, p.file);
			if (!(await exists(from))) continue;
			const tmp = await safePath(root, `${MOVE_TMP}${id}`);
			const entry = { orig: from, cur: from, tmp };
			journal.push(entry);
			await fs.rename(from, tmp);
			entry.cur = tmp;
			moves.push({ id, to, entry });
		}
		// Every moving file is now under its temporary name. Record the
		// layout before putting them in place, with the old cursor and
		// folders, so a pull killed from here on leaves a state that matches
		// the disk: recoverMoves puts a file still under its temporary name
		// at its new name, and the next pull redoes the rest. Every document
		// is recorded at its new name, moved or not (one whose file is
		// missing must not keep a name another document now takes), and
		// removed documents are dropped. Content fields are the old ones; a
		// document with none yet gets `reserved`, so a file this run writes
		// for it is not taken for someone else's on the next pull.
		{
			const base: PullState = prev ?? {
				project: opts.projectId,
				cursor: "",
				folders,
				docs: {},
			};
			const docs: Record<string, PullDocState> = {};
			const reserve = (id: string): PullDocState => {
				const m = meta.get(id) as DocMeta;
				return {
					file: layout.get(id) as string,
					title: m.title,
					folder_id: m.folder_id,
					content_hash: null,
					file_sha256: "",
					reserved: true,
				};
			};
			for (const id of ids) {
				const p = prevDocs[id];
				if (!p) {
					docs[id] = reserve(id);
					continue;
				}
				docs[id] = { ...p, file: layout.get(id) as string };
				// A file holding what this run writes came from pull, so it is
				// not mistaken for a local edit if the run stops after writing.
				// The hash of what an earlier stopped pull left on disk (kept by
				// settlePending) stays accepted too.
				const md = markdownOf.get(id);
				// Not for a file edited here (it is merged or kept, never
				// overwritten), unless --force overwrites it: a merged file is
				// a local edit, not pull's write.
				const now = onDisk.get(id) ?? null;
				const editedHere =
					now !== null &&
					now !== p.file_sha256 &&
					!p.pending_sha256?.includes(now) &&
					now !== (md === undefined ? null : sha256(md));
				// Edited after an interrupted pull wrote into it: the version
				// it was edited from is not known, which the pending hash said
				// (dropped above): kept in the interim state too.
				if (editedHere && hadPending.has(id) && !p.reserved && !opts.force)
					docs[id].unmerged = true;
				if (md !== undefined && !p.reserved && (opts.force || !editedHere)) {
					const h = sha256(md);
					docs[id].pending_sha256 = [
						h,
						...(p.pending_sha256 ?? []).filter((x) => x !== h),
					];
				}
			}
			for (const [id, n] of Object.entries(next)) if (n.orphan) docs[id] = n;
			// The folders files move out of, so a stop before they are
			// removed (step 4) leaves them to the next pull.
			const leaving = new Set(base.vacating ?? []);
			for (const m of moves)
				leaving.add(path.relative(root, path.dirname(m.entry.orig)));
			for (const id of toRemove) leaving.add(path.dirname(prevDocs[id].file));
			leaving.delete("");
			leaving.delete(".");
			interim = { ...base, dirs, docs };
			if (leaving.size > 0) interim.vacating = [...leaving].sort();
			else delete interim.vacating;
			if (JSON.stringify(interim) !== JSON.stringify(prev)) {
				await writeJSON(statePath, interim);
				stateChanged = true;
			}
		}
		for (const m of moves) {
			const target = await safePath(root, m.to, { mkdir: true });
			if (await exists(target))
				throw new Error(
					`refusing to move over ${m.to}: a file is already there`,
				);
			await fs.rename(m.entry.cur, target);
			m.entry.cur = target;
			vacated.push(m.entry.orig);
			moved++;
			lines.push(`moved ${prevDocs[m.id].file} -> ${m.to}`);
		}

		// 3. Write new content; keep files edited since the last pull.
		for (const id of ids) {
			const m = meta.get(id) as DocMeta;
			const p = prevDocs[id];
			const file = layout.get(id) as string;
			const d = fetched.get(id);
			const base: Partial<PullDocState> = {
				file,
				title: m.title,
				folder_id: m.folder_id,
			};
			if (!d || !needContent.has(id)) {
				next[id] = { ...(p as PullDocState), ...base };
				delete next[id].orphan;
				delete next[id].pending_sha256;
				// Paca holds the version pulled: nothing waits to be merged.
				if (m.remote_hash === p?.content_hash) settled(next[id]);
				if (m.managed) next[id].managed = true;
				else delete next[id].managed;
				// Edited here, unchanged in Paca: left for push.
				if (p && !p.reserved && !p.orphan) {
					const sha = await fileSha256(path.resolve(root, file));
					const marked = p.conflict
						? await markerLine(root, id, path.resolve(root, file))
						: 0;
					if (marked > 0) {
						conflicted++;
						lines.push(stillMarked(file, marked));
					} else {
						delete next[id].conflict;
						if (sha !== null && sha !== p.file_sha256) {
							modified++;
							lines.push(`modified locally ${file}`);
						}
					}
				}
				continue;
			}
			const markdown = markdownOf.get(id) as string;
			const mdSha = sha256(markdown);
			const abs = await safePath(root, file, { mkdir: true });
			const current = await fileSha256(abs);
			if (
				p &&
				!p.reserved &&
				current !== null &&
				current !== p.file_sha256 &&
				!(current !== null && p.pending_sha256?.includes(current)) &&
				current !== mdSha &&
				!opts.force
			) {
				const discard = `pull --force replaces ${file} with Paca's version, discarding your edits in it`;
				const localText = await fs.readFile(abs, "utf8");
				// The file says what Paca now holds, but for what the
				// normalising rules allow (a push that stopped after its
				// write, say): Paca's version is taken, nothing to report.
				if (
					normaliseMarkdown(localText).text === normaliseMarkdown(markdown).text
				) {
					await writeFileAtomic(abs, markdown);
					await writeFileAtomic(
						await safePath(root, `${BASE_DIR}/${id}.md`, { mkdir: true }),
						markdown,
					);
					next[id] = {
						file,
						title: m.title,
						folder_id: m.folder_id,
						content_hash: m.remote_hash,
						file_sha256: mdSha,
					};
					if (m.managed) next[id].managed = true;
					continue;
				}
				const keep = (line: string, unmerged = false) => {
					kept++;
					lines.push(line);
					next[id] = { ...p, ...base, remote_hash: m.remote_hash };
					delete next[id].orphan;
					delete next[id].pending_sha256;
					if (unmerged) next[id].unmerged = true;
					if (m.managed) next[id].managed = true;
					else delete next[id].managed;
				};
				// A managed copy is edited in its repository, never here.
				if (m.managed || p.orphan) {
					keep(`kept ${file}: edited locally; use --force to overwrite`);
					continue;
				}
				// Conflict markers from an earlier merge: merging again would
				// nest them.
				const marked = await markerLine(root, id, abs);
				if (marked > 0) {
					conflicted++;
					lines.push(stillMarked(file, marked));
					next[id] = {
						...p,
						...base,
						remote_hash: m.remote_hash,
						conflict: true,
					};
					delete next[id].orphan;
					delete next[id].pending_sha256;
					continue;
				}
				// Merged only from a base the file is known to have been
				// edited from: a merge from any other drops a change made in
				// Paca or invents a conflict.
				/** Keeps the file with the version it was edited from unknown:
				 *  Paca's version goes next to it, and only the user settles
				 *  it. */
				const keepUnknown = async (why: string) => {
					// Never the file of another document.
					const stem = file.replace(/\.md$/i, "");
					const docFiles = new Set([...layout.values()].map(nameKey));
					let remoteFile = `${stem}.remote.md`;
					if (docFiles.has(nameKey(remoteFile)))
						remoteFile = `${stem}.remote~${id.slice(0, 8)}.md`;
					const remoteAbs = await safePath(root, remoteFile, { mkdir: true });
					const was = await fileSha256(remoteAbs);
					// The copy is pull's when it holds what pull wrote there (or
					// was about to replace, if a pull stopped in between); any
					// other file at that name is the user's: left alone.
					const rc =
						p.remote_copy?.file === remoteFile ? p.remote_copy : undefined;
					const ours =
						was === null ||
						was === mdSha ||
						(rc !== undefined && (was === rc.sha256 || was === rc.previous));
					if (ours && was !== mdSha) {
						// Recorded before it is written, so a stop after the write
						// still knows the copy is pull's (and refreshes it).
						const journal: PullState = interim ?? {
							...(prev as PullState),
							dirs,
						};
						journal.docs = {
							...journal.docs,
							[id]: {
								...journal.docs[id],
								unmerged: true,
								remote_copy: {
									file: remoteFile,
									sha256: mdSha,
									...(was !== null ? { previous: was } : {}),
								},
							},
						};
						interim = journal;
						await writeJSON(statePath, journal);
						stateChanged = true;
						if (was === null) created.push(remoteAbs);
						await writeFileAtomic(remoteAbs, markdown);
					}
					const unknown = `kept ${file}: edited locally, ${why}, so the version it was edited from is not known and it is not merged`;
					const out = `delete ${file} and pull, or run pull --force (either replaces ${file} with Paca's version)`;
					keep(
						ours
							? `${unknown}; compare it with Paca's version in ${remoteFile} and save your edits elsewhere, then ${out}`
							: `${unknown}; ${remoteFile} is not pull's copy (a file of yours, or a copy you edited), so Paca's version is not written there: save your edits elsewhere, then ${out}`,
						true,
					);
					if (ours) next[id].remote_copy = { file: remoteFile, sha256: mdSha };
					else if (rc) next[id].remote_copy = rc;
					else delete next[id].remote_copy;
				};
				if (!p.content_hash || p.unmerged || hadPending.has(id)) {
					await keepUnknown(
						p.unmerged && p.remote_copy && !hadPending.has(id)
							? "and an earlier pull could not tell what it was edited from"
							: "and an interrupted pull may have written into it",
					);
					continue;
				}
				// Paca holds the version pulled (a server whose feed missed
				// the change back): the edit waits for push.
				if (m.remote_hash === p.content_hash) {
					next[id] = { ...p, ...base };
					delete next[id].orphan;
					delete next[id].pending_sha256;
					settled(next[id]);
					modified++;
					lines.push(`modified locally ${file}`);
					continue;
				}
				// Edited here and changed in Paca: merge the two.
				const baseText = await baseFor(root, client, opts.projectId, id, p);
				if (baseText === null) {
					await keepUnknown("and the version it was pulled at is gone");
					continue;
				}
				const who = [d.updated_by, d.updated_at].filter(Boolean).join(", ");
				const res = await mergeFile(
					root,
					localText,
					baseText,
					markdown,
					{ local: LOCAL_LABEL, base: BASE_LABEL, remote: remoteLabel(who) },
					opts.git,
				);
				if (res.status === "unavailable") {
					keep(
						`kept ${file}: edited locally, and it could not be merged: ${res.why}; pull again once git works, or save your edits elsewhere: ${discard}`,
					);
					continue;
				}
				// Journalled, so a stop anywhere is told apart on the next pull
				// (settleMerges): (1) Paca's version as `<id>.next.md` and the
				// journal in the state, (2) the merged file, (3) `.next.md`
				// over the base copy, (4) the state at the end of the run.
				const basePath = await safePath(root, `${BASE_DIR}/${id}.md`, {
					mkdir: true,
				});
				const nextPath = await safePath(
					root,
					`${BASE_DIR}/${id}${NEXT_SUFFIX}`,
				);
				await writeFileAtomic(nextPath, markdown);
				const pending = {
					remote_hash: m.remote_hash,
					merged_sha: sha256(res.text),
					local_sha: current,
					remote_sha: mdSha,
				};
				const journal: PullState = interim ?? {
					...(prev as PullState),
					dirs,
				};
				journal.docs = {
					...journal.docs,
					[id]: { ...journal.docs[id], merge_pending: pending },
				};
				interim = journal;
				journalled[id] = pending;
				await writeJSON(statePath, journal);
				stateChanged = true;
				if (res.text !== localText) await writeFileAtomic(abs, res.text);
				await moveFile(nextPath, basePath);
				next[id] = {
					file,
					title: m.title,
					folder_id: m.folder_id,
					content_hash: m.remote_hash,
					file_sha256: mdSha,
				};
				if (res.status === "clean") {
					merged++;
					lines.push(`merged ${file}: your edits and the changes in Paca`);
				} else {
					conflicted++;
					next[id].conflict = true;
					lines.push(
						`conflict ${file}: edited here and in Paca${who ? ` (${who})` : ""}; resolve the marked lines (${res.conflicts} conflict${res.conflicts === 1 ? "" : "s"}), then push`,
					);
				}
				continue;
			}
			if (current !== mdSha) {
				if (current === null) created.push(abs);
				await writeFileAtomic(abs, markdown);
				updated++;
				lines.push(`updated ${file}`);
			}
			await writeFileAtomic(
				await safePath(root, `${BASE_DIR}/${id}.md`, { mkdir: true }),
				markdown,
			);
			next[id] = {
				file,
				title: m.title,
				folder_id: m.folder_id,
				content_hash: m.remote_hash,
				file_sha256: mdSha,
			};
			if (m.managed) next[id].managed = true;
		}
	} catch (err) {
		await rollBack(
			root,
			journal,
			created,
			stateChanged
				? async () => {
						if (stateText === null || !prev) {
							await fs.rm(statePath, { force: true });
							return;
						}
						// The old state, but with every in-flight marker this run
						// recorded (pending writes, merge journals, an unknown
						// base): a file this run wrote into stays told apart from
						// a user's edit (see the invariant at the top).
						const docs = { ...prev.docs };
						for (const [id, d] of Object.entries(interim?.docs ?? {})) {
							const was = docs[id];
							if (!was) continue;
							const kept: PullDocState = { ...was };
							if (d.pending_sha256)
								kept.pending_sha256 = [
									...new Set([
										...d.pending_sha256,
										...(was.pending_sha256 ?? []),
									]),
								];
							if (d.unmerged) kept.unmerged = true;
							if (d.remote_copy) kept.remote_copy = d.remote_copy;
							const mp = journalled[id] ?? d.merge_pending;
							if (mp) kept.merge_pending = mp;
							docs[id] = kept;
						}
						if (JSON.stringify(docs) === JSON.stringify(prev.docs))
							await writeFileAtomic(statePath, stateText);
						else await writeJSON(statePath, { ...prev, docs });
					}
				: null,
		);
		throw err;
	}

	// 4. Drop folders the moves and removals emptied, and Paca's versions
	// written next to files that no longer need them.
	for (const f of vacated) await pruneEmpty(root, path.dirname(f));
	// Folders an earlier, stopped pull was moving files out of.
	for (const d of prev?.vacating ?? []) {
		if (typeof d !== "string") continue;
		const abs = path.resolve(root, d);
		if (isInside(root, abs)) await pruneEmpty(root, abs);
	}
	for (const [id, p] of Object.entries(prevDocs))
		if (p.remote_copy && next[id]?.remote_copy?.file !== p.remote_copy.file)
			await removeRemoteCopy(root, p.remote_copy);

	// An image a fetched document no longer shows leaves the mirror, unless
	// the file this pull left in place still names it (a file kept or left
	// conflicted, say): then its entry and its file stay with that file.
	for (const id of ids) {
		const d = fetched.get(id);
		const map = assets[id];
		const file = next[id]?.file;
		if (!d || !needContent.has(id) || !map || !file) continue;
		const shown = shownAssets(
			map,
			d.content as any[] | null,
			opts.projectId,
			id,
		);
		if (Object.keys(shown).length === Object.keys(map).length) continue;
		const text = await readText(path.resolve(root, file)).catch(() => null);
		const kept = Object.fromEntries(
			Object.entries(map).filter(
				([rel]) => rel in shown || text?.includes(rel),
			),
		);
		if (Object.keys(kept).length) assets[id] = kept;
		else delete assets[id];
	}

	const state: PullState = {
		project: opts.projectId,
		cursor: feed.cursor,
		folders,
		dirs,
		docs: next,
		...(Object.keys(assets).length ? { assets } : {}),
	};
	const newText = `${JSON.stringify(state, null, 2)}\n`;
	if (newText !== stateText) await writeJSON(statePath, state);

	// The image files, once the documents are in place: a failure here
	// leaves the mirror files as written, and the next pull fetches what
	// is missing.
	let downloaded = 0;
	if (Object.keys(assets).length || prev?.assets) {
		downloaded = await syncAssetFiles(
			root,
			client,
			opts.projectId,
			next,
			prevDocs,
			assets,
			prev?.assets ?? {},
			(id) => meta.has(id),
			lines,
		);
		if (downloaded) await writeJSON(statePath, state);
	}

	const parts: string[] = [];
	if (downloaded)
		parts.push(`${downloaded} image${downloaded === 1 ? "" : "s"} downloaded`);
	if (updated) parts.push(`${updated} updated`);
	if (moved) parts.push(`${moved} moved`);
	if (removedCount) parts.push(`${removedCount} removed`);
	if (merged) parts.push(`${merged} merged`);
	if (conflicted) parts.push(`${conflicted} conflicted`);
	if (kept) parts.push(`${kept} kept`);
	if (modified) parts.push(`${modified} modified locally`);
	io.out(parts.length ? parts.join(", ") : "up to date");
	for (const l of lines) io.out(l);
	return kept || conflicted ? EXIT.conflict : EXIT.ok;
}

/** The entries of `known` whose file the document still shows. */
function shownAssets(
	known: DocAssets,
	content: any[] | null,
	projectId: string,
	id: string,
): DocAssets {
	const shown = new Set<string>();
	for (const block of imageBlocks(content)) {
		const ref = parseDocFileUri(block.props.url);
		if (ref && ref.projectId === projectId && ref.docId === id)
			shown.add(ref.fileId);
	}
	return Object.fromEntries(
		Object.entries(known).filter(([, a]) => shown.has(a?.file_id)),
	);
}

/**
 * `known` plus a path for each image of the document that is one of its
 * own files (a `docfile://` URI) and is not kept yet:
 * `.paca-assets/<doc id>/<file name>`, relative to the mirror file. The
 * path does not depend on the document's title or folder, so the Markdown
 * stays the same when the document is renamed or moved; the name is the one
 * the file was uploaded under. An image whose name cannot be read (the file
 * is gone, say) is reported and keeps its URI.
 */
async function nameNewAssets(
	client: PullClient,
	projectId: string,
	id: string,
	content: any[] | null,
	known: DocAssets,
	lines: string[],
): Promise<DocAssets> {
	const out: DocAssets = { ...known };
	const kept = new Set(Object.values(out).map((a) => a.file_id));
	for (const block of imageBlocks(content)) {
		const ref = parseDocFileUri(block.props.url);
		if (!ref || ref.projectId !== projectId || ref.docId !== id) continue;
		if (kept.has(ref.fileId) || !SAFE_ID.test(ref.fileId)) continue;
		const getUrl = client.getDocFileDownloadURL?.bind(client);
		let url: string;
		try {
			if (!getUrl) throw new Error("this client cannot read document files");
			url = await call(() => getUrl(projectId, id, ref.fileId));
		} catch (err) {
			if (err instanceof UnreachableError) throw err;
			lines.push(
				`could not look up the image ${ref.fileId} of ${id}; it keeps its docfile URI: ${(err as Error).message}`,
			);
			continue;
		}
		// Only characters that need no escaping in Markdown or on any file
		// system; the id in front keeps two files of one name apart.
		const base =
			fileNameFromUrl(url).replace(/[^A-Za-z0-9._-]/g, "_") || ref.fileId;
		const safe = base.replace(/^\.+/, "") || ref.fileId;
		let rel = `${ASSETS_DIR}/${id}/${safe}`;
		if (out[rel]) rel = `${ASSETS_DIR}/${id}/${ref.fileId.slice(0, 8)}-${safe}`;
		out[rel] = { file_id: ref.fileId, sha256: "" };
		kept.add(ref.fileId);
	}
	return out;
}

/**
 * Puts the image files where the mirror files name them. Only files under
 * `.paca-assets/<doc id>/` are pull's: a path a push recorded (an image
 * the user keeps wherever they like) is never written or removed.
 *
 * - A document that moved to another folder takes its images along.
 * - A file that is missing, or was never fetched (no sha256 recorded), is
 *   downloaded; its sha256 is recorded in `assets`. One that is there with
 *   other bytes was edited here and is left alone.
 * - The images of a document that is gone (not `live`) are removed, unless
 *   its file was kept (an orphan).
 * - An image that left `assets` (the document stopped showing it and the
 *   mirror file no longer names it) is removed, unless its bytes were
 *   changed here.
 *
 * Returns how many files it downloaded. A failed download is reported in
 * `lines` and tried again by the next pull.
 */
async function syncAssetFiles(
	root: string,
	client: PullClient,
	projectId: string,
	docs: Record<string, PullDocState>,
	prevDocs: Record<string, PullDocState>,
	assets: Record<string, DocAssets>,
	prevAssets: Record<string, DocAssets>,
	live: (id: string) => boolean,
	lines: string[],
): Promise<number> {
	const dirOf = (file: string, id: string) =>
		path.posix.join(path.posix.dirname(file), ASSETS_DIR, id);
	const drop = async (rel: string) => {
		const abs = await safePath(root, rel);
		await fs.rm(abs, { recursive: true, force: true });
		await pruneEmpty(root, path.dirname(abs));
	};
	for (const [id, old] of Object.entries(prevAssets)) {
		const was = prevDocs[id];
		if (!SAFE_ID.test(id) || !was || docs[id]?.orphan) continue;
		if (!live(id)) {
			await drop(dirOf(was.file, id));
			continue;
		}
		const prefix = `${ASSETS_DIR}/${id}/`;
		for (const [rel, asset] of Object.entries(old ?? {})) {
			if (assets[id]?.[rel] || !rel.startsWith(prefix)) continue;
			const name = rel.slice(prefix.length);
			if (!name || name.includes("/") || name.startsWith(".")) continue;
			const abs = await safePath(root, `${dirOf(was.file, id)}/${name}`);
			const data = await fs.readFile(abs).catch(() => null);
			if (!data || !asset?.sha256 || sha256(data) !== asset.sha256) continue;
			await fs.rm(abs, { force: true });
			await pruneEmpty(root, path.dirname(abs));
		}
	}
	let downloaded = 0;
	for (const [id, map] of Object.entries(assets)) {
		const entry = docs[id];
		if (!SAFE_ID.test(id) || !entry || entry.orphan) continue;
		const dir = dirOf(entry.file, id);
		const was = prevDocs[id];
		if (was && dirOf(was.file, id) !== dir) {
			const from = await safePath(root, dirOf(was.file, id));
			const to = await safePath(root, dir, { mkdir: true });
			if ((await exists(from)) && !(await exists(to))) {
				await fs.rename(from, to);
				await pruneEmpty(root, path.dirname(from));
			}
		}
		const prefix = `${ASSETS_DIR}/${id}/`;
		for (const [rel, asset] of Object.entries(map)) {
			const name = rel.startsWith(prefix) ? rel.slice(prefix.length) : "";
			if (!name || name.includes("/") || name.startsWith(".")) continue;
			const abs = await safePath(root, `${dir}/${name}`, { mkdir: true });
			if (asset.sha256 && (await exists(abs))) continue;
			const download = client.downloadDocFile?.bind(client);
			try {
				if (!download)
					throw new Error("this client cannot read document files");
				const file = await call(() => download(projectId, id, asset.file_id));
				await writeFileAtomic(abs, file.data);
				asset.sha256 = sha256(Buffer.from(file.data));
				downloaded++;
			} catch (err) {
				if (err instanceof UnreachableError) throw err;
				lines.push(
					`could not download ${entry.file}'s image ${name}: ${(err as Error).message}; pull again to fetch it`,
				);
			}
		}
	}
	return downloaded;
}

/** Drops what an entry says about a newer version waiting to be merged
 *  (Paca holds the version recorded again). Not `unmerged`: the version
 *  the file was edited from is not known, so Paca going back to the
 *  recorded version says nothing about the file; only the user settles it
 *  (deleting the file and pulling, or pull --force). Exported for tests. */
export function settled(d: PullDocState): void {
	delete d.remote_hash;
	if (!d.unmerged) delete d.remote_copy;
}

/** The first line of the file at `abs` that is a conflict marker pull's
 *  merge wrote (and not a line of the base copy); 0 if none. */
async function markerLine(
	root: string,
	id: string,
	abs: string,
): Promise<number> {
	const text = await readText(abs).catch(() => null);
	if (text === null) return 0;
	const base =
		(await readText(path.join(root, BASE_DIR, `${id}.md`)).catch(() => null)) ??
		"";
	return pullMarkerLine(text, base);
}

function stillMarked(file: string, line: number): string {
	return `conflict ${file}: the conflict markers from an earlier pull are still there (line ${line}); resolve them, then push`;
}

/**
 * What the file held when it was last written by pull or push: its base
 * copy when that is intact (its sha256 is the one recorded), else the
 * snapshot of the version recorded, rendered as pull renders it. Null when
 * neither is there.
 */
async function baseFor(
	root: string,
	client: PullClient,
	projectId: string,
	id: string,
	p: PullDocState,
): Promise<string | null> {
	const text = await readText(path.join(root, BASE_DIR, `${id}.md`)).catch(
		() => null,
	);
	if (text !== null && sha256(text) === p.file_sha256) return text;
	const hash = p.content_hash;
	if (!hash || !client.listSnapshots || !client.getSnapshot) return null;
	try {
		const page = await call(() =>
			(client.listSnapshots as NonNullable<PullClient["listSnapshots"]>)(
				projectId,
				id,
				{ contentHash: hash, pageSize: 100 },
			),
		);
		// A server that does not filter lists other versions: check the hash.
		const hit = page.items.find((s) => s.content_hash === hash);
		if (!hit) return null;
		const snap = await call(() =>
			(client.getSnapshot as NonNullable<PullClient["getSnapshot"]>)(
				projectId,
				id,
				hit.id,
			),
		);
		if (snap.content_hash !== undefined && snap.content_hash !== hash)
			return null;
		return blocknoteToMarkdown((snap.content ?? []) as any[]);
	} catch {
		return null;
	}
}

/**
 * `rel` resolved under `root`, checked before any write, rename or delete:
 * it must stay inside `root` by its text, the nearest existing folder above
 * it must really be inside `root` (no symlinked folder on the way), and it
 * must not itself be a symlink. `mkdir` creates the parent folders first.
 */
async function safePath(
	root: string,
	rel: string,
	opts: { mkdir?: boolean } = {},
): Promise<string> {
	const abs = path.resolve(root, rel);
	if (!isInside(root, abs))
		throw new Error(`refusing a path outside the mirror folder: ${rel}`);
	if (opts.mkdir) await fs.mkdir(path.dirname(abs), { recursive: true });
	let anc = path.dirname(abs);
	while (!(await exists(anc))) anc = path.dirname(anc);
	const real = await fs.realpath(anc);
	if (real !== root && !isInside(root, real))
		throw new Error(
			`refusing a path that leaves the mirror folder through a symlink: ${rel}`,
		);
	try {
		if ((await fs.lstat(abs)).isSymbolicLink())
			throw new Error(`refusing to write through a symlink: ${rel}`);
	} catch (err) {
		const code = (err as NodeJS.ErrnoException).code;
		if (code !== "ENOENT" && code !== "ENOTDIR") throw err;
	}
	return abs;
}

/**
 * Undoes this run's moves after a failure: files it created are removed
 * (server content, fetched again next time), then every moved file goes to
 * its temporary name, then from there to where it was. Two phases, so swaps
 * and rename cycles come back too. A file that cannot be put back stays
 * under its temporary name, and the next pull recovers it.
 *
 * `restoreState` (set when this run rewrote the state file) runs between
 * the phases, and only when every created file is gone and every moved
 * file reached its temporary name: the old state then never names a path
 * a file is not at. Otherwise, or when restoring fails, everything stays as
 * it is: the state still names the new paths, a file still under its
 * temporary name is put at its new name by the next pull, and a file that
 * could not leave its new name is already there.
 */
async function rollBack(
	root: string,
	journal: Moved[],
	created: string[],
	restoreState: (() => Promise<void>) | null,
): Promise<void> {
	let clean = true;
	for (const f of created)
		await fs.rm(f, { force: true }).catch(() => {
			clean = false;
		});
	const back = journal.filter((m) => m.cur !== m.orig);
	for (const m of back) {
		if (m.cur === m.tmp) continue;
		try {
			const from = m.cur;
			await fs.rename(from, m.tmp);
			m.cur = m.tmp;
			await pruneEmpty(root, path.dirname(from));
		} catch {
			clean = false; // Stays where it is.
		}
	}
	if (restoreState) {
		if (!clean) return;
		try {
			await restoreState();
		} catch {
			return;
		}
	}
	for (const m of back) {
		if (m.cur !== m.tmp) continue;
		try {
			if (await exists(m.orig)) continue;
			await fs.mkdir(path.dirname(m.orig), { recursive: true });
			await fs.rename(m.tmp, m.orig);
			m.cur = m.orig;
		} catch {
			// Left for recoverMoves on the next run.
		}
	}
}

/** Paca's version of a document mid-merge: `.paca-base/<id>.next.md`. */
const NEXT_SUFFIX = ".next.md";

/**
 * Finishes or drops merges an interrupted pull journalled
 * (`merge_pending`), deciding by what is on disk, in this order:
 *
 * 1. `.next.md` gone and the base copy is Paca's version recorded
 *    (`remote_sha`): the merged file and the base copy were written;
 *    the entry is finished for `remote_hash`, whatever the file holds now
 *    (an edit made since is a local edit on the new base).
 * 2. `.next.md` there and the file has the sha it had before the merge
 *    (`local_sha`): nothing was written; the merge runs again. This comes
 *    before any marker test, so marker-like lines of the user's own are
 *    never taken for a written merge.
 * 3. `.next.md` there and the file has the merged sha, or holds pull's
 *    conflict marker lines (not in Paca's version): written; `.next.md`
 *    becomes the base copy and the entry is finished.
 * 4. Otherwise (edited between the stop and now; or `.next.md` gone, or
 *    the base copy changed or gone, without rule 1 holding): which text
 *    the file was edited from cannot be told, so the entry becomes
 *    `unmerged` (the base is unknown: kept, with Paca's version next to
 *    it, until the user settles it), never merged again. A file still
 *    holding what it held before the merge (and not the merged text) is
 *    not touched: the merge runs again.
 *
 * Then any `.next.md` left over is removed.
 */
async function settleMerges(
	root: string,
	docs: Record<string, PullDocState>,
): Promise<void> {
	const baseDir = path.join(root, BASE_DIR);
	for (const [id, p] of Object.entries(docs)) {
		const mp = p.merge_pending;
		if (!mp) continue;
		const nextPath = path.join(baseDir, `${id}${NEXT_SUFFIX}`);
		const basePath = path.join(baseDir, `${id}.md`);
		const nextText = await readText(nextPath).catch(() => null);
		const baseText = await readText(basePath).catch(() => null);
		const filePath = path.resolve(root, p.file);
		const fileText = await readText(filePath).catch(() => null);
		const fileSha = await fileSha256(filePath).catch(() => null);
		let remote: string | null = null;
		/** Whether the file is known to hold nothing the merge wrote. */
		const untouched =
			fileSha === null ||
			(fileSha === mp.local_sha && mp.local_sha !== mp.merged_sha);
		if (nextText === null) {
			if (
				baseText !== null &&
				(mp.remote_sha !== undefined
					? sha256(baseText) === mp.remote_sha
					: sha256(baseText) !== p.file_sha256)
			)
				remote = baseText;
		} else if (fileSha !== null && fileSha === mp.local_sha) {
			remote = null;
		} else if (
			fileText !== null &&
			(fileSha === mp.merged_sha || pullMarkerLine(fileText, nextText) > 0)
		) {
			await moveFile(nextPath, basePath);
			remote = nextText;
		}
		const d: PullDocState = { ...p };
		delete d.merge_pending;
		// Not finished, and the file may hold what the merge wrote (edited
		// since, or Paca's version or the base copy gone or changed): the
		// version it was edited from is not known.
		if (
			remote === null &&
			!(nextText !== null && fileSha === mp.local_sha) &&
			!untouched
		)
			d.unmerged = true;
		if (remote !== null) {
			d.content_hash = mp.remote_hash;
			d.file_sha256 = sha256(remote);
			delete d.pending_sha256;
			settled(d);
			if (fileText !== null && pullMarkerLine(fileText, remote) > 0)
				d.conflict = true;
			else delete d.conflict;
		}
		docs[id] = d;
	}
	let names: string[] = [];
	try {
		names = await fs.readdir(baseDir);
	} catch {
		return;
	}
	for (const n of names)
		if (n.endsWith(NEXT_SUFFIX))
			await fs.rm(path.join(baseDir, n), { force: true });
}

/**
 * Settles what earlier interrupted pulls recorded as pending: a file that
 * holds one of those writes keeps only that hash (pull wrote it); any other
 * file (unchanged since `file_sha256`, edited locally, or missing) keeps
 * none, and an edited one becomes `unmerged` (see the invariant at the
 * top). So the list never grows past the hash on disk plus the one the next
 * write adds, however many pulls stop in a row, and a user edit is never
 * accepted as pull's write.
 */
async function settlePending(
	root: string,
	docs: Record<string, PullDocState>,
): Promise<void> {
	for (const [id, p] of Object.entries(docs)) {
		const raw = p.pending_sha256 as unknown;
		if (raw === undefined) continue;
		const list = (Array.isArray(raw) ? raw : [raw]).filter(
			(h): h is string => typeof h === "string",
		);
		const sha = await fileSha256(path.resolve(root, p.file));
		const keep = sha !== null && sha !== p.file_sha256 && list.includes(sha);
		docs[id] = { ...p };
		if (keep) docs[id].pending_sha256 = [sha];
		else delete docs[id].pending_sha256;
		// Edited since: it may have been edited from the write the stopped
		// pull made, so the version it was edited from is not known,
		// whatever Paca holds now.
		if (sha !== null && sha !== p.file_sha256 && !keep && !p.reserved)
			docs[id].unmerged = true;
	}
}

/**
 * Puts back files a crashed pull left mid-move (`.paca-tmp-move-<id>`) at
 * the path the state file still records, so the local-edit check applies
 * to them as before. One that cannot go back (unknown id, path taken) is
 * renamed to `recovered-<id>.md` and reported, never deleted.
 */
async function recoverMoves(
	root: string,
	docs: Record<string, PullDocState>,
	io: CliIO,
): Promise<void> {
	let entries: Dirent[];
	try {
		entries = await fs.readdir(root, { withFileTypes: true });
	} catch {
		return;
	}
	for (const e of entries) {
		if (!isMoveTmp(e.name) || !e.isFile()) continue;
		const id = e.name.slice(MOVE_TMP.length);
		const tmp = path.join(root, e.name);
		const p = SAFE_ID.test(id) ? docs[id] : undefined;
		if (p) {
			try {
				const target = await safePath(root, p.file, { mkdir: true });
				if (!(await exists(target))) {
					await fs.rename(tmp, target);
					io.err(`recovered ${p.file} from an interrupted pull`);
					continue;
				}
			} catch {
				// Its folder cannot be made (a file is in the way, say): fall
				// back to a name in the mirror root.
			}
		}
		const safeName = SAFE_ID.test(id) ? id : "file";
		let n = 0;
		let name = `recovered-${safeName}.md`;
		while (await exists(path.join(root, name)))
			name = `recovered-${safeName}-${++n}.md`;
		await fs.rename(tmp, path.join(root, name));
		io.err(`an interrupted pull left a file; it is now ${name}`);
	}
}

/** Removes temporary files of interrupted writes anywhere in the mirror
 *  (they hold server content that was never put in place). */
async function removeTempFiles(root: string): Promise<void> {
	const walk = async (abs: string) => {
		let entries: Dirent[];
		try {
			entries = await fs.readdir(abs, { withFileTypes: true });
		} catch {
			return;
		}
		for (const e of entries) {
			const p = path.join(abs, e.name);
			if (e.isDirectory()) await walk(p);
			else if (WRITE_TMP_RE.test(e.name)) await fs.rm(p, { force: true });
		}
	};
	await walk(root);
}

/** The first symlink inside the mirror folder (relative path), or null. */
async function findSymlink(root: string): Promise<string | null> {
	const walk = async (abs: string, rel: string): Promise<string | null> => {
		let entries: Dirent[];
		try {
			entries = await fs.readdir(abs, { withFileTypes: true });
		} catch {
			return null;
		}
		for (const e of entries) {
			const r = rel ? `${rel}/${e.name}` : e.name;
			if (e.isSymbolicLink()) return r;
			if (e.isDirectory()) {
				const found = await walk(path.join(abs, e.name), r);
				if (found) return found;
			}
		}
		return null;
	};
	return walk(root, "");
}

async function readText(file: string): Promise<string | null> {
	try {
		return await fs.readFile(file, "utf8");
	} catch (err) {
		if ((err as NodeJS.ErrnoException).code === "ENOENT") return null;
		throw err;
	}
}

async function exists(file: string): Promise<boolean> {
	try {
		await fs.lstat(file);
		return true;
	} catch {
		return false;
	}
}

/** Name keys of everything in the mirror folder that pull did not write:
 *  files (except `owned` ones) and folders. */
async function scanMirror(
	root: string,
	owned: Set<string>,
): Promise<{ files: Set<string>; dirs: Set<string> }> {
	const files = new Set<string>();
	const dirs = new Set<string>();
	const walk = async (abs: string, rel: string) => {
		let entries: Dirent[];
		try {
			entries = await fs.readdir(abs, { withFileTypes: true });
		} catch {
			return;
		}
		for (const e of entries) {
			const r = rel ? `${rel}/${e.name}` : e.name;
			if (
				!rel &&
				(e.name === BASE_DIR ||
					e.name === PULL_STATE_FILE ||
					e.name === LOCK_FILE ||
					isMoveTmp(e.name))
			)
				continue;
			if (WRITE_TMP_RE.test(e.name)) continue;
			if (e.isDirectory()) {
				dirs.add(nameKey(r));
				await walk(path.join(abs, e.name), r);
			} else if (!owned.has(nameKey(r))) {
				files.add(nameKey(r));
			}
		}
	};
	await walk(root, "");
	return { files, dirs };
}

/** Removes `from` and its parents while they are empty and inside `root`. */
async function pruneEmpty(root: string, from: string): Promise<void> {
	let cur = from;
	while (isInside(root, cur)) {
		try {
			await fs.rmdir(cur);
		} catch {
			return;
		}
		cur = path.dirname(cur);
	}
}

/** Whether a process with this id is running. */
function isRunning(pid: number): boolean {
	try {
		process.kill(pid, 0);
		return true;
	} catch (err) {
		return (err as NodeJS.ErrnoException).code === "EPERM";
	}
}

/**
 * Takes the mirror's lock file (created exclusively), holding this
 * process's id, start time and a token. A lock whose process is gone is
 * taken over and reported. Returns the token, or null when another pull
 * holds the lock (reported). A mirror push takes it too.
 */
export async function takeLock(
	root: string,
	label: string,
	io: CliIO,
): Promise<string | null> {
	const file = path.join(root, LOCK_FILE);
	const token = randomBytes(8).toString("hex");
	for (let attempt = 0; attempt < 2; attempt++) {
		try {
			await fs.writeFile(
				file,
				JSON.stringify({
					pid: process.pid,
					started: new Date().toISOString(),
					token,
				}),
				{ flag: "wx" },
			);
			return token;
		} catch (err) {
			if ((err as NodeJS.ErrnoException).code !== "EEXIST") throw err;
		}
		let held: { pid?: unknown; started?: unknown } = {};
		try {
			held = JSON.parse(await fs.readFile(file, "utf8"));
		} catch {
			// Being written right now, or unreadable: treat it as held.
		}
		const pid = typeof held.pid === "number" ? held.pid : null;
		if (pid === null) {
			// Empty or unreadable: a pull may be writing it right now, or one
			// crashed between creating and writing it. Stale once old enough.
			let age = 0;
			try {
				age = Date.now() - (await fs.stat(file)).mtimeMs;
			} catch {
				continue; // Gone meanwhile: try to take it again.
			}
			if (age < UNREADABLE_LOCK_STALE_MS) {
				io.err(
					`another pull is running in ${label}; if it is not, remove ${path.join(label, LOCK_FILE)}`,
				);
				return null;
			}
			io.err(
				`took over a stale lock in ${label}: the lock file is empty or unreadable and ${Math.round(age / 1000)}s old`,
			);
		} else if (isRunning(pid)) {
			io.err(
				`another pull is running in ${label} (process ${pid}, started ${String(held.started)}); if it is not, remove ${path.join(label, LOCK_FILE)}`,
			);
			return null;
		} else {
			io.err(
				`took over a stale lock in ${label} from process ${pid} (started ${String(held.started)}), which is no longer running`,
			);
		}
		await fs.rm(file, { force: true });
	}
	io.err(`another pull is running in ${label}`);
	return null;
}

/** Removes the lock file if it is still the one this pull took. */
export async function releaseLock(root: string, token: string): Promise<void> {
	const file = path.join(root, LOCK_FILE);
	try {
		const held = JSON.parse(await fs.readFile(file, "utf8"));
		if (held.token === token) await fs.rm(file, { force: true });
	} catch {
		// Already gone.
	}
}
