import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { apiPath, seg } from "../../utils/api-path.js";

describe("seg", () => {
	it("leaves ids and numbers as they are", () => {
		const uuid = "5b2f9c1a-8d4e-4f6a-9b1c-2e3d4f5a6b7c";
		expect(seg(uuid)).toBe(uuid);
		expect(seg(12)).toBe("12");
	});

	it("keeps path, query and fragment characters inside one segment", () => {
		expect(seg("a/b?c#d%2e")).toBe("a%2Fb%3Fc%23d%252e");
		expect(seg("..\\..")).toBe("..%5C..");
	});

	it.each([".", "..", "", undefined, null, ["a"], {}])("refuses %j", (bad) => {
		expect(() => seg(bad)).toThrow("Invalid id in request");
	});

	it("encodes every value in a tagged template", () => {
		expect(apiPath`/api/v1/projects/${"a/../b"}/tasks/${7}`).toBe(
			"/api/v1/projects/a%2F..%2Fb/tasks/7",
		);
	});
});

describe("request paths in the source", () => {
	const root = join(import.meta.dirname, "../..");
	const files = (readdirSync(root, { recursive: true }) as string[]).filter(
		(f) => f.endsWith(".ts") && !f.startsWith("__tests__"),
	);

	it("never interpolates into an API path outside apiPath", () => {
		const untagged = files.flatMap((file) =>
			readFileSync(join(root, file), "utf8")
				.split("\n")
				.map((line, i) => ({ line, at: `${file}:${i + 1}` }))
				// Query strings built with "?" after a static path are fine.
				.filter(({ line }) => /(?<!apiPath)`\/api\/[^`?]*\$\{/.test(line))
				.map(({ at }) => at),
		);
		expect(untagged).toEqual([]);
	});
});
