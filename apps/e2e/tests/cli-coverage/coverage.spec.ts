// Counts the commands tests/cli ran against the commands `paca` has, so that a
// new command cannot arrive without a spec. It runs after all of them:
//
//	bunx playwright test --project=cli-coverage
//
// Running a command is not enough: it has to succeed, unless it is listed
// below with why this stack cannot make it. The specs check what it says then.
// And a column a list prints has to hold something somewhere: a name the API
// does not use shows as "-" on every row.

import { execFileSync } from "node:child_process";
import { expect, test } from "@playwright/test";
import { buildPaca, recordedRuns } from "../helpers/paca-cli";

const REFUSED: Record<string, string> = {
	"environment port resolve":
		"the compose stack publishes no sandbox port on the host",
	"project jev test": "no Jev model is reachable from the stack",
};

/** Columns that nothing the specs can set up fills, such as "doc list: FOLDER". */
const EMPTY: Record<string, string> = {
	"automation steps: ERROR": "no step the specs run fails",
	"environment port list: HOST PORT":
		"the compose stack publishes no sandbox port on the host",
};

/** The global flags that take a value, which may come before a command. */
const VALUED = new Set([
	"--server",
	"--project",
	"-p",
	"--agent",
	"--output",
	"-o",
]);

/** A command line from the command's first word. */
function fromCommand(args: string[]): string[] {
	let start = 0;
	while (args[start]?.startsWith("-")) start += VALUED.has(args[start]) ? 2 : 1;
	return args.slice(start);
}

/** Every command that does something, such as "task comment add". */
function commands(paca: string, path: string[] = []): string[] {
	const help = execFileSync(paca, [...path, "--help"], {
		encoding: "utf8",
		// The bridge writes its own help to stderr.
		stdio: ["ignore", "pipe", "ignore"],
	});
	const section = help.split("Available Commands:\n")[1]?.split("\n\n")[0];
	if (!section) return [path.join(" ")];
	return section
		.split("\n")
		.map((line) => line.trim().split(/\s+/)[0])
		.filter((name) => name && name !== "help" && name !== "completion")
		.flatMap((name) => commands(paca, [...path, name]));
}

test("the specs run every command of the CLI", () => {
	test.setTimeout(180_000);
	const all = commands(buildPaca()).sort();
	// A command's words come first in the specs, its flags after them.
	const longestFirst = [...all].sort((a, b) => b.length - a.length);
	const exits = new Map<string, Set<number>>();
	const filled = new Map<string, boolean>();
	for (const { args, code, columns } of recordedRuns()) {
		const line = `${fromCommand(args).join(" ")} `.replace(
			/ update /,
			" edit ",
		);
		const command = longestFirst.find((c) => line.startsWith(`${c} `));
		if (!command) continue;
		exits.set(command, (exits.get(command) ?? new Set()).add(code));
		for (const [column, has] of Object.entries(columns ?? {})) {
			const key = `${command}: ${column}`;
			filled.set(key, has || (filled.get(key) ?? false));
		}
	}

	const succeeded = (command: string) => exits.get(command)?.has(0) ?? false;
	expect({
		neverRun: all.filter((command) => !exits.has(command)),
		neverSucceeded: all.filter(
			(c) => exits.has(c) && !succeeded(c) && !(c in REFUSED),
		),
		wronglyListedAsRefused: Object.keys(REFUSED).filter(
			(c) => !all.includes(c) || succeeded(c),
		),
		emptyColumns: [...filled.keys()]
			.filter((key) => !filled.get(key) && !(key in EMPTY))
			.sort(),
	}).toEqual({
		neverRun: [],
		neverSucceeded: [],
		wronglyListedAsRefused: [],
		emptyColumns: [],
	});
});
