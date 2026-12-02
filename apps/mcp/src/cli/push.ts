import fs from "node:fs/promises";
import path from "node:path";
import {
	type PacaAPIDocClient,
	PacaAPIError,
	type PutByPathInput,
	type PutByPathResult,
} from "../api/doc-client.js";
import type { GitExec } from "../git/git-runner.js";
import type { DocAsset } from "../utils/doc-files.js";
import {
	blocknoteToMarkdown,
	formatFileSize,
	markdownToBlocknote,
} from "../utils/index.js";
import { unifiedDiff } from "./diff.js";
import {
	type LocalImage,
	LocalImageError,
	readLocalImages,
	uploadImages,
	withDocFileUris,
} from "./doc-images.js";
import { gitSource } from "./git-source.js";
import { pushMirrorFile } from "./push-mirror.js";
import {
	type CliIO,
	call,
	EXIT,
	findMirror,
	type PushState,
	readJSON,
	sha256,
	TOO_OLD,
	UnreachableError,
	writeFileAtomic,
	writeJSON,
} from "./state.js";

export interface PushOptions {
	projectId: string;
	/** The repository file to push. */
	file: string;
	/** The document path ("Folder/Title"); defaults to the recorded one, then
	 *  Plans/<name> (Specifications/<name> under a specs folder). */
	path?: string;
	note?: string;
	task?: string;
	lock: boolean;
	force: boolean;
	dryRun: boolean;
	/** Delete from Paca the images an earlier push uploaded and the file no
	 *  longer shows (they are kept otherwise). */
	pruneImages?: boolean;
	/** Client label sent with the write. */
	client: string;
	/** The Paca server URL; recorded so a push to another server does not
	 *  reuse this one's state. */
	server?: string;
}

export type PushClient = Pick<
	PacaAPIDocClient,
	| "putByPath"
	| "getByPath"
	| "batchGet"
	| "patchDocument"
	| "uploadDocFile"
	| "deleteDocFile"
>;

const NOTE_MAX = 500;

/** The document path a file is pushed to when nothing else says. */
export function defaultDocPath(relPath: string): string {
	const parts = relPath.split("/");
	const name = (parts.pop() as string).replace(/\.md$/i, "");
	return parts.includes("specs") ? `Specifications/${name}` : `Plans/${name}`;
}

/**
 * The key two document paths are compared by, the way the server resolves
 * them: split on "/", segments trimmed, empty ones dropped, compared without
 * case. JavaScript's toLowerCase and Postgres's LOWER differ for a few
 * non-ASCII characters; the document id check after a write covers those.
 */
export function docPathKey(docPath: string): string {
	return docPath
		.split("/")
		.map((s) => s.trim())
		.filter(Boolean)
		.join("/")
		.toLowerCase();
}

/**
 * Writes a repository file to its Paca document by path, or a file pull
 * wrote (in a mirror folder) to the document it came from, as an edit of
 * the blocks it changes (see pushMirrorFile). Returns the exit code: 0
 * written or unchanged, 1 error, 2 conflict. Throws UnreachableError when
 * the server cannot be reached (nothing is recorded then).
 */
export async function runPush(
	opts: PushOptions,
	client: PushClient,
	io: CliIO,
	deps: { cwd?: string; git?: GitExec } = {},
): Promise<number> {
	const cwd = deps.cwd ?? process.cwd();
	const abs = path.resolve(cwd, opts.file);
	let text: string;
	try {
		text = await fs.readFile(abs, "utf8");
	} catch (err) {
		io.err(`cannot read ${opts.file}: ${(err as Error).message}`);
		return EXIT.error;
	}
	// A file in a mirror folder is never pushed as a repository file.
	const mirror = await findMirror(abs);
	if (mirror) return pushMirrorFile(opts, client, io, mirror, abs, cwd);
	let src: Awaited<ReturnType<typeof gitSource>>;
	try {
		src = await gitSource(abs, cwd, deps.git);
	} catch (err) {
		io.err((err as Error).message);
		return EXIT.error;
	}
	const rel = src.relPath;
	const statePath = path.join(src.root, ".paca", "push.json");
	const server = opts.server ?? "";
	const baseFor = (file: string) =>
		path.join(
			src.root,
			".paca",
			"push-base",
			`${sha256(`${server}\n${opts.projectId}\n${file}`)}.md`,
		);
	const basePath = baseFor(rel);
	const state: PushState = (await readJSON<PushState>(statePath)) ?? {};
	// An entry recorded for another project or server says nothing here.
	const recorded = state[rel];
	const entry =
		recorded &&
		recorded.project === opts.projectId &&
		(recorded.server ?? "") === server
			? recorded
			: undefined;
	const fileSha = sha256(text);

	// The local image files the Markdown shows. Read before anything is
	// decided or sent: a missing one stops the push, and one whose bytes
	// changed is a change even when the Markdown is as it was pushed.
	let blocks: any[] | undefined;
	let images: LocalImage[] = [];
	if (text.includes("![")) {
		blocks = markdownToBlocknote(text);
		try {
			images = await readLocalImages(blocks, abs, text);
		} catch (err) {
			if (!(err instanceof LocalImageError)) throw err;
			io.err(`${opts.file}: ${err.message}`);
			return EXIT.error;
		}
	}
	const imageKey = (image: { abs: string }) =>
		path.relative(src.root, image.abs).split(path.sep).join("/");
	const keyByUrl = new Map(images.map((i) => [i.url, imageKey(i)]));
	const imagesAsPushed = images.every(
		(i) => entry?.images?.[imageKey(i)]?.sha256 === i.sha256,
	);
	// Asked to delete the images the file no longer shows, and it has some.
	const shownKeys = new Set(keyByUrl.values());
	const toPrune =
		opts.pruneImages === true &&
		Object.keys(entry?.images ?? {}).some((k) => !shownKeys.has(k));

	if (
		entry &&
		entry.file_sha256 === fileSha &&
		imagesAsPushed &&
		!toPrune &&
		!opts.force &&
		!opts.lock &&
		(!opts.path || docPathKey(opts.path) === docPathKey(entry.doc_path))
	) {
		io.out("unchanged");
		return EXIT.ok;
	}

	const docPath = opts.path || entry?.doc_path || defaultDocPath(rel);
	// Two files pushed to one document would overwrite each other. --force
	// overwrites the Paca copy; it does not make two files share a document.
	// The path is recorded as typed (messages show it as the user wrote it)
	// and compared by its key.
	const key = docPathKey(docPath);
	const sameTarget = (e: PushState[string]) =>
		e.project === opts.projectId && (e.server ?? "") === server;
	const owners = Object.entries(state)
		.filter(
			([file, e]) =>
				file !== rel && sameTarget(e) && docPathKey(e.doc_path) === key,
		)
		.map(([file]) => file)
		.sort();
	// Recorded files that are gone were moved (git mv): this file takes over
	// their entries, so If-Match still catches a change made in Paca. So does
	// a recorded name that is this same file (a move that changed only case,
	// on a case-insensitive file system). Any other file still there blocks.
	const gone = new Set<string>();
	for (const file of owners) {
		const other = path.join(src.root, file);
		if (!(await exists(other))) gone.add(file);
		else if (!(await sameFile(other, abs))) {
			io.err(
				`${docPath} is already pushed from ${file}; pass --path "Folder/Title" to push ${rel} to another document`,
			);
			return EXIT.error;
		}
	}
	// The first by name gives If-Match: if two entries claim the document, an
	// older ETag can only end in a conflict, never in an overwrite.
	const takeover: string | undefined = owners[0];
	if (takeover) {
		io.out(
			gone.has(takeover)
				? `${rel} takes over ${docPath} from ${takeover}, which no longer exists`
				: `${rel} takes over ${docPath} from ${takeover}, the same file under its old name`,
		);
		if (owners.length > 1)
			io.out(
				`  also drops the stale entries for ${owners.slice(1).join(", ")}`,
			);
	}
	const prior = takeover ? state[takeover] : entry;
	// Images are files of one document: the one this file was pushed to
	// before, when it is still the target. A first push has none yet.
	const sameDoc = !!prior?.doc_id && docPathKey(prior.doc_path) === key;
	let targetDocId = images.length && sameDoc ? prior?.doc_id : undefined;
	let known: Record<string, DocAsset> = sameDoc ? (prior?.images ?? {}) : {};
	const ifMatch =
		!opts.force && prior?.etag && docPathKey(prior.doc_path) === key
			? prior.etag
			: undefined;
	const note =
		opts.note ??
		(src.commit && src.lastSubject
			? src.lastSubject.slice(0, NOTE_MAX)
			: undefined);
	const input: PutByPathInput = {
		path: docPath,
		content: [],
		source: {
			repository: src.repository,
			path: rel,
			...(src.commit ? { commit: src.commit } : {}),
		},
	};
	if (opts.lock) input.lock = true;
	if (note) input.note = note;
	if (opts.client) input.client = opts.client.slice(0, 200);
	if (opts.task) input.task = opts.task;

	if (opts.dryRun) {
		io.out(`would push ${rel} to ${docPath} (nothing sent)`);
		io.out(
			`  source: ${src.repository} ${rel}${src.commit ? ` @ ${src.commit.slice(0, 12)}` : " (uncommitted)"}`,
		);
		io.out(`  If-Match: ${ifMatch ?? "none"}`);
		if (opts.lock) io.out("  lock: yes");
		if (note) io.out(`  note: ${note}`);
		if (opts.task) io.out(`  task: ${opts.task}`);
		for (const image of images) {
			const reused = known[imageKey(image)]?.sha256 === image.sha256;
			io.out(
				`  image ${imageKey(image)} (${formatFileSize(image.data.byteLength)}): ${reused ? "already uploaded, reused" : "would be uploaded"}`,
			);
		}
		return EXIT.ok;
	}

	const source = blocks ?? markdownToBlocknote(text);
	// The base copy is kept as the converter writes it, so the conflict diff
	// against the Paca copy (also converted) shows only real changes. With
	// images it is the form sent (docfile URIs), as the Paca copy has it.
	let canonical = "";
	/** The images of the document written, by key. */
	let records: Record<string, DocAsset> = {};
	let uploads = 0;
	let created = false;
	let changed = false;
	let match = ifMatch;
	let res: Extract<PutByPathResult, { status: "written" }> | undefined;
	// One write, unless the images have no document to go to yet (a first
	// push) or the write lands on another document than they were uploaded
	// to (the one recorded is gone, or --force made a new one): then the
	// document is written with a line of text for each image, the images
	// are uploaded to it, and it is written again with them.
	for (let round = 1; !res; round++) {
		if (images.length && targetDocId) {
			const docId = targetDocId;
			try {
				const up = await call(() =>
					uploadImages(client, opts.projectId, docId, images, known, imageKey),
				);
				records = up.records;
				uploads += up.uploaded.length;
			} catch (err) {
				if (err instanceof UnreachableError) throw err;
				if (round === 1 && err instanceof PacaAPIError && err.status === 404) {
					if (!opts.force) {
						io.err(
							`conflict: the document at ${docPath} is gone or was moved since the last push`,
						);
						io.err("use --force to create it again");
						return EXIT.conflict;
					}
					targetDocId = undefined;
					known = {};
					continue;
				}
				io.err(
					`${created || round > 1 ? `${docPath} was written without its images, which could not be uploaded` : "could not upload the images"}: ${(err as Error).message}`,
				);
				if (created || round > 1) io.err("push again to add them");
				return EXIT.error;
			}
			input.content = withDocFileUris(
				source,
				opts.projectId,
				docId,
				records,
				(url) => keyByUrl.get(url),
			);
		} else if (images.length) {
			input.content = withoutLocalImages(source, new Set(keyByUrl.keys()));
		} else {
			input.content = source;
		}
		canonical = blocknoteToMarkdown(input.content);

		let written: PutByPathResult | undefined;
		for (let attempt = 1; !written; attempt++) {
			try {
				written = await call(() =>
					client.putByPath(
						opts.projectId,
						input,
						match ? { ifMatch: match } : {},
					),
				);
			} catch (err) {
				if (!(err instanceof PacaAPIError)) throw err;
				if (err.code === "DOC_PATH_CHANGED" && attempt < 2) continue;
				return reportWriteError(err, {
					opts,
					client,
					io,
					docPath,
					rel,
					basePath: takeover ? baseFor(takeover) : basePath,
					text: canonical,
				});
			}
		}
		if (written.status === "unsupported") {
			io.err(TOO_OLD);
			return EXIT.error;
		}
		created ||= written.created;
		changed ||= written.changed;
		if (!images.length || written.doc.id === targetDocId) {
			res = written;
		} else if (round >= 3) {
			io.err(
				`the document at ${docPath} kept changing during the push; try again`,
			);
			return EXIT.error;
		} else {
			targetDocId = written.doc.id;
			known = {};
			match = written.etag ?? written.doc.content_hash ?? undefined;
		}
	}

	// The server matched a document another file records under a path that
	// compares differently here: do not record a second entry for it.
	const twin = Object.entries(state).find(
		([file, e]) =>
			file !== rel &&
			!owners.includes(file) &&
			sameTarget(e) &&
			e.doc_id === res.doc.id,
	);
	if (twin) {
		io.err(
			`${docPath} was written, but Paca resolved it to the document ${twin[0]} is pushed to (${twin[1].doc_path}); nothing was recorded. Push ${twin[0]} with --force to put its content back, and pass --path "Folder/Title" to push ${rel} to another document`,
		);
		return EXIT.error;
	}

	// Images uploaded before that the file no longer shows stay in Paca
	// (and recorded, so the same bytes are reused if it shows them again)
	// unless the push is told to delete them. Those of another document
	// than the one written (it is gone, or a new one was made) are dropped.
	if (res.doc.id !== prior?.doc_id) known = {};
	const stale = Object.keys(known).filter((k) => !(k in records));
	const kept: Record<string, DocAsset> = {};
	let pruned = 0;
	for (const k of stale) {
		if (!opts.pruneImages) {
			kept[k] = known[k];
			continue;
		}
		try {
			await call(() =>
				client.deleteDocFile(opts.projectId, res.doc.id, known[k].file_id),
			);
			pruned++;
		} catch (err) {
			if (err instanceof UnreachableError) throw err;
			kept[k] = known[k];
			io.err(`could not delete the image ${k}: ${(err as Error).message}`);
		}
	}
	const recordedImages = { ...kept, ...records };

	await writeFileAtomic(basePath, canonical);
	for (const file of owners) delete state[file];
	state[rel] = {
		project: opts.projectId,
		server,
		doc_path: docPath,
		doc_id: res.doc.id,
		file_sha256: fileSha,
		etag: res.etag ?? res.doc.content_hash,
		...(Object.keys(recordedImages).length ? { images: recordedImages } : {}),
	};
	await writeJSON(statePath, state);
	// Only once the entry has moved: until then a rerun takes over again and
	// needs the old base copy for its conflict diff. A copy left behind is
	// never read again.
	for (const file of owners)
		await fs.rm(baseFor(file), { force: true }).catch(() => {});

	if (
		created &&
		prior?.doc_id &&
		docPathKey(prior.doc_path) === key &&
		prior.doc_id !== res.doc.id
	)
		io.err(
			`warning: the document pushed before (${prior.doc_id}) is gone from ${prior.doc_path}; created a new one`,
		);
	if (!changed)
		io.out(
			opts.lock && res.doc.source_locked
				? `unchanged content; ${docPath} is locked`
				: "unchanged",
		);
	else io.out(`${created ? "created" : "updated"} ${docPath}`);
	if (images.length) {
		const reused = images.length - uploads;
		io.out(
			`  images: ${uploads} uploaded${reused ? `, ${reused} already in Paca` : ""}`,
		);
	}
	if (pruned)
		io.out(
			`  deleted ${pruned} image${pruned === 1 ? "" : "s"} ${rel} no longer shows`,
		);
	const left = Object.keys(kept);
	if (left.length)
		io.out(
			`  ${left.length} image${left.length === 1 ? "" : "s"} uploaded before ${left.length === 1 ? "is" : "are"} no longer in ${rel} and ${left.length === 1 ? "was" : "were"} left in Paca (${left.join(", ")}); --prune-images deletes them`,
		);
	return EXIT.ok;
}

/** `blocks` with each local image in `urls` replaced by a line of text
 *  naming it: what a document holds until its images are uploaded. */
function withoutLocalImages(blocks: any[], urls: Set<string>): any[] {
	return blocks.map((b) => {
		if (!b || typeof b !== "object") return b;
		if (b.type === "image" && urls.has(b.props?.url))
			return {
				type: "paragraph",
				content: [
					{
						type: "text",
						text: `[image: ${b.props.name || b.props.url}]`,
						styles: {},
					},
				],
			};
		return Array.isArray(b.children) && b.children.length
			? { ...b, children: withoutLocalImages(b.children, urls) }
			: b;
	});
}

async function reportWriteError(
	err: PacaAPIError,
	ctx: {
		opts: PushOptions;
		client: PushClient;
		io: CliIO;
		docPath: string;
		rel: string;
		basePath: string;
		text: string;
	},
): Promise<number> {
	const { opts, client, io, docPath } = ctx;
	if (err.status === 412) {
		const d = err.details;
		if (!d || Object.keys(d).length === 0) {
			io.err(
				`conflict: the document at ${docPath} is gone or was moved since the last push`,
			);
			io.err("use --force to create it again");
			return EXIT.conflict;
		}
		io.err("conflict: the Paca copy changed since the last push");
		io.err(
			`  written by ${d.updated_by || "someone"}${d.updated_at ? ` at ${d.updated_at}` : ""}`,
		);
		if (d.note) io.err(`  note: ${d.note}`);
		if (d.client) io.err(`  client: ${d.client}`);
		if (d.task) io.err(`  task: ${d.task}`);
		// Any failure here (even an unreachable server) still ends as a
		// conflict, just without the diff.
		const paca = await call(() =>
			client.getByPath(opts.projectId, docPath),
		).catch(() => null);
		if (paca?.status === "found") {
			const pacaText = blocknoteToMarkdown(paca.doc.content as any[] | null);
			let base: string | null = null;
			try {
				base = await fs.readFile(ctx.basePath, "utf8");
			} catch {
				// No copy of the last push kept here.
			}
			if (base === null)
				io.err(
					`  (the last pushed version is not kept here; showing ${ctx.rel} against the Paca copy)`,
				);
			const diff = unifiedDiff(
				base ?? ctx.text,
				pacaText,
				base === null ? ctx.rel : "last push",
				"Paca copy",
			);
			for (const line of diff.trimEnd().split("\n")) if (line) io.err(line);
		} else {
			io.err("  (could not read the Paca copy to show what changed)");
		}
		io.err(
			`merge that change into ${opts.file} and push again, or use --force to overwrite`,
		);
		return EXIT.conflict;
	}
	if (err.code === "DOC_PATH_CHANGED") {
		io.err(
			`the document path ${docPath} kept changing during the push; try again`,
		);
		return EXIT.error;
	}
	if (err.code === "DOC_LOCKED") {
		const cur = await call(() =>
			client.getByPath(opts.projectId, docPath),
		).catch(() => null);
		const s = cur?.status === "found" ? cur.doc.source : null;
		io.err(
			s
				? `${docPath} is a managed copy locked to ${s.repository} (${s.path}); push it from that repository, or unlock it in Paca`
				: `${docPath} is locked to another repository; unlock it in Paca to push from here`,
		);
		return EXIT.error;
	}
	if (err.code === "DOC_PATH_IS_FOLDER") {
		io.err(`${docPath} is a folder in Paca; pass --path "Folder/Title"`);
		return EXIT.error;
	}
	io.err(err.message);
	return EXIT.error;
}

async function exists(file: string): Promise<boolean> {
	try {
		await fs.lstat(file);
		return true;
	} catch {
		return false;
	}
}

/** Whether two paths name one file (their real paths are equal). */
async function sameFile(a: string, b: string): Promise<boolean> {
	try {
		return (await fs.realpath(a)) === (await fs.realpath(b));
	} catch {
		return false;
	}
}
