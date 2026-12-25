/** The entry of `pull` and `push` only; the other commands start in main.ts. */

import { parseArgs } from "node:util";
import { PacaAPIClient } from "../api/client.js";
import { PacaAPIDocClient } from "../api/doc-client.js";
import { resolveProjectId } from "../resolve/project.js";
import { describeError } from "./errors.js";
import { stripControl } from "./output.js";
import { type PullClient, type PullOptions, runPull } from "./pull.js";
import { type PushClient, type PushOptions, runPush } from "./push.js";
import {
	apiConfig,
	parseKey,
	projectRef,
	resolveSession,
	type Session,
} from "./session.js";
import { type CliIO, EXIT } from "./state.js";

export const USAGE = `Usage:
  npx @paca-ai/paca-mcp                 start the MCP server (stdio)
  npx @paca-ai/paca-mcp pull [--project <project>] [--dir .paca/docs] [--force]
      [--images]
      Mirror the project's documents to Markdown files in --dir.
      A file edited here is merged with the changes made in Paca.
      --force replaces every mirror file with Paca's version, discarding
      edits made here (including files pull kept or left conflicted).
      --images downloads the images of the documents this pull writes to
      .paca-assets/<document id>/ next to each file, and names them by
      that path in the Markdown instead of their docfile:// URI.
  npx @paca-ai/paca-mcp push <file> [--path "Folder/Title"] [--project <project>]
      [--note "..."] [--task PACA-88] [--lock] [--force] [--dry-run]
      [--prune-images]
      Write a repository file to the document at --path (default
      Plans/<file name>, or Specifications/<name> under a specs folder).
      A file in a pull mirror is pushed back to the document it was
      pulled from, as an edit of only the blocks it changes (--path,
      --lock and --force do not apply; on a conflict, pull, then push).
      An image the file shows from a local path (![alt](png/a.png)) is
      uploaded to the document; the file itself is not changed. Images
      must be inside the current directory, the system temp folder or
      PACA_MCP_FILE_ROOTS. --prune-images deletes from Paca the images an
      earlier push uploaded and the file no longer shows.

Environment: PACA_API_KEY, PACA_API_URL (default http://localhost:8080),
PACA_PROJECT_ID (or --project; the project's prefix, name or ID), PACA_CLIENT
(client label sent with writes, default paca-cli). Without PACA_API_KEY they
use the sign-in saved by paca auth login and its default project.

Exit codes: 0 done or unchanged, 1 error, 2 conflict (the Paca copy changed;
pull merged with conflict markers or kept a file it could not merge; or push
refused a mirror file until a pull settles it), 3 server unreachable, 4 not
signed in.

Removing a mirrored file does not revoke copies already made of it.`;

export interface CliDeps {
	pull?: (opts: PullOptions, client: PullClient, io: CliIO) => Promise<number>;
	push?: (opts: PushOptions, client: PushClient, io: CliIO) => Promise<number>;
}

/** Runs `pull` or `push` (argv starts with the command) and returns the
 *  exit code. Never calls process.exit. */
export async function runCli(
	argv: string[],
	env: NodeJS.ProcessEnv,
	io: CliIO,
	deps: CliDeps = {},
): Promise<number> {
	const [command, ...rest] = argv;
	if (rest.includes("--help") || rest.includes("-h")) {
		io.out(USAGE);
		return EXIT.ok;
	}
	let parsed: ReturnType<typeof parse>;
	try {
		parsed = parse(command, rest);
	} catch (err) {
		io.err((err as Error).message);
		io.err(USAGE);
		return EXIT.error;
	}
	const { values, positionals } = parsed;

	try {
		const session = await signIn(env);
		const ref = projectRef(env, session, values.project);
		if (!ref?.trim()) {
			io.err("Set PACA_PROJECT_ID or pass --project <project>.");
			return EXIT.error;
		}
		const config = apiConfig(session);
		const projectId = await resolveProjectId(new PacaAPIClient(config), ref);
		const client = new PacaAPIDocClient(config);

		if (command === "pull") {
			if (positionals.length) {
				io.err(`pull takes no file: ${positionals.join(" ")}`);
				return EXIT.error;
			}
			return await (deps.pull ?? runPull)(
				{
					projectId,
					dir: values.dir || ".paca/docs",
					force: values.force === true,
					...(values.images === true ? { images: true } : {}),
				},
				client,
				io,
			);
		}
		if (command === "push") {
			const [file, ...extra] = positionals;
			if (!file) {
				io.err("push needs a file: push <file> [options]");
				return EXIT.error;
			}
			if (extra.length) {
				io.err(`push takes one file; also got: ${extra.join(" ")}`);
				return EXIT.error;
			}
			const opts: PushOptions = {
				projectId,
				file,
				lock: values.lock === true,
				force: values.force === true,
				dryRun: values["dry-run"] === true,
				client: env.PACA_CLIENT || "paca-cli",
				server: config.baseURL,
			};
			if (values.path) opts.path = values.path;
			if (values.note !== undefined) opts.note = values.note;
			if (values.task) opts.task = values.task;
			if (values["prune-images"] === true) opts.pruneImages = true;
			return await (deps.push ?? runPush)(opts, client, io);
		}
		io.err(`unknown command: ${command}`);
		io.err(USAGE);
		return EXIT.error;
	} catch (err) {
		const { message, exitCode } = describeError(err);
		io.err(stripControl(message));
		return exitCode;
	}
}

/** The server and key from the environment, as these commands always took
 *  them, or else the sign-in saved by `paca auth login`. */
async function signIn(
	env: NodeJS.ProcessEnv,
): Promise<Pick<Session, "origin" | "apiKey" | "savedProject">> {
	if (!env.PACA_API_KEY) return resolveSession(env);
	return {
		// Not parseOrigin: Paca may be served under a path.
		origin: (env.PACA_API_URL || "http://localhost:8080").replace(/\/+$/, ""),
		apiKey: parseKey(env.PACA_API_KEY),
	};
}

const COMMON = {
	project: { type: "string" },
	force: { type: "boolean" },
} as const;
const PUSH_ONLY = {
	path: { type: "string" },
	note: { type: "string" },
	task: { type: "string" },
	lock: { type: "boolean" },
	"dry-run": { type: "boolean" },
	"prune-images": { type: "boolean" },
} as const;

function parse(command: string | undefined, args: string[]) {
	const { values, positionals } = parseArgs({
		args,
		allowPositionals: true,
		strict: true,
		options:
			command === "push"
				? { ...COMMON, ...PUSH_ONLY }
				: { ...COMMON, dir: { type: "string" }, images: { type: "boolean" } },
	});
	return {
		values: values as {
			project?: string;
			force?: boolean;
			dir?: string;
			path?: string;
			note?: string;
			task?: string;
			lock?: boolean;
			"dry-run"?: boolean;
			images?: boolean;
			"prune-images"?: boolean;
		},
		positionals,
	};
}
