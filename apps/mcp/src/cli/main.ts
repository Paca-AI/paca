import {
	type CommandTable,
	type Context,
	isCommand,
	runCommand,
} from "./command.js";
import { api } from "./commands/api.js";
import { auth } from "./commands/auth.js";
import { lists } from "./commands/lists.js";
import { project } from "./commands/project.js";
import { task } from "./commands/task.js";
import { CliError, describeError } from "./errors.js";
import {
	commandHelp,
	groupHelp,
	OTHER_COMMAND_NAMES,
	rootHelp,
	SERVER_HELP,
} from "./help.js";
import { print, printError } from "./output.js";
import { EXIT } from "./state.js";
import { suggest } from "./suggest.js";

const COMMANDS: CommandTable = { task, project, ...lists, api, auth };

/** Runs one `paca` command and returns its exit code. */
export async function runPaca(
	argv: string[],
	ctx: Context,
	table: CommandTable = COMMANDS,
): Promise<number> {
	try {
		await run(argv, ctx, table);
		return EXIT.ok;
	} catch (err) {
		const { message, exitCode } = describeError(err);
		printError(ctx, message);
		return exitCode;
	}
}

async function run(argv: string[], ctx: Context, table: CommandTable) {
	const help = argv.includes("--help") || argv.includes("-h");
	const [first, second, ...rest] = argv;
	if (first === undefined || (help && first.startsWith("-")))
		return print(ctx, rootHelp(table));
	if (first.startsWith("-"))
		throw new CliError(`Unknown option ${first}. See: paca --help`);
	if (help && Object.hasOwn(SERVER_HELP, first))
		return print(ctx, SERVER_HELP[first]);

	const entry = Object.hasOwn(table, first) ? table[first] : undefined;
	if (!entry)
		throw unknownCommand(
			first,
			"paca --help",
			suggest(first, [...Object.keys(table), ...OTHER_COMMAND_NAMES]),
			' To start the MCP server, use "paca mcp".',
		);
	if (isCommand(entry))
		return help
			? print(ctx, commandHelp(first, entry))
			: runCommand(first, entry, ctx, argv.slice(1));
	if (second === undefined || second.startsWith("-"))
		return print(ctx, groupHelp(first, entry));

	const name = `${first} ${second}`;
	if (!Object.hasOwn(entry, second)) {
		const close = suggest(second, Object.keys(entry));
		throw unknownCommand(
			name,
			`paca ${first} --help`,
			close && `${first} ${close}`,
		);
	}
	const command = entry[second];
	if (help) return print(ctx, commandHelp(name, command));
	await runCommand(name, command, ctx, rest);
}

function unknownCommand(
	name: string,
	helpCommand: string,
	close: string | undefined,
	more = "",
): CliError {
	const hint = close ? ` Did you mean "paca ${close}"?` : "";
	return new CliError(
		`Unknown command "paca ${name}".${hint} See: ${helpCommand}.${more}`,
	);
}
