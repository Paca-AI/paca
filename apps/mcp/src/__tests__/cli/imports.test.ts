import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const src = fileURLToPath(new URL("../..", import.meta.url));
const commands = path.join(src, "cli", "commands");

/** What a file imports when it is loaded; `import type` and `import()` do not
 *  count. */
function staticImports(file: string): string[] {
	const code = fs.readFileSync(file, "utf8");
	return [
		...code.matchAll(
			/^(?:import|export)\s+(?!type\b)(?:[^;"]*?\sfrom\s+)?"([^"]+)"/gm,
		),
	].map((match) => match[1]);
}

/** Everything that loading `file` loads, as paths in src/ or package names. */
function loadedBy(file: string, seen = new Set<string>()): Set<string> {
	for (const name of staticImports(file)) {
		if (!name.startsWith(".")) {
			seen.add(name);
			continue;
		}
		const target = path
			.resolve(path.dirname(file), name)
			.replace(/\.js$/, ".ts");
		const relative = path.relative(src, target).split(path.sep).join("/");
		if (seen.has(relative)) continue;
		seen.add(relative);
		loadedBy(target, seen);
	}
	return seen;
}

describe("command imports", () => {
	it.each(
		fs.readdirSync(commands),
	)("%s loads no MCP tool, MCP SDK or Markdown converter", (name) => {
		const loaded = [...loadedBy(path.join(commands, name))];
		expect(loaded).toContain("cli/command.ts");
		expect(
			loaded.filter((module) =>
				/^(tools\/|utils\/converters|@blocknote\/|jsdom|@modelcontextprotocol\/)/.test(
					module,
				),
			),
		).toEqual([]);
	});

	it("would notice them", () => {
		expect([...loadedBy(path.join(src, "server.ts"))]).toEqual(
			expect.arrayContaining([
				"tools/index.ts",
				"@modelcontextprotocol/sdk/types.js",
				"@blocknote/core",
				"jsdom",
			]),
		);
	});
});
