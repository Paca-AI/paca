import { Readable } from "node:stream";
import type { CommandTable, Context } from "../../cli/command.js";
import { runPaca } from "../../cli/main.js";

export interface RunOptions {
	env?: NodeJS.ProcessEnv;
	/** What arrives on stdin. */
	input?: string | Uint8Array;
	/** Stdout is a terminal. */
	terminal?: boolean;
	columns?: number;
	table?: CommandTable;
}

/** Runs a command in this process and returns what it printed. */
export async function runCommandLine(argv: string[], opts: RunOptions = {}) {
	const out: (string | Uint8Array)[] = [];
	const err: string[] = [];
	const stdin = Readable.from(opts.input === undefined ? [] : [opts.input]);
	const ctx: Context = {
		env: opts.env ?? {},
		stdin: Object.assign(stdin, { isTTY: false }) as never,
		stdout: {
			write: (chunk) => out.push(chunk),
			isTTY: opts.terminal ?? false,
			columns: opts.columns,
		},
		stderr: { write: (chunk) => err.push(String(chunk)) },
	};
	const code = await runPaca(argv, ctx, opts.table);
	return {
		code,
		out: Buffer.concat(out.map((chunk) => Buffer.from(chunk))).toString(),
		err: err.join(""),
	};
}
