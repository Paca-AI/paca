import { describe, expect, it } from "vitest";
import { helpAsFlag, route } from "../../cli/route.js";

const piped = (...args: string[]) => route(args, false);
const typed = (...args: string[]) => route(args, true);

describe("route", () => {
	it("starts the MCP server for a program and the help for a person", () => {
		expect(piped()).toEqual({ to: "server" });
		expect(typed()).toEqual({ to: "cli" });
	});

	it("starts the MCP server for `mcp`, from a terminal too", () => {
		expect(typed("mcp")).toEqual({ to: "server" });
		expect(piped("mcp", "--stdio")).toEqual({ to: "server" });
		expect(typed("mcp", "--help")).toEqual({ to: "cli" });
	});

	it("keeps starting the server for a program that passes an unknown flag", () => {
		expect(piped("--stdio")).toMatchObject({
			to: "server",
			warning: expect.stringContaining("--stdio"),
		});
		expect(typed("--stdio")).toEqual({ to: "cli" });
	});

	it("reads `help X` as `X --help`", () => {
		expect(helpAsFlag(["help"])).toEqual(["--help"]);
		expect(helpAsFlag(["help", "push"])).toEqual(["push", "--help"]);
		expect(helpAsFlag(["task", "help"])).toEqual(["task", "help"]);
	});

	it("does not start the server for an unknown word", () => {
		expect(piped("taks")).toEqual({ to: "cli" });
	});

	it("keeps the commands that were there before", () => {
		expect(piped("pull", "--help")).toEqual({ to: "docs" });
		expect(piped("serve-http", "--help")).toEqual({ to: "cli" });
		expect(piped("push", "a.md")).toEqual({ to: "docs" });
		expect(piped("serve-http")).toEqual({ to: "serve-http" });
		for (const flag of ["--version", "-v"])
			expect(piped(flag)).toEqual({ to: "version" });
		for (const flag of ["--help", "-h"])
			expect(piped(flag)).toEqual({ to: "cli" });
	});
});
