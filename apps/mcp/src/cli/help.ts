import {
	type Command,
	type CommandTable,
	type Flag,
	isCommand,
} from "./command.js";

/** Commands that index.ts starts itself; listed here for the help only. */
const OTHER_COMMANDS: Record<string, string> = {
	pull: "Mirror a project's documents to Markdown files",
	push: "Write a Markdown file to a document",
	mcp: "Start the MCP server on stdin and stdout",
	"serve-http": "Start the MCP server over HTTP (experimental)",
};
export const OTHER_COMMAND_NAMES = Object.keys(OTHER_COMMANDS);

/** The help of the commands that start a server. */
export const SERVER_HELP: Record<string, string> = {
	mcp: `Usage: paca mcp

Starts the MCP server on stdin and stdout. It reads PACA_API_KEY and
PACA_API_URL from the environment, never the sign-in saved by paca auth login.`,
	"serve-http": `Usage: paca serve-http

Serves the MCP tools over HTTP at /mcp, where each caller sends their own API
key. It reads PACA_API_URL, PACA_MCP_HTTP_HOST (default 127.0.0.1) and
PACA_MCP_HTTP_PORT (default 3100) from the environment. Experimental.`,
};

/** Lines up two columns, indented by two spaces. */
function columns(rows: [string, string][]): string {
	const width = Math.max(...rows.map(([left]) => left.length));
	return rows
		.map(([left, right]) => `  ${left.padEnd(width)}  ${right}`)
		.join("\n");
}

function flagRow([name, flag]: [string, Flag]): [string, string] {
	const short = flag.short ? `-${flag.short}, ` : "    ";
	const value = flag.type === "string" ? ` ${flag.value ?? "<value>"}` : "";
	return [
		`${short}--${name}${value}`,
		flag.help + (flag.multiple ? " (repeatable)" : ""),
	];
}

function commandRows([name, entry]: [string, CommandTable[string]]): [
	string,
	string,
][] {
	if (isCommand(entry)) return [[name, entry.summary]];
	return Object.entries(entry).map(([sub, command]) => [
		`${name} ${sub}`,
		command.summary,
	]);
}

export function rootHelp(table: CommandTable): string {
	const rows = Object.entries(table).flatMap(commandRows);
	return `Work with Paca from the command line.

Usage: paca <command> [options]

Commands:
${columns([...rows, ...Object.entries(OTHER_COMMANDS)])}

Options:
  -h, --help     Show help for paca or a command
  -v, --version  Show the version

Exit codes: 0 done, 1 error, 2 conflict with someone else's change, 3 server
unreachable, 4 not signed in.

Started without a command by a program instead of from a terminal, paca is
the MCP server.`;
}

export function groupHelp(
	name: string,
	group: Record<string, Command>,
): string {
	return `Usage: paca ${name} <command> [options]

Commands:
${columns(commandRows([name, group]))}

See: paca ${name} <command> --help`;
}

export function commandHelp(name: string, command: Command): string {
	const args = (command.args ?? []).map((arg) => ` ${arg}`).join("");
	const sections = [
		command.summary,
		`Usage: paca ${name}${args} [options]`,
		`Options:\n${columns([
			...Object.entries(command.flags).map(flagRow),
			["-h, --help", "Show this help"],
		])}`,
	];
	if (command.examples)
		sections.push(
			`Examples:\n${command.examples.map((line) => `  ${line}`).join("\n")}`,
		);
	if (command.notes) sections.push(command.notes);
	return sections.join("\n\n");
}
