import { expect, it } from "vitest";
import type { Context } from "../../cli/command.js";
import { printTable } from "../../cli/output.js";

function table(names: string[], columns?: number): string[] {
	let out = "";
	const ctx = {
		env: { NO_COLOR: "1" },
		stdout: {
			isTTY: true,
			columns,
			write: (chunk: string) => {
				out += chunk;
			},
		},
	} as unknown as Context;
	printTable(
		ctx,
		[
			{ header: "NAME", value: (name) => name, flexible: true },
			{ header: "END", value: () => "|" },
		],
		names,
	);
	return out.trimEnd().split("\n");
}

it("aligns wide and combining characters", () => {
	// "日本" takes four terminal columns, and "e\u0301" one.
	expect(table(["日本", "e\u0301", "abcdef"])).toEqual([
		"NAME    END",
		"日本    |",
		"e\u0301       |",
		"abcdef  |",
	]);
});

it("cuts only the flexible column to the terminal's width", () => {
	expect(table(["a".repeat(50)], 25)[1]).toBe(`${"a".repeat(19)}…  |`);
	// 0 columns: the terminal does not know its width.
	expect(table(["a".repeat(50)], 0)[1]).toBe(`${"a".repeat(50)}  |`);
	expect(table(["日".repeat(50)], 25)[1]).toBe(`${"日".repeat(9)}…   |`);
});
