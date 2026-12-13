import { promises as fs } from "node:fs";
import os from "node:os";
import path from "node:path";

/** Folders the tools may read from and write to: the server's working
 *  directory, the system temp folder, and any in PACA_MCP_FILE_ROOTS
 *  (path-delimiter separated). Keeps a prompt-injected agent from pushing
 *  e.g. ~/.ssh files into a document or mirroring into arbitrary folders. */
function allowedRoots(): string[] {
	const extra = (process.env.PACA_MCP_FILE_ROOTS ?? "")
		.split(path.delimiter)
		.filter(Boolean);
	// "/tmp" is the folder the tool help and skills name; on macOS and Windows
	// it is not os.tmpdir(), so admit it where it exists.
	const posixTmp = process.platform === "win32" ? [] : ["/tmp"];
	return [process.cwd(), os.tmpdir(), ...posixTmp, ...extra].map((r) =>
		path.resolve(r),
	);
}

/** Whether `rel`, a path.relative() result, stays inside its base: it is
 *  not absolute and does not climb out through a ".." segment. A name that
 *  only starts with two dots ("..notes.md") is inside. */
export function isInsideRelative(rel: string): boolean {
	return (
		!path.isAbsolute(rel) && rel !== ".." && !rel.startsWith(`..${path.sep}`)
	);
}

/** realpath of the nearest existing ancestor, plus the not-yet-created rest. */
export async function realish(abs: string): Promise<string> {
	const rest: string[] = [];
	let cur = abs;
	for (;;) {
		try {
			return path.join(await fs.realpath(cur), ...rest);
		} catch {
			const parent = path.dirname(cur);
			if (parent === cur) return abs;
			rest.unshift(path.basename(cur));
			cur = parent;
		}
	}
}

/** Throws unless `target` (resolved against the cwd, symlinks followed) is
 *  inside an allowed root. */
export async function assertAllowedPath(
	target: string,
	what: string,
): Promise<void> {
	const real = await realish(path.resolve(target));
	for (const root of allowedRoots()) {
		const r = await realish(root);
		const rel = path.relative(r, real);
		if (isInsideRelative(rel)) return;
	}
	throw new Error(
		`${what} "${target}" is outside the folders the Paca MCP server may use (its working directory, the system temp folder ${os.tmpdir()}, /tmp, or PACA_MCP_FILE_ROOTS).`,
	);
}
