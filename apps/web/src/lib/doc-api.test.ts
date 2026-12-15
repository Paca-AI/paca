import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockPatch } = vi.hoisted(() => ({ mockPatch: vi.fn() }));

vi.mock("./api-client", () => ({
	apiClient: { instance: { patch: mockPatch } },
}));

import { updateDocument } from "./doc-api";

describe("updateDocument", () => {
	beforeEach(() => {
		mockPatch.mockReset();
		mockPatch.mockResolvedValue({ data: { data: { id: "d" } } });
	});

	it("sends the content hash as a quoted If-Match precondition", async () => {
		await updateDocument("p", "d", { content: [] }, { ifMatch: "abc123" });
		expect(mockPatch).toHaveBeenCalledWith(
			"/projects/p/docs/d",
			{ content: [] },
			{ headers: { "If-Match": '"abc123"' } },
		);
	});

	it("sends no If-Match when none is given, as a title-only save does", async () => {
		await updateDocument("p", "d", { title: "New" });
		expect(mockPatch).toHaveBeenCalledWith(
			"/projects/p/docs/d",
			{ title: "New" },
			undefined,
		);
	});
});
