import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { CliError } from "./errors.js";
import { writeFileAtomic } from "./state.js";

/** The saved sign-ins, one API key for each server. */
export interface Config {
	version: 1;
	/** The origin that commands use when nothing else names one. */
	current?: string;
	hosts: Record<string, SavedHost>;
}
export interface SavedHost {
	api_key: string;
	/** ID of the project that commands use when nothing else names one. */
	project?: string;
}

export function configPath(
	env: NodeJS.ProcessEnv,
	platform: NodeJS.Platform = process.platform,
): string {
	const base =
		platform === "win32"
			? env.APPDATA || path.join(os.homedir(), "AppData", "Roaming")
			: env.XDG_CONFIG_HOME || path.join(os.homedir(), ".config");
	return path.join(base, "paca", "config.json");
}

export async function loadConfig(env: NodeJS.ProcessEnv): Promise<Config> {
	const file = configPath(env);
	let text: string;
	try {
		text = await fs.readFile(file, "utf8");
	} catch (err) {
		if ((err as NodeJS.ErrnoException).code === "ENOENT")
			return { version: 1, hosts: {} };
		throw err;
	}
	let config: Config | undefined;
	try {
		config = JSON.parse(text);
	} catch {
		// Reported below; the parser's message would quote the file, and the key.
	}
	const isValid =
		config?.version === 1 &&
		config.hosts instanceof Object &&
		Object.values(config.hosts).every(
			(host) => typeof host?.api_key === "string",
		);
	if (!config || !isValid)
		throw new CliError(
			`Cannot read ${file}: it is damaged or from a newer version of paca. Update paca, or delete the file and run: paca auth login`,
		);
	return config;
}

export async function saveConfig(
	env: NodeJS.ProcessEnv,
	config: Config,
): Promise<void> {
	const file = configPath(env);
	const dir = path.dirname(file);
	await fs.mkdir(dir, { recursive: true });
	await fs.chmod(dir, 0o700);
	// The file may be a link into a folder of dotfiles: write what it points to.
	await writeFileAtomic(
		await linkTarget(file),
		`${JSON.stringify(config, null, 2)}\n`,
		0o600,
	);
}

/** The file a path leads to, which need not exist yet. */
async function linkTarget(file: string): Promise<string> {
	try {
		return await fs.realpath(file);
	} catch {
		const link = await fs.readlink(file).catch(() => undefined);
		if (link === undefined) return file;
		return path.resolve(await fs.realpath(path.dirname(file)), link);
	}
}
