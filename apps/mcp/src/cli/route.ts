export type Route =
	| { to: "server"; warning?: string }
	| { to: "serve-http" }
	| { to: "docs" }
	| { to: "version" }
	| { to: "cli" };

const wants = (args: string[], ...flags: string[]) =>
	args.some((arg) => flags.includes(arg));

/** `paca help task list` is `paca task list --help`. */
export function helpAsFlag(args: string[]): string[] {
	return args[0] === "help" ? [...args.slice(1), "--help"] : args;
}

/**
 * Decides what a `paca` call starts. MCP clients run the bare binary with a
 * pipe on stdin, so only a terminal gets the help text for that; for the same
 * reason an unknown first flag on a pipe still starts the server.
 */
export function route(args: string[], stdinIsTTY: boolean): Route {
	const [first] = args;
	if (first === undefined) return { to: stdinIsTTY ? "cli" : "server" };
	if (first === "pull" || first === "push") return { to: "docs" };
	if (wants(args, "--help", "-h")) return { to: "cli" };
	if (first === "serve-http") return { to: "serve-http" };
	if (first === "mcp") return { to: "server" };
	if (!first.startsWith("-")) return { to: "cli" };
	if (wants(args, "--version", "-v")) return { to: "version" };
	if (stdinIsTTY) return { to: "cli" };
	return {
		to: "server",
		warning: `Ignoring unknown option ${first} and starting the MCP server; "paca mcp" starts it explicitly.`,
	};
}
