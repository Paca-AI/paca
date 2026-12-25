import { parseArgs } from "node:util";
import { CliError } from "./errors.js";

export interface Flag {
	type: "string" | "boolean";
	short?: string;
	multiple?: true;
	/** What the help shows after a string flag, such as "<name>". */
	value?: string;
	/** An empty value means something, such as "clear this field". */
	allowEmpty?: true;
	help: string;
}
export type Flags = Record<string, Flag>;

/** The parsed values of a set of flags. */
export type Values<F extends Flags> = {
	[K in keyof F]?: F[K] extends { type: "boolean" }
		? boolean
		: F[K] extends { multiple: true }
			? string[]
			: string;
};

interface OutputStream {
	write(chunk: string | Uint8Array): unknown;
	isTTY?: boolean;
	columns?: number;
}

/** What a command may touch of the process it runs in; `process` fits it. */
export interface Context {
	env: NodeJS.ProcessEnv;
	stdin: NodeJS.ReadStream;
	stdout: OutputStream;
	stderr: OutputStream;
}

export interface CommandSpec<F extends Flags> {
	summary: string;
	/** Positional arguments: "<task>" is required, "[project]" optional. */
	args?: string[];
	flags: F;
	/** Shown at the end of the help. */
	notes?: string;
	examples?: string[];
	run(ctx: Context, values: Values<F>, args: string[]): Promise<void>;
}
export type Command = CommandSpec<Flags>;

/** Checks `spec` against its own flags, then forgets their exact types so
 *  that commands fit in one table. */
export function defineCommand<const F extends Flags>(
	spec: CommandSpec<F>,
): Command {
	return spec as unknown as Command;
}

type CommandGroup = Record<string, Command>;

/** Commands by name: `{ task: { list, view }, api }`. */
export type CommandTable = Record<string, Command | CommandGroup>;

export function isCommand(entry: Command | CommandGroup): entry is Command {
	return typeof entry.run === "function";
}

/** Parses and checks what follows the command's name, then runs it. */
export async function runCommand(
	name: string,
	command: Command,
	ctx: Context,
	argv: string[],
): Promise<void> {
	const seeHelp = `See: paca ${name} --help`;
	let parsed: {
		values: Record<string, string | boolean | (string | boolean)[] | undefined>;
		positionals: string[];
	};
	try {
		parsed = parseArgs({
			args: argv,
			options: command.flags,
			allowPositionals: true,
		});
	} catch (err) {
		// Only the first sentence: the rest explains Node's own escape syntax.
		const [reason] = (err as Error).message.split(/\.\s/);
		throw new CliError(`${reason.replace(/\.$/, "")}. ${seeHelp}`);
	}
	const { values, positionals } = parsed;
	const expected = command.args ?? [];
	const missing = expected[positionals.length];
	if (missing?.startsWith("<"))
		throw new CliError(`paca ${name} needs ${missing}. ${seeHelp}`);
	if (positionals.length > expected.length)
		throw new CliError(
			`Unexpected argument "${positionals[expected.length]}". ${seeHelp}`,
		);
	// An empty value is most likely an unset variable in a script. Taken as "not
	// given" it would, for one, list every task instead of a few.
	const isBlank = (value: unknown) =>
		typeof value === "string" && value.trim() === "";
	for (const [flag, value] of Object.entries(values))
		if (!command.flags[flag].allowEmpty && [value].flat().some(isBlank))
			throw new CliError(`--${flag} cannot be empty. ${seeHelp}`);
	const blank = positionals.findIndex(isBlank);
	if (blank >= 0)
		throw new CliError(`${expected[blank]} cannot be empty. ${seeHelp}`);
	await command.run(ctx, values as Values<Flags>, positionals);
}
