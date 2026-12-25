import { PacaAPIClient } from "../api/client.js";
import { PacaAPIExtendedClient } from "../api/extended-client.js";
import { resolveProject } from "../resolve/project.js";
import { resolveTask } from "../resolve/task.js";
import type { PacaConfig, Project } from "../types/index.js";
import type { Context } from "./command.js";
import { type Config, configPath, loadConfig } from "./config.js";
import { CliError } from "./errors.js";
import { EXIT } from "./state.js";

/** Long enough for the slowest endpoints, short enough to notice a dead one. */
const REQUEST_TIMEOUT_MS = 120_000;

/** The server a command talks to and the key it uses there. */
export interface Session {
	origin: string;
	apiKey: string;
	/** Where the key came from, for `auth status`. */
	keySource: string;
	/** The default project saved for this server. */
	savedProject?: string;
}

/** `https://paca.example.com` out of any address on that server. */
export function parseOrigin(address: string): string {
	const url = URL.canParse(address) ? new URL(address) : undefined;
	if (url?.protocol !== "http:" && url?.protocol !== "https:")
		throw new CliError(
			`"${address}" is not a server address. Use one like https://paca.example.com.`,
		);
	return url.origin;
}

/** Checks a key before it goes into a header: fetch's own error for a bad
 *  header value would print the key. */
export function parseKey(raw: string): string {
	const key = raw.trim();
	if (!/^[\x21-\x7e]+$/.test(key))
		throw new CliError(
			"That is not an API key: a key is one word without spaces.",
			EXIT.notSignedIn,
		);
	return key;
}

/**
 * Picks the server and its key. The two always come as a pair from one source,
 * so that a key is never sent to a server it was not made for: PACA_API_KEY
 * goes only to PACA_API_URL, and a saved key only to the server it was saved
 * for.
 */
export async function resolveSession(
	env: NodeJS.ProcessEnv,
	urlFlag?: string,
): Promise<Session> {
	const envOrigin = env.PACA_API_URL && parseOrigin(env.PACA_API_URL);
	if (env.PACA_API_KEY && !envOrigin)
		throw new CliError(
			"PACA_API_KEY is set without PACA_API_URL. Set both, or unset PACA_API_KEY to use your saved sign-in.",
			EXIT.notSignedIn,
		);

	const config = await loadConfig(env);
	const origin = urlFlag ? parseOrigin(urlFlag) : envOrigin || config.current;
	if (!origin) throw noServer(config);

	const saved = savedHost(config, origin);
	const savedProject = saved?.project;
	if (env.PACA_API_KEY && origin === envOrigin)
		return {
			origin,
			apiKey: parseKey(env.PACA_API_KEY),
			keySource: "PACA_API_KEY",
			savedProject,
		};
	if (!saved)
		throw new CliError(
			`You are not signed in to ${origin}. Run: paca auth login --url ${origin}`,
			EXIT.notSignedIn,
		);
	return {
		origin,
		apiKey: parseKey(saved.api_key),
		keySource: configPath(env),
		savedProject,
	};
}

/** The error for when nothing says which server to use. */
export function noServer(config: Config): CliError {
	const saved = Object.keys(config.hosts);
	return new CliError(
		saved.length > 0
			? `No server is selected. You are signed in to ${saved.join(", ")}. Choose one: paca auth switch <url>`
			: "You are not signed in. Run: paca auth login (or set PACA_API_URL and PACA_API_KEY)",
		EXIT.notSignedIn,
	);
}

export function savedHost(config: Config, origin: string) {
	return Object.hasOwn(config.hosts, origin) ? config.hosts[origin] : undefined;
}

/** The API client settings for a session. */
export function apiConfig(
	session: Pick<Session, "origin" | "apiKey">,
): PacaConfig {
	return {
		apiKey: session.apiKey,
		baseURL: session.origin,
		refuseRedirects: true,
		timeoutMs: REQUEST_TIMEOUT_MS,
	};
}

/** Opens the API with the server and key that `values` and the environment
 *  select. */
export async function connect(ctx: Context, values: { url?: string }) {
	const session = await resolveSession(ctx.env, values.url);
	const config = apiConfig(session);
	return {
		session,
		client: new PacaAPIClient(config),
		extended: new PacaAPIExtendedClient(config),
	};
}

/** What names the project: -p, then PACA_PROJECT_ID, then the default saved for
 *  the server. */
export function projectRef(
	env: NodeJS.ProcessEnv,
	session: Pick<Session, "savedProject">,
	flag?: string,
): string | undefined {
	return flag ?? (env.PACA_PROJECT_ID || session.savedProject);
}

/** `connect`, plus the project. */
export async function openProject(
	ctx: Context,
	values: { url?: string; project?: string },
) {
	const clients = await connect(ctx, values);
	return { ...clients, project: await findProject(ctx, clients, values) };
}

/** `connect`, plus a task. A key like ABC-12 names it without a project, but it
 *  must be in the project that -p gives. */
export async function openTask(
	ctx: Context,
	values: { url?: string; project?: string },
	ref: string,
) {
	const clients = await connect(ctx, values);
	const given =
		values.project === undefined
			? undefined
			: await findProject(ctx, clients, values);
	const { task, key } = await resolveTask(
		clients.client,
		ref,
		async () => given ?? findProject(ctx, clients, values),
	);
	if (given && task.project_id !== given.id)
		throw new CliError(
			`${key} is not in the project ${given.name}. Leave out -p, or name the task's own project.`,
		);
	return { ...clients, task, key };
}

async function findProject(
	ctx: Context,
	{ session, client }: Awaited<ReturnType<typeof connect>>,
	values: { project?: string },
): Promise<Project> {
	const ref = projectRef(ctx.env, session, values.project);
	if (!ref)
		throw new CliError(
			"Name a project with -p, or save a default: paca project use <project>",
		);
	return resolveProject(client, ref);
}

/** The flag every command that talks to a server has. */
export const serverFlags = {
	url: {
		type: "string",
		value: "<url>",
		help: "Server to use, one you are signed in to",
	},
} as const;

export const projectFlags = {
	project: {
		type: "string",
		short: "p",
		value: "<project>",
		help: "Project prefix, name or ID",
	},
	...serverFlags,
} as const;

export const jsonFlag = {
	json: { type: "boolean", help: "Print JSON" },
} as const;
