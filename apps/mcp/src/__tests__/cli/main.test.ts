import { describe, expect, it, vi } from "vitest";
import { PacaAPIError } from "../../api/request.js";
import { type CommandTable, defineCommand } from "../../cli/command.js";
import { CliError } from "../../cli/errors.js";
import { runCommandLine } from "./fake-context.js";

const run = vi.fn();
const table: CommandTable = {
	task: {
		list: defineCommand({ summary: "List tasks", flags: {}, run }),
		view: defineCommand({
			summary: "Show a task",
			args: ["<task>"],
			flags: {
				project: {
					type: "string",
					short: "p",
					value: "<project>",
					help: "Project",
				},
				tag: { type: "string", multiple: true, help: "Tag" },
				note: { type: "string", allowEmpty: true, help: "Note" },
				json: { type: "boolean", help: "Print JSON" },
			},
			examples: ["paca task view ABC-1"],
			run,
		}),
	},
};
const paca = (...argv: string[]) => runCommandLine(argv, { table });

describe("runPaca", () => {
	it("runs a command with its parsed flags and arguments", async () => {
		run.mockReset().mockResolvedValue(undefined);
		const result = await paca(
			"task",
			"view",
			"ABC-1",
			"-p",
			"ABC",
			"--tag=a",
			"--tag",
			"b",
			"--json",
		);
		expect(result).toEqual({ code: 0, out: "", err: "" });
		expect(run.mock.calls[0].slice(1)).toEqual([
			{ project: "ABC", tag: ["a", "b"], json: true },
			["ABC-1"],
		]);
	});

	it("prints help for the binary, a group and a command", async () => {
		for (const argv of [[], ["--help"]]) {
			const { code, out } = await paca(...argv);
			expect(code).toBe(0);
			expect(out).toMatch(/task list +List tasks/);
			expect(out).toMatch(/mcp +Start the MCP server/);
			expect(out).toContain("Exit codes: 0 done");
		}
		expect((await paca("task")).out).toContain("Usage: paca task <command>");

		const help = (await paca("task", "view", "--help")).out;
		expect(help).toContain("Usage: paca task view <task> [options]");
		expect(help).toMatch(/-p, --project <project> +Project/);
		expect(help).toMatch(/--tag <value> +Tag \(repeatable\)/);
		expect(help).toContain("paca task view ABC-1");
		expect((await paca("mcp", "--help")).out).toContain("Usage: paca mcp");
	});

	it("refuses an empty value, except where it means something", async () => {
		run.mockReset().mockResolvedValue(undefined);
		for (const [argv, name] of [
			[["A-1", "-p", ""], "--project"],
			[["A-1", "--project= "], "--project"],
			[["A-1", "--tag", "a", "--tag", ""], "--tag"],
			[[""], "<task>"],
		] as const) {
			const { code, err } = await paca("task", "view", ...argv);
			expect(code).toBe(1);
			expect(err).toContain(`${name} cannot be empty`);
		}
		expect(run).not.toHaveBeenCalled();
		await paca("task", "view", "A-1", "--note", "");
		expect(run.mock.calls[0][1]).toEqual({ note: "" });
	});

	it("suggests the closest command and mentions paca mcp", async () => {
		let result = await paca("tsk", "list");
		expect(result.code).toBe(1);
		expect(result.out).toBe("");
		expect(result.err).toContain('Did you mean "paca task"?');
		expect(result.err).toContain('"paca mcp"');

		result = await paca("task", "lst");
		expect(result.err).toContain('Did you mean "paca task list"?');
		result = await paca("frobnicate");
		expect(result.err).not.toContain("Did you mean");
		result = await paca("constructor");
		expect(result.err).toContain("Unknown command");
	});

	it("exits 1 on wrong usage and points to the help", async () => {
		for (const [argv, message] of [
			[["task", "view"], "needs <task>"],
			[["task", "view", "A-1", "A-2"], 'Unexpected argument "A-2"'],
			[["task", "view", "A-1", "--nope"], "Unknown option '--nope'."],
			[["task", "view", "A-1", "-p"], "argument missing"],
			[["--nope"], "Unknown option --nope"],
		] as const) {
			const { code, err } = await paca(...argv);
			expect(code).toBe(1);
			expect(err).toContain(message);
			expect(err).toContain("--help");
			expect(err.trim().split("\n")).toHaveLength(1);
		}
	});

	it("maps errors to exit codes", async () => {
		const refused = new TypeError("fetch failed", {
			cause: Object.assign(new AggregateError([]), { code: "ECONNREFUSED" }),
		});
		for (const [error, code, message] of [
			[new CliError("no"), 1, "no"],
			[new Error("boom"), 1, "boom"],
			[new PacaAPIError("denied", 403, "FORBIDDEN"), 1, "denied"],
			[new PacaAPIError("changed", 412, "VERSION_CONFLICT"), 2, "changed"],
			[refused, 3, "ECONNREFUSED"],
			[new TypeError("terminated"), 3, "broke off"],
			[new DOMException("aborted", "TimeoutError"), 3, "in time"],
			[new PacaAPIError("bad key", 401, "X"), 4, "paca auth login"],
			[new PacaAPIError("<html>", 502), 1, "HTTP 502"],
		] as const) {
			run.mockReset().mockRejectedValue(error);
			const result = await paca("task", "list");
			expect(result.code).toBe(code);
			expect(result.err).toContain(message);
			expect(result.err).not.toContain("<html>");
		}
	});

	it("strips escape sequences and reordering marks from error messages", async () => {
		run
			.mockReset()
			.mockRejectedValue(
				new Error(
					"a\u0007\u001b[2Jb\u0085c\u202a\u202e\u2066\u2069\u200e\u200f\u061cd",
				),
			);
		expect((await paca("task", "list")).err).toBe("abcd\n");
	});
});
