import { describe, expect, it } from "vitest";
import { getAllTools } from "../tools/catalog.js";

// The names of the built-in tools. The `paca` CLI's tests read the snapshot
// (apps/cli/internal/cli/mcp_parity_test.go), so a new tool fails there until
// the CLI has a command for it or a reason to have none. Update the file with
// `bun run test -u`.
describe("tool names", () => {
	it("match the list the CLI is checked against", async () => {
		const names = getAllTools()
			.map((tool) => tool.name)
			.sort();
		await expect(`${names.join("\n")}\n`).toMatchFileSnapshot(
			"./tool-names.txt",
		);
	});
});
