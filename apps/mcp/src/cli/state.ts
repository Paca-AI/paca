import { createHash, randomBytes } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { isInsideRelative } from "../utils/allowed-paths.js";
import type { DocAsset, DocAssets } from "../utils/doc-files.js";

/** Output for a command: one line at a time. */
export interface CliIO {
	out(line: string): void;
	err(line: string): void;
}

/** Exit codes shared by every command. */
export const EXIT = {
	ok: 0,
	error: 1,
	conflict: 2,
	unreachable: 3,
	/** No API key, or one the server refused (401). Never a 403. */
	notSignedIn: 4,
} as const;

export const TOO_OLD = "this Paca server is too old for pull/push";

/** Thrown when the Paca server cannot be reached (exit 3). */
export class UnreachableError extends Error {
	constructor(cause: unknown) {
		super(`cannot reach the Paca server: ${reason(cause)}`);
		this.name = "UnreachableError";
	}
}

function reason(err: unknown): string {
	if (!(err instanceof Error)) return String(err);
	if (err.cause instanceof Error) return reason(err.cause);
	// A host with several addresses fails with an AggregateError: a code only.
	return err.message || String((err as NodeJS.ErrnoException).code);
}

/** Runs one API call; a network failure (fetch could not connect) becomes
 *  an UnreachableError. Error answers and other errors pass through. */
export async function call<T>(fn: () => Promise<T>): Promise<T> {
	try {
		return await fn();
	} catch (err) {
		if (err instanceof TypeError && /fetch failed/i.test(err.message))
			throw new UnreachableError(err);
		throw err;
	}
}

export function sha256(text: string | Buffer): string {
	return createHash("sha256").update(text).digest("hex");
}

/** The sha256 of a file, or null when there is none. */
export async function fileSha256(file: string): Promise<string | null> {
	try {
		return sha256(await fs.readFile(file));
	} catch (err) {
		// ENOTDIR: a folder on the way is now a file, so there is no file.
		const code = (err as NodeJS.ErrnoException).code;
		if (code === "ENOENT" || code === "ENOTDIR") return null;
		throw err;
	}
}

/** Temporary file of an atomic write: this prefix and 16 hex digits. */
export const WRITE_TMP_PREFIX = ".paca-tmp-w-";
export const WRITE_TMP_RE = /^\.paca-tmp-w-[0-9a-f]{16}$/;

/** Writes a file through a temporary file in the same folder and a rename,
 *  so a reader never sees half of it. */
export async function writeFileAtomic(
	file: string,
	data: string | Uint8Array,
	mode = 0o666,
): Promise<void> {
	await fs.mkdir(path.dirname(file), { recursive: true });
	const tmp = path.join(
		path.dirname(file),
		`${WRITE_TMP_PREFIX}${randomBytes(8).toString("hex")}`,
	);
	try {
		await fs.writeFile(tmp, data, { mode });
		await fs.rename(tmp, file);
	} catch (err) {
		await fs.rm(tmp, { force: true });
		throw err;
	}
}

/** Removes Paca's version written next to a mirror file (`remote_copy`),
 *  unless it was edited since. */
export async function removeRemoteCopy(
	root: string,
	copy: { file: string; sha256: string; previous?: string } | undefined,
): Promise<void> {
	if (!copy || typeof copy.file !== "string") return;
	const abs = path.resolve(root, copy.file);
	const rel = path.relative(root, abs);
	if (!isInsideRelative(rel)) return;
	try {
		if ((await fs.lstat(abs)).isSymbolicLink()) return;
	} catch {
		return;
	}
	const sha = await fileSha256(abs);
	if (sha !== null && (sha === copy.sha256 || sha === copy.previous))
		await fs.rm(abs, { force: true });
}

/** Renames a file (its own function, so tests can stop a run at it). */
export async function moveFile(from: string, to: string): Promise<void> {
	await fs.rename(from, to);
}

/** Reads a JSON file, or returns null when it does not exist. */
export async function readJSON<T>(file: string): Promise<T | null> {
	let text: string;
	try {
		text = await fs.readFile(file, "utf8");
	} catch (err) {
		if ((err as NodeJS.ErrnoException).code === "ENOENT") return null;
		throw err;
	}
	return JSON.parse(text) as T;
}

export async function writeJSON(file: string, value: unknown): Promise<void> {
	await writeFileAtomic(file, `${JSON.stringify(value, null, 2)}\n`);
}

// ==================== pull state ====================

export interface PullDocState {
	/** Mirror file, relative to the mirror folder, "/" separated. */
	file: string;
	title: string;
	folder_id: string | null;
	/** Server content hash of what the file and base copy hold. */
	content_hash: string | null;
	/** Set when the server has newer content that was not written (the file
	 *  was edited locally); the next pull fetches it again. */
	remote_hash?: string | null;
	/** sha256 of the file as pull wrote it. */
	file_sha256: string;
	/** The document is a managed copy of a repository file. */
	managed?: true;
	/** The document is gone (deleted or no longer readable) but its file
	 *  was edited locally, so it was kept; reported on every pull until the
	 *  file is removed or `--force` removes it. */
	orphan?: true;
	/** sha256 of Markdown pulls that stopped part way wrote, or were about
	 *  to write, to `file`: a file with one of these hashes came from pull,
	 *  not a local edit. Only hashes of Markdown the server sent. Says
	 *  nothing about what the file holds; at most two (the one on disk and
	 *  the one being written), see `settlePending`. */
	pending_sha256?: string[];
	/** The version the file was edited from is not known: an interrupted
	 *  pull had written into it, or no copy of the version it was pulled at
	 *  is left. Pull keeps it, with Paca's version next to it, and push
	 *  refuses it, until the user deletes the file and pulls or runs
	 *  `pull --force`. Paca going back to `content_hash` does not clear it. */
	unmerged?: true;
	/** A merge in progress (its journal): Paca's version is written to
	 *  `.paca-base/<id>.next.md` and this is recorded before the merged
	 *  file is written; the next pull finishes or drops it (see pull's
	 *  `settleMerges`). `merged_sha` is the sha256 of the text the file is
	 *  about to get. */
	merge_pending?: {
		remote_hash: string | null;
		merged_sha: string;
		/** sha256 of the file before the merge. */
		local_sha?: string | null;
		/** sha256 of Paca's version (what `.next.md` holds). */
		remote_sha?: string;
	};
	/** Paca's version, written next to the file when the two could not be
	 *  merged (the version the file was pulled at is gone), and its sha256.
	 *  Removed, unless it was edited, once the entry no longer needs it. */
	remote_copy?: {
		file: string;
		sha256: string;
		/** What the copy held before a pull that stopped was replacing it. */
		previous?: string;
	};
	/** The last merge wrote conflict markers into the file. Pull reports
	 *  the file as conflicted while it still has them, and never merges it
	 *  again; cleared by a push, or by a pull that finds none left. */
	conflict?: true;
	/** The name was taken by a pull that stopped before it recorded this
	 *  document's content: a file there came from that pull (the name was
	 *  free when it was taken), so the next pull overwrites it. The content
	 *  fields say nothing then. */
	reserved?: true;
}

export interface PullState {
	project: string;
	cursor: string;
	folders: Record<string, { parent_id: string | null; name: string }>;
	/** The mirror directory of each folder, so a folder keeps its name when
	 *  another one with the same name key appears. */
	dirs?: Record<string, string>;
	docs: Record<string, PullDocState>;
	/** Folders (mirror-relative) a pull was moving files out of when it
	 *  stopped: the next pull removes the ones left empty. */
	vacating?: string[];
	/** By document id: the images its mirror file names by a local path
	 *  (a file pull downloaded next to it, or one push uploaded from it)
	 *  instead of their `docfile://` URI. */
	assets?: Record<string, DocAssets>;
}

export const PULL_STATE_FILE = ".paca-sync.json";
export const BASE_DIR = ".paca-base";

/**
 * The mirror folder `file` is in: the nearest folder above it with a pull
 * state file, looked for up to the top of the git repository it is in (or
 * of the file system). Returns the folder's real path and the file's path
 * in it ("/" separated), or null.
 */
export async function findMirror(
	file: string,
): Promise<{ root: string; rel: string } | null> {
	const real = await fs.realpath(file);
	const has = async (p: string) => {
		try {
			await fs.lstat(p);
			return true;
		} catch {
			return false;
		}
	};
	for (let dir = path.dirname(real); ; dir = path.dirname(dir)) {
		if (await has(path.join(dir, PULL_STATE_FILE)))
			return {
				root: dir,
				rel: path.relative(dir, real).split(path.sep).join("/"),
			};
		if ((await has(path.join(dir, ".git"))) || path.dirname(dir) === dir)
			return null;
	}
}

// ==================== push state ====================

export interface PushFileState {
	/** Project and server the entry was recorded for; an entry for another
	 *  one is ignored. */
	project: string;
	server: string;
	doc_path: string;
	doc_id?: string;
	file_sha256: string;
	etag?: string;
	/** The local images uploaded to `doc_id`, by their path in the
	 *  repository ("/" separated). The same bytes are not uploaded again. */
	images?: Record<string, DocAsset>;
}

/** Keyed by the repository-relative file path. */
export type PushState = Record<string, PushFileState>;
