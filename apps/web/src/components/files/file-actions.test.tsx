import type { TFunction } from "i18next";
import { describe, expect, it, vi } from "vitest";
import type { FileNode } from "@/lib/files-api";
import { buildFileActions, type FileActionHandlers } from "./file-actions";

const t = ((key: string) => key) as unknown as TFunction<"files">;
const handlers = new Proxy({}, { get: () => vi.fn() }) as FileActionHandlers;
const keys = (
	kind: "doc" | "folder" | "file",
	opts: { canWrite: boolean; canDelete: boolean; inTrash?: boolean },
) =>
	buildFileActions(
		{ id: "n", name: "n", kind, area: "docs" } as FileNode,
		{ t, inTrash: false, ...opts },
		handlers,
	).map((a) => a.key);

describe("buildFileActions", () => {
	it.each([
		"doc",
		"folder",
		"file",
	] as const)("offers changing a %s without offering to delete it", (kind) => {
		const writer = { canWrite: true, canDelete: false };
		expect(keys(kind, writer)).toContain("rename");
		expect(keys(kind, writer)).not.toContain("trash");
		expect(keys(kind, { canWrite: true, canDelete: true })).toContain("trash");
		// In the trash it can be brought back, but not deleted for good.
		expect(keys(kind, { ...writer, inTrash: true })).toEqual(["restore"]);
	});
});
