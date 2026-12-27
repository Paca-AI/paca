// Runs the real `paca` CLI (apps/cli) against the stack, as a person's terminal
// would. It is built from source once per worker (needs Go); PACA_CLI_BIN names
// a build to use instead. `paca doc edit` runs the MCP server from apps/mcp's
// build, or PACA_MCP_COMMAND.

import { type ChildProcess, execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { expect, type Page } from "@playwright/test";

const CLI_DIR = path.resolve(__dirname, "../../../cli");
// Every command the specs run, for tests/cli-coverage to count. Emptied by
// global-setup.ts at the start of a run.
export const RUNS_DIR = path.resolve(__dirname, "../../playwright/.cli-runs");
const MCP_ENTRY = path.resolve(__dirname, "../../../mcp/build/index.js");

let built: string | undefined;

export function buildPaca(): string {
	if (process.env.PACA_CLI_BIN) return process.env.PACA_CLI_BIN;
	if (!built) {
		const dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-e2e-bin-"));
		const out = path.join(dir, "paca");
		execFileSync("go", ["build", "-o", out, "./cmd/paca"], {
			cwd: CLI_DIR,
			stdio: "inherit",
		});
		built = out;
		process.once("exit", () =>
			fs.rmSync(dir, { recursive: true, force: true }),
		);
	}
	return built;
}

export interface CliRun {
	args: string[];
	code: number;
	/** For a printed table: whether each column had a value in some row. */
	columns?: Record<string, boolean>;
}

/** The rows of a table paca printed, or nothing for any other output. */
function parseTable(stdout: string): Record<string, string>[] | undefined {
	const [head = "", ...rows] = stdout.trimEnd().split("\n");
	if (!/^[A-Z]+( [A-Z]+)*( {2,}[A-Z]+( [A-Z]+)*)*$/.test(head)) return;
	const columns = [...head.matchAll(/[A-Z]+( [A-Z]+)*/g)];
	return rows.map((row) =>
		Object.fromEntries(
			columns.map((column, i) => [
				column[0],
				row.slice(column.index, columns[i + 1]?.index).trim(),
			]),
		),
	);
}

function filledColumns(stdout: string): CliRun["columns"] {
	const rows = parseTable(stdout);
	if (!rows?.length) return;
	return Object.fromEntries(
		Object.keys(rows[0]).map((column) => [
			column,
			rows.some((row) => row[column] !== "-" && row[column] !== ""),
		]),
	);
}

function record(run: CliRun): void {
	fs.mkdirSync(RUNS_DIR, { recursive: true });
	// One file per worker process, so that no two write to one at once.
	fs.appendFileSync(
		path.join(RUNS_DIR, `${process.pid}.jsonl`),
		`${JSON.stringify(run)}\n`,
	);
}

/** What the specs of this run have run so far. */
export function recordedRuns(): CliRun[] {
	if (!fs.existsSync(RUNS_DIR)) return [];
	return fs
		.readdirSync(RUNS_DIR)
		.flatMap((file) =>
			fs.readFileSync(path.join(RUNS_DIR, file), "utf8").trim().split("\n"),
		)
		.filter(Boolean)
		.map((line) => JSON.parse(line) as CliRun);
}

export interface CliResult {
	code: number;
	stdout: string;
	stderr: string;
}

/** One running `paca` command. */
export class PacaProcess {
	stdout = "";
	stderr = "";
	private code: number | undefined;
	private readonly exited: Promise<number>;

	constructor(
		private readonly child: ChildProcess,
		private readonly command: string,
	) {
		child.stdout?.on("data", (chunk) => {
			this.stdout += chunk;
		});
		child.stderr?.on("data", (chunk) => {
			this.stderr += chunk;
		});
		this.exited = new Promise((resolve, reject) => {
			child.once("error", reject);
			child.once("close", (code) => {
				this.code = code ?? 128;
				resolve(this.code);
			});
		});
	}

	get running(): boolean {
		return this.code === undefined;
	}

	private transcript(): string {
		return `${this.command}\n${this.stdout}${this.stderr}`;
	}

	/** Writes the command's standard input and closes it. */
	input(text: string): void {
		this.child.stdin?.end(text);
	}

	/** Waits until the command has printed something matching `pattern`. */
	async waitFor(pattern: RegExp, timeout = 30_000): Promise<RegExpMatchArray> {
		const deadline = Date.now() + timeout;
		for (;;) {
			const found = `${this.stdout}\n${this.stderr}`.match(pattern);
			if (found) return found;
			if (!this.running || Date.now() > deadline) {
				throw new Error(`no ${pattern} from: ${this.transcript()}`);
			}
			await new Promise((resolve) => setTimeout(resolve, 100));
		}
	}

	/** Waits for the command to end. */
	async result(timeout = 60_000): Promise<CliResult> {
		let timer: ReturnType<typeof setTimeout> | undefined;
		const late = new Promise<never>((_, reject) => {
			timer = setTimeout(() => {
				this.child.kill("SIGKILL");
				reject(new Error(`timed out: ${this.transcript()}`));
			}, timeout);
		});
		try {
			const code = await Promise.race([this.exited, late]);
			return { code, stdout: this.stdout, stderr: this.stderr };
		} finally {
			clearTimeout(timer);
		}
	}

	/** Interrupts the command, as Ctrl-C would. */
	async stop(): Promise<void> {
		if (!this.running) return;
		this.child.kill("SIGINT");
		const kill = setTimeout(() => this.child.kill("SIGKILL"), 5_000);
		await this.exited;
		clearTimeout(kill);
	}
}

/** One computer with `paca` on it: its own sign-ins and working directory. */
export class PacaCli {
	readonly home = fs.mkdtempSync(path.join(os.tmpdir(), "paca-e2e-home-"));
	private readonly processes: PacaProcess[] = [];

	/** `env` is added to every command. */
	constructor(readonly env: Record<string, string> = {}) {}

	get configFile(): string {
		return path.join(this.home, "config", "config.json");
	}

	start(args: string[], env: Record<string, string> = {}): PacaProcess {
		// Nothing the person running the tests has set for Paca may leak in.
		const inherited = Object.fromEntries(
			Object.entries(process.env).filter(([key]) => !key.startsWith("PACA_")),
		);
		const child = spawn(buildPaca(), args, {
			cwd: this.home,
			env: {
				...inherited,
				PACA_CONFIG_DIR: path.join(this.home, "config"),
				PACA_MCP_COMMAND: process.env.PACA_MCP_COMMAND ?? `node ${MCP_ENTRY}`,
				...this.env,
				...env,
			},
		});
		const running = new PacaProcess(child, `paca ${args.join(" ")}`);
		child.once("close", (code) =>
			record({
				args,
				code: code ?? 128,
				columns: filledColumns(running.stdout),
			}),
		);
		this.processes.push(running);
		return running;
	}

	/** Runs a command to its end, whatever its exit code. */
	async run(
		args: string[],
		options: { input?: string; env?: Record<string, string> } = {},
	): Promise<CliResult> {
		const running = this.start(args, options.env);
		running.input(options.input ?? "");
		return running.result();
	}

	/** Runs a command that must succeed. */
	async ok(...args: string[]): Promise<CliResult> {
		const result = await this.run(args);
		expect(result.code, `paca ${args.join(" ")}\n${result.stderr}`).toBe(0);
		return result;
	}

	/** Runs a command and reads the table it printed, a record per row. */
	async table(...args: string[]): Promise<Record<string, string>[]> {
		const { stdout } = await this.ok(...args);
		return parseTable(stdout) ?? [];
	}

	/** Runs a command that lists things and returns them. */
	async items<T = { id: string }>(...args: string[]): Promise<T[]> {
		// As a person sees it too, so that tests/cli-coverage checks its columns.
		await this.ok(...args);
		const answer = await this.json<T[] | Record<string, unknown>>(...args);
		// A list is bare, or the one array of the answer: {items}, {plugins}.
		return Array.isArray(answer)
			? answer
			: ((Object.values(answer).find(Array.isArray) as T[] | undefined) ?? []);
	}

	/** Runs a command the server must refuse, and returns what it said. */
	async refused(pattern: RegExp, ...args: string[]): Promise<CliResult> {
		const result = await this.run(args);
		expect(result.code, `paca ${args.join(" ")}\n${result.stdout}`).not.toBe(0);
		expect(result.stderr, `paca ${args.join(" ")}`).toMatch(pattern);
		return result;
	}

	/** Runs a command with --json and returns what the API sent. */
	async json<T>(...args: string[]): Promise<T> {
		const result = await this.ok(...args, "--json");
		return JSON.parse(result.stdout) as T;
	}

	async dispose(): Promise<void> {
		await Promise.all(this.processes.map((p) => p.stop()));
		fs.rmSync(this.home, { recursive: true, force: true });
	}
}

/**
 * Runs a sign-in command and answers its consent page in `page`, which is
 * signed in to the web app. The browser lands on the CLI's loopback server, as
 * a person's browser does. `onConsent` can check the page before the answer.
 */
export async function signInWithBrowser(
	cli: PacaCli,
	page: Page,
	args: string[],
	answer: "Approve" | "Deny" = "Approve",
	onConsent?: () => Promise<void>,
): Promise<CliResult> {
	const running = cli.start([...args, "--no-browser"]);
	const [, url] = await running.waitFor(
		/(https?:\/\/\S+\/oauth\/authorize\?\S+)\n/,
	);
	await page.goto(url);
	const button = page.getByRole("button", { name: answer, exact: true });
	await expect(button).toBeVisible();
	await onConsent?.();
	await button.click();
	await page.waitForURL((target) => target.hostname === "127.0.0.1");
	return running.result();
}
